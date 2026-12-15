//go:build http

package httpserver

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"

	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/llm"
)

// decisionsProbeRequest is the body of POST /coddy/providers/decisions/probe.
// The endpoint deliberately takes no provider connection fields: the saved row
// alone decides where the probe goes, so a client cannot turn the loopback API
// into a request-forwarding primitive.
type decisionsProbeRequest struct {
	Provider string `json:"provider"`
	Model    string `json:"model"`
	API      string `json:"api"`
}

// coddyProviderDecisionsProbe asks one saved provider whether one bare API
// model answers the selected decisions protocol. The subject is a fixed benign
// command rather than anything the client supplies: this is a compatibility
// probe, not a safety decision for a command the agent is about to run.
func (s *Server) coddyProviderDecisionsProbe(w http.ResponseWriter, r *http.Request) {
	if !requireJSONRequest(w, r) {
		return
	}
	cfg := s.activeCfg()
	if cfg == nil {
		writeCoddyConfigErr(w, http.StatusInternalServerError, "config unavailable")
		return
	}
	var req decisionsProbeRequest
	r.Body = http.MaxBytesReader(w, r.Body, 4<<10)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil || dec.Decode(new(json.RawMessage)) != io.EOF {
		writeCoddyConfigErr(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	providerName := strings.TrimSpace(req.Provider)
	model := strings.TrimSpace(req.Model)
	api := strings.TrimSpace(req.API)
	if providerName == "" {
		writeCoddyConfigErr(w, http.StatusBadRequest, "provider is required")
		return
	}
	if model == "" {
		writeCoddyConfigErr(w, http.StatusBadRequest, "model is required")
		return
	}
	if api != "systemone" && api != "decisions" {
		writeCoddyConfigErr(w, http.StatusBadRequest, "api must be systemone or decisions")
		return
	}
	prov := cfg.FindProvider(providerName)
	if prov == nil {
		writeCoddyConfigErr(w, http.StatusNotFound, "unknown provider")
		return
	}
	if err := config.ValidateDecisionsProvider(prov); err != nil {
		writeCoddyConfigErr(w, http.StatusBadRequest, err.Error())
		return
	}

	authPath := ""
	switch strings.ToLower(strings.TrimSpace(prov.Type)) {
	case "neuraldeep":
		authPath = config.NeuralDeepAuthPath(cfg.Paths.Home, prov.Name)
	case "opencode":
		authPath = config.OpenCodeAuthPath(cfg.Paths.Home, prov.Name)
	}
	decision, err := llm.DecisionForProvider(r.Context(), *prov, authPath, model, api, llm.DecisionSubject{Command: "pwd"})
	if err != nil || decision == nil || decision.StateTruncated {
		writeCoddyConfigErr(w, http.StatusBadGateway, "provider did not return a compatible decision for this model and protocol")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
}
