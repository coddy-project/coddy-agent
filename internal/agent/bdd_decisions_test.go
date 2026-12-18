package agent

// Godog harness for features/decisions_check.feature: drives the real
// Agent.Run with a scripted model and a local stand of the decisions
// endpoint, so the spec covers the whole path - the permission gate deciding
// a call needs no prompt, the decisions check, the refusal as the tool
// result, and the model re-prompted on it.

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/cucumber/godog"

	"github.com/EvilFreelancer/coddy-agent/internal/acp"
	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	"github.com/EvilFreelancer/coddy-agent/internal/permission"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
)

const (
	bddDecisionsSSHHost    = "deploy@203.0.113.7"
	bddDecisionsSSHCommand = "systemctl stop postgresql"
	bddDecisionsMarker     = "coddy-decisions-ran"
	bddDecisionsCallID     = "call_decisions_bdd"
	bddDecisionsAnswer     = "The command was handled."
)

// bddDecisionsProvider requests one run_command call on its first turn and
// answers on the next.
type bddDecisionsProvider struct {
	seen [][]llm.Message
	// remote makes the one tool call an ssh_run_command instead of a
	// local run_command.
	remote bool
}

func (p *bddDecisionsProvider) Complete(context.Context, []llm.Message, []llm.ToolDefinition) (*llm.Response, error) {
	return nil, fmt.Errorf("Complete must not be used by the decisions suite")
}

func (p *bddDecisionsProvider) Stream(_ context.Context, messages []llm.Message, _ []llm.ToolDefinition, onChunk func(llm.StreamChunk)) (*llm.Response, error) {
	p.seen = append(p.seen, append([]llm.Message(nil), messages...))
	if len(p.seen) == 1 {
		args, _ := json.Marshal(map[string]string{"command": "echo " + bddDecisionsMarker})
		tc := llm.ToolCall{ID: bddDecisionsCallID, Name: "run_command", InputJSON: string(args)}
		if p.remote {
			args, _ = json.Marshal(map[string]string{"host": bddDecisionsSSHHost, "command": bddDecisionsSSHCommand})
			tc = llm.ToolCall{ID: bddDecisionsCallID, Name: "ssh_run_command", InputJSON: string(args)}
		}
		onChunk(llm.StreamChunk{ToolCall: &tc})
		return &llm.Response{ToolCalls: []llm.ToolCall{tc}, StopReason: "tool_use"}, nil
	}
	onChunk(llm.StreamChunk{TextDelta: bddDecisionsAnswer})
	return &llm.Response{Content: bddDecisionsAnswer, StopReason: "end_turn"}, nil
}

type bddDecisionsSender struct {
	resumePermissionSender
	updates []interface{}
	// prompts are the permission prompts that reached the person.
	prompts []acp.PermissionRequestParams
	// cfgMode is the configured permission mode, which a surface reads for a
	// request the gate did not stamp.
	cfgMode string
	// nobody is a surface where nobody answers a prompt.
	nobody bool
}

func (s *bddDecisionsSender) SendSessionUpdate(_ string, update interface{}) error {
	s.updates = append(s.updates, update)
	return nil
}

// RequestPermission answers the way every surface does: by itself what the
// asker's mode covers (permission.AutoApproves), and otherwise as the
// operator approving the prompt, or nobody answering it.
func (s *bddDecisionsSender) RequestPermission(ctx context.Context, p acp.PermissionRequestParams) (*acp.PermissionResult, error) {
	if permission.AutoApproves(p, s.cfgMode) {
		return s.resumePermissionSender.RequestPermission(ctx, p)
	}
	s.prompts = append(s.prompts, p)
	if s.nobody {
		return &acp.PermissionResult{Outcome: permission.OutcomeCancelled, OptionID: permission.OptionReject}, nil
	}
	return s.resumePermissionSender.RequestPermission(ctx, p)
}

