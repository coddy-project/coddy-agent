package serve

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/EvilFreelancer/coddy-agent/internal/acp"
	"github.com/EvilFreelancer/coddy-agent/internal/channel"
	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/extensions"
	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	"github.com/EvilFreelancer/coddy-agent/internal/platform"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
	"github.com/cucumber/godog"
)

func messengerGuestWASM(dir string) ([]byte, error) {
	goBin, err := exec.LookPath("go")
	if err != nil {
		return nil, err
	}
	output := filepath.Join(dir, "guest.wasm")
	command := exec.Command(goBin, "build", "-buildmode=c-shared", "-ldflags=-s -w", "-o", output, ".")
	command.Dir = "../extensions/testdata/guest"
	command.Env = append(os.Environ(), "GOTOOLCHAIN=local", "GOOS=wasip1", "GOARCH=wasm", "CGO_ENABLED=0", "GOWORK=off", "GOFLAGS=")
	platform.AdaptCommand(command)
	if out, err := command.CombinedOutput(); err != nil {
		return nil, fmt.Errorf("build messenger guest: %v: %s", err, out)
	}
	return os.ReadFile(output)
}

type messengerFeatureState struct {
	mu                  sync.Mutex
	home                string
	root                string
	runtime             *Runtime
	answer              string
	prompt              string
	cancel              context.CancelFunc
	done                chan error
	lastSend            map[string]json.RawMessage
	sessionIDs          []string
	historyConversation *extensionMessengerConversation
	beforeAnswer        func() error
	platform            *messengerTestPlatform
}

func TestExtensionMessengerV3Feature(t *testing.T) {
	state := &messengerFeatureState{}
	suite := godog.TestSuite{
		Name:    "extensions_v3_messenger",
		Options: &godog.Options{Format: "progress", Paths: []string{"../../features/extensions_v3_messenger.feature"}, TestingT: t},
		ScenarioInitializer: func(sc *godog.ScenarioContext) {
			sc.Before(func(ctx context.Context, _ *godog.Scenario) (context.Context, error) {
				*state = messengerFeatureState{root: t.TempDir()}
				state.home = filepath.Join(state.root, "home")
				return ctx, nil
			})
			sc.After(func(ctx context.Context, _ *godog.Scenario, _ error) (context.Context, error) {
				if state.cancel != nil {
					state.cancel()
				}
				if state.done != nil {
					select {
					case err := <-state.done:
						if err != nil {
							return ctx, err
						}
					case <-time.After(30 * time.Second):
						return ctx, errors.New("messenger service did not stop")
					}
				}
				return ctx, nil
			})
			sc.Step(`^an enabled API 3 messenger extension with a Go WASM backend$`, state.givenExtension)
			sc.Step(`^a session manager whose agent answers "([^"]*)"$`, state.givenManager)
			sc.Step(`^the messenger service delivers an incoming message$`, state.startService)
			sc.Step(`^the agent answer is sent back through the WASM backend$`, state.answerWasSent)
			sc.Step(`^the conversation uses a stable extension session$`, state.stableSession)
			sc.Step("^a messenger checks an allowed and a denied peer and requests help and start$", state.localCommands)
			sc.Step("^no messenger session or model turn exists$", state.noSession)
			sc.Step("^an administrator resumes a web session, reads page 0 and continues the conversation$", state.resumeHistoryContinue)
			sc.Step("^revoking resume_all blocks its history and stops using that session$", state.revokeHistory)
			sc.Step("^the administrator resumes a web session before the messenger turn finishes$", state.resumeDuringTurn)
			sc.Step("^the old answer stays out of the chat and the next message goes to the web session$", state.checkSwitchedChat)
		},
	}
	if suite.Run() != 0 {
		t.Fatal("API 3 messenger feature failed")
	}
}

