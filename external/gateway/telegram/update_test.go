//go:build gateway || gateway.telegram

package telegram

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/update"
	tgfake "github.com/EvilFreelancer/tgfake/pkg/server"
	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
)

type fakeUpdateService struct {
	installs   int
	current    string
	latest     string
	route      string
	installErr error
}

func (f *fakeUpdateService) Status() update.Status {
	s := update.Status{Current: "1.0", Latest: "2.0", Available: true, Install: update.InstallInfo{Route: update.RouteArchive, CanInstall: true}}
	if f.latest != "" {
		s.Latest = f.latest
	}
	if f.route != "" {
		s.Install.Route = f.route
	}
	if f.installs > 0 {
		s.Phase = update.PhaseInstalled
		s.Available = false
	}
	if f.current != "" {
		s.Current = f.current
	}
	return s
}
func (f *fakeUpdateService) Check(context.Context) (update.Status, error) { return f.Status(), nil }
func (f *fakeUpdateService) Install(_ context.Context, expected string) error {
	if f.installErr != nil {
		return f.installErr
	}
	if expected == "2.0" {
		f.installs++
	}
	return nil
}

func TestUpdateAdminOnly(t *testing.T) {
	f := newFakeAPI(t, tgfake.Options{})
	svc := &fakeUpdateService{}
	b := New(&config.TelegramGatewayConfig{Admins: []int64{1}, DefaultAccess: config.AccessAll}, nil, "", slog.New(slog.NewTextHandler(io.Discard, nil)), "", nil)
	restarts := 0
	b.SetUpdates(svc, func() error { restarts++; return nil }, filepath.Join(t.TempDir(), "restart.json"))
	denied := f.userMessage(10, 2, "/update")
	b.processMessage(context.Background(), f.api, denied, "")
	if !strings.Contains(f.fake.Chat(10).Text(), adminOnlyNote) {
		t.Fatal("non-admin command was not refused")
	}
	msg := f.userMessage(10, 1, "/update")
	b.processMessage(context.Background(), f.api, msg, "")
	if !strings.Contains(f.fake.Chat(10).Text(), "1.0") {
		t.Fatal("missing update status")
	}
	cb, err := f.tap(10, 2, "Update")
	if err != nil {
		t.Fatal(err)
	}
	b.handleCallback(context.Background(), f.api, cb)
	if svc.installs != 0 {
		t.Fatal("non-admin installed update")
	}
	cb, err = f.tap(10, 1, "Update")
	if err != nil {
		t.Fatal(err)
	}
	b.handleCallback(context.Background(), f.api, cb)
	if svc.installs != 1 {
		t.Fatalf("admin install was not called: %s", f.fake.Chat(10).Text())
	}
	cb, err = f.tap(10, 2, "Restart now")
	if err != nil {
		t.Fatal(err)
	}
	b.handleCallback(context.Background(), f.api, cb)
	if restarts != 0 {
		t.Fatal("non-admin requested restart")
	}
}