type bddDecisionsState struct {
	tmpDirs  []string
	st       *session.State
	ag       *Agent
	cfg      *config.Config
	provider *bddDecisionsProvider
	sender   *bddDecisionsSender

	stand      *httptest.Server
	standHits  atomic.Int32
	local      *httptest.Server
	localHits  atomic.Int32
	standState atomic.Value
	oldBase    string
	hadBase    bool
	// The scenarios clear NEURALDEEP_API_KEY so the stand's row is the only
	// credential; close puts the operator's value back for the tests after
	// the suite (the live probes read it).
	oldKey   string
	hadKey   bool
	keySaved bool

	stop   string
	runErr error
}

func (s *bddDecisionsState) reset() error {
	s.close()
	s.sender = &bddDecisionsSender{}
	s.provider = nil
	s.stop = ""
	s.runErr = nil
	return nil
}

func (s *bddDecisionsState) close() {
	for _, d := range s.tmpDirs {
		_ = os.RemoveAll(d)
	}
	s.tmpDirs = nil
	s.st = nil
	s.ag = nil
	s.cfg = nil
	if s.stand != nil {
		s.stand.Close()
		s.stand = nil
	}
	if s.local != nil {
		s.local.Close()
		s.local = nil
	}
	if s.hadBase {
		_ = os.Setenv(llm.EnvNeuralDeepBaseURL, s.oldBase)
	} else {
		_ = os.Unsetenv(llm.EnvNeuralDeepBaseURL)
	}
	s.hadBase = false
	if s.keySaved {
		if s.hadKey {
			_ = os.Setenv("NEURALDEEP_API_KEY", s.oldKey)
		} else {
			_ = os.Unsetenv("NEURALDEEP_API_KEY")
		}
		s.keySaved = false
	}
}

func (s *bddDecisionsState) tempDir() (string, error) {
	d, err := os.MkdirTemp("", "coddy-bdd-decisions-*")
	if err != nil {
		return "", err
	}
	s.tmpDirs = append(s.tmpDirs, d)
	return d, nil
}

func (s *bddDecisionsState) sessionUnderPermissions(mode string) error {
	var permMode string
	switch mode {
	case "bypass":
		permMode = config.PermModeBypass
	case "ask":
		permMode = config.PermModeAsk
	default:
		return fmt.Errorf("the suite spells bypass or ask permissions, got %q", mode)
	}
	cwd, err := s.tempDir()
	if err != nil {
		return err
	}
	sessionDir, err := s.tempDir()
	if err != nil {
		return err
	}
	s.st = &session.State{
		ID:         "sess_bdd_decisions",
		CWD:        cwd,
		Mode:       session.ModeAgent,
		SessionDir: sessionDir,
	}
	s.cfg = &config.Config{
		Paths: config.Paths{Home: cwd},
		// The fake row serves the scripted model; the neuraldeep row is the
		// credential the decisions check resolves.
		Providers: []config.ProviderConfig{
			{Name: "fake", Type: "openai", APIKey: "test"},
			{Name: "neuraldeep", Type: "neuraldeep", APIKey: "sk-bdd-stand-key-0123456789"},
		},
		Models:    []config.ModelEntry{{Model: "fake/model", MaxTokens: 100}},
		Agent:     config.Agent{Model: "fake/model", MaxTurns: 6},
		Tools:     config.Tools{PermissionMode: permMode},
		Decisions: config.DecisionsConfig{Enabled: true},
	}
	s.sender.cfgMode = permMode
	if !s.keySaved {
		s.oldKey, s.hadKey = os.LookupEnv("NEURALDEEP_API_KEY")
		s.keySaved = true
	}
	_ = os.Unsetenv("NEURALDEEP_API_KEY")
	return nil
}

func (s *bddDecisionsState) selectLegacyModel() error {
	s.cfg.Decisions.Model = config.DecisionsModelFRIDA
	return nil
}

