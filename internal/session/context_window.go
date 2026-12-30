package session

// Context windows: the size of the window a session's model reads, which the
// composer context ring (GET /v1/models), usage_update and the automatic
// compaction trigger all measure against. Every reader applies one order: the
// model's max_context_tokens, then the window its provider's model listing
// reports, then config.DefaultContextWindowTokens. Before this cache the web UI
// drew its ring against a fallback window while the trigger, which only read
// max_context_tokens, stayed off for the same model (issue #245).
//
// The manager owns one cache of the listings. Readers never wait on it: a turn
// being admitted and the model list being served fetch what is missing, and
// wait a bounded moment for a listing that has never answered, so the first
// turn of a session already sees the provider's number.

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	"github.com/EvilFreelancer/coddy-agent/internal/statistics"
)

const (
	// ContextWindowWait bounds how long a caller waits for a provider listing
	// that has never answered; past it the default window serves until the
	// fetch completes.
	ContextWindowWait = 3 * time.Second
	// contextWindowTTL is how long a fetched listing is trusted before the next
	// caller refreshes it (the old windows keep serving meanwhile).
	contextWindowTTL = time.Hour
	// contextWindowRetry is how long a failed listing is not asked again.
	contextWindowRetry = 5 * time.Minute
	// contextWindowFetchTimeout bounds one listing request, credential helper
	// included.
	contextWindowFetchTimeout = 20 * time.Second
)

// Sources of a resolved context window.
const (
	// ContextWindowFromConfig is the model's own max_context_tokens.
	ContextWindowFromConfig = "config"
	// ContextWindowFromProvider is the window the provider's model listing reports.
	ContextWindowFromProvider = "provider"
	// ContextWindowDefault is config.DefaultContextWindowTokens.
	ContextWindowDefault = "default"
)

// providerContextWindows reads the provider-reported windows a manager has
// cached, and fetches the ones it lacks; the manager hands itself to every
// state it registers. The same listing names the request parameters each model
// takes (ModelParameters).
type providerContextWindows interface {
	reportedContextWindow(cfg *config.Config, ent *config.ModelEntry) (int, bool)
	reportedCodexBudget(cfg *config.Config, ent *config.ModelEntry) llm.CodexTurnBudget
	AwaitContextWindows(ctx context.Context, cfg *config.Config, modelRefs []string, maxWait time.Duration)
	ModelParameters(cfg *config.Config, providerName, apiModel string) []string
}

// ModelListerFunc lists a provider's models; llm.ListModels in production.
type ModelListerFunc func(ctx context.Context, in llm.ProviderInput) ([]llm.ModelEntry, error)

type contextWindowEntry struct {
	// provider names the row whose listing this is.
	provider string
	// gen counts the credential changes of the row (ForgetContextWindows): a
	// read that returns under another gen than it started with is dropped.
	gen int
	// cancel calls off the running read; nil while idle.
	cancel context.CancelFunc
	// windows maps the API model id to its reported window; nil until the
	// listing answered once.
	windows   map[string]int
	reasoning map[string]config.CodexReasoning
	// params maps the API model id to the request parameters the listing says
	// it takes (supported_parameters); a model the listing names none for is
	// absent.
	params    map[string][]string
	prices    map[string]statistics.Price
	budgets   map[string]llm.CodexTurnBudget
	fetchedAt time.Time
	failedAt  time.Time
	// inflight is closed when the running fetch ends; nil while idle.
	inflight chan struct{}
}

type contextWindowState struct {
	mu      sync.Mutex
	entries map[string]*contextWindowEntry
	// detached holds the reads a credential change called off
	// (ForgetContextWindows) until they return: no entry waits for them any
	// more, but WaitContextWindowsIdle still does.
	detached map[chan struct{}]struct{}
	list     ModelListerFunc
	now      func() time.Time
}

