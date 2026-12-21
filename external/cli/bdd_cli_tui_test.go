//go:build cli

package cli

// Godog harness for features/cli_tui.feature: the console app runs over a real
// session.Manager and FileStore in a temp home, a scripted stub agent runner
// (no LLM), and a fake in-memory terminal. Steps feed key sequences through
// the app input channel and assert on the rendered frame snapshot, on stub
// observations, and on persisted session state.

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cucumber/godog"

	"github.com/EvilFreelancer/coddy-agent/external/cli/tui"
	"github.com/EvilFreelancer/coddy-agent/internal/acp"
	"github.com/EvilFreelancer/coddy-agent/internal/agent"
	"github.com/EvilFreelancer/coddy-agent/internal/bgtask"
	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/docs"
	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	"github.com/EvilFreelancer/coddy-agent/internal/mcp"
	"github.com/EvilFreelancer/coddy-agent/internal/mcp/mcptest"
	"github.com/EvilFreelancer/coddy-agent/internal/rules"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
)

// neuralDeepUsageBDDKey is the stored hub login of the console scenarios.
const neuralDeepUsageBDDKey = "sk-cli-bdd-usage-key-0123456789ab"

// usageStandPayload renders the hub's schema-1 GET /limits answer for a pro
// wallet key with the session counter at used (limit 15000).
func usageStandPayload(used int) string {
	return `{"schema":1,"observed_at":"2026-09-06T17:47:02Z","tier":"pro","tier_expires_at":null,
 "unlimited_volume":false,"options":[],"bypass":false,"fair_use":true,
 "key":{"name":"coddy","status":"ok","billing_mode":"wallet","cap":null},
 "decision":{"scope":"chat","can_request":true,"blockers":[],"retry_after_sec":null},
 "chat":{"session":{"used":` + strconv.Itoa(used) + `,"limit":15000,"remaining":` + strconv.Itoa(15000-used) + `,"reset_in_sec":777,
                    "resets_at":"2026-09-06T17:59:59Z","window":"3h"},
         "week":{"used":9981,"limit":150000,"remaining":140019,"reset_in_sec":22378,
                 "resets_at":"2026-09-07T00:00:00Z","window":"iso-week"},
         "rpm":{"used":2,"limit":120,"remaining":118,"reset_in_sec":58},"cooldown_sec":0,"scope":"account"},
 "daily_capacity":{"pct_used":0.0,"exhausted":false,"resets_at":"2026-09-07T00:00:00+00:00"},
 "night":{"enabled":true,"active":false,"capacity_factor":2},
 "wallet":{"balance_rub":-1229.244167,"spent_rub_30d":2000.73518},"kimi":null}`
}

// usageClock is the manager's clock in the neuraldeep scenarios: real time
// plus whatever the steps added, so the pacing floor can be crossed at will.
type usageClock struct {
	mu     sync.Mutex
	offset time.Duration
}

func (c *usageClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return time.Now().Add(c.offset)
}

func (c *usageClock) advance(d time.Duration) {
	c.mu.Lock()
	c.offset += d
	c.mu.Unlock()
}

// bddTerminal is the in-memory terminal for the harness. Its size is read by
// the render goroutine and written by a step that resizes the window, so it is
// guarded like the real terminal's.
type bddTerminal struct {
	mu         sync.Mutex
	cols, rows int
}

// Resize is the step's side of SIGWINCH: the new size is in place before the
// app is told about it, as ProcessTerminal does.
func (f *bddTerminal) Resize(cols, rows int) {
	f.mu.Lock()
	f.cols, f.rows = cols, rows
	f.mu.Unlock()
}

func (f *bddTerminal) Write(string) {}
func (f *bddTerminal) Columns() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.cols
}

func (f *bddTerminal) Rows() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.rows
}
func (f *bddTerminal) HideCursor()                      {}
func (f *bddTerminal) ShowCursor()                      {}
func (f *bddTerminal) Start(func([]byte), func()) error { return nil }
func (f *bddTerminal) Stop()                            {}
func (f *bddTerminal) SetTitle(string)                  {}

// stubDirective drives the scripted turn.
type stubDirective struct {
	kind    string // stream, tool_start, tool_done, permission, question, block, fail, end
	text    string
	tool    string
	argsKey string
	argsVal string
	// argsJSON carries a whole argument object for calls that need more than
	// one field (spawn_agent), and replaces the argsKey/argsVal pair.
	argsJSON string
	preview  string
	err      error
	blockCh  chan struct{}
	// taken is closed by the turn that pops this directive, so a step can wait
	// for the hand-off instead of guessing at it with a pause.
	taken   chan struct{}
	qParams *acp.QuestionRequestParams
}

type cliTUIState struct {
	mu   sync.Mutex
	home string
	// homes is every home the scenario built an app over: a step that
	// rebuilds the app starts a new one, and the shutdown removes them all.
	homes []string
	cwd   string

	cfg   *config.Config
	store *session.FileStore
	app   *App
	// term is the app's terminal, kept so a step can resize the window.
	term *bddTerminal

	runCtx    context.Context
	runCancel context.CancelFunc
	appDone   chan error

	// bgSessionID and bgTaskID name the pooled command a scenario started.
	bgSessionID string
	bgTaskID    string
	// wakerAttached says the scenario attached the console's waker to the
	// process pool, which the shutdown takes off again.
	wakerAttached bool

	directives chan stubDirective
	turnEnds   chan struct{}

	permOutcome string
	permOption  string
	// detachedAnswers carries what a background subagent's prompt returned.
	detachedAnswers chan *acp.PermissionResult
	questionAns     [][]string
	prompts         []string
	// pictures holds the pictures each stub turn's prompt carried.
	pictures     [][]llm.ImagePart
	sawCancel    bool
	activeToolID string
	toolSeq      int
	blockedCh    chan struct{}

	prevSessionID string
	// outside is a folder outside the workspace the "@" scenarios browse.
	outside string

	printOut  *syncBuffer
	printDone chan error

	// The neuraldeep scenarios: the manager, the stand-in GET /limits, its
	// session counter, the manager clock, and the environment to restore.
	mgr         *session.Manager
	usageStand  *httptest.Server
	usageUsed   int
	usageClock  *usageClock
	prevBaseEnv string
	prevKeyEnv  string
	usageEnvSet bool
	// usageAsked counts the stand-in's requests (under mu).
	usageAsked int

	// mcpRelease is the file the gated MCP server of the scenario waits for
	// before it answers initialize; mcpOffered (under mu) records the MCP
	// clients the stub turn found on its session when it started.
	mcpRelease string
	// mcpOffered holds, per stub turn, the MCP clients the turn found on its
	// session when it started.
	mcpOffered [][]string
	// mcpStarted is the marker the project mcp.json stub writes when spawned.
	mcpStarted string
	// mcpTokens is what the tool of each mcptest server of the scenario
	// answers, by server name; mcpRemote are the remote ones to close.
	mcpTokens map[string]string
	mcpRemote []*mcptest.Server
	// skillDirs and skillSources go into the config the app is built with;
	// silentSource is the skill source that accepts and never answers.
	skillDirs    []string
	skillSources []string
	silentSource *silentListener
	// loginStand is the stand-in hub of a /login scenario
	// (features/cli_login.feature); compatibleServer is the stand-in
	// OpenAI-compatible endpoint the provider picker is pointed at.
	loginStand       *loginStand
	compatibleServer *httptest.Server
	// acpCommand starts the scripted ACP agent of a picker scenario.
	acpCommand string
	// t is the scenario's own testing.TB, for helpers that need one.
	t testing.TB
}

// syncBuffer is a goroutine-safe string sink for the one-shot print steps.
type syncBuffer struct {
	mu sync.Mutex
	b  strings.Builder
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

func (s *cliTUIState) reset() {
	s.home, s.cwd, s.homes = "", "", nil
	s.acpCommand = ""
	s.cfg, s.store, s.app = nil, nil, nil
	s.permOutcome, s.permOption = "", ""
	s.detachedAnswers = nil
	s.questionAns = nil
	s.prompts = nil
	s.pictures = nil
	s.sawCancel = false
	s.activeToolID = ""
	s.toolSeq = 0
	s.blockedCh = nil
	s.prevSessionID = ""
	s.mcpRelease, s.mcpOffered, s.mcpStarted = "", nil, ""
	s.mcpTokens, s.mcpRemote = nil, nil
	s.skillDirs, s.skillSources, s.silentSource = nil, nil, nil
	if s.outside != "" {
		_ = os.RemoveAll(s.outside)
	}
	s.outside = ""
	s.printOut = nil
	s.printDone = nil
	s.mgr = nil
	s.usageStand = nil
	s.usageUsed = 407
	s.usageClock = nil
	s.usageEnvSet = false
	s.usageAsked = 0
	s.directives = make(chan stubDirective, 16)
	s.turnEnds = make(chan struct{}, 4)
}

func (s *cliTUIState) shutdown() {
	// The console's waker goes first: a task stopped below must not wake an
	// app that is already quitting, nor the next scenario's.
	if s.wakerAttached {
		bgtask.Default().SubscribeKeyed(bgtask.WakeWatcherKey, nil)
		s.wakerAttached = false
	}
	// A pooled command of the scenario must not outlive it: the pool is the
	// process's own, shared by every scenario of the suite.
	if s.bgSessionID != "" {
		bgtask.Default().StopSession(s.bgSessionID)
		bgtask.Default().ReleaseSession(s.bgSessionID)
		s.bgSessionID, s.bgTaskID = "", ""
	}
	if s.runCancel != nil {
		s.runCancel()
	}
	if s.app != nil {
		closeConsole(s.app, s.appDone != nil)
		// App workers may still request provider usage after the UI loop exits.
		// Join them before shutting down the manager's usage wait group.
		s.app.JoinWorkers(3 * time.Second)
	}
	// The stand-in is selected through a process-wide variable: no usage
	// fetch may outlive the scenario, or it lands on the next one's server.
	if s.mgr != nil {
		s.mgr.ShutdownProviderUsage(2 * time.Second)
	}
	if s.usageStand != nil {
		s.usageStand.Close()
		s.usageStand = nil
	}
	for _, srv := range s.mcpRemote {
		srv.Close()
	}
	s.mcpRemote = nil
	if s.silentSource != nil {
		s.silentSource.close()
		s.silentSource = nil
	}
	if s.loginStand != nil {
		s.loginStand.stop()
		s.loginStand = nil
	}
	if s.compatibleServer != nil {
		s.compatibleServer.Close()
		s.compatibleServer = nil
	}
	if s.usageEnvSet {
		_ = os.Setenv(llm.EnvNeuralDeepBaseURL, s.prevBaseEnv)
		_ = os.Setenv("NEURALDEEP_API_KEY", s.prevKeyEnv)
		s.usageEnvSet = false
	}
	// The scenario's homes and outside folder live in the system temp dir. Left
	// behind, a home per scenario piles up there, and the "@" scenario that
	// browses an absolute path lists that dir on every key it types.
	for _, home := range s.homes {
		_ = os.RemoveAll(home)
	}
	s.homes = nil
	if s.outside != "" {
		_ = os.RemoveAll(s.outside)
		s.outside = ""
	}
}

// --- rules discovery reads nothing at start ---

// workspaceHoldsUntouchedNestedAgents puts a nested AGENTS.md into the
// session workspace. No tool enters that folder in the scenario, so nothing
// may read it: a session start that walked the tree would list it.
func (s *cliTUIState) workspaceHoldsUntouchedNestedAgents() error {
	dir := filepath.Join(s.cwd, "pkg")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "AGENTS.md"), []byte("notes nobody asked for"), 0o644)
}

// rulesDiscoveryOn flips the shared configuration the manager reads at
// session start; the Background built the app with discovery off.
func (s *cliTUIState) rulesDiscoveryOn() error {
	if s.cfg == nil {
		return fmt.Errorf("no console app to switch rules discovery on for")
	}
	on := true
	s.cfg.Rules.AutoDiscover = &on
	return nil
}

func (s *cliTUIState) catalogHoldsNoNestedAgents() error {
	st := s.mgr.SessionByID(s.app.sessionID)
	if st == nil {
		return fmt.Errorf("no live session %q", s.app.sessionID)
	}
	for _, r := range st.GetRulesCatalog() {
		if r.Source == rules.SourceAgents {
			return fmt.Errorf("the session start read a nested AGENTS.md nobody touched: %s", r.FilePath)
		}
	}
	return nil
}

