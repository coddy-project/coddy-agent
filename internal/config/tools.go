package config

import (
	"fmt"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/EvilFreelancer/coddy-agent/internal/webfs"
)

// Permission mode constants: the modes a session runs under.
const (
	// PermModeAsk asks for user approval before each shell command and each file write.
	PermModeAsk = "ask"
	// PermModeAcceptEdits auto-approves file writes but still asks for shell commands.
	PermModeAcceptEdits = "accept_edits"
	// PermModeBypass skips all permission prompts (use only in fully trusted environments).
	PermModeBypass = "bypass"
)

// Tools is the YAML tools section (key tools).
type Tools struct {
	// PermissionMode is not read from config.yaml any more: a new session
	// starts in the mode the operator chose last (<home>/permission-mode.json,
	// permission_default.go) and keeps its own in its session.json. The field
	// is the fallback for a Config built in code (an embedder, a test): the
	// mode a session manager over it gives new sessions while nothing was
	// chosen. Values: "ask" (default), "accept_edits", "bypass".
	PermissionMode   string   `yaml:"-"`
	CommandAllowlist []string `yaml:"command_allowlist"`

	// SSHConnectTimeout is the TCP dial timeout for SSH connections in seconds (default: 30).
	SSHConnectTimeout int `yaml:"ssh_connect_timeout"`

	// OutputLimits caps how many lines each tool result or error may return into
	// the LLM context. Enabled limits also activate the tooling-layer hard byte
	// safety ceiling so a huge single line cannot bypass them.
	OutputLimits ToolOutputLimits `yaml:"output_limits"`

	// Background bounds commands the agent runs as background tasks.
	Background ToolBackground `yaml:"background"`

	// PreviewServer is where the preview_server tool listens when the agent
	// serves project files for the operator to open in a browser.
	PreviewServer ToolPreviewServer `yaml:"preview_server"`

	// PreviewPublish is the published-preview channel: one static origin on a
	// fixed address over one artifact root, which a reverse proxy can keep
	// private and serve under a stable prefix.
	PreviewPublish ToolPreviewPublish `yaml:"preview_publish"`

	// Canvas governs the canvas of the web UI: the canvas_show and
	// canvas_inspect tools and what a frame's page may load.
	Canvas ToolCanvas `yaml:"canvas"`

	// WebSearch picks the search engines the websearch tool asks, and bounds
	// how long it may wait for them.
	WebSearch ToolWebSearch `yaml:"websearch"`

	// HTTPRequest is the policy of the http_request tool: the addresses it may
	// reach without asking the operator, and the headers every request sends.
	HTTPRequest ToolHTTPRequest `yaml:"http_request"`
}

// Search engine names accepted in tools.websearch.engines.
const (
	WebSearchEngineBrave    = "brave"
	WebSearchEngineBing     = "bing"
	WebSearchEngineDDG      = "ddg"
	WebSearchEngineGoogle   = "google"
	WebSearchEngineSearXNG  = "searxng"
	WebSearchEngineDeepSeek = "deepseek"
)

// Defaults for tools.websearch. A blocked engine answers fast - a challenge
// page costs one round trip, not a timeout - so the per-engine budget only has
// to cover a stalled connection, and the total budget is what stops one such
// connection holding the turn.
const (
	WebSearchDefaultEngineTimeoutSeconds = 8
	WebSearchDefaultTotalTimeoutSeconds  = 20
	WebSearchDefaultMaxConcurrent        = 4
	WebSearchDefaultSnippetChars         = 320
	WebSearchDefaultCacheTTLSeconds      = 300
)

// WebSearchBraveAPIKeyEnv is the environment variable the Brave engine reads
// its API key from when tools.websearch.brave_api_key is empty, so the key can
// live in the environment or ${CODDY_HOME}/.env rather than in config.yaml.
const WebSearchBraveAPIKeyEnv = "BRAVE_API_KEY" //nolint:gosec // G101: the name of an environment variable, not a credential

// WebSearchDeepSeekAPIKeyEnv is the environment variable the DeepSeek engine
// reads its API key from when tools.websearch.deepseek_api_key is empty, the
// same convention as BRAVE_API_KEY. DeepSeek's Search API is key-only - there
// is no HTML page to scrape - so without a key the engine is unavailable.
const WebSearchDeepSeekAPIKeyEnv = "DEEPSEEK_API_KEY" //nolint:gosec // G101: the name of an environment variable, not a credential

// WebSearchDefaultEngines is what the tool asks when the operator named no
// engines: Brave first, Bing behind it. DuckDuckGo and Google are deliberately
// absent - measured from a server, DuckDuckGo answers every query with an
// anti-bot interstitial and Google serves a page whose results are rendered in
// the browser, so asking them by default buys a round trip and a permanent red
// line in the engine report. An operator whose egress they still serve names
// them explicitly.
func WebSearchDefaultEngines() []string {
	return []string{WebSearchEngineBrave, WebSearchEngineBing}
}

