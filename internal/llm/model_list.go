package llm

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/decisioncatalog"
	"github.com/EvilFreelancer/coddy-agent/internal/llm/models"
	"github.com/EvilFreelancer/coddy-agent/internal/version"
)

// ModelEntry is one model advertised by a provider's model-listing endpoint.
type ModelEntry struct {
	Multimodal  *bool  `json:"multimodal,omitempty"`
	ImageOutput *bool  `json:"image_output,omitempty"`
	TextOutput  *bool  `json:"text_output,omitempty"`
	ID          string `json:"id"`
	Name        string `json:"name,omitempty"`
	// ContextWindow is the context window the listing reports for the model,
	// 0 when it reports none. Served as context_window on the provider models
	// route; the session manager also reads it for models whose
	// max_context_tokens is unset.
	ContextWindow int `json:"context_window,omitempty"`
	// Live provider metadata. An explicit empty list suppresses id-based detection.
	MaxOutputTokens  int           `json:"max_output_tokens,omitempty"`
	MaxTokens        int           `json:"max_tokens,omitempty"`
	ReasoningLevels  *[]string     `json:"reasoning_levels,omitempty"`
	ReasoningDefault string        `json:"reasoning_default,omitempty"`
	CodexUltraEffort string        `json:"-"`
	Price            *models.Price `json:"price,omitempty"`
	// SupportedParameters is the listing's supported_parameters for the model:
	// the request parameters it takes, as OpenRouter-style aggregators publish
	// them. nil when the listing says nothing (or says it in another shape), an
	// empty slice when it lists none. Kept for the requests of a session, never
	// served on the provider models route.
	SupportedParameters  []string                      `json:"-"`
	KimiProtocol         string                        `json:"kimi_protocol,omitempty"`
	KimiImageInput       *bool                         `json:"kimi_image_input,omitempty"`
	KimiThinkingType     string                        `json:"kimi_thinking_type,omitempty"`
	KimiReasoningLevels  []string                      `json:"kimi_reasoning_levels,omitempty"`
	KimiDefaultReasoning string                        `json:"kimi_default_reasoning,omitempty"`
	PersistentBudget     CodexTurnBudget               `json:"-"`
	Decisions            *config.DecisionsModelOptions `json:"decisions,omitempty"`
}

// modelListTimeout bounds a single provider model-listing request.
const modelListTimeout = 15 * time.Second

// catalogModelIDRe accepts the catalog ids a provider publishes. A login that
// writes a catalog into config.yaml interpolates the id into a UCI config path
// (`models[model=<provider>/<id>]`), so anything outside this safe alphabet is
// skipped rather than staged.
var catalogModelIDRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)

// OpenCode and NeuralDeep may advertise namespaced IDs. The dotted UCI path
// parser keeps slashes inside a selector value; brackets and equals still
// cannot appear in an imported ID.
var decisionCatalogModelIDRe = regexp.MustCompile(`^[A-Za-z0-9@][A-Za-z0-9._:@-]*(/[A-Za-z0-9@][A-Za-z0-9._:@-]*)*$`)

// Keep the original allowlist for ordinary tier and gateway rows. Only the
// decision catalog needs namespaced IDs such as typesafe/jev-1.14.
func validLoginModelID(id string, decisions *config.DecisionsModelOptions) bool {
	return catalogModelIDRe.MatchString(id) || decisions != nil && decisionCatalogModelIDRe.MatchString(id)
}

// codexModelsClientVersion is the Codex release the model catalog is asked
// for; it has nothing to do with Coddy's own version. The backend leaves out
// every model whose minimal_client_version is above it, because a Codex binary
// that old cannot run that model. Coddy runs every model through its own loop
// and tools, so it asks as a release far above the ones the gates name (0.155.0
// at most on 2026-09-27) and lists every model gated below it; Zed sends the
// same value for the same reason. The value stays a 0.x release, since the
// backend answers 1.0.0 and above with model settings no Codex release gets, so
// a model gated to Codex 1.0.0 or later stays out until this value moves.
// "0.0.0", what a Codex source build sends, is answered as an older release,
// which hid gpt-6-sol and gpt-6-luna while gpt-6-astra was listed (issue #394).
const codexModelsClientVersion = "0.999.0"

