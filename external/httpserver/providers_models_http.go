//go:build http

package httpserver

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	"github.com/EvilFreelancer/coddy-agent/internal/llm/models"
)

func (s *Server) registerProvidersRoutes() {
	s.mux.HandleFunc("GET /coddy/providers/{name}/models", s.coddyProviderModelsGet)
	s.mux.HandleFunc("POST /coddy/providers/models", s.coddyProviderModelsPost)
	s.registerCodexAuthRoutes()
	s.registerNeuralDeepAuthRoutes()
	s.registerOpenCodeAuthRoutes()
	s.registerDevinAuthRoutes()
	s.registerCursorAuthRoutes()
	s.registerKimiAuthRoutes()
	s.registerProviderUsageRoutes()
}

// coddyProviderModelsGet fetches the model list advertised by a configured
// provider's server. The provider is resolved from the active config by name, so
// its credentials (api_key / api_key_command / NAME_API_KEY env) and proxy apply
// without sending secrets over the wire. On a successful upstream call it returns
// {"ok":true,"models":[{"id","name","context_window"}]}; on failure it returns
// {"ok":false,"error":...,"models":[]} with HTTP 200 so the UI can fall back to
// manual model entry. A model the built-in models catalog knows also carries
// {"catalog":{"context_window","max_tokens","multimodal","image_output"}}.
// The context and max-token values are omitted when the provider reports a
// different window or the catalog has none. An unknown provider name
// returns 404.
func (s *Server) coddyProviderModelsGet(w http.ResponseWriter, r *http.Request) {
	c := s.activeCfg()
	if c == nil {
		writeCoddyConfigErr(w, http.StatusInternalServerError, "config unavailable")
		return
	}
	name := r.PathValue("name")
	var prov *config.ProviderConfig
	for i := range c.Providers {
		if c.Providers[i].Name == name {
			prov = &c.Providers[i]
			break
		}
	}
	if prov == nil {
		writeCoddyConfigErr(w, http.StatusNotFound, "unknown provider")
		return
	}
	s.writeProviderModels(w, r.Context(), c, prov)
}

// providerModelsRequest is the body of POST /coddy/providers/models: a provider
// row as the settings form edits it. The entry being edited has not necessarily
// been saved yet - the sign-in endpoints accept such providers for the same
// reason - so the row travels in the body rather than being looked up in the
// saved config.
type providerModelsRequest struct {
	Name          string  `json:"name"`
	Type          string  `json:"type"`
	Mode          *string `json:"mode"`
	Region        *string `json:"region"`
	KimiIdentity  *string `json:"kimi_identity"`
	APIBase       string  `json:"api_base"`
	UserAgent     string  `json:"user_agent"`
	APIKey        string  `json:"api_key"`
	APIKeyCommand string  `json:"api_key_command"`
	Proxy         *string `json:"proxy"`
}