// stubRunner executes scripted directives against the sender, mirroring what
// the real agent does (user message persisted first, then streamed effects).
func (s *cliTUIState) stubRunner(ctx context.Context, st *session.State, prompt []acp.ContentBlock, snd acp.UpdateSender) (string, error) {
	userText := ""
	for _, b := range prompt {
		if b.Type == "text" {
			userText += b.Text
		}
	}
	// Like the agent, the turn takes the pictures its prompt brought.
	pictures := st.TakePendingImageParts()
	s.mu.Lock()
	s.prompts = append(s.prompts, userText)
	s.pictures = append(s.pictures, pictures)
	var offered []string
	for _, c := range st.GetMCPClients() {
		offered = append(offered, c.Name())
	}
	s.mcpOffered = append(s.mcpOffered, offered)
	s.mu.Unlock()
	// Like the agent: a woken turn tells the surface what woke it before its
	// first message is persisted, and the message keeps the marker.
	wake := st.TakeTurnWake()
	if wake != nil {
		_ = snd.SendSessionUpdate(st.GetID(), session.BackgroundWakeUpdate(wake))
	}
	// A turn the supervisor started does the same with its goal marker.
	goalTurn := st.TakeTurnGoal()
	if goalTurn != nil {
		_ = snd.SendSessionUpdate(st.GetID(), session.GoalTurnUpdate(goalTurn))
	}
	st.AddMessage(llm.Message{Role: llm.RoleUser, Content: userText, CreatedAt: time.Now().UTC().Format(time.RFC3339),
		BackgroundWake: wake, GoalTurn: goalTurn})
	sessionID := st.GetID()
	assistant := ""
	defer func() {
		if assistant != "" {
			st.AddMessage(llm.Message{Role: llm.RoleAssistant, Content: assistant, CreatedAt: time.Now().UTC().Format(time.RFC3339)})
		}
		select {
		case s.turnEnds <- struct{}{}:
		default:
		}
	}()
	for {
		select {
		case <-ctx.Done():
			s.mu.Lock()
			s.sawCancel = true
			s.mu.Unlock()
			return string(acp.StopReasonCancelled), nil
		case d := <-s.directives:
			switch d.kind {
			case "stream":
				_ = snd.SendSessionUpdate(sessionID, acp.MessageChunkUpdate{
					SessionUpdate: "agent_message_chunk",
					Content:       acp.ContentBlock{Type: "text", Text: d.text},
				})
				assistant += d.text
			case "tool_start":
				s.toolSeq++
				s.activeToolID = fmt.Sprintf("call_%d", s.toolSeq)
				_ = snd.SendSessionUpdate(sessionID, acp.ToolCallUpdate{
					SessionUpdate: "tool_call", ToolCallID: s.activeToolID,
					Title: d.tool, Kind: "read", Status: "pending",
				})
				args := d.argsJSON
				if args == "" {
					args = fmt.Sprintf("{%q: %q}", d.argsKey, d.argsVal)
				}
				_ = snd.SendSessionUpdate(sessionID, acp.ToolCallStatusUpdate{
					SessionUpdate: "tool_call_update", ToolCallID: s.activeToolID,
					Status:  "in_progress",
					Content: []acp.ToolCallResultItem{{Type: "content", Content: acp.ContentBlock{Type: "text", Text: args}}},
				})
			case "tool_open":
				// The announce alone: the arguments stream after it, as the
				// agent emits them, so the call sits in the preparing phase.
				s.toolSeq++
				s.activeToolID = fmt.Sprintf("call_%d", s.toolSeq)
				_ = snd.SendSessionUpdate(sessionID, acp.ToolCallUpdate{
					SessionUpdate: "tool_call", ToolCallID: s.activeToolID,
					Title: d.tool, Kind: "read", Status: "pending",
				})
			case "tool_input":
				// One frame of the streaming arguments: a pending update whose
				// toolInputProgress meta carries the cumulative human-readable
				// snapshot, as internal/agent/tool_input_progress.go emits it.
				_ = snd.SendSessionUpdate(sessionID, acp.ToolCallStatusUpdate{
					SessionUpdate: "tool_call_update", ToolCallID: s.activeToolID,
					Status: "pending",
					Meta: map[string]interface{}{"coddy": map[string]interface{}{
						"toolInputProgress": map[string]interface{}{"input_preview": d.preview},
					}},
				})
			case "tool_run":
				// The arguments are complete and execution begins.
				_ = snd.SendSessionUpdate(sessionID, acp.ToolCallStatusUpdate{
					SessionUpdate: "tool_call_update", ToolCallID: s.activeToolID,
					Status:  "in_progress",
					Content: []acp.ToolCallResultItem{{Type: "content", Content: acp.ContentBlock{Type: "text", Text: d.argsJSON}}},
				})
			case "tool_done":
				lineCount := strings.Count(d.preview, "\n") + 1
				var meta map[string]interface{}
				if lineCount > 10 {
					meta = map[string]interface{}{
						"coddy": map[string]interface{}{
							"toolResultPreview": map[string]interface{}{
								"truncated": true, "totalLines": lineCount + 5, "previewLines": lineCount,
							},
						},
					}
				}
				_ = snd.SendSessionUpdate(sessionID, acp.ToolCallStatusUpdate{
					SessionUpdate: "tool_call_update", ToolCallID: s.activeToolID,
					Status:  "completed",
					Content: []acp.ToolCallResultItem{{Type: "content", Content: acp.ContentBlock{Type: "text", Text: d.preview}}},
					Meta:    meta,
				})
			case "permission":
				res, err := snd.RequestPermission(ctx, acp.PermissionRequestParams{
					SessionID: sessionID,
					ToolCall:  acp.PermissionToolCall{ToolCallID: "perm_1", Title: "Run: " + d.tool, Status: "pending"},
					Options: []acp.PermissionOption{
						{OptionID: "allow", Name: "Allow", Kind: "allow_once"},
						{OptionID: "allow_always", Name: "Always allow", Kind: "allow_always"},
						{OptionID: "reject", Name: "Reject", Kind: "reject_once"},
					},
				})
				if err == nil && res != nil {
					s.mu.Lock()
					s.permOutcome, s.permOption = res.Outcome, res.OptionID
					s.mu.Unlock()
				}
			case "question":
				// The real agent runs the question tool like any other call:
				// a tool_call block opens, the arguments stream in, the
				// operator answers, and the JSON result closes the block.
				s.toolSeq++
				s.activeToolID = fmt.Sprintf("call_%d", s.toolSeq)
				_ = snd.SendSessionUpdate(sessionID, acp.ToolCallUpdate{
					SessionUpdate: "tool_call", ToolCallID: s.activeToolID,
					Title: "question", Kind: "other", Status: "pending",
				})
				args, _ := json.Marshal(map[string]interface{}{"questions": d.qParams.Questions})
				_ = snd.SendSessionUpdate(sessionID, acp.ToolCallStatusUpdate{
					SessionUpdate: "tool_call_update", ToolCallID: s.activeToolID,
					Status:  "in_progress",
					Content: []acp.ToolCallResultItem{{Type: "content", Content: acp.ContentBlock{Type: "text", Text: string(args)}}},
				})
				res, err := snd.RequestQuestion(ctx, *d.qParams)
				var answers [][]string
				if err == nil && res != nil {
					answers = res.Answers
					s.mu.Lock()
					s.questionAns = answers
					s.mu.Unlock()
				}
				result, _ := json.Marshal(acp.QuestionResult{Answers: answers})
				_ = snd.SendSessionUpdate(sessionID, acp.ToolCallStatusUpdate{
					SessionUpdate: "tool_call_update", ToolCallID: s.activeToolID,
					Status:  "completed",
					Content: []acp.ToolCallResultItem{{Type: "content", Content: acp.ContentBlock{Type: "text", Text: string(result)}}},
				})
			case "block":
				if d.taken != nil {
					close(d.taken)
				}
				s.blockedCh = d.blockCh
				select {
				case <-ctx.Done():
					s.mu.Lock()
					s.sawCancel = true
					s.mu.Unlock()
					close(d.blockCh)
					return string(acp.StopReasonCancelled), nil
				case <-d.blockCh:
				}
			case "call_mcp":
				// The tool of every MCP server the session holds is called,
				// the way the agent routes a model's call, and each answer
				// is a line of the reply.
				for _, c := range st.GetMCPClients() {
					out, err := c.CallTool(ctx, mcptest.Tool, `{}`)
					if err != nil {
						out = "error: " + err.Error()
					}
					line := c.Name() + " answered " + out + "\n"
					_ = snd.SendSessionUpdate(sessionID, acp.MessageChunkUpdate{
						SessionUpdate: "agent_message_chunk",
						Content:       acp.ContentBlock{Type: "text", Text: line},
					})
					assistant += line
				}
			case "fail":
				return "", d.err
			case "end":
				return string(acp.StopReasonEndTurn), nil
			}
		}
	}
}

func (s *cliTUIState) buildApp() error { return s.buildAppWith(false) }

// buildAppWithReasoning configures the console with a reasoning-capable stub
// model and medium as its default level. The fixture reaches the manager
// before it creates the scenario session.
func (s *cliTUIState) buildAppWithReasoning() error {
	models := []config.ModelEntry{{
		Model:            "stub/gpt-5.6-terra",
		MaxTokens:        1000,
		MaxContextTokens: 100000,
		ReasoningDefault: "medium",
	}}
	return s.buildAppWithModels(false, true, models, "stub/gpt-5.6-terra")
}

// buildAppWithManyModels configures the console with a model list longer than
// any short terminal can draw, so a selector over it has to give rows up.
func (s *cliTUIState) buildAppWithManyModels(n int) error {
	models := make([]config.ModelEntry, n)
	for i := range models {
		models[i] = config.ModelEntry{
			Model:            fmt.Sprintf("stub/model-%02d", i+1),
			MaxTokens:        1000,
			MaxContextTokens: 100000,
		}
	}
	return s.buildAppWithModels(false, true, models, models[0].Model)
}

// buildAppWith assembles the console; with neuraldeep the default model
// belongs to a neuraldeep provider whose stored hub login points at a
// stand-in GET /limits, and the manager runs on the scenario's clock.
func (s *cliTUIState) buildAppWith(neuraldeep bool) error {
	return s.buildAppWithUsagePanel(neuraldeep, true)
}

// buildAppWithUsagePanel is buildAppWith with the neuraldeep row's usage
// limits panel switched on or off (providers[].usage_limits_panel).
func (s *cliTUIState) buildAppWithUsagePanel(neuraldeep, panel bool) error {
	return s.buildAppWithModels(neuraldeep, panel, nil, "")
}

// buildAppWithModels assembles the console with an optional model fixture.
// Its model selection is applied before session.NewManager sees the config.
func (s *cliTUIState) buildAppWithModels(neuraldeep, panel bool, models []config.ModelEntry, defaultModel string) error {
	s.home = filepath.Join(os.TempDir(), fmt.Sprintf("coddy-cli-bdd-%d", time.Now().UnixNano()))
	s.homes = append(s.homes, s.home)
	s.cwd = filepath.Join(s.home, "work")
	for _, d := range []string{s.home, s.cwd, filepath.Join(s.home, "sessions")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			return err
		}
	}
	noAuto := false
	cfg := &config.Config{
		Paths: config.Paths{Home: s.home, CWD: s.cwd},
		Providers: []config.ProviderConfig{
			{Name: "stub", Type: "openai", APIBase: "http://127.0.0.1:0", APIKey: "test"},
		},
		Models: []config.ModelEntry{
			{Model: "stub/model-one", MaxTokens: 1000, MaxContextTokens: 100000},
			{Model: "stub/model-two", MaxTokens: 1000, MaxContextTokens: 100000},
		},
		Agent: config.Agent{Model: "stub/model-one", QueueMode: "steer"},
	}
	if neuraldeep {
		if err := s.startUsageStand(); err != nil {
			return err
		}
		if err := llm.SaveNeuralDeepAuth(config.NeuralDeepAuthPath(s.home, "neuraldeep"), neuralDeepUsageBDDKey, "https://hub.bdd.invalid", llm.NeuralDeepClientID, "coddy"); err != nil {
			return err
		}
		row := config.ProviderConfig{Name: "neuraldeep", Type: "neuraldeep"}
		if !panel {
			off := false
			row.UsageLimitsPanel = &off
		}
		cfg.Providers = append(cfg.Providers, row)
		cfg.Models = append(cfg.Models, config.ModelEntry{Model: "neuraldeep/qwen3.8-27b", MaxTokens: 1000, MaxContextTokens: 100000})
		cfg.Agent.Model = "neuraldeep/qwen3.8-27b"
	}
	if len(models) > 0 {
		cfg.Models = models
		cfg.Agent.Model = defaultModel
	}
	cfg.Tools.PermissionMode = "ask"
	cfg.Rules.AutoDiscover = &noAuto
	cfg.Skills.Dirs = append(cfg.Skills.Dirs, s.skillDirs...)
	if len(s.skillSources) > 0 {
		// Remote sources are declared in the home marketplaces.json.
		if err := config.WriteMarketplacesFile(config.GlobalMarketplacesPath(cfg.Paths.Home), config.MarketplacesFile{Sources: s.skillSources}); err != nil {
			return err
		}
	}
	s.cfg = cfg
	s.store = &session.FileStore{Root: filepath.Join(s.home, "sessions")}

	log := slog.New(slog.DiscardHandler)
	term := &bddTerminal{cols: 100, rows: 35}
	s.term = term
	var app *App
	late := &lateBoundSender{}
	mgr := session.NewManager(cfg, late, s.stubRunner, log, s.cwd, s.store)
	wireLocalManager(mgr)
	if neuraldeep {
		s.usageClock = &usageClock{}
		mgr.SetProviderUsageClock(s.usageClock.Now, func(d time.Duration, fn func()) func() bool {
			return time.AfterFunc(d, fn).Stop
		})
	}
	s.mgr = mgr
	app = newApp(cfg, mgr, log, term, "dark", true)
	late.inner = app.Sender()
	s.app = app
	return nil
}

// startUsageStand serves GET /limits with the scenario's session counter
// and routes the neuraldeep provider at it.
func (s *cliTUIState) startUsageStand() error {
	s.usageStand = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/limits" || r.Header.Get("Authorization") != "Bearer "+neuralDeepUsageBDDKey {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		s.mu.Lock()
		s.usageAsked++
		used := s.usageUsed
		s.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprint(w, usageStandPayload(used))
	}))
	s.prevBaseEnv = os.Getenv(llm.EnvNeuralDeepBaseURL)
	s.prevKeyEnv = os.Getenv("NEURALDEEP_API_KEY")
	s.usageEnvSet = true
	if err := os.Setenv(llm.EnvNeuralDeepBaseURL, s.usageStand.URL); err != nil {
		return err
	}
	return os.Setenv("NEURALDEEP_API_KEY", "")
}

// --- provider usage steps ---

func (s *cliTUIState) aConsoleAppWithNeuralDeep() error { return s.buildAppWith(true) }

func (s *cliTUIState) aConsoleAppWithNeuralDeepPanelOff() error {
	return s.buildAppWithUsagePanel(true, false)
}

// standNeverAsked joins the manager's fetches first, so a request still in
// flight would be counted.
func (s *cliTUIState) standNeverAsked() error {
	if s.mgr != nil {
		if err := s.mgr.WaitProviderUsageIdle(2 * time.Second); err != nil {
			return err
		}
	}
	s.mu.Lock()
	n := s.usageAsked
	s.mu.Unlock()
	if n != 0 {
		return fmt.Errorf("the stand-in limits API was asked %d times, want none", n)
	}
	return nil
}

func (s *cliTUIState) standReportsSessionAt(pct int) error {
	s.mu.Lock()
	s.usageUsed = pct * 15000 / 100
	s.mu.Unlock()
	return nil
}

func (s *cliTUIState) footerShowsUsage(text string) error {
	return s.waitScreen(text, 3*time.Second)
}

func (s *cliTUIState) transcriptShowsUsageNotice(text string) error {
	return s.waitScreen(text, 3*time.Second)
}

func (s *cliTUIState) usageClockMoves(seconds int) error {
	if s.usageClock == nil {
		return fmt.Errorf("no usage clock: the scenario has no neuraldeep provider")
	}
	s.usageClock.advance(time.Duration(seconds) * time.Second)
	return nil
}

// sessionRunsBackgroundCommand starts a real command in the process's task pool under
// the console's session, the way run_command with background: true does.
func (s *cliTUIState) sessionRunsBackgroundCommand(command string) error {
	if runtime.GOOS == "windows" {
		return godog.ErrSkip
	}
	sessionID := s.app.sessionID
	snap, err := bgtask.Default().Start(bgtask.Spec{SessionID: sessionID, Command: command, CWD: s.cfg.Paths.CWD})
	if err != nil {
		return err
	}
	s.bgTaskID = snap.ID
	s.bgSessionID = sessionID
	return nil
}

// sessionRunsWakingBackgroundCommand is sessionRunsBackgroundCommand with
// notify_on_finish, on a console whose waker is attached the way buildApp
// attaches it.
func (s *cliTUIState) sessionRunsWakingBackgroundCommand(command string) error {
	if runtime.GOOS == "windows" {
		return godog.ErrSkip
	}
	s.app.attachBackgroundWaker(bgtask.Default())
	s.wakerAttached = true
	sessionID := s.app.sessionID
	snap, err := bgtask.Default().Start(bgtask.Spec{SessionID: sessionID, Command: command, CWD: s.cfg.Paths.CWD, NotifyOnFinish: true})
	if err != nil {
		return err
	}
	s.bgTaskID = snap.ID
	s.bgSessionID = sessionID
	return nil
}

