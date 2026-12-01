package extensions

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"sync"

	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/api"
)

const (
	maxWASMRequest  = 4 << 20
	maxWASMResponse = 8 << 20
	wasmMemoryPages = 1024
)

type HostRequest struct {
	Extension string          `json:"extension"`
	Operation string          `json:"operation"`
	SessionID string          `json:"session_id,omitempty"`
	CallID    string          `json:"call_id,omitempty"`
	Data      json.RawMessage `json:"data,omitempty"`
}

type HostError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

type HostResponse struct {
	Data  json.RawMessage `json:"data,omitempty"`
	Error *HostError      `json:"error,omitempty"`
}

type Host interface {
	Call(context.Context, HostRequest) (json.RawMessage, error)
}

type HostFunc func(context.Context, HostRequest) (json.RawMessage, error)

func (f HostFunc) Call(ctx context.Context, request HostRequest) (json.RawMessage, error) {
	return f(ctx, request)
}

type Invocation struct {
	ABI       int             `json:"abi"`
	Operation string          `json:"operation"`
	Session   SessionContext  `json:"session"`
	Payload   json.RawMessage `json:"payload,omitempty"`
}

type SessionContext struct {
	ID             string `json:"id,omitempty"`
	CWD            string `json:"cwd,omitempty"`
	Mode           string `json:"mode,omitempty"`
	PermissionMode string `json:"permission_mode,omitempty"`
	Model          string `json:"model,omitempty"`
}

type Runtime struct {
	store *Store
	cache wazero.CompilationCache

	compileMu sync.Mutex
}

var runtimes sync.Map

func RuntimeForHome(home string) (*Runtime, error) {
	if cached, ok := runtimes.Load(home); ok {
		return cached.(*Runtime), nil
	}
	runtime, err := NewRuntime(home)
	if err != nil {
		return nil, err
	}
	actual, loaded := runtimes.LoadOrStore(home, runtime)
	actualRuntime := actual.(*Runtime)
	EventBusForHome(home).SetDispatcher(func(event Event) {
		actualRuntime.DispatchEvent(context.Background(), home, event)
	})
	if loaded {
		_ = runtime.Close(context.Background())
	}
	return actualRuntime, nil
}

func NewRuntime(home string) (*Runtime, error) {
	cache, err := wazero.NewCompilationCacheWithDir(filepath.Join(home, "extensions", ".wazero-cache"))
	if err != nil {
		return nil, fmt.Errorf("create WASM compilation cache: %w", err)
	}
	return &Runtime{store: NewStore(home), cache: cache}, nil
}

func (r *Runtime) Close(ctx context.Context) error {
	if r == nil || r.cache == nil {
		return nil
	}
	return r.cache.Close(ctx)
}

func (r *Runtime) Invoke(ctx context.Context, entry Entry, operation string, payload any, host Host) (json.RawMessage, error) {
	if entry.API != 2 || entry.Backend.Type != "wazero" || entry.Backend.ABI != 1 {
		return nil, fmt.Errorf("extension %s has no supported WASM backend", entry.ID)
	}
	if err := r.store.CheckEnabled(entry.ID, entry.SHA256); err != nil {
		return nil, err
	}
	input, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	request, err := json.Marshal(Invocation{ABI: 1, Operation: operation, Payload: input})
	if err != nil {
		return nil, err
	}
	return r.invokeBytes(ctx, entry, operation, request, host)
}

