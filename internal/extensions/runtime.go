package extensions

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/api"
	"github.com/tetratelabs/wazero/imports/wasi_snapshot_preview1"
)

const (
	maxWASMRequest  = 4 << 20
	maxWASMResponse = 8 << 20
	wasmMemoryPages = 1024
)

// wasiModule is the name WASI preview 1 is imported under.
const wasiModule = "wasi_snapshot_preview1"

// maxGuestLog is how much of what a guest wrote to its standard streams the
// host keeps to say why a module died.
const maxGuestLog = 4 << 10

// warnDeniedInterval is how often denials of one extension reach the log:
// the first warning is written at once, the denials inside the interval are
// counted and folded into the next warning as "suppressed".
const warnDeniedInterval = time.Second

// maxDeniedOperation is how many bytes of a guest's operation a warning keeps.
const maxDeniedOperation = 128

// runnableBackend reports whether the runtime may call entry's backend: a
// wazero module on ABI 1, on an API this Coddy speaks.
func runnableBackend(entry Entry) bool {
	return supportedAPI(entry.API) && entry.API >= 2 && entry.Backend.Type == "wazero" && entry.Backend.ABI == 1
}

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
	log   atomic.Pointer[slog.Logger]
	store *Store
	cache wazero.CompilationCache

	// compileMu serializes compilation over the shared cache directory.
	compileMu sync.Mutex

	// loadMu serializes loading a backend; mu guards guests and closed.
	loadMu sync.Mutex
	loads  sync.WaitGroup
	mu     sync.Mutex
	guests map[string]*guest
	closed bool

	// denied bounds the flood to one warning per warnDeniedInterval per
	// extension and counts the suppressed ones; deniedMu guards the map.
	deniedMu sync.Mutex
	denied   map[string]deniedLog
}

// deniedLog is the suppression state of one extension's denial warnings.
type deniedLog struct {
	at         time.Time
	suppressed uint64
}

// SetLogger routes host policy warnings to the server's log.
func (r *Runtime) SetLogger(log *slog.Logger) { r.log.Store(log) }

func (r *Runtime) warnDenied(ctx context.Context, id, operation string) {
	now := time.Now()
	r.deniedMu.Lock()
	if r.denied == nil {
		r.denied = make(map[string]deniedLog)
	}
	d := r.denied[id]
	if now.Sub(d.at) < warnDeniedInterval {
		d.suppressed++
		r.denied[id] = d
		r.deniedMu.Unlock()
		return
	}
	suppressed := d.suppressed
	r.denied[id] = deniedLog{at: now}
	r.deniedMu.Unlock()
	log := r.log.Load()
	if log == nil {
		log = slog.Default()
	}
	// The operation comes from the guest; keep it bounded and omit payloads.
	attrs := []any{"extension", deniedLogText(id), "operation", deniedLogText(operation)}
	if suppressed > 0 {
		attrs = append(attrs, "suppressed", suppressed)
	}
	log.WarnContext(ctx, "extension host operation denied", attrs...)
}

