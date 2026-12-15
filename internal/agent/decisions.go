package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	"github.com/EvilFreelancer/coddy-agent/internal/permission"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
	"github.com/EvilFreelancer/coddy-agent/internal/tooling"
)

// The decisions safety check (#502) stands in for the permission prompt of a
// shell command - run_command or ssh_run_command - that nobody allowed
// explicitly: the selected decisions endpoint is asked whether the command
// is safe before the gate decides. A safe command runs without a prompt; an
// unsafe one, or one the check could not judge, is asked about in every mode,
// bypass included, with a prompt no sender answers by itself (Forced), so the
// operator can still run it and the model reads its output. Where nobody
// answers that prompt the command is rejected - the refusal travels as the
// call's tool result, so both the model and the session transcript see why
// the command did not run. The transport lives in internal/llm/decisions.go.

const (
	// commandRejectedAsUnsafePrefix opens the tool result of a command the
	// decisions endpoint classified as unsafe. It is deliberately unlike
	// permissionDeniedByUser and its family, which result eviction folds
	// away as if the call never happened: a safety refusal belongs in the
	// history the model keeps reasoning on.
	commandRejectedAsUnsafePrefix = session.ToolResultUnsafePrefix

	// commandNotExecutedPrefix opens the tool result of a command the check
	// could not judge and nobody approved: no credential, a request the hub
	// refused, an answer the question cannot have, a command too long for the
	// model to read whole, or an endpoint that did not answer. A safety net
	// that is on must not fail silently open.
	commandNotExecutedPrefix = session.ToolResultCommandNotRunPrefix
)

// commandVerdict is what the check says about one command.
type commandVerdict struct {
	// safe is true only when the endpoint answered and put the unsafe option
	// below decisions.threshold.
	safe bool
	// unsafe is true when the endpoint classified the command as dangerous;
	// false with safe false means the check could not judge it.
	unsafe bool
	// reason says why the command is not safe, for the prompt and the refusal.
	reason string
}

// refusal is the tool result of a command the check stopped and nobody
// approved.
func (v commandVerdict) refusal() string {
	if v.unsafe {
		return commandRejectedAsUnsafePrefix + v.reason + "; ask the operator or use a safer alternative"
	}
	return commandNotExecutedPrefix + v.reason
}

// classifyCommand asks the decisions endpoint once about a shell command.
func (a *Agent) classifyCommand(ctx context.Context, subject llm.DecisionSubject) commandVerdict {
	model := a.cfg.Decisions.EffectiveModel()
	threshold := a.cfg.Decisions.EffectiveThreshold()
	decision, err := commandDecision(ctx, a.cfg, model, subject)
	if err != nil {
		a.log.Warn("decisions check gave no verdict", "model", model, "error", err)
		return commandVerdict{reason: fmt.Sprintf("the decisions safety check gave no verdict (%s); switch decisions.enable off to run commands without it", err)}
	}
	// The verdict is the probability of the unsafe option, not the endpoint's
	// own pick: the threshold is the operator's dial.
	p := decision.Probability(llm.DecisionUnsafe)
	if p >= threshold {
		return commandVerdict{unsafe: true, reason: fmt.Sprintf("the decisions model %s classified the command as dangerous (unsafe at %.2f, threshold %.2f)", model, p, threshold)}
	}
	if decision.StateTruncated {
		// The classifier cut the state: the verdict covers the head of the command
		// only, and the part the model never read may do the damage.
		longer := ""
		if model == config.DecisionsModelFRIDA {
			longer = fmt.Sprintf(", or set decisions.model to %s, which reads longer commands", config.DecisionsModelClef)
		}
		return commandVerdict{reason: fmt.Sprintf("the command is too long for the decisions model %s to read whole; split it into shorter commands or write files with the file tools%s", model, longer)}
	}
	return commandVerdict{safe: true}
}

// commandAllowlisted reports whether the operator allowed a run_command call
// explicitly: tools.command_allowlist, or a session's always-allow grant of
// exactly this command. A grant that matches by prefix - the command with
// arguments added, a program-wide grant - leaves the command to the check.
func commandAllowlisted(tc llm.ToolCall, env *tooling.Env, sessionGrants []string) bool {
	if tc.Name != "run_command" {
		return false
	}
	cmd := permission.ExtractRunCommand(tc.InputJSON)
	if env != nil && env.CommandAllowed(cmd) {
		return true
	}
	for _, grant := range sessionGrants {
		if cmd != "" && strings.TrimSpace(grant) == cmd {
			return true
		}
	}
	return false
}

// askAlwaysTurn reports whether the running turn keeps every prompt for its
// surface (session.TurnRestriction.AskAlways: a messenger user who is not the
// bot's admin), which the check must not take away.
func askAlwaysTurn(state SessionState) bool {
	st := sessionStatePtr(state)
	if st == nil {
		return false
	}
	r := st.GetTurnRestriction()
	return r != nil && r.AskAlways
}

