package extensions

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/EvilFreelancer/coddy-agent/internal/platform"
)

// goTool is the go binary of the toolchain this repository builds with: the
// go on PATH answers for it with "go env GOROOT".
func goTool() (string, error) {
	onPath, err := exec.LookPath("go")
	if err != nil {
		return "", fmt.Errorf("no Go toolchain on PATH to build the test backend: %w", err)
	}
	root, err := exec.Command(onPath, "env", "GOROOT").Output()
	if err != nil {
		return "", fmt.Errorf("go env GOROOT: %w", err)
	}
	goBin := filepath.Join(strings.TrimSpace(string(root)), "bin", "go")
	if runtime.GOOS == "windows" {
		goBin += ".exe"
	}
	return goBin, nil
}

// goGuestWASM compiles testdata/guest, a backend written in Go, to WASM once
// for the test binary, with the toolchain the repository builds with.
var goGuestWASM = sync.OnceValues(func() ([]byte, error) {
	goBin, err := goTool()
	if err != nil {
		return nil, err
	}
	dir := filepath.Join(os.TempDir(), "coddy-extension-test-guest-"+runtime.Version())
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	output := filepath.Join(dir, "guest.wasm")
	command := exec.Command(goBin, "build", "-buildmode=c-shared", "-ldflags=-s -w", "-o", output, ".")
	command.Dir = "testdata/guest"
	command.Env = append(os.Environ(), "GOTOOLCHAIN=local", "GOOS=wasip1", "GOARCH=wasm", "CGO_ENABLED=0", "GOWORK=off", "GOFLAGS=")
	platform.AdaptCommand(command)
	if out, err := command.CombinedOutput(); err != nil {
		return nil, fmt.Errorf("build the Go guest: %v: %s", err, out)
	}
	return os.ReadFile(output)
})

const goGuestManifest = `{"api":3,"id":"goguest","name":"Go Guest","version":"1","backend":{"type":"wazero","entry":"backend.wasm","abi":1},"permissions":["channels.serve","blobs","kv","messages.transform"],"contributes":{"message_transform":true}}`

// goGuestHome is one Coddy home with the Go backend installed and enabled,
// made once for the test binary. Compiling a module that came from a real
// toolchain takes about a second cold, and the compilation cache belongs to
// the home, so every test after the first loads the backend in milliseconds.
// TestMain removes it.
var goGuestHomeDir string

var goGuestHome = sync.OnceValues(func() (string, error) {
	wasm, err := goGuestWASM()
	if err != nil {
		return "", err
	}
	home, err := os.MkdirTemp("", "coddy-goguest-")
	if err != nil {
		return "", err
	}
	goGuestHomeDir = home
	store := NewStore(home)
	row, err := store.Install(zipFiles(map[string]string{"manifest.json": goGuestManifest, "backend.wasm": string(wasm)}))
	if err != nil {
		return "", err
	}
	_, err = store.SetEnabled(row.ID, row.SHA256, true)
	return home, err
})

func zipFiles(files map[string]string) []byte {
	var buffer bytes.Buffer
	writer := zip.NewWriter(&buffer)
	for name, body := range files {
		entry, _ := writer.Create(name)
		_, _ = entry.Write([]byte(body))
	}
	_ = writer.Close()
	return buffer.Bytes()
}

func TestMain(m *testing.M) {
	code := m.Run()
	if goGuestHomeDir != "" {
		_ = os.RemoveAll(goGuestHomeDir)
	}
	os.Exit(code)
}

// goGuestRuntime is a runtime over the shared home, the backend installed in
// it, and the home itself.
func goGuestRuntime(t *testing.T) (*Runtime, Entry, string) {
	t.Helper()
	home, err := goGuestHome()
	if err != nil {
		t.Fatal(err)
	}
	runtime, err := NewRuntime(home)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = runtime.Close(context.Background()) })
	entries, err := runtime.store.List()
	if err != nil || len(entries) != 1 {
		t.Fatalf("installed backends: %v %v", entries, err)
	}
	return runtime, entries[0], home
}