// KnownWebSearchEngines lists every backend tools.websearch.engines accepts.
func KnownWebSearchEngines() []string {
	return []string{
		WebSearchEngineBrave, WebSearchEngineBing, WebSearchEngineDDG,
		WebSearchEngineGoogle, WebSearchEngineSearXNG, WebSearchEngineDeepSeek,
	}
}

// ToolWebSearch is the YAML tools.websearch section: which search engines the
// websearch tool asks, in what order their results merge, and what it is
// allowed to spend asking them.
type ToolWebSearch struct {
	// Engines is the backends to ask, in merge order. Unset means
	// WebSearchDefaultEngines; an unknown name is a configuration error rather
	// than a silently skipped engine.
	Engines []string `yaml:"engines"`

	// EngineTimeoutSeconds bounds one backend. 0 uses the default.
	EngineTimeoutSeconds int `yaml:"engine_timeout_seconds"`

	// TotalTimeoutSeconds bounds the whole call, however many engines it asks.
	TotalTimeoutSeconds int `yaml:"total_timeout_seconds"`

	// MaxConcurrentEngines caps how many backends are in flight at once.
	MaxConcurrentEngines int `yaml:"max_concurrent_engines"`

	// SnippetChars caps one result's description. A full paragraph per row,
	// multiplied by fifteen rows, is a measurable share of the context window.
	SnippetChars int `yaml:"snippet_chars"`

	// CacheTTLSeconds is how long an engine's answer to one query is reused.
	// It keeps a model that reaches for the same search twice from asking the
	// engine twice. 0 uses the default; a negative value turns caching off.
	CacheTTLSeconds int `yaml:"cache_ttl_seconds"`

	// SearXNGURL is the base address of the operator's own SearXNG instance,
	// asked over its JSON API. A self-hosted aggregator is the durable answer
	// to every way a scraped engine fails, and it usually listens on localhost
	// or a LAN address - which is why this address is not held to the SSRF
	// rules webfetch applies to a URL the model chose.
	SearXNGURL string `yaml:"searxng_url"`

	// BraveAPIKey routes the Brave backend to the official Search API instead
	// of reading the public result page: a stable contract with no parser to
	// break when Brave redeploys its front end.
	BraveAPIKey string `yaml:"brave_api_key"`

	// DeepSeekAPIKey is the DeepSeek Search API key. DeepSeek's search has no
	// public page to scrape, so this engine works only with a key - set either
	// here or in the DEEPSEEK_API_KEY environment variable (or ${CODDY_HOME}/.env).
	DeepSeekAPIKey string `yaml:"deepseek_api_key"`
}

// validate rejects negative bounds and unknown engine names, and refuses an
// engine the configuration cannot actually reach.
func (w *ToolWebSearch) validate() error {
	for name, v := range map[string]int{
		"engine_timeout_seconds": w.EngineTimeoutSeconds,
		"total_timeout_seconds":  w.TotalTimeoutSeconds,
		"max_concurrent_engines": w.MaxConcurrentEngines,
		"snippet_chars":          w.SnippetChars,
	} {
		if v < 0 {
			return fmt.Errorf("tools.websearch.%s: must be >= 0", name)
		}
	}
	known := make(map[string]bool, len(KnownWebSearchEngines()))
	for _, e := range KnownWebSearchEngines() {
		known[e] = true
	}
	usesSearXNG := false
	for i, e := range w.Engines {
		e = strings.ToLower(strings.TrimSpace(e))
		w.Engines[i] = e
		if e == "" {
			return fmt.Errorf("tools.websearch.engines[%d]: empty engine name", i)
		}
		if !known[e] {
			return fmt.Errorf("tools.websearch.engines[%d]: unknown engine %q (known: %s)",
				i, e, strings.Join(KnownWebSearchEngines(), ", "))
		}
		if e == WebSearchEngineSearXNG {
			usesSearXNG = true
		}
	}
	if u := strings.TrimSpace(w.SearXNGURL); u != "" {
		if err := validateSearXNGURL(u); err != nil {
			return err
		}
	} else if usesSearXNG {
		return fmt.Errorf("tools.websearch: engine %q needs tools.websearch.searxng_url", WebSearchEngineSearXNG)
	}
	return nil
}

