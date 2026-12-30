package config

import (
	"context"
	"fmt"
	"log/slog"
	"sort"
	"strings"
)

// ResolvedLLM is provider settings merged with one model entry for llm.NewProvider.
type ResolvedLLM struct {
	ProviderName string
	ProviderType string
	Mode         string
	Region       string
	KimiIdentity string
	Model        string
	KimiMetadata *KimiModelMetadata
	APIKey       string
	BaseURL      string
	UserAgent    string
	CacheTTL     string
	// ProxyURL is providers[].proxy as written: a keyword (inherit, none) or
	// a proxy URL; see ParseProxySetting.
	ProxyURL string
	AuthPath string
	// NoCLILogin keeps the row off the machine-wide CLI login of its type
	// (CLILoginRow); it travels into llm.ProviderInput.NoCLILogin.
	NoCLILogin  bool
	MaxTokens   int
	Temperature float64
	// TimeoutMS, when positive, bounds each HTTP request to this provider
	// (providers[].timeout_ms), including the streamed body read.
	TimeoutMS int
	// Stream is the transport chosen for this model (models[].stream); false means
	// one blocking request instead of an SSE stream.
	Stream    bool
	Responses ResponsesModelOptions
	// ACP is the agent of an acp row (providers[].acp); nil on other types.
	ACP *ACPProviderConfig
}

// ModelRunsACPAgent reports whether the models[] entry modelRef is served by
// a provider of type acp: a local agent that answers inside a session only,
// with its own tools and its own context.
func (c *Config) ModelRunsACPAgent(modelRef string) bool {
	if c == nil {
		return false
	}
	entry := c.FindChatModel(modelRef)
	if entry == nil {
		return false
	}
	prov := c.FindProvider(entry.ProviderName())
	return prov != nil && (prov.Type == "acp" || prov.Type == CursorProviderType)
}

// FindProvider returns the provider with the given name, or nil.
func (c *Config) FindProvider(name string) *ProviderConfig {
	n := strings.TrimSpace(name)
	for i := range c.Providers {
		if c.Providers[i].Name == n {
			return &c.Providers[i]
		}
	}
	return nil
}

// ProviderEnabled reports whether the provider row named name still offers its
// models. A row without the key and a name no row answers to count as enabled;
// only an explicit providers[].enable: false turns the row off.
func (c *Config) ProviderEnabled(name string) bool {
	if c == nil {
		return true
	}
	return c.FindProvider(name).EffectiveEnabled()
}

// DisabledProviderError distinguishes a paused chat provider from an unknown model.
type DisabledProviderError struct{ Name string }

func (e *DisabledProviderError) Error() string {
	return fmt.Sprintf("provider %q is disabled (providers[].enable: false)", e.Name)
}

// DisabledProviderOf names the switched-off provider row that owns modelRef,
// or "" when the model is not configured or its provider is still on. The
// request paths use it so a refusal names the row and the key that turn it
// back on.
func (c *Config) DisabledProviderOf(modelRef string) string {
	if c == nil {
		return ""
	}
	entry := c.FindModelEntry(modelRef)
	if entry == nil || c.decisionOnly(entry) {
		return ""
	}
	if name := entry.ProviderName(); !c.ProviderEnabled(name) {
		return name
	}
	return ""
}

// CLILoginRow names the row of providerType that the machine-wide CLI login
// of that type stands in for when the row has no login of its own: the Codex
// CLI's ~/.codex/auth.json for "codex", the Devin CLI's credentials for
// "devin". One CLI login is one account, so it serves one row - the only row
// of the type, or, when several rows share the type, the row named after it.
// Every other row signs in itself instead of quietly running on that account.
// alsoRow counts a row the settings form holds but has not saved yet, or a
// saved row it is switching to providerType. "" means no row may use it.
func (c *Config) CLILoginRow(providerType, alsoRow string) string {
	if providerType != "codex" && providerType != "devin" && providerType != "kimi" && providerType != "grok" {
		return ""
	}
	seen := map[string]bool{}
	var names []string
	add := func(name string) {
		name = strings.TrimSpace(name)
		if name != "" && !seen[name] {
			seen[name] = true
			names = append(names, name)
		}
	}
	if c != nil {
		for i := range c.Providers {
			if c.Providers[i].Type == providerType {
				add(c.Providers[i].Name)
			}
		}
	}
	add(alsoRow)
	switch {
	case len(names) == 1:
		return names[0]
	case seen[providerType]:
		return providerType
	}
	return ""
}

// ProviderMayUseCLILogin reports whether the row named name may fall back to
// the CLI login of providerType when it has no login of its own (CLILoginRow).
func (c *Config) ProviderMayUseCLILogin(name, providerType string) bool {
	name = strings.TrimSpace(name)
	return name != "" && c.CLILoginRow(providerType, name) == name
}

