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
	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/extensions"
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
	mu         sync.Mutex
	home       string
	root       string
	runtime    *Runtime
	answer     string
	prompt     string
	cancel     context.CancelFunc
	done       chan error
	lastSend   map[string]json.RawMessage
	sessionIDs []string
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