// guestAnswer is what the test backend answers: its own fields, or the
// envelopes of the host calls it made.
type guestAnswer struct {
	OK        bool              `json:"ok"`
	Error     string            `json:"error"`
	Instance  int               `json:"instance"`
	Payload   json.RawMessage   `json:"payload"`
	GuestMS   int64             `json:"guest_ms"`
	Started   int64             `json:"started_ms"`
	Host      guestHostAnswer   `json:"host"`
	Results   []guestHostAnswer `json:"results"`
	Ticks     int               `json:"ticks"`
	Cancelled bool              `json:"cancelled"`
}

// guestHostAnswer is the envelope a host call comes back in.
type guestHostAnswer struct {
	Data  json.RawMessage `json:"data"`
	Error *struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

func (a guestHostAnswer) code() string {
	if a.Error == nil {
		return ""
	}
	return a.Error.Code
}

func callGoGuest(t *testing.T, ctx context.Context, runtime *Runtime, entry Entry, operation string, payload any, host Host) guestAnswer {
	t.Helper()
	response, err := runtime.Invoke(ctx, entry, operation, payload, host)
	if err != nil {
		t.Fatalf("%s: %v", operation, err)
	}
	var result guestAnswer
	if err := json.Unmarshal(response, &result); err != nil {
		t.Fatalf("%s answered %s: %v", operation, response, err)
	}
	return result
}

func TestGoGuestStatelessCallsRunOnFreshInstancesOfOneBackend(t *testing.T) {
	runtime, entry, _ := goGuestRuntime(t)
	for call := 1; call <= 3; call++ {
		result := callGoGuest(t, context.Background(), runtime, entry, "test.echo", map[string]any{"call": call}, nil)
		if !result.OK || result.Instance != 1 || string(result.Payload) != fmt.Sprintf(`{"call":%d}`, call) {
			t.Fatalf("call %d: %+v", call, result)
		}
	}
	// One backend is loaded for all of them: the module was compiled once and
	// each call got an instance of it.
	runtime.mu.Lock()
	defer runtime.mu.Unlock()
	if len(runtime.guests) != 1 {
		t.Fatalf("loaded backends: %d, want 1", len(runtime.guests))
	}
}

func TestGoGuestServesConcurrentCalls(t *testing.T) {
	runtime, entry, _ := goGuestRuntime(t)
	var failed atomic.Int32
	var group sync.WaitGroup
	for worker := 0; worker < 8; worker++ {
		group.Add(1)
		go func(worker int) {
			defer group.Done()
			for call := 0; call < 5; call++ {
				response, err := runtime.Invoke(context.Background(), entry, "test.echo", map[string]any{"worker": worker}, nil)
				var result struct {
					Instance int `json:"instance"`
				}
				if err != nil || json.Unmarshal(response, &result) != nil || result.Instance != 1 {
					t.Logf("worker %d: %s %v", worker, response, err)
					failed.Add(1)
					return
				}
			}
		}(worker)
	}
	group.Wait()
	if failed.Load() != 0 {
		t.Fatalf("%d calls failed", failed.Load())
	}
}

func TestGoGuestHostCallsCrossInstancesOfOneExtension(t *testing.T) {
	runtime, entry, home := goGuestRuntime(t)
	host := &LocalHost{Home: home}
	first := callGoGuest(t, context.Background(), runtime, entry, "test.host", map[string]any{"calls": []map[string]any{
		{"operation": "time.now"},
		{"operation": "blob.create", "data": map[string]any{"name": "../../etc/passwd", "mime": "text/plain; charset=utf-8"}},
		{"operation": "sessions.read"},
	}}, host)
	if len(first.Results) != 3 {
		t.Fatalf("results: %+v", first)
	}
	var now struct {
		UnixMS int64 `json:"unix_ms"`
	}
	if err := json.Unmarshal(first.Results[0].Data, &now); err != nil || first.Results[0].code() != "" || now.UnixMS == 0 {
		t.Fatalf("time.now: %+v %v", first.Results[0], err)
	}
	var created struct {
		Handle string `json:"handle"`
	}
	if err := json.Unmarshal(first.Results[1].Data, &created); err != nil || !strings.HasPrefix(created.Handle, "blob_") {
		t.Fatalf("blob.create: %+v %v", first.Results[1], err)
	}
	if first.Results[2].code() != "permission_denied" {
		t.Fatalf("sessions.read: %+v", first.Results[2])
	}

	// The handle is good on the next instance of the same extension, and the
	// body crosses in chunks: no call carries more than 2 MiB.
	chunk := bytes.Repeat([]byte("coddy "), 1<<17) // 1 MiB
	encode := func(data []byte) string { return base64.StdEncoding.EncodeToString(data) }
	second := callGoGuest(t, context.Background(), runtime, entry, "test.host", map[string]any{"calls": []map[string]any{
		{"operation": "blob.write", "data": map[string]any{"handle": created.Handle, "offset": 0, "base64": encode(chunk)}},
		{"operation": "blob.write", "data": map[string]any{"handle": created.Handle, "offset": len(chunk), "base64": encode(chunk)}},
		{"operation": "blob.stat", "data": map[string]any{"handle": created.Handle}},
		{"operation": "blob.read", "data": map[string]any{"handle": created.Handle, "offset": len(chunk), "limit": 6}},
		{"operation": "blob.release", "data": map[string]any{"handle": created.Handle}},
		{"operation": "blob.stat", "data": map[string]any{"handle": created.Handle}},
	}}, host)
	results := second.Results
	if len(results) != 6 {
		t.Fatalf("results: %+v", second)
	}
	for _, index := range []int{0, 1} {
		var written struct {
			Size int64 `json:"size"`
		}
		if err := json.Unmarshal(results[index].Data, &written); err != nil || written.Size != int64((index+1)*len(chunk)) {
			t.Fatalf("write %d: %+v %v", index, results[index], err)
		}
	}
	var stat struct {
		Size     int64  `json:"size"`
		Name     string `json:"name"`
		MIME     string `json:"mime"`
		Attached bool   `json:"attached"`
	}
	if err := json.Unmarshal(results[2].Data, &stat); err != nil || stat.Size != int64(2*len(chunk)) || stat.Name != "passwd" || stat.MIME != "text/plain" || stat.Attached {
		t.Fatalf("stat: %+v %v", results[2], err)
	}
	var read struct {
		Base64 string `json:"base64"`
	}
	if err := json.Unmarshal(results[3].Data, &read); err != nil || read.Base64 != encode([]byte("coddy ")) {
		t.Fatalf("read: %+v %v", results[3], err)
	}
	if string(results[4].Data) != `{"ok":true}` {
		t.Fatalf("release: %+v", results[4])
	}
	if results[5].code() != "not_found" {
		t.Fatalf("stat after release: %+v", results[5])
	}
	if _, err := os.Stat(filepath.Join(home, "extension-data", "goguest", "blobs", created.Handle)); !os.IsNotExist(err) {
		t.Fatalf("a released blob is still on disk: %v", err)
	}
}

func TestGoGuestClockIsTheSystemClock(t *testing.T) {
	runtime, entry, home := goGuestRuntime(t)
	started := time.Now()
	result := callGoGuest(t, context.Background(), runtime, entry, "test.sleep", map[string]any{"ms": 120}, &LocalHost{Home: home})
	if elapsed := time.Since(started); elapsed < 110*time.Millisecond {
		t.Fatalf("the call took %v: the guest's sleep did not wait", elapsed)
	}
	// Wazero's default clock advances by a millisecond per reading, so a guest
	// on it would report a few milliseconds and return at once.
	if result.GuestMS < 110 {
		t.Fatalf("the guest's clock measured %d ms of its own 120 ms sleep", result.GuestMS)
	}
	if drift := result.Started - started.UnixMilli(); drift < -50 || drift > 5000 {
		t.Fatalf("the guest's wall clock is %d ms from the host's", drift)
	}
	var slept struct {
		Cancelled bool `json:"cancelled"`
	}
	if err := json.Unmarshal(result.Host.Data, &slept); err != nil || result.Host.code() != "" || slept.Cancelled {
		t.Fatalf("time.sleep: %+v %v", result.Host, err)
	}
}

func TestGoGuestPanicSaysWhyAndLeavesTheBackendLoaded(t *testing.T) {
	runtime, entry, _ := goGuestRuntime(t)
	_, err := runtime.Invoke(context.Background(), entry, "test.panic", nil, nil)
	if err == nil || !strings.Contains(err.Error(), "guest boom") {
		t.Fatalf("a panicking guest reported %v, want its panic in the error", err)
	}
	result := callGoGuest(t, context.Background(), runtime, entry, "test.echo", nil, nil)
	if !result.OK {
		t.Fatalf("the backend stopped serving after one instance died: %+v", result)
	}
}

func TestGoGuestServiceRunsLongAndEndsOnStop(t *testing.T) {
	runtime, entry, home := goGuestRuntime(t)
	var nows atomic.Int32
	host := HostFunc(func(ctx context.Context, request HostRequest) (json.RawMessage, error) {
		if request.Extension != "goguest" || request.SessionID != "service-session" {
			t.Errorf("a host request came from %s in session %q", request.Extension, request.SessionID)
		}
		if request.Operation == "time.now" {
			nows.Add(1)
		}
		return (&LocalHost{Home: home}).Call(ctx, request)
	})
	var output bytes.Buffer
	service, err := runtime.NewService(entry, ServiceOptions{
		Operation: "test.serve", Session: SessionContext{ID: "service-session"},
		Payload: map[string]any{"every_ms": 5, "operation": "time.now", "ticks": 4},
		Host:    host, Output: &output,
	})
	if err != nil {
		t.Fatal(err)
	}

	// A run that ends by itself answers, on an instance of its own.
	var finished struct {
		OK       bool `json:"ok"`
		Instance int  `json:"instance"`
		Ticks    int  `json:"ticks"`
	}
	for run := 1; run <= 2; run++ {
		answer, err := service.Run(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		// Every run is an instance of its own: each counted its ticks from one.
		if err := json.Unmarshal(answer, &finished); err != nil || !finished.OK || finished.Instance != 1 || finished.Ticks != 4 {
			t.Fatalf("run %d answered %s: %v", run, answer, err)
		}
	}
	if nows.Load() != 8 {
		t.Fatalf("the host took %d calls, want 8", nows.Load())
	}
	if count := strings.Count(output.String(), "guest: serving"); count != 2 {
		t.Fatalf("what the guest printed reached the output %d times: %q", count, output.String())
	}

	// A run that does not end by itself goes on until the host stops it.
	service, err = runtime.NewService(entry, ServiceOptions{
		Operation: "test.serve", Session: SessionContext{ID: "service-session"},
		Payload: map[string]any{"every_ms": 5, "operation": "time.now"}, Host: host,
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	before := nows.Load()
	done := make(chan error, 1)
	go func() {
		_, err := service.Run(ctx)
		done <- err
	}()
	deadline := time.Now().Add(10 * time.Second)
	for nows.Load() < before+8 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if seen := nows.Load() - before; seen < 8 {
		t.Fatalf("the service made %d host calls, want at least 8", seen)
	}
	service.Stop()
	select {
	case err := <-done:
		if err == nil || !strings.Contains(err.Error(), "context canceled") {
			t.Fatalf("a stopped service returned %v, want the cancellation", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the service did not stop")
	}
	result := callGoGuest(t, context.Background(), runtime, entry, "test.echo", nil, nil)
	if !result.OK {
		t.Fatalf("the backend stopped serving after a service was stopped: %+v", result)
	}
}

func TestServiceNeedsAPI3(t *testing.T) {
	home := t.TempDir()
	entry := wasmPackage(t, home)
	runtime, err := NewRuntime(home)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = runtime.Close(context.Background()) }()
	if _, err := runtime.NewService(entry, ServiceOptions{Operation: "channel.serve"}); err == nil || !strings.Contains(err.Error(), "api 3") {
		t.Fatalf("an API 2 backend got a service: %v", err)
	}
}

func TestGoGuestTransformsMessages(t *testing.T) {
	runtime, entry, _ := goGuestRuntime(t)
	transformer, err := runtime.NewStreamTransformer(context.Background(), entry)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = transformer.Close(context.Background()) }()
	response, err := transformer.Call(context.Background(), "message.transform_delta", SessionContext{ID: "s"}, map[string]any{"delta": "hi"})
	if err != nil || string(response) != `{"patches":[]}` {
		t.Fatalf("transform: %s %v", response, err)
	}
}

func TestDisabledCachedGoGuestIsRejected(t *testing.T) {
	runtime, entry, _ := goGuestRuntime(t)
	callGoGuest(t, context.Background(), runtime, entry, "test.echo", nil, nil)
	if _, err := runtime.store.SetEnabled(entry.ID, entry.SHA256, false); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = runtime.store.SetEnabled(entry.ID, entry.SHA256, true) })
	if _, err := runtime.Invoke(context.Background(), entry, "test.echo", nil, nil); err == nil {
		t.Fatal("disabled cached backend still answered")
	}
}
