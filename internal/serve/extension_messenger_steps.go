package serve

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/EvilFreelancer/coddy-agent/internal/acp"
	channel "github.com/EvilFreelancer/coddy-agent/internal/channel"
)

const messengerStreamQuiet = 700 * time.Millisecond

type messengerStepState struct {
	name      string
	kind      string
	title     string
	status    string
	text      string
	seq       uint64
	startedAt time.Time
}

type messengerStreamState struct {
	pending  strings.Builder
	sent     strings.Builder
	format   string
	timer    *time.Timer
	flushing bool
	done     chan struct{}
	flushSeq uint64
}

func messengerMessageID(id string) string {
	if id == "" {
		return "turn"
	}
	return id
}

func messengerStreamKey(id, format string) string {
	return messengerMessageID(id) + "|" + format
}

func (s *extensionMessengerSender) recordSessionUpdate(update interface{}) {
	switch update := update.(type) {
	case acp.ToolCallUpdate:
		s.recordToolCall(update.ToolCallID, update.Name, update.Kind, update.Title, update.Status, nil)
	case *acp.ToolCallUpdate:
		if update != nil {
			s.recordToolCall(update.ToolCallID, update.Name, update.Kind, update.Title, update.Status, nil)
		}
	case acp.ToolCallStatusUpdate:
		s.recordToolCall(update.ToolCallID, "", "", "", update.Status, update.Content)
	case *acp.ToolCallStatusUpdate:
		if update != nil {
			s.recordToolCall(update.ToolCallID, "", "", "", update.Status, update.Content)
		}
	case acp.MessageChunkUpdate:
		s.recordMessageChunk(update)
	case *acp.MessageChunkUpdate:
		if update != nil {
			s.recordMessageChunk(*update)
		}
	}
}

func (s *extensionMessengerSender) recordToolCall(id, name, kind, title, status string, content []acp.ToolCallResultItem) {
	if id == "" || s.cancelled.Load() || s.conversation.runner == nil || s.chatMoved() {
		return
	}
	ctx := s.turnCtx
	if ctx == nil {
		ctx = context.Background()
	}
	if !s.featureSet().Steps {
		// Hidden steps must never reach the adapter, even on failure. Only
		// send a fixed notice, once across all tool calls in this turn.
		if status == "failed" && s.delivery.Peer.IsGroup && ctx.Err() == nil && s.failureSent.CompareAndSwap(false, true) {
			s.publishNotice(ctx, "tool-failure", s.conversation.reply("tool_failure_text", "⚠️ A tool failed. The answer may be incomplete."))
		}
		return
	}
	now := time.Now()
	s.stepMu.Lock()
	defer s.stepMu.Unlock()
	if s.steps == nil {
		s.steps = map[string]*messengerStepState{}
	}
	state := s.steps[id]
	if state == nil {
		state = &messengerStepState{startedAt: now}
		s.steps[id] = state
	}
	if name != "" {
		state.name = name
	}
	if kind != "" {
		state.kind = kind
	}
	if title != "" {
		state.title = title
	}
	if state.title == "" {
		state.title = state.name
	}
	text := toolResultText(content)
	if text == "" {
		text = state.text
	}
	if status == "" {
		status = "in_progress"
	}
	if state.status == status && state.text == text {
		return
	}
	state.status = status
	state.text = text
	state.seq++
	step := channel.Step{
		ToolCallID: id, Name: state.name, Kind: state.kind, Title: state.title,
		Status: status, Text: text, Seq: state.seq, StartedAt: state.startedAt,
	}
	if stepTerminalState(status) {
		step.FinishedAt = now
	}
	if _, err := s.conversation.runner.Step(ctx, s.delivery, step); err != nil {
		s.conversation.runtime.Log.Warn("extension channel step failed", "channel", s.delivery.Channel, "tool_call", id, "err", err)
	}
}

func toolResultText(content []acp.ToolCallResultItem) string {
	var parts []string
	for _, item := range content {
		if item.Content.Type == acp.ContentTypeText && item.Content.Text != "" {
			parts = append(parts, item.Content.Text)
		}
	}
	return strings.Join(parts, "\n")
}

func stepTerminalState(status string) bool {
	switch status {
	case "completed", "failed", "cancelled":
		return true
	default:
		return false
	}
}

