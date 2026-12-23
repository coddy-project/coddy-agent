//go:build http

package httpserver

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"

	"github.com/EvilFreelancer/coddy-agent/internal/session"
)

func (s *Server) coddySessionPromptHistory(w http.ResponseWriter, q url.Values, id string) {
	if values := q["prompts"]; len(values) != 1 || values[0] != "1" {
		writePageQueryError(w, errors.New("prompts must be 1"))
		return
	}
	// Clients may send limit=1 so older servers return only one transcript page.
	for _, name := range []string{"before", "from", "activate_mcp"} {
		if q.Has(name) {
			writePageQueryError(w, fmt.Errorf("%s cannot be combined with prompts", name))
			return
		}
	}
	if s.coddyRequireStore(w) == nil {
		return
	}
	if err := session.ValidateFolderSessionID(id); err != nil {
		http.Error(w, errorJSON(err.Error()), http.StatusBadRequest)
		return
	}
	prompts, err := s.mgr.PromptHistory(id)
	if err != nil {
		s.log.Warn("could not read session prompt history", "session", id)
		http.Error(w, errorJSON("could not load session transcript"), http.StatusServiceUnavailable)
		return
	}
	if prompts == nil {
		http.Error(w, errorJSON("session not found"), http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(struct {
		Prompts []session.PromptPreview `json:"prompts"`
	}{Prompts: prompts})
}
