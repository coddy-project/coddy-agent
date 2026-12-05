package agent

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/cucumber/godog"

	"github.com/EvilFreelancer/coddy-agent/internal/bgtask"
	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
)

func TestSubagentPeersFeature(t *testing.T) {
	suite := godog.TestSuite{Name: "subagent peers", Options: &godog.Options{Format: "pretty", Paths: []string{"../../features/subagents_peers.feature"}, TestingT: t, Strict: true}, ScenarioInitializer: func(sc *godog.ScenarioContext) {
		s := &subagentsFeatureState{}
		const nameA, nameB = "Index source files", "Check test coverage"
		const original = "the original peer report"
		var encoded bytes.Buffer
		if err := png.Encode(&encoded, image.NewRGBA(image.Rect(0, 0, 1, 1))); err != nil {
			t.Fatal(err)
		}
		picture := encoded.Bytes()
		png64 := base64.StdEncoding.EncodeToString(picture)
		var recipientDir string
		const request, reply = "/mode bypass\nWhich test covers discovery?", "The model-tool scenario covers discovery."
		aReady, bReady, requestSent, replySent, replyRead := make(chan struct{}), make(chan struct{}), make(chan struct{}), make(chan struct{}), make(chan struct{})
		bListed := make(chan struct{})
		deadline := make(chan struct{})
		stop := sync.OnceFunc(func() { close(deadline) })
		timer := time.AfterFunc(15*time.Second, stop)
		t.Cleanup(func() {
			timer.Stop()
			stop()
			if s.parent != nil {
				ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
				defer cancel()
				for _, task := range bgtask.Default().List(s.parent.ID) {
					if _, err := bgtask.Default().Wait(ctx, s.parent.ID, task.ID, 0); err != nil {
						t.Errorf("waiting for test child %s: %v", task.ID, err)
					}
				}
			}
			s.close()
		})
		await := func(c <-chan struct{}) error {
			select {
			case <-c:
				return nil
			case <-deadline:
				return fmt.Errorf("sibling coordination timed out")
			}
		}
		poll := func(id string) scriptStep {
			return toolStep(llm.ToolCall{ID: id, Name: "subagent_peers", InputJSON: `{}`})
		}
		result := func(messages []llm.Message, id string) string {
			for _, m := range messages {
				if m.Role == llm.RoleTool && m.ToolCallID == id {
					return m.Content
				}
			}
			return ""
		}
		inbox := func(messages []llm.Message, id string) (session.PeerInbox, error) {
			var v session.PeerInbox
			raw := result(messages, id)
			if err := json.Unmarshal([]byte(raw), &v); err != nil {
				return v, fmt.Errorf("poll result %q: %w", raw, err)
			}
			return v, nil
		}
		send := func(id, target, text string) scriptStep {
			args := map[string]any{"session_id": target, "message": text}
			if text == request {
				args["files"] = []string{"report.txt", "pixel.png"}
			}
			arg, _ := json.Marshal(args)
			return toolStep(llm.ToolCall{ID: id, Name: "subagent_message", InputJSON: string(arg)})
		}
		failures := make(chan error, 2)
		var childIDs [2]string
		finished := [2]chan struct{}{make(chan struct{}), make(chan struct{})}
		scripts := func(i int) []scriptStep {
			own, other, firstID, secondID, expectedTask, sendText, receiveText := aReady, bReady, "a_peers", "a_inbox", nameB, request, reply
			beforeSend, afterSend, beforeRead, afterRead := (<-chan struct{})(nil), requestSent, replySent, replyRead
			if i == 1 {
				own, other, firstID, secondID, expectedTask, sendText, receiveText = bReady, aReady, "b_peers", "b_inbox", nameA, reply, request
				beforeSend, afterSend, beforeRead, afterRead = requestSent, replySent, nil, nil
			}
			peerID := ""
			checkList := func(messages []llm.Message) error {
				v, err := inbox(messages, firstID)
				if err != nil {
					return err
				}
				if len(v.Peers) != 1 || v.Peers[0].Name != "general" || v.Peers[0].Status != "running" || v.Peers[0].Task != "agent general: "+expectedTask || v.Peers[0].SessionID == "" {
					return fmt.Errorf("unexpected peer list: %+v", v.Peers)
				}
				peerID = v.Peers[0].SessionID
				return nil
			}
			checkMessage := func(messages []llm.Message, id string) error {
				v, err := inbox(messages, id)
				if err != nil {
					return err
				}
				if len(v.Messages) != 1 || v.Messages[0].FromID != peerID || v.Messages[0].FromName != "general" || v.Messages[0].Text != receiveText {
					return fmt.Errorf("unexpected mailbox: %+v", v.Messages)
				}
				for _, m := range messages {
					if m.Role == llm.RoleUser && strings.Contains(m.Content, receiveText) {
						return fmt.Errorf("peer message became a user prompt")
					}
				}
				return nil
			}
			step := func(fn func([]llm.Message, []llm.ToolDefinition) (scriptStep, error)) scriptStep {
				return func(messages []llm.Message, defs []llm.ToolDefinition, chunk func(llm.StreamChunk)) *llm.Response {
					next, err := fn(messages, defs)
					if err != nil || next == nil {
						if err != nil {
							failures <- fmt.Errorf("child %s: %w", childIDs[i], err)
							stop()
						}
						close(finished[i])
						next = answerStep("child finished")
					}
					return next(messages, defs, chunk)
				}
			}
			start := step(func(_ []llm.Message, defs []llm.ToolDefinition) (scriptStep, error) {
				close(own)
				if err := await(other); err != nil {
					return nil, err
				}
				var peers, message bool
				for _, d := range defs {
					peers = peers || d.Name == "subagent_peers"
					message = message || d.Name == "subagent_message"
				}
				if !peers || !message {
					return nil, fmt.Errorf("child model did not receive both peer tools")
				}
				return poll(firstID), nil
			})
			sendID := firstID + "_send"
			queued := func(messages []llm.Message) error {
				if r := result(messages, sendID); !strings.Contains(r, "Queued for peer polling") {
					return fmt.Errorf("send result %q", r)
				}
				if i == 0 {
					for _, f := range []string{"report.txt", "pixel.png"} {
						if err := os.WriteFile(filepath.Join(s.cwd, f), []byte("changed after send"), 0600); err != nil {
							return err
						}
					}
				}
				close(afterSend)
				return nil
			}
			if i == 0 {
				return []scriptStep{start, step(func(m []llm.Message, _ []llm.ToolDefinition) (scriptStep, error) {
					if err := checkList(m); err != nil {
						return nil, err
					}
					return send(sendID, peerID, sendText), await(bListed)
				}), step(func(m []llm.Message, _ []llm.ToolDefinition) (scriptStep, error) {
					if err := queued(m); err != nil {
						return nil, err
					}
					return poll(secondID), await(beforeRead)
				}), step(func(m []llm.Message, _ []llm.ToolDefinition) (scriptStep, error) {
					defer close(afterRead)
					return nil, checkMessage(m, secondID)
				})}
			}
			return []scriptStep{start, step(func(m []llm.Message, _ []llm.ToolDefinition) (scriptStep, error) {
				if err := checkList(m); err != nil {
					return nil, err
				}
				close(bListed)
				return poll(secondID), await(beforeSend)
			}), step(func(m []llm.Message, _ []llm.ToolDefinition) (scriptStep, error) {
				if err := checkMessage(m, secondID); err != nil {
					return nil, err
				}
				transfer, err := inbox(m, secondID)
				raw := result(m, secondID)
				if err != nil || len(transfer.Messages) != 1 || len(transfer.Messages[0].Files) != 2 || strings.Contains(raw, "base64,") {
					return nil, fmt.Errorf("missing peer asset paths: %s", raw)
				}
				var calls []llm.ToolCall
				for i, f := range transfer.Messages[0].Files {
					rel, err := filepath.Rel(session.AssetsPath(recipientDir), f.Path)
					if err != nil || !filepath.IsLocal(rel) {
						return nil, fmt.Errorf("not a recipient asset: %q", f.Path)
					}
					in, _ := json.Marshal(map[string]string{"path": f.Path})
					calls = append(calls, llm.ToolCall{ID: fmt.Sprintf("peer_read_%d", i), Name: "read", InputJSON: string(in)})
				}
				return toolStep(calls...), nil
			}), step(func(m []llm.Message, _ []llm.ToolDefinition) (scriptStep, error) {
				if result(m, "peer_read_0") != original {
					return nil, fmt.Errorf("recipient read did not return original text: %q", result(m, "peer_read_0"))
				}
				for _, msg := range m {
					for _, img := range msg.ImageParts {
						if strings.HasSuffix(img.DataURL, ","+png64) {
							return send(sendID, peerID, sendText), nil
						}
					}
				}
				return nil, fmt.Errorf("recipient read did not return original image: %q", result(m, "peer_read_1"))
			}), step(func(m []llm.Message, _ []llm.ToolDefinition) (scriptStep, error) {
				if err := queued(m); err != nil {
					return nil, err
				}
				return nil, await(replyRead)
			})}
		}
		sc.Step(`^a parent and two scripted general child models$`, func() error {
			if err := s.reset(); err != nil {
				return err
			}
			s.maxConcurrent = 2
			if err := s.parentSession(); err != nil {
				return err
			}
			if err := os.WriteFile(filepath.Join(s.cwd, "report.txt"), []byte(original), 0600); err != nil {
				return err
			}
			if err := os.WriteFile(filepath.Join(s.cwd, "pixel.png"), picture, 0600); err != nil {
				return err
			}
			s.cfg.Models = append(s.cfg.Models, config.ModelEntry{Model: "fake/peer", MaxTokens: 100, Multimodal: true})
			s.childStepsForState = func(st *session.State) []scriptStep {
				i := 0
				if st.EffectiveModelID(s.cfg) == "fake/peer" {
					i = 1
					recipientDir = st.GetPersistedSessionDir()
				}
				childIDs[i] = st.ID
				return scripts(i)
			}
			return nil
		})
		sc.Step(`^the parent delegates two concurrent tasks to general children$`, func() error {
			spawn := func(id, label, model string) scriptStep {
				args, _ := json.Marshal(map[string]any{"agent": "general", "description": label, "prompt": "Coordinate the test task.", "model": model, "background": true, "notify_on_finish": false})
				return toolStep(llm.ToolCall{ID: id, Name: "spawn_agent", InputJSON: string(args)})
			}
			result, err := s.runParentTurn(spawn("spawn_a", nameA, "fake/model"), spawn("spawn_b", nameB, "fake/peer"), answerStep("delegated"))
			if err != nil {
				return err
			}
			for _, id := range []string{"spawn_a", "spawn_b"} {
				if !strings.Contains(result[id], "bg_") {
					return fmt.Errorf("%s: %q", id, result[id])
				}
			}
			return nil
		})
		sc.Step(`^the parent model is not offered sibling tools$`, func() error {
			for _, tool := range []string{"subagent_peers", "subagent_message"} {
				if s.parentProvider.everOffered(tool) {
					return fmt.Errorf("root model was offered %s", tool)
				}
			}
			return nil
		})
		sc.Step(`^both children discover each other's task and exchange attributed messages and read the original attachments through sibling tools$`, func() error {
			for _, c := range finished {
				select {
				case err := <-failures:
					return err
				case <-c:
				case <-deadline:
					select {
					case err := <-failures:
						return err
					default:
						return fmt.Errorf("sibling coordination timed out")
					}
				}
			}
			select {
			case err := <-failures:
				return err
			default:
			}

			return nil
		})
	}}
	if suite.Run() != 0 {
		t.Fatal("sibling feature suite failed")
	}
}