func (s *extensionMessengerSender) recordMessageChunk(update acp.MessageChunkUpdate) {
	if update.SessionUpdate != acp.UpdateTypeAgentMessageChunk {
		return
	}
	format := "markdown"
	if update.Content.Type == acp.ContentTypeReasoning {
		if !s.featureSet().Reasoning {
			return
		}
		format = "reasoning"
	} else if update.Content.Type != acp.ContentTypeText {
		return
	}
	if !s.featureSet().Stream || update.Content.Text == "" || s.cancelled.Load() {
		return
	}
	s.stepMu.Lock()
	defer s.stepMu.Unlock()
	id := messengerStreamKey(update.MessageID, format)
	state := s.streamState(id)
	state.format = format
	state.pending.WriteString(update.Content.Text)
	if state.timer != nil {
		state.timer.Stop()
	}
	state.timer = time.AfterFunc(messengerStreamQuiet, func() {
		ctx := s.turnCtx
		if ctx == nil {
			ctx = context.Background()
		}
		if err := s.flushStream(ctx, id, format); err != nil {
			s.conversation.runtime.Log.Warn("extension channel stream failed", "channel", s.delivery.Channel, "message", id, "err", err)
		}
	})
}

func (s *extensionMessengerSender) streamState(id string) *messengerStreamState {
	if s.streams == nil {
		s.streams = map[string]*messengerStreamState{}
	}
	state := s.streams[id]
	if state == nil {
		state = &messengerStreamState{}
		s.streams[id] = state
	}
	return state
}

func (s *extensionMessengerSender) flushStream(ctx context.Context, id, format string) error {
	if id == "" {
		id = messengerStreamKey(id, format)
	}
	for {
		if s.cancelled.Load() || s.chatMoved() {
			return nil
		}
		s.stepMu.Lock()
		state := s.streamState(id)
		if state.flushing {
			done := state.done
			s.stepMu.Unlock()
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-done:
			}
			continue
		}
		if state.pending.Len() == 0 {
			s.stepMu.Unlock()
			return nil
		}
		text := state.pending.String()
		state.flushing = true
		state.done = make(chan struct{})
		sequence := state.flushSeq + 1
		done := state.done
		s.stepMu.Unlock()

		delivery := s.delivery
		delivery.TurnID += fmt.Sprintf(":stream:%s:%d", id, sequence)
		result, err := s.conversation.runner.Publish(ctx, delivery.Peer, channel.Answer{
			SessionID: delivery.SessionID, Text: text, Format: format, OriginID: delivery.TurnID,
		})
		if err == nil && result.Failed {
			err = errors.New("the streamed answer was not delivered")
		}

		s.stepMu.Lock()
		state.flushing = false
		if err == nil {
			current := state.pending.String()
			if strings.HasPrefix(current, text) {
				state.pending.Reset()
				state.pending.WriteString(strings.TrimPrefix(current, text))
			}
			state.sent.WriteString(text)
			state.flushSeq++
		}
		close(done)
		state.done = nil
		s.stepMu.Unlock()
		return err
	}
}

func (s *extensionMessengerSender) finish(ctx context.Context, cancelled bool) {
	if cancelled {
		s.cancelled.Store(true)
	}
	s.stepMu.Lock()
	for _, state := range s.streams {
		if state.timer != nil {
			state.timer.Stop()
		}
		if cancelled {
			state.pending.Reset()
		}
	}
	steps := make([]channel.Step, 0, len(s.steps))
	if cancelled {
		for id, state := range s.steps {
			if !stepTerminalState(state.status) {
				state.status = "cancelled"
				state.seq++
				steps = append(steps, channel.Step{
					ToolCallID: id, Name: state.name, Kind: state.kind, Title: state.title,
					Status: "cancelled", Text: state.text, Seq: state.seq, StartedAt: state.startedAt, FinishedAt: time.Now(),
				})
			}
		}
	}
	s.stepMu.Unlock()
	for _, step := range steps {
		if s.chatMoved() {
			return
		}
		if _, err := s.conversation.runner.Step(ctx, s.delivery, step); err != nil {
			s.conversation.runtime.Log.Warn("extension channel step cancellation failed", "channel", s.delivery.Channel, "tool_call", step.ToolCallID, "err", err)
		}
	}
	if cancelled {
		return
	}
	for id, state := range s.streams {
		if err := s.flushStream(ctx, id, state.format); err != nil {
			s.conversation.runtime.Log.Warn("extension channel final stream failed", "channel", s.delivery.Channel, "message", id, "err", err)
		}
	}
}

func (s *extensionMessengerSender) remaining() string {
	if s.cancelled.Load() {
		return ""
	}
	s.stepMu.Lock()
	defer s.stepMu.Unlock()
	var answer strings.Builder
	for _, id := range s.order {
		full := s.messages[id]
		stream := s.streams[messengerStreamKey(id, "markdown")]
		if stream == nil || stream.sent.Len() == 0 {
			answer.WriteString(full)
			continue
		}
		sent := stream.sent.String()
		if strings.HasPrefix(full, sent) {
			answer.WriteString(strings.TrimPrefix(full, sent))
		} else {
			answer.WriteString(full)
		}
	}
	return answer.String()
}