// resolveContextWindow applies the resolution order for modelRef. tokens is 0
// only when modelRef names no configured model.
func resolveContextWindow(cfg *config.Config, modelRef string, reported providerContextWindows) (tokens int, source string) {
	if cfg == nil {
		return 0, ""
	}
	ent := cfg.FindModelEntry(modelRef)
	if ent == nil {
		return 0, ""
	}
	if ent.MaxContextTokens > 0 {
		return ent.MaxContextTokens, ContextWindowFromConfig
	}
	if reported != nil {
		if n, ok := reported.reportedContextWindow(cfg, ent); ok {
			return n, ContextWindowFromProvider
		}
	}
	return config.DefaultContextWindowTokens, ContextWindowDefault
}

// providerListsContextWindows reports whether a provider's model listing is
// worth asking for context windows: the NeuralDeep hub reports them, an
// OpenAI-compatible server behind an explicit api_base (vLLM, OpenRouter,
// LM Studio, the hub itself on type openai) may, the Devin catalog reports one
// per family, the Codex catalog one per model, Anthropic one per model as
// max_input_tokens, and api.openai.com does not.
func providerListsContextWindows(p *config.ProviderConfig) bool {
	if p == nil {
		return false
	}
	switch strings.TrimSpace(p.Type) {
	case "neuraldeep", "devin", "codex", "anthropic", "kimi", "opencode":
		return true
	case "openai":
		return strings.TrimSpace(p.APIBase) != ""
	default:
		return false
	}
}

// contextWindowKey names the listing a provider row reads. Codex, Kimi and OpenCode
// add an account fingerprint in contextWindowCacheKey.
func contextWindowKey(p *config.ProviderConfig) string {
	return strings.Join([]string{
		strings.TrimSpace(p.Type),
		strings.TrimSpace(p.Name),
		strings.TrimRight(strings.TrimSpace(p.APIBase), "/"),
		strings.TrimSpace(p.Proxy),
		strings.TrimSpace(p.UserAgent),
	}, "|")
}

func contextWindowCacheKey(cfg *config.Config, p *config.ProviderConfig) string {
	key := contextWindowKey(p)
	if p.APIKeyRef != "" {
		return key + "|" + providerUsageFingerprint(*p, "", false)
	}
	if p.Type == "codex" {
		return key + "|" + llm.CodexCatalogFingerprint(*p, config.ProviderConfigAuthPath(cfg.Paths.Home, *p), cfg.ProviderMayUseCLILogin(p.Name, p.Type))
	}
	if p.Type == "opencode" {
		return key + "|" + llm.OpenCodeUsageFingerprint(*p, config.ProviderConfigAuthPath(cfg.Paths.Home, *p))
	}
	if strings.TrimSpace(p.Type) != "kimi" {
		return key
	}
	fingerprint := providerUsageFingerprint(*p, config.ProviderConfigAuthPath(cfg.Paths.Home, *p), cfg.ProviderMayUseCLILogin(p.Name, p.Type))
	return key + "|" + fingerprint
}

// ContextWindowFor resolves the window of an arbitrary configured model on the
// same cache, for a reader that measures against a model other than the
// session's - the compaction summarizer, which compaction.model may point at a
// model with a window of its own.
func (s *State) ContextWindowFor(cfg *config.Config, modelRef string) (tokens int, source string) {
	if s == nil || cfg == nil {
		return 0, ""
	}
	if strings.TrimSpace(modelRef) == "" {
		return s.ContextWindow(cfg)
	}
	return resolveContextWindow(cfg, modelRef, s.contextWindows)
}

// ModelParameters is what the provider listing of this session's manager says
// apiModel of the row providerName takes, nil when nothing is known (a state no
// manager built, a listing not read yet). The request of a turn reads it
// (llm.ProviderInput.SupportedParameters).
func (s *State) ModelParameters(cfg *config.Config, providerName, apiModel string) []string {
	if s == nil || s.contextWindows == nil {
		return nil
	}
	return s.contextWindows.ModelParameters(cfg, providerName, apiModel)
}