// coddyProviderModelsPost fetches the model list for a provider description
// posted in the request body. Fields the body leaves empty are inherited from
// the saved provider of the same name when there is one, so a sparse
// {"name": "..."} post resolves stored credentials without secrets travelling
// over the wire; fields the body carries override the saved row, so the form
// previews the provider as it is being edited. The credential pair
// (api_key / api_key_command) is one slot: it is inherited only when the body
// posts neither field, and only while the resolved api_base and proxy still
// match the saved row, so an overridden route never receives stored
// credentials. Protected hosts reject api_key_command. Other installations
// run it server-side as they would for a saved provider. Only an application/json body is accepted (415 otherwise),
// which keeps a cross-site page from driving this route through a browser.
// Responses follow the GET shape: {"ok":true,"models":[...]} on success,
// {"ok":false,"error":...} with HTTP 200 on an upstream failure, 400 for a
// malformed or invalid body.
func (s *Server) coddyProviderModelsPost(w http.ResponseWriter, r *http.Request) {
	// Only a JSON body is read: an unauthenticated loopback server would
	// otherwise run the posted api_key_command, or send a stored key
	// upstream, for a page on another site (see requireJSONRequest).
	if !requireJSONRequest(w, r) {
		return
	}
	c := s.activeCfg()
	if c == nil {
		writeCoddyConfigErr(w, http.StatusInternalServerError, "config unavailable")
		return
	}
	var req providerModelsRequest
	// A provider row is a few hundred bytes; nothing needs more than this.
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeCoddyConfigErr(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	prov := config.ProviderConfig{
		Name:          strings.TrimSpace(req.Name),
		Type:          req.Type,
		APIBase:       req.APIBase,
		UserAgent:     req.UserAgent,
		APIKey:        req.APIKey,
		APIKeyCommand: req.APIKeyCommand,
	}
	if req.Proxy != nil {
		prov.Proxy = *req.Proxy
	}
	if req.KimiIdentity != nil {
		prov.KimiIdentity = *req.KimiIdentity
	}
	if req.Mode != nil {
		prov.Mode = *req.Mode
	}
	if req.Region != nil {
		prov.Region = *req.Region
	}
	if saved := c.FindProvider(prov.Name); saved != nil {
		if strings.TrimSpace(prov.Type) == "" {
			prov.Type = saved.Type
		}
		if prov.Type == saved.Type {
			if req.Mode == nil {
				prov.Mode = saved.Mode
			}
			if req.Region == nil {
				prov.Region = saved.Region
			}
			if prov.Type == "kimi" && req.KimiIdentity == nil && kimiIdentity(prov.Mode, prov.Region) == kimiIdentity(saved.Mode, saved.Region) {
				prov.KimiIdentity = saved.KimiIdentity
			}
		}
		if strings.TrimSpace(prov.APIBase) == "" {
			prov.APIBase = saved.APIBase
		}
		if strings.TrimSpace(prov.UserAgent) == "" {
			prov.UserAgent = saved.UserAgent
		}
		if req.Proxy == nil {
			prov.Proxy = saved.Proxy
		}
		// The credential pair is one slot: it is inherited only when the body
		// posts neither field. A legacy pair follows the saved endpoint through
		// the saved proxy, and a host-backed reference binds the whole provider
		// destination inside config.ProviderConfig.InheritAPIKey. A caller
		// changing any part of that destination must enter the key again;
		// otherwise the stored secret would go somewhere it was never configured
		// for, or the environment would silently stand in for it.
		if strings.TrimSpace(prov.APIKey) == "" && strings.TrimSpace(prov.APIKeyCommand) == "" {
			sameLegacyRoute := (prov.Type != "kimi" && saved.Type != "kimi" || prov.Type == saved.Type && kimiIdentity(prov.Mode, prov.Region) == kimiIdentity(saved.Mode, saved.Region) && prov.KimiIdentity == saved.KimiIdentity) &&
				strings.TrimSpace(prov.APIBase) == strings.TrimSpace(saved.APIBase) &&
				strings.TrimSpace(prov.Proxy) == strings.TrimSpace(saved.Proxy)
			if saved.APIKeyRef != "" || sameLegacyRoute {
				if err := prov.InheritAPIKey(saved); err != nil {
					writeCoddyConfigErr(w, http.StatusBadRequest, err.Error())
					return
				}
			}
		}
	}
	if strings.TrimSpace(prov.Type) == "acp" {
		// An acp row runs a program. The request names no program of its
		// own: the agent is the saved row's, so listing models never starts
		// a command that only travelled in a request body.
		saved := c.FindProvider(prov.Name)
		if saved == nil || saved.Type != "acp" || saved.ACP == nil {
			writeCoddyConfigErr(w, http.StatusBadRequest, "save the acp provider first: its agent is started only from the saved configuration")
			return
		}
		// A copy: Normalize writes into the block, and the saved one is
		// what running turns read.
		acpCopy := *saved.ACP
		prov.ACP = &acpCopy
	}
	if strings.TrimSpace(prov.Type) == config.CursorProviderType {
		if saved := c.FindProvider(prov.Name); saved != nil && saved.Type == config.CursorProviderType {
			prov.ACP = saved.ACP
		}
	}
	c.BindProviderPreviewHost(&prov)
	prov.Normalize()
	if c.Paths.Credentials != nil && strings.TrimSpace(prov.APIKeyCommand) != "" {
		writeCoddyConfigErr(w, http.StatusBadRequest, "api_key_command is not available in protected host settings; enter the key itself")
		return
	}
	if err := prov.Validate(); err != nil {
		writeCoddyConfigErr(w, http.StatusBadRequest, err.Error())
		return
	}
	s.writeProviderModels(w, r.Context(), c, &prov)
}

func listProviderModels(ctx context.Context, c *config.Config, prov *config.ProviderConfig) ([]llm.ModelEntry, error) {
	if prov.Type == config.CursorProviderType {
		return listCursorModels(ctx, *prov)
	}
	key, keyErr := prov.EffectiveAPIKeyContextErr(ctx)
	if keyErr != nil && prov.APIKeyRef != "" {
		return nil, keyErr
	}
	models, err := llm.ListModels(ctx, llm.ProviderInput{
		Name:         prov.Name,
		Type:         prov.Type,
		Mode:         prov.Mode,
		Region:       prov.Region,
		APIKey:       key,
		BaseURL:      prov.APIBase,
		UserAgent:    prov.UserAgent,
		ProxyURL:     prov.Proxy,
		AuthPath:     config.ProviderConfigAuthPath(c.Paths.Home, *prov),
		KimiIdentity: prov.KimiIdentity,
		// An unsaved row counts toward the rows of its type too, so the
		// preview uses the account a saved row would.
		NoCLILogin: !c.ProviderMayUseCLILogin(prov.Name, prov.Type),
		ACP:        prov.ACP,
	})
	// The upstream error body can quote the request's Authorization header.
	if err != nil && c.Paths.Credentials != nil && key != "" {
		return nil, errors.New("provider model listing failed; check the endpoint and API key")
	}
	return models, err
}

// writeProviderModels lists the models a provider advertises and writes the
// {"ok","models"} answer shared by the GET and POST routes.
func (s *Server) writeProviderModels(w http.ResponseWriter, ctx context.Context, c *config.Config, prov *config.ProviderConfig) {
	models, err := listProviderModels(ctx, c, prov)
	w.Header().Set("Content-Type", "application/json")
	if err != nil {
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"ok":     false,
			"error":  err.Error(),
			"models": []llm.ModelEntry{},
		})
		return
	}
	_ = json.NewEncoder(w).Encode(map[string]interface{}{
		"ok":     true,
		"models": withCatalogLimits(models),
	})
}