// deniedLogText makes a guest-controlled string safe for one log attribute:
// the bound lands on a rune boundary so no UTF-8 sequence is cut, then
// control characters are dropped so it cannot forge a log entry. Truncating
// first keeps the scan of a guest's payload bounded by maxDeniedOperation.
func deniedLogText(s string) string {
	if len(s) > maxDeniedOperation {
		end := maxDeniedOperation
		for end > 0 && !utf8.RuneStart(s[end]) {
			end--
		}
		s = s[:end] + "..."
	}
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, s)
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
	r.mu.Lock()
	r.closed = true
	guests := r.guests
	r.guests = nil
	r.mu.Unlock()
	// A guest closes by itself once its calls in flight return, which a
	// running service may hold up to its restart: closing a runtime under a
	// live call would end that call with an error.
	done := make(chan error, 1)
	go func() { //nolint:gosec // G118: cache teardown outlives the caller's request.
		r.loads.Wait()
		var retired sync.WaitGroup
		for _, g := range guests {
			retired.Add(1)
			go func() {
				defer retired.Done()
				g.closeWhenIdle()
			}()
		}
		retired.Wait()
		done <- r.cache.Close(context.Background())
	}()
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (r *Runtime) Invoke(ctx context.Context, entry Entry, operation string, payload any, host Host) (json.RawMessage, error) {
	if !runnableBackend(entry) {
		return nil, fmt.Errorf("extension %s has no supported WASM backend", entry.ID)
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
	if !runnableBackend(entry) {
		return nil, fmt.Errorf("extension %s has no supported WASM backend", entry.ID)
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
	if entry.API >= 3 {
		return r.invokeGuest(ctx, entry, operation, request, r.liveHost(entry, host, nil))
	}
	wasm, err := r.store.EnabledAsset(entry.ID, entry.SHA256, entry.Backend.Entry)
	if err != nil {
		return nil, err
	}
	runtimeConfig := wazero.NewRuntimeConfig().WithCompilationCache(r.cache).
		WithCloseOnContextDone(true).WithMemoryLimitPages(wasmMemoryPages)
	runtime := wazero.NewRuntimeWithConfig(ctx, runtimeConfig)
	defer func() { _ = runtime.Close(context.Background()) }()
	call := r.newWasmCall(entry, operation, request, ctx, host)
	if _, err := runtime.NewHostModuleBuilder("coddy").NewFunctionBuilder().
		WithFunc(call.hostCall).Export("host_call").Instantiate(ctx); err != nil {
		return nil, fmt.Errorf("instantiate WASM host: %w", err)
	}
	compiled, err := r.compileGuest(ctx, runtime, entry, wasm)
	if err != nil {
		return nil, err
	}
	log := &guestLog{}
	module, err := instantiateGuest(ctx, runtime, entry, compiled, "", log)
	if err != nil {
		return nil, fmt.Errorf("instantiate extension %s: %w", entry.ID, err)
	}
	response, err := call.invokeGuest(ctx, module, request)
	return guestResponse(entry, response, err, log)
}

// compileGuest compiles the backend of entry in runtime and gives the runtime
// WASI preview 1 when the module imports it.
func (r *Runtime) compileGuest(ctx context.Context, runtime wazero.Runtime, entry Entry, wasm []byte) (wazero.CompiledModule, error) {
	r.compileMu.Lock()
	compiled, err := runtime.CompileModule(ctx, wasm)
	r.compileMu.Unlock()
	if err != nil {
		return nil, fmt.Errorf("compile extension %s: %w", entry.ID, err)
	}
	if err := provideWASI(ctx, runtime, compiled); err != nil {
		return nil, fmt.Errorf("instantiate extension %s: %w", entry.ID, err)
	}
	return compiled, nil
}

// provideWASI gives a runtime WASI preview 1 when the compiled module imports
// it. A module built from a real toolchain does; the hand-written fixtures
// import nothing but the host call. Once per runtime: wazero refuses a second
// host module of that name.
func provideWASI(ctx context.Context, runtime wazero.Runtime, compiled wazero.CompiledModule) error {
	if !importsModule(compiled, wasiModule) {
		return nil
	}
	if _, err := wasi_snapshot_preview1.Instantiate(ctx, runtime); err != nil {
		return fmt.Errorf("instantiate WASI: %w", err)
	}
	return nil
}

// instantiateGuest instantiates a compiled backend with what its API needs. A
// backend on API 3 gets the system clocks: wazero's are fake by default and
// advance by a millisecond on every reading, so time would barely pass for the
// guest. What the guest writes to its standard streams through WASI goes to
// log, which may be nil.
func instantiateGuest(ctx context.Context, runtime wazero.Runtime, entry Entry, compiled wazero.CompiledModule, name string, log io.Writer) (api.Module, error) {
	config := wazero.NewModuleConfig().WithName(name).WithStdout(log).WithStderr(log)
	if entry.API >= 3 {
		config = config.WithSysWalltime().WithSysNanotime()
	}
	return runtime.InstantiateModule(ctx, compiled, config)
}

// initializeGuest runs _initialize when the module exports it. A reactor,
// such as a Go program built for wasip1, starts its runtime there and refuses
// to work without it.
func initializeGuest(ctx context.Context, module api.Module) error {
	initialize := module.ExportedFunction("_initialize")
	if initialize == nil {
		return nil
	}
	if _, err := initialize.Call(ctx); err != nil {
		_ = module.Close(context.Background())
		return fmt.Errorf("initialize: %w", err)
	}
	return nil
}

// guestResponse is the one way a guest's answer leaves the runtime: a JSON
// document, or an error that carries what the guest printed before it died.
func guestResponse(entry Entry, response []byte, err error, log *guestLog) (json.RawMessage, error) {
	if err != nil {
		if output := log.tail(); output != "" {
			return nil, fmt.Errorf("call extension %s: %w; guest output: %s", entry.ID, err, output)
		}
		return nil, fmt.Errorf("call extension %s: %w", entry.ID, err)
	}
	if !json.Valid(response) {
		return nil, fmt.Errorf("extension %s returned invalid JSON", entry.ID)
	}
	return json.RawMessage(response), nil
}

// guestLog keeps the last of what a guest wrote to its standard streams. A Go
// guest prints a panic and its stack trace there before it exits, and without
// this tail the host could say only that the module died with an exit code.
type guestLog struct {
	mu   sync.Mutex
	data []byte
}

func (l *guestLog) Write(data []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.data = append(l.data, data...)
	if len(l.data) > maxGuestLog {
		l.data = append(l.data[:0], l.data[len(l.data)-maxGuestLog:]...)
	}
	return len(data), nil
}

func (l *guestLog) tail() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return string(l.data)
}

// importsModule reports whether the compiled module imports a function from
// the named module.
func importsModule(compiled wazero.CompiledModule, name string) bool {
	for _, imported := range compiled.ImportedFunctions() {
		if module, _, isImport := imported.Import(); isImport && module == name {
			return true
		}
	}
	return false
}

type wasmCall struct {
	runtime    *Runtime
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
	response, readErr := readWASM(module, packed)
	if free := module.ExportedFunction("coddy_free"); free != nil {
		freeCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		_, _ = free.Call(freeCtx, uint64(uint32(packed))) //nolint:gosec // G115: the ABI packs the pointer into the low 32 bits.
		cancel()
	}
	return response, readErr
}

func (c *wasmCall) hostCall(ctx context.Context, module api.Module, ptr, size uint32) uint64 {
	return writeHostResponse(ctx, module, c.answer(ctx, module, ptr, size))
}

// answer is the host call without its delivery into the guest.
func (c *wasmCall) answer(ctx context.Context, module api.Module, ptr, size uint32) HostResponse {
	response := HostResponse{}
	if module == nil || module.Memory() == nil {
		response.Error = &HostError{Code: "unavailable", Message: "guest memory is unavailable"}
		return response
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
			c.runtime.warnDenied(ctx, c.entry.ID, request.Operation)
			response.Error = &HostError{Code: "permission_denied", Message: "host operation is not granted: " + request.Operation}
		} else if c.restricted && !operationInUses(request.Operation, c.uses) {
			c.runtime.warnDenied(ctx, c.entry.ID, request.Operation)
			response.Error = &HostError{Code: "permission_denied", Message: "host operation is not granted to this tool: " + request.Operation}
		} else if c.host == nil {
			response.Error = &HostError{Code: "unavailable", Message: "host API is unavailable"}
		} else {
			request.Extension = c.entry.ID
			if request.SessionID == "" {
				request.SessionID = c.session.ID
			}
			result, err := c.host.Call(withCallingEntry(ctx, c.entry), request)
			if err != nil {
				response.Error = hostCallError(err)
			} else {
				response.Data = result
			}
		}
	}
	return response
}

