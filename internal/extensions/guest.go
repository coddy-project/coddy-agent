package extensions

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sync"

	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/api"
)

var errRuntimeClosed = errors.New("extension runtime is closed")

// guest is one backend loaded once for every instance of it: the wazero
// runtime, the host call module and the compiled module.
//
// API 2 builds all three again for each call. That is nothing for the small
// hand-written modules it was made for, and tens of milliseconds for one built
// by a real toolchain; an API 3 backend is called many times a second while a
// turn is streamed into a messenger. Measured on a Go module, a call that
// builds its runtime costs about 68 ms and an instance of a loaded one under
// 4 ms.
//
// The runtime is shared, so its host call module belongs to no single call:
// hostCall finds the call by the module that made it.
type guest struct {
	digest   string
	runtime  wazero.Runtime
	compiled wazero.CompiledModule
	calls    sync.Map // api.Module -> *wasmCall

	// inflight counts the calls on the backend. A retired backend closes
	// when they end: one of them may be a service that runs until its channel
	// is restarted.
	inflight sync.WaitGroup
}

// acquireGuest returns the backend of entry loaded and holds it loaded until
// release. The digest is the caller's: a call runs the package it was started
// with, and the first call that comes with the digest of a replacement loads
// the new package and retires the old backend.
func (r *Runtime) acquireGuest(ctx context.Context, entry Entry) (*guest, error) {
	for {
		r.mu.Lock()
		if r.closed {
			r.mu.Unlock()
			return nil, errRuntimeClosed
		}
		g := r.guests[entry.ID]
		r.mu.Unlock()
		if g != nil && g.digest == entry.SHA256 {
			if err := r.store.CheckEnabled(entry.ID, entry.SHA256); err != nil {
				return nil, err
			}
			r.mu.Lock()
			if r.closed {
				r.mu.Unlock()
				return nil, errRuntimeClosed
			}
			if r.guests[entry.ID] == g && g.digest == entry.SHA256 {
				g.inflight.Add(1)
				r.mu.Unlock()
				return g, nil
			}
			r.mu.Unlock()
			continue
		}

		r.loadMu.Lock()
		r.mu.Lock()
		if r.closed {
			r.mu.Unlock()
			r.loadMu.Unlock()
			return nil, errRuntimeClosed
		}
		g = r.guests[entry.ID]
		if g != nil && g.digest == entry.SHA256 {
			r.mu.Unlock()
			r.loadMu.Unlock()
			continue
		}
		r.loads.Add(1)
		r.mu.Unlock()
		loaded, err := r.loadGuest(ctx, entry)
		r.loads.Done()
		if err != nil {
			r.loadMu.Unlock()
			return nil, err
		}
		if err := r.store.CheckEnabled(entry.ID, entry.SHA256); err != nil {
			go loaded.close() //nolint:gosec // G118: the backend never reached a call, and its closing must not end with the context of the caller
			r.loadMu.Unlock()
			return nil, err
		}
		r.mu.Lock()
		if r.closed {
			r.mu.Unlock()
			go loaded.close() //nolint:gosec // G118: the backend never reached a call, and its closing must not end with the context of the caller
			r.loadMu.Unlock()
			return nil, errRuntimeClosed
		}
		if current := r.guests[entry.ID]; current != nil && current.digest == entry.SHA256 {
			r.mu.Unlock()
			go loaded.close() //nolint:gosec // G118: the other caller published the backend first
			r.loadMu.Unlock()
			continue
		}
		if r.guests == nil {
			r.guests = map[string]*guest{}
		}
		r.guests[entry.ID] = loaded
		loaded.inflight.Add(1)
		r.mu.Unlock()
		if g != nil {
			go g.closeWhenIdle()
		}
		r.loadMu.Unlock()
		return loaded, nil
	}
}

// PrepareView compiles a reviewed backend without starting an instance.
func (r *Runtime) PrepareView(ctx context.Context, e Entry) error {
	g, err := r.acquireGuest(ctx, e)
	if err == nil {
		g.release()
	}
	return err
}