// validateSearXNGURL checks the operator's SearXNG address. Unlike the URL
// webfetch is handed, this one comes from the configuration rather than from
// the model, and the instances it names normally live on localhost or a LAN
// address - so private ranges are allowed on purpose: refusing them would
// refuse exactly the deployments this engine exists for.
//
// What is refused is the link-local range, where no SearXNG listens and where
// the cloud metadata service does. That is the one address at which a value
// typed wrong, or staged by the model through config_set, turns a search into
// a credential read. A hostname is resolved before the check, because a name
// pointing there reaches it just as well as the literal address does.
func validateSearXNGURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("tools.websearch.searxng_url: %w", err)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return fmt.Errorf("tools.websearch.searxng_url: scheme must be http or https, got %q", u.Scheme)
	}
	if u.Host == "" {
		return fmt.Errorf("tools.websearch.searxng_url: no host in %q", raw)
	}
	host := u.Hostname()
	if ip := net.ParseIP(host); ip != nil {
		if err := checkSearXNGIP(ip); err != nil {
			return fmt.Errorf("tools.websearch.searxng_url: %w", err)
		}
		return nil
	}
	// A name that does not resolve is not a configuration error: an instance
	// that is down, or a name only the run host knows, is a runtime problem
	// the engine reports rather than a reason to refuse the whole file.
	ips, err := net.LookupIP(host)
	if err != nil {
		return nil
	}
	for _, ip := range ips {
		if err := checkSearXNGIP(ip); err != nil {
			return fmt.Errorf("tools.websearch.searxng_url: %q resolves to %w", host, err)
		}
	}
	return nil
}

// checkSearXNGIP refuses the link-local range and nothing else. Loopback and
// private addresses are where a self-hosted instance actually lives.
func checkSearXNGIP(ip net.IP) error {
	if ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() {
		return fmt.Errorf("%s, a link-local address where the cloud metadata service lives, not a search instance", ip)
	}
	return nil
}

// Defaults for tools.background.
const (
	BackgroundDefaultMaxConcurrent     = 20
	BackgroundDefaultTimeoutSeconds    = 900
	BackgroundDefaultMaxTimeoutSeconds = 3600
	BackgroundDefaultOutputBufferBytes = 262144
)

// ToolBackground is the YAML tools.background section. It governs run_command
// calls that ask to run detached, and the task pool that owns them.
type ToolBackground struct {
	// Enabled exposes the background option on run_command and the background
	// task tools. Unset means enabled; set it to false to keep every command in
	// the foreground.
	Enabled *bool `yaml:"enable"`

	// MaxConcurrent is how many background tasks one session may run at once.
	MaxConcurrent int `yaml:"max_concurrent"`

	// DefaultTimeoutSeconds is the hard limit for a task whose caller gave
	// neither a timeout nor a duration estimate.
	DefaultTimeoutSeconds int `yaml:"default_timeout_seconds"`

	// MaxTimeoutSeconds caps whatever timeout the caller or the estimate asked
	// for, so no single task can outlive the ceiling the operator set.
	MaxTimeoutSeconds int `yaml:"max_timeout_seconds"`

	// OutputBufferBytes is how much of each task's output stays in memory for
	// the status ticker. The full log is still written to the session bundle.
	OutputBufferBytes int `yaml:"output_buffer_bytes"`
}

// ResolvedEnabled reports whether background execution is offered, defaulting to
// true when the field is unset.
func (b *ToolBackground) ResolvedEnabled() bool {
	if b == nil || b.Enabled == nil {
		return true
	}
	return *b.Enabled
}

// Resolved returns the section with every unset knob replaced by its default.
func (b *ToolBackground) Resolved() ToolBackground {
	out := ToolBackground{}
	if b != nil {
		out = *b
	}
	if out.MaxConcurrent <= 0 {
		out.MaxConcurrent = BackgroundDefaultMaxConcurrent
	}
	if out.DefaultTimeoutSeconds <= 0 {
		out.DefaultTimeoutSeconds = BackgroundDefaultTimeoutSeconds
	}
	if out.MaxTimeoutSeconds <= 0 {
		out.MaxTimeoutSeconds = BackgroundDefaultMaxTimeoutSeconds
	}
	if out.DefaultTimeoutSeconds > out.MaxTimeoutSeconds {
		out.DefaultTimeoutSeconds = out.MaxTimeoutSeconds
	}
	if out.OutputBufferBytes <= 0 {
		out.OutputBufferBytes = BackgroundDefaultOutputBufferBytes
	}
	return out
}

// validate rejects negative knobs; zero keeps meaning "use the default".
func (b *ToolBackground) validate() error {
	for name, v := range map[string]int{
		"max_concurrent":          b.MaxConcurrent,
		"default_timeout_seconds": b.DefaultTimeoutSeconds,
		"max_timeout_seconds":     b.MaxTimeoutSeconds,
		"output_buffer_bytes":     b.OutputBufferBytes,
	} {
		if v < 0 {
			return fmt.Errorf("tools.background.%s: must be >= 0", name)
		}
	}
	return nil
}

