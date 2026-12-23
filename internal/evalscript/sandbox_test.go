package evalscript

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func sandboxCallback(context.Context, string, json.RawMessage) (json.RawMessage, error) {
	return json.RawMessage(`null`), nil
}

func TestSandboxModuleIsolation(t *testing.T) {
	const secret = "evalscript-host-secret-not-for-wasi"
	t.Setenv("EVALSCRIPT_SANDBOX_SECRET", secret)
	dir := t.TempDir()
	secretPath := filepath.Join(dir, "secret.txt")
	if err := os.WriteFile(secretPath, []byte(secret), 0600); err != nil {
		t.Fatal(err)
	}
	writePath := filepath.Join(dir, "written.txt")
	paths, err := json.Marshal([]string{secretPath, writePath})
	if err != nil {
		t.Fatal(err)
	}
	code := fmt.Sprintf(`
const [secretPath, writePath] = JSON.parse(%q);
const os = await import('qjs:os');
const std = await import('qjs:std');
let plainOS = false, plainStd = false;
try { await import('os'); plainOS = true; } catch (_) {}
try { await import('std'); plainStd = true; } catch (_) {}
const fd = os.open(secretPath, os.O_RDONLY);
if (fd >= 0) os.close(fd);
const writer = os.open(writePath, os.O_WRONLY | os.O_CREAT);
if (writer >= 0) os.close(writer);
return {
  file: std.loadFile(secretPath),
  fd,
  writer,
  secret: std.getenv('EVALSCRIPT_SANDBOX_SECRET') ?? null,
  environment: std.getenviron(),
  plainOS,
  plainStd,
  exec: typeof os.exec,
  socket: typeof os.socket,
  fetch: typeof globalThis.fetch,
  websocket: typeof globalThis.WebSocket
};`, string(paths))
	got, err := Run(t.Context(), code, sandboxCallback)
	if err != nil {
		t.Fatal(err)
	}
	var result struct {
		File        *string           `json:"file"`
		FD          int               `json:"fd"`
		Writer      int               `json:"writer"`
		Secret      *string           `json:"secret"`
		Environment map[string]string `json:"environment"`
		PlainOS     bool              `json:"plainOS"`
		PlainStd    bool              `json:"plainStd"`
		Exec        string            `json:"exec"`
		Socket      string            `json:"socket"`
		Fetch       string            `json:"fetch"`
		WebSocket   string            `json:"websocket"`
	}
	if err := json.Unmarshal(got, &result); err != nil {
		t.Fatalf("decode result %s: %v", got, err)
	}
	if result.File != nil || result.FD >= 0 || result.Writer >= 0 || result.Secret != nil || len(result.Environment) != 0 {
		t.Errorf("host data or filesystem accessible: %s", got)
	}
	if result.Exec != "undefined" || result.Socket != "undefined" || result.Fetch != "undefined" || result.WebSocket != "undefined" {
		t.Errorf("process or network API exposed: %s", got)
	}
	if result.PlainOS || result.PlainStd {
		t.Errorf("unexpected plain module import: %s", got)
	}
	if _, err := os.Stat(writePath); !os.IsNotExist(err) {
		t.Errorf("guest created host file or stat failed: %v", err)
	}
}

func TestSandboxGuestExitDoesNotExitHost(t *testing.T) {
	_, err := Run(t.Context(), `const std = await import('qjs:std'); std.exit(0); return null`, sandboxCallback)
	if err == nil {
		t.Fatal("guest exit unexpectedly succeeded")
	}
}

func TestSandboxSleepIsBounded(t *testing.T) {
	const childEnv = "EVALSCRIPT_SLEEP_TEST_CHILD"
	if os.Getenv(childEnv) == "1" {
		// Even a warm WASM module can take more than 500 ms to instantiate
		// under -race. Start the sleep budget at the guest's marker instead.
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		called := make(chan *time.Timer, 1)
		_, err := Run(ctx, `const os = await import('qjs:os'); await tools.call('mark', {}); os.sleep(3600000); return null`, func(context.Context, string, json.RawMessage) (json.RawMessage, error) {
			called <- time.AfterFunc(500*time.Millisecond, cancel)
			return json.RawMessage(`null`), nil
		})
		select {
		case timer := <-called:
			timer.Stop()
		default:
			t.Fatalf("sleep probe did not reach its call: %v", err)
		}
		if err != nil && !errors.Is(err, context.Canceled) {
			t.Fatalf("sleep probe: %v", err)
		}
		return
	}
	// Bound the entire child, including cold compilation and initialization.
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestSandboxSleepIsBounded$", "-test.v")
	cmd.Env = append(os.Environ(), childEnv+"=1")
	output, err := cmd.CombinedOutput()
	if ctx.Err() != nil {
		t.Fatalf("guest sleep blocked the host: %v\n%s", ctx.Err(), output)
	}
	if err != nil {
		t.Fatalf("sleep probe failed: %v\n%s", err, output)
	}
}
