package dryrun

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/llm"
)

// unsentModelSettings warns about the models[] settings the serving provider
// never sends (config.UnsentModelSettings): no probe can confirm a bound that
// no request carries, whether or not the provider itself answers.
func (r *runner) unsentModelSettings() {
	for _, u := range r.req.Cfg.UnsentModelSettings() {
		r.rep.add(r.check(StatusWarning, u.Path(), u.Path(), u.Message, "remove "+u.Key+" from this model"))
	}
}

// unknownToolsetTools warns about an entry of toolsets[].tools or
// toolsets[].disallowed_tools that matches no tool (config.UnknownToolsetTools),
// on its own line: such an entry changes nothing, which is rarely the intent.
func (r *runner) unknownToolsetTools() {
	for _, u := range r.req.Cfg.UnknownToolsetTools() {
		r.rep.add(r.check(StatusWarning, u.Path(), u.Path(), u.Message(),
			"correct the spelling of "+strconv.Quote(u.Name)+", or remove it from this toolset"))
	}
}

// providerProbes asks every provider for its model list, which exercises the
// address, the credential and the transport in one request, and then checks
// that every model of that provider is one the server names.
func (r *runner) providerProbes() []probe {
	cfg := r.req.Cfg
	byProvider := map[string][]int{}
	for i, m := range cfg.Models {
		name, _, _ := strings.Cut(strings.TrimSpace(m.Model), "/")
		byProvider[name] = append(byProvider[name], i)
	}
	var out []probe
	for i := range cfg.Providers {
		prov := &cfg.Providers[i]
		models := byProvider[prov.Name]
		out = append(out, func(ctx context.Context) []Check { return r.probeProvider(ctx, prov, models) })
	}
	return out
}

