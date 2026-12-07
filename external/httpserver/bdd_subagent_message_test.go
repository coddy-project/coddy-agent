//go:build http

package httpserver

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"time"

	"github.com/EvilFreelancer/coddy-agent/internal/acp"
	"github.com/EvilFreelancer/coddy-agent/internal/agent"
	"github.com/EvilFreelancer/coddy-agent/internal/bgtask"
	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
)

type childMessageProviderKey struct{}

type childMessageCall struct {
	text  string
	tools []llm.ToolDefinition
	parts []llm.ImagePart
}

type childMessageProvider struct {
	calls   chan childMessageCall
	release chan struct{}
}

func (p childMessageProvider) Complete(ctx context.Context, msgs []llm.Message, tools []llm.ToolDefinition) (*llm.Response, error) {
	var text string
	var parts []llm.ImagePart
	for _, m := range msgs {
		if m.Role == llm.RoleUser && !strings.HasPrefix(m.Content, "<turn_context>") {
			text = m.Content
			parts = m.ImageParts
		}
	}
	select {
	case p.calls <- childMessageCall{text, tools, parts}:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	select {
	case <-p.release:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	return &llm.Response{Content: "child replied", StopReason: "end_turn"}, nil
}

func (p childMessageProvider) Stream(ctx context.Context, msgs []llm.Message, tools []llm.ToolDefinition, _ func(llm.StreamChunk)) (*llm.Response, error) {
	return p.Complete(ctx, msgs, tools)
}

func (s *subagentsHTTPState) startMessagingSubagent() error {
	return s.startMessagingSubagentNamed("explore", nil)
}

func (s *subagentsHTTPState) startMessagingSubagentNamed(name string, configure func(*config.Config)) error {
	if err := s.reset(); err != nil {
		return err
	}
	stream := false
	cfg := &config.Config{
		Paths:     config.Paths{Home: s.home, CWD: s.root},
		Providers: []config.ProviderConfig{{Name: "openai", Type: "openai", APIKey: "test"}},
		Models:    []config.ModelEntry{{Model: "openai/gpt-4o", MaxTokens: 100, Multimodal: true, Stream: &stream}},
		Agent:     config.Agent{Model: "openai/gpt-4o"},
	}
	if configure != nil {
		configure(cfg)
	}
	p := childMessageProvider{make(chan childMessageCall, 1), make(chan struct{}, 1)}
	s.messageProvider = p
	runner := func(ctx context.Context, st *session.State, prompt []acp.ContentBlock, sender acp.UpdateSender) (string, error) {
		if st.Subagent() == nil {
			return "", fmt.Errorf("unexpected general prompt")
		}
		loop := agent.NewAgent(cfg, st, sender, slog.Default())
		loop.SetSubagentRuntime(s.mgr)
		provider := p
		if v, ok := ctx.Value(childMessageProviderKey{}).(childMessageProvider); ok {
			provider = v
		}
		loop.SetProviderFactory(func(in llm.ProviderInput) (llm.Provider, error) {
			if in.Type == "acp" || in.Type == config.CursorProviderType {
				return llm.NewProvider(in)
			}
			return provider, nil
		})
		return loop.Run(ctx, prompt)
	}
	s.mgr = session.NewManager(cfg, noopSender{}, runner, slog.Default(), s.root, &session.FileStore{Root: s.sessRoot})
	s.srv = New(cfg, s.mgr, slog.Default(), s.root)
	s.ts = httptest.NewServer(s.srv.Handler())
	parent, err := s.mgr.HandleSessionNew(context.Background(), acp.SessionNewParams{CWD: s.root})
	if err != nil {
		return err
	}
	s.sessionID, s.messageChild = parent.SessionID, session.NewSessionID()
	if err := s.liveMessagingChild(s.sessionID, s.messageChild, name, ""); err != nil {
		return err
	}
	if err := s.waitForChildModel("initial task"); err != nil {
		return err
	}
	return s.readDirectMessageTranscript()
}

func (s *subagentsHTTPState) startNestedMessagingSubagent() error {
	if err := s.startMessagingSubagentNamed("crossreview", nil); err != nil {
		return err
	}
	// Keep the direct child and its task live as the grandchild's owner.
	parentID := s.messageChild
	s.messageChild = session.NewSessionID()
	s.messageProvider = childMessageProvider{make(chan childMessageCall, 1), make(chan struct{}, 1)}
	if err := s.liveMessagingChild(parentID, s.messageChild, "explore", ""); err != nil {
		return err
	}
	if err := s.waitForChildModel("initial task"); err != nil {
		return err
	}
	if task, err := s.mgr.OwnSubagentSteerTask(parentID, s.messageChild); err != nil || task != s.tasks[s.messageChild].taskID {
		return fmt.Errorf("immediate parent cannot find the live reviewer: %q, %v", task, err)
	}
	if _, err := s.mgr.OwnSubagentSteerTask(s.sessionID, s.messageChild); err == nil {
		return fmt.Errorf("root gained agent-tool steering of its grandchild")
	}
	return s.readDirectMessageTranscript()
}

func (s *subagentsHTTPState) nestedChildCannotBeResumed() error {
	if err := s.getMessages(s.messageChild); err != nil {
		return err
	}
	meta, _ := s.body["subagent"].(map[string]any)
	if s.status != http.StatusOK || s.body["readOnly"] != true || meta["directMessage"] != false {
		return fmt.Errorf("finished nested child must not offer a composer: %d %v", s.status, meta)
	}
	if err := s.sendChildMessage("do not resume"); err != nil {
		return err
	}
	if s.status != http.StatusConflict || !strings.Contains(fmt.Sprint(s.body), "original parent") {
		return fmt.Errorf("finished nested child unexpectedly accepted a message: %d %v", s.status, s.body)
	}
	return nil
}

func (s *subagentsHTTPState) liveMessagingChild(parentID, id, name, model string) error {
	pool := bgtask.Default()
	pool.SetSessionDir(parentID, s.sessionDir(parentID))
	ctx, cancel := context.WithCancel(context.Background())
	s.detachedStops = append(s.detachedStops, cancel)
	task, err := pool.Launch(bgtask.Spec{SessionID: parentID, Kind: bgtask.KindAgent, CWD: s.root, Agent: &bgtask.AgentInfo{Name: name, SessionID: id}}, func(taskID string, _ io.Writer) (bgtask.Handle, error) {
		_, err := s.mgr.CreateSubagentSession(ctx, session.SubagentSpec{ID: id, ParentSessionID: parentID, TaskID: taskID, Name: name, CWD: s.root, Mode: "agent", Tools: []string{"read"}, Depth: s.depthFor(parentID), SelectedModelID: model, PermissionMode: "ask"})
		if err != nil {
			return nil, err
		}
		h := newBDDAgentHandle()
		ctx := context.WithValue(ctx, childMessageProviderKey{}, s.messageProvider)
		go func() {
			defer h.finish()
			defer s.mgr.RetireSubagentSession(id)
			_, _ = s.mgr.RunSubagentTurn(ctx, id, []acp.ContentBlock{{Type: acp.ContentTypeText, Text: "initial task"}}, noopSender{})
		}()
		return h, nil
	})
	if err != nil {
		return err
	}
	s.children = append(s.children, id)
	s.tasks[id] = subagentTaskRef{parentID, task.ID}
	return nil
}

func (s *subagentsHTTPState) sendChildMessage(text string) error {
	body, _ := json.Marshal(map[string]string{"text": text})
	return s.do(http.MethodPost, "/coddy/sessions/"+s.messageChild+"/subagent-message", string(body))
}

func (s *subagentsHTTPState) waitForChildModel(text string) error {
	select {
	case call := <-s.messageProvider.calls:
		if !strings.Contains(call.text, text) {
			return fmt.Errorf("child model received %q, want %q", call.text, text)
		}
		for _, tool := range call.tools {
			if tool.Name == "run_command" || tool.Name == "spawn_agent" {
				return fmt.Errorf("child received unrestricted tool %q", tool.Name)
			}
		}
		return nil
	case <-time.After(5 * time.Second):
		return fmt.Errorf("child model did not receive %q", text)
	}
}

func (s *subagentsHTTPState) childReceivesSteering(text string) error {
	if err := s.checkChildMessage("steered"); err != nil {
		return err
	}
	s.messageProvider.release <- struct{}{}
	return s.waitForChildModel(text)
}

func (s *subagentsHTTPState) checkChildMessage(status string) error {
	if s.status != http.StatusAccepted || s.body["status"] != status || s.body["session_id"] != s.messageChild ||
		(status == "steered" && s.body["task_id"] != s.tasks[s.messageChild].taskID) {
		return fmt.Errorf("child message answered %d: %v", s.status, s.body)
	}
	return nil
}

func (s *subagentsHTTPState) finishMessagingSubagent() error {
	s.messageProvider.release <- struct{}{}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	ref := s.tasks[s.messageChild]
	task, err := bgtask.Default().Wait(ctx, ref.parentID, ref.taskID, 0)
	if err != nil {
		return err
	}
	if task.Status != bgtask.StatusSucceeded {
		return fmt.Errorf("child task did not succeed: %v", task)
	}
	return nil
}

func (s *subagentsHTTPState) readDirectMessageTranscript() error {
	if err := s.getMessages(s.messageChild); err != nil {
		return err
	}
	meta, _ := s.body["subagent"].(map[string]any)
	if s.status != http.StatusOK || s.body["readOnly"] != true || meta["directMessage"] != true || meta["parentSessionId"] != s.tasks[s.messageChild].parentID || meta["taskId"] != s.tasks[s.messageChild].taskID {
		return fmt.Errorf("child transcript: status %d, readOnly %v, directMessage %v", s.status, s.body["readOnly"], meta["directMessage"])
	}
	return nil
}

func (s *subagentsHTTPState) childResumesWith(text string) error {
	if err := s.checkChildMessage("resumed"); err != nil {
		return err
	}
	id, _ := s.body["task_id"].(string)
	if id == "" || id == s.tasks[s.messageChild].taskID {
		return fmt.Errorf("resume did not create a new run: %v", s.body)
	}
	s.tasks[s.messageChild] = subagentTaskRef{s.sessionID, id}
	if err := s.waitForChildModel(text); err != nil {
		return err
	}
	if err := s.finishMessagingSubagent(); err != nil {
		return err
	}
	if err := s.readDirectMessageTranscript(); err != nil {
		return err
	}
	for _, text := range []string{"initial task", "adjust your work", text} {
		if err := s.messagesContain(text); err != nil {
			return err
		}
	}
	return nil
}

const childMessagePNG = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAIAAACQd1PeAAAADElEQVR4nGNoYGwAAAIGAQKj8IwnAAAAAElFTkSuQmCC"

func (s *subagentsHTTPState) sendChildAttachment(kind string) error {
	body := `{"attachments":[{"name":"pixel.png","mimeType":"image/png","data":"` + childMessagePNG + `"}]}`
	if kind == "file" {
		body = `{"text":"read the file","attachments":[{"name":"note.txt","mimeType":"text/plain","data":"aGVsbG8="}]}`
	}
	return s.do(http.MethodPost, "/coddy/sessions/"+s.messageChild+"/subagent-message", body)
}

func (s *subagentsHTTPState) childReceivesAttachment(status string) error {
	if err := s.checkChildMessage(status); err != nil {
		return err
	}
	ref := s.tasks[s.messageChild]
	id, _ := s.body["task_id"].(string)
	if id == "" || (id == ref.taskID) != (status == "steered") {
		return fmt.Errorf("unexpected task id: %v", s.body)
	}
	if status == "steered" {
		s.messageProvider.release <- struct{}{}
	} else {
		s.tasks[s.messageChild] = subagentTaskRef{s.sessionID, id}
	}
	select {
	case call := <-s.messageProvider.calls:
		if len(call.parts) != 1 {
			return fmt.Errorf("child received %d parts: %q", len(call.parts), call.text)
		}
		p := call.parts[0]
		if status == "steered" && p.DataURL != "data:image/png;base64,"+childMessagePNG {
			return fmt.Errorf("child did not receive image bytes: %+v", p)
		}
		if status == "resumed" && (!strings.Contains(call.text, "read the file") || !strings.Contains(call.text, p.FilePath)) {
			return fmt.Errorf("file is not usable in the prompt: %q", call.text)
		}
		data, err := os.ReadFile(p.FilePath)
		if err != nil || len(data) == 0 || (status == "resumed" && string(data) != "hello") {
			return fmt.Errorf("asset not saved: %q, %v", data, err)
		}
		return nil
	case <-time.After(5 * time.Second):
		return fmt.Errorf("child model did not receive attachment")
	}
}

func (s *subagentsHTTPState) parentSteersMessagingChild() error {
	if _, err := s.mgr.OwnSubagentSteerTask("sess_unrelated", s.messageChild); err == nil {
		return fmt.Errorf("non-parent steered the child")
	}
	row, err := s.mgr.SteerOwnSubagentTurn(s.sessionID, s.messageChild, s.tasks[s.messageChild].taskID, "parent steer", nil)
	if err != nil || row.ID == "" {
		return fmt.Errorf("parent steer failed: %v", err)
	}
	s.messageProvider.release <- struct{}{}
	return s.waitForChildModel("parent steer")
}

func (s *subagentsHTTPState) finishedChildCannotBeSteered() error {
	if _, err := s.mgr.SteerOwnSubagentTurn(s.sessionID, s.messageChild, s.tasks[s.messageChild].taskID, "must not resume", nil); err == nil {
		return fmt.Errorf("finished child accepted live steer")
	}
	return nil
}