// defaultModelListBaseURL returns the base URL used for model listing when the
// provider config leaves api_base empty.
func defaultModelListBaseURL(providerType string) string {
	switch providerType {
	case "anthropic":
		return "https://api.anthropic.com"
	case "neuraldeep":
		return neuralDeepBaseURL
	case "opencode":
		return opencodeGoBaseURL
	default: // openai and openai-compatible
		return "https://api.openai.com/v1"
	}
}

// ListModels fetches the models advertised by a provider's HTTP API. openai,
// neuraldeep, and other OpenAI-compatible providers are queried at {base}/models
// with a Bearer token; anthropic providers at {base}/v1/models with x-api-key +
// anthropic-version. The response is expected in the common {"data":[{"id":...}]}
// shape. Entries are de-duplicated and sorted by id. A non-2xx response returns
// an error so callers can surface auth or connectivity failures (and fall back to
// manual entry).
func ListModels(ctx context.Context, in ProviderInput) ([]ModelEntry, error) {
	if in.Type == "kimi" {
		return listKimiProviderModels(ctx, in)
	}
	if in.Type == "devin" {
		ctx, cancel := context.WithTimeout(ctx, modelListTimeout)
		defer cancel()
		return listDevinModels(ctx, in)
	}
	if in.Type == "acp" || in.Type == config.CursorProviderType {
		if in.Type == config.CursorProviderType {
			in = normalizeCursorACPInput(in)
		}
		ctx, cancel := context.WithTimeout(ctx, acpStartTimeout)
		defer cancel()
		return listACPModels(ctx, in)
	}
	if in.Type == "codex" {
		entries, err := fetchCodexCatalog(ctx, in)
		if err != nil {
			return nil, err
		}
		return normalizeCodexModels(entries), nil
	}
	hc, err := HTTPClientForProviderProxy(in.ProxyURL)
	if err != nil {
		return nil, err
	}
	return listHTTPModels(ctx, in, hc)
}