// Defaults for tools.output_limits (maximum lines a tool result or error may
// contribute to the LLM context; 0 disables both line and byte limits). Derived
// empirically from typical per-line token density.
const (
	OutputLimitDefaultRead          = 1000
	OutputLimitDefaultGrep          = 200
	OutputLimitDefaultGlob          = 300
	OutputLimitDefaultPrintTree     = 400
	OutputLimitDefaultRunCommand    = 500
	OutputLimitDefaultSSHRunCommand = 500
	OutputLimitDefaultWebFetch      = 800
	OutputLimitDefaultWebSearch     = 200
	OutputLimitDefaultDefault       = 1000
)

// ToolOutputLimits is the YAML tools.output_limits section: per-tool line
// ceilings for results and errors. Any positive limit also activates the shared
// hard byte ceiling. Pointer fields preserve unset versus explicit zero.
type ToolOutputLimits struct {
	Read          *int `yaml:"read"`
	Grep          *int `yaml:"grep"`
	Glob          *int `yaml:"glob"`
	PrintTree     *int `yaml:"print_tree"`
	RunCommand    *int `yaml:"run_command"`
	SSHRunCommand *int `yaml:"ssh_run_command"`
	WebFetch      *int `yaml:"webfetch"`
	WebSearch     *int `yaml:"websearch"`
	// Default applies to any tool not named above, including MCP tools.
	Default *int `yaml:"default"`
}

// outputLimitDefaultKey is the map key used for the Default limit (empty tool name).
const outputLimitDefaultKey = ""

// MaxLines returns the effective line ceiling for a tool, applying the built-in
// default when the field is unset. 0 disables both line and byte limits.
func (l *ToolOutputLimits) MaxLines(tool string) int {
	if l == nil {
		return 0
	}
	pick := func(p *int, def int) int {
		if p != nil {
			return *p
		}
		return def
	}
	switch tool {
	case "read":
		return pick(l.Read, OutputLimitDefaultRead)
	case "grep":
		return pick(l.Grep, OutputLimitDefaultGrep)
	case "glob":
		return pick(l.Glob, OutputLimitDefaultGlob)
	case "print_tree":
		return pick(l.PrintTree, OutputLimitDefaultPrintTree)
	case "run_command":
		return pick(l.RunCommand, OutputLimitDefaultRunCommand)
	case "ssh_run_command":
		return pick(l.SSHRunCommand, OutputLimitDefaultSSHRunCommand)
	case "webfetch":
		return pick(l.WebFetch, OutputLimitDefaultWebFetch)
	case "websearch":
		return pick(l.WebSearch, OutputLimitDefaultWebSearch)
	default:
		return pick(l.Default, OutputLimitDefaultDefault)
	}
}

// AsMap materializes the effective per-tool ceilings for the tool execution layer.
// The empty-string key carries the Default limit for unlisted (and MCP) tools.
func (l *ToolOutputLimits) AsMap() map[string]int {
	names := []string{
		"read", "grep", "glob", "print_tree",
		"run_command", "ssh_run_command", "webfetch", "websearch",
	}
	out := make(map[string]int, len(names)+1)
	for _, n := range names {
		out[n] = l.MaxLines(n)
	}
	out[outputLimitDefaultKey] = l.MaxLines(outputLimitDefaultKey)
	return out
}

// validate checks that no explicitly set limit is negative.
func (l *ToolOutputLimits) validate() error {
	for name, p := range map[string]*int{
		"read": l.Read, "grep": l.Grep, "glob": l.Glob, "print_tree": l.PrintTree,
		"run_command": l.RunCommand, "ssh_run_command": l.SSHRunCommand,
		"webfetch": l.WebFetch, "websearch": l.WebSearch, "default": l.Default,
	} {
		if p != nil && *p < 0 {
			return fmt.Errorf("tools.output_limits.%s: must be >= 0", name)
		}
	}
	return nil
}

// ResolvedPermMode returns PermissionMode with a safe default of PermModeAsk.
func (c *Tools) ResolvedPermMode() string {
	switch c.PermissionMode {
	case PermModeAsk, PermModeAcceptEdits, PermModeBypass:
		return c.PermissionMode
	default:
		return PermModeAsk
	}
}

// Validate trims allowlist entries in place and normalises PermissionMode.
func (c *Tools) Validate() error {
	if c.PermissionMode == "" {
		c.PermissionMode = PermModeAsk
	}
	for i := range c.CommandAllowlist {
		c.CommandAllowlist[i] = strings.TrimSpace(c.CommandAllowlist[i])
	}
	if c.SSHConnectTimeout <= 0 {
		c.SSHConnectTimeout = 30
	}
	if err := c.OutputLimits.validate(); err != nil {
		return err
	}
	if err := c.Background.validate(); err != nil {
		return err
	}
	if err := c.PreviewServer.validate(); err != nil {
		return err
	}
	if err := c.PreviewPublish.validate(); err != nil {
		return err
	}
	if err := c.Canvas.validate(); err != nil {
		return err
	}
	if err := c.HTTPRequest.validate(); err != nil {
		return err
	}
	return c.WebSearch.validate()
}

