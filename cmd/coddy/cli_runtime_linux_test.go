//go:build cli && linux && !android

package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/EvilFreelancer/coddy-agent/external/httpserver"
	"github.com/EvilFreelancer/coddy-agent/internal/localipc"
	"github.com/EvilFreelancer/coddy-agent/internal/platform"
	"github.com/EvilFreelancer/coddy-agent/internal/serve"
	"github.com/cucumber/godog"
	"golang.org/x/sys/unix"
)

func verifyBareConsoleAttaches(t *testing.T) {
	home, cwd := t.TempDir(), t.TempDir()
	owner, err := localipc.Claim(home)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := owner.Close(); err != nil {
			t.Error(err)
		}
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	requested := make(chan http.Header, 1)
	served := make(chan error, 1)
	defer func() {
		cancel()
		if err := <-served; err != nil {
			t.Error(err)
		}
	}()
	go func() {
		served <- owner.Serve(ctx, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/v1/models" {
				select {
				case requested <- r.Header.Clone():
				default:
				}
			}
			http.NotFound(w, r)
		}))
	}()
	done := startConsolePTY(t, ctx, home, cwd)
	var headers http.Header
	select {
	case headers = <-requested:
		cancel()
		<-done
	case result := <-done:
		// The server deliberately refuses the model list: a correct attached
		// console may therefore exit immediately after the request.
		select {
		case headers = <-requested:
		default:
			t.Fatalf("bare console quit without using its home's IPC: %v\n%s", result.err, result.output)
		}
	case <-ctx.Done():
		<-done
		t.Fatal("bare console did not request the same-home runtime's models over IPC")
	}
	if headers.Get("Authorization") != "" || headers.Get(localipc.Header) != "" {
		t.Error("application handler received credentials")
	}
	if headers.Get(httpserver.DesktopNoAuthHeader) != "1" {
		t.Error("attached console did not request private authentication mode")
	}
	if got := headers.Get(localipc.ConsoleCWDHeader); got != base64.RawURLEncoding.EncodeToString([]byte(cwd)) {
		t.Error("attached console did not pass the launch CWD")
	}
}

type consolePTYResult struct {
	err    error
	output string
}

func startConsolePTY(t *testing.T, ctx context.Context, home, cwd string, args ...string) <-chan consolePTYResult {
	t.Helper()
	if err := os.WriteFile(filepath.Join(home, "config.yaml"), []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	master, err := os.OpenFile("/dev/ptmx", os.O_RDWR, 0)
	if err != nil {
		t.Skipf("no PTY: %v", err)
	}
	t.Cleanup(func() { _ = master.Close() })
	if err := unix.IoctlSetPointerInt(int(master.Fd()), unix.TIOCSPTLCK, 0); err != nil {
		t.Fatal(err)
	}
	n, err := unix.IoctlGetInt(int(master.Fd()), unix.TIOCGPTN)
	if err != nil {
		t.Fatal(err)
	}
	slave, err := os.OpenFile(fmt.Sprintf("/dev/pts/%d", n), os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := slave.Close(); err != nil {
			t.Error(err)
		}
	}()
	bin, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	childArgs := append([]string{"-test.run=^TestBareConsoleRuntimeChild$", "--"}, args...)
	cmd := exec.CommandContext(ctx, bin, childArgs...)
	cmd.Dir = cwd
	cmd.Env = append(os.Environ(), "CODDY_TEST_BARE_CONSOLE=1", "CODDY_HOME="+home, "CODDY_CONFIG=", "CODDY_CWD=", "CODDY_REMOTE_TOKEN=must-not-be-sent", "TERM=dumb")
	cmd.Stdin, cmd.Stdout, cmd.Stderr = slave, slave, slave
	platform.AdaptCommand(cmd)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	out := make(chan string, 1)
	go func() {
		var buf bytes.Buffer
		// A PTY returns EIO instead of EOF when its last slave closes.
		_, _ = io.Copy(&buf, master)
		out <- buf.String()
	}()
	done := make(chan consolePTYResult, 1)
	go func() { done <- consolePTYResult{err: cmd.Wait(), output: <-out} }()
	return done
}

func TestConsoleRefusesKnownRuntimeWithoutUsableIPC(t *testing.T) {
	for _, tc := range []struct {
		name    string
		prepare func(*testing.T, string)
		want    string
	}{
		{"active daemon without IPC", func(t *testing.T, home string) {
			pid := os.Getpid()
			if err := serve.WriteRecord(home, serve.Record{PID: pid, WorkerPID: pid, Identity: serve.ProcessStartedAt(pid)}); err != nil {
				t.Fatal(err)
			}
		}, "has no local runtime IPC"},
		{"unsafe record", func(t *testing.T, home string) {
			if err := os.Symlink(filepath.Join(home, "absent"), filepath.Join(home, ".local-ipc.json")); err != nil {
				t.Fatal(err)
			}
		}, "local IPC failed its safety checks"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home, cwd := t.TempDir(), t.TempDir()
			tc.prepare(t, home)
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			result := <-startConsolePTY(t, ctx, home, cwd)
			if ctx.Err() != nil || result.err == nil || !strings.Contains(result.output, tc.want) {
				t.Fatalf("want refusal %q, got %v:\n%s", tc.want, result.err, result.output)
			}
		})
	}
}

func TestExplicitRemoteConsoleIgnoresLocalIPC(t *testing.T) {
	home, cwd := t.TempDir(), t.TempDir()
	if err := os.Symlink(filepath.Join(home, "absent"), filepath.Join(home, ".local-ipc.json")); err != nil {
		t.Fatal(err)
	}
	requested := make(chan http.Header, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/models" {
			select {
			case requested <- r.Header.Clone():
			default:
			}
		}
		http.NotFound(w, r)
	}))
	defer server.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	result := <-startConsolePTY(t, ctx, home, cwd, "--remote", server.URL, "--remote-token", "explicit-token")
	select {
	case got := <-requested:
		if got.Get("Authorization") != "Bearer explicit-token" || got.Get(localipc.ConsoleCWDHeader) != "" || got.Get(httpserver.DesktopNoAuthHeader) != "" {
			t.Error("explicit remote did not keep its own authentication and transport")
		}
	default:
		t.Fatalf("explicit remote never reached its server: %v\n%s", result.err, result.output)
	}
}

func TestBareConsoleAttachesToLocalRuntime(t *testing.T) {
	suite := godog.TestSuite{
		ScenarioInitializer: func(sc *godog.ScenarioContext) {
			sc.Step(`^bare Coddy uses the same home's authenticated local runtime on a terminal$`, func() error { verifyBareConsoleAttaches(t); return nil })
		},
		Options: &godog.Options{TestingT: t, Paths: []string{"../../features/cli_local_runtime.feature"}, Format: "progress"},
	}
	if suite.Run() != 0 {
		t.Fatal("local runtime console scenario failed")
	}
}

func TestBareConsoleRuntimeChild(t *testing.T) {
	if os.Getenv("CODDY_TEST_BARE_CONSOLE") != "1" {
		return
	}
	os.Args = append(os.Args[:1], os.Args[3:]...)
	main()
}