// FindModelEntry returns the model entry whose Model selector equals ref, or nil.
func (c *Config) FindModelEntry(ref string) *ModelEntry {
	want := strings.TrimSpace(ref)
	for i := range c.Models {
		if c.Models[i].Model == want {
			return &c.Models[i]
		}
	}
	return nil
}

// ChatModels lists the configured models that can be used for chat.
func (c *Config) ChatModels() []ModelEntry {
	if c == nil {
		return nil
	}
	var models []ModelEntry
	for i := range c.Models {
		if c.chatModel(&c.Models[i]) {
			if models == nil {
				models = make([]ModelEntry, 0, len(c.Models)-i)
			}
			models = append(models, c.Models[i])
		}
	}
	return models
}

func (c *Config) chatModel(m *ModelEntry) bool {
	if m == nil {
		return false
	}
	p := c.FindProvider(m.ProviderName())
	return p.EffectiveEnabled() && !c.decisionOnlyFor(m, p)
}

// AllChatModelsDisabled distinguishes a paused catalog from an empty one.
func (c *Config) AllChatModelsDisabled() bool {
	if c == nil {
		return false
	}
	paused := false
	for i := range c.Models {
		m := &c.Models[i]
		p := c.FindProvider(m.ProviderName())
		if c.decisionOnlyFor(m, p) {
			continue
		}
		if p.EffectiveEnabled() {
			return false
		}
		paused = true
	}
	return paused
}

// FindChatModel excludes decision-only models and paused providers.
func (c *Config) FindChatModel(ref string) *ModelEntry {
	if c == nil {
		return nil
	}
	m := c.FindModelEntry(ref)
	if !c.chatModel(m) {
		return nil
	}
	return m
}

// FirstModelID returns the alphabetically first configured chat model id, or ""
// when no chat model is configured. Surfaces use it as the initial pick for a
// session before any surface-level preference exists.
func (c *Config) FirstModelID() string {
	ids := make([]string, 0, len(c.Models))
	for _, m := range c.ChatModels() {
		if s := strings.TrimSpace(m.Model); s != "" {
			ids = append(ids, s)
		}
	}
	sort.Strings(ids)
	if len(ids) == 0 {
		return ""
	}
	return ids[0]
}

// FirstNonACPModelID is FirstModelID among the models no acp provider
// serves: the model a utility call (the title and tags of a chat, a prompt
// rewrite) borrows when the one it would use runs a local agent, which
// answers inside a session only.
func (c *Config) FirstNonACPModelID() string {
	ids := make([]string, 0, len(c.Models))
	for _, m := range c.ChatModels() {
		if s := strings.TrimSpace(m.Model); s != "" && !c.ModelRunsACPAgent(s) {
			ids = append(ids, s)
		}
	}
	sort.Strings(ids)
	if len(ids) == 0 {
		return ""
	}
	return ids[0]
}

// MatchModelID resolves a model a person named to a configured models[].model.
// A whole name wins: the exact selector, then the id in any letter case, then
// the model part after its provider ("qwen3.8-27b" for
// "neuraldeep/qwen3.8-27b", even beside "neuraldeep/qwen3.8-27b-noreason").
// Otherwise the name is a case-insensitive substring that must name exactly
// one model ("qwen" for "hub/qwen3-coder"). An unknown or an ambiguous name is
// an error listing the candidates, never a guess.
func (c *Config) MatchModelID(want string) (string, error) {
	w := strings.TrimSpace(want)
	if w == "" {
		return "", fmt.Errorf("model is empty")
	}
	if entry := c.FindChatModel(w); entry != nil {
		return entry.Model, nil
	}
	if name := c.DisabledProviderOf(w); name != "" {
		return "", &DisabledProviderError{Name: name}
	}
	if c.decisionOnly(c.FindModelEntry(w)) {
		return "", fmt.Errorf("model %q is decision-only", w)
	}
	var all []string
	for _, m := range c.ChatModels() {
		if id := m.Model; id != "" {
			all = append(all, id)
		}
	}
	ambiguous := func(matches []string) error {
		return fmt.Errorf("model %q is ambiguous (matches: %s)", w, strings.Join(matches, ", "))
	}
	modelPart := func(id string) string {
		if _, name, found := strings.Cut(id, "/"); found {
			return name
		}
		return id
	}
	for _, whole := range []func(string) string{func(id string) string { return id }, modelPart} {
		var matches []string
		for _, id := range all {
			if strings.EqualFold(whole(id), w) {
				matches = append(matches, id)
			}
		}
		switch {
		case len(matches) == 1:
			return matches[0], nil
		case len(matches) > 1:
			return "", ambiguous(matches)
		}
	}
	needle := strings.ToLower(w)
	var matches []string
	for _, id := range all {
		if strings.Contains(strings.ToLower(id), needle) {
			matches = append(matches, id)
		}
	}
	switch len(matches) {
	case 1:
		return matches[0], nil
	case 0:
		return "", fmt.Errorf("unknown model %q (configured: %s)", w, strings.Join(all, ", "))
	default:
		return "", ambiguous(matches)
	}
}

