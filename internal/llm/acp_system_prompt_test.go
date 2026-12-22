package llm

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cucumber/godog"

	"github.com/EvilFreelancer/coddy-agent/internal/llm/acptest"
)

const acpLiteralPrompt = "  Operator instructions: ${CWD} $HOME\nKeep this whitespace.\n"

func checkACPSystemPrompt(params json.RawMessage, want string) error {
	var got struct {
		SystemPrompt *struct {
			Mode    string
			Content []struct{ Type, Text string }
		}
	}
	if err := json.Unmarshal(params, &got); err != nil {
		return err
	}
	if got.SystemPrompt == nil || got.SystemPrompt.Mode != "append" || len(got.SystemPrompt.Content) != 1 || got.SystemPrompt.Content[0].Type != "text" || got.SystemPrompt.Content[0].Text != want {
		return fmt.Errorf("expected one literal text block in append mode; got %s", params)
	}
	return nil
}

func TestACPSystemPromptFeature(t *testing.T) {
	suite := godog.TestSuite{ScenarioInitializer: func(sc *godog.ScenarioContext) {
		var in ProviderInput
		var log string
		sc.Given(`^an ACP agent that supports system prompts and an explicit provider system prompt$`, func() {
			in, log = acpRow(t, acptest.Script{SystemPrompt: json.RawMessage(`{}`)})
			in.ACP.SystemPrompt = acpLiteralPrompt
		})
		sc.When(`^Coddy sends a user message with its own system instructions in the local context$`, func() error {
			_, err := newACPTestProvider(t, in).Complete(conversation(t, "system-prompt-bdd"), sys(u("user request")), nil)
			return err
		})
		sc.Then(`^the ACP session opens with the configured prompt in append mode$`, func() error {
			rows := acptest.Methods(acptest.ReadLog(t, log), "session/new")
			if len(rows) != 1 {
				return fmt.Errorf("got %d setup requests, want one", len(rows))
			}
			return checkACPSystemPrompt(rows[0].Params, acpLiteralPrompt)
		})
		sc.Then(`^the ACP prompt request carries only the user message$`, func() error {
			rows := acptest.Methods(acptest.ReadLog(t, log), "session/prompt")
			if len(rows) != 1 {
				return fmt.Errorf("got %d prompt requests, want one", len(rows))
			}
			var req promptParams
			if err := json.Unmarshal(rows[0].Params, &req); err != nil {
				return err
			}
			if len(req.Prompt) != 1 || req.Prompt[0].Text != "user request" {
				return fmt.Errorf("unexpected ACP prompt: %s", rows[0].Params)
			}
			return nil
		})
	}, Options: &godog.Options{Paths: []string{"../../features/acp_system_prompt.feature"}, Format: "progress", TestingT: t}}
	if suite.Run() != 0 {
		t.Fatal("ACP system prompt feature failed")
	}
}

func TestACPSystemPromptRequiresAnObjectCapability(t *testing.T) {
	for _, cap := range []string{"", `null`, `false`, `true`, `[]`, `"append"`} {
		t.Run(cap, func(t *testing.T) {
			in, log := acpRow(t, acptest.Script{SystemPrompt: json.RawMessage(cap)})
			in.ACP.SystemPrompt = acpLiteralPrompt
			_, err := newACPTestProvider(t, in).Complete(conversation(t, "unsupported"), sys(u("request")), nil)
			if err == nil || !strings.Contains(err.Error(), "sessionCapabilities.systemPrompt") || strings.Contains(err.Error(), "Operator instructions") {
				t.Errorf("expected a safe capability error, got %v", err)
			}
			rows := acptest.ReadLog(t, log)
			if len(rows) != 1 || rows[0].Method != "initialize" {
				t.Fatalf("unexpected calls: %v", rows)
			}
		})
	}
}

func TestACPSystemPromptDoesNotLeakInSetupErrors(t *testing.T) {
	in, _ := acpRow(t, acptest.Script{SystemPrompt: json.RawMessage(`{"mode":{"override":{}}}`), EchoSetupError: true})
	in.ACP.SystemPrompt = acpLiteralPrompt
	_, err := newACPTestProvider(t, in).Complete(conversation(t, "reject"), sys(u("request")), nil)
	var ae *ACPError
	if !errors.As(err, &ae) || ae.Code != -32602 || !strings.Contains(err.Error(), "systemPrompt") || ae.Data != "" || ae.Stderr != "" || ae.Err != nil || strings.Contains(err.Error(), "Operator instructions") {
		t.Fatalf("expected a safe setup error, got %v", err)
	}
}