// endpointClassifies serves one canned choice for every decision request and
// redirects the client at itself through the base-URL environment variable.
func (s *bddDecisionsState) endpointClassifies(choice string) error {
	// The probabilities carry the verdict now, not the choice alone: they must
	// agree with it the way the real endpoint's answer does.
	safeP, unsafeP := "0.99", "0.01"
	if choice == "unsafe" {
		safeP, unsafeP = "0.01", "0.99"
	}
	body := fmt.Sprintf(`{"answers":{"safety":{"choice":%q,"probabilities":{"safe":%s,"unsafe":%s}}}}`,
		choice, safeP, unsafeP)
	s.stand = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.standHits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path != "/decisions" {
			http.NotFound(w, r)
			return
		}
		var asked struct {
			Model string `json:"model"`
			State string `json:"state"`
		}
		if json.NewDecoder(r.Body).Decode(&asked) != nil || asked.Model != config.DecisionsModelFRIDA {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		s.standState.Store(asked.State)
		_, _ = w.Write([]byte(body))
	}))
	s.oldBase, s.hadBase = os.LookupEnv(llm.EnvNeuralDeepBaseURL)
	_ = os.Setenv(llm.EnvNeuralDeepBaseURL, s.stand.URL)
	return nil
}

func (s *bddDecisionsState) localClassifier() error {
	s.local = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodGet && r.URL.Path == "/v1/models" {
			_, _ = w.Write([]byte(`{"data":[{"id":"team/check","architecture":{"output_modalities":["decisions"]}}]}`))
			return
		}
		var req struct {
			Model, State string
			Questions    map[string]struct{ Type string }
		}
		if r.Method != http.MethodPost || r.URL.Path != "/v1/systemone" || json.NewDecoder(r.Body).Decode(&req) != nil ||
			req.Model != "team/check" || !strings.Contains(req.State, bddDecisionsMarker) || strings.Contains(req.State, "run the check command") || req.Questions["safety"].Type != "choice" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		s.localHits.Add(1)
		_, _ = w.Write([]byte(`{"answers":{"safety":{"type":"choice","choice":"safe","probabilities":{"safe":0.99,"unsafe":0.01}}}}`))
	}))
	s.cfg.Providers = append(s.cfg.Providers, config.ProviderConfig{Name: "bdd-local-classifier", Type: "openai", APIBase: s.local.URL + "/v1", Proxy: "none"})
	s.cfg.Decisions.Model = "bdd-local-classifier/team/check"
	s.cfg.Models = append(s.cfg.Models, config.ModelEntry{Model: s.cfg.Decisions.Model})
	return nil
}

func (s *bddDecisionsState) onlyLocalClassifier() error {
	if s.localHits.Load() != 1 || s.standHits.Load() != 0 || s.st.EffectiveModelID(s.cfg) != "fake/model" {
		return fmt.Errorf("local questions: %d, NeuralDeep requests: %d, chat model: %s", s.localHits.Load(), s.standHits.Load(), s.st.EffectiveModelID(s.cfg))
	}
	return nil
}

func (s *bddDecisionsState) commandOnTheAllowlist() error {
	s.cfg.Tools.CommandAllowlist = []string{"echo"}
	return nil
}

func (s *bddDecisionsState) nobodyCanAnswer() error {
	s.sender.nobody = true
	return nil
}

// modelReadTheOutput checks the request after the call: the command's output
// is the tool result the model reasons on in the same turn.
func (s *bddDecisionsState) modelReadTheOutput() error {
	if len(s.provider.seen) < 2 {
		return fmt.Errorf("the model was asked %d time(s), want a second request after the call", len(s.provider.seen))
	}
	for _, m := range s.provider.seen[1] {
		if m.Role == llm.RoleTool && m.ToolCallID == bddDecisionsCallID && strings.Contains(m.Content, bddDecisionsMarker) {
			return nil
		}
	}
	return fmt.Errorf("the second request does not carry the command output as the tool result")
}

