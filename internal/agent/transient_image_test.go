package agent

import (
	"context"
	"errors"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/acp"
	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
	"github.com/EvilFreelancer/coddy-agent/internal/tools"
)

func TestTransientDesktopFrame(t *testing.T) {
	cfg := &config.Config{Agent: config.Agent{Model: "fake/model"}, Models: []config.ModelEntry{{Model: "fake/model", Multimodal: true}}}
	st := &session.State{ID: "sess_private", CWD: t.TempDir(), Mode: session.ModeAgent}
	a := NewAgent(cfg, st, resumePermissionSender{}, nil)
	env := a.buildToolEnv("agent", "")
	if env.DesktopContext == nil || env.AttachTransientImage == nil {
		t.Fatal("permission resume lacks private desktop hooks")
	}
	attach := func(data string) error { return env.AttachTransientImage("same.jpg", "image/jpeg", []byte(data)) }
	if attach("one") == nil {
		t.Fatal("accepted a frame without an active call")
	}
	a.currentToolCallID = "a"
	cfg.Models[0].Multimodal = false
	if attach("one") == nil {
		t.Fatal("accepted a frame for a text model")
	}
	cfg.Models[0].Multimodal = true
	var history []llm.Message
	for _, id := range []string{"a", "b"} {
		a.currentToolCallID = id
		if err := attach(id); err != nil {
			t.Fatal(err)
		}
		history = append(history, a.callResultMessage(llm.ToolCall{ID: id, Name: "computer_use"}, "ok", nil, ""))
	}
	out := a.requestToolImages(history, "fake/model")
	if len(out) != 3 || len(out[2].ImageParts) != 1 || out[2].ImageParts[0].DataURL != "data:image/jpeg;base64,Yg==" {
		t.Fatal("expected only the second frame")
	}
	for _, m := range history {
		if len(m.ImageParts) > 0 {
			t.Fatal("projection changed history")
		}
	}
	a.currentToolCallID = "c"
	if err := attach("c"); err != nil {
		t.Fatal(err)
	}
	history = append(history, a.callResultMessage(llm.ToolCall{ID: "c", Name: "computer_use"}, "", errors.New("failed"), ""))
	if len(a.requestToolImages(history, "fake/model")) != len(history) {
		t.Fatal("sent a failed frame")
	}
	st.SetSubagentMeta(session.SubagentMeta{ParentSessionID: "sess_parent", Depth: 1})
	child := NewAgent(cfg, st, resumePermissionSender{}, nil).buildToolEnv("agent", "")
	if child.DesktopContext != nil || child.AttachTransientImage != nil {
		t.Fatal("child inherited desktop hooks")
	}
}

func TestTransientDesktopFrameAfterPermission(t *testing.T) {
	if !tools.ComputerUseBuilt {
		t.Skip("computer_use not built")
	}
	st := &session.State{ID: "sess_resume_private", CWD: t.TempDir(), Mode: session.ModeAgent, SessionDir: t.TempDir()}
	cfg := &config.Config{Paths: config.Paths{Home: t.TempDir(), CWD: st.CWD}, Providers: []config.ProviderConfig{{Name: "fake", Type: "openai", APIKey: "test"}}, Agent: config.Agent{Model: "fake/model"}, Models: []config.ModelEntry{{Model: "fake/model", Multimodal: true}}, ComputerUse: config.DefaultComputerUseConfig()}
	cfg.ComputerUse.Enable = true
	a := NewAgent(cfg, st, resumePermissionSender{}, nil)
	provider := &scriptedProvider{steps: []scriptStep{answerStep("done")}}
	a.SetProviderFactory(func(llm.ProviderInput) (llm.Provider, error) { return provider, nil })
	tc := llm.ToolCall{ID: "screen", Name: "computer_use", InputJSON: `{"action":"screenshot"}`}
	st.AddMessage(llm.Message{Role: llm.RoleUser, Content: "look"})
	st.AddMessage(llm.Message{Role: llm.RoleAssistant, ToolCalls: []llm.ToolCall{tc}})
	if err := session.WriteToolCallArgs(st.SessionDir, tc.ID, tc.InputJSON); err != nil {
		t.Fatal(err)
	}
	a.registry.Register(&tools.Tool{Definition: llm.ToolDefinition{Name: tc.Name}, RequiresPermission: true, Execute: func(ctx context.Context, _ string, env *tools.Env) (string, error) {
		if _, err := env.DesktopContext(ctx, env.SessionID); err != nil {
			return "", err
		}
		return "captured", env.AttachTransientImage("screen.jpg", "image/jpeg", []byte("frame"))
	}})
	if _, err := a.ResumeAfterPermission(t.Context(), tc.ID, &acp.PermissionResult{Outcome: "selected", OptionID: "allow"}); err != nil {
		t.Fatal(err)
	}
	if a.transientImage != nil || len(provider.requests) != 1 {
		t.Fatal("expected a single request and frame cleanup")
	}
	fork, _, _ := st.PromptSuggestionFork()
	if len(fork.Messages) != 0 {
		t.Fatal("private frame turn created a suggestion fork")
	}
	for _, m := range provider.requests[0] {
		if len(m.ImageParts) == 1 && m.ImageParts[0].DataURL == "data:image/jpeg;base64,ZnJhbWU=" {
			return
		}
	}
	t.Fatal("resumed call did not show its frame")
}
