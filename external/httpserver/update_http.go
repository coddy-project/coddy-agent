//go:build http

package httpserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"strings"
	"time"

	"github.com/EvilFreelancer/coddy-agent/internal/bgtask"
	serveupdates "github.com/EvilFreelancer/coddy-agent/internal/serve/updates"
	"github.com/EvilFreelancer/coddy-agent/internal/update"
)

type updateService interface {
	Status() update.Status
	Check(context.Context) (update.Status, error)
	ReserveInstall(string) (update.InstallReservation, error)
}

type updateRestartInfo struct {
	Route string `json:"route"`
}

type updateStatusResponse struct {
	update.Status
	Restart         updateRestartInfo `json:"restart"`
	ActiveSessions  int               `json:"active_sessions"`
	BackgroundTasks int               `json:"background_tasks"`
}

type updateVersionRequest struct {
	Version string `json:"version"`
}

func (s *Server) registerUpdateRoutes() {
	s.updates = func() updateService {
		service := serveupdates.Updates()
		if service == nil {
			return nil
		}
		return service
	}
	s.requestUpdateRestart = serveupdates.RequestUpdateRestart
	s.updateRestartRoute = serveupdates.RestartRoute
	s.mux.HandleFunc("GET /coddy/update", s.updateStatusGet)
	s.mux.HandleFunc("POST /coddy/update/check", s.updateCheckPost)
	s.mux.HandleFunc("POST /coddy/update", s.updateInstallPost)
	s.mux.HandleFunc("POST /coddy/update/restart", s.updateRestartPost)
}

func (s *Server) updateStatusGet(w http.ResponseWriter, r *http.Request) {
	service := s.updateService()
	if service == nil {
		http.Error(w, "update service is unavailable", http.StatusServiceUnavailable)
		return
	}
	backgroundTasks := 0
	for _, count := range bgtask.Default().RunningCountsBySession() {
		backgroundTasks += count
	}
	writeJSON(w, http.StatusOK, updateStatusResponse{
		Status:          service.Status(),
		Restart:         updateRestartInfo{Route: s.updateRestartRoute()},
		ActiveSessions:  len(s.mgr.ActiveTurnSessionIDs()),
		BackgroundTasks: backgroundTasks,
	})
}

func (s *Server) updateCheckPost(w http.ResponseWriter, r *http.Request) {
	if !s.allowUpdateMutation(w, r) {
		return
	}
	service := s.updateService()
	if service == nil {
		http.Error(w, "update service is unavailable", http.StatusServiceUnavailable)
		return
	}
	var body *struct{}
	if err := decodeUpdateJSON(r, &body); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if body == nil {
		http.Error(w, "JSON body must be an object", http.StatusBadRequest)
		return
	}
	if _, err := service.Check(r.Context()); err != nil {
		status := http.StatusBadGateway
		if errors.Is(err, update.ErrBusy) || errors.Is(err, update.ErrAlreadyInstalled) {
			status = http.StatusConflict
		}
		http.Error(w, err.Error(), status)
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]bool{"accepted": true})
}

func (s *Server) updateInstallPost(w http.ResponseWriter, r *http.Request) {
	if !s.allowUpdateMutation(w, r) {
		return
	}
	service := s.updateService()
	if service == nil {
		http.Error(w, "update service is unavailable", http.StatusServiceUnavailable)
		return
	}
	var body updateVersionRequest
	if err := decodeUpdateJSON(r, &body); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	status := service.Status()
	if err := validateUpdateVersion(body.Version, status); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if !status.Install.CanInstall {
		http.Error(w, status.Install.Reason, http.StatusConflict)
		return
	}
	run, err := service.ReserveInstall(body.Version)
	if err != nil {
		http.Error(w, err.Error(), http.StatusConflict)
		return
	}
	s.bgWG.Add(1)
	go s.runUpdateInstall(service, run)
	writeJSON(w, http.StatusAccepted, map[string]bool{"accepted": true})
}

func (s *Server) updateRestartPost(w http.ResponseWriter, r *http.Request) {
	if !s.allowUpdateMutation(w, r) {
		return
	}
	service := s.updateService()
	if service == nil {
		http.Error(w, "update service is unavailable", http.StatusServiceUnavailable)
		return
	}
	var body updateVersionRequest
	if err := decodeUpdateJSON(r, &body); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	status := service.Status()
	if err := validateUpdateVersion(body.Version, status); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if status.Phase != update.PhaseInstalled {
		http.Error(w, "no update is installed", http.StatusConflict)
		return
	}
	if err := s.requestUpdateRestart(); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]bool{"accepted": true})
}

func (s *Server) updateService() updateService {
	if s.updates == nil {
		return nil
	}
	return s.updates()
}

func (s *Server) allowUpdateMutation(w http.ResponseWriter, r *http.Request) bool {
	if !s.originAdmitted(r) {
		http.Error(w, "cross-site update request forbidden", http.StatusForbidden)
		return false
	}
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/json" {
		http.Error(w, "Content-Type must be application/json", http.StatusUnsupportedMediaType)
		return false
	}
	return true
}

func validateUpdateVersion(version string, status update.Status) error {
	if strings.TrimSpace(version) == "" {
		return fmt.Errorf("version is required")
	}
	if version != status.Latest || !status.Available && status.Phase != update.PhaseInstalled {
		return fmt.Errorf("version must match the latest available release")
	}
	return nil
}

func (s *Server) runUpdateInstall(service updateService, run update.InstallReservation) {
	defer s.bgWG.Done()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()
	_ = run(ctx, func(stage string, percent int) {
		status := service.Status()
		status.Phase, status.Percent = stage, percent
		s.publishUpdateProgress(status)
	})
}

func (s *Server) publishUpdateProgress(status update.Status) {
	frame, err := json.Marshal(map[string]any{
		"type": "update_progress",
		"data": map[string]any{
			"current": status.Current, "latest": status.Latest, "phase": status.Phase,
			"error": status.Error, "percent": status.Percent,
		},
	})
	if err != nil {
		return
	}
	s.events.publish(append([]byte("data: "), append(frame, '\n', '\n')...))
}

func decodeUpdateJSON(r *http.Request, dst any) error {
	decoder := json.NewDecoder(http.MaxBytesReader(nil, r.Body, 1<<20))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(dst); err != nil {
		return fmt.Errorf("invalid JSON body: %w", err)
	}
	var extra any
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		if err == nil {
			return fmt.Errorf("invalid JSON body: multiple values")
		}
		return fmt.Errorf("invalid JSON body: %w", err)
	}
	return nil
}