func (r *Runtime) loadGuest(ctx context.Context, entry Entry) (*guest, error) {
	wasm, err := r.store.EnabledAsset(entry.ID, entry.SHA256, entry.Backend.Entry)
	if err != nil {
		return nil, err
	}
	config := wazero.NewRuntimeConfig().WithCompilationCache(r.cache).
		WithCloseOnContextDone(true).WithMemoryLimitPages(wasmMemoryPages)
	g := &guest{digest: entry.SHA256, runtime: wazero.NewRuntimeWithConfig(ctx, config)}
	if _, err := g.runtime.NewHostModuleBuilder("coddy").NewFunctionBuilder().
		WithFunc(g.hostCall).Export("host_call").Instantiate(ctx); err != nil {
		_ = g.runtime.Close(context.Background())
		return nil, fmt.Errorf("instantiate WASM host: %w", err)
	}
	compiled, err := r.compileGuest(ctx, g.runtime, entry, wasm)
	if err != nil {
		_ = g.runtime.Close(context.Background())
		return nil, err
	}
	g.compiled = compiled
	return g, nil
}

func (g *guest) hostCall(ctx context.Context, module api.Module, ptr, size uint32) uint64 {
	if call, ok := g.calls.Load(module); ok {
		return call.(*wasmCall).hostCall(ctx, module, ptr, size)
	}
	return writeHostResponse(ctx, module, HostResponse{Error: &HostError{
		Code: "permission_denied", Message: "host call from an instance the host did not start",
	}})
}

// release gives up a backend acquired with acquireGuest.
func (g *guest) release() { g.inflight.Done() }

func (g *guest) closeWhenIdle() {
	g.inflight.Wait()
	g.close()
}

func (g *guest) close() {
	_ = g.runtime.Close(context.Background())
	g.calls.Range(func(key, _ any) bool {
		g.calls.Delete(key)
		return true
	})
}

// invokeGuest runs one operation of an API 3 backend on an instance of its
// own: nothing a call leaves in the guest is there for the next one.
func (r *Runtime) invokeGuest(ctx context.Context, entry Entry, operation string, request []byte, host Host) (json.RawMessage, error) {
	g, err := r.acquireGuest(ctx, entry)
	if err != nil {
		return nil, err
	}
	defer g.release()
	in, err := g.newInstance(ctx, entry, "", r.newWasmCall(entry, operation, request, ctx, host), nil)
	if err != nil {
		return nil, fmt.Errorf("instantiate extension %s: %w", entry.ID, err)
	}
	defer in.close()
	response, err := in.call.invokeGuest(ctx, in.module, request)
	return guestResponse(entry, response, err, in.log)
}

func (r *Runtime) newWasmCall(entry Entry, operation string, request []byte, ctx context.Context, host Host) *wasmCall {
	var invocation Invocation
	_ = json.Unmarshal(request, &invocation)
	uses, restricted := hostUses(ctx)
	return &wasmCall{runtime: r, entry: entry, operation: operation, session: invocation.Session, host: host, uses: uses, restricted: restricted}
}

// instance is one module instance of a backend, bound to the call it serves.
type instance struct {
	guest  *guest
	module api.Module
	call   *wasmCall
	log    *guestLog
}

// newInstance instantiates the backend for call. What the guest writes to its
// standard streams goes to the tail the error carries and, when output is
// set, there too.
func (g *guest) newInstance(ctx context.Context, entry Entry, name string, call *wasmCall, output io.Writer) (*instance, error) {
	in := &instance{guest: g, call: call, log: &guestLog{}}
	var sink io.Writer = in.log
	if output != nil {
		sink = io.MultiWriter(in.log, output)
	}
	module, err := instantiateGuest(ctx, g.runtime, entry, g.compiled, name, sink)
	if err != nil {
		return nil, err
	}
	in.module = module
	// Registered before the initializer runs: a guest may call the host from it.
	g.calls.Store(module, call)
	if err := initializeGuest(ctx, module); err != nil {
		in.close()
		return nil, err
	}
	return in, nil
}

func (in *instance) close() {
	in.guest.calls.Delete(in.module)
	_ = in.module.Close(context.Background())
}