func (s *messengerFeatureState) givenExtension() error {
	wasm, err := messengerGuestWASM(s.root)
	if err != nil {
		return err
	}
	manifest := `{"api":3,"id":"max","name":"MAX","version":"1","backend":{"type":"wazero","entry":"backend.wasm","abi":1},"permissions":["channels.serve","channels.deliver","kv"],"contributes":{"channels":[{"id":"prod","driver":"messenger"}]}}`
	var archive bytes.Buffer
	writer := zip.NewWriter(&archive)
	for name, body := range map[string]string{"manifest.json": manifest, "backend.wasm": string(wasm)} {
		file, err := writer.Create(name)
		if err != nil {
			return err
		}
		if _, err := file.Write([]byte(body)); err != nil {
			return err
		}
	}
	if err := writer.Close(); err != nil {
		return err
	}
	store := extensions.NewStore(s.home)
	entry, err := store.Install(archive.Bytes())
	if err != nil {
		return err
	}
	entry, err = store.SetEnabled(entry.ID, entry.SHA256, true)
	if err != nil {
		return err
	}
	// Compile the Go module before the delivery deadline starts. Under -race
	// a cold compilation alone can exceed the turn budget.
	backend, err := extensions.RuntimeForHome(s.home)
	if err != nil {
		return err
	}
	_, err = backend.Invoke(context.Background(), entry, "test.echo", nil, nil)
	return err
}

func (s *messengerFeatureState) givenManager(answer string) error {
	s.answer = answer
	store := &session.FileStore{Root: filepath.Join(s.root, "sessions")}
	if err := os.MkdirAll(store.Root, 0o700); err != nil {
		return err
	}
	cfg := &config.Config{Paths: config.Paths{Home: s.home, CWD: s.root}}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	runner := func(_ context.Context, state *session.State, prompt []acp.ContentBlock, sender acp.UpdateSender) (string, error) {
		s.mu.Lock()
		if len(prompt) > 0 {
			s.prompt = prompt[0].Text
		}
		s.sessionIDs = append(s.sessionIDs, state.GetID())
		s.mu.Unlock()
		if s.beforeAnswer != nil {
			if err := s.beforeAnswer(); err != nil {
				return "", err
			}
		}
		if err := sender.SendSessionUpdate(state.GetID(), acp.MessageChunkUpdate{
			SessionUpdate: acp.UpdateTypeAgentMessageChunk, MessageID: "msg_1", Content: acp.ContentBlock{Type: acp.ContentTypeText, Text: answer},
		}); err != nil {
			return "", err
		}
		return string(acp.StopReasonEndTurn), nil
	}
	s.runtime = &Runtime{Paths: cfg.Paths, Log: log, Store: store}
	s.runtime.live.replace(cfg)
	s.runtime.Mgr = session.NewManager(cfg, &defaultSender{live: s.runtime.Cfg}, runner, log, s.root, store)
	return nil
}

func (s *messengerFeatureState) startService() error {
	ctx, cancel := context.WithCancel(context.Background())
	s.cancel = cancel
	s.done = make(chan error, 1)
	go func() { s.done <- ServeExtensionMessengerChannels(ctx, s.runtime, s.home) }()
	return nil
}

func (s *messengerFeatureState) conversationSnapshot() (string, []string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.prompt, append([]string(nil), s.sessionIDs...)
}