// CodexTurnBudget reads the same snapshot used for context windows.
func (s *State) CodexTurnBudget(cfg *config.Config, modelRef string) llm.CodexTurnBudget {
	if s.contextWindows == nil || cfg == nil {
		return llm.CodexTurnBudget{}
	}
	return s.contextWindows.reportedCodexBudget(cfg, cfg.FindModelEntry(modelRef))
}

func (m *Manager) reportedCodexBudget(cfg *config.Config, ent *config.ModelEntry) llm.CodexTurnBudget {
	if ent == nil {
		return llm.CodexTurnBudget{}
	}
	prov := cfg.FindProvider(ent.ProviderName())
	if prov == nil || prov.Type != "codex" {
		return llm.CodexTurnBudget{}
	}
	key := contextWindowCacheKey(cfg, prov)
	m.windows.mu.Lock()
	defer m.windows.mu.Unlock()
	if e := m.windows.entries[key]; e != nil {
		return e.budgets[ent.APIModel()]
	}
	return llm.CodexTurnBudget{}
}

// AwaitContextWindow makes sure the window of modelRef is read before a
// request measures against it - the model a running turn just switched to -
// waiting up to ContextWindowWait, or until ctx ends, for a provider listing
// that has never answered. A state no manager built has nothing to fetch.
func (s *State) AwaitContextWindow(ctx context.Context, cfg *config.Config, modelRef string) {
	if s == nil || cfg == nil || s.contextWindows == nil || strings.TrimSpace(modelRef) == "" {
		return
	}
	s.contextWindows.AwaitContextWindows(ctx, cfg, []string{modelRef}, ContextWindowWait)
}

// ContextWindow resolves the context window of modelRef without waiting: the
// model's max_context_tokens, then the window its provider's listing reported
// the last time it was read, then config.DefaultContextWindowTokens. tokens is
// 0 only when modelRef names no configured model.
func (m *Manager) ContextWindow(cfg *config.Config, modelRef string) (tokens int, source string) {
	return resolveContextWindow(cfg, modelRef, m)
}

func (m *Manager) reportedContextWindow(cfg *config.Config, ent *config.ModelEntry) (int, bool) {
	prov := cfg.FindProvider(ent.ProviderName())
	if !providerListsContextWindows(prov) {
		return 0, false
	}
	_, apiModel, err := config.SplitModelRef(ent.Model)
	if err != nil {
		return 0, false
	}
	key := contextWindowCacheKey(cfg, prov)
	m.windows.mu.Lock()
	defer m.windows.mu.Unlock()
	e := m.windows.entries[key]
	if e == nil {
		return 0, false
	}
	n := e.windows[apiModel]
	return n, n > 0
}

// ModelParameters returns what the cached listing of the row providerName says
// apiModel takes, nil when nothing is known: a row whose listing is not read
// for windows, a listing not read yet, a model it names no parameters for. It
// never fetches; AwaitContextWindows does.
func (m *Manager) ModelParameters(cfg *config.Config, providerName, apiModel string) []string {
	if cfg == nil {
		return nil
	}
	prov := cfg.FindProvider(providerName)
	if !providerListsContextWindows(prov) {
		return nil
	}
	key := contextWindowCacheKey(cfg, prov)
	m.windows.mu.Lock()
	defer m.windows.mu.Unlock()
	e := m.windows.entries[key]
	if e == nil {
		return nil
	}
	// A copy: the cache outlives the request that reads it.
	return slices.Clone(e.params[apiModel])
}

// listingWanted reports whether a model's provider listing has anything to
// tell its sessions: the window, unless max_context_tokens names it, and the
// Codex reasoning presets, or the parameters a compatible server accepts.
func listingWanted(cfg *config.Config, ent *config.ModelEntry, prov *config.ProviderConfig) bool {
	if ent.MaxContextTokens <= 0 || (prov.Type == "codex" && (ent.ReasoningLevels == nil || slices.Contains(*ent.ReasoningLevels, "ultra"))) {
		return true
	}
	if prov.Type == "codex" && ent.ReasoningLevels != nil {
		return slices.Contains(*ent.ReasoningLevels, config.ReasoningPersistent)
	}
	return strings.TrimSpace(prov.Type) == "openai" && len(cfg.ReasoningLevelsFor(ent)) > 0
}

