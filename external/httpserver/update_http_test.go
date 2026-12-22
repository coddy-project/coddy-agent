//go:build http

package httpserver

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/acp"
	"github.com/EvilFreelancer/coddy-agent/internal/config"
	serveupdates "github.com/EvilFreelancer/coddy-agent/internal/serve/updates"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
	"github.com/EvilFreelancer/coddy-agent/internal/update"
)

type unitUpdateService struct {
	mu         sync.Mutex
	status     update.Status
	install    int
	reserveErr error
}

func (s *unitUpdateService) Status() update.Status {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.status
}

func (s *unitUpdateService) Check(context.Context) (update.Status, error) {
	return s.Status(), nil
}

func (s *unitUpdateService) ReserveInstall(_ string) (update.InstallReservation, error) {
	s.mu.Lock()
	if s.reserveErr != nil {
		err := s.reserveErr
		s.mu.Unlock()
		return nil, err
	}
	switch s.status.Phase {
	case update.PhaseChecking, update.PhaseInstalling:
		s.mu.Unlock()
		return nil, update.ErrBusy
	case update.PhaseInstalled:
		s.mu.Unlock()
		return nil, update.ErrAlreadyInstalled
	}
	s.status.Phase = update.PhaseInstalling
	s.mu.Unlock()
	return func(_ context.Context, progress func(string, int)) error {
		s.mu.Lock()
		s.install++
		s.status.Phase = update.PhaseInstalled
		s.status.Percent = 100
		s.mu.Unlock()
		if progress != nil {
			progress(update.PhaseInstalled, 100)
		}
		return nil
	}, nil
}

func newUpdateUnitServer(t *testing.T, httpCfg config.HTTPServerConfig, withService bool) (*Server, *unitUpdateService) {
	t.Helper()
	workspace := t.TempDir()
	cfg := &config.Config{
		Models: []config.ModelEntry{{Model: "fake/model"}}, Agent: config.Agent{Model: "fake/model"}, HTTPServer: httpCfg,
	}
	mgr := session.NewManager(cfg, noopSender{}, func(context.Context, *session.State, []acp.ContentBlock, acp.UpdateSender) (string, error) {
		return string(acp.StopReasonEndTurn), nil
	}, slog.New(slog.NewTextHandler(io.Discard, nil)), workspace, &session.FileStore{Root: filepath.Join(workspace, "sessions")})
	server := New(cfg, mgr, nil, workspace)
	service := &unitUpdateService{status: update.Status{
		Current: "1.2.2", Latest: "1.2.3", Phase: update.PhaseIdle, Available: true,
		Install: update.InstallInfo{Route: update.RouteArchive, CanInstall: true},
	}}
	if withService {
		server.updates = func() updateService { return service }
	}
	server.requestUpdateRestart = func() error { return nil }
	return server, service
}

func updateUnitRequest(t *testing.T, server *Server, method, path, contentType, origin, token string, body any) *httptest.ResponseRecorder {
	t.Helper()
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(method, "http://coddy.test"+path, bytes.NewReader(raw))
	req.Header.Set("Content-Type", contentType)
	if origin != "" {
		req.Header.Set("Origin", origin)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp := httptest.NewRecorder()
	server.Handler().ServeHTTP(resp, req)
	return resp
}

func TestUpdateRoutesWithoutService(t *testing.T) {
	server, _ := newUpdateUnitServer(t, config.HTTPServerConfig{}, false)
	resp := updateUnitRequest(t, server, http.MethodGet, "/coddy/update", "", "", "", nil)
	if resp.Code != http.StatusServiceUnavailable {
		t.Fatalf("GET status = %d, want 503: %s", resp.Code, resp.Body.String())
	}
	resp = updateUnitRequest(t, server, http.MethodPost, "/coddy/update/check", "application/json", "", "", map[string]string{})
	if resp.Code != http.StatusServiceUnavailable {
		t.Fatalf("POST check status = %d, want 503: %s", resp.Code, resp.Body.String())
	}
}

func TestUpdateMutationsRejectCrossSiteOriginWithEveryAccessMode(t *testing.T) {
	for _, tc := range []struct {
		name string
		cfg  config.HTTPServerConfig
	}{
		{name: "open", cfg: config.HTTPServerConfig{}},
		{name: "token", cfg: config.HTTPServerConfig{AuthToken: "secret"}},
		{name: "allow insecure", cfg: config.HTTPServerConfig{AllowInsecure: true}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server, service := newUpdateUnitServer(t, tc.cfg, true)
			resp := updateUnitRequest(t, server, http.MethodPost, "/coddy/update", "application/json", "https://example.com", tc.cfg.AuthToken, map[string]string{"version": "1.2.3"})
			if resp.Code != http.StatusForbidden {
				t.Fatalf("status = %d, want 403: %s", resp.Code, resp.Body.String())
			}
			if service.install != 0 {
				t.Fatalf("install called %d times", service.install)
			}
		})
	}
}

