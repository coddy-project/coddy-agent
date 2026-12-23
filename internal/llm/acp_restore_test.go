package llm

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/platform"
	"github.com/cucumber/godog"
)

type restoreRPC struct {
	ID     json.RawMessage `json:"id,omitempty"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
}

func TestACPRestorePeer(t *testing.T) {
	if os.Getenv("CODDY_TEST_ACP_RESTORE") != "1" {
		return
	}
	log, err := os.OpenFile(os.Getenv("CODDY_TEST_ACP_RESTORE_LOG"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		os.Exit(3)
	}
	defer func() { _ = log.Close() }()
	enc := json.NewEncoder(os.Stdout)
	logEnc := json.NewEncoder(log)
	in := bufio.NewScanner(os.Stdin)
	sid := "external-session"
	refused := false
	method := os.Getenv("CODDY_TEST_ACP_RESTORE_METHOD")
	thought := func(value string) []map[string]any {
		return []map[string]any{{"id": "effort", "category": "thought_level", "type": "select", "currentValue": value,
			"options": []map[string]string{{"value": "low", "name": "Low"}, {"value": "high", "name": "High"}}}}
	}
	for in.Scan() {
		var req restoreRPC
		if json.Unmarshal(in.Bytes(), &req) != nil || logEnc.Encode(req) != nil {
			os.Exit(3)
		}
		result := any(map[string]any{})
		update := func(payload map[string]any) {
			if enc.Encode(map[string]any{"jsonrpc": "2.0", "method": "session/update", "params": map[string]any{"sessionId": sid, "update": payload}}) != nil {
				os.Exit(3)
			}
		}
		switch req.Method {
		case "initialize":
			caps := map[string]any{"loadSession": method != "none", "promptCapabilities": map[string]bool{"image": true}}
			sessionCaps := map[string]any{}
			if method == "resume" || method == "reasoning" {
				sessionCaps["resume"] = map[string]any{}
			}
			if os.Getenv("CODDY_TEST_ACP_RESTORE_SYSTEM_PROMPT") == "1" {
				sessionCaps["systemPrompt"] = map[string]any{}
			}
			if len(sessionCaps) > 0 {
				caps["sessionCapabilities"] = sessionCaps
			}
			result = map[string]any{"protocolVersion": 1, "agentCapabilities": caps}
		case "session/new":
			result = map[string]any{"sessionId": sid}
			if method == "reasoning" {
				result = map[string]any{"sessionId": sid, "configOptions": thought("low")}
			}
		case "session/load":
			if method == "old-usage" {
				update(map[string]any{"sessionUpdate": "available_commands_update", "availableCommands": []any{map[string]string{"name": "compact"}}})
				update(map[string]any{"sessionUpdate": "usage_update", "used": 98, "size": 100})
			}
			update(map[string]any{"sessionUpdate": "agent_message_chunk", "content": map[string]any{"type": "text", "text": "discarded replay"}})
		case "session/resume", "session/set_config_option":
			if method == "reasoning" {
				result = map[string]any{"configOptions": thought("high")}
			}
		case "session/prompt":
			if strings.Contains(string(req.Params), `"text":"exit mid-prompt"`) || strings.Contains(string(req.Params), "uncertain batch B") {
				update(map[string]any{"sessionUpdate": "tool_call", "toolCallId": "ran", "title": "acted", "kind": "execute", "status": "completed"})
				os.Exit(1)
			}
			if !refused && strings.Contains(string(req.Params), "refuse once") {
				refused = true
				code := -32602
				if strings.Contains(string(req.Params), "ambiguous") {
					code = -32001
				}
				if enc.Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "error": map[string]any{"code": code, "message": "refused"}}) != nil {
					os.Exit(3)
				}
				continue
			}
			update(map[string]any{"sessionUpdate": "agent_message_chunk", "content": map[string]any{"type": "text", "text": "answer"}})
			result = map[string]any{"stopReason": "end_turn"}
		default:
			os.Exit(3)
		}
		if enc.Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": result}) != nil {
			os.Exit(3)
		}
	}
	os.Exit(0)
}

func acpRestoreFixture(t *testing.T, method string) (ProviderInput, context.Context, string) {
	t.Helper()
	t.Setenv(ACPDepthEnv, "")
	log := filepath.Join(t.TempDir(), "wire.jsonl")
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	bundle := t.TempDir()
	ctx := conversation(t, "sess_restore", func(c *Conversation) {
		c.SessionDir = bundle
	})
	// Cleanup runs in reverse order. Stop the peer before removing its open log on Windows.
	t.Cleanup(StopACPAgents)
	return ProviderInput{Name: "fixture", Type: "acp", Model: "default", RetryDisabled: true, ACP: &config.ACPProviderConfig{
		Command: exe, Args: []string{"-test.run=^TestACPRestorePeer$"}, Env: map[string]string{"CODDY_TEST_ACP_RESTORE": "1", "CODDY_TEST_ACP_RESTORE_LOG": log, "CODDY_TEST_ACP_RESTORE_METHOD": method},
	}}, ctx, log
}

func readACPRestoreLog(t *testing.T, path string) []restoreRPC {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	var rows []restoreRPC
	s := bufio.NewScanner(f)
	for s.Scan() {
		var row restoreRPC
		if err := json.Unmarshal(s.Bytes(), &row); err != nil {
			t.Fatal(err)
		}
		rows = append(rows, row)
	}
	if err := s.Err(); err != nil {
		t.Fatal(err)
	}
	return rows
}

func TestACPRestoreFeature(t *testing.T) {
	suite := godog.TestSuite{ScenarioInitializer: func(sc *godog.ScenarioContext) {
		var in ProviderInput
		var ctx context.Context
		var method, log string
		sc.Given(`^a persisted ACP session with (resume|load) support$`, func(kind string) error {
			method = "session/" + kind
			in, ctx, log = acpRestoreFixture(t, kind)
			_, err := newACPTestProvider(t, in).Complete(ctx, sys(u("old request")), nil)
			return err
		})
		sc.When(`^Coddy opens the conversation after an agent process restart$`, func() error {
			StopACPAgents()
			resp, err := newACPTestProvider(t, in).Complete(ctx, sys(u("old request"), Message{Role: RoleAssistant, Content: " \r\nanswer\n"}, u("new request")), nil)
			if err == nil && resp.Content != "answer" {
				return fmt.Errorf("replay reached the response: %q", resp.Content)
			}
			return err
		})
		sc.Then(`^the agent (?:resumes|loads) its session without replaying the conversation$`, func() error {
			rows := readACPRestoreLog(t, log)
			if len(rows) != 6 {
				return fmt.Errorf("got %d wire requests, want 6", len(rows))
			}
			if rows[4].Method != method || rows[5].Method != "session/prompt" ||
				!strings.Contains(string(rows[5].Params), `"text":"new request"`) || strings.Contains(string(rows[5].Params), "old request") {
				return fmt.Errorf("want %s then only the new request, got %s / %s", method, rows[4].Method, rows[5].Params)
			}
			if !strings.Contains(string(rows[4].Params), `"mcpServers":[]`) ||
				!strings.Contains(string(rows[4].Params), `"sessionId":"external-session"`) {
				return fmt.Errorf("wrong restore parameters: %s", rows[4].Params)
			}
			return nil
		})
	}, Options: &godog.Options{Paths: []string{"../../features/acp_session_restore.feature"}, Format: "progress", TestingT: t}}
	if suite.Run() != 0 {
		t.Fatal("ACP restore feature failed")
	}
}

func TestACPRestoreRefusesUnknownOutcome(t *testing.T) {
	for _, tc := range []struct {
		name, request string
		firstErr      bool
	}{
		{"agent exited after acting", "exit mid-prompt", true},
		{"answer not recorded", "an answer that Coddy did not store", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			in, ctx, log := acpRestoreFixture(t, "resume")
			in.ACP.Env["TEST_ACP_PRIVATE_CREDENTIAL"] = "secret-credential-not-in-journal"
			p := newACPTestProvider(t, in)
			_, err := p.Complete(ctx, sys(u(tc.request)), nil)
			if (err != nil) != tc.firstErr {
				t.Fatalf("first prompt returned %v", err)
			}
			conv := ConversationFrom(ctx)
			data, err := os.ReadFile(filepath.Join(conv.SessionDir, acpJournalFile))
			if err != nil {
				t.Fatal(err)
			}
			for _, private := range []string{tc.request, conv.CWD, in.ACP.Env["TEST_ACP_PRIVATE_CREDENTIAL"]} {
				if strings.Contains(string(data), private) {
					t.Fatalf("journal contains plaintext %q", private)
				}
			}
			StopACPAgents()
			// Appending a partial/fallback reply or changing the ACP config
			// must not clear the guard for the original user request.
			in.ACP.Permissions = "deny"
			p = newACPTestProvider(t, in)
			_, err = p.Complete(ctx, sys(u(tc.request), Message{Role: RoleAssistant, Content: "partial"}), nil)
			var acpErr *ACPError
			if !errors.As(err, &acpErr) || acpErr.Kind != ACPErrorStalled {
				t.Fatalf("repeated prompt: %v", err)
			}
			rows := readACPRestoreLog(t, log)
			if len(rows) != 4 || rows[3].Method != "initialize" {
				t.Fatalf("restart sent more than initialize: %+v", rows)
			}
			if _, err := p.Complete(ctx, sys(u(tc.request), Message{Role: RoleAssistant, Content: "partial"}, u("a new request")), nil); err != nil {
				t.Fatal(err)
			}
			rows = readACPRestoreLog(t, log)
			if len(rows) != 6 || rows[4].Method != "session/new" || rows[5].Method != "session/prompt" ||
				!strings.Contains(string(rows[5].Params), "a new request") || strings.Contains(string(rows[5].Params), tc.request) {
				t.Fatalf("new request did not open a fresh session: %+v", rows)
			}
		})
	}
}

func TestACPRestoreFallsBackOnBindingChange(t *testing.T) {
	for _, what := range []string{"cwd", "config", "provider", "edited history", "intervening provider", "copied bundle", "no capability"} {
		t.Run(what, func(t *testing.T) {
			method := "resume"
			if what == "no capability" {
				method = "none"
			}
			in, ctx, log := acpRestoreFixture(t, method)
			if _, err := newACPTestProvider(t, in).Complete(ctx, sys(u("old request")), nil); err != nil {
				t.Fatal(err)
			}
			StopACPAgents()
			old := "old request"
			var intervening []Message
			switch what {
			case "cwd":
				conv := *ConversationFrom(ctx)
				conv.CWD = t.TempDir()
				ctx = WithConversation(ctx, conv)
			case "config":
				in.ACP.Permissions = "deny"
			case "provider":
				in.Name = "other"
			case "edited history":
				old = "edited old request"
			case "intervening provider":
				intervening = []Message{u("other request"), {Role: RoleAssistant, Content: "other answer", Model: "other-provider/model"}}
			case "copied bundle":
				conv := *ConversationFrom(ctx)
				data, err := os.ReadFile(filepath.Join(conv.SessionDir, acpJournalFile))
				if err != nil {
					t.Fatal(err)
				}
				conv.SessionDir = t.TempDir()
				if err := os.WriteFile(filepath.Join(conv.SessionDir, acpJournalFile), data, 0o600); err != nil {
					t.Fatal(err)
				}
				ctx = WithConversation(ctx, conv)
			}
			history := append(sys(u(old), Message{Role: RoleAssistant, Content: "answer"}), intervening...)
			history = append(history, u("new request"))
			if _, err := newACPTestProvider(t, in).Complete(ctx, history, nil); err != nil {
				t.Fatal(err)
			}
			rows := readACPRestoreLog(t, log)
			if len(rows) != 6 || rows[4].Method != "session/new" || !strings.Contains(string(rows[5].Params), old) {
				t.Fatalf("expected fresh session and replay: %+v", rows)
			}
		})
	}
}

func TestACPRestoreRequiresDurableMarkerBeforeDispatch(t *testing.T) {
	in, ctx, log := acpRestoreFixture(t, "resume")
	restore := platform.InjectWriteFault(1)
	defer restore()
	_, err := newACPTestProvider(t, in).Complete(ctx, sys(u("must not run")), nil)
	var acpErr *ACPError
	if !errors.As(err, &acpErr) || acpErr.Kind != ACPErrorConfig {
		t.Fatalf("error = %v", err)
	}
	for _, row := range readACPRestoreLog(t, log) {
		if row.Method == "session/prompt" {
			t.Fatal("prompt went out without its marker")
		}
	}
}

func TestACPRestorePreservesLiveRegenerate(t *testing.T) {
	in, ctx, log := acpRestoreFixture(t, "resume")
	p := newACPTestProvider(t, in)
	for range 2 {
		if _, err := p.Complete(ctx, sys(u("same request")), nil); err != nil {
			t.Fatal(err)
		}
	}
	rows := readACPRestoreLog(t, log)
	if len(rows) != 5 || rows[3].Method != "session/new" || rows[4].Method != "session/prompt" {
		t.Fatalf("regenerate did not open a new session: %+v", rows)
	}
}

func TestACPRestoreGuardsEveryUserInUncertainBatch(t *testing.T) {
	for _, rewindFirst := range []bool{false, true} {
		t.Run(fmt.Sprint(rewindFirst), func(t *testing.T) {
			in, ctx, log := acpRestoreFixture(t, "resume")
			first := Message{Role: RoleUser, ImageParts: []ImagePart{{DataURL: "data:image/png;base64,QUJD", Name: "first.png"}}}
			second := u("uncertain batch B")
			if _, err := newACPTestProvider(t, in).Complete(ctx, sys(first, second), nil); err == nil {
				t.Fatal("expected interrupted batch")
			}
			StopACPAgents()
			p := newACPTestProvider(t, in)
			if rewindFirst {
				_, err := p.Complete(ctx, sys(first), nil)
				var acpErr *ACPError
				if !errors.As(err, &acpErr) || acpErr.Kind != ACPErrorStalled {
					t.Fatalf("rewound first request was not blocked: %v", err)
				}
				return
			}
			if _, err := p.Complete(ctx, sys(first, second, u("request C")), nil); err != nil {
				t.Fatal(err)
			}
			rows := readACPRestoreLog(t, log)
			got := string(rows[len(rows)-1].Params)
			if strings.Contains(got, "QUJD") || strings.Contains(got, "first.png") || strings.Contains(got, second.Content) || !strings.Contains(got, "request C") {
				t.Fatalf("fallback replayed uncertain request: %s", got)
			}
		})
	}
}

func TestACPRestoreLivePermissionChangeInvalidatesSession(t *testing.T) {
	for _, change := range []string{"row", "conversation", "ask every time"} {
		t.Run(change, func(t *testing.T) {
			in, ctx, log := acpRestoreFixture(t, "resume")
			in.ACP.Permissions = "allow"
			if _, err := newACPTestProvider(t, in).Complete(ctx, sys(u("first")), nil); err != nil {
				t.Fatal(err)
			}
			conv := *ConversationFrom(ctx)
			switch change {
			case "row":
				in.ACP.Permissions = "deny"
			case "conversation":
				conv.PermissionMode = config.PermModeAcceptEdits
			case "ask every time":
				conv.AskEveryTime = true
			}
			if _, err := newACPTestProvider(t, in).Complete(WithConversation(ctx, conv), sys(u("first"), a("answer"), u("next")), nil); err != nil {
				t.Fatal(err)
			}
			rows := readACPRestoreLog(t, log)
			if len(rows) != 5 || rows[3].Method != "session/new" {
				t.Fatalf("permission change reused the old session: %+v", rows)
			}
		})
	}
}

func TestACPRestoreInvalidatesEarlierHolderOfSameAgentID(t *testing.T) {
	in, ctx, log := acpRestoreFixture(t, "resume")
	p := newACPTestProvider(t, in)
	if _, err := p.Complete(ctx, sys(u("first")), nil); err != nil {
		t.Fatal(err)
	}
	poolA, poolB := acpAgents, newACPPool()
	t.Cleanup(poolB.stopAll)
	defer func() { acpAgents = poolA }()
	acpAgents = poolB
	history := sys(u("first"), a("answer"), u("only once"))
	if _, err := p.Complete(ctx, history, nil); err != nil {
		t.Fatal(err)
	}
	acpAgents = poolA
	_, err := p.Complete(ctx, history, nil)
	var acpErr *ACPError
	if !errors.As(err, &acpErr) || acpErr.Kind != ACPErrorStalled {
		t.Fatalf("stale holder sent the prompt again: %v", err)
	}
	rows := readACPRestoreLog(t, log)
	if len(rows) != 6 || rows[4].Method != "session/resume" {
		t.Fatalf("wrong wire requests: %+v", rows)
	}
}

func TestACPRestoreOnlyProvenRefusalAllowsRetry(t *testing.T) {
	for _, request := range []string{"refuse once", "ambiguous refuse once"} {
		t.Run(request, func(t *testing.T) {
			in, ctx, _ := acpRestoreFixture(t, "resume")
			p := newACPTestProvider(t, in)
			for _, history := range [][]Message{sys(u("first")), sys(u("first"), a("answer"), u(request))} {
				_, err := p.Complete(ctx, history, nil)
				if (err != nil) != (len(history) > 2) {
					t.Fatalf("setup: %v", err)
				}
			}
			_, err := p.Complete(ctx, sys(u("first"), a("answer"), u(request)), nil)
			if request == "refuse once" {
				if err != nil {
					t.Fatalf("known refusal did not allow retry: %v", err)
				}
			} else {
				var acpErr *ACPError
				if !errors.As(err, &acpErr) || acpErr.Kind != ACPErrorStalled {
					t.Fatalf("ambiguous outcome allowed retry: %v", err)
				}
			}
		})
	}
}

func TestACPRestoreDoesNotAdoptReasoningOverrideAsBaseline(t *testing.T) {
	in, ctx, log := acpRestoreFixture(t, "reasoning")
	in.ReasoningEffort = "high"
	p := newACPTestProvider(t, in)
	if _, err := p.Complete(ctx, sys(u("first")), nil); err != nil {
		t.Fatal(err)
	}
	StopACPAgents()
	if _, err := p.Complete(ctx, sys(u("first"), a("answer"), u("next")), nil); err != nil {
		t.Fatal(err)
	}
	var configured, opened int
	for _, row := range readACPRestoreLog(t, log) {
		switch row.Method {
		case "session/new":
			opened++
		case "session/set_config_option":
			configured++
		}
	}
	if opened != 2 || configured != 2 {
		t.Fatalf("expected fresh baseline and override in each process, got %d sessions and %d configurations", opened, configured)
	}
}

func TestACPRestoreKeepsAnsweredTurnsOutOfUncertainBatch(t *testing.T) {
	history := make([]Message, 0, 2*(acpJournalOmissionLimit+1)+2)
	for i := 0; i <= acpJournalOmissionLimit; i++ {
		history = append(history, u(fmt.Sprintf("answered request %d", i)), a("answer"))
	}
	pending := u("uncertain request")
	history = append(history, pending)
	j := &acpJournal{}
	j.beginPrompt(acpPromptPlan{send: history, fresh: true})
	j.rememberOmissions()
	if j.OmitAll || len(j.Omissions) != 1 || j.Omissions[0] != acpRequestDigest(pending) {
		t.Fatalf("expected just the unanswered request, got %d omissions and omitAll=%v", len(j.Omissions), j.OmitAll)
	}
	history = append(history, u("new request"))
	wire := j.omitUncertainHistory(acpPromptPlan{send: history, fresh: true}).send
	if len(wire) != len(history) || wire[0].Content != history[0].Content || wire[len(wire)-2].Content != acpOmittedRequest || wire[len(wire)-1].Content != "new request" {
		t.Fatalf("fallback lost answered history or kept the uncertain user row: %d rows", len(wire))
	}
}

func TestACPRestoreRedactsPendingBatchBeforeTrailingTool(t *testing.T) {
	attachment := Message{Role: RoleUser, ImageParts: []ImagePart{{Name: "uncertain.png", DataURL: "data:image/png;base64,QUJD"}}}
	plan := acpPromptPlan{fresh: true, send: []Message{
		u("answered request"), a("answer"), attachment, u("uncertain request"),
		{Role: RoleAssistant, ToolCalls: []ToolCall{{ID: "call"}}},
		{Role: RoleTool, ToolCallID: "call", Content: "tool evidence"},
	}}
	j := &acpJournal{}
	j.beginPrompt(plan)
	j.rememberOmissions()
	wire := j.omitUncertainHistory(plan).send
	if len(wire) != len(plan.send) || wire[0].Content != "answered request" ||
		wire[2].Content != acpOmittedRequest || len(wire[2].ImageParts) != 0 ||
		wire[3].Content != acpOmittedRequest || wire[5].Content != "tool evidence" {
		t.Fatalf("unexpected replay without a final user row: %+v", wire)
	}
}
