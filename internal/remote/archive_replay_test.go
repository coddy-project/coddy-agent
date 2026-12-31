package remote

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/acp"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
)

func TestPortableArchiveReplayLargeTurn(t *testing.T) {
	_, h := portableArchiveMux(t, "/relay", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/relay/coddy/sessions/sess_target/messages" || r.Method != http.MethodGet || r.URL.Query().Get("activate_mcp") != "" {
			t.Errorf("unexpected replay request: %s %s", r.Method, r.URL)
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"messagesRev": 42, "messages": []any{map[string]string{"role": "user", "content": strings.Repeat("a", 2<<20)}}})
	})
	reset := 0
	if err := h.ReplaySessionArchiveHistory(t.Context(), "sess_target", func() { reset++ }); err != nil {
		t.Fatal(err)
	}
	if st := h.session("sess_target"); reset != 1 || st.historyRev != 42 || !st.historyLoaded {
		t.Errorf("incomplete refresh: reset=%d revision=%d", reset, st.historyRev)
	}
}

func TestPortableArchiveReplayFailedReadKeepsTranscript(t *testing.T) {
	_, h := portableArchiveMux(t, "", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"messages":[`))
	})
	reset := false
	if err := h.ReplaySessionArchiveHistory(t.Context(), "sess_target", func() { reset = true }); err == nil || reset {
		t.Fatalf("broken replay: reset=%t err=%v", reset, err)
	}
}

func TestPortableArchiveFreshOnlyBeforeFirstMerge(t *testing.T) {
	_, h := portableArchiveMux(t, "", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/v1/models" {
			_, _ = w.Write([]byte(`{"data":[{"id":"demo/echo"}]}`))
			return
		}
		if r.Method == http.MethodPost {
			if r.URL.Query().Get("fresh") != "1" {
				t.Errorf("new id missing fresh marker: %s", r.URL)
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"id": strings.Split(r.URL.Path, "/")[3]})
			return
		}
		http.NotFound(w, r)
	})
	if h.archiveFresh("not_created_here") {
		t.Error("unknown session treated as a new chat")
	}
	fresh, err := h.HandleSessionNew(t.Context(), acp.SessionNewParams{})
	if err != nil {
		t.Fatal(err)
	}
	id := fresh.SessionID
	if _, err = h.RestoreSessionArchive(t.Context(), id, "Orbit", strings.NewReader("test")); err != nil {
		t.Fatal(err)
	}
	if !h.archiveFresh(id) {
		t.Fatal("separate restore created the current chat")
	}
	if _, err = h.MergeSessionArchive(t.Context(), id, strings.NewReader("test")); err != nil {
		t.Fatal(err)
	}
	if h.archiveFresh(id) {
		t.Fatal("duplicate creation after merge")
	}
}

func TestPortableArchiveFreshCarriesPendingSelections(t *testing.T) {
	_, h := portableArchiveMux(t, "", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if q.Get("fresh") != "1" || q.Get("mode") != "plan" || q.Get("model") != "fake/model" || q.Has("permissionMode") {
			t.Errorf("unexpected query: %s", r.URL.RawQuery)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{}`))
	})
	st := h.session("sess_target")
	mode, model, permission := "plan", "fake/model", "bypass"
	st.clientOnly = true
	st.mode, st.modelID = mode, model
	st.pendingSettings = []session.SettingsChange{{Mode: &mode, Model: &model, PermissionMode: &permission}}
	if _, err := h.MergeSessionArchive(t.Context(), "sess_target", strings.NewReader("test")); err != nil {
		t.Fatal(err)
	}
}

func TestPortableArchiveSelectionsAreFreshMergeOnly(t *testing.T) {
	calls := 0
	_, h := portableArchiveMux(t, "", func(w http.ResponseWriter, r *http.Request) {
		calls++
		q := r.URL.Query()
		if q.Has("mode") || q.Has("model") || q.Has("permissionMode") {
			t.Errorf("unexpected settings: %s", r.URL.RawQuery)
		}
		if calls == 1 && q.Get("fresh") != "1" {
			t.Errorf("restore lacks fresh: %s", r.URL.RawQuery)
		}
		if calls == 2 && q.Has("fresh") {
			t.Errorf("existing session sent fresh: %s", r.URL.RawQuery)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{}`))
	})
	st := h.session("sess_target")
	mode, model := "plan", "fake/other"
	st.clientOnly = true
	st.mode, st.modelID = mode, model
	st.pendingSettings = []session.SettingsChange{{Mode: &mode, Model: &model}}
	if _, err := h.RestoreSessionArchive(t.Context(), "sess_target", "project", strings.NewReader("test")); err != nil {
		t.Fatal(err)
	}
	st.clientOnly = false
	if _, err := h.MergeSessionArchive(t.Context(), "sess_target", strings.NewReader("test")); err != nil {
		t.Fatal(err)
	}
}

func TestPortableArchiveFreshCarriesACPSelections(t *testing.T) {
	_, h := portableArchiveMux(t, "", func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/v1/models":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"data":[{"id":"fake/other"}]}`))
		case r.Method == http.MethodPatch:
			http.NotFound(w, r)
		case r.Method == http.MethodPost:
			if r.URL.Query().Get("mode") != "plan" || r.URL.Query().Get("model") != "fake/other" {
				t.Errorf("missing selections: %s", r.URL.RawQuery)
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{}`))
		default:
			http.NotFound(w, r)
		}
	})
	st := h.session("sess_target")
	st.clientOnly = true
	if err := h.HandleSessionSetMode(t.Context(), acp.SessionSetModeParams{SessionID: "sess_target", ModeID: "plan"}); err != nil {
		t.Fatal(err)
	}
	if _, err := h.HandleSessionSetConfigOption(t.Context(), acp.SessionSetConfigOptionParams{SessionID: "sess_target", ConfigID: "model", Value: "fake/other"}); err != nil {
		t.Fatal(err)
	}
	if _, err := h.MergeSessionArchive(t.Context(), "sess_target", strings.NewReader("test")); err != nil {
		t.Fatal(err)
	}
}