// HostCallError is why the host refused or failed a call, with a code a guest
// can branch on. The message is for a person. Any other error reaches the
// guest as host_error.
type HostCallError struct {
	Code    string
	Message string
}

func (e *HostCallError) Error() string { return e.Code + ": " + e.Message }

func hostCallError(err error) *HostError {
	var refused *HostCallError
	if errors.As(err, &refused) {
		return &HostError{Code: refused.Code, Message: refused.Message}
	}
	return &HostError{Code: "host_error", Message: err.Error()}
}

// A process-local generation also catches disable and re-enable that both
// finish before a guest next calls the host. The disk check still covers
// changes made by another process or outside Store.
var hostGenerations sync.Map // extensionRunKey -> *atomic.Bool

// liveHost guards the last dispatch, including custom hosts that do not use
// LocalHost. It uses the installed manifest, not just the invocation snapshot.
func (r *Runtime) liveHost(entry Entry, host Host, revoke context.CancelFunc) Host {
	s := r.store
	if host == nil {
		return nil
	}
	value, _ := hostGenerations.LoadOrStore(extensionRunKey{s.dir, entry.ID}, new(atomic.Bool))
	generation := value.(*atomic.Bool)
	var invalid atomic.Bool
	unavailable := func() (json.RawMessage, error) {
		invalid.Store(true)
		if revoke != nil {
			revoke()
		}
		return nil, &HostCallError{Code: "permission_denied", Message: ErrUnavailable.Error()}
	}
	return HostFunc(func(ctx context.Context, request HostRequest) (json.RawMessage, error) {
		if invalid.Load() || generation.Load() {
			return unavailable()
		}
		current, err := s.enabledEntry(entry.ID, entry.SHA256)
		if err != nil || generation.Load() {
			return unavailable()
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if !current.AllowsHostOperation(request.Operation) {
			r.warnDenied(ctx, current.ID, request.Operation)
			return nil, &HostCallError{Code: "permission_denied", Message: "host operation is not granted: " + request.Operation}
		}
		ctx = withCallingEntry(ctx, current)
		return host.Call(context.WithValue(ctx, authorizedStoreKey{}, s.dir), request)
	})
}

// authorizedStoreKey identifies a store that has already admitted this host
// dispatch. LocalHost can use the verified entry in that same dispatch.
type authorizedStoreKey struct{}

func (s *Store) authorizedHostCall(ctx context.Context) bool {
	dir, _ := ctx.Value(authorizedStoreKey{}).(string)
	return dir == s.dir
}

// callingEntryKey carries the package a host call was made from to the host.
// The request names only the extension id, and what a call may do depends on
// the API of the package it was made from.
type callingEntryKey struct{}

func withCallingEntry(ctx context.Context, entry Entry) context.Context {
	return context.WithValue(ctx, callingEntryKey{}, entry)
}

// callingEntry is the package the host call being served was made from.
func callingEntry(ctx context.Context) (Entry, bool) {
	entry, ok := ctx.Value(callingEntryKey{}).(Entry)
	return entry, ok
}

// writeHostResponse hands a host response to the guest through its allocator,
// as a pointer and a size packed into one value. Zero is a host that has
// nothing to hand over.
func writeHostResponse(ctx context.Context, module api.Module, response HostResponse) uint64 {
	encoded, err := json.Marshal(response)
	if err != nil {
		encoded = []byte(`{"error":{"code":"internal","message":"cannot encode host response"}}`)
	}
	ptr, err := writeWASM(ctx, module, encoded)
	if err != nil {
		return 0
	}
	return uint64(ptr) | uint64(len(encoded))<<32
}