// CodexReasoning implements config.CodexCatalog. Callers never perform
// network I/O while reading a setting.
func (w *contextWindowState) CodexReasoning(cfg *config.Config, prov *config.ProviderConfig, model string) config.CodexReasoning {
	key := contextWindowCacheKey(cfg, prov)
	w.mu.Lock()
	defer w.mu.Unlock()
	if e := w.entries[key]; e != nil {
		row := e.reasoning[model]
		row.Levels = slices.Clone(row.Levels)
		return row
	}
	return config.CodexReasoning{}
}

// AwaitCodexReasoning joins the same bounded catalog read as /v1/models.
// Manual lists only need that lookup to map Ultra to its backend effort.
func (m *Manager) AwaitCodexReasoning(ctx context.Context, cfg *config.Config, ref string) {
	if cfg == nil {
		return
	}
	if ent := cfg.FindModelEntry(ref); ent != nil && ent.ReasoningLevels != nil && !slices.Contains(*ent.ReasoningLevels, "ultra") {
		return
	}
	m.AwaitCodexCatalog(ctx, cfg, ref)
}

// AwaitCodexCatalog lets Settings detect levels even for a manual override
// or a model that hasn't been saved yet.
func (m *Manager) AwaitCodexCatalog(ctx context.Context, cfg *config.Config, ref string) {
	if m == nil || cfg == nil || ctx.Err() != nil {
		return
	}
	name, _, err := config.SplitModelRef(ref)
	if err != nil {
		return
	}
	p := cfg.FindProvider(name)
	if p == nil || p.Type != "codex" {
		return
	}
	if done := m.refreshContextWindows(cfg, *p, contextWindowCacheKey(cfg, p)); done != nil {
		timer := time.NewTimer(ContextWindowWait)
		defer timer.Stop()
		select {
		case <-ctx.Done():
		case <-timer.C:
		case <-done:
		}
	}
}

// AwaitContextWindows makes sure the listings behind modelRefs are cached or
// being fetched, and waits up to maxWait (or until ctx ends) for the ones that
// have never answered. It returns at once when every listing is cached, failed
// recently, or does not apply (a model with max_context_tokens and nothing else
// to learn from the listing, a provider that reports no windows); a listing
// past its TTL is refreshed in the background while its windows keep serving.
func (m *Manager) AwaitContextWindows(ctx context.Context, cfg *config.Config, modelRefs []string, maxWait time.Duration) {
	if cfg == nil {
		return
	}
	var waits []<-chan struct{}
	// A price-only refresh must not delay a turn. A later model on the
	// same row may still need the window and can join that same read.
	seen := make(map[string]bool)
	for _, ref := range modelRefs {
		ent := cfg.FindModelEntry(strings.TrimSpace(ref))
		if ent == nil {
			continue
		}
		prov := cfg.FindProvider(ent.ProviderName())
		if !providerListsContextWindows(prov) {
			continue
		}
		wait := listingWanted(cfg, ent, prov)
		if !wait && prov.Type != "opencode" {
			continue
		}
		if waited, started := seen[prov.Name]; started && (waited || !wait) {
			continue
		}
		seen[prov.Name] = wait
		key := contextWindowCacheKey(cfg, prov)
		if ch := m.refreshContextWindows(cfg, *prov, key); ch != nil && wait {
			waits = append(waits, ch)
		}
	}
	if len(waits) == 0 || maxWait <= 0 {
		return
	}
	timer := time.NewTimer(maxWait)
	defer timer.Stop()
	for _, ch := range waits {
		select {
		case <-ch:
		case <-timer.C:
			return
		case <-ctx.Done():
			return
		}
	}
}