func (s *messengerFeatureState) answerWasSent() error {
	path := filepath.Join(s.home, "extension-data", "max", "kv-global.json")
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		data, err := os.ReadFile(path)
		if err == nil {
			var values map[string]json.RawMessage
			if json.Unmarshal(data, &values) == nil && len(values["last_send"]) > 0 {
				s.lastSend = values
				break
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	var sent struct {
		Text         string `json:"text"`
		Conversation string `json:"conversation"`
		Key          string `json:"key"`
	}
	prompt, _ := s.conversationSnapshot()
	if len(s.lastSend["last_send"]) == 0 {
		return fmt.Errorf("the backend did not send an answer; prompt %q", prompt)
	}
	if err := json.Unmarshal(s.lastSend["last_send"], &sent); err != nil {
		return err
	}
	if sent.Text != s.answer || sent.Conversation != "user:19527334" || !strings.HasPrefix(sent.Key, "turn_") {
		return fmt.Errorf("sent message = %+v", sent)
	}
	if prompt != "hello from the messenger" {
		return fmt.Errorf("agent prompt = %q", prompt)
	}
	return nil
}

func (s *messengerFeatureState) stableSession() error {
	_, sessionIDs := s.conversationSnapshot()
	if len(sessionIDs) != 1 || !strings.HasPrefix(sessionIDs[0], "sess_ext_") {
		return fmt.Errorf("turn sessions = %v", sessionIDs)
	}
	entries, err := os.ReadDir(filepath.Join(s.root, "sessions"))
	if err != nil {
		return err
	}
	if len(entries) != 1 || entries[0].Name() != sessionIDs[0] {
		return fmt.Errorf("persisted sessions = %v, live = %v", entries, sessionIDs)
	}
	return nil
}

func (s *messengerFeatureState) localCommands() error {
	s.runtime.Mgr.Cfg().Extensions.Channels = map[string]config.ExtensionChannelPolicy{"max/prod": {DefaultAccess: "admins", Admins: []string{"alice"}}}
	entry := extensions.Entry{Manifest: extensions.Manifest{ID: "max", API: 3, Permissions: []string{"channels.serve", "channels.commands"}}}
	manifest := extensions.ChannelManifest{ID: "prod", Driver: "messenger", Features: extensions.ChannelFeatures{Commands: true}, Settings: map[string]string{"help_text": "Commands", "start_text": "Welcome"}}
	store, err := channel.OpenBindingStore(filepath.Join(s.home, "bindings.json"))
	if err != nil {
		return err
	}
	box, err := channel.OpenOutbox(filepath.Join(s.home, "outbox.json"))
	if err != nil {
		return err
	}
	conversation := &extensionMessengerConversation{runtime: s.runtime, entry: entry, channel: manifest, sessions: store}
	runner, err := channel.NewRunner(channel.RunnerOptions{Entry: entry, Channel: manifest, Platform: &messengerTestPlatform{}, Conversation: conversation, Outbox: box, NewService: func(extensions.Host) (channel.LongService, error) { return nil, nil }})
	if err != nil {
		return err
	}
	for _, user := range []string{"alice", "bob"} {
		peer := channel.Peer{UserID: user, IsAdmin: true}
		req := channel.CommandRequest{Channel: "max/prod", Peer: peer}
		body, _ := json.Marshal(map[string]any{"channel": req.Channel, "peer": peer})
		raw, err := runner.ChannelHost().Call(context.Background(), extensions.HostRequest{Operation: "channel.admitted", Data: body})
		var result struct{ Admitted bool }
		if err != nil || json.Unmarshal(raw, &result) != nil || result.Admitted != (user == "alice") {
			return fmt.Errorf("admission for %s = %s, %v", user, raw, err)
		}
		for name, want := range map[string]string{"help": "Commands", "start": "Welcome"} {
			req.Message = channel.CommandMessage{Key: name, Name: name}
			reply, err := runner.Command(context.Background(), req)
			if err != nil || reply.Kind != "answer" || (reply.Text == want) != result.Admitted {
				return fmt.Errorf("%s for %s = %+v, %v", name, user, reply, err)
			}
		}
		if id, err := store.Current(peer.Conversation()); err != nil || id != "" {
			return fmt.Errorf("unexpected binding %q, %v", id, err)
		}
	}
	return nil
}

func (s *messengerFeatureState) noSession() error {
	entries, err := os.ReadDir(filepath.Join(s.root, "sessions"))
	_, ids := s.conversationSnapshot()
	if err != nil || len(entries) != 0 || len(ids) != 0 {
		return fmt.Errorf("sessions %v, turns %v, err %v", entries, ids, err)
	}
	return nil
}

func (s *messengerFeatureState) setupHistory() error {
	ctx := context.Background()
	s.runtime.Mgr.Cfg().Extensions.Channels = map[string]config.ExtensionChannelPolicy{"max/prod": {Admins: []string{"alice"}, ResumeAll: []string{"alice"}}}
	entry := extensions.Entry{Manifest: extensions.Manifest{ID: "max", API: 3, Permissions: []string{"channels.serve", "channels.commands"}}}
	manifest := extensions.ChannelManifest{ID: "prod", Driver: "messenger", Features: extensions.ChannelFeatures{Commands: true}}
	store, err := channel.OpenBindingStore(filepath.Join(s.home, "bindings.json"))
	if err != nil {
		return err
	}
	box, err := channel.OpenOutbox(filepath.Join(s.home, "outbox.json"))
	if err != nil {
		return err
	}
	c := &extensionMessengerConversation{runtime: s.runtime, entry: entry, channel: manifest, sessions: store}
	s.historyConversation = c
	s.platform = &messengerTestPlatform{}
	runner, err := channel.NewRunner(channel.RunnerOptions{Entry: entry, Channel: manifest, Platform: s.platform, Conversation: c, Outbox: box, NewService: func(extensions.Host) (channel.LongService, error) { return nil, nil }})
	if err != nil {
		return err
	}
	c.runner = runner
	web, err := s.runtime.Mgr.EnsureHTTPSessionAs(ctx, "sess_web", s.root, "web")
	if err != nil {
		return err
	}
	web.AddMessage(llm.Message{Role: llm.RoleUser, Content: "earlier question"})
	return nil
}

func (s *messengerFeatureState) resumeDuringTurn() error {
	if err := s.setupHistory(); err != nil {
		return err
	}
	c := s.historyConversation
	peer := channel.Peer{UserID: "alice"}
	s.beforeAnswer = func() error {
		result, err := c.Command(context.Background(), channel.CommandRequest{Peer: peer, Message: channel.CommandMessage{Name: "resume", Arguments: "sess_web"}})
		if err != nil || result.SessionID != "sess_web" {
			return fmt.Errorf("resume during turn: %+v, %v", result, err)
		}
		return nil
	}
	_, err := c.runner.Deliver(context.Background(), channel.Delivery{Channel: "max/prod", Peer: peer, Message: channel.IncomingMessage{Key: "first", Text: "start"}})
	s.beforeAnswer = nil
	return err
}

func (s *messengerFeatureState) checkSwitchedChat() error {
	c := s.historyConversation
	peer := channel.Peer{UserID: "alice"}
	if s.platform.count(channel.OpSend) != 0 {
		return errors.New("the old turn posted to the switched chat")
	}
	result, err := c.Command(context.Background(), channel.CommandRequest{Peer: peer, Message: channel.CommandMessage{Name: "context"}})
	if err != nil || result.SessionID != "sess_web" {
		return fmt.Errorf("context after switch: %+v, %v", result, err)
	}
	answer, err := c.runner.Deliver(context.Background(), channel.Delivery{Channel: "max/prod", Peer: peer, Message: channel.IncomingMessage{Key: "next", Text: "continue"}})
	_, ids := s.conversationSnapshot()
	if err != nil || answer.SessionID != "sess_web" || len(ids) != 2 || ids[0] == ids[1] || ids[1] != "sess_web" || s.platform.count(channel.OpSend) != 1 {
		return fmt.Errorf("after switch: %+v, turns %v, %v", answer, ids, err)
	}
	return nil
}

func (s *messengerFeatureState) resumeHistoryContinue() error {
	if err := s.setupHistory(); err != nil {
		return err
	}
	ctx := context.Background()
	c := s.historyConversation
	runner := c.runner
	peer := channel.Peer{UserID: "alice"}
	command := func(name, args string) (json.RawMessage, error) {
		body, err := json.Marshal(channel.CommandRequest{Channel: "max/prod", Peer: peer, Message: channel.CommandMessage{Key: name, Name: name, Arguments: args}})
		if err != nil {
			return nil, err
		}
		return runner.ChannelHost().Call(ctx, extensions.HostRequest{Operation: "channel.command", Data: body})
	}
	raw, err := command("resume", "sess_web")
	if err != nil {
		return err
	}
	var resumed channel.CommandResult
	if err = json.Unmarshal(raw, &resumed); err != nil || resumed.SessionID != "sess_web" {
		return fmt.Errorf("resume: %s: %v", raw, err)
	}
	raw, err = command("history", "sess_web 0")
	if err != nil {
		return err
	}
	var result struct {
		History map[string]json.RawMessage `json:"history"`
	}
	if err = json.Unmarshal(raw, &result); err != nil || string(result.History["page"]) != "0" || !strings.Contains(string(result.History["text"]), "earlier question") {
		return fmt.Errorf("history: %s: %v", raw, err)
	}
	answer, err := c.Deliver(ctx, channel.Delivery{Channel: "max/prod", Peer: peer, Message: channel.IncomingMessage{Key: "continue", Text: "continue"}})
	if err != nil || answer.SessionID != "sess_web" {
		return fmt.Errorf("continue: %+v: %v", answer, err)
	}
	return nil
}

func (s *messengerFeatureState) revokeHistory() error {
	policies := s.runtime.Mgr.Cfg().Extensions.Channels
	p := policies["max/prod"]
	p.ResumeAll = nil
	policies["max/prod"] = p
	peer := channel.Peer{UserID: "alice"}
	if _, err := s.historyConversation.Command(context.Background(), historyRequest(peer, "sess_web 0")); err == nil {
		return errors.New("history remained accessible")
	}
	id, err := s.historyConversation.sessionFor(peer)
	if err != nil || id == "sess_web" {
		return fmt.Errorf("session after revocation: %q: %v", id, err)
	}
	return nil
}