func (r *Runtime) InvokeSession(ctx context.Context, entry Entry, operation string, session SessionContext, payload any, host Host) (json.RawMessage, error) {
	if entry.API != 2 || entry.Backend.Type != "wazero" || entry.Backend.ABI != 1 {
		return nil, fmt.Errorf("extension %s has no supported WASM backend", entry.ID)
	}
	if err := r.store.CheckEnabled(entry.ID, entry.SHA256); err != nil {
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
	return r.invokeBytes(ctx, entry, operation, request, host)
}

func (r *Runtime) invokeBytes(ctx context.Context, entry Entry, operation string, request []byte, host Host) (json.RawMessage, error) {
	if len(request) > maxWASMRequest {
		return nil, fmt.Errorf("WASM request exceeds 4 MiB")
	}
	if err := r.store.CheckEnabled(entry.ID, entry.SHA256); err != nil {
		return nil, err
	}
	wasm, err := r.store.Asset(entry.ID, entry.SHA256, entry.Backend.Entry)
	if err != nil {
		return nil, err
	}
	runtimeConfig := wazero.NewRuntimeConfig().WithCompilationCache(r.cache).
		WithCloseOnContextDone(true).WithMemoryLimitPages(wasmMemoryPages)
	runtime := wazero.NewRuntimeWithConfig(ctx, runtimeConfig)
	defer func() { _ = runtime.Close(context.Background()) }()
	var invocation Invocation
	_ = json.Unmarshal(request, &invocation)
	uses, restricted := hostUses(ctx)
	call := &wasmCall{entry: entry, operation: operation, session: invocation.Session, host: host, uses: uses, restricted: restricted}
	if _, err := runtime.NewHostModuleBuilder("coddy").NewFunctionBuilder().
		WithFunc(call.hostCall).Export("host_call").Instantiate(ctx); err != nil {
		return nil, fmt.Errorf("instantiate WASM host: %w", err)
	}
	r.compileMu.Lock()
	compiled, err := runtime.CompileModule(ctx, wasm)
	r.compileMu.Unlock()
	if err != nil {
		return nil, fmt.Errorf("compile extension %s: %w", entry.ID, err)
	}
	module, err := runtime.InstantiateModule(ctx, compiled, wazero.NewModuleConfig().WithName(""))
	if err != nil {
		return nil, fmt.Errorf("instantiate extension %s: %w", entry.ID, err)
	}
	response, err := call.invokeGuest(ctx, module, request)
	if err != nil {
		return nil, fmt.Errorf("call extension %s: %w", entry.ID, err)
	}
	if !json.Valid(response) {
		return nil, fmt.Errorf("extension %s returned invalid JSON", entry.ID)
	}
	return json.RawMessage(response), nil
}

type wasmCall struct {
	entry      Entry
	operation  string
	session    SessionContext
	host       Host
	uses       []string
	restricted bool
}

func packWASMResult(results []uint64, err error) (uint64, error) {
	if err != nil {
		return 0, err
	}
	if len(results) != 1 {
		return 0, errors.New("WASM allocation or invocation returned no result")
	}
	return results[0], nil
}

func writeWASM(ctx context.Context, module api.Module, data []byte) (uint32, error) {
	if module == nil || module.Memory() == nil || module.ExportedFunction("coddy_alloc") == nil {
		return 0, errors.New("WASM module must export memory and coddy_alloc")
	}
	ptr, err := packWASMResult(module.ExportedFunction("coddy_alloc").Call(ctx, uint64(len(data))))
	if err != nil {
		return 0, err
	}
	if uint64(ptr) > uint64(^uint32(0)) || !module.Memory().Write(uint32(ptr), data) {
		return 0, errors.New("WASM allocation is outside guest memory")
	}
	return uint32(ptr), nil
}

func readWASM(module api.Module, packed uint64) ([]byte, error) {
	ptr, size := uint32(packed&0xffffffff), uint32(packed>>32)
	if size > maxWASMResponse {
		return nil, fmt.Errorf("WASM response exceeds 8 MiB")
	}
	data, ok := module.Memory().Read(ptr, size)
	if !ok {
		return nil, errors.New("WASM response is outside guest memory")
	}
	return append([]byte(nil), data...), nil
}

func (c *wasmCall) invokeGuest(ctx context.Context, module api.Module, request []byte) ([]byte, error) {
	if module == nil || module.ExportedFunction("coddy_invoke") == nil {
		return nil, errors.New("WASM module must export coddy_invoke")
	}
	ptr, err := writeWASM(ctx, module, request)
	if err != nil {
		return nil, err
	}
	packed, err := packWASMResult(module.ExportedFunction("coddy_invoke").Call(ctx, uint64(ptr), uint64(len(request))))
	if err != nil {
		return nil, err
	}
	return readWASM(module, packed)
}

func (c *wasmCall) hostCall(ctx context.Context, module api.Module, ptr, size uint32) uint64 {
	response := HostResponse{}
	if module == nil || module.Memory() == nil {
		return 0
	}
	if size > maxWASMRequest {
		response.Error = &HostError{Code: "request_too_large", Message: "host request exceeds 4 MiB"}
	} else if data, ok := module.Memory().Read(ptr, size); !ok {
		response.Error = &HostError{Code: "invalid_memory", Message: "host request is outside guest memory"}
	} else {
		var request HostRequest
		if err := json.Unmarshal(data, &request); err != nil {
			response.Error = &HostError{Code: "invalid_request", Message: "host request must be JSON"}
		} else if request.Extension != "" && request.Extension != c.entry.ID {
			response.Error = &HostError{Code: "permission_denied", Message: "cannot call the host as another extension"}
		} else if !c.entry.AllowsHostOperation(request.Operation) {
			response.Error = &HostError{Code: "permission_denied", Message: "host operation is not granted: " + request.Operation}
		} else if c.restricted && !operationInUses(request.Operation, c.uses) {
			response.Error = &HostError{Code: "permission_denied", Message: "host operation is not granted to this tool: " + request.Operation}
		} else if c.host == nil {
			response.Error = &HostError{Code: "unavailable", Message: "host API is unavailable"}
		} else {
			request.Extension = c.entry.ID
			if request.SessionID == "" {
				request.SessionID = c.session.ID
			}
			result, err := c.host.Call(ctx, request)
			if err != nil {
				response.Error = &HostError{Code: "host_error", Message: err.Error()}
			} else {
				response.Data = result
			}
		}
	}
	encoded, err := json.Marshal(response)
	if err != nil {
		encoded = []byte(`{"error":{"code":"internal","message":"cannot encode host response"}}`)
	}
	ptr, err = writeWASM(ctx, module, encoded)
	if err != nil {
		return 0
	}
	return uint64(ptr) | uint64(len(encoded))<<32
}