func TestACPSystemPromptDiscoveryDoesNotRequireOrSendIt(t *testing.T) {
	for _, cap := range []string{"", `{}`} {
		t.Run(cap, func(t *testing.T) {
			in, log := acpRow(t, acptest.Script{SystemPrompt: json.RawMessage(cap), Models: []string{"example"}, ThoughtLevels: []string{"low"}})
			in.ACP.SystemPrompt = acpLiteralPrompt
			ctx := conversation(t, "discovery")
			if models, err := listACPModels(ctx, in); err != nil || len(models) != 2 {
				t.Fatalf("models = %v, %v", models, err)
			}
			if levels, err := ACPThoughtLevels(ctx, in, "example"); err != nil || len(levels) != 1 {
				t.Fatalf("levels = %v, %v", levels, err)
			}
			rows := acptest.ReadLog(t, log)
			if len(acptest.Methods(rows, "session/new")) != 2 {
				t.Fatal("expected two discovery sessions")
			}
			for _, row := range rows {
				if strings.Contains(string(row.Params), "systemPrompt") || strings.Contains(string(row.Params), "Operator instructions") {
					t.Fatalf("discovery disclosed the system prompt: %s", row.Params)
				}
			}
		})
	}
}

func TestACPSystemPromptRestoreAndInvalidate(t *testing.T) {
	for _, tc := range []struct {
		method          string
		change, restart bool
		next            string
	}{
		{"resume", false, true, acpLiteralPrompt}, {"load", false, true, acpLiteralPrompt},
		{"resume", true, true, "different instructions"}, {"resume", true, true, ""},
		{"resume", true, false, "different instructions"}, {"resume", true, false, ""},
	} {
		t.Run(fmt.Sprintf("%s/restart=%t/change=%t/empty=%t", tc.method, tc.restart, tc.change, tc.next == ""), func(t *testing.T) {
			in, ctx, log := acpRestoreFixture(t, tc.method)
			in.ACP.Env["CODDY_TEST_ACP_RESTORE_SYSTEM_PROMPT"] = "1"
			if !tc.restart {
				ConversationFrom(ctx).SessionDir = ""
			}
			in.ACP.SystemPrompt = acpLiteralPrompt
			if _, err := newACPTestProvider(t, in).Complete(ctx, sys(u("old")), nil); err != nil {
				t.Fatal(err)
			}
			if tc.restart {
				StopACPAgents()
			}
			// Treat the changed row as a new immutable config, as a reload does.
			acp := *in.ACP
			in.ACP = &acp
			in.ACP.SystemPrompt = tc.next
			if _, err := newACPTestProvider(t, in).Complete(ctx, sys(u("old"), Message{Role: RoleAssistant, Content: "answer"}, u("next")), nil); err != nil {
				t.Fatal(err)
			}
			rows := readACPRestoreLog(t, log)
			if err := checkACPSystemPrompt(rows[1].Params, acpLiteralPrompt); err != nil {
				t.Fatal(err)
			}
			wantMethod := "session/" + tc.method
			if tc.change {
				wantMethod = "session/new"
			}
			latest := rows[len(rows)-2]
			if latest.Method != wantMethod {
				t.Fatalf("got %s, want %s", latest.Method, wantMethod)
			}
			if tc.next == "" {
				if strings.Contains(string(latest.Params), "systemPrompt") {
					t.Fatalf("removed prompt was sent: %s", latest.Params)
				}
			} else if err := checkACPSystemPrompt(latest.Params, tc.next); err != nil {
				t.Fatal(err)
			}
			if tc.restart {
				disk, err := os.ReadFile(filepath.Join(ConversationFrom(ctx).SessionDir, acpJournalFile))
				if err != nil {
					t.Fatal(err)
				}
				if strings.Contains(string(disk), "Operator instructions") || strings.Contains(string(disk), "different instructions") {
					t.Fatal("journal contains prompt text")
				}
			}
		})
	}
}

func TestACPSystemPromptExactCapability(t *testing.T) {
	for _, raw := range []string{`{"AgentCapabilities":{"sessionCapabilities":{"systemPrompt":{}}}}`, `{"agentCapabilities":{"SessionCapabilities":{"systemPrompt":{}}}}`, `{"agentCapabilities":{"sessionCapabilities":{"SystemPrompt":{}}}}`} {
		if acpInitializeSupportsSystemPrompt([]byte(raw)) {
			t.Errorf("accepted %s", raw)
		}
	}
}