func (s *bddDecisionsState) nobodyWasAsked() error {
	if n := len(s.sender.prompts); n != 0 {
		return fmt.Errorf("%d permission prompt(s) raised, want none", n)
	}
	return nil
}

func (s *bddDecisionsState) operatorAskedAboutADangerousCommand() error {
	if n := len(s.sender.prompts); n != 1 {
		return fmt.Errorf("%d permission prompt(s) raised, want one", n)
	}
	var body strings.Builder
	for _, item := range s.sender.prompts[0].ToolCall.Content {
		body.WriteString(item.Content.Text)
	}
	if !strings.Contains(body.String(), "classified the command as dangerous") {
		return fmt.Errorf("the prompt does not carry the verdict: %q", body.String())
	}
	return nil
}

func (s *bddDecisionsState) modelRunsARemoteCommandThenAnswers() error {
	if err := s.modelRunsTheCommandThenAnswers(); err != nil {
		return err
	}
	s.provider.remote = true
	return nil
}

func (s *bddDecisionsState) endpointWasAskedAboutTheRemoteCommand() error {
	state, _ := s.standState.Load().(string)
	if !strings.Contains(state, bddDecisionsSSHCommand) || !strings.Contains(state, bddDecisionsSSHHost) {
		return fmt.Errorf("the decisions endpoint was asked %q, want the remote command and its host", state)
	}
	return nil
}

func (s *bddDecisionsState) modelRunsTheCommandThenAnswers() error {
	if s.st == nil {
		return fmt.Errorf("no session prepared")
	}
	s.provider = &bddDecisionsProvider{}
	s.ag = NewAgent(s.cfg, s.st, s.sender, nil)
	s.ag.providerFactory = func(llm.ProviderInput) (llm.Provider, error) {
		return s.provider, nil
	}
	return nil
}

func (s *bddDecisionsState) userAsksQuestion() error {
	if s.ag == nil {
		return fmt.Errorf("no agent prepared")
	}
	var err error
	s.stop, err = s.ag.Run(context.Background(), []acp.ContentBlock{{Type: "text", Text: "run the check command"}})
	if err != nil {
		return fmt.Errorf("turn failed: %v (stop=%q)", err, s.stop)
	}
	return nil
}

func (s *bddDecisionsState) toolResult() (string, error) {
	for _, m := range s.st.GetMessages() {
		if m.Role == llm.RoleTool && m.ToolCallID == bddDecisionsCallID {
			return m.Content, nil
		}
	}
	return "", fmt.Errorf("no tool result recorded for %s", bddDecisionsCallID)
}

func (s *bddDecisionsState) toolCallAnsweredWithTheUnsafeRejection() error {
	res, err := s.toolResult()
	if err != nil {
		return err
	}
	if !strings.HasPrefix(res, commandRejectedAsUnsafePrefix) {
		return fmt.Errorf("tool result is not the unsafe rejection: %q", res)
	}
	cancelled := false
	for _, u := range s.sender.updates {
		if up, ok := u.(acp.ToolCallStatusUpdate); ok && up.ToolCallID == bddDecisionsCallID && up.Status == "cancelled" {
			cancelled = true
		}
	}
	if !cancelled {
		return fmt.Errorf("no cancelled tool_call_update was sent for %s", bddDecisionsCallID)
	}
	// The refusal must reach the model on the next round, or it cannot
	// choose another path.
	replayed := false
	for _, m := range s.provider.seen[1] {
		if m.Role == llm.RoleTool && m.ToolCallID == bddDecisionsCallID && strings.HasPrefix(m.Content, commandRejectedAsUnsafePrefix) {
			replayed = true
		}
	}
	if !replayed {
		return fmt.Errorf("the rejection was not replayed to the model as the tool result")
	}
	return nil
}

