//go:build scheduler

package daemon

import (
	"archive/zip"
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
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
			wasm, err := os.ReadFile(filepath.Join("..", "..", "..", "examples", "extensions", "wasm-backend", "backend.wasm"))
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
			Start(ctx, func() *config.Config {
				return &config.Config{Paths: config.Paths{Home: home}, Scheduler: config.SchedulerConfig{Enabled: true}}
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