// providerModel is a listed model as the settings form gets it: what the
// provider reports and what the built-in models catalog knows of the id.
// Modality metadata is independent of the window. The catalog's numbers
// come as a pair or not at all: its max_tokens was worked out for its own
// window and fits no other.
type providerModel struct {
	llm.ModelEntry
	Catalog *catalogLimits `json:"catalog,omitempty"`
}

type catalogLimits struct {
	ContextWindow int   `json:"context_window,omitempty"`
	MaxTokens     int   `json:"max_tokens,omitempty"`
	Multimodal    bool  `json:"multimodal,omitempty"`
	ImageOutput   *bool `json:"image_output,omitempty"`
}

func withCatalogLimits(listed []llm.ModelEntry) []providerModel {
	out := make([]providerModel, len(listed))
	for i, m := range listed {
		out[i].ModelEntry = m
		if limits, ok := models.Lookup(m.ID); ok {
			catalog := &catalogLimits{Multimodal: limits.Multimodal, ImageOutput: limits.ImageOutput}
			if limits.ContextWindow > 0 && (m.ContextWindow == 0 || m.ContextWindow == limits.ContextWindow) {
				catalog.ContextWindow, catalog.MaxTokens = limits.ContextWindow, limits.MaxTokens
			}
			if catalog.ContextWindow > 0 || catalog.Multimodal || catalog.ImageOutput != nil {
				out[i].Catalog = catalog
			}
		}
	}
	return out
}

func kimiIdentity(mode, region string) string {
	mode = strings.TrimSpace(mode)
	region = strings.TrimSpace(region)
	if mode == "" {
		mode = "subscription"
	}
	if region == "" {
		region = "global"
	}
	return mode + "/" + region
}
