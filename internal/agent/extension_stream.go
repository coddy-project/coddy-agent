package agent

import (
	"context"
	"encoding/json"
	"log/slog"
	"sort"
	"strings"

	"github.com/EvilFreelancer/coddy-agent/internal/acp"
	"github.com/EvilFreelancer/coddy-agent/internal/extensions"
)

type extensionStreamTransformer struct {
	entry  extensions.Entry
	stream *extensions.StreamTransformer
}

type extensionMessageState struct {
	original strings.Builder
	current  string
	started  bool
	failed   bool
	sequence uint64
	revision uint64
}

type extensionMessageStream struct {
	home         string
	sessionID    string
	cwd          string
	mode         string
	sender       acp.UpdateSender
	log          *slog.Logger
	transformers []extensionStreamTransformer
	messages     map[string]*extensionMessageState
}

func newExtensionMessageStream(ctx context.Context, home, sessionID, cwd, mode string, sender acp.UpdateSender, log *slog.Logger) (*extensionMessageStream, error) {
	entries, err := extensions.NewStore(home).List()
	if err != nil {
		return nil, err
	}
	sort.SliceStable(entries, func(i, j int) bool { return entries[i].ID < entries[j].ID })
	stream := &extensionMessageStream{home: home, sessionID: sessionID, cwd: cwd, mode: mode, sender: sender, log: log, messages: map[string]*extensionMessageState{}}
	for _, entry := range entries {
		if !entry.Enabled || entry.API != 2 || !entry.Contributes.MessageTransform {
			continue
		}
		runtime, err := extensions.RuntimeForHome(home)
		if err != nil {
			_ = stream.Close(context.Background())
			return nil, err
		}
		transformer, err := runtime.NewStreamTransformer(ctx, entry)
		if err != nil {
			_ = stream.Close(context.Background())
			return nil, err
		}
		stream.transformers = append(stream.transformers, extensionStreamTransformer{entry: entry, stream: transformer})
	}
	if len(stream.transformers) == 0 {
		return nil, nil
	}
	return stream, nil
}

func (s *extensionMessageStream) Close(ctx context.Context) error {
	var firstErr error
	for _, transformer := range s.transformers {
		if err := transformer.stream.Close(ctx); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

func (s *extensionMessageStream) state(messageID string) *extensionMessageState {
	state := s.messages[messageID]
	if state == nil {
		state = &extensionMessageState{}
		s.messages[messageID] = state
	}
	return state
}

func (s *extensionMessageStream) sendDiff(messageID string, state *extensionMessageState, before string) {
	patches := extensions.MessagePatchDiff(before, state.current)
	if len(patches) == 0 {
		return
	}
	state.revision++
	extensions.EventBusForHome(s.home).Publish("message.updated", map[string]any{"session_id": s.sessionID, "message_id": messageID, "revision": state.revision})
	_ = s.sender.SendSessionUpdate(s.sessionID, acp.MessagePatchUpdate{
		SessionUpdate: acp.UpdateTypeMessagePatch,
		MessageID:     messageID,
		Revision:      state.revision,
		Patches:       patches,
	})
}

// fail rolls one message back to its original text and says why: a transform
// that silently drops out leaves the user watching text revert for no reason
// they can report.
func (s *extensionMessageStream) fail(messageID string, state *extensionMessageState, err error) {
	if s.log != nil {
		s.log.Warn("message transform failed; keeping the original text",
			"session_id", s.sessionID, "message_id", messageID, "error", err)
	}
	before := state.current
	state.failed = true
	state.current = state.original.String()
	s.sendDiff(messageID, state, before)
}

func (s *extensionMessageStream) call(ctx context.Context, messageID string, state *extensionMessageState, operation, delta string) bool {
	if operation == "message.transform_begin" {
		for _, transformer := range s.transformers {
			if _, err := transformer.stream.Call(ctx, operation, extensions.SessionContext{ID: s.sessionID, CWD: s.cwd, Mode: s.mode}, map[string]any{"message_id": messageID}); err != nil {
				s.fail(messageID, state, err)
				return false
			}
		}
		state.started = true
		return true
	}
	// A transformer chain is transactional for the client: patches are sent
	// only after every transformer has succeeded. Keeping the chain result in a
	// local value prevents a failure in a later transformer from diffing the
	// rollback against an intermediate state the client never saw.
	updated := state.current
	for _, transformer := range s.transformers {
		response, err := transformer.stream.Call(ctx, operation, extensions.SessionContext{ID: s.sessionID, CWD: s.cwd, Mode: s.mode}, map[string]any{
			"message_id": messageID,
			"sequence":   state.sequence,
			"delta":      delta,
			"text":       updated,
			"final":      operation == "message.transform_end",
		})
		if err != nil {
			s.fail(messageID, state, err)
			return false
		}
		var result struct {
			Patches []acp.MessagePatch `json:"patches"`
		}
		if err := json.Unmarshal(response, &result); err != nil {
			s.fail(messageID, state, err)
			return false
		}
		next, err := extensions.ApplyMessagePatches(updated, result.Patches)
		if err != nil {
			s.fail(messageID, state, err)
			return false
		}
		updated = next
	}
	state.current = updated
	return true
}

func (s *extensionMessageStream) Delta(ctx context.Context, messageID, delta string) {
	if delta == "" {
		return
	}
	state := s.state(messageID)
	state.original.WriteString(delta)
	state.sequence++
	if state.failed {
		before := state.current
		state.current += delta
		s.sendDiff(messageID, state, before)
		return
	}
	if !state.started && !s.call(ctx, messageID, state, "message.transform_begin", "") {
		before := state.current
		state.current = state.original.String()
		s.sendDiff(messageID, state, before)
		return
	}
	before := state.current
	if s.call(ctx, messageID, state, "message.transform_delta", delta) {
		s.sendDiff(messageID, state, before)
	}
}

func (s *extensionMessageStream) Finish(ctx context.Context, messageID, content string) string {
	if content == "" {
		delete(s.messages, messageID)
		return content
	}
	state := s.state(messageID)
	original := state.original.String()
	if original != content {
		if suffix, ok := strings.CutPrefix(content, original); ok {
			s.Delta(ctx, messageID, suffix)
		} else {
			before := state.current
			state.failed = true
			state.original.Reset()
			state.original.WriteString(content)
			state.current = content
			s.sendDiff(messageID, state, before)
		}
	}
	if !state.failed {
		if !state.started && !s.call(ctx, messageID, state, "message.transform_begin", "") {
			result := state.original.String()
			delete(s.messages, messageID)
			return result
		}
		state.sequence++
		before := state.current
		if s.call(ctx, messageID, state, "message.transform_end", "") {
			s.sendDiff(messageID, state, before)
		}
	}
	result := state.current
	if state.failed {
		result = state.original.String()
	}
	delete(s.messages, messageID)
	return result
}