func TestSubagentPeersStopsUnchangedPolling(t *testing.T) {
	s := &subagentsFeatureState{}
	t.Cleanup(s.close)
	if err := s.reset(); err != nil {
		t.Fatal(err)
	}
	if err := s.parentSession(); err != nil {
		t.Fatal(err)
	}
	s.childSteps = func() []scriptStep {
		steps := make([]scriptStep, 0, 6)
		for i := 1; i <= 6; i++ {
			steps = append(steps, toolStep(llm.ToolCall{ID: fmt.Sprintf("poll_%d", i), Name: session.SubagentPeersToolName, InputJSON: `{}`}))
		}
		return steps
	}
	if err := s.spawnWith("general", false); err != nil {
		t.Fatal(err)
	}
	provider := s.childProviderByName("general")
	if provider == nil {
		t.Fatal("general child did not run")
	}
	if err := s.spawnResultContains("unchanged"); err != nil {
		t.Error(err)
	}
	provider.mu.Lock()
	calls := provider.calls
	provider.mu.Unlock()
	if calls != 3 {
		t.Errorf("model calls = %d, want 3 (initial poll, nudge, stop)", calls)
	}
	if got, ok := provider.toolResultFor("poll_2"); !ok || !strings.Contains(got, "Stop polling") {
		t.Errorf("second poll = %q, want a nudge", got)
	}
}