// ResolvedEngines returns the configured engine list with blanks and repeats
// removed, or the default set when the operator named none.
func (w *ToolWebSearch) ResolvedEngines() []string {
	if w == nil {
		return WebSearchDefaultEngines()
	}
	out := make([]string, 0, len(w.Engines))
	seen := make(map[string]bool, len(w.Engines))
	for _, e := range w.Engines {
		e = strings.ToLower(strings.TrimSpace(e))
		if e == "" || seen[e] {
			continue
		}
		seen[e] = true
		out = append(out, e)
	}
	if len(out) == 0 {
		return WebSearchDefaultEngines()
	}
	return out
}

// ToolSettings materializes the section for the tool execution layer, with
// every unset knob replaced by its default. The field order matches
// tooling.WebSearchSettings, which is what lets the tool convert it directly.
func (w *ToolWebSearch) ToolSettings() ToolWebSearchSettings {
	out := ToolWebSearchSettings{
		Engines:              w.ResolvedEngines(),
		EngineTimeoutSeconds: WebSearchDefaultEngineTimeoutSeconds,
		TotalTimeoutSeconds:  WebSearchDefaultTotalTimeoutSeconds,
		MaxConcurrentEngines: WebSearchDefaultMaxConcurrent,
		SnippetChars:         WebSearchDefaultSnippetChars,
		CacheTTLSeconds:      WebSearchDefaultCacheTTLSeconds,
		// Read when the settings are built, like the rest of the section, so a
		// key exported for the process (or set in ${CODDY_HOME}/.env) is used
		// without being written into config.yaml. A configured key wins.
		BraveAPIKey:    strings.TrimSpace(os.Getenv(WebSearchBraveAPIKeyEnv)),
		DeepSeekAPIKey: strings.TrimSpace(os.Getenv(WebSearchDeepSeekAPIKeyEnv)),
	}
	if w == nil {
		return out
	}
	if w.EngineTimeoutSeconds > 0 {
		out.EngineTimeoutSeconds = w.EngineTimeoutSeconds
	}
	if w.TotalTimeoutSeconds > 0 {
		out.TotalTimeoutSeconds = w.TotalTimeoutSeconds
	}
	if w.MaxConcurrentEngines > 0 {
		out.MaxConcurrentEngines = w.MaxConcurrentEngines
	}
	if w.SnippetChars > 0 {
		out.SnippetChars = w.SnippetChars
	}
	if w.CacheTTLSeconds != 0 {
		out.CacheTTLSeconds = w.CacheTTLSeconds
	}
	out.SearXNGURL = strings.TrimSpace(w.SearXNGURL)
	if key := strings.TrimSpace(w.BraveAPIKey); key != "" {
		out.BraveAPIKey = key
	}
	if key := strings.TrimSpace(w.DeepSeekAPIKey); key != "" {
		out.DeepSeekAPIKey = key
	}
	return out
}

// ToolWebSearchSettings is the resolved section handed to the tool layer. It
// mirrors tooling.WebSearchSettings field for field; config does not import
// tooling, so the two are kept in step by TestWebSearchSettingsMirrorTooling.
type ToolWebSearchSettings struct {
	Engines              []string
	EngineTimeoutSeconds int
	TotalTimeoutSeconds  int
	MaxConcurrentEngines int
	SnippetChars         int
	CacheTTLSeconds      int
	SearXNGURL           string
	BraveAPIKey          string
	DeepSeekAPIKey       string
}

// CanvasCDNSources are the hosts a canvas frame may load libraries, styles and
// fonts from while tools.canvas.allow_cdn is on: the CDNs prototypes reach for.
var CanvasCDNSources = []string{
	"https://cdn.jsdelivr.net",
	"https://unpkg.com",
	"https://cdnjs.cloudflare.com",
	"https://cdn.tailwindcss.com",
	"https://fonts.googleapis.com",
	"https://fonts.gstatic.com",
}

// ToolCanvas is the YAML tools.canvas section: the canvas of the web UI, where
// the agent puts pages of the workspace as live frames.
type ToolCanvas struct {
	// Enabled offers the canvas_show and canvas_inspect tools and serves
	// frames. Unset means enabled.
	Enabled *bool `yaml:"enable"`

	// AllowCDN lets a frame load from CanvasCDNSources. Unset means true.
	AllowCDN *bool `yaml:"allow_cdn"`

	// AllowedSources are further hosts a frame may load from and connect to,
	// as CSP sources (https://host, https://*.host, with an optional port
	// and path).
	AllowedSources []string `yaml:"allowed_sources"`

	// ProjectTrust decides which pages of a board run: ask (default) runs a
	// page Coddy put on the board or the person trusted, allow runs every
	// page, deny only the pages Coddy put. A .canvas file travels with the
	// checkout, and its pages read every file under their root.
	ProjectTrust string `yaml:"project_trust"`
}