func TestUpdateMutationsRequireJSON(t *testing.T) {
	server, _ := newUpdateUnitServer(t, config.HTTPServerConfig{}, true)
	for _, path := range []string{"/coddy/update/check", "/coddy/update", "/coddy/update/restart"} {
		resp := updateUnitRequest(t, server, http.MethodPost, path, "text/plain", "", "", map[string]string{"version": "1.2.3"})
		if resp.Code != http.StatusUnsupportedMediaType {
			t.Errorf("POST %s status = %d, want 415", path, resp.Code)
		}
	}
}

func TestUpdateInstallAdmissionConflict(t *testing.T) {
	server, service := newUpdateUnitServer(t, config.HTTPServerConfig{}, true)
	service.reserveErr = update.ErrBusy
	frames, unsubscribe := server.events.subscribe()
	defer unsubscribe()
	resp := updateUnitRequest(t, server, http.MethodPost, "/coddy/update", "application/json", "", "", map[string]string{"version": "1.2.3"})
	if resp.Code != http.StatusConflict {
		t.Fatalf("reservation conflict status = %d, want 409: %s", resp.Code, resp.Body.String())
	}
	server.bgWG.Wait()
	select {
	case frame := <-frames:
		t.Fatalf("conflicting reservation published %s", frame)
	default:
	}
}

func TestUpdateInstallPublishesOneTerminalEvent(t *testing.T) {
	server, _ := newUpdateUnitServer(t, config.HTTPServerConfig{}, true)
	frames, unsubscribe := server.events.subscribe()
	defer unsubscribe()
	resp := updateUnitRequest(t, server, http.MethodPost, "/coddy/update", "application/json", "", "", map[string]string{"version": "1.2.3"})
	if resp.Code != http.StatusAccepted {
		t.Fatalf("install status = %d, want 202: %s", resp.Code, resp.Body.String())
	}
	server.bgWG.Wait()
	terminal := 0
	for {
		select {
		case frame := <-frames:
			if bytes.Contains(frame, []byte(`"phase":"installed"`)) {
				terminal++
			}
		default:
			if terminal != 1 {
				t.Fatalf("installed events = %d, want 1", terminal)
			}
			return
		}
	}
}

func TestUpdateCheckRejectsNull(t *testing.T) {
	server, _ := newUpdateUnitServer(t, config.HTTPServerConfig{}, true)
	resp := updateUnitRequest(t, server, http.MethodPost, "/coddy/update/check", "application/json", "", "", nil)
	if resp.Code != http.StatusBadRequest {
		t.Fatalf("null check status = %d, want 400: %s", resp.Code, resp.Body.String())
	}
}

func TestUpdateRestartRouteUsesRuntimeDecision(t *testing.T) {
	for _, role := range []string{"worker", "service", "unexpected"} {
		t.Run(role, func(t *testing.T) {
			t.Setenv("CODDY_SERVE_ROLE", role)
			server, _ := newUpdateUnitServer(t, config.HTTPServerConfig{}, true)
			if got, want := server.updateRestartRoute(), serveupdates.RestartRoute(); got != want {
				t.Fatalf("restart route = %q, want %q", got, want)
			}
		})
	}
}

func TestUpdateInstallRefusesUnavailableRoutesAndStaleRequests(t *testing.T) {
	server, service := newUpdateUnitServer(t, config.HTTPServerConfig{}, true)
	service.status.Install = update.InstallInfo{Route: update.RouteHomebrew, CanInstall: false, Reason: "use Homebrew"}
	resp := updateUnitRequest(t, server, http.MethodPost, "/coddy/update", "application/json", "", "", map[string]string{"version": "1.2.3"})
	if resp.Code != http.StatusConflict {
		t.Fatalf("non-installable status = %d, want 409", resp.Code)
	}
	for _, version := range []string{"", "1.2.4"} {
		resp = updateUnitRequest(t, server, http.MethodPost, "/coddy/update", "application/json", "", "", map[string]string{"version": version})
		if resp.Code != http.StatusBadRequest {
			t.Errorf("version %q status = %d, want 400", version, resp.Code)
		}
	}
	service.status.Install.CanInstall = true
	service.status.Phase = update.PhaseInstalling
	resp = updateUnitRequest(t, server, http.MethodPost, "/coddy/update", "application/json", "", "", map[string]string{"version": "1.2.3"})
	if resp.Code != http.StatusConflict {
		t.Fatalf("busy status = %d, want 409", resp.Code)
	}
	if service.install != 0 {
		t.Fatalf("install called %d times", service.install)
	}
}