// refreshContextWindows starts a fetch of a provider's listing unless one is
// running, fresh, or failed recently. It returns a channel to wait on only
// when the listing has never answered; stale windows serve while they refresh.
func (m *Manager) refreshContextWindows(cfg *config.Config, prov config.ProviderConfig, key string) <-chan struct{} {
	w := &m.windows
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.entries == nil {
		w.entries = make(map[string]*contextWindowEntry)
	}
	e := w.entries[key]
	if e == nil {
		e = &contextWindowEntry{provider: prov.Name}
		w.entries[key] = e
	}
	if e.inflight != nil {
		if e.windows == nil {
			return e.inflight
		}
		return nil
	}
	now := w.nowLocked()
	if !e.fetchedAt.IsZero() && now.Sub(e.fetchedAt) < contextWindowTTL {
		return nil
	}
	if !e.failedAt.IsZero() && now.Sub(e.failedAt) < contextWindowRetry {
		return nil
	}
	done := make(chan struct{})
	e.inflight = done
	gen := e.gen
	list := w.list
	if list == nil {
		list = llm.ListModels
	}
	authPath := config.ProviderConfigAuthPath(cfg.Paths.Home, prov)
	ctx, cancel := context.WithTimeout(context.Background(), contextWindowFetchTimeout)
	e.cancel = cancel
	go func() {
		defer close(done)
		defer cancel()
		apiKey, err := prov.EffectiveAPIKeyContextErr(ctx)
		var models []llm.ModelEntry
		if err == nil || prov.APIKeyRef == "" {
			models, err = list(ctx, llm.ProviderInput{
				Name:         prov.Name,
				Type:         prov.Type,
				Mode:         prov.Mode,
				Region:       prov.Region,
				KimiIdentity: prov.KimiIdentity,
				APIKey:       apiKey,
				BaseURL:      prov.APIBase,
				UserAgent:    prov.UserAgent,
				ProxyURL:     prov.Proxy,
				AuthPath:     authPath,
				// The same account a request of this row would use.
				NoCLILogin: !cfg.ProviderMayUseCLILogin(prov.Name, prov.Type),
			})
			if err != nil && prov.APIKeyRef != "" {
				// Provider error bodies sometimes echo credentials.
				err = fmt.Errorf("protected provider model listing failed")
			}
		}
		// Computing the account fingerprint can read the login file.
		currentKey := contextWindowCacheKey(cfg, &prov)
		w.mu.Lock()
		defer w.mu.Unlock()
		if e.gen != gen {
			// A credential change called this read off and let it go: what it
			// brought describes the previous credential, and the entry may
			// already run the read of the new one, which this one leaves alone.
			delete(w.detached, done)
			return
		}
		if currentKey != key {
			e.inflight, e.cancel = nil, nil
			return
		}
		e.inflight = nil
		e.cancel = nil
		if err != nil {
			e.failedAt = w.nowLocked()
			m.log.Debug("provider model listing unavailable; context windows fall back to max_context_tokens or the default",
				"provider", prov.Name, "error", err)
			return
		}
		e.budgets = nil
		windows := make(map[string]int, len(models))
		params := make(map[string][]string)
		var efforts map[string]config.CodexReasoning
		var prices map[string]statistics.Price
		for _, model := range models {
			if prov.Type == "codex" && model.ReasoningLevels != nil {
				if efforts == nil {
					efforts = make(map[string]config.CodexReasoning)
				}
				efforts[model.ID] = config.CodexReasoning{Levels: slices.Clone(*model.ReasoningLevels), Default: model.ReasoningDefault, Ultra: model.CodexUltraEffort}
			}
			if model.ContextWindow > 0 {
				windows[model.ID] = model.ContextWindow
			}
			if p := model.Price; p != nil && prov.Type == "opencode" {
				if prices == nil {
					prices = make(map[string]statistics.Price)
				}
				prices[model.ID] = statistics.Price{Input: p.Input, Output: p.Output, Cached: p.Cached, Currency: statistics.CurrencyUSD}
			}
			if model.PersistentBudget.Duration > 0 && prov.Type == "codex" {
				if e.budgets == nil {
					e.budgets = make(map[string]llm.CodexTurnBudget)
				}
				e.budgets[model.ID] = model.PersistentBudget
			}
			if model.SupportedParameters != nil {
				params[model.ID] = model.SupportedParameters
			}
		}
		e.windows = windows
		e.params = params
		e.reasoning = efforts
		e.prices = prices
		e.fetchedAt = w.nowLocked()
		e.failedAt = time.Time{}
		m.log.Debug("provider context windows read", "provider", prov.Name, "models", len(windows))
	}()
	if e.windows == nil {
		return done
	}
	return nil
}

