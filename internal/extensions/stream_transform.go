package extensions

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"sync"
	"time"

	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/api"
)

type StreamTransformer struct {
	home    string
	entry   Entry
	runtime wazero.Runtime
	module  api.Module
	call    wasmCall
	mu      sync.Mutex
	closed  bool
}

func (r *Runtime) NewStreamTransformer(ctx context.Context, entry Entry) (*StreamTransformer, error) {
	if entry.API != 2 || !entry.Contributes.MessageTransform || entry.Backend.Type != "wazero" {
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
	stream.call = wasmCall{entry: entry, operation: "message.transform"}
	if _, err := runtime.NewHostModuleBuilder("coddy").NewFunctionBuilder().WithFunc(stream.call.hostCall).Export("host_call").Instantiate(ctx); err != nil {
		_ = runtime.Close(context.Background())
		return nil, err
	}
	r.compileMu.Lock()
	compiled, err := runtime.CompileModule(ctx, wasm)
	r.compileMu.Unlock()
	if err != nil {
		_ = runtime.Close(context.Background())
		return nil, err
	}
	module, err := runtime.InstantiateModule(ctx, compiled, wazero.NewModuleConfig().WithName(""))
	if err != nil {
		_ = runtime.Close(context.Background())
		return nil, err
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
	callCtx, cancel := context.WithTimeout(ctx, 50*time.Millisecond)
	defer cancel()
	response, err := s.call.invokeGuest(callCtx, s.module, request)
	if err != nil {
		return nil, err
	}
	if !json.Valid(response) {
		return nil, errors.New("message transformer returned invalid JSON")
	}
	return json.RawMessage(response), nil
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
