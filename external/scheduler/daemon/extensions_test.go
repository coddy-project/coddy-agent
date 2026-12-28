//go:build scheduler

package daemon

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/extensions"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
	"github.com/cucumber/godog"
)

type scheduleCountingHandler struct {
	slog.Handler
	calls *atomic.Int64
}

func (h *scheduleCountingHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	return &scheduleCountingHandler{Handler: h.Handler.WithAttrs(attrs), calls: h.calls}
}

func (h *scheduleCountingHandler) WithGroup(name string) slog.Handler {
	return &scheduleCountingHandler{Handler: h.Handler.WithGroup(name), calls: h.calls}
}

func (h *scheduleCountingHandler) Handle(ctx context.Context, record slog.Record) error {
	if record.Message == "extension schedule finished" {
		h.calls.Add(1)
	}
	return h.Handler.Handle(ctx, record)
}

func TestExtensionSchedulesFeature(t *testing.T) {
	var home string
	var handler *scheduleCountingHandler
	var cancel context.CancelFunc
	suite := godog.TestSuite{Name: "extension_schedules", Options: &godog.Options{Format: "progress", Paths: []string{"../../../features/extension_schedules.feature"}, TestingT: t}, ScenarioInitializer: func(sc *godog.ScenarioContext) {
		sc.Before(func(ctx context.Context, _ *godog.Scenario) (context.Context, error) {
			home = t.TempDir()
			handler = &scheduleCountingHandler{Handler: slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelDebug}), calls: &atomic.Int64{}}
			return ctx, nil
		})
		sc.After(func(ctx context.Context, _ *godog.Scenario, _ error) (context.Context, error) {
			if cancel != nil {
				cancel()
			}
			return ctx, nil
		})
		sc.Step(`^an enabled extension with a one-second schedule$`, func() error {
			wasm, err := os.ReadFile(filepath.Join("..", "..", "..", "internal", "extensions", "testdata", "echo.wasm"))
			if err != nil {
				return err
			}
			manifest := `{"api":2,"id":"ticker","name":"Ticker","version":"1","permissions":["schedules.run"],"backend":{"type":"wazero","entry":"backend.wasm","abi":1},"contributes":{"schedules":[{"id":"tick","interval_seconds":1,"timeout_seconds":5,"payload":{"source":"scheduler"}}]}}`
			var archive bytes.Buffer
			writer := zip.NewWriter(&archive)
			for name, body := range map[string]string{"manifest.json": manifest, "backend.wasm": string(wasm)} {
				file, err := writer.Create(name)
				if err != nil {
					return err
				}
				if _, err := file.Write([]byte(body)); err != nil {
					return err
				}
			}
			if err := writer.Close(); err != nil {
				return err
			}
			store := extensions.NewStore(home)
			entry, err := store.Install(archive.Bytes())
			if err != nil {
				return err
			}
			_, err = store.SetEnabled(entry.ID, entry.SHA256, true)
			return err
		})
		sc.Step(`^the scheduler daemon runs the extension schedule directly$`, func() error {
			ctx, stop := context.WithCancel(context.Background())
			cancel = stop
			// The daemon can still read its config after the next scenario starts.
			scenarioHome := home
			Start(ctx, func() *config.Config {
				return &config.Config{Paths: config.Paths{Home: scenarioHome}, Scheduler: config.SchedulerConfig{Enabled: true}}
			}, slog.New(handler), t.TempDir(), &session.Manager{}, nil)
			return nil
		})
		sc.Step(`^the WASM backend finishes at least two invocations$`, func() error {
			deadline := time.Now().Add(8 * time.Second)
			for handler.calls.Load() < 2 && time.Now().Before(deadline) {
				time.Sleep(20 * time.Millisecond)
			}
			if handler.calls.Load() < 2 {
				return context.DeadlineExceeded
			}
			return nil
		})
		sc.Step(`^stopping the scheduler stops further invocations$`, func() error {
			cancel()
			cancel = nil
			stopped := handler.calls.Load()
			time.Sleep(1200 * time.Millisecond)
			if handler.calls.Load() != stopped {
				return context.Canceled
			}
			return nil
		})

		sc.Step(`^the extension package is disabled$`, func() error {
			store := extensions.NewStore(home)
			entries, err := store.List()
			if err != nil || len(entries) != 1 {
				return fmt.Errorf("extension list: %+v, %v", entries, err)
			}
			_, err = store.SetEnabled(entries[0].ID, entries[0].SHA256, false)
			return err
		})
		sc.Step(`^further invocations stop without stopping the scheduler$`, func() error {
			deadline := time.Now().Add(3 * time.Second)
			for {
				count := handler.calls.Load()
				time.Sleep(1200 * time.Millisecond)
				if handler.calls.Load() == count {
					return nil
				}
				if time.Now().After(deadline) {
					return fmt.Errorf("schedule continued after disable")
				}
			}
		})
	}}
	if suite.Run() != 0 {
		t.Fatal("extension schedules feature failed")
	}
}