// Only the two original short names inherit the first NeuralDeep account.
// A broken qualified reference must never send a local command to that account.
func commandDecision(ctx context.Context, cfg *config.Config, ref string, subject llm.DecisionSubject) (*llm.Decision, error) {
	if config.IsDecisionsModel(ref) {
		p := decisionsProvider(cfg)
		return llm.DecisionForProvider(ctx, p, config.ProviderConfigAuthPath(cfg.Paths.Home, p), ref, "legacy", subject)
	}
	m := cfg.FindModelEntry(ref)
	if m == nil {
		return nil, fmt.Errorf("decision model %q is not configured", ref)
	}
	p := cfg.FindProvider(m.ProviderName())
	if p == nil {
		return nil, fmt.Errorf("decision provider for %q is not configured", ref)
	}
	if err := config.ValidateDecisionsProvider(p); err != nil {
		return nil, err
	}
	provider := *p
	authPath := config.ProviderConfigAuthPath(cfg.Paths.Home, provider)
	opts := cfg.EffectiveDecisions(m)
	if opts == nil || (opts.Enable && opts.API == "") {
		var err error
		opts, err = discoverDecisionAPI(ctx, &provider, authPath, m.APIModel())
		if err != nil {
			return nil, err
		}
	}
	if opts == nil || !opts.Enable || (opts.API != "systemone" && opts.API != "decisions") {
		return nil, fmt.Errorf("no supported decision API for %q; check the model settings", ref)
	}
	return llm.DecisionForProvider(ctx, provider, authPath, m.APIModel(), opts.API, subject)
}

// A manually entered alias can be absent from the bundled catalog. Discovery
// carries no command and uses the same credential as the subsequent request.
func discoverDecisionAPI(ctx context.Context, p *config.ProviderConfig, authPath, id string) (*config.DecisionsModelOptions, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	key, err := p.EffectiveAPIKeyContextErr(ctx)
	if err != nil {
		return nil, fmt.Errorf("cannot get credentials for decision provider %q", p.Name)
	}
	p.APIKey, p.APIKeyCommand = key, ""
	models, err := llm.ListModels(ctx, llm.ProviderInput{Name: p.Name, Type: p.Type, BaseURL: p.APIBase, APIKey: key, ProxyURL: p.Proxy, AuthPath: authPath, UserAgent: p.UserAgent})
	if err != nil {
		return nil, fmt.Errorf("cannot list decision models for %q; check the provider or select a protocol", p.Name)
	}
	for _, m := range models {
		if m.ID == id {
			return m.Decisions, nil
		}
	}
	return nil, nil
}

// decisionsProvider picks the provider row the decisions endpoint is asked
// through: the first neuraldeep row the operator configured, or a synthetic
// one whose credential still resolves (the NEURALDEEP_API_KEY environment
// variable and the stored hub sign-in under the default name).
func decisionsProvider(cfg *config.Config) config.ProviderConfig {
	for _, p := range cfg.Providers {
		if p.Type == "neuraldeep" {
			return p
		}
	}
	return config.ProviderConfig{Name: "neuraldeep", Type: "neuraldeep"}
}

// commandSafetySubject is what the check asks about for one tool call: the
// command and the working directory of a run_command, the command and the
// host of an ssh_run_command. Any other tool, or a call whose command cannot
// be read (the tool itself rejects that one), has nothing to judge.
func commandSafetySubject(toolName, argsJSON string, env *tooling.Env) (llm.DecisionSubject, bool) {
	switch toolName {
	case "run_command":
		command, cwd := runCommandAndCWD(argsJSON, env)
		return llm.DecisionSubject{Command: command, CWD: cwd}, command != ""
	case "ssh_run_command":
		command, host := sshCommandAndHost(argsJSON)
		return llm.DecisionSubject{Command: command, Host: host}, command != ""
	}
	return llm.DecisionSubject{}, false
}

// sshCommandAndHost reads the command an ssh_run_command call runs and the
// host it reaches, the port named when it is not the default 22.
func sshCommandAndHost(argsJSON string) (string, string) {
	var args struct {
		Host    string `json:"host"`
		Command string `json:"command"`
		Port    int    `json:"port"`
	}
	if err := json.Unmarshal([]byte(argsJSON), &args); err != nil {
		return "", ""
	}
	host := strings.TrimSpace(args.Host)
	if host != "" && args.Port > 0 && args.Port != 22 {
		host = fmt.Sprintf("%s:%d", host, args.Port)
	}
	return strings.TrimSpace(args.Command), host
}

// runCommandAndCWD reads the command and the working directory a run_command
// call carries; the environment's cwd stands in when the call names none.
func runCommandAndCWD(argsJSON string, env *tooling.Env) (string, string) {
	var args struct {
		Command string `json:"command"`
		CWD     string `json:"cwd"`
	}
	if err := json.Unmarshal([]byte(argsJSON), &args); err != nil {
		return "", ""
	}
	cwd := strings.TrimSpace(args.CWD)
	if cwd == "" && env != nil {
		cwd = env.CWD
	}
	return strings.TrimSpace(args.Command), cwd
}