// ResolveLLM merges provider and model configuration for use with internal/llm.
func (c *Config) ResolveLLM(modelRef string) (*ResolvedLLM, error) {
	return c.resolveLLM(modelRef, false)
}

// Validation must accept saved references to paused providers and must not run credential helpers.
func (c *Config) resolveLLM(modelRef string, validateOnly bool) (*ResolvedLLM, error) {
	ref := strings.TrimSpace(modelRef)
	if ref == "" {
		return nil, fmt.Errorf("model is empty")
	}
	entry := c.FindModelEntry(ref)
	if entry == nil {
		return nil, fmt.Errorf("model %q not found in config", modelRef)
	}
	if c.decisionOnly(entry) {
		return nil, fmt.Errorf("model %q is decision-only", ref)
	}
	provName := entry.ProviderName()
	prov := c.FindProvider(provName)
	if prov == nil {
		return nil, fmt.Errorf("model %q: provider %q not found", ref, provName)
	}
	if !validateOnly && !prov.EffectiveEnabled() {
		return nil, &DisabledProviderError{Name: provName}
	}
	if err := entry.validateResponsesProvider(prov.Type); err != nil {
		return nil, err
	}
	if prov.Type == "kimi" {
		meta := entry.KimiMetadata
		mode, region := prov.Mode, prov.Region
		if mode == "" {
			mode = "subscription"
		}
		if region == "" {
			region = "global"
		}
		if meta != nil && (meta.Model != entry.Model || meta.Mode != mode || meta.Region != region) {
			return nil, fmt.Errorf("model %q: Kimi catalog metadata missing or does not match model, mode or region; add it from the current catalog", ref)
		}
		if meta != nil {
			switch meta.Protocol {
			case "kimi", "anthropic", "openai_responses":
			default:
				return nil, fmt.Errorf("model %q: unsupported Kimi protocol %q", ref, meta.Protocol)
			}
		}
	}
	if validateOnly {
		return nil, nil
	}
	var responses ResponsesModelOptions
	if opts := entry.Responses.clone(); opts != nil {
		responses = *opts
	}
	key, err := prov.EffectiveAPIKeyContextErr(context.Background())
	if err != nil && prov.APIKeyRef != "" {
		return nil, err
	}
	return &ResolvedLLM{
		ProviderName: prov.Name,
		ProviderType: prov.Type,
		Mode:         prov.Mode,
		Region:       prov.Region,
		KimiIdentity: prov.KimiIdentity,
		Model:        entry.APIModel(),
		KimiMetadata: entry.KimiMetadata,
		APIKey:       key,
		BaseURL:      prov.APIBase,
		UserAgent:    prov.UserAgent,
		CacheTTL:     prov.CacheTTL,
		ProxyURL:     prov.Proxy,
		AuthPath:     ProviderConfigAuthPath(c.Paths.Home, *prov),
		NoCLILogin:   !c.ProviderMayUseCLILogin(prov.Name, prov.Type),
		MaxTokens:    entry.MaxTokens,
		Temperature:  entry.Temperature,
		TimeoutMS:    prov.TimeoutMS,
		Stream:       entry.EffectiveStream(),
		Responses:    responses,
		ACP:          prov.ACP,
	}, nil
}

// UnsentModelSetting is a models[] setting the provider serving the model never
// sends, so it bounds nothing.
type UnsentModelSetting struct {
	// Model is the models[].model selector the setting sits on.
	Model string
	// Key is the setting's key inside that entry.
	Key string
	// Message says what the setting fails to do and why.
	Message string
}

// Path is the setting's config path, in the selector form the config check and
// the dry run place a finding with.
func (u UnsentModelSetting) Path() string { return "models[" + u.Model + "]." + u.Key }