func listHTTPModels(ctx context.Context, in ProviderInput, hc *http.Client) ([]ModelEntry, error) {
	if hc == nil {
		return nil, fmt.Errorf("list models: provider HTTP client is required")
	}
	var url string
	switch in.Type {
	case "openai", "anthropic", "neuraldeep", "opencode", "grok":
		if in.Type == "neuraldeep" {
			// Same credential order as completions: explicit key wins, the
			// stored hub login fills in when the key is absent.
			in.APIKey = neuralDeepEffectiveKey(in.APIKey, in.AuthPath)
		}
		base := strings.TrimRight(providerBaseURL(in.Type, in.BaseURL), "/")
		if base == "" {
			base = defaultModelListBaseURL(in.Type)
		}
		if in.Type == "anthropic" {
			url = base + "/v1/models"
		} else {
			url = base + "/models"
		}
	default:
		return nil, &UnsupportedProviderError{Provider: in.Type}
	}

	ctx, cancel := context.WithTimeout(ctx, modelListTimeout)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	if in.Type == "openai" || in.Type == "anthropic" {
		req.Header.Set("User-Agent", "OpenAI/Go")
		if in.Type == "anthropic" {
			req.Header.Set("User-Agent", "Anthropic/Go")
		}
		if in.UserAgent == "coddy" {
			req.Header.Set("User-Agent", "Coddy/"+version.Get())
		}
	}
	if in.Type == "grok" {
		hc, err = withGrokClient(hc, in, providerBaseURL(in.Type, in.BaseURL))
		if err != nil {
			return nil, err
		}
		in.APIKey = ""
	}
	if in.Type == "anthropic" {
		if in.APIKey != "" {
			req.Header.Set("x-api-key", in.APIKey)
		}
		req.Header.Set("anthropic-version", "2023-06-01")
	} else if in.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+in.APIKey)
	}
	if in.Type == "opencode" {
		// The gateway asks every client to identify itself with its own name
		// rather than a generic HTTP-library one, and to carry a session id on
		// every request; opencodeClient injects both over the row's route.
		wrapped, err := opencodeClient(hc, in.APIKey, opencodeSessionHeader(in.SessionID), in.AuthPath)
		if err != nil {
			return nil, err
		}
		hc = wrapped
	}

	// Discovery can determine which protocol receives later requests. Do not
	// accept a capability list (or forward credentials) from a redirect target.
	client := *hc
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		snippet, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return nil, fmt.Errorf("list models: HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(snippet)))
	}

	var parsed struct {
		Data []struct {
			decisioncatalog.Metadata
			ID          string `json:"id"`
			Name        string `json:"name"`
			DisplayName string `json:"display_name"`
			// The context window, in the spellings OpenAI-compatible
			// servers use. Raw, so a value in an unexpected shape is
			// ignored instead of failing the whole listing.
			Capabilities     json.RawMessage `json:"capabilities"`
			Cost             json.RawMessage `json:"cost"`
			Limit            json.RawMessage `json:"limit"`
			ContextLength    json.RawMessage `json:"context_length"`
			MaxModelLen      json.RawMessage `json:"max_model_len"`
			MaxContextLength json.RawMessage `json:"max_context_length"`
			ContextWindow    json.RawMessage `json:"context_window"`
			MaxInputTokens   json.RawMessage `json:"max_input_tokens"`
			MaxContextTokens json.RawMessage `json:"max_context_tokens"`
			// Raw for the same reason as the windows.
			SupportedParameters json.RawMessage `json:"supported_parameters"`
		} `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&parsed); err != nil {
		return nil, fmt.Errorf("list models: decode: %w", err)
	}

	seen := make(map[string]struct{}, len(parsed.Data))
	out := make([]ModelEntry, 0, len(parsed.Data))
	for _, m := range parsed.Data {
		id := strings.TrimSpace(m.ID)
		if id == "" {
			continue
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		name := strings.TrimSpace(m.Name)
		if name == "" {
			name = strings.TrimSpace(m.DisplayName)
		}
		imageInput, imageOutput, textOutput := m.ModalitiesInfo()
		decisions := listedDecisionOptions(m.Metadata, in.Type, in.BaseURL, id)
		if decisions != nil && decisions.Only {
			value := false
			textOutput = &value
		}
		entry := ModelEntry{
			Multimodal: imageInput, ImageOutput: imageOutput, TextOutput: textOutput,
			ID:                  id,
			Name:                name,
			ContextWindow:       reportedContextWindow(m.Limit, m.ContextLength, m.MaxModelLen, m.MaxContextLength, m.ContextWindow, m.MaxInputTokens, m.MaxContextTokens),
			SupportedParameters: listedParameters(m.SupportedParameters),
			Decisions:           decisions,
		}
		if in.Type == "opencode" {
			entry.readOpenCodeMetadata(m.Limit, m.Capabilities, m.Cost)
		}
		out = append(out, entry)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

// listedDecisionOptions prefers live evidence and fills in missing capabilities
// from the exact provider/model match, never from a base advertised in the list.
func listedDecisionOptions(metadata decisioncatalog.Metadata, providerType, apiBase, id string) *config.DecisionsModelOptions {
	capability, classified := metadata.Capability()
	if capability.API == "" || !classified {
		api, only := decisioncatalog.Lookup(providerType, apiBase, id)
		if capability.API == "" {
			capability.API = api
		}
		if !classified {
			capability.Only = only
		}
	}
	if capability.API == "" && metadata.HasSystemOneOutput() {
		capability.API = "systemone"
	}
	if capability.API == "" && !capability.Only && !metadata.HasDecisionOutput() {
		return nil
	}
	return &config.DecisionsModelOptions{Enable: capability.API != "", API: capability.API, Only: capability.Only}
}

func loginDecisionOptions(discovered *config.DecisionsModelOptions, existing *config.ModelEntry) *config.DecisionsModelOptions {
	if discovered == nil || existing != nil && existing.Decisions != nil && !existing.Decisions.Detected {
		return nil
	}
	cached := *discovered
	cached.Detected = true
	return &cached
}

func loginChatModel(cfg *config.Config, existing *config.ModelEntry, discovered, cached *config.DecisionsModelOptions) bool {
	if discovered != nil && discovered.Only {
		return false
	}
	if cached != nil {
		return !cached.Only
	}
	return existing == nil || cfg.FindChatModel(existing.Model) != nil
}

func stageLoginDecisionRefresh(ref string, existing *config.ModelEntry, cached *config.DecisionsModelOptions) (config.UCICommand, bool) {
	if cached == nil || existing.Decisions != nil && *existing.Decisions == *cached {
		return config.UCICommand{}, false
	}
	value, _ := json.Marshal(cached)
	return config.RefreshLoginModelDecisions(ref, string(value)), true
}

func listKimiProviderModels(ctx context.Context, in ProviderInput) ([]ModelEntry, error) {
	if _, err := kimiModelsEndpoint(in.Mode, in.Region); err != nil {
		return nil, err
	}
	var models []KimiModel
	var err error
	if in.Mode == "" || in.Mode == "subscription" {
		if strings.TrimSpace(in.APIKey) != "" {
			models, err = ListKimiModels(ctx, in.Mode, in.Region, in.APIKey, in.ProxyURL)
		} else {
			source, err := kimiInputSource(in)
			if err != nil {
				return nil, err
			}
			_, _, err = source.WithCredential(ctx, func(token string) error {
				var e error
				models, e = ListKimiModels(ctx, in.Mode, in.Region, token, in.ProxyURL)
				return e
			})
			if err != nil {
				return nil, err
			}
		}
	} else {
		models, err = ListKimiModels(ctx, in.Mode, in.Region, in.APIKey, in.ProxyURL)
	}
	if err != nil {
		return nil, err
	}
	out := make([]ModelEntry, 0, len(models))
	for _, m := range models {
		out = append(out, ModelEntry{ID: m.ID, Name: m.DisplayName, ContextWindow: m.ContextWindow, KimiProtocol: m.Protocol, KimiImageInput: m.ImageInput, Multimodal: m.ImageInput, KimiThinkingType: m.ThinkingType, KimiReasoningLevels: m.ReasoningLevels, KimiDefaultReasoning: m.DefaultReasoning})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

// reportedContextWindow reads the context window a listing row reports:
// limit.context (the NeuralDeep hub, the models.dev shape), then
// context_length (OpenRouter), max_model_len (vLLM), max_context_length
// (LM Studio), context_window, max_input_tokens (Anthropic) and
// max_context_tokens (another Coddy's /v1/models, before it served
// context_length too). The first positive value wins; 0 means the row
// reports none.
func reportedContextWindow(limit json.RawMessage, fields ...json.RawMessage) int {
	var lim struct {
		Context json.RawMessage `json:"context"`
	}
	if len(limit) > 0 && json.Unmarshal(limit, &lim) == nil {
		if n := positiveTokenCount(lim.Context); n > 0 {
			return n
		}
	}
	for _, raw := range fields {
		if n := positiveTokenCount(raw); n > 0 {
			return n
		}
	}
	return 0
}

// listedParameters reads a listing row's supported_parameters: a JSON array
// of names, trimmed, blanks dropped. Anything else is unknown (nil), and an
// empty array is a known empty list.
func listedParameters(raw json.RawMessage) []string {
	var names []string
	if len(raw) == 0 || json.Unmarshal(raw, &names) != nil || names == nil {
		return nil
	}
	out := make([]string, 0, len(names))
	for _, n := range names {
		if n = strings.TrimSpace(n); n != "" {
			out = append(out, n)
		}
	}
	return out
}

// positiveTokenCount reads a token count written as a JSON number or a quoted
// number; anything else, zero and negatives read as 0.
func positiveTokenCount(raw json.RawMessage) int {
	s := strings.Trim(strings.TrimSpace(string(raw)), `"`)
	if s == "" {
		return 0
	}
	f, err := strconv.ParseFloat(s, 64)
	if err != nil || f < 1 || f > math.MaxInt32 {
		return 0
	}
	return int(f)
}