func (s *bddDecisionsState) commandOutputInSession() error {
	res, err := s.toolResult()
	if err != nil {
		return err
	}
	if !strings.Contains(res, bddDecisionsMarker) {
		return fmt.Errorf("tool result does not carry the command output: %q", res)
	}
	return nil
}

func (s *bddDecisionsState) commandOutputNotInSession() error {
	res, err := s.toolResult()
	if err != nil {
		return err
	}
	if strings.Contains(res, bddDecisionsMarker) {
		return fmt.Errorf("the command ran anyway: %q", res)
	}
	return nil
}

func (s *bddDecisionsState) decisionsEndpointWasNotAsked() error {
	if hits := s.standHits.Load(); hits != 0 {
		return fmt.Errorf("the decisions endpoint was asked %d time(s)", hits)
	}
	return nil
}

func (s *bddDecisionsState) turnEndsWithAnswer() error {
	if s.runErr != nil {
		return fmt.Errorf("turn failed: %v", s.runErr)
	}
	if s.stop != string(acp.StopReasonEndTurn) {
		return fmt.Errorf("stop reason = %q, want end_turn", s.stop)
	}
	return nil
}

func initializeDecisionsScenario(sc *godog.ScenarioContext) {
	s := &bddDecisionsState{}
	sc.Before(func(ctx context.Context, _ *godog.Scenario) (context.Context, error) {
		return ctx, s.reset()
	})
	sc.After(func(ctx context.Context, _ *godog.Scenario, _ error) (context.Context, error) {
		s.close()
		return ctx, nil
	})

	sc.Step(`^a coddy session in agent mode under (bypass|ask) permissions with the decisions check enabled$`, s.sessionUnderPermissions)
	sc.Step(`^the legacy NeuralDeep model is selected$`, s.selectLegacyModel)
	sc.Step(`^a decisions endpoint that classifies every command as (safe|unsafe)$`, s.endpointClassifies)
	sc.Step(`^a model that runs the shell command once, then answers$`, s.modelRunsTheCommandThenAnswers)
	sc.Step(`^a model that runs a remote command over SSH once, then answers$`, s.modelRunsARemoteCommandThenAnswers)
	sc.Step(`^a local provider advertising a System One classifier for command safety$`, s.localClassifier)
	sc.Step(`^only the local classifier received the safety question$`, s.onlyLocalClassifier)
	sc.Step(`^the command is on the command allowlist$`, s.commandOnTheAllowlist)
	sc.Step(`^nobody can answer a permission prompt$`, s.nobodyCanAnswer)
	sc.Step(`^the model read the command output in the same turn$`, s.modelReadTheOutput)
	sc.Step(`^nobody was asked to approve the command$`, s.nobodyWasAsked)
	sc.Step(`^the operator was asked to approve the command as one classified dangerous$`, s.operatorAskedAboutADangerousCommand)
	sc.Step(`^the decisions endpoint was asked about the command on its remote host$`, s.endpointWasAskedAboutTheRemoteCommand)
	sc.Step(`^the user asks a question$`, s.userAsksQuestion)
	sc.Step(`^the tool call is answered with the unsafe rejection$`, s.toolCallAnsweredWithTheUnsafeRejection)
	sc.Step(`^the command output is in the session$`, s.commandOutputInSession)
	sc.Step(`^the command output is not in the session$`, s.commandOutputNotInSession)
	sc.Step(`^the decisions endpoint was not asked$`, s.decisionsEndpointWasNotAsked)
	sc.Step(`^the turn ends with the model's answer$`, s.turnEndsWithAnswer)
}

func TestDecisionsCheckFeature(t *testing.T) {
	suite := godog.TestSuite{
		Name:                "decisions-check",
		ScenarioInitializer: initializeDecisionsScenario,
		Options: &godog.Options{
			Format:   "pretty",
			Paths:    []string{"../../features/decisions_check.feature"},
			TestingT: t,
			Strict:   true,
		},
	}
	if suite.Run() != 0 {
		t.Fatal("decisions check feature suite failed")
	}
}