// UnsentModelSettings reports the models[] settings their provider never sends:
// today max_tokens on a model served by a codex provider, whose backend rejects
// an output cap (max_output_tokens). The loader still accepts them, unlike
// stream: false on the same provider: the settings form seeds max_tokens on
// every model row it adds, and refusing to load would stop a server over a
// value that never did anything. The config check, the dry run and the startup
// log name each one instead, so the value is not taken for a bound.
func (c *Config) UnsentModelSettings() []UnsentModelSetting {
	if c == nil {
		return nil
	}
	var out []UnsentModelSetting
	for i := range c.Models {
		m := &c.Models[i]
		prov := c.FindProvider(m.ProviderName())
		if prov == nil || prov.Type != "codex" || m.MaxTokens <= 0 {
			continue
		}
		out = append(out, UnsentModelSetting{
			Model:   m.Model,
			Key:     "max_tokens",
			Message: "max_tokens bounds nothing on a codex model: the Codex backend takes no output cap, so no request carries it",
		})
	}
	return out
}

// LogUnsentModelSettings writes a startup warning for every setting
// UnsentModelSettings reports. Nothing is logged when there is none.
func (c *Config) LogUnsentModelSettings(log *slog.Logger) {
	if log == nil {
		return
	}
	for _, u := range c.UnsentModelSettings() {
		log.Warn("model setting has no effect", "setting", u.Path(), "detail", u.Message)
	}
}

// ValidateModelsProvidersAndAgent checks providers, models, and agent.model references.
func (c *Config) ValidateModelsProvidersAndAgent() error {
	seenIdentity := make(map[string]struct{})
	seenProv := make(map[string]struct{}, len(c.Providers))
	for i := range c.Providers {
		c.Providers[i].Normalize()
		if err := c.Providers[i].Validate(); err != nil {
			return err
		}
		if _, dup := seenProv[c.Providers[i].Name]; dup {
			return fmt.Errorf("providers: duplicate name %q", c.Providers[i].Name)
		}
		seenProv[c.Providers[i].Name] = struct{}{}
		if id := c.Providers[i].KimiIdentity; id != "" {
			if _, ok := seenIdentity[id]; ok {
				return fmt.Errorf("providers: duplicate kimi_identity %q", id)
			}
			seenIdentity[id] = struct{}{}
		}
	}

	seenModel := make(map[string]struct{}, len(c.Models))
	for i := range c.Models {
		c.Models[i].Normalize()
		if err := c.Models[i].Validate(); err != nil {
			return err
		}
		if _, dup := seenModel[c.Models[i].Model]; dup {
			return fmt.Errorf("models: duplicate model %q", c.Models[i].Model)
		}
		seenModel[c.Models[i].Model] = struct{}{}
		pn := c.Models[i].ProviderName()
		prov := c.FindProvider(pn)
		if prov == nil {
			return fmt.Errorf("models[%s]: unknown provider %q", c.Models[i].Model, pn)
		}
		if err := c.Models[i].validateResponsesProvider(prov.Type); err != nil {
			return err
		}
		if d := c.Models[i].Decisions; d != nil && d.Enable {
			if err := ValidateDecisionsProvider(prov); err != nil {
				return fmt.Errorf("models[%s].decisions: %w", c.Models[i].Model, err)
			}
		}
		// The Codex backend serves the Responses API over SSE only, so it cannot honor
		// the documented meaning of stream: false (one blocking request). Refuse the
		// combination instead of quietly buffering a stream and calling it non-streaming.
		if prov.Type == "codex" && !c.Models[i].EffectiveStream() {
			return fmt.Errorf("models[%s]: stream: false is unsupported by the codex provider, whose backend is streaming-only", c.Models[i].Model)
		}
	}

	if err := c.validateToolsets(); err != nil {
		return err
	}
	if err := c.validateDecisionsModelReference(); err != nil {
		return err
	}

	if len(c.Models) > 0 {
		// agent.model is optional: interactive surfaces pick a model per
		// session, and unattended paths that need one (coddy -p, coddy acp,
		// API calls without a model selector) report the missing default when
		// they resolve it. A name that is set must still resolve.
		if rm := strings.TrimSpace(c.Agent.Model); rm != "" && c.FindModelEntry(rm) == nil {
			return fmt.Errorf("agent.model %q: not found in models list", rm)
		}
	}
	for _, setting := range []struct {
		key  string
		refs []string
	}{
		{"agent.model", []string{c.Agent.Model}},
		{"compaction.model", []string{c.Compaction.Model}},
		{"compaction.fallback_models", c.Compaction.FallbackModels},
		{"memory.model", []string{c.Memory.Model}},
		{"memory.fallback_models", c.Memory.FallbackModels},
		{"supervisor.model", []string{c.Supervisor.Model}},
	} {
		for _, ref := range setting.refs {
			if c.decisionOnly(c.FindModelEntry(ref)) {
				return fmt.Errorf("%s %q: model is decision-only", setting.key, ref)
			}
		}
	}
	return nil
}
