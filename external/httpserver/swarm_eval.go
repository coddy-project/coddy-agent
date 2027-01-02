//go:build http && swarm

package httpserver

import (
	"net/http"
	"time"

	"github.com/EvilFreelancer/coddy-agent/internal/agent"
	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/swarm"
)

func (s *Server) registerSwarmEvalRoute() {
	s.mux.HandleFunc("POST "+swarm.EvalPath, s.handleSwarmEval)
}

func (s *Server) handleSwarmEval(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if isOpaqueOrigin(r) {
		writeJSON(w, http.StatusForbidden, swarm.EvalResponse{Error: "opaque origin is not allowed"})
		return
	}
	if s.swarmEvalConfig(w, r) == nil {
		return
	}
	// An ASCII byte can occupy six bytes in escaped JSON.
	r.Body = http.MaxBytesReader(w, r.Body, 6*swarm.EvalMaxCodeBytes+1024)
	req, err := swarm.DecodeEvalRequest(r.Body, false)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, swarm.EvalResponse{Error: "invalid evaluation request"})
		return
	}
	// Reload may revoke either the bearer or the opt-in during upload.
	cfg := s.swarmEvalConfig(w, r)
	if cfg == nil {
		return
	}
	timeout := swarm.EvalMaxSeconds
	if req.TimeoutSeconds != nil {
		timeout = *req.TimeoutSeconds
	}
	result, err := agent.RunRemoteEval(r.Context(), cfg, s.defaultCWD, req.Code, time.Duration(timeout)*time.Second, s.log)
	if err != nil {
		writeJSON(w, http.StatusOK, swarm.EvalResponse{Error: err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, swarm.EvalResponse{Result: result})
}

func (s *Server) swarmEvalConfig(w http.ResponseWriter, r *http.Request) *config.Config {
	s.external.mu.Lock()
	accepted := s.SwarmAcceptedBearer(r) != ""
	cfg := s.activeCfg()
	s.external.mu.Unlock()
	if !accepted {
		w.Header().Set("WWW-Authenticate", `Bearer realm="coddy"`)
		writeJSON(w, http.StatusUnauthorized, swarm.EvalResponse{Error: "HTTP bearer required"})
		return nil
	}
	if cfg == nil || !cfg.Swarm.AllowRemoteEvals {
		writeJSON(w, http.StatusForbidden, swarm.EvalResponse{Error: "remote evaluations are disabled"})
		return nil
	}
	return cfg
}

func mergeSwarmEvalOpenAPI(doc map[string]interface{}) {
	type object = map[string]interface{}
	doc["paths"].(object)[swarm.EvalPath] = object{"post": object{
		"operationId": "coddySwarmEval", "summary": "Run a restricted JavaScript evaluation on this agent",
		"description": "Requires the target to enable swarm.allow_remote_evals and accept the supplied HTTP bearer. Opaque browser origins are refused. No model is called. Only approved read, glob, grep and print_tree calls within the server workspace are available.",
		"security":    []object{{"bearerAuth": []string{}}},
		"requestBody": object{"required": true, "content": object{"application/json": object{"schema": object{
			"type": "object", "required": []string{"code"}, "additionalProperties": false,
			"properties": object{"code": object{"type": "string", "minLength": 1, "maxLength": swarm.EvalMaxCodeBytes, "description": "Nonblank JavaScript source, at most 64 KiB in UTF-8."}, "timeout_seconds": object{"type": "integer", "minimum": 1, "maximum": swarm.EvalMaxSeconds, "default": swarm.EvalMaxSeconds}},
		}}}},
		"responses": object{
			"200": object{"description": "JSON result or sanitized evaluation error", "content": object{"application/json": object{"schema": object{"oneOf": []object{
				{"type": "object", "required": []string{"result"}, "additionalProperties": false, "properties": object{"result": object{}}},
				{"type": "object", "required": []string{"error"}, "additionalProperties": false, "properties": object{"error": object{"type": "string"}}},
			}}}}},
			"400": object{"description": "Invalid evaluation request"}, "401": object{"description": "Accepted HTTP bearer required"}, "403": object{"description": "Remote evaluations disabled or request refused by HTTP policy"},
		},
	}}
}
