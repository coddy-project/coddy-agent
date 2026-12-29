//go:build computeruse && linux && !android

package computeruse_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cucumber/godog"

	"github.com/EvilFreelancer/coddy-agent/external/computeruse"
	"github.com/EvilFreelancer/coddy-agent/internal/acp"
	"github.com/EvilFreelancer/coddy-agent/internal/agent"
	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
)

type desktopClient struct{}

func (desktopClient) SendSessionUpdate(string, any) error { return nil }
func (desktopClient) RequestPermission(context.Context, acp.PermissionRequestParams) (*acp.PermissionResult, error) {
	return &acp.PermissionResult{Outcome: "allow", OptionID: "allow"}, nil
}
func (desktopClient) RequestQuestion(context.Context, acp.QuestionRequestParams) (*acp.QuestionResult, error) {
	return nil, errors.New("unexpected question")
}

type desktopModel struct {
	call       llm.ToolCall
	sent, seen bool
}

func (*desktopModel) Complete(context.Context, []llm.Message, []llm.ToolDefinition) (*llm.Response, error) {
	return nil, errors.New("unexpected completion")
}
func (p *desktopModel) Stream(_ context.Context, msgs []llm.Message, _ []llm.ToolDefinition, emit func(llm.StreamChunk)) (*llm.Response, error) {
	for _, m := range msgs {
		for _, part := range m.ImageParts {
			if !p.sent || p.seen || !strings.HasPrefix(part.DataURL, "data:image/png;base64,") {
				return nil, errors.New("unexpected or stale desktop frame")
			}
			p.seen = true
		}
	}
	if !p.sent {
		p.sent = true
		emit(llm.StreamChunk{ToolCall: &p.call})
		return &llm.Response{ToolCalls: []llm.ToolCall{p.call}, StopReason: "tool_use"}, nil
	}
	emit(llm.StreamChunk{TextDelta: "done"})
	return &llm.Response{Content: "done", StopReason: "end_turn"}, nil
}

func TestWaylandChat(t *testing.T) {
	t.Setenv("WAYLAND_DISPLAY", "fake")
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", "")
	t.Setenv("HOME", t.TempDir())
	t.Setenv("CODDY_HOME", t.TempDir())
	cfg := &config.Config{
		Paths:       config.Paths{Home: os.Getenv("CODDY_HOME"), CWD: t.TempDir()},
		Providers:   []config.ProviderConfig{{Name: "fake", Type: "openai", APIKey: "test"}},
		Models:      []config.ModelEntry{{Model: "fake/model", Multimodal: true}},
		Agent:       config.Agent{Model: "fake/model"},
		ComputerUse: config.DefaultComputerUseConfig(),
	}
	cfg.ComputerUse.Enable = true
	m := session.NewManager(cfg, desktopClient{}, nil, slog.Default(), cfg.Paths.CWD, &session.FileStore{Root: t.TempDir()})
	defer m.CloseMCP()
	st, err := m.EnsureHTTPSession(t.Context(), session.NewSessionID(), cfg.Paths.CWD)
	if err != nil {
		t.Fatal(err)
	}
	run := func(call llm.ToolCall) error {
		p := &desktopModel{call: call}
		a := agent.NewAgent(cfg, st, desktopClient{}, nil)
		a.SetProviderFactory(func(llm.ProviderInput) (llm.Provider, error) { return p, nil })
		if _, err := a.Run(t.Context(), []acp.ContentBlock{{Type: "text", Text: "look"}}); err != nil {
			return err
		}
		if !p.seen {
			return fmt.Errorf("%s did not deliver a frame", call.Name)
		}
		for _, msg := range st.GetMessages() {
			if len(msg.ImageParts) > 0 {
				return errors.New("frame in history")
			}
		}
		return nil
	}
	var verify func() error
	suite := godog.TestSuite{Options: &godog.Options{Format: "progress", Paths: []string{"../../features/wayland_chat.feature"}, TestingT: t}, ScenarioInitializer: func(s *godog.ScenarioContext) {
		s.Step(`^a chat with an approved Wayland monitor$`, func() error {
			ctx, err := st.DesktopContext(t.Context(), st.ID)
			if err != nil {
				return err
			}
			verify = computeruse.UseTestPortal(t, ctx)
			return nil
		})
		s.Step(`^one script reads twice and releases the desktop$`, func() error {
			return run(llm.ToolCall{ID: "script", Name: "run_evals_tool", InputJSON: `{"computer_use":true,"max_actions":2,"code":"await computer.screenshot(); return await computer.screenshot()"}`})
		})
		s.Step(`^the next turn reads the desktop in a new call$`, func() error {
			return run(llm.ToolCall{ID: "direct", Name: "computer_use", InputJSON: `{"action":"screenshot"}`})
		})
		s.Step(`^the chat uses one portal and one stream until it closes$`, func() error {
			dir := st.GetPersistedSessionDir()
			m.ForgetLiveSession(st.ID)
			if err := verify(); err != nil {
				return err
			}
			return filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
				if err != nil || d.IsDir() {
					return err
				}
				data, err := os.ReadFile(path)
				if err != nil {
					return err
				}
				if bytes.Contains(data, []byte("\x89PNG")) || bytes.Contains(data, []byte("iVBORw0KGgo")) {
					return fmt.Errorf("frame saved in %s", path)
				}
				return nil
			})
		})
	}}
	if suite.Run() != 0 {
		t.Fatal("Wayland chat scenario failed")
	}
}