// transcriptShowsNothingOfTheWake checks that the woken turn reads as the agent
// carrying on: neither the instruction the turn started from nor a note about
// the wake is on screen.
func (s *cliTUIState) transcriptShowsNothingOfTheWake() error {
	text := s.screenText()
	for _, unwanted := range []string{"background task you started has finished", "Woken by", s.bgTaskID} {
		if strings.Contains(text, unwanted) {
			return fmt.Errorf("the woken turn shows %q:\n%s", unwanted, text)
		}
	}
	return nil
}

// wokenTurnWasHandedOutcome waits for the turn the task's end started and checks
// that its prompt names the task and how it ended.
func (s *cliTUIState) wokenTurnWasHandedOutcome() error {
	taskID := s.bgTaskID
	deadline := time.Now().Add(within(10 * time.Second))
	for {
		s.mu.Lock()
		prompts := append([]string(nil), s.prompts...)
		s.mu.Unlock()
		for _, p := range prompts {
			if strings.Contains(p, taskID) && strings.Contains(p, "did not succeed") {
				return nil
			}
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("no turn was handed the outcome of %s: %q", taskID, prompts)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func (s *cliTUIState) tasksOverlaySaysWakes() error {
	return s.waitScreen("wakes the agent", 3*time.Second)
}

func (s *cliTUIState) tasksOverlayListsRunning(title string) error {
	if err := s.waitScreen("Background tasks", 3*time.Second); err != nil {
		return err
	}
	if err := s.waitScreen(title, 3*time.Second); err != nil {
		return err
	}
	return s.waitScreen("1 running", 3*time.Second)
}

func (s *cliTUIState) footerNamesRunningTasks(n int) error {
	return s.waitScreen(fmt.Sprintf("%d task running (/tasks)", n), 3*time.Second)
}

func (s *cliTUIState) operatorOpensSelectedTask() error {
	s.press("\r")
	return nil
}

func (s *cliTUIState) tasksOverlayShowsOutput(text string) error {
	return s.waitScreen(text, 5*time.Second)
}

func (s *cliTUIState) operatorStopsTaskFromOverlay() error {
	s.press("s")
	return nil
}

func (s *cliTUIState) backgroundCommandIsStopped() error {
	deadline := time.Now().Add(within(10 * time.Second))
	for time.Now().Before(deadline) {
		snap, err := bgtask.Default().Get(s.app.sessionID, s.bgTaskID)
		if err != nil {
			return err
		}
		if snap.Status == bgtask.StatusStopped {
			return nil
		}
		time.Sleep(20 * time.Millisecond)
	}
	return fmt.Errorf("task %s was never stopped", s.bgTaskID)
}

func (s *cliTUIState) tasksOverlayListsStopped() error {
	return s.waitScreen("stopped", 5*time.Second)
}

func (s *cliTUIState) operatorSubmitsCommand(text string) error {
	s.typeText(text)
	s.press("\r")
	return nil
}

func (s *cliTUIState) usageReportShows(text string) error {
	return s.waitScreen(text, 3*time.Second)
}

func (s *cliTUIState) operatorSwitchesModelTo(id string) error {
	s.typeText("/model " + id)
	s.press("\r")
	return nil
}

func (s *cliTUIState) footerNamesModel(text string) error {
	return s.waitScreen(text, 3*time.Second)
}

// footerHidesUsage waits for the usage line to leave the frame: the model
// switch renders asynchronously, so the absence is polled rather than read
// once.
func (s *cliTUIState) footerHidesUsage() error {
	deadline := time.Now().Add(within(2 * time.Second))
	for time.Now().Before(deadline) {
		if !strings.Contains(s.screenText(), "3h 3%") {
			return nil
		}
		time.Sleep(15 * time.Millisecond)
	}
	return fmt.Errorf("the usage line is still on screen:\n%s", s.screenText())
}

func (s *cliTUIState) startApp(sessionID string) error {
	return s.launchApp(func(ctx context.Context) error { return s.app.Start(ctx, sessionID, false) })
}

// launchApp runs start - the startup that happens before raw mode, in the
// order run.go gives it - and then the console's loop.
func (s *cliTUIState) launchApp(start func(ctx context.Context) error) error {
	if s.app == nil {
		if err := s.buildApp(); err != nil {
			return err
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	s.runCtx, s.runCancel = ctx, cancel
	if err := start(ctx); err != nil {
		cancel()
		return err
	}
	s.appDone = make(chan error, 1)
	go func() { s.appDone <- s.app.Run(ctx) }()
	return s.waitScreen("coddy v", 3*time.Second)
}

// closeConsole closes an app the way runInteractive does, once its loop has
// returned: Close stops the timers the loop arms, so closing a live loop from
// the test goroutine races with it. The caller has cancelled Run's context
// already; ran says whether Run was started at all.
func closeConsole(app *App, ran bool) {
	if ran {
		select {
		case <-app.doneCh:
		case <-time.After(2 * time.Second):
		}
	}
	app.Close()
}

// onLoop runs fn on the console's UI loop and waits for it, up to timeout for
// the loop to take the call and as long again for fn to return. The editor and
// the rest of the component tree belong to that goroutine while Run is live, so
// a step reads them there rather than from the test goroutine.
func (s *cliTUIState) onLoop(timeout time.Duration, fn func()) error {
	timeout = within(timeout)
	done := make(chan struct{})
	select {
	case s.app.updatesCh <- updateMsg{update: uiCall(func() { fn(); close(done) })}:
	case <-time.After(timeout):
		return fmt.Errorf("the console loop took no call within %s", timeout)
	}
	select {
	case <-done:
		return nil
	case <-time.After(timeout):
		return fmt.Errorf("the console loop did not run the call within %s", timeout)
	}
}

// screenText returns the current frame stripped of styling.
func (s *cliTUIState) screenText() string {
	lines := s.app.screen.Snapshot()
	var b strings.Builder
	for _, l := range lines {
		b.WriteString(tui.StripTerminalSequences(l))
		b.WriteString("\n")
	}
	return b.String()
}

// visibleScreen is what the terminal can display: the bottom rows of the
// frame, which is where MainScreen leaves the viewport. The screen text above
// them is in the emulator's scrollback, not on the operator's screen.
func (s *cliTUIState) visibleScreen() string {
	lines := s.app.screen.Snapshot()
	if rows := s.term.Rows(); len(lines) > rows {
		lines = lines[len(lines)-rows:]
	}
	var b strings.Builder
	for _, l := range lines {
		b.WriteString(tui.StripTerminalSequences(l))
		b.WriteString("\n")
	}
	return b.String()
}

func (s *cliTUIState) waitVisible(needle string, timeout time.Duration) error {
	deadline := time.Now().Add(within(timeout))
	for time.Now().Before(deadline) {
		if strings.Contains(s.visibleScreen(), needle) {
			return nil
		}
		time.Sleep(15 * time.Millisecond)
	}
	return fmt.Errorf("the %d rows the terminal shows never held %q; they are:\n%s",
		s.term.Rows(), needle, s.visibleScreen())
}

func (s *cliTUIState) transcriptMarksClickableLink(url string) error {
	needle := "\x1b]8;;" + url + "\x07"
	for _, line := range s.app.screen.Snapshot() {
		if strings.Contains(line, needle) {
			return nil
		}
	}
	return fmt.Errorf("transcript did not render %q as an OSC 8 link; last frame:\n%s", url, s.screenText())
}

func (s *cliTUIState) terminalSupportsOSC8Hyperlinks() error {
	s.app.mdTheme = markdownTheme(s.app.theme, true)
	return nil
}

// terminalIsRowsTall sets the window height before the app starts.
func (s *cliTUIState) terminalIsRowsTall(rows int) error {
	s.term.Resize(s.term.Columns(), rows)
	return nil
}

// terminalShrinksTo resizes the running console, as SIGWINCH does.
func (s *cliTUIState) terminalShrinksTo(rows int) error {
	s.term.Resize(s.term.Columns(), rows)
	s.app.OnTerminalResize()
	return s.onLoop(2*time.Second, func() {})
}

// operatorOpensModelSelector presses ctrl+l and waits for the modal.
func (s *cliTUIState) operatorOpensModelSelector() error {
	s.press("\x0c")
	deadline := time.Now().Add(within(3 * time.Second))
	for time.Now().Before(deadline) {
		if _, title, err := s.selectedLabel(); err == nil && title == "Select model" {
			return nil
		}
		time.Sleep(20 * time.Millisecond)
	}
	return fmt.Errorf("the model selector never opened; last frame:\n%s", s.screenText())
}

func (s *cliTUIState) waitScreen(needle string, timeout time.Duration) error {
	deadline := time.Now().Add(within(timeout))
	for time.Now().Before(deadline) {
		if strings.Contains(s.screenText(), needle) {
			return nil
		}
		time.Sleep(15 * time.Millisecond)
	}
	return fmt.Errorf("screen never showed %q; last frame:\n%s", needle, s.screenText())
}

func (s *cliTUIState) typeText(text string) {
	for _, r := range text {
		s.app.OnTerminalInput([]byte(string(r)))
		time.Sleep(time.Millisecond)
	}
}

func (s *cliTUIState) press(seq string) {
	s.app.OnTerminalInput([]byte(seq))
}

func (s *cliTUIState) waitTurnEnd(timeout time.Duration) error {
	timeout = within(timeout)
	select {
	case <-s.turnEnds:
		return nil
	case <-time.After(timeout):
		return fmt.Errorf("stub turn did not end in %s", timeout)
	}
}

// --- step implementations ---

func (s *cliTUIState) aConsoleAppOverStubRunner() error { return s.buildApp() }

func (s *cliTUIState) theConsoleAppStarts() error { return s.startApp("") }

func (s *cliTUIState) screenShowsVersionHeader() error { return s.waitScreen("coddy v", 2*time.Second) }

func (s *cliTUIState) screenShowsEditorBorders() error {
	text := s.screenText()
	if strings.Count(text, "────") < 2 {
		return fmt.Errorf("expected two horizontal borders, frame:\n%s", text)
	}
	return nil
}

func (s *cliTUIState) footerNamesDefaultModel() error {
	return s.waitScreen("(stub) model-one", 2*time.Second)
}

func (s *cliTUIState) operatorSubmitsPrompt(text string) error {
	s.typeText(text)
	s.press("\r")
	return s.waitScreen(text, 2*time.Second)
}

// stubTurnReach bounds the wait for the first frame a stub directive draws.
// The deadline is generous: the first turn of a console that has just started
// can take seconds to reach the stub on a loaded Windows runner, and a wait
// that succeeds returns as soon as the frame is drawn.
const stubTurnReach = 15 * time.Second

// stepFloor is the shortest a step waits for the console. A wait that
// succeeds returns as soon as its frame or signal is there, so the floor
// costs a passing run nothing; it keeps a loaded runner, where a frame can
// trail the turn by seconds (the Windows job of CI), from failing a step
// whose own bound was written for a fast machine. A bound the scenario itself
// asserts ("stops within two seconds") does not go through it.
const stepFloor = stubTurnReach

// within is how long a step waits: the bound it names, never less than stepFloor.
func within(bound time.Duration) time.Duration { return max(bound, stepFloor) }

func (s *cliTUIState) stubStreamsText(text string) error {
	s.directives <- stubDirective{kind: "stream", text: text}
	s.directives <- stubDirective{kind: "end"}
	if s.printDone != nil {
		// One-shot print mode has no screen; the output buffer is asserted
		// by the dedicated step.
		return s.waitTurnEnd(stubTurnReach)
	}
	if err := s.waitScreen(text, stubTurnReach); err != nil {
		return err
	}
	return s.waitTurnEnd(5 * time.Second)
}

// screenShowsQueuedMessage asserts the queue widget above the input is showing
// that follow-up, under the header naming how many are waiting.
func (s *cliTUIState) screenShowsQueuedMessage(text string) error {
	if err := s.waitScreen("queued messages", 2*time.Second); err != nil {
		return err
	}
	return s.waitScreen(text, 2*time.Second)
}

func (s *cliTUIState) operatorTabsPrompt(text string) error {
	s.typeText(text)
	s.press("\t")
	return nil
}

func (s *cliTUIState) screenShowsQueueMode(mode, text string) error {
	return s.waitScreen("["+mode+"] "+text, 2*time.Second)
}

// appStartsWithNoQueueMode starts a console whose config names no Enter
// preference, with a config file the answer can be saved into.
func (s *cliTUIState) appStartsWithNoQueueMode() error {
	if err := s.buildApp(); err != nil {
		return err
	}
	s.cfg.Paths.ConfigPath = filepath.Join(s.home, "config.yaml")
	if err := os.WriteFile(s.cfg.Paths.ConfigPath, []byte("agent:\n  model: stub/model-one\n"), 0o600); err != nil {
		return err
	}
	s.cfg.Agent.QueueMode = ""
	s.app.queuePreference = ""
	return s.startApp("")
}

func (s *cliTUIState) screenAsksForQueueMode() error {
	return s.waitScreen("Choose the default queue mode once", 2*time.Second)
}

// savedQueueModeIs reads the answer back from the config file on disk.
func (s *cliTUIState) savedQueueModeIs(mode string) error {
	deadline := time.Now().Add(within(2 * time.Second))
	var raw []byte
	for time.Now().Before(deadline) {
		raw, _ = os.ReadFile(s.cfg.Paths.ConfigPath)
		if strings.Contains(string(raw), "queue_mode: "+mode) {
			return nil
		}
		time.Sleep(15 * time.Millisecond)
	}
	return fmt.Errorf("config.yaml does not save queue_mode %q:\n%s", mode, raw)
}

// screenShowsNothingQueued asserts the widget is gone once the turn is over.
func (s *cliTUIState) screenShowsNothingQueued() error {
	deadline := time.Now().Add(within(2 * time.Second))
	for time.Now().Before(deadline) {
		if !strings.Contains(s.screenText(), "queued messages") {
			return nil
		}
		time.Sleep(15 * time.Millisecond)
	}
	return fmt.Errorf("the queue is still on screen; last frame:\n%s", s.screenText())
}

func (s *cliTUIState) transcriptShowsUserBlock(text string) error {
	return s.waitScreen(text, 2*time.Second)
}

func (s *cliTUIState) transcriptShowsAssistantText(text string) error {
	return s.waitScreen(text, 2*time.Second)
}

func (s *cliTUIState) footerShowsTokenUsage() error {
	// The stub runner emits no token updates; accumulated counters render only
	// when non-zero, so push one through the sender and expect the arrows.
	_ = s.app.Sender().SendSessionUpdate(s.app.sessionID, acp.TokenUsageUpdate{
		SessionUpdate: "token_usage", InputTokens: 1200, OutputTokens: 40, TotalTokens: 1240,
	})
	return s.waitScreen("↑1.2k", 2*time.Second)
}

// agentReportsTurnTokens is what the agent loop publishes while a call streams and
// after it: the turn's own numbers, which lead the status line.
func (s *cliTUIState) agentReportsTurnTokens(tokens int) error {
	// The agent reports from inside its loop, after the turn announced itself
	// (the preparing frame of beginTurn): a frame sent before the turn reached
	// the runner could be overtaken by that one.
	deadline := time.Now().Add(within(2 * time.Second))
	for {
		s.mu.Lock()
		entered := len(s.prompts) > 0
		s.mu.Unlock()
		if entered {
			break
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("the turn never reached the agent runner")
		}
		time.Sleep(10 * time.Millisecond)
	}
	return s.app.Sender().SendSessionUpdate(s.app.sessionID, acp.TurnProgressUpdate{
		SessionUpdate: acp.UpdateTypeTurnProgress,
		StartedAt:     time.Now().UTC().Format(time.RFC3339Nano),
		OutputTokens:  tokens,
		Estimated:     true,
	})
}

// statusLineLeadsWithTurnClock waits for "<clock> · <phrase>". The clock is matched,
// not spelled out: a slow runner may draw its first frame a second into the turn.
func (s *cliTUIState) statusLineLeadsWithTurnClock(phrase string) error {
	pattern := regexp.MustCompile(`\d+s · ` + regexp.QuoteMeta(phrase))
	deadline := time.Now().Add(within(3 * time.Second))
	for time.Now().Before(deadline) {
		if pattern.MatchString(s.screenText()) {
			return nil
		}
		time.Sleep(15 * time.Millisecond)
	}
	return fmt.Errorf("no turn clock before %q; last frame:\n%s", phrase, s.screenText())
}

func (s *cliTUIState) statusLineShowsNoTokenCount() error {
	if text := s.screenText(); strings.Contains(text, " tokens") || strings.Contains(text, " token ·") {
		return fmt.Errorf("the status line names tokens before the model produced any:\n%s", text)
	}
	return nil
}

func (s *cliTUIState) stubStartsToolCall(tool, argKey, argVal string) error {
	s.directives <- stubDirective{kind: "tool_start", tool: tool, argsKey: argKey, argsVal: argVal}
	return s.waitScreen(tool, stubTurnReach)
}

// stubOpensToolCall announces a call and leaves it in the preparing phase:
// no arguments complete yet, so nothing executes.
func (s *cliTUIState) stubOpensToolCall(tool string) error {
	s.directives <- stubDirective{kind: "tool_open", tool: tool}
	return s.waitScreen(tool, stubTurnReach)
}

// stubStreamsInputPreview feeds one frame of the human-readable streaming
// arguments into the open call.
func (s *cliTUIState) stubStreamsInputPreview(preview string) error {
	s.directives <- stubDirective{kind: "tool_input", preview: preview}
	return s.waitScreen(preview, stubTurnReach)
}

// stubRunsOpenToolCall completes the arguments of the open call, which moves
// it from preparing to executing.
func (s *cliTUIState) stubRunsOpenToolCall(command string) error {
	args, err := json.Marshal(map[string]interface{}{"command": command})
	if err != nil {
		return err
	}
	s.directives <- stubDirective{kind: "tool_run", argsJSON: string(args)}
	return s.waitScreen(command, stubTurnReach)
}

// stubStartsSpawnAgent starts a delegation with the three arguments the box
// reads: which subagent, what it is called, and the prompt the child gets.
func (s *cliTUIState) stubStartsSpawnAgent(agent, description, prompt string) error {
	args, err := json.Marshal(map[string]interface{}{
		"agent": agent, "description": description, "prompt": prompt,
	})
	if err != nil {
		return err
	}
	s.directives <- stubDirective{kind: "tool_start", tool: "spawn_agent", argsJSON: string(args)}
	return s.waitScreen("spawn_agent "+agent, stubTurnReach)
}

func (s *cliTUIState) stubResumesSpawnAgent(agent, id string) error {
	args, err := json.Marshal(map[string]interface{}{"agent": agent, "resume": id})
	if err != nil {
		return err
	}
	s.directives <- stubDirective{kind: "tool_start", tool: "spawn_agent", argsJSON: string(args)}
	return s.waitScreen("spawn_agent "+agent, stubTurnReach)
}

func (s *cliTUIState) transcriptShowsPendingToolBox(tool string) error {
	return s.waitScreen(tool, 2*time.Second)
}

// toolBoxShows waits for any text the box renders from the call arguments.
func (s *cliTUIState) toolBoxShows(text string) error {
	return s.waitScreen(text, 2*time.Second)
}

func (s *cliTUIState) stubToolCompletesWithLines(count int) error {
	var lines []string
	for i := 1; i <= count; i++ {
		lines = append(lines, fmt.Sprintf("preview line %d", i))
	}
	s.directives <- stubDirective{kind: "tool_done", preview: strings.Join(lines, "\n")}
	s.directives <- stubDirective{kind: "end"}
	if err := s.waitScreen("preview line 1", 3*time.Second); err != nil {
		return err
	}
	return s.waitTurnEnd(2 * time.Second)
}

// statusLineShows waits for the spinner's status message. The phrase is composed only by
// the status line - the tool box above it reads "read README.md" - so "Reading a file"
// can come from nowhere else. The line names no target at all: the exact string is
// pinned by TestLiveStatusText.
func (s *cliTUIState) statusLineShows(text string) error {
	return s.waitScreen(text, 3*time.Second)
}

// stubToolCompletesWithoutEndingTurn finishes the call but leaves the turn running, which
// is the state where the status line has to fall back to waiting on the model.
func (s *cliTUIState) stubToolCompletesWithoutEndingTurn() error {
	s.directives <- stubDirective{kind: "tool_done", preview: "done"}
	return s.waitScreen("done", 3*time.Second)
}

func (s *cliTUIState) toolBoxShowsPreview(preview string) error {
	return s.waitScreen(preview, 2*time.Second)
}

func (s *cliTUIState) toolBoxShowsExpandHint() error {
	// The 14-line preview exceeds the 10-line collapse cap, so the box must
	// advertise expansion.
	return s.waitScreen("ctrl+o to expand", 2*time.Second)
}

func (s *cliTUIState) permissionModeIs(mode string) error {
	if s.app == nil {
		if err := s.buildApp(); err != nil {
			return err
		}
	}
	s.cfg.Tools.PermissionMode = mode
	return nil
}

func (s *cliTUIState) stubRequestsPermission(tool string) error {
	s.directives <- stubDirective{kind: "permission", tool: tool}
	return s.waitScreen("Permission required", stubTurnReach)
}

func (s *cliTUIState) screenShowsPermissionModalWithAllow() error {
	return s.waitScreen("Allow", 2*time.Second)
}

func (s *cliTUIState) operatorConfirmsPermissionOption() error {
	s.press("\r")
	deadline := time.Now().Add(within(2 * time.Second))
	for time.Now().Before(deadline) {
		s.mu.Lock()
		got := s.permOutcome
		s.mu.Unlock()
		if got != "" {
			s.directives <- stubDirective{kind: "end"}
			return s.waitTurnEnd(2 * time.Second)
		}
		time.Sleep(10 * time.Millisecond)
	}
	return fmt.Errorf("permission result never arrived")
}

// operatorAllowsPermissionKeepingTurn confirms the highlighted option but leaves the
// turn running, which is the state where the status line has to name the gated tool
// again rather than claim the model is being waited on.
func (s *cliTUIState) operatorAllowsPermissionKeepingTurn() error {
	s.press("\r")
	deadline := time.Now().Add(within(2 * time.Second))
	for time.Now().Before(deadline) {
		s.mu.Lock()
		got := s.permOutcome
		s.mu.Unlock()
		if got != "" {
			return nil
		}
		time.Sleep(10 * time.Millisecond)
	}
	return fmt.Errorf("permission result never arrived")
}

// backgroundSubagentAsks raises a prompt the way the relay does once the turn
// that spawned the subagent is over: straight to the console's broker, under the
// child's own session, with the subagent named in the title.
func (s *cliTUIState) backgroundSubagentAsks(name, command string) error {
	answers := make(chan *acp.PermissionResult, 1)
	s.mu.Lock()
	s.detachedAnswers = answers
	s.mu.Unlock()
	req := agent.DetachedPermissionRequest{
		ParentSessionID: s.app.sessionID,
		ChildSessionID:  "sess_bdd_writer",
		TaskID:          "bg_1",
		AgentName:       name,
		Params: acp.PermissionRequestParams{
			SessionID: "sess_bdd_writer",
			ToolCall: acp.PermissionToolCall{
				ToolCallID: "call_detached",
				Title:      "[subagent " + name + "] Run: " + command,
				Status:     "pending",
			},
			Options: []acp.PermissionOption{
				{OptionID: "allow", Name: "Allow", Kind: "allow_once"},
				{OptionID: "reject", Name: "Reject", Kind: "reject_once"},
			},
			EffectivePermissionMode: config.PermModeAsk,
		},
	}
	go func() {
		res, err := s.app.RequestDetachedPermission(s.runCtx, req)
		if err != nil {
			res = nil
		}
		answers <- res
	}()
	return nil
}

func (s *cliTUIState) screenShowsModalNamingSubagent(name string) error {
	if err := s.waitScreen("Permission required", 3*time.Second); err != nil {
		return err
	}
	return s.waitScreen("[subagent "+name+"]", 3*time.Second)
}

func (s *cliTUIState) operatorAnswersSubagentPermission() error {
	s.press("\r")
	return nil
}

func (s *cliTUIState) backgroundSubagentAnswered(name, option string) error {
	s.mu.Lock()
	answers := s.detachedAnswers
	s.mu.Unlock()
	if answers == nil {
		return fmt.Errorf("the subagent %q never asked", name)
	}
	select {
	case res := <-answers:
		if res == nil || res.OptionID != option {
			return fmt.Errorf("the subagent %q was answered %+v, want %q", name, res, option)
		}
		return nil
	case <-time.After(within(3 * time.Second)):
		return fmt.Errorf("the subagent %q was never answered; last frame:\n%s", name, s.screenText())
	}
}

func (s *cliTUIState) stubObservesPermissionOutcome(outcome, option string) error {
	s.mu.Lock()
	gotOutcome, gotOption := s.permOutcome, s.permOption
	s.mu.Unlock()
	if gotOutcome != outcome || gotOption != option {
		return fmt.Errorf("permission observed %q/%q, want %q/%q", gotOutcome, gotOption, outcome, option)
	}
	return nil
}

// stubBlockTakeTimeout bounds the wait for a turn to take the block directive.
// The take reaches the test only after the turn reaches the stub, so the bound
// is the one stubTurnReach gives every other step: on the Windows runner a
// turn trails the keys that started it by seconds, and 5s failed there under
// load. A unit test shortens it to keep the negative case fast.
var stubBlockTakeTimeout = stubTurnReach

// stubBlocksUntilCancelled parks the running turn inside the stub until
// something cancels it.
//
// It returns only once that turn has actually taken the directive. The
// directives channel is shared by every turn, so a step that returned on a
// timer left the directive queued whenever the machine was busy: the next turn
// popped it and waited on a channel nobody would close, and the console sat on
// "Waiting for the model" with the rest of the script stranded behind it.
func (s *cliTUIState) stubBlocksUntilCancelled() error {
	taken := make(chan struct{})
	s.directives <- stubDirective{kind: "block", blockCh: make(chan struct{}), taken: taken}
	select {
	case <-taken:
		return nil
	case <-time.After(stubBlockTakeTimeout):
		return fmt.Errorf("no turn took the block directive within %s", stubBlockTakeTimeout)
	}
}

func (s *cliTUIState) operatorPressesEscape() error {
	s.press("\x1b")
	return nil
}

func (s *cliTUIState) stubObservesCancellation() error {
	if err := s.waitTurnEnd(3 * time.Second); err != nil {
		return err
	}
	s.mu.Lock()
	saw := s.sawCancel
	s.mu.Unlock()
	if !saw {
		return fmt.Errorf("stub turn was not cancelled")
	}
	return nil
}

func (s *cliTUIState) transcriptShowsInterruptNotice() error {
	return s.waitScreen("Interrupted", 2*time.Second)
}

func (s *cliTUIState) operatorSwitchesToSecondModel() error {
	s.typeText("/model stub/model-two")
	s.press("\r")
	return nil
}

func (s *cliTUIState) footerNamesSecondModel() error {
	return s.waitScreen("(stub) model-two", 3*time.Second)
}

func (s *cliTUIState) sessionStateRecordsSecondModel() error {
	st := s.app.mgr.SessionByID(s.app.sessionID)
	if st == nil {
		return fmt.Errorf("no live session")
	}
	if got := st.EffectiveModelID(s.cfg); got != "stub/model-two" {
		return fmt.Errorf("session model = %q", got)
	}
	return nil
}

func (s *cliTUIState) operatorSelectsLowReasoningThroughSelector() error {
	if err := s.operatorSubmitsCommand("/reasoning"); err != nil {
		return err
	}
	if err := s.waitScreen("Select reasoning", 3*time.Second); err != nil {
		return err
	}
	// The configured default is medium; low is the immediately preceding level.
	s.press("\x1b[A")
	s.press("\r")
	return nil
}

func (s *cliTUIState) footerNamesReasoning(level string) error {
	return s.waitScreen(" • "+level, 3*time.Second)
}

func (s *cliTUIState) sessionStateRecordsReasoning(level string) error {
	st := s.app.mgr.SessionByID(s.app.sessionID)
	if st == nil {
		return fmt.Errorf("no live session")
	}
	if got := st.GetSelectedReasoning(); got != level {
		return fmt.Errorf("session reasoning = %q, want %q", got, level)
	}
	return nil
}

func (s *cliTUIState) previousSessionWith(prompt, reply string) error {
	if err := s.buildApp(); err != nil {
		return err
	}
	ctx := context.Background()
	res, err := s.app.mgr.HandleSessionNew(ctx, acp.SessionNewParams{CWD: s.cwd})
	if err != nil {
		return err
	}
	s.prevSessionID = res.SessionID
	go func() {
		s.directives <- stubDirective{kind: "stream", text: reply}
		s.directives <- stubDirective{kind: "end"}
	}()
	if _, err := s.app.mgr.HandleSessionPromptWithSender(ctx, acp.SessionPromptParams{
		SessionID: res.SessionID,
		Prompt:    []acp.ContentBlock{{Type: "text", Text: prompt}},
	}, s.app.Sender(), nil); err != nil {
		return err
	}
	<-s.turnEnds
	s.app.mgr.ForgetLiveSession(res.SessionID)
	// A fresh app reopens the same store, like a process restart.
	s.app.requestQuit(nil)
	s.app = nil
	log := slog.New(slog.DiscardHandler)
	term := &bddTerminal{cols: 100, rows: 35}
	s.term = term
	late := &lateBoundSender{}
	mgr := session.NewManager(s.cfg, late, s.stubRunner, log, s.cwd, s.store)
	app := newApp(s.cfg, mgr, log, term, "dark", true)
	late.inner = app.Sender()
	s.app = app
	return nil
}

func (s *cliTUIState) appStartsPinnedToThatSession() error {
	return s.startApp(s.prevSessionID)
}

func (s *cliTUIState) replayedPromptRendersAsUserBlock(prompt string) error {
	if err := s.waitScreen(prompt, 3*time.Second); err != nil {
		return err
	}
	// The user block renders inside the userMessageBg box; assert the raw
	// frame carries the background SGR right before the prompt text.
	for _, line := range s.app.screen.Snapshot() {
		if strings.Contains(tui.StripTerminalSequences(line), prompt) {
			if strings.Contains(line, "48;2;45;45;45") || strings.Contains(line, "48;5;") {
				return nil
			}
		}
	}
	return fmt.Errorf("prompt %q did not render with the user background", prompt)
}

func (s *cliTUIState) stubAsksQuestion(title string) error {
	s.directives <- stubDirective{kind: "question", qParams: &acp.QuestionRequestParams{
		SessionID: s.app.sessionID,
		RequestID: "q1",
		Questions: []acp.QuestionPrompt{{
			Question: title,
			Options:  []acp.QuestionOption{{Label: "Option A"}, {Label: "Option B"}},
			Custom:   true,
		}},
	}}
	return s.waitScreen(title, stubTurnReach)
}

func (s *cliTUIState) operatorChoosesCustomAndTypes(answer string) error {
	// Navigate to the third row (Custom answer...) and confirm.
	s.press("\x1b[B")
	s.press("\x1b[B")
	s.press("\r")
	if err := s.waitScreen("Type your answer", 2*time.Second); err != nil {
		return err
	}
	s.typeText(answer)
	s.press("\r")
	deadline := time.Now().Add(within(2 * time.Second))
	for time.Now().Before(deadline) {
		s.mu.Lock()
		n := len(s.questionAns)
		s.mu.Unlock()
		if n > 0 {
			s.directives <- stubDirective{kind: "end"}
			return s.waitTurnEnd(2 * time.Second)
		}
		time.Sleep(10 * time.Millisecond)
	}
	return fmt.Errorf("question answer never arrived")
}

// The option texts of a real question are sentences, not menu entries: the
// label of the recommendation and the explanation under it both have to stay
// readable at 100 columns.
const (
	bddLongOptionLabel = "Relay and node both on nas02 (recommended)"
	bddLongOptionDesc  = "A self-contained pair on nas02 itself: the relay listens on a port and the node dials it, " +
		"so the swarm survives the laptop going away."
)

func (s *cliTUIState) stubAsksQuestionWithLongDescriptions() error {
	s.directives <- stubDirective{kind: "question", qParams: &acp.QuestionRequestParams{
		SessionID: s.app.sessionID,
		RequestID: "q2",
		Questions: []acp.QuestionPrompt{{
			Header:   "Swarm topology",
			Question: "Where should the relay live?",
			Options: []acp.QuestionOption{
				{Label: bddLongOptionLabel, Description: bddLongOptionDesc},
				{Label: "Relay on the laptop, node only on nas02", Description: "The swarm is visible from the laptop only."},
			},
		}},
	}}
	return s.waitScreen("Where should the relay live?", stubTurnReach)
}

func (s *cliTUIState) questionModalShowsWholeFirstLabel() error {
	return s.waitScreen(bddLongOptionLabel, 2*time.Second)
}

// The description sits under the list, wrapped: its tail is on a row of its
// own instead of being cut off at the end of the option row.
func (s *cliTUIState) questionModalWrapsSelectedDescription() error {
	if err := s.waitScreen("A self-contained pair on nas02 itself", 2*time.Second); err != nil {
		return err
	}
	return s.waitScreen("swarm survives the laptop going away.", 2*time.Second)
}

func (s *cliTUIState) operatorChoosesHighlightedOption() error {
	s.press("\r")
	deadline := time.Now().Add(within(2 * time.Second))
	for time.Now().Before(deadline) {
		s.mu.Lock()
		n := len(s.questionAns)
		s.mu.Unlock()
		if n > 0 {
			s.directives <- stubDirective{kind: "end"}
			return s.waitTurnEnd(2 * time.Second)
		}
		time.Sleep(10 * time.Millisecond)
	}
	return fmt.Errorf("question answer never arrived")
}

func (s *cliTUIState) transcriptShowsQuestionAnswered(question, answer string) error {
	if err := s.waitScreen(question, 3*time.Second); err != nil {
		return err
	}
	return s.waitScreen("\u2192 "+answer, 3*time.Second)
}

func (s *cliTUIState) stubObservesQuestionAnswer(answer string) error {
	s.mu.Lock()
	ans := s.questionAns
	s.mu.Unlock()
	if len(ans) == 0 || len(ans[0]) == 0 || ans[0][0] != answer {
		return fmt.Errorf("question answers = %v, want %q", ans, answer)
	}
	return nil
}

func (s *cliTUIState) stubFailsWith(errText string) error {
	s.directives <- stubDirective{kind: "fail", err: fmt.Errorf("%s", errText)}
	return s.waitTurnEnd(3 * time.Second)
}

func (s *cliTUIState) transcriptShowsErrorNotice(errText string) error {
	return s.waitScreen(errText, 2*time.Second)
}

func (s *cliTUIState) editorAcceptsNewInput() error {
	s.typeText("still alive")
	return s.waitScreen("still alive", 2*time.Second)
}

func (s *cliTUIState) operatorStartsNewSession() error {
	// Read the current session on the UI loop before submitting /new.
	if err := s.onLoop(3*time.Second, func() { s.prevSessionID = s.app.sessionID }); err != nil {
		return err
	}
	s.typeText("/new")
	s.press("\r")
	// The status line confirms adoption; reading the frame snapshot is
	// mutex-guarded, so no direct app-field polling is needed.
	return s.waitScreen("Started new session", 3*time.Second)
}

func (s *cliTUIState) operatorResumesPreviousSession() error {
	if err := s.onLoop(3*time.Second, func() { s.app.resumeInto(s.prevSessionID) }); err != nil {
		return err
	}
	deadline := time.Now().Add(within(3 * time.Second))
	for time.Now().Before(deadline) {
		var resumed bool
		if err := s.onLoop(time.Second, func() {
			resumed = !s.app.switching && s.app.sessionID == s.prevSessionID
		}); err != nil {
			return err
		}
		// Wait for a frame from the resumed transcript, so the next step
		// cannot mistake the new session's MCP warning for a restored one.
		if resumed && !strings.Contains(s.screenText(), "Started new session") {
			return nil
		}
		time.Sleep(15 * time.Millisecond)
	}
	return fmt.Errorf("the previous session was not resumed")
}

func (s *cliTUIState) cancelledTurnEmitsLateChunk(text string) error {
	// The old (cancelled) turn posts with its original session id.
	_ = s.app.Sender().SendSessionUpdate(s.prevSessionID, acp.MessageChunkUpdate{
		SessionUpdate: "agent_message_chunk",
		Content:       acp.ContentBlock{Type: "text", Text: text},
	})
	time.Sleep(150 * time.Millisecond)
	return nil
}

func (s *cliTUIState) transcriptDoesNotShow(text string) error {
	if strings.Contains(s.screenText(), text) {
		return fmt.Errorf("stale text %q leaked into the transcript", text)
	}
	return nil
}

// --- local shell (`!!`) steps ---

func (s *cliTUIState) operatorRunsLocalCommand(command string) error {
	s.typeText(localShellPrefix + command)
	s.press("\r")
	return s.waitScreen("$ "+command, 5*time.Second)
}

func (s *cliTUIState) transcriptShowsLocalShellBlock(command string) error {
	return s.waitScreen("$ "+command, 3*time.Second)
}

// localShellBlockShowsOutput matches a whole row, not a substring of the
// frame: the block title repeats the command, so `echo hidden` would "find"
// its own output even with rendering completely broken.
func (s *cliTUIState) localShellBlockShowsOutput(text string) error {
	deadline := time.Now().Add(within(5 * time.Second))
	for time.Now().Before(deadline) {
		for _, line := range s.app.screen.Snapshot() {
			if strings.TrimSpace(tui.StripTerminalSequences(line)) == text {
				return s.localShellCommandFinished(deadline)
			}
		}
		time.Sleep(15 * time.Millisecond)
	}
	return fmt.Errorf("no row held the command output %q; last frame:\n%s", text, s.screenText())
}

// localShellCommandFinished waits for the block's "running" row to go. The
// output reaches the screen one poll before the exit does, and until the
// localShellDone update lands the console still refuses a prompt with "A local
// command is running" - which is how the next step of the `!!` scenario used
// to fail on a slow runner. A clean exit paints no status row at all, so the
// running label vanishing is the signal.
func (s *cliTUIState) localShellCommandFinished(deadline time.Time) error {
	const running = "running (escape to stop)"
	for {
		seen := false
		for _, line := range s.app.screen.Snapshot() {
			plain := tui.StripTerminalSequences(line)
			if strings.Contains(plain, running) && !strings.Contains(plain, "A local command is running") {
				seen = true
				break
			}
		}
		if !seen {
			return nil
		}
		if !time.Now().Before(deadline) {
			return fmt.Errorf("the local command still shows %q; last frame:\n%s", running, s.screenText())
		}
		time.Sleep(15 * time.Millisecond)
	}
}

// noAgentTurnReceived proves the private half of the feature: no prompt the
// stub runner ever saw carries the command or its output.
func (s *cliTUIState) noAgentTurnReceived(text string) error {
	s.mu.Lock()
	prompts := append([]string(nil), s.prompts...)
	s.mu.Unlock()
	if len(prompts) == 0 {
		return fmt.Errorf("no agent turn ran, so the assertion proves nothing")
	}
	for _, p := range prompts {
		if strings.Contains(p, text) {
			return fmt.Errorf("agent prompt %q carried %q", p, text)
		}
	}
	return nil
}

// persistedSessionCarriesNoTrace checks the live message list and every file
// of the session bundle: a hidden command must not reach either. The walk
// starts only once the turn worker has returned: after the runner ends it
// still rewrites session.json (activity bookkeeping) through a temp file, and
// a walk that lists that temp file loses it to the rename before the read
// ("The system cannot find the file specified" on Windows CI).
func (s *cliTUIState) persistedSessionCarriesNoTrace(text string) error {
	if err := s.waitWorkersIdle(5 * time.Second); err != nil {
		return err
	}
	if st := s.app.mgr.SessionByID(s.app.sessionID); st != nil {
		for _, msg := range st.GetMessages() {
			if strings.Contains(msg.Content, text) {
				return fmt.Errorf("session message %q carried %q", msg.Content, text)
			}
		}
	}
	dir := s.store.SessionPath(s.app.sessionID)
	return filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		body, readErr := os.ReadFile(path)
		if readErr != nil {
			return readErr
		}
		if strings.Contains(string(body), text) {
			return fmt.Errorf("session file %s carried %q", path, text)
		}
		return nil
	})
}

// waitWorkersIdle blocks until every app worker (the turn, the `!!` poller)
// has returned, so nothing writes into the session bundle while a step reads
// it. Unlike App.JoinWorkers it reports a timeout instead of moving on. The
// wait holds the UI loop: the loop is what starts workers (the task list read
// among them), and a WaitGroup must not see an Add from zero during a Wait.
func (s *cliTUIState) waitWorkersIdle(timeout time.Duration) error {
	timeout = within(timeout)
	idle := false
	err := s.onLoop(timeout, func() {
		done := make(chan struct{})
		go func() {
			s.app.workers.Wait()
			close(done)
		}()
		select {
		case <-done:
			idle = true
		case <-time.After(timeout):
		}
	})
	if err != nil {
		return err
	}
	if !idle {
		return fmt.Errorf("app workers still busy after %s", timeout)
	}
	return nil
}

func (s *cliTUIState) operatorTypesWithoutSending(text string) error {
	s.typeText(text)
	return s.waitScreen(text, 2*time.Second)
}

// editorBordersUseLocalShellColor asserts the border rule carries the
// bashMode role, which is what tells the operator enter runs a command.
func (s *cliTUIState) editorBordersUseLocalShellColor() error {
	want := s.app.theme.Fg(roleBashMode, "─")
	deadline := time.Now().Add(within(2 * time.Second))
	for time.Now().Before(deadline) {
		for _, line := range s.app.screen.Snapshot() {
			if strings.Contains(line, want) {
				return nil
			}
		}
		time.Sleep(15 * time.Millisecond)
	}
	return fmt.Errorf("no editor border used the bashMode color; frame:\n%s", s.screenText())
}

// --- "@" mentions in the editor ---

func (s *cliTUIState) withOutside(text string) string {
	return strings.ReplaceAll(text, "<outside folder>", filepath.ToSlash(s.outside))
}

func (s *cliTUIState) folderOutsideHolding(name string) error {
	dir, err := os.MkdirTemp("", "coddy-cli-bdd-outside-*")
	if err != nil {
		return err
	}
	if real, err := filepath.EvalSymlinks(dir); err == nil {
		dir = real
	}
	s.outside = dir
	return os.WriteFile(filepath.Join(dir, name), []byte("x\n"), 0o644)
}

func (s *cliTUIState) workspaceHoldsManyFiles(n int, deep string) error {
	for i := 0; i < n; i++ {
		p := filepath.Join(s.cwd, "pkg", fmt.Sprintf("file%03d.go", i))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			return err
		}
	}
	p := filepath.Join(s.cwd, filepath.FromSlash(deep))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	return os.WriteFile(p, []byte("x"), 0o644)
}

func (s *cliTUIState) fileAppearsInWorkspace(name string) error {
	return os.WriteFile(filepath.Join(s.cwd, filepath.FromSlash(name)), []byte("x"), 0o644)
}

// operatorTypesMention types a mention into the editor and waits for the
// "@" list to open.
func (s *cliTUIState) operatorTypesMention(text string) error {
	s.typeText(s.withOutside(text))
	deadline := time.Now().Add(within(2 * time.Second))
	for time.Now().Before(deadline) {
		open := false
		if err := s.onLoop(2*time.Second, func() { open = s.app.editor.AutocompleteOpen() }); err != nil {
			return err
		}
		if open {
			return nil
		}
		time.Sleep(15 * time.Millisecond)
	}
	return fmt.Errorf("the @ list never opened; frame:\n%s", s.screenText())
}

func (s *cliTUIState) mentionListOffers(label string) error {
	return s.waitScreen(s.withOutside(label), 3*time.Second)
}

func (s *cliTUIState) operatorTakesHighlightedMention() error {
	s.press("\t")
	return nil
}

func (s *cliTUIState) editorHolds(text string) error {
	want := s.withOutside(text)
	got := ""
	deadline := time.Now().Add(within(2 * time.Second))
	for time.Now().Before(deadline) {
		if err := s.onLoop(2*time.Second, func() { got = s.app.editor.Text() }); err != nil {
			return err
		}
		if got == want {
			return nil
		}
		time.Sleep(15 * time.Millisecond)
	}
	return fmt.Errorf("editor holds %q, want %q", got, want)
}

// --- built-in documentation (F1, /docs) ---

func (s *cliTUIState) operatorPressesF1() error {
	s.press("\x1bOP")
	return nil
}

func (s *cliTUIState) helpLists(text string) error {
	return s.waitScreen(text, 3*time.Second)
}

func (s *cliTUIState) operatorTypesIntoHelp(text string) error {
	s.typeText(text)
	return s.waitScreen("› "+text, 2*time.Second)
}

func (s *cliTUIState) operatorOpensHelpEntry() error {
	s.press("\r")
	return nil
}

func (s *cliTUIState) helpShowsPageAtSection(page, section string) error {
	if err := s.waitScreen("Coddy docs › "+page, 3*time.Second); err != nil {
		return err
	}
	// The section's heading is on screen: the view scrolled to it.
	return s.waitScreen(section, 2*time.Second)
}

func (s *cliTUIState) operatorTurnsToNextHelpPage() error {
	s.typeText("n")
	return nil
}

func (s *cliTUIState) helpShowsPageAfter(page string) error {
	lib, err := docs.Default()
	if err != nil {
		return err
	}
	for i, p := range lib.Pages() {
		if p.Title == page && i+1 < len(lib.Pages()) {
			return s.waitScreen("Coddy docs › "+lib.Pages()[i+1].Title, 3*time.Second)
		}
	}
	return fmt.Errorf("no page titled %q, or it is the last", page)
}

func initializeCLITUIScenario(sc *godog.ScenarioContext, t testing.TB) {
	s := &cliTUIState{t: t}
	sc.Before(func(ctx context.Context, _ *godog.Scenario) (context.Context, error) {
		s.reset()
		return ctx, nil
	})
	sc.After(func(ctx context.Context, _ *godog.Scenario, _ error) (context.Context, error) {
		s.shutdown()
		return ctx, nil
	})

	sc.Step(`^a coddy console app over a stub agent runner$`, s.aConsoleAppOverStubRunner)
	registerCLILoginSteps(sc, s)
	sc.Step(`^the workspace holds a nested AGENTS\.md in a folder no tool has entered$`, s.workspaceHoldsUntouchedNestedAgents)
	sc.Step(`^rules discovery is switched on for that app$`, s.rulesDiscoveryOn)
	sc.Step(`^the session catalog holds no nested AGENTS\.md$`, s.catalogHoldsNoNestedAgents)
	sc.Step(`^the console app starts$`, s.theConsoleAppStarts)
	sc.Step(`^the terminal supports OSC 8 hyperlinks$`, s.terminalSupportsOSC8Hyperlinks)
	sc.Step(`^a coddy console app over a stub agent runner with (\d+) configured models$`, s.buildAppWithManyModels)
	sc.Step(`^the terminal is (\d+) rows tall$`, s.terminalIsRowsTall)
	sc.Step(`^the terminal shrinks to (\d+) rows$`, s.terminalShrinksTo)
	sc.Step(`^the operator opens the model selector$`, s.operatorOpensModelSelector)
	sc.Step(`^the terminal shows "([^"]*)"$`, func(needle string) error { return s.waitVisible(needle, 3*time.Second) })
	sc.Step(`^the terminal shows the highlighted row of the selector$`, func() error { return s.waitVisible("→ ", 3*time.Second) })
	sc.Step(`^the console config declares an MCP server "([^"]*)" that answers only when released$`, s.consoleDeclaresGatedMCP)
	sc.Step(`^the MCP server "([^"]*)" is released$`, s.mcpServerReleased)
	sc.Step(`^the console config declares an MCP server "([^"]*)" run as a binary$`, s.consoleDeclaresBinaryMCP)
	sc.Step(`^the console config declares an MCP server "([^"]*)" over streamable http$`, func(name string) error { return s.consoleDeclaresRemoteMCP(name, "http") })
	sc.Step(`^the console config declares an MCP server "([^"]*)" over sse$`, func(name string) error { return s.consoleDeclaresRemoteMCP(name, "sse") })
	sc.Step(`^the stub turn calls the tool of every MCP server$`, s.stubTurnCallsEveryMCPTool)
	sc.Step(`^the skills directory holds (\d+) skills$`, s.skillsDirectoryHolds)
	sc.Step(`^the skill sources name one that accepts connections and never answers$`, s.skillSourcesNameASilentOne)
	sc.Step(`^the skill source was never contacted$`, s.skillSourceNeverContacted)
	sc.Step(`^the session holds the (\d+) skills$`, s.sessionHoldsTheSkills)
	sc.Step(`^the screen shows the answer of every MCP server$`, s.screenShowsEveryMCPAnswer)
	sc.Step(`^the footer shows "([^"]*)"$`, s.footerShows)
	sc.Step(`^the footer no longer shows "([^"]*)"$`, s.footerNoLongerShows)
	sc.Step(`^the stub turn was offered the MCP server "([^"]*)"$`, s.stubTurnWasOfferedMCP)
	sc.Step(`^the stub turn was offered the same MCP servers as the turn before$`, s.stubTurnOfferedSameAsBefore)
	sc.Step(`^the stub turn ends$`, s.stubTurnEnds)
	sc.Step(`^the workspace holds a project mcp\.json with an MCP server "([^"]*)"$`, s.workspaceHoldsProjectMCP)
	sc.Step(`^the project MCP server "([^"]*)" is approved for that workspace$`, s.projectMCPApproved)
	sc.Step(`^the project MCP server "([^"]*)" has not been started$`, s.projectMCPNotStarted)
	sc.Step(`^the project MCP server "([^"]*)" has been started$`, s.projectMCPStarted)
	sc.Step(`^the screen shows "([^"]*)"$`, s.screenShowsText)
	sc.Step(`^the screen does not show "([^"]*)"$`, s.screenDoesNotShow)
	sc.Step(`^the footer does not show "([^"]*)"$`, s.screenDoesNotShow)
	sc.Step(`^the screen shows the coddy version header$`, s.screenShowsVersionHeader)
	sc.Step(`^the screen shows the editor between horizontal borders$`, s.screenShowsEditorBorders)
	sc.Step(`^the footer names the configured default model$`, s.footerNamesDefaultModel)
	sc.Step(`^the operator submits the prompt "([^"]*)"$`, s.operatorSubmitsPrompt)
	sc.Step(`^the stub turn streams the text "([^"]*)"$`, s.stubStreamsText)
	sc.Step(`^the transcript marks "([^"]*)" as a clickable link$`, s.transcriptMarksClickableLink)
	sc.Step(`^the transcript shows a user message block containing "([^"]*)"$`, s.transcriptShowsUserBlock)
	sc.Step(`^the transcript shows the assistant text "([^"]*)"$`, s.transcriptShowsAssistantText)
	sc.Step(`^the footer shows accumulated token usage$`, s.footerShowsTokenUsage)
	sc.Step(`^the stub turn starts a tool call named "([^"]*)" with argument path "([^"]*)"$`, func(tool, path string) error {
		return s.stubStartsToolCall(tool, "path", path)
	})
	sc.Step(`^the stub turn starts a tool call named "([^"]*)" with argument agent "([^"]*)"$`, func(tool, agent string) error {
		return s.stubStartsToolCall(tool, "agent", agent)
	})
	sc.Step(`^the stub turn starts a tool call named "([^"]*)" with argument name "([^"]*)"$`, func(tool, name string) error {
		return s.stubStartsToolCall(tool, "name", name)
	})
	sc.Step(`^the stub turn starts a spawn_agent call for "([^"]*)" described as "([^"]*)" with the prompt "([^"]*)"$`, s.stubStartsSpawnAgent)
	sc.Step(`^the stub turn resumes spawn_agent "([^"]*)" with id "([^"]*)"$`, s.stubResumesSpawnAgent)
	sc.Step(`^the stub turn starts a tool call named "([^"]*)" with argument command "([^"]*)"$`, func(tool, command string) error {
		// A run_command box titles itself "$ <command>", not with the tool name,
		// so readiness is the command string appearing on screen.
		s.directives <- stubDirective{kind: "tool_start", tool: tool, argsKey: "command", argsVal: command}
		return s.waitScreen(command, stubTurnReach)
	})
	sc.Step(`^the stub turn opens a tool call named "([^"]*)"$`, s.stubOpensToolCall)
	sc.Step(`^the stub turn streams input preview "([^"]*)" for the open tool call$`, s.stubStreamsInputPreview)
	sc.Step(`^the stub turn runs the open tool call with argument command "([^"]*)"$`, s.stubRunsOpenToolCall)
	sc.Step(`^the operator allows the pending permission without ending the turn$`, s.operatorAllowsPermissionKeepingTurn)
	sc.Step(`^the transcript shows a pending tool box titled "([^"]*)"$`, s.transcriptShowsPendingToolBox)
	sc.Step(`^the stub tool call completes with a preview of (\d+) lines$`, s.stubToolCompletesWithLines)
	sc.Step(`^the tool box shows the preview "([^"]*)"$`, s.toolBoxShowsPreview)
	sc.Step(`^the tool box shows "([^"]*)"$`, s.toolBoxShows)
	sc.Step(`^the tool box shows the expand hint$`, s.toolBoxShowsExpandHint)
	sc.Step(`^the stub tool call completes without ending the turn$`, s.stubToolCompletesWithoutEndingTurn)
	sc.Step(`^the status line shows "([^"]*)"$`, s.statusLineShows)
	sc.Step(`^the status line leads with the turn clock before "([^"]*)"$`, s.statusLineLeadsWithTurnClock)
	sc.Step(`^the status line shows no token count yet$`, s.statusLineShowsNoTokenCount)
	sc.Step(`^the agent reports (\d+) tokens generated in this turn$`, s.agentReportsTurnTokens)
	sc.Step(`^the session permission mode is "([^"]*)"$`, s.permissionModeIs)
	sc.Step(`^the stub turn requests permission for the tool "([^"]*)"$`, s.stubRequestsPermission)
	sc.Step(`^the screen shows a permission modal with an allow option$`, s.screenShowsPermissionModalWithAllow)
	sc.Step(`^the operator confirms the highlighted permission option$`, s.operatorConfirmsPermissionOption)
	sc.Step(`^the stub turn observes the permission outcome "([^"]*)" with option "([^"]*)"$`, s.stubObservesPermissionOutcome)
	sc.Step(`^the background subagent "([^"]*)" asks for permission to run "([^"]*)"$`, s.backgroundSubagentAsks)
	sc.Step(`^the screen shows a permission modal naming the subagent "([^"]*)"$`, s.screenShowsModalNamingSubagent)
	sc.Step(`^the operator answers the subagent's permission with the highlighted option$`, s.operatorAnswersSubagentPermission)
	sc.Step(`^the background subagent "([^"]*)" is answered "([^"]*)"$`, s.backgroundSubagentAnswered)
	sc.Step(`^the stub turn blocks until cancelled$`, s.stubBlocksUntilCancelled)
	sc.Step(`^the screen shows the queued message "([^"]*)"$`, s.screenShowsQueuedMessage)
	sc.Step(`^the operator queues "([^"]*)" with Tab$`, s.operatorTabsPrompt)
	sc.Step(`^the screen shows "([^"]*)" queued as "([^"]*)"$`, func(text, mode string) error { return s.screenShowsQueueMode(mode, text) })
	sc.Step(`^the console app starts with no queue mode chosen$`, s.appStartsWithNoQueueMode)
	sc.Step(`^the screen asks which mode Enter uses$`, s.screenAsksForQueueMode)
	sc.Step(`^the operator presses "([^"]*)"$`, func(key string) error { s.press(key); return nil })
	sc.Step(`^the saved queue mode is "([^"]*)"$`, s.savedQueueModeIs)
	sc.Step(`^the screen shows nothing queued$`, s.screenShowsNothingQueued)
	sc.Step(`^the operator presses escape$`, s.operatorPressesEscape)
	sc.Step(`^the operator presses F1$`, s.operatorPressesF1)
	sc.Step(`^the help lists the page "([^"]*)"$`, s.helpLists)
	sc.Step(`^the help lists the section "([^"]*)"$`, s.helpLists)
	sc.Step(`^the operator types "([^"]*)" into the help$`, s.operatorTypesIntoHelp)
	sc.Step(`^the operator opens the selected help entry$`, s.operatorOpensHelpEntry)
	sc.Step(`^the help shows the page "([^"]*)" at the section "([^"]*)"$`, s.helpShowsPageAtSection)
	sc.Step(`^the operator turns to the next page of the help$`, s.operatorTurnsToNextHelpPage)
	sc.Step(`^the help shows the page after "([^"]*)"$`, s.helpShowsPageAfter)
	sc.Step(`^the stub turn observes cancellation$`, s.stubObservesCancellation)
	sc.Step(`^the transcript shows an interrupt notice$`, s.transcriptShowsInterruptNotice)
	sc.Step(`^the operator switches the model to the second configured model$`, s.operatorSwitchesToSecondModel)
	sc.Step(`^the footer names the second configured model$`, s.footerNamesSecondModel)
	sc.Step(`^the session state records the second configured model$`, s.sessionStateRecordsSecondModel)
	sc.Step(`^a coddy console app over a stub agent runner with a reasoning-capable model$`, s.buildAppWithReasoning)
	sc.Step(`^the operator selects the low reasoning level through the /reasoning selector$`, s.operatorSelectsLowReasoningThroughSelector)
	sc.Step(`^the footer names the reasoning level "([^"]*)"$`, s.footerNamesReasoning)
	sc.Step(`^the session state records the reasoning level "([^"]*)"$`, s.sessionStateRecordsReasoning)
	sc.Step(`^a previous console session with the prompt "([^"]*)" and the reply "([^"]*)"$`, s.previousSessionWith)
	sc.Step(`^the console app starts pinned to that session$`, s.appStartsPinnedToThatSession)
	sc.Step(`^the replayed prompt "([^"]*)" renders as a user message block and not as assistant text$`, s.replayedPromptRendersAsUserBlock)
	sc.Step(`^the stub turn asks a question titled "([^"]*)" that allows a custom answer$`, s.stubAsksQuestion)
	sc.Step(`^the operator chooses the custom answer and types "([^"]*)"$`, s.operatorChoosesCustomAndTypes)
	sc.Step(`^the stub turn asks a question whose options carry long descriptions$`, s.stubAsksQuestionWithLongDescriptions)
	sc.Step(`^the question modal shows the whole label of the first option$`, s.questionModalShowsWholeFirstLabel)
	sc.Step(`^the question modal wraps the selected option's description below the list$`, s.questionModalWrapsSelectedDescription)
	sc.Step(`^the operator chooses the highlighted option$`, s.operatorChoosesHighlightedOption)
	sc.Step(`^the transcript shows the question "([^"]*)" answered with "([^"]*)"$`, s.transcriptShowsQuestionAnswered)
	sc.Step(`^the stub turn observes the question answer "([^"]*)"$`, s.stubObservesQuestionAnswer)
	sc.Step(`^the stub turn fails with the error "([^"]*)"$`, s.stubFailsWith)
	sc.Step(`^the transcript shows an error notice containing "([^"]*)"$`, s.transcriptShowsErrorNotice)
	sc.Step(`^the editor accepts new input$`, s.editorAcceptsNewInput)
	sc.Step(`^the operator starts a new session$`, s.operatorStartsNewSession)
	sc.Step(`^the operator resumes the previous session$`, s.operatorResumesPreviousSession)
	sc.Step(`^the cancelled turn emits a late text chunk "([^"]*)"$`, s.cancelledTurnEmitsLateChunk)
	sc.Step(`^the transcript does not show "([^"]*)"$`, s.transcriptDoesNotShow)
	sc.Step(`^the operator presses ctrl\+c twice$`, s.operatorPressesCtrlCTwice)
	sc.Step(`^the sessions folder holds no session$`, s.sessionsFolderHoldsNoSession)
	sc.Step(`^the sessions folder holds the console's session$`, s.sessionsFolderHoldsConsoleSession)
	sc.Step(`^the exit hint names no session to continue$`, s.exitHintNamesNoSession)
	sc.Step(`^the console app stops within two seconds$`, s.consoleStopsWithinTwoSeconds)
	sc.Step(`^the exit hint names the session and the continue command$`, s.exitHintNamesSessionAndContinue)
	sc.Step(`^the console app starts continuing the latest session$`, s.appStartsContinuingLatest)
	sc.Step(`^the operator runs the local command "([^"]*)"$`, s.operatorRunsLocalCommand)
	sc.Step(`^the transcript shows a local shell block for "([^"]*)"$`, s.transcriptShowsLocalShellBlock)
	sc.Step(`^the local shell block shows the output "([^"]*)"$`, s.localShellBlockShowsOutput)
	sc.Step(`^no agent turn ever received "([^"]*)"$`, s.noAgentTurnReceived)
	sc.Step(`^the persisted session carries no trace of "([^"]*)"$`, s.persistedSessionCarriesNoTrace)
	sc.Step(`^the operator types "([^"]*)" without sending it$`, s.operatorTypesWithoutSending)
	sc.Step(`^the editor borders render in the local shell color$`, s.editorBordersUseLocalShellColor)
	sc.Step(`^the operator runs a one-shot prompt "([^"]*)"$`, s.operatorRunsOneShot)
	sc.Step(`^a folder outside the workspace holding the file "([^"]*)"$`, s.folderOutsideHolding)
	sc.Step(`^the workspace holds (\d+) files and "([^"]*)"$`, s.workspaceHoldsManyFiles)
	sc.Step(`^a file "([^"]*)" appears in the workspace$`, s.fileAppearsInWorkspace)
	sc.Step(`^the operator types the mention "([^"]*)"$`, s.operatorTypesMention)
	sc.Step(`^the mention list offers "([^"]*)"$`, s.mentionListOffers)
	sc.Step(`^the operator takes the highlighted mention$`, s.operatorTakesHighlightedMention)
	sc.Step(`^the editor holds "([^"]*)"$`, s.editorHolds)
	sc.Step(`^the session runs the background command "([^"]*)" that wakes the agent$`, s.sessionRunsWakingBackgroundCommand)
	sc.Step(`^the transcript shows nothing of the woken turn the operator did not type$`, s.transcriptShowsNothingOfTheWake)
	sc.Step(`^the woken turn was handed the outcome of that task$`, s.wokenTurnWasHandedOutcome)
	sc.Step(`^the tasks overlay says the selected task wakes the agent$`, s.tasksOverlaySaysWakes)
	sc.Step(`^a coddy console app over a stub agent runner with a neuraldeep provider$`, s.aConsoleAppWithNeuralDeep)
	sc.Step(`^the stand-in limits API reports the session window at (\d+)%$`, s.standReportsSessionAt)
	sc.Step(`^the footer shows the neuraldeep usage "([^"]*)"$`, s.footerShowsUsage)
	sc.Step(`^the transcript shows a usage notice containing "([^"]*)"$`, s.transcriptShowsUsageNotice)
	sc.Step(`^the usage clock moves (\d+) seconds forward$`, s.usageClockMoves)
	sc.Step(`^the operator submits the command "([^"]*)"$`, s.operatorSubmitsCommand)
	sc.Step(`^a coddy console app over a stub agent runner with the global MCP server "([^"]*)"$`, s.consoleWithGlobalMCPServer)
	sc.Step(`^a coddy console app over a stub agent runner with the project MCP server "([^"]*)"$`, s.consoleWithProjectMCPServer)
	sc.Step(`^the MCP list shows "([^"]*)" as "([^"]*)"$`, s.mcpListShows)
	sc.Step(`^the session is connected to the MCP server "([^"]*)"$`, func(name string) error { return s.sessionMCPConnection(name, true) })
	sc.Step(`^the session is not connected to the MCP server "([^"]*)"$`, func(name string) error { return s.sessionMCPConnection(name, false) })
	sc.Step(`^the operator opens the highlighted MCP server$`, s.operatorOpensHighlightedMCPServer)
	sc.Step(`^the operator highlights "([^"]*)"$`, s.operatorHighlights)
	sc.Step(`^the operator chooses "([^"]*)"$`, s.operatorChooses)
	sc.Step(`^the confirmation shows what "([^"]*)" would run$`, s.confirmationShowsDeclaration)
	sc.Step(`^the session runs the background command "([^"]*)"$`, s.sessionRunsBackgroundCommand)
	sc.Step(`^the tasks overlay lists "([^"]*)" as running$`, s.tasksOverlayListsRunning)
	sc.Step(`^the footer names (\d+) running task$`, s.footerNamesRunningTasks)
	sc.Step(`^the operator opens the selected task$`, s.operatorOpensSelectedTask)
	sc.Step(`^the tasks overlay shows the output "([^"]*)"$`, s.tasksOverlayShowsOutput)
	sc.Step(`^the operator stops the task from the overlay$`, s.operatorStopsTaskFromOverlay)
	sc.Step(`^the background command is stopped$`, s.backgroundCommandIsStopped)
	sc.Step(`^the tasks overlay lists the task as stopped$`, s.tasksOverlayListsStopped)
	sc.Step(`^the usage report shows "([^"]*)"$`, s.usageReportShows)
	sc.Step(`^the operator switches the model to "([^"]*)"$`, s.operatorSwitchesModelTo)
	sc.Step(`^the footer names the model "([^"]*)"$`, s.footerNamesModel)
	sc.Step(`^the footer does not show the neuraldeep usage$`, s.footerHidesUsage)
	sc.Step(`^a coddy console app over a stub agent runner with a neuraldeep provider whose usage limits panel is switched off$`, s.aConsoleAppWithNeuralDeepPanelOff)
	sc.Step(`^the stand-in limits API was never asked$`, s.standNeverAsked)
	sc.Step(`^the one-shot output contains "([^"]*)"$`, s.oneShotOutputContains)
	sc.Step(`^the one-shot run ends cleanly$`, s.oneShotEndsCleanly)
}

func TestCLITUIFeature(t *testing.T) {
	// The scenarios read the built-in documentation in English; pin the
	// terminal's language whatever the machine running the test speaks.
	t.Setenv("CODDY_LANG", "")
	t.Setenv("LC_ALL", "")
	t.Setenv("LC_MESSAGES", "")
	t.Setenv("LANG", "en_US.UTF-8")
	suite := godog.TestSuite{
		Name:                "cli-tui",
		ScenarioInitializer: func(sc *godog.ScenarioContext) { initializeCLITUIScenario(sc, t) },
		Options: &godog.Options{
			Format:   "pretty",
			Paths:    []string{"../../features/cli_tui.feature", "../../features/cli_mcp.feature", "../../features/cli_login.feature"},
			TestingT: t,
			Strict:   true,
		},
	}
	if suite.Run() != 0 {
		t.Fatal("cli tui feature suite failed")
	}
}

// --- ctrl+c exit, continue, and one-shot print steps ---

func (s *cliTUIState) operatorPressesCtrlCTwice() error {
	s.press("\x03")
	time.Sleep(50 * time.Millisecond)
	s.press("\x03")
	return nil
}

func (s *cliTUIState) consoleStopsWithinTwoSeconds() error {
	select {
	case err := <-s.appDone:
		if err != nil {
			return fmt.Errorf("app returned an error on quit: %v", err)
		}
		return nil
	case <-time.After(2 * time.Second):
		return fmt.Errorf("the console did not stop after double ctrl+c")
	}
}

// sessionBundles lists the session folders the console's store holds.
func (s *cliTUIState) sessionBundles() ([]string, error) {
	entries, err := os.ReadDir(filepath.Join(s.home, "sessions"))
	if err != nil {
		return nil, err
	}
	var out []string
	for _, e := range entries {
		if e.IsDir() {
			out = append(out, e.Name())
		}
	}
	return out, nil
}

func (s *cliTUIState) sessionsFolderHoldsNoSession() error {
	got, err := s.sessionBundles()
	if err != nil {
		return err
	}
	if len(got) != 0 {
		return fmt.Errorf("the sessions folder holds %v, want nothing before a prompt", got)
	}
	return nil
}

func (s *cliTUIState) sessionsFolderHoldsConsoleSession() error {
	want := s.app.sessionID
	deadline := time.Now().Add(within(2 * time.Second))
	for {
		got, err := s.sessionBundles()
		if err != nil {
			return err
		}
		if len(got) == 1 && got[0] == want {
			if _, err := os.Stat(filepath.Join(s.home, "sessions", want, "session.json")); err == nil {
				return nil
			}
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("the sessions folder holds %v, want only the console's session %q", got, want)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func (s *cliTUIState) exitHintNamesNoSession() error {
	if hint := s.app.ExitHint(); hint != "" {
		return fmt.Errorf("exit hint %q names a session nothing was saved for", hint)
	}
	return nil
}

func (s *cliTUIState) exitHintNamesSessionAndContinue() error {
	hint := s.app.ExitHint()
	if !strings.Contains(hint, s.app.sessionID) {
		return fmt.Errorf("exit hint %q does not name session %q", hint, s.app.sessionID)
	}
	if !strings.Contains(hint, "coddy cli --session-id") {
		return fmt.Errorf("exit hint %q lacks the continue command", hint)
	}
	return nil
}

func (s *cliTUIState) appStartsContinuingLatest() error {
	if s.app == nil {
		if err := s.buildApp(); err != nil {
			return err
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	s.runCtx, s.runCancel = ctx, cancel
	if err := s.app.StartContinue(ctx); err != nil {
		cancel()
		return err
	}
	s.appDone = make(chan error, 1)
	go func() { s.appDone <- s.app.Run(ctx) }()
	return s.waitScreen("coddy v", 3*time.Second)
}

func (s *cliTUIState) operatorRunsOneShot(prompt string) error {
	if s.app == nil {
		if err := s.buildApp(); err != nil {
			return err
		}
	}
	s.printOut = &syncBuffer{}
	s.printDone = make(chan error, 1)
	go func() {
		s.printDone <- PrintPrompt(context.Background(), s.app.mgr, PrintOptions{
			Prompt: prompt,
			Out:    s.printOut,
			ErrOut: &syncBuffer{},
			Config: s.cfg,
		})
	}()
	time.Sleep(100 * time.Millisecond)
	return nil
}

func (s *cliTUIState) oneShotOutputContains(text string) error {
	deadline := time.Now().Add(within(3 * time.Second))
	for time.Now().Before(deadline) {
		if strings.Contains(s.printOut.String(), text) {
			return nil
		}
		time.Sleep(15 * time.Millisecond)
	}
	return fmt.Errorf("one-shot output %q never contained %q", s.printOut.String(), text)
}

func (s *cliTUIState) oneShotEndsCleanly() error {
	select {
	case err := <-s.printDone:
		return err
	case <-time.After(within(3 * time.Second)):
		return fmt.Errorf("one-shot run did not finish")
	}
}

// consoleDeclaresGatedMCP adds a stdio server to the scenario's
// <home>/mcp.json that answers initialize only once its release file exists
// (TestHelperConsoleMCP).
func (s *cliTUIState) consoleDeclaresGatedMCP(name string) error {
	if s.app == nil {
		if err := s.buildApp(); err != nil {
			return err
		}
	}
	s.mcpRelease = filepath.Join(s.home, "mcp-release-"+name)
	return config.UpsertMCPJSONServer(config.GlobalMCPJSONPath(s.cfg.Paths.Home), name, config.MCPJSONServer{
		Type:    "stdio",
		Command: os.Args[0],
		Args:    []string{"-test.run=^TestHelperConsoleMCP$"},
		Env:     map[string]string{consoleMCPHelperEnv: "1", consoleMCPReleaseEnv: s.mcpRelease},
	})
}

func (s *cliTUIState) mcpServerReleased(string) error {
	return os.WriteFile(s.mcpRelease, []byte("1"), 0o644)
}

func (s *cliTUIState) footerShows(text string) error { return s.waitScreen(text, 5*time.Second) }

func (s *cliTUIState) footerNoLongerShows(text string) error {
	deadline := time.Now().Add(within(10 * time.Second))
	for time.Now().Before(deadline) {
		if !strings.Contains(s.screenText(), text) {
			return nil
		}
		time.Sleep(15 * time.Millisecond)
	}
	return fmt.Errorf("screen still shows %q; last frame:\n%s", text, s.screenText())
}

func (s *cliTUIState) stubTurnWasOfferedMCP(name string) error {
	deadline := time.Now().Add(within(10 * time.Second))
	for time.Now().Before(deadline) {
		s.mu.Lock()
		var last []string
		if n := len(s.mcpOffered); n > 0 {
			last = append([]string(nil), s.mcpOffered[n-1]...)
		}
		s.mu.Unlock()
		for _, n := range last {
			if n == name {
				return nil
			}
		}
		time.Sleep(15 * time.Millisecond)
	}
	return fmt.Errorf("the stub turn never saw the MCP server %q", name)
}

// stubTurnOfferedSameAsBefore: the tool list a turn is offered is the one
// the previous turn had, so the tools prefix the provider caches does not
// move between turns once the servers have answered.
func (s *cliTUIState) stubTurnOfferedSameAsBefore() error {
	deadline := time.Now().Add(within(10 * time.Second))
	for time.Now().Before(deadline) {
		s.mu.Lock()
		n := len(s.mcpOffered)
		var prev, last []string
		if n >= 2 {
			prev = append([]string(nil), s.mcpOffered[n-2]...)
			last = append([]string(nil), s.mcpOffered[n-1]...)
		}
		s.mu.Unlock()
		if n >= 2 {
			if strings.Join(prev, ",") != strings.Join(last, ",") {
				return fmt.Errorf("the turn was offered %v, the one before %v", last, prev)
			}
			return nil
		}
		time.Sleep(15 * time.Millisecond)
	}
	return fmt.Errorf("fewer than two stub turns ran")
}

// stubTurnEnds ends the running stub turn and waits for the console to see it
// end. The runner returns before the console's loop takes the end of the
// turn, and a prompt typed in between joins the running turn's queue instead
// of starting a turn of its own.
func (s *cliTUIState) stubTurnEnds() error {
	s.directives <- stubDirective{kind: "end"}
	if err := s.waitTurnEnd(10 * time.Second); err != nil {
		return err
	}
	deadline := time.Now().Add(within(5 * time.Second))
	for {
		idle := false
		if err := s.onLoop(time.Second, func() { idle = !s.app.turnActive && !s.app.remoteTurnActive }); err != nil {
			return err
		}
		if idle {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("the console still runs a turn after the stub turn ended")
		}
		time.Sleep(15 * time.Millisecond)
	}
}

// workspaceHoldsProjectMCP writes a project-local .coddy/mcp.json running the
// console's stdio stub, which the trust gate holds until approved.
func (s *cliTUIState) workspaceHoldsProjectMCP(name string) error {
	if s.app == nil {
		if err := s.buildApp(); err != nil {
			return err
		}
	}
	s.mcpStarted = filepath.Join(s.home, "mcp-started-"+name)
	entry := config.MCPJSONServer{
		Command: os.Args[0],
		Args:    []string{"-test.run=^TestHelperConsoleMCP$"},
		Env:     map[string]string{consoleMCPHelperEnv: "1", consoleMCPStartedEnv: s.mcpStarted},
	}
	return config.UpsertMCPJSONServer(config.MCPJSONPath(s.cwd), name, entry)
}

// projectMCPApproved records the operator's approval of the exact project
// declaration, the way `coddy mcp trust` does.
func (s *cliTUIState) projectMCPApproved(name string) error {
	servers, err := mcp.ListManagedServers(s.cfg, s.cwd)
	if err != nil {
		return err
	}
	for _, srv := range servers {
		if srv.Config.Name == name {
			return mcp.NewTrustStore(s.home).Approve(s.cwd, config.MCPJSONPath(s.cwd), srv.Config)
		}
	}
	return fmt.Errorf("project server %q not in the merged list", name)
}

func (s *cliTUIState) projectMCPNotStarted(string) error {
	time.Sleep(500 * time.Millisecond)
	if _, err := os.Stat(s.mcpStarted); err == nil {
		return fmt.Errorf("the project server was started although the trust gate holds it")
	}
	return nil
}

func (s *cliTUIState) projectMCPStarted(string) error {
	deadline := time.Now().Add(within(10 * time.Second))
	for time.Now().Before(deadline) {
		if _, err := os.Stat(s.mcpStarted); err == nil {
			return nil
		}
		time.Sleep(15 * time.Millisecond)
	}
	return fmt.Errorf("the approved project server was never started")
}

func (s *cliTUIState) screenShowsText(text string) error { return s.waitScreen(text, 5*time.Second) }

func (s *cliTUIState) screenDoesNotShow(text string) error {
	time.Sleep(500 * time.Millisecond)
	if strings.Contains(s.screenText(), text) {
		return fmt.Errorf("screen shows %q; last frame:\n%s", text, s.screenText())
	}
	return nil
}

// --- /mcp steps (features/cli_mcp.feature) ---

// cliMCPHelperEntry declares the stdio MCP server TestCLIMCPHelperProcess
// plays: this test binary run again, serving one tool, ping.
func cliMCPHelperEntry() config.MCPJSONServer {
	return config.MCPJSONServer{
		Command: os.Args[0],
		Args:    []string{"-test.run=^TestCLIMCPHelperProcess$"},
		Env:     map[string]string{"GO_WANT_CLI_MCP_HELPER": "1"},
	}
}

func (s *cliTUIState) consoleWithGlobalMCPServer(name string) error {
	if err := s.buildApp(); err != nil {
		return err
	}
	return config.UpsertMCPJSONServer(config.GlobalMCPJSONPath(s.home), name, cliMCPHelperEntry())
}

func (s *cliTUIState) consoleWithProjectMCPServer(name string) error {
	if err := s.buildApp(); err != nil {
		return err
	}
	return config.UpsertMCPJSONServer(config.MCPJSONPath(s.cwd), name, cliMCPHelperEntry())
}

// mcpListShows waits for the server list to name the server with that
// summary; the list opens once the probes of its servers are in.
func (s *cliTUIState) mcpListShows(name, summary string) error {
	deadline := time.Now().Add(within(20 * time.Second))
	for time.Now().Before(deadline) {
		if _, title, err := s.selectedLabel(); err == nil && title == "MCP servers" {
			text := s.screenText()
			if strings.Contains(text, name) && strings.Contains(text, summary) {
				return nil
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	return fmt.Errorf("the MCP list never showed %s as %q; last frame:\n%s", name, summary, s.screenText())
}

// sessionMCPConnection waits for the console's session to hold, or not to
// hold, a live client of the server: the tools of the next turn come from it.
func (s *cliTUIState) sessionMCPConnection(name string, want bool) error {
	deadline := time.Now().Add(within(5 * time.Second))
	for {
		connected := false
		if st := s.app.mgr.SessionByID(s.app.sessionID); st != nil {
			for _, client := range st.GetMCPClients() {
				if client.Name() == name {
					connected = true
				}
			}
		}
		if connected == want {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("session connected to %s = %v, want %v", name, connected, want)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// selectedLabel reads the open selector on the console loop: its title and
// the label under the cursor, both empty when no selector is open.
func (s *cliTUIState) selectedLabel() (label, title string, err error) {
	err = s.onLoop(2*time.Second, func() {
		if m, ok := s.app.modal.(*selectorModal); ok && m != nil {
			title = m.title
			if item := m.list.SelectedItem(); item != nil {
				label = item.Label
			}
		}
	})
	return label, title, err
}

// operatorOpensHighlightedMCPServer presses enter on the list and waits for
// the server's controls, titled after the server.
func (s *cliTUIState) operatorOpensHighlightedMCPServer() error {
	name, _, err := s.selectedLabel()
	if err != nil {
		return err
	}
	s.press("\r")
	deadline := time.Now().Add(within(5 * time.Second))
	for time.Now().Before(deadline) {
		if _, title, err := s.selectedLabel(); err == nil && strings.HasPrefix(title, name+" · ") {
			return nil
		}
		time.Sleep(20 * time.Millisecond)
	}
	return fmt.Errorf("the controls of %s never opened; last frame:\n%s", name, s.screenText())
}

// operatorHighlights narrows the open selector to the item by typing its
// label, the selector filtering as it is typed, and waits for the cursor.
func (s *cliTUIState) operatorHighlights(label string) error {
	s.typeText(label)
	deadline := time.Now().Add(within(5 * time.Second))
	for time.Now().Before(deadline) {
		if current, _, err := s.selectedLabel(); err == nil && current == label {
			return nil
		}
		time.Sleep(20 * time.Millisecond)
	}
	return fmt.Errorf("the cursor never reached %q; last frame:\n%s", label, s.screenText())
}

// operatorChooses presses enter on the item, highlighting it first unless the
// cursor is already there.
func (s *cliTUIState) operatorChooses(label string) error {
	current, _, err := s.selectedLabel()
	if err != nil {
		return err
	}
	if current != label {
		if err := s.operatorHighlights(label); err != nil {
			return err
		}
	}
	s.press("\r")
	return nil
}

// confirmationShowsDeclaration checks that the approval asks about the
// declaration in full: the command it runs and the names of its variables.
func (s *cliTUIState) confirmationShowsDeclaration(name string) error {
	for _, needle := range []string{"Trust " + name + "?", "TestCLIMCPHelperProcess", "GO_WANT_CLI_MCP_HELPER", "workspace:", "source:"} {
		if err := s.waitScreen(needle, 3*time.Second); err != nil {
			return err
		}
	}
	return nil
}

// TestCLIMCPHelperProcess is not a test: run with GO_WANT_CLI_MCP_HELPER=1 it
// is the stdio MCP server of features/cli_mcp.feature, with one tool, ping.
func TestCLIMCPHelperProcess(t *testing.T) {
	if os.Getenv("GO_WANT_CLI_MCP_HELPER") != "1" {
		t.Skip("helper process")
	}
	enc := json.NewEncoder(os.Stdout)
	scanner := bufio.NewScanner(os.Stdin)
	for scanner.Scan() {
		var req struct {
			ID     interface{} `json:"id"`
			Method string      `json:"method"`
		}
		if json.Unmarshal(scanner.Bytes(), &req) != nil || req.ID == nil {
			continue
		}
		var result interface{}
		switch req.Method {
		case "initialize":
			result = map[string]interface{}{
				"protocolVersion": "2024-11-05",
				"capabilities":    map[string]interface{}{},
				"serverInfo":      map[string]string{"name": "cli-mcp", "version": "1"},
			}
		case "tools/list":
			result = map[string]interface{}{"tools": []interface{}{map[string]interface{}{
				"name": "ping", "description": "Answers pong", "inputSchema": map[string]string{"type": "object"},
			}}}
		default:
			result = map[string]interface{}{}
		}
		_ = enc.Encode(map[string]interface{}{"jsonrpc": "2.0", "id": req.ID, "result": result})
	}
	os.Exit(0)
}

// --- MCP servers of every kind (mcptest) ---

// TestHelperMCPTestServer is the stdio server mcptest.Stdio declares: this
// test binary re-executed, serving its token.
func TestHelperMCPTestServer(t *testing.T) { mcptest.Main() }

// mcpToken is the token the scenario's server name answers with.
func (s *cliTUIState) mcpToken(name string) string {
	if s.mcpTokens == nil {
		s.mcpTokens = map[string]string{}
	}
	token := strings.ToUpper(name) + "-TOKEN"
	s.mcpTokens[name] = token
	return token
}

// consoleDeclaresBinaryMCP adds a stdio server that is a program run
// directly: this test binary.
func (s *cliTUIState) consoleDeclaresBinaryMCP(name string) error {
	if s.app == nil {
		if err := s.buildApp(); err != nil {
			return err
		}
	}
	return s.declareHomeMCP(mcptest.Stdio(name, s.mcpToken(name)))
}

// declareHomeMCP adds a server to the scenario's <home>/mcp.json, where the
// console's MCP servers are declared.
func (s *cliTUIState) declareHomeMCP(srv config.MCPServerConfig) error {
	return config.UpsertMCPJSONServer(config.GlobalMCPJSONPath(s.cfg.Paths.Home), srv.Name, config.MCPJSONFromServer(srv))
}

// consoleDeclaresRemoteMCP adds a remote server on a local port, over
// streamable HTTP or the HTTP+SSE transport.
func (s *cliTUIState) consoleDeclaresRemoteMCP(name, transport string) error {
	if s.app == nil {
		if err := s.buildApp(); err != nil {
			return err
		}
	}
	var srv *mcptest.Server
	if transport == "sse" {
		srv = mcptest.NewSSEServer(s.mcpToken(name))
	} else {
		srv = mcptest.NewHTTPServer(s.mcpToken(name))
	}
	s.mcpRemote = append(s.mcpRemote, srv)
	return s.declareHomeMCP(config.MCPServerConfig{Name: name, Type: transport, URL: srv.URL})
}

func (s *cliTUIState) stubTurnCallsEveryMCPTool() error {
	s.directives <- stubDirective{kind: "call_mcp"}
	return nil
}

func (s *cliTUIState) screenShowsEveryMCPAnswer() error {
	for name, token := range s.mcpTokens {
		if err := s.waitScreen(name+" answered "+token, 10*time.Second); err != nil {
			return err
		}
	}
	return nil
}

// --- issue #319: skills at startup ---

// silentListener accepts TCP connections, counts them and never answers.
type silentListener struct {
	ln       net.Listener
	accepted atomic.Int64
	mu       sync.Mutex
	held     []net.Conn
}

func newSilentListener() (*silentListener, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	l := &silentListener{ln: ln}
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			l.accepted.Add(1)
			l.mu.Lock()
			l.held = append(l.held, conn)
			l.mu.Unlock()
		}
	}()
	return l, nil
}

func (l *silentListener) close() {
	_ = l.ln.Close()
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, conn := range l.held {
		_ = conn.Close()
	}
}

// skillsDirectoryHolds writes n generated skills into a directory the app's
// skills.dirs lists, and builds the app again with it: the manager reads its
// skill directories when it is made.
func (s *cliTUIState) skillsDirectoryHolds(n int) error {
	dir, err := os.MkdirTemp("", "coddy-cli-bdd-skills-*")
	if err != nil {
		return err
	}
	s.homes = append(s.homes, dir)
	for i := 0; i < n; i++ {
		name := fmt.Sprintf("synthetic-%03d", i)
		if err := os.MkdirAll(filepath.Join(dir, name), 0o755); err != nil {
			return err
		}
		body := fmt.Sprintf("---\nname: %s\ndescription: Synthetic skill number %d.\n---\n\nDo step %d.\n", name, i, i)
		if err := os.WriteFile(filepath.Join(dir, name, "SKILL.md"), []byte(body), 0o644); err != nil {
			return err
		}
	}
	s.skillDirs = append(s.skillDirs, dir)
	return s.buildApp()
}

func (s *cliTUIState) skillSourcesNameASilentOne() error {
	l, err := newSilentListener()
	if err != nil {
		return err
	}
	s.silentSource = l
	s.skillSources = append(s.skillSources, "http://"+l.ln.Addr().String()+"/marketplace.json")
	return s.buildApp()
}

func (s *cliTUIState) skillSourceNeverContacted() error {
	time.Sleep(300 * time.Millisecond)
	if n := s.silentSource.accepted.Load(); n != 0 {
		return fmt.Errorf("the console start contacted the skill source %d time(s)", n)
	}
	return nil
}

func (s *cliTUIState) sessionHoldsTheSkills(n int) error {
	var got int
	if err := s.onLoop(3*time.Second, func() {
		if st := s.mgr.SessionByID(s.app.sessionID); st != nil {
			for _, sk := range st.GetSkills() {
				if strings.HasPrefix(sk.Name, "synthetic-") {
					got++
				}
			}
		}
	}); err != nil {
		return err
	}
	if got != n {
		return fmt.Errorf("the session holds %d generated skills, want %d", got, n)
	}
	return nil
}