// blockingScheduleInvoke is an extensionScheduleInvoke double that records how
// many invocations overlapped and blocks each invocation until the test
// releases it: the way a slow WASM call keeps its goroutine inside the invoke
// after its runner has been cancelled. cancelled closes when an invocation
// first sees its context cancelled.
type blockingScheduleInvoke struct {
	mu          sync.Mutex
	active      int
	maxActive   int
	entered     chan struct{}
	cancelled   chan struct{}
	release     chan struct{}
	releaseOnce sync.Once
	cancelOnce  sync.Once
}

func (b *blockingScheduleInvoke) releaseAll() {
	b.releaseOnce.Do(func() { close(b.release) })
}

func (b *blockingScheduleInvoke) invoke(ctx context.Context, home, cwd string, entry extensions.Entry, schedule extensions.ScheduleManifest, mgr *session.Manager, cfg *config.Config, log *slog.Logger) error {
	go func() {
		<-ctx.Done()
		b.cancelOnce.Do(func() { close(b.cancelled) })
	}()
	b.mu.Lock()
	b.active++
	if b.active > b.maxActive {
		b.maxActive = b.active
	}
	b.mu.Unlock()
	b.entered <- struct{}{}
	<-b.release
	b.mu.Lock()
	b.active--
	b.mu.Unlock()
	return nil
}

// installScheduleExtension replaces the "ticker" package in home with one
// whose backend bytes carry the given version, so the same schedule id comes
// out of ListSchedules under a new package digest.
func installScheduleExtension(t *testing.T, home, version string) {
	t.Helper()
	store := extensions.NewStore(home)
	if err := store.Remove("ticker"); err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	manifest := `{"api":2,"id":"ticker","name":"Ticker","version":"1","permissions":["schedules.run"],"backend":{"type":"wazero","entry":"backend.wasm","abi":1},"contributes":{"schedules":[{"id":"tick","interval_seconds":3600,"timeout_seconds":5}]}}`
	var archive bytes.Buffer
	writer := zip.NewWriter(&archive)
	for name, body := range map[string]string{"manifest.json": manifest, "backend.wasm": version} {
		file, err := writer.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := file.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	entry, err := store.Install(archive.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.SetEnabled(entry.ID, entry.SHA256, true); err != nil {
		t.Fatal(err)
	}
}

// TestExtensionScheduleDigestSwapDoesNotOverlapInvocations holds the runner
// swap around a package upgrade: when a schedule's package digest changes, the
// runner being replaced can still be inside its invoke, and the replacement
// must not fire its first tick until that runner has exited.
func TestExtensionScheduleDigestSwapDoesNotOverlapInvocations(t *testing.T) {
	home := t.TempDir()
	installScheduleExtension(t, home, "v1")
	invoke := &blockingScheduleInvoke{entered: make(chan struct{}, 8), cancelled: make(chan struct{}), release: make(chan struct{})}
	defer invoke.releaseAll()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	cfg := func() *config.Config { return &config.Config{Paths: config.Paths{Home: home}} }
	cwd := t.TempDir()
	loopDone := make(chan struct{})
	go func() {
		defer close(loopDone)
		runExtensionSchedules(ctx, cfg, log, cwd, &session.Manager{}, invoke.invoke)
	}()
	waitEntered := func(what string) {
		t.Helper()
		select {
		case <-invoke.entered:
		case <-time.After(3 * time.Second):
			t.Fatal(what)
		}
	}
	waitEntered("first schedule invocation never started")
	installScheduleExtension(t, home, "v2")
	// The replaced runner must be cancelled mid-invoke before anything else
	// happens to its key.
	select {
	case <-invoke.cancelled:
	case <-time.After(3 * time.Second):
		t.Fatal("the replaced runner was not cancelled mid-invoke")
	}
	// A second entry while the first invocation is still blocked is the
	// double-run of the finding; on the fixed loop it cannot happen, so the
	// window is empty and the replacement starts after the release below.
	select {
	case <-invoke.entered:
		t.Fatal("replacement invocation started while the previous one was still running")
	case <-time.After(3 * time.Second):
	}
	invoke.releaseAll()
	waitEntered("replacement invocation never started after the previous one exited")
	invoke.mu.Lock()
	maxActive := invoke.maxActive
	invoke.mu.Unlock()
	if maxActive > 1 {
		t.Fatalf("%d invocations of the same schedule ran at once", maxActive)
	}
	cancel()
	select {
	case <-loopDone:
	case <-time.After(3 * time.Second):
		t.Fatal("scheduler loop did not stop")
	}
}
