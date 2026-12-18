package extensions

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"sync"
	"time"

	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/api"
)

// streamTransformBudget bounds one message transform call. Transforms run on
// every delta of a streaming message, so the budget stays close to the latency
// a redactor should have (well under the 5s a dispatched event gets) while
// leaving room for a long message; a call that overruns it is cut off and the
// next call gets a fresh module instance.
const streamTransformBudget = time.Second

type StreamTransformer struct {
	home     string
	entry    Entry
	runtime  wazero.Runtime
	compiled wazero.CompiledModule
	module   api.Module
	call     wasmCall
	log      guestLog
	mu       sync.Mutex
	closed   bool
}

func (r *Runtime) NewStreamTransformer(ctx context.Context, entry Entry) (*StreamTransformer, error) {
	if !runnableBackend(entry) || !entry.Contributes.MessageTransform {
		return nil, errors.New("extension is not a WASM message transformer")
	}
	if err := r.store.CheckEnabled(entry.ID, entry.SHA256); err != nil {
		return nil, err
	}
	wasm, err := r.store.Asset(entry.ID, entry.SHA256, entry.Backend.Entry)
	if err != nil {
		return nil, err
	}
	config := wazero.NewRuntimeConfig().WithCompilationCache(r.cache).WithCloseOnContextDone(true).WithMemoryLimitPages(wasmMemoryPages)
	runtime := wazero.NewRuntimeWithConfig(ctx, config)
	stream := &StreamTransformer{home: r.storeHome(), entry: entry, runtime: runtime}
	stream.call = wasmCall{runtime: r, entry: entry, operation: "message.transform"}
	if _, err := runtime.NewHostModuleBuilder("coddy").NewFunctionBuilder().WithFunc(stream.call.hostCall).Export("host_call").Instantiate(ctx); err != nil {
		_ = runtime.Close(context.Background())
		return nil, err
	}
	compiled, err := r.compileGuest(ctx, runtime, entry, wasm)
	if err != nil {
		_ = runtime.Close(context.Background())
		return nil, err
	}
	module, err := instantiateGuest(ctx, runtime, entry, compiled, "", &stream.log)
	if err != nil {
		_ = runtime.Close(context.Background())
		return nil, fmt.Errorf("instantiate extension %s: %w", entry.ID, err)
	}
	stream.compiled = compiled
	if err := initializeGuest(ctx, module); err != nil {
		_ = runtime.Close(context.Background())
		return nil, fmt.Errorf("instantiate extension %s: %w", entry.ID, err)
	}
	stream.module = module
	return stream, nil
}

func (r *Runtime) storeHome() string {
	return filepath.Dir(r.store.dir)
}

func (s *StreamTransformer) Call(ctx context.Context, operation string, session SessionContext, payload any) (json.RawMessage, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil, errors.New("message transformer is closed")
	}
	if err := NewStore(s.home).CheckEnabled(s.entry.ID, s.entry.SHA256); err != nil {
		return nil, err
	}
	input, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	request, err := json.Marshal(Invocation{ABI: 1, Operation: operation, Session: session, Payload: input})
	if err != nil {
		return nil, err
	}
	if len(request) > maxWASMRequest {
		return nil, errors.New("WASM request exceeds 4 MiB")
	}
	s.call.operation = operation
	s.call.session = session
	callCtx, cancel := context.WithTimeout(ctx, streamTransformBudget)
	defer cancel()
	module, err := s.ensureModule(callCtx)
	if err != nil {
		return nil, transformCallError(callCtx, ctx, operation, err)
	}
	response, err := s.call.invokeGuest(callCtx, module, request)
	if err != nil {
		return nil, transformCallError(callCtx, ctx, operation, err)
	}
	if !json.Valid(response) {
		return nil, errors.New("message transformer returned invalid JSON")
	}
	return json.RawMessage(response), nil
}

// newModule instantiates the transformer's module on its runtime. A call that
// overran its budget left the instance closed, and this is what the next call
// gets instead of failing until the whole stream is rebuilt.
func (s *StreamTransformer) newModule(ctx context.Context) (api.Module, error) {
	module, err := instantiateGuest(ctx, s.runtime, s.entry, s.compiled, "", &s.log)
	if err != nil {
		return nil, err
	}
	if err := initializeGuest(ctx, module); err != nil {
		return nil, err
	}
	return module, nil
}

// ensureModule re-instantiates the module after wazero closed it: the runtime
// is built WithCloseOnContextDone, so a call that overruns its budget is cut
// off by closing the instance underneath it. The compiled module is kept for
// the transformer's lifetime, so the next call gets a fresh instance instead
// of failing until the whole stream is rebuilt.
func (s *StreamTransformer) ensureModule(ctx context.Context) (api.Module, error) {
	if s.module != nil && !s.module.IsClosed() {
		return s.module, nil
	}
	module, err := s.newModule(ctx)
	if err != nil {
		return nil, err
	}
	s.module = module
	return module, nil
}

// transformCallError reports a budget overrun as its own error instead of the
// bare wazero exit error, so a caller can tell a slow transform from a broken
// one. The module is already closed at this point; ensureModule recovers it.
func transformCallError(callCtx, ctx context.Context, operation string, err error) error {
	if callCtx.Err() != nil && ctx.Err() == nil {
		return fmt.Errorf("message transform %s exceeded the %v budget: %w", operation, streamTransformBudget, err)
	}
	return err
}

func (s *StreamTransformer) Close(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil
	}
	s.closed = true
	if s.runtime == nil {
		return nil
	}
	return s.runtime.Close(ctx)
}
