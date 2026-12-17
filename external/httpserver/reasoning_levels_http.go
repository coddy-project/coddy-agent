//go:build http

package httpserver

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"

	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/llm"
)

// coddyConfigReasoningLevelsGet resolves the reasoning levels a logical model id
// would offer with no reasoning_levels override configured, so the settings form
// can fill the field instead of asking the operator to remember the tiers. The
// model id arrives as a query parameter because the entry being edited is not
// saved yet. The form can request the Codex remap (that backend
// serves gpt-5* ids but calls the lowest tier "none", not "minimal"): the form
// sends the provider type it currently shows as provider_type, which wins over
// the saved config so an unsaved or just-retyped provider row resolves the way
// it will after Save; without the hint the prefix is looked up in the active
// config.
//
// A model id that resolves to no levels is not an error: it is the honest answer
// for a non-reasoning model, reported as {"ok":true,"levels":[],"detected":false}
// so the UI can say so rather than writing an override that hides the selector.
func (s *Server) coddyConfigReasoningLevelsGet(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.NotFound(w, r)
		return
	}
	c := s.activeCfg()
	if c == nil {
		writeCoddyConfigErr(w, http.StatusInternalServerError, "config unavailable")
		return
	}
	model := strings.TrimSpace(r.URL.Query().Get("model"))
	if model == "" {
		writeCoddyConfigErr(w, http.StatusBadRequest, "model query parameter is required")
		return
	}

	w.Header().Set("Content-Type", "application/json")
	// A half-typed id ("valera/" or "qwen3") is normal while the form is open, so
	// report it inline instead of failing the request.
	if _, _, err := config.SplitModelRef(model); err != nil {
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"ok":       false,
			"error":    err.Error(),
			"model":    model,
			"levels":   []string{},
			"detected": false,
		})
		return
	}

	// An acp provider is asked for the levels of the model it is on. The name
	// guess does not know those ids, and selecting another of its models to
	// read the levels would write the agent's configuration.
	provName, apiModel, _ := config.SplitModelRef(model)
	formType := strings.TrimSpace(r.URL.Query().Get("provider_type"))
	prov := c.FindProvider(provName)
	savedType := ""
	if prov != nil {
		savedType = prov.Type
	}
	if acpReasoningProvider(formType, savedType) {
		if prov == nil || prov.ACP == nil {
			_ = json.NewEncoder(w).Encode(map[string]interface{}{
				"ok": false, "error": "the acp provider is not saved yet; save its agent command before fetching reasoning levels", "model": model, "levels": []string{}, "detected": false,
			})
			return
		}
		levels, err := acpThoughtLevels(r.Context(), prov, apiModel)
		if err != nil {
			_ = json.NewEncoder(w).Encode(map[string]interface{}{
				"ok": false, "error": err.Error(), "model": model, "levels": []string{}, "detected": false,
			})
			return
		}
		if levels == nil {
			levels = []string{}
		}
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"ok": true, "model": model, "levels": levels, "detected": len(levels) > 0,
		})
		return
	}

	// A nil ReasoningLevels makes the resolver report pure detection, under the
	// same provider-aware remap the composer and GET /v1/models use.
	entry := &config.ModelEntry{Model: model}
	var levels []string
	if providerType := strings.TrimSpace(r.URL.Query().Get("provider_type")); providerType != "" {
		levels = config.ReasoningLevelsForProviderType(entry, providerType)
	} else {
		levels = c.ReasoningLevelsFor(entry)
	}
	if savedType == "opencode" && (formType == "" || formType == savedType) {
		// Only the saved OpenCode row can supply credentials and a trusted
		// gateway. A model without effort metadata keeps id-based detection.
		listed, err := listProviderModels(r.Context(), c, prov)
		if err != nil {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok": false, "error": "could not read OpenCode model list", "model": model, "levels": []string{}, "detected": false,
			})
			return
		}
		for _, m := range listed {
			if m.ID == apiModel && m.ReasoningLevels != nil {
				levels = *m.ReasoningLevels
				break
			}
		}
	}
	if levels == nil {
		levels = []string{}
	}
	_ = json.NewEncoder(w).Encode(map[string]interface{}{
		"ok":       true,
		"model":    model,
		"levels":   levels,
		"detected": len(levels) > 0,
	})
}

// acpReasoningProvider reports whether this fetch should ask an acp agent.
// The type shown in the form wins; without it the saved row decides.
func acpReasoningProvider(formType, savedType string) bool {
	if formType != "" {
		return formType == "acp"
	}
	return savedType == "acp"
}

// acpThoughtLevels asks the saved acp row. The block is copied first:
// Normalize writes into it, and the saved one is what running turns read.
func acpThoughtLevels(ctx context.Context, prov *config.ProviderConfig, apiModel string) ([]string, error) {
	row := *prov
	block := *prov.ACP
	row.ACP = &block
	row.Normalize()
	if err := row.Validate(); err != nil {
		return nil, err
	}
	return llm.ACPThoughtLevels(ctx, llm.ProviderInput{
		Name:     row.Name,
		Type:     row.Type,
		ProxyURL: row.Proxy,
		ACP:      row.ACP,
	}, apiModel)
}