func TestRestartNotificationRejectsInvalidMarkers(t *testing.T) {
	f := newFakeAPI(t, tgfake.Options{})
	marker := filepath.Join(t.TempDir(), "restart.json")
	b := New(&config.TelegramGatewayConfig{Admins: []int64{1}}, nil, "", slog.New(slog.NewTextHandler(io.Discard, nil)), "", nil)
	b.SetUpdates(&fakeUpdateService{}, nil, marker)
	if err := os.WriteFile(marker, []byte(`{"ChatID":`), 0600); err != nil {
		t.Fatal(err)
	}
	b.reportUpdateRestart(f.api)
	if _, err := os.Lstat(marker); !os.IsNotExist(err) {
		t.Fatalf("a truncated marker blocks the next restart: %v", err)
	}
	target := filepath.Join(t.TempDir(), "other.json")
	if err := os.WriteFile(target, []byte(`{"ChatID":10,"Expected":"2.0.0","Process":"other"}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, marker); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	b.reportUpdateRestart(f.api)
	if text := f.fake.Chat(10).Text(); text != "" {
		t.Fatalf("sent notification through a symlink: %q", text)
	}
}

func TestRestartReportFailureDoesNotBlockNextRestart(t *testing.T) {
	f := newFakeAPI(t, tgfake.Options{})
	marker := filepath.Join(t.TempDir(), "restart.json")
	svc := &fakeUpdateService{installs: 1}
	b := New(&config.TelegramGatewayConfig{Admins: []int64{1}, DefaultAccess: config.AccessAll}, nil, "", slog.New(slog.NewTextHandler(io.Discard, nil)), "", nil)
	restarts := 0
	b.SetUpdates(svc, func() error { restarts++; return nil }, marker)
	data, err := json.Marshal(updateRestartMarker{ChatID: 10, Expected: "2.0", Process: "previous-process"})
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(marker, data, 0600); err != nil {
		t.Fatal(err)
	}
	f.fake.SetFault(tgfake.Fault{Method: "sendMessage", Code: http.StatusBadRequest, Description: "chat unavailable", Times: 1})
	b.reportUpdateRestart(f.api)
	msg := f.userMessage(10, 1, "/update")
	b.processMessage(context.Background(), f.api, msg, "")
	cb, err := f.tap(10, 1, "Restart now")
	if err != nil {
		t.Fatal(err)
	}
	b.handleCallback(context.Background(), f.api, cb)
	if restarts != 1 {
		t.Fatalf("prior failed notification blocked restart: %s", f.fake.Chat(10).Text())
	}
	b.handleCallback(context.Background(), f.api, cb)
	if restarts != 1 {
		t.Fatalf("same-process marker allowed duplicate restart: %d", restarts)
	}
}

func TestUpdateWindowsHelperRequiresManualExit(t *testing.T) {
	f := newFakeAPI(t, tgfake.Options{})
	svc := &fakeUpdateService{route: update.RouteWindows}
	b := New(&config.TelegramGatewayConfig{Admins: []int64{1}, DefaultAccess: config.AccessAll}, nil, "", slog.New(slog.NewTextHandler(io.Discard, nil)), "", nil)
	restarts := 0
	b.SetUpdates(svc, func() error { restarts++; return nil }, filepath.Join(t.TempDir(), "restart.json"))
	b.processMessage(context.Background(), f.api, f.userMessage(10, 1, "/update"), "")
	cb, err := f.tap(10, 1, "Update")
	if err != nil {
		t.Fatal(err)
	}
	b.handleCallback(context.Background(), f.api, cb)
	if !strings.Contains(strings.ToLower(f.fake.Chat(10).Text()), "exit") {
		t.Fatal("missing manual exit instructions after install")
	}
	if _, _, ok := f.fake.Chat(10).FindButton("Restart now"); ok {
		t.Fatal("offered automatic restart for Windows helper")
	}
	b.processMessage(context.Background(), f.api, f.userMessage(10, 1, "/update"), "")
	replies := f.fake.Chat(10).Messages
	if !strings.Contains(strings.ToLower(replies[len(replies)-1].Text), "exit") {
		t.Fatal("missing manual exit instructions on redisplay")
	}
	forged := &tgbotapi.CallbackQuery{ID: "forged", From: &tgbotapi.User{ID: 1}, Message: f.userMessage(10, 1, "hello"), Data: callbackActionUpdate + ":" + updatePayload("restart", "2.0")}
	b.handleCallback(context.Background(), f.api, forged)
	if restarts != 0 {
		t.Fatal("Windows restart callback was accepted")
	}
}

func TestUpdateStaleButtonAndFailedInstall(t *testing.T) {
	for _, tc := range []struct {
		name    string
		prepare func(*fakeUpdateService)
		want    string
	}{
		{"stale", func(s *fakeUpdateService) { s.latest = "3.0" }, "stale"},
		{"failed", func(s *fakeUpdateService) { s.installErr = errors.New("download failed") }, "download failed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFakeAPI(t, tgfake.Options{})
			svc := &fakeUpdateService{}
			b := New(&config.TelegramGatewayConfig{Admins: []int64{1}, DefaultAccess: config.AccessAll}, nil, "", slog.New(slog.NewTextHandler(io.Discard, nil)), "", nil)
			b.SetUpdates(svc, nil, "")
			b.processMessage(context.Background(), f.api, f.userMessage(10, 1, "/update"), "")
			cb, err := f.tap(10, 1, "Update")
			if err != nil {
				t.Fatal(err)
			}
			tc.prepare(svc)
			b.handleCallback(context.Background(), f.api, cb)
			if svc.installs != 0 || !strings.Contains(strings.ToLower(f.fake.Chat(10).Text()), tc.want) {
				t.Fatalf("unexpected result: %s", f.fake.Chat(10).Text())
			}
			if _, _, ok := f.fake.Chat(10).FindButton("Restart now"); ok {
				t.Fatal("restart offered after refused install")
			}
		})
	}
}
