package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/acp"
	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
	"github.com/cucumber/godog"
)

const previewCommandPrefix = `{"command":"printf `
const previewCommandSuffix = `hello","description":"not a preview"}`

type previewCommandProvider struct{ done bool }

func (previewCommandProvider) Complete(context.Context, []llm.Message, []llm.ToolDefinition) (*llm.Response, error) {
	return nil, fmt.Errorf("stream required")
}

func (p *previewCommandProvider) Stream(_ context.Context, _ []llm.Message, _ []llm.ToolDefinition, emit func(llm.StreamChunk)) (*llm.Response, error) {
	if p.done {
		return &llm.Response{Content: "done", StopReason: "end_turn"}, nil
	}
	p.done = true
	tc := llm.ToolCall{ID: "cmd1", Name: "run_command"}
	tc.InputJSON = previewCommandPrefix
	emit(llm.StreamChunk{ToolCallNamed: &llm.ToolCall{ID: tc.ID, Name: tc.Name}, ToolCallDelta: &tc})
	tc.InputJSON = "hel"
	emit(llm.StreamChunk{ToolCallDelta: &tc})
	tc.InputJSON = previewCommandPrefix + previewCommandSuffix
	emit(llm.StreamChunk{ToolCall: &tc})
	return &llm.Response{ToolCalls: []llm.ToolCall{tc}, StopReason: "tool_use"}, nil
}

type previewCommandSender struct {
	progressSender
	permission acp.PermissionRequestParams
	beforeAsk  int
}

func (s *previewCommandSender) RequestPermission(_ context.Context, p acp.PermissionRequestParams) (*acp.PermissionResult, error) {
	s.permission = p
	s.mu.Lock()
	s.beforeAsk = len(s.updates)
	s.mu.Unlock()
	return &acp.PermissionResult{Outcome: "cancelled"}, nil
}

func TestToolInputPreviewFeature(t *testing.T) {
	var sender *previewCommandSender
	suite := godog.TestSuite{Name: "tool_input_preview", Options: &godog.Options{Format: "pretty", Paths: []string{"../../features/tool_input_preview.feature"}, Strict: true, TestingT: t}, ScenarioInitializer: func(sc *godog.ScenarioContext) {
		sc.Step(`^the model streams a shell command in two fragments$`, func() error {
			sender = &previewCommandSender{}
			cfg := &config.Config{
				Providers: []config.ProviderConfig{{Name: "fake", Type: "openai", APIKey: "test"}},
				Models:    []config.ModelEntry{{Model: "fake/model", MaxTokens: 100, MaxContextTokens: 128000}},
				Agent:     config.Agent{Model: "fake/model"},
			}
			cfg.Agent.ApplyDefaults()
			cfg.Prompts.ApplyDefaults()
			state := &session.State{ID: "preview", CWD: t.TempDir(), Mode: session.ModeAgent, SessionDir: t.TempDir()}
			ag := NewAgent(cfg, state, sender, nil)
			ag.providerFactory = func(llm.ProviderInput) (llm.Provider, error) { return &previewCommandProvider{}, nil }
			_, err := ag.Run(context.Background(), []acp.ContentBlock{{Type: "text", Text: "run a command"}})
			return err
		})
		sc.Step(`^the pending tool row receives cumulative previews before the permission prompt$`, func() error {
			var got []string
			var announced bool
			for _, u := range sender.updates[:sender.beforeAsk] {
				switch u := u.(type) {
				case acp.ToolCallUpdate:
					announced = announced || u.ToolCallID == sender.permission.ToolCall.ToolCallID
				case acp.ToolCallStatusUpdate:
					preview := wireInputPreview(u)
					if preview == "" {
						continue
					}
					if !announced || u.Status != "pending" || u.ToolCallID != sender.permission.ToolCall.ToolCallID || len(u.Content) != 0 {
						return fmt.Errorf("unexpected preview update: %+v", u)
					}
					got = append(got, preview)
				}
			}
			if len(got) < 2 || got[0] != "printf " || got[len(got)-1] != "printf hello" {
				return fmt.Errorf("previews = %q, want first %q and last %q", got, "printf ", "printf hello")
			}
			for i := 1; i < len(got); i++ {
				if !strings.HasPrefix(got[i], got[i-1]) {
					return fmt.Errorf("previews are not cumulative: %q", got)
				}
			}
			return nil
		})
		sc.Step(`^the permission prompt still receives the full arguments$`, func() error {
			if c := sender.permission.ToolCall.Content; len(c) != 1 || c[0].Content.Text != "Arguments: "+previewCommandPrefix+previewCommandSuffix {
				return fmt.Errorf("wrong permission content: %+v", c)
			}
			return nil
		})
	}}
	if suite.Run() != 0 {
		t.Fatal("tool input preview feature failed")
	}
}

func wireInputPreview(update any) string {
	b, _ := json.Marshal(update)
	var wire struct {
		Meta struct {
			Coddy struct {
				Progress struct {
					InputPreview string `json:"input_preview"`
				} `json:"toolInputProgress"`
			} `json:"coddy"`
		} `json:"_meta"`
	}
	_ = json.Unmarshal(b, &wire)
	return wire.Meta.Coddy.Progress.InputPreview
}