func (r *runner) probeProvider(ctx context.Context, prov *config.ProviderConfig, models []int) []Check {
	path := "providers[" + prov.Name + "]"
	base := displayBase(prov)
	var out []Check
	if prov.Type == "acp" && prov.ACP != nil {
		// Without a read-only mode of the agent for plan and ask, a session
		// in those modes refuses to run on this row.
		for _, m := range []struct{ name, value string }{{"plan", prov.ACP.Modes.Plan}, {"ask", prov.ACP.Modes.Ask}} {
			if strings.TrimSpace(m.value) == "" {
				p := path + ".acp.modes." + m.name
				out = append(out, r.check(StatusWarning, p, p,
					"no mode of the agent is set for "+m.name+" mode, so a session in "+m.name+" mode cannot run on this provider",
					"set it to a read-only mode of the agent (claude-agent-acp: plan, codex-acp: read-only, opencode: plan, coddy: ask)"))
			}
		}
	}

	key, kerr := prov.EffectiveAPIKeyContextErr(ctx)
	if kerr != nil {
		out = append(out, r.check(StatusWarning, path, path+".api_key_command",
			"api_key_command did not answer in time; the environment variable is the fallback",
			"make the credential helper answer within a few seconds, or set api_key"))
	}
	if prov.Type == "grok" && key == "" {
		cli := r.req.Cfg.ProviderMayUseCLILogin(prov.Name, prov.Type) && strings.EqualFold(base, llm.ProviderEndpoint("grok", ""))
		if !cli || !llm.GrokLoginStored(prov.APIBase) {
			fix := "set api_key or api_key_command, or export " + config.ProviderAPIKeyEnvVarName(prov.Name)
			if cli {
				fix = "run `grok login` with an xAI account, or " + fix
			}
			out = append(out, r.check(StatusError, path, path, "no compatible credential for "+base, fix))
			return append(out, r.skipModels(models, "provider "+prov.Name+" has no credential")...)
		}
	}
	if needsKey(prov) && key == "" {
		env := config.ProviderAPIKeyEnvVarName(prov.Name)
		out = append(out, r.check(StatusError, path, path, "no credential for "+base,
			fmt.Sprintf("set api_key or api_key_command, or export %s; a local server needs api_base instead", env)))
		return append(out, r.skipModels(models, "provider "+prov.Name+" has no credential")...)
	}
	if msg, elsewhere := r.cliLoginElsewhere(prov, key); elsewhere {
		out = append(out, r.check(StatusError, path, path, msg,
			fmt.Sprintf("run `coddy providers login %s` or sign in from Settings; each row of a type keeps a login of its own", prov.Name)))
		return append(out, r.skipModels(models, "provider "+prov.Name+" is not signed in")...)
	}

	in := llm.ProviderInput{
		Name:         prov.Name,
		Type:         prov.Type,
		Mode:         prov.Mode,
		Region:       prov.Region,
		KimiIdentity: prov.KimiIdentity,
		APIKey:       key,
		BaseURL:      prov.APIBase,
		UserAgent:    prov.UserAgent,
		ProxyURL:     prov.Proxy,
		AuthPath:     config.ProviderConfigAuthPath(r.req.Paths.Home, *prov),
		// The account a request of this row would use: the CLI login of the
		// type serves one row only.
		NoCLILogin: !r.req.Cfg.ProviderMayUseCLILogin(prov.Name, prov.Type),
		Timeout:    r.req.Timeout,
		ACP:        prov.ACP,
	}
	timeout := r.req.Timeout
	if prov.Type == "acp" && timeout < acpProbeTimeout {
		// The probe starts the agent: a cold start (Claude Code, an OpenCode
		// that installs its provider module) takes longer than a request.
		timeout = acpProbeTimeout
	}
	pctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	listed, err := llm.ListModels(pctx, in)
	if err != nil {
		var unsupported *llm.UnsupportedProviderError
		if errors.As(err, &unsupported) {
			out = append(out, r.check(StatusSkipped, path, path, "provider type "+prov.Type+" cannot be probed", ""))
			return append(out, r.skipModels(models, "provider "+prov.Name+" was not probed")...)
		}
		msg, fix := classifyProviderError(prov, base, err)
		out = append(out, r.check(StatusError, path, path, msg, fix))
		return append(out, r.skipModels(models, "provider "+prov.Name+" failed")...)
	}

	ids := make(map[string]bool, len(listed))
	names := make([]string, 0, len(listed))
	for _, m := range listed {
		ids[m.ID] = true
		names = append(names, m.ID)
	}
	out = append(out, r.check(StatusOK, path, path, fmt.Sprintf("%s at %s lists %s", prov.Type, base, plural(len(listed), "model")), ""))
	for _, mi := range models {
		m := r.req.Cfg.Models[mi]
		mpath := "models[" + m.Model + "]"
		_, id, _ := strings.Cut(strings.TrimSpace(m.Model), "/")
		switch {
		case ids[id]:
			out = append(out, r.check(StatusOK, mpath, mpath, "listed by provider "+prov.Name, ""))
		case prov.Type == "acp" && legacyACPVariantListed(id, ids):
			out = append(out, r.check(StatusOK, mpath, mpath, "listed by provider "+prov.Name+" as its base model", ""))
		case len(listed) == 0:
			out = append(out, r.check(StatusWarning, mpath, mpath, "provider "+prov.Name+" lists no models, so the id cannot be confirmed", ""))
		default:
			out = append(out, r.check(StatusWarning, mpath, mpath,
				fmt.Sprintf("not in the model list of provider %s (the server may still serve it)", prov.Name),
				"check the model id; the provider lists "+sample(names, 8)))
		}
	}
	return out
}

// legacyACPVariantListed accepts the serialized variant ids some acp agents
// exposed before their parameterized picker: base[param=value,...] is served
// by selecting base.
func legacyACPVariantListed(id string, ids map[string]bool) bool {
	base, ok := llm.ACPParameterizedModelBase(id)
	if !ok {
		return false
	}
	// Plain "default" is Coddy's sentinel, not proof that the agent offers a
	// model of that literal name; such a model is listed under default[].
	if base == "default" {
		return ids["default[]"]
	}
	return ids[base]
}