// fetchCodexCatalog returns the raw Codex model catalog: fetched online with
// the signed-in credential when the caller names a credential file, read from
// the Codex CLI cache when it names none. A provider row always names one
// (config.ProviderAuthPath), so every row, signed in or not, asks online.
func fetchCodexCatalog(ctx context.Context, in ProviderInput) ([]codexModelCacheEntry, error) {
	if strings.TrimSpace(in.AuthPath) != "" {
		return fetchCodexCatalogOnline(ctx, in, codexBaseURL())
	}
	return readCodexCatalogCache()
}

// fetchCodexCatalogOnline fetches the model catalog with the same OAuth
// credential used for completions. The base URL is a parameter only for tests;
// fetchCodexCatalog always supplies the fixed official Codex backend.
func fetchCodexCatalogOnline(ctx context.Context, in ProviderInput, baseURL string) ([]codexModelCacheEntry, error) {
	hc, err := HTTPClientForProviderProxy(in.ProxyURL)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, modelListTimeout)
	defer cancel()
	cred, err := newManagedCodexAuthSource(in.AuthPath, !in.NoCLILogin, hc).Credential(ctx)
	if err != nil {
		return nil, err
	}
	endpoint := strings.TrimRight(baseURL, "/") + "/models?client_version=" + codexModelsClientVersion
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Authorization", "Bearer "+cred.AccessToken)
	req.Header.Set("OpenAI-Beta", "responses=experimental")
	req.Header.Set("originator", "codex_cli_rs")
	if strings.TrimSpace(cred.AccountID) != "" {
		req.Header.Set("chatgpt-account-id", cred.AccountID)
	}
	resp, err := hc.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		snippet, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return nil, fmt.Errorf("list models: HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(snippet)))
	}
	var parsed struct {
		Models []codexModelCacheEntry `json:"models"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&parsed); err != nil {
		return nil, fmt.Errorf("list models: decode: %w", err)
	}
	return parsed.Models, nil
}

// codexModelCacheEntry is one row of the Codex model catalog, as served by the
// backend and cached by the Codex CLI.
type codexModelCacheEntry struct {
	SupportedReasoningLevels  json.RawMessage `json:"supported_reasoning_levels"`
	DefaultReasoningLevel     json.RawMessage `json:"default_reasoning_level"`
	MultiAgentReasoningEffort json.RawMessage `json:"multi_agent_reasoning_effort"`
	Slug                      string          `json:"slug"`
	DisplayName               string          `json:"display_name"`
	// Visibility is "list" for the models Codex offers in its own picker;
	// "hide" (gpt-reserve, codex-auto-review) and "none" keep a model out of
	// it, as does any other value. An empty value means the catalog does not
	// say, which is not the same as hidden: caches written by older Codex
	// builds carry no visibility at all.
	Visibility string `json:"visibility"`
	// Priority is how Codex itself ranks the catalog, lowest first. It decides
	// which model a fresh sign-in adopts as the default.
	Priority int `json:"priority"`
	// ContextWindow is the window Codex works with for the model (272000 for
	// every model the catalog serves on 2026-09-27); max_context_window is
	// only the ceiling Codex lets an operator raise it to. Raw, so a value in an unexpected shape reads
	// as no window instead of failing the whole catalog.
	ContextWindow json.RawMessage `json:"context_window"`
	ModelMessages json.RawMessage `json:"model_messages"`
}

// codexVisibilityListed marks a catalog row Codex offers in its own picker;
// Codex shows a row there only when its visibility is exactly this value.
const codexVisibilityListed = "list"

// visibleCodexModels keeps the rows Codex lists (and those of a legacy cache
// that says nothing), dropping the unnamed ones and the duplicates, in the
// catalog order for callers that rank it themselves.
func visibleCodexModels(models []codexModelCacheEntry) []codexModelCacheEntry {
	seen := make(map[string]struct{}, len(models))
	out := make([]codexModelCacheEntry, 0, len(models))
	for _, m := range models {
		id := strings.TrimSpace(m.Slug)
		if id == "" || (m.Visibility != "" && m.Visibility != codexVisibilityListed) {
			continue
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		m.Slug = id
		out = append(out, m)
	}
	return out
}

// rankedCodexModels orders the offered catalog the way Codex ranks it, lowest
// priority number first, with the id breaking ties so the order is stable for
// a cache that carries no priorities at all.
func rankedCodexModels(models []codexModelCacheEntry) []codexModelCacheEntry {
	out := visibleCodexModels(models)
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Priority != out[j].Priority {
			return out[i].Priority < out[j].Priority
		}
		return out[i].Slug < out[j].Slug
	})
	return out
}

// normalizeCodexModels renders the offered catalog as model entries, sorted by
// id like every other provider's list.
func normalizeCodexModels(models []codexModelCacheEntry) []ModelEntry {
	visible := visibleCodexModels(models)
	out := make([]ModelEntry, 0, len(visible))
	for _, m := range visible {
		levels, def, ultra := m.reasoning()
		out = append(out, ModelEntry{
			ReasoningLevels: levels, ReasoningDefault: def, CodexUltraEffort: ultra,
			ID:            m.Slug,
			Name:          strings.TrimSpace(m.DisplayName),
			ContextWindow: positiveTokenCount(m.ContextWindow),

			PersistentBudget: m.persistentBudget(),
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// readCodexCatalogCache reads the models the Codex CLI advertises from its local
// cache (~/.codex/models_cache.json), which is maintained by `codex`. It is the
// model source when no Coddy-managed credential exists to query the backend with.
func readCodexCatalogCache() ([]codexModelCacheEntry, error) {
	path := codexModelsCachePath()
	if path == "" {
		return nil, fmt.Errorf("list models: could not locate Codex models cache (set CODEX_HOME)")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("list models: read %s (run `codex` once to populate): %w", path, err)
	}
	var cache struct {
		Models []codexModelCacheEntry `json:"models"`
	}
	if err := json.Unmarshal(data, &cache); err != nil {
		return nil, fmt.Errorf("list models: parse %s: %w", path, err)
	}
	return cache.Models, nil
}

// ModelImportModalities uses provider evidence before the embedded catalog.
func ModelImportModalities(m ModelEntry) (bool, bool) {
	var input, output bool
	if limits, ok := models.Lookup(m.ID); ok {
		input = limits.Multimodal
		if limits.ImageOutput != nil {
			output = *limits.ImageOutput
		}
	}
	if m.Multimodal != nil {
		input = *m.Multimodal
	}
	if m.ImageOutput != nil {
		output = *m.ImageOutput
	}
	return input, output
}

func addLoginModelModalities(entry map[string]any, m ModelEntry) {
	input, output := ModelImportModalities(m)
	if input {
		entry["multimodal"] = true
	}
	if output {
		entry["image_generation"] = true
	}
}
