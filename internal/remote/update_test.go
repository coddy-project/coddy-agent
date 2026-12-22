package remote

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
)

func TestUpdateRoutesUseTheMountedRemoteAndExpectedVersion(t *testing.T) {
	var mu sync.Mutex
	var paths []string
	var versions []string
	status := UpdateStatus{
		Current: "1.0.0", Latest: "1.1.0", Notes: "Fixes", Phase: "idle", Available: true,
		Install: UpdateInstallInfo{Route: "archive", CanInstall: true},
		Restart: UpdateRestartInfo{Route: "exec"}, ActiveSessions: 2, BackgroundTasks: 3,
	}
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		paths = append(paths, r.URL.Path)
		var body struct {
			Version string `json:"version"`
		}
		if r.Method == http.MethodPost {
			_ = json.NewDecoder(r.Body).Decode(&body)
			versions = append(versions, body.Version)
		}
		mu.Unlock()
		if r.Header.Get("Authorization") != "Bearer token" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodGet {
			_ = json.NewEncoder(w).Encode(status)
			return
		}
		w.WriteHeader(http.StatusAccepted)
		_, _ = w.Write([]byte(`{"accepted":true}`))
	}))
	defer ts.Close()

	h, err := NewHandler(Options{BaseURL: ts.URL + "/swarm/nodes/worker", Token: "token"})
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	got, err := h.UpdateStatus(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if got.Latest != "1.1.0" || got.Install.Route != "archive" || got.Restart.Route != "exec" || got.ActiveSessions != 2 || got.BackgroundTasks != 3 {
		t.Fatalf("decoded update status = %+v", got)
	}
	if err := h.CheckUpdates(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := h.InstallUpdate(context.Background(), "1.1.0"); err != nil {
		t.Fatal(err)
	}
	if err := h.RestartUpdate(context.Background(), "1.1.0"); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	want := []string{"/swarm/nodes/worker/coddy/update", "/swarm/nodes/worker/coddy/update/check", "/swarm/nodes/worker/coddy/update", "/swarm/nodes/worker/coddy/update/restart"}
	for i := range want {
		if paths[i] != want[i] {
			t.Fatalf("request paths = %v, want %v", paths, want)
		}
	}
	if len(versions) != 3 || versions[0] != "" || versions[1] != "1.1.0" || versions[2] != "1.1.0" {
		t.Fatalf("posted versions = %v", versions)
	}
}