// ResolvedProjectTrust is project_trust with its default, ask.
func (c *ToolCanvas) ResolvedProjectTrust() string {
	if c == nil {
		return ProjectTrustAsk
	}
	switch v := strings.ToLower(strings.TrimSpace(c.ProjectTrust)); v {
	case ProjectTrustAllow, ProjectTrustDeny:
		return v
	default:
		return ProjectTrustAsk
	}
}

// ResolvedEnabled reports whether the canvas is on, defaulting to true.
func (c *ToolCanvas) ResolvedEnabled() bool {
	if c == nil || c.Enabled == nil {
		return true
	}
	return *c.Enabled
}

// Sources is what a frame may load from besides its own files: the CDNs
// unless allow_cdn is false, then allowed_sources, each once.
func (c *ToolCanvas) Sources() []string {
	var out []string
	seen := map[string]bool{}
	add := func(s string) {
		s = strings.TrimSpace(s)
		if s != "" && !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	if c == nil || c.AllowCDN == nil || *c.AllowCDN {
		for _, s := range CanvasCDNSources {
			add(s)
		}
	}
	if c != nil {
		for _, s := range c.AllowedSources {
			add(s)
		}
	}
	return out
}

func (c *ToolCanvas) validate() error {
	switch v := strings.ToLower(strings.TrimSpace(c.ProjectTrust)); v {
	case "":
	case ProjectTrustAsk, ProjectTrustAllow, ProjectTrustDeny:
		c.ProjectTrust = v
	default:
		return fmt.Errorf("tools.canvas.project_trust: must be one of %q, %q, %q (got %q)",
			ProjectTrustAsk, ProjectTrustAllow, ProjectTrustDeny, c.ProjectTrust)
	}
	for i, s := range c.AllowedSources {
		if err := webfs.ValidateCSPSource(strings.TrimSpace(s)); err != nil {
			return fmt.Errorf("tools.canvas.allowed_sources[%d]: %w", i, err)
		}
	}
	return nil
}

// PreviewServerDefaultHost is where the preview server listens unless the
// operator says otherwise: loopback, so nothing off this machine reaches the
// project files.
const PreviewServerDefaultHost = "127.0.0.1"

// ToolPreviewServer is the YAML tools.preview_server section. It governs the
// preview_server tool: a static file server over a project directory that the
// agent starts on a free port so the operator can open the work in a browser.
type ToolPreviewServer struct {
	// Enabled offers the preview_server tool. Unset means enabled. The server
	// is a background task, so tools.background.enable: false turns it off too.
	Enabled *bool `yaml:"enable"`

	// Host is the address the server binds. Empty means 127.0.0.1. Anything
	// that is not loopback (0.0.0.0 inside a container, for instance) exposes
	// the served directory to whoever can reach that address.
	Host string `yaml:"host"`

	// PublicHost is the host written into the URL the agent hands out, for a
	// coddy that runs where the operator's browser is not: a container with a
	// published port range, a remote machine. Empty means the bind host.
	PublicHost string `yaml:"public_host"`
}

// ResolvedEnabled reports whether the tool is offered, defaulting to true when
// the field is unset.
func (p *ToolPreviewServer) ResolvedEnabled() bool {
	if p == nil || p.Enabled == nil {
		return true
	}
	return *p.Enabled
}

// ToolSettings materializes the section for the tool execution layer, with the
// default host filled in. The field order matches tooling.PreviewServerSettings.
func (p *ToolPreviewServer) ToolSettings() ToolPreviewServerSettings {
	out := ToolPreviewServerSettings{Enabled: p.ResolvedEnabled(), Host: PreviewServerDefaultHost}
	if p == nil {
		return out
	}
	if host := strings.TrimSpace(p.Host); host != "" {
		out.Host = host
	}
	out.PublicHost = strings.TrimSpace(p.PublicHost)
	return out
}

// ToolPreviewServerSettings is the resolved section handed to the tool layer.
// It mirrors tooling.PreviewServerSettings field for field; config does not
// import tooling, so the two are kept in step by
// TestPreviewServerSettingsMirrorTooling.
type ToolPreviewServerSettings struct {
	Enabled    bool
	Host       string
	PublicHost string
}

// validate rejects a host that carries more than a host: the port is always a
// free one the system picks, and a scheme, a path or brackets have no meaning
// here.
func (p *ToolPreviewServer) validate() error {
	for name, v := range map[string]string{"host": p.Host, "public_host": p.PublicHost} {
		v = strings.TrimSpace(v)
		if v == "" {
			continue
		}
		if strings.ContainsAny(v, "/ 	") || strings.Contains(v, "://") {
			return fmt.Errorf("tools.preview_server.%s: %q must be a bare host name or IP address", name, v)
		}
		if strings.ContainsAny(v, "[]") {
			return fmt.Errorf("tools.preview_server.%s: %q must be a bare host name or IP address, without brackets", name, v)
		}
		if _, _, err := net.SplitHostPort(v); err == nil {
			return fmt.Errorf("tools.preview_server.%s: %q must not carry a port, the server always takes a free one", name, v)
		}
	}
	return nil
}

// Defaults of tools.preview_publish, the published-preview channel. The bind
// is loopback for the same reason the preview server's is: the artifact root
// holds finished work an operator chose to publish, and who may read it is the
// edge's decision, not this listener's.
const (
	// PreviewPublishDefaultHost is where the published-preview origin listens
	// unless the operator says otherwise.
	PreviewPublishDefaultHost = "127.0.0.1"
	// PreviewPublishDefaultPort is the fixed port of that origin. A reverse
	// proxy needs an upstream that does not move, so unlike the preview
	// server's free port this one is written down.
	PreviewPublishDefaultPort = 8081
	// PreviewPublishDefaultTTLSeconds is how long a published artifact lives
	// when neither the call nor the configuration says otherwise.
	PreviewPublishDefaultTTLSeconds = 24 * 60 * 60
	// PreviewPublishDefaultMaxBytes bounds one artifact. A preview is a built
	// site, not a disk image, and the root fills up with whatever is published
	// into it.
	PreviewPublishDefaultMaxBytes = 100 << 20
)

// ToolPreviewPublish is the YAML tools.preview_publish section: the static
// origin that serves published previews and the preview_publish /
// preview_unpublish tools that put artifacts under its root.
//
// It is a channel of its own, not a setting of tools.preview_server. The
// preview server is local iteration - a free port on loopback, the project's
// own files read on every request - and it stays that way. This one is for a
// deployment that already authenticates its visitors at an HTTPS edge: the
// origin binds one address that never moves, so a reverse proxy has something
// stable to route to, and it serves copies below one artifact root rather than
// any directory of any project.
type ToolPreviewPublish struct {
	// Enable runs the origin and offers the publishing tools. Off by default:
	// it is a deployment decision, and nothing about a local session needs it.
	Enable bool `yaml:"enable"`

	// Host is the address the origin binds. Empty means 127.0.0.1. A reverse
	// proxy on another machine needs an address it can reach, and anything
	// that is not loopback serves every published artifact to whoever reaches
	// it: protect it with network policy or an authenticated tunnel.
	Host string `yaml:"host"`

	// Port is the fixed port the origin binds. Empty means 8081.
	Port int `yaml:"port"`

	// Root is the artifact root: the only directory the origin serves, and the
	// only one a publish writes into. Empty means <home>/previews.
	Root string `yaml:"root"`

	// PublicURL is the address the edge serves the root under, written into
	// the URL the publishing tool hands out - "https://coddy.example/preview/".
	// Empty means http://<host>:<port>/, which is right only where the browser
	// reaches the origin itself.
	PublicURL string `yaml:"public_url"`

	// TTLSeconds is how long a published artifact lives before the origin
	// removes it. 0 means PreviewPublishDefaultTTLSeconds; a call may ask for
	// its own lifetime, or for none at all.
	TTLSeconds int `yaml:"ttl_seconds"`

	// MaxBytes bounds one published artifact. 0 means
	// PreviewPublishDefaultMaxBytes. A publish that would pass it is refused
	// whole, so nothing half-copied is ever served.
	MaxBytes int64 `yaml:"max_bytes"`
}

// ResolvedPort is the port the origin binds, the default filled in.
func (p *ToolPreviewPublish) ResolvedPort() int {
	if p == nil || p.Port == 0 {
		return PreviewPublishDefaultPort
	}
	return p.Port
}

// ResolvedHost is the address the origin binds, the default filled in.
func (p *ToolPreviewPublish) ResolvedHost() string {
	if p == nil {
		return PreviewPublishDefaultHost
	}
	if h := strings.TrimSpace(p.Host); h != "" {
		return h
	}
	return PreviewPublishDefaultHost
}

// ListenAddr is the host:port the origin binds.
func (p *ToolPreviewPublish) ListenAddr() string {
	return net.JoinHostPort(p.ResolvedHost(), strconv.Itoa(p.ResolvedPort()))
}

// ToolSettings materializes the section for the tool execution layer, with the
// artifact root resolved against home and every default filled in. The field
// order matches tooling.PreviewPublishSettings.
func (p *ToolPreviewPublish) ToolSettings(home string) ToolPreviewPublishSettings {
	out := ToolPreviewPublishSettings{
		Root:       PreviewPublishRoot("", home),
		PublicURL:  "",
		TTLSeconds: PreviewPublishDefaultTTLSeconds,
		MaxBytes:   PreviewPublishDefaultMaxBytes,
	}
	if p == nil {
		return out
	}
	out.Enabled = p.Enable
	out.Root = PreviewPublishRoot(p.Root, home)
	out.PublicURL = PreviewPublicURL(strings.TrimSpace(p.PublicURL), p.ResolvedHost(), p.ResolvedPort())
	if p.TTLSeconds > 0 {
		out.TTLSeconds = p.TTLSeconds
	}
	if p.MaxBytes > 0 {
		out.MaxBytes = p.MaxBytes
	}
	return out
}

// ToolPreviewPublishSettings is the resolved section handed to the tool layer.
// It mirrors tooling.PreviewPublishSettings field for field; config does not
// import tooling, so the two are kept in step by
// TestPreviewPublishSettingsMirrorTooling.
type ToolPreviewPublishSettings struct {
	Enabled    bool
	Root       string
	PublicURL  string
	TTLSeconds int
	MaxBytes   int64
}

// PreviewPublishRoot is the artifact root: the configured one, or <home>/previews.
func PreviewPublishRoot(configured, home string) string {
	if r := strings.TrimSpace(configured); r != "" {
		return filepath.Clean(expandHome(r))
	}
	if strings.TrimSpace(home) != "" {
		return filepath.Join(home, "previews")
	}
	return ""
}

// PreviewPublicURL is the address an artifact is addressed under, always
// ending in a slash so a relative asset of the published page resolves inside
// its own artifact. Without a configured one the origin's own address stands
// in, which is right where the browser reaches it directly.
func PreviewPublicURL(configured, host string, port int) string {
	u := strings.TrimSpace(configured)
	if u == "" {
		if ip := net.ParseIP(host); ip != nil && ip.IsUnspecified() {
			host = "localhost"
		}
		u = "http://" + net.JoinHostPort(host, strconv.Itoa(port)) + "/"
	}
	if !strings.HasSuffix(u, "/") {
		u += "/"
	}
	return u
}

// validate refuses a section that could not serve what it promises: an address
// that is not one, a port out of range, a relative artifact root (the origin
// outlives whatever directory a process happened to start in) and a public URL
// that is not an http address.
func (p *ToolPreviewPublish) validate() error {
	host := strings.TrimSpace(p.Host)
	if host != "" {
		if strings.ContainsAny(host, "/ \t") || strings.Contains(host, "://") {
			return fmt.Errorf("tools.preview_publish.host: %q must be a bare host name or IP address", host)
		}
		if strings.ContainsAny(host, "[]") {
			return fmt.Errorf("tools.preview_publish.host: %q must be a bare host name or IP address, without brackets", host)
		}
		if _, _, err := net.SplitHostPort(host); err == nil {
			return fmt.Errorf("tools.preview_publish.host: %q must not carry a port; the port is tools.preview_publish.port", host)
		}
	}
	if p.Port < 0 || p.Port > 65535 {
		return fmt.Errorf("tools.preview_publish.port: %d is not a port number", p.Port)
	}
	if root := strings.TrimSpace(p.Root); root != "" {
		expanded := expandHome(root)
		if !filepath.IsAbs(expanded) {
			return fmt.Errorf("tools.preview_publish.root: %q must be an absolute path", root)
		}
	}
	if raw := strings.TrimSpace(p.PublicURL); raw != "" {
		u, err := url.Parse(raw)
		if err != nil {
			return fmt.Errorf("tools.preview_publish.public_url: %q is not an address: %w", raw, err)
		}
		if u.Scheme != "http" && u.Scheme != "https" {
			return fmt.Errorf("tools.preview_publish.public_url: %q must be an http:// or https:// address", raw)
		}
		if u.Host == "" {
			return fmt.Errorf("tools.preview_publish.public_url: %q names no host", raw)
		}
		if u.RawQuery != "" || u.Fragment != "" {
			return fmt.Errorf("tools.preview_publish.public_url: %q must be an address without a query or a fragment", raw)
		}
		if u.User != nil {
			// This address is written into the link the agent hands out, so it
			// travels into the transcript, the model's context and the startup
			// banner. The refusal does not repeat what it found.
			return fmt.Errorf("tools.preview_publish.public_url: the address must not carry a user name or a password")
		}
	}
	if p.TTLSeconds < 0 {
		return fmt.Errorf("tools.preview_publish.ttl_seconds: %d must not be negative", p.TTLSeconds)
	}
	if p.MaxBytes < 0 {
		return fmt.Errorf("tools.preview_publish.max_bytes: %d must not be negative", p.MaxBytes)
	}
	return nil
}