func (w *contextWindowState) nowLocked() time.Time {
	if w.now != nil {
		return w.now()
	}
	return time.Now()
}

// ForgetContextWindows makes the next reader of the provider row named
// providerName read its model listing again, instead of trusting the last
// read for the rest of its hour or waiting out the retry backoff of a failed
// one. The credential handlers call it after a login or a logout: a read that
// failed for want of a sign-in says nothing once the row signs in, and a
// listing read with another account may lack the models this one is offered.
// For Codex, Kimi and OpenCode the old listing is cleared. Other providers serve the
// windows already read until the next read lands. A read still out asks
// with the previous credential: it is called off and let go, so the next
// reader starts the read of the new credential at once instead of waiting for
// it, and whatever it brings is dropped.
func (m *Manager) ForgetContextWindows(providerName string) {
	w := &m.windows
	w.mu.Lock()
	defer w.mu.Unlock()
	for key, e := range w.entries {
		if e.provider != providerName {
			continue
		}
		e.gen++
		e.reasoning = nil
		if strings.HasPrefix(key, "codex|") || strings.HasPrefix(key, "kimi|") || strings.HasPrefix(key, "opencode|") {
			e.prices = nil
			e.windows, e.params = nil, nil
		}
		e.budgets = nil
		e.fetchedAt = time.Time{}
		e.failedAt = time.Time{}
		if e.inflight != nil {
			e.cancel()
			if w.detached == nil {
				w.detached = make(map[chan struct{}]struct{})
			}
			w.detached[e.inflight] = struct{}{}
			e.inflight, e.cancel = nil, nil
		}
	}
}

// SetContextWindowLister replaces how provider listings are read (and the
// clock their freshness is measured with): stands and tests point it at a
// stand-in instead of the network. nil restores llm.ListModels and time.Now.
// Cached listings are dropped.
func (m *Manager) SetContextWindowLister(list ModelListerFunc, now func() time.Time) {
	m.windows.mu.Lock()
	defer m.windows.mu.Unlock()
	m.windows.list = list
	m.windows.now = now
	m.windows.entries = nil
}

// WaitContextWindowsIdle blocks until every in-flight listing fetch returned,
// or the timeout passes. It waits on the fetches themselves rather than on a
// counter: a fetch started while the wait is in flight is picked up by the
// next round, and no wait outlives this call.
func (m *Manager) WaitContextWindowsIdle(timeout time.Duration) error {
	deadline := time.NewTimer(timeout)
	defer deadline.Stop()
	for {
		inflight := m.inflightContextWindowFetches()
		if len(inflight) == 0 {
			return nil
		}
		for _, ch := range inflight {
			select {
			case <-ch:
			case <-deadline.C:
				return fmt.Errorf("provider listing fetches still running after %s", timeout)
			}
		}
	}
}

// inflightContextWindowFetches snapshots the fetches running right now, the
// ones a credential change called off included.
func (m *Manager) inflightContextWindowFetches() []chan struct{} {
	m.windows.mu.Lock()
	defer m.windows.mu.Unlock()
	var out []chan struct{}
	for _, e := range m.windows.entries {
		if e.inflight != nil {
			out = append(out, e.inflight)
		}
	}
	for ch := range m.windows.detached {
		out = append(out, ch)
	}
	return out
}
