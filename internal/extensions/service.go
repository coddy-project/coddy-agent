package extensions

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"sync"
)

// ServiceOptions is what one long call of a backend needs.
type ServiceOptions struct {
	Operation string
	Session   SessionContext
	Payload   any
	Host      Host
	// Output, when set, receives what the guest writes to its standard streams
	// as it writes them. A service may run for days, and a panic it prints is
	// the only account of why it stopped.
	Output io.Writer
}

// Service is a long call to one operation of an API 3 backend. The instance
// runs from Run until the guest returns or the context is done, and it calls
// the host as long as it runs. A channel driver uses it for channel.serve,
// where the guest polls its platform and hands the host what arrives.
//
// Run may be called again once it returned, which is what a restart is: every
// run gets an instance of the loaded backend. wazero closes the instance with
// the call it was running.
type Service struct {
	runtime *Runtime
	entry   Entry
	options ServiceOptions
	request []byte

	mu         sync.Mutex
	running    bool
	generation uint64
	cancel     context.CancelFunc
}

func (r *Runtime) NewService(entry Entry, options ServiceOptions) (*Service, error) {
	if !runnableBackend(entry) {
		return nil, fmt.Errorf("extension %s has no supported WASM backend", entry.ID)
	}
	if entry.API < 3 {
		return nil, fmt.Errorf("a service needs an extension on api 3 or later, and %s is on api %d", entry.ID, entry.API)
	}
	input, err := json.Marshal(options.Payload)
	if err != nil {
		return nil, err
	}
	request, err := json.Marshal(Invocation{ABI: 1, Operation: options.Operation, Session: options.Session, Payload: input})
	if err != nil {
		return nil, err
	}
	if len(request) > maxWASMRequest {
		return nil, errors.New("WASM request exceeds 4 MiB")
	}
	return &Service{runtime: r, entry: entry, options: options, request: request}, nil
}

// Run calls the backend and returns when the guest returns, with the answer it
// gave, or when ctx is done, with an error.
func (s *Service) Run(ctx context.Context) (json.RawMessage, error) {
	s.mu.Lock()
	if s.running {
		s.mu.Unlock()
		return nil, errors.New("extension service is already running")
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	s.generation++
	generation := s.generation
	s.cancel = cancel
	s.running = true
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		if s.generation == generation {
			s.running = false
			s.cancel = nil
		}
		s.mu.Unlock()
	}()

	untrack, err := s.runtime.store.trackService(s.entry, cancel)
	if err != nil {
		return nil, err
	}
	defer untrack()
	g, err := s.runtime.acquireGuest(ctx, s.entry)
	if err != nil {
		return nil, err
	}
	defer g.release()
	host := s.runtime.liveHost(s.entry, s.options.Host, cancel)
	in, err := g.newInstance(ctx, s.entry, "", s.runtime.newWasmCall(s.entry, s.options.Operation, s.request, ctx, host), s.options.Output)
	if err != nil {
		return nil, fmt.Errorf("instantiate extension %s: %w", s.entry.ID, err)
	}
	defer in.close()
	response, err := in.call.invokeGuest(ctx, in.module, s.request)
	if err == nil {
		err = ctx.Err()
	}
	return guestResponse(s.entry, response, err, in.log)
}

// Stop ends the run in progress. It returns at once; Run returns when the
// guest has left the call it was in.
func (s *Service) Stop() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cancel != nil {
		s.cancel()
	}
}

// Track runs across Store and Runtime instances over the same home. The store
// lock serializes registration with disable and removal.
var activeServiceRuns = struct {
	sync.Mutex
	runs map[extensionRunKey]map[*serviceRun]struct{}
}{runs: make(map[extensionRunKey]map[*serviceRun]struct{})}

type serviceRun struct{ cancel context.CancelFunc }

func (s *Store) trackService(entry Entry, cancel context.CancelFunc) (func(), error) {
	key := extensionRunKey{s.dir, entry.ID}
	run := &serviceRun{cancel: cancel}
	err := s.withRoot(func(root *os.Root) error {
		if _, err := s.readEnabled(root, entry.ID, entry.SHA256); err != nil {
			return err
		}
		activeServiceRuns.Lock()
		defer activeServiceRuns.Unlock()
		if activeServiceRuns.runs[key] == nil {
			activeServiceRuns.runs[key] = make(map[*serviceRun]struct{})
		}
		activeServiceRuns.runs[key][run] = struct{}{}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return func() {
		activeServiceRuns.Lock()
		defer activeServiceRuns.Unlock()
		delete(activeServiceRuns.runs[key], run)
		if len(activeServiceRuns.runs[key]) == 0 {
			delete(activeServiceRuns.runs, key)
		}
	}, nil
}

func (s *Store) stopServices(id string) {
	key := extensionRunKey{s.dir, id}
	activeServiceRuns.Lock()
	runs := activeServiceRuns.runs[key]
	delete(activeServiceRuns.runs, key)
	activeServiceRuns.Unlock()
	for run := range runs {
		run.cancel()
	}
}