// skipModels marks the models of a provider that could not be probed.
func (r *runner) skipModels(models []int, reason string) []Check {
	var out []Check
	for _, mi := range models {
		mpath := "models[" + r.req.Cfg.Models[mi].Model + "]"
		out = append(out, r.check(StatusSkipped, mpath, mpath, reason, ""))
	}
	return out
}

// needsKey reports whether a provider aimed at a vendor's official endpoint
// has to carry a credential: there is no point asking OpenAI or Anthropic
// with nothing to present.
func needsKey(prov *config.ProviderConfig) bool {
	if strings.TrimSpace(prov.APIBase) != "" {
		return false
	}
	return prov.Type == "openai" || prov.Type == "anthropic"
}

// acpProbeTimeout bounds the probe of an acp row: starting its agent, the
// handshake and a session that lists its models.
const acpProbeTimeout = 60 * time.Second

// displayBase names the endpoint a provider talks to, for messages.
func displayBase(prov *config.ProviderConfig) string {
	if prov.Type == "grok" {
		return llm.ProviderEndpoint(prov.Type, prov.APIBase)
	}
	if prov.Type == "opencode" {
		// Pinned to the two gateways: a value that names neither is not where
		// the requests go.
		return llm.ProviderEndpoint("opencode", prov.APIBase)
	}
	if base := strings.TrimSpace(prov.APIBase); base != "" {
		return base
	}
	switch prov.Type {
	case "anthropic":
		return "https://api.anthropic.com"
	case "neuraldeep":
		return llm.NeuralDeepDefaultAPIBase()
	case "codex":
		return "the Codex backend"
	case "devin":
		return llm.DevinAPIServerURL()
	case "acp":
		if prov.ACP != nil {
			return "the agent `" + strings.TrimSpace(strings.Join(append([]string{prov.ACP.Command}, prov.ACP.Args...), " ")) + "`"
		}
		return "the agent"
	default:
		return llm.OpenAIDefaultAPIBase()
	}
}

var httpStatusRE = regexp.MustCompile(`HTTP (\d{3})`)

// classifyProviderError turns a model-list failure into what is wrong and
// how to fix it.
func classifyProviderError(prov *config.ProviderConfig, base string, err error) (string, string) {
	msg := err.Error()
	code := ""
	if m := httpStatusRE.FindStringSubmatch(msg); m != nil {
		code = m[1]
	}
	switch code {
	case "401", "403":
		return fmt.Sprintf("credential rejected by %s (HTTP %s)", base, code), credentialFix(prov)
	case "404":
		fix := "check api_base: the model list is not where this value points"
		trimmed := strings.TrimRight(strings.TrimSpace(prov.APIBase), "/")
		if prov.Type == "openai" && trimmed != "" && !strings.HasSuffix(trimmed, "/v1") {
			fix = fmt.Sprintf("api_base must include the API prefix, for OpenAI-compatible servers usually /v1 (try %s/v1)", trimmed)
		}
		return fmt.Sprintf("%s answered HTTP 404 to the model list", base), fix
	case "":
		fix := "check api_base and that the server is running"
		if route := providerRoute(prov, base, llm.EnvironmentProxyFor); route != "" {
			fix += "; " + route
		}
		return fmt.Sprintf("cannot reach %s: %s", base, shortErr(err)), fix
	default:
		return fmt.Sprintf("%s answered HTTP %s to the model list", base, code), "check api_base and the server's logs"
	}
}

// providerRoute names the way a provider's request went, for the fix of a
// server it could not reach: through the row's own proxy, direct, or through
// the proxy the environment names for that address - the one an operator is
// least likely to suspect. envProxy is how the row's transport picks the
// environment's proxy (llm.EnvironmentProxyFor). No credential of a proxy URL
// is ever shown.
func providerRoute(prov *config.ProviderConfig, base string, envProxy func(*url.URL) (*url.URL, error)) string {
	mode, proxyURL, err := config.ParseProxySetting(prov.Proxy)
	if err != nil {
		return ""
	}
	switch mode {
	case config.ProxyModeURL:
		return "the request went through proxy " + proxyAddress(proxyURL)
	case config.ProxyModeNone:
		return "the request went direct (proxy: none ignores the environment's proxy)"
	}
	target, err := url.Parse(base)
	if err != nil || target.Host == "" {
		return ""
	}
	via, err := envProxy(target)
	if err != nil || via == nil {
		return ""
	}
	name := "HTTP_PROXY"
	if target.Scheme == "https" {
		name = "HTTPS_PROXY"
	}
	return fmt.Sprintf("the request went through the proxy %s names (%s); set proxy: none on the provider to connect directly",
		name, proxyAddress(via))
}

// proxyAddress is a proxy URL cut to its scheme and host: a user name can
// carry a token as much as a password can.
func proxyAddress(u *url.URL) string {
	return u.Scheme + "://" + u.Host
}

// credentialFix names the credential a provider type actually uses.
func credentialFix(prov *config.ProviderConfig) string {
	switch prov.Type {
	case "grok":
		return "check the explicit key or run `grok login` again if using the CLI login"
	case "codex":
		return fmt.Sprintf("run `coddy providers login %s` to sign in again", prov.Name)
	case "devin":
		return fmt.Sprintf("run `coddy providers login %s` to sign in again (or `devin auth login`), or check api_key if you set one", prov.Name)
	case "neuraldeep":
		return fmt.Sprintf("run `coddy providers login %s` again, or check api_key if you set one", prov.Name)
	case "opencode":
		return fmt.Sprintf("run `coddy providers login %s` to sign in again, or check api_key / %s if you set one", prov.Name, config.ProviderAPIKeyEnvVarName(prov.Name))
	case "acp":
		return "sign the agent in on its own, or set acp.auth_method to the method it offers"
	default:
		return fmt.Sprintf("check api_key (or api_key_command / %s); the endpoint says it is not valid", config.ProviderAPIKeyEnvVarName(prov.Name))
	}
}

// shortErr strips the request wrapper from a transport error so the message
// says what failed rather than repeating the URL.
func shortErr(err error) string {
	var uerr *url.Error
	if errors.As(err, &uerr) && uerr.Err != nil {
		return uerr.Err.Error()
	}
	return strings.TrimPrefix(err.Error(), "list models: ")
}

// sample joins the first n names, marking how many more there are.
func sample(names []string, n int) string {
	if len(names) <= n {
		return strings.Join(names, ", ")
	}
	return strings.Join(names[:n], ", ") + fmt.Sprintf(" and %d more", len(names)-n)
}

// cliLoginElsewhere reports a codex or devin row that has no login of its own
// while the machine-wide CLI login of its type exists but serves another row
// (config.Config.CLILoginRow), so the probe names that instead of failing on
// a request with no credential.
func (r *runner) cliLoginElsewhere(prov *config.ProviderConfig, explicitKey string) (string, bool) {
	cfg := r.req.Cfg
	if cfg.ProviderMayUseCLILogin(prov.Name, prov.Type) {
		return "", false
	}
	switch prov.Type {
	case "codex":
		if !llm.CodexCLILoginPresent() {
			return "", false
		}
		if st, err := llm.InspectCodexAuth(config.CodexAuthPath(r.req.Paths.Home, prov.Name), false); err != nil || st.Connected {
			return "", false
		}
		return fmt.Sprintf("not signed in: the Codex CLI login at %s serves %s", llm.CodexCLIAuthPath(), llm.CLILoginServes(cfg, "codex")), true
	case "devin":
		present, path := llm.DevinCLILoginPresent()
		if strings.TrimSpace(explicitKey) != "" || !present {
			return "", false
		}
		if st, err := llm.InspectDevinAuth(config.DevinAuthPath(r.req.Paths.Home, prov.Name), false); err != nil || st.Connected {
			return "", false
		}
		return fmt.Sprintf("not signed in: the Devin CLI login at %s serves %s", path, llm.CLILoginServes(cfg, "devin")), true
	}
	return "", false
}
