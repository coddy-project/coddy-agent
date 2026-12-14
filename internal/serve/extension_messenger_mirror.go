package serve

import (
	"context"
	"fmt"
	"time"

	"github.com/EvilFreelancer/coddy-agent/internal/acp"
	channel "github.com/EvilFreelancer/coddy-agent/internal/channel"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
)

type messengerBinding struct {
	peer  channel.Peer
	state *session.State
}

func (c *extensionMessengerConversation) bind(sessionID string, peer channel.Peer, state *session.State) {
	c.bindingMu.Lock()
	defer c.bindingMu.Unlock()
	if c.bindings == nil {
		c.bindings = map[string]messengerBinding{}
	}
	c.bindings[sessionID] = messengerBinding{peer: peer, state: state}
}

func (c *extensionMessengerConversation) enter(sessionID string) {
	c.bindingMu.Lock()
	defer c.bindingMu.Unlock()
	if c.active == nil {
		c.active = map[string]int{}
	}
	c.active[sessionID]++
}

func (c *extensionMessengerConversation) leave(sessionID string) {
	c.bindingMu.Lock()
	defer c.bindingMu.Unlock()
	c.active[sessionID]--
	if c.active[sessionID] == 0 {
		delete(c.active, sessionID)
	}
}

func (c *extensionMessengerConversation) binding(sessionID string) (messengerBinding, bool) {
	c.bindingMu.RLock()
	defer c.bindingMu.RUnlock()
	binding, ok := c.bindings[sessionID]
	return binding, ok && c.active[sessionID] == 0
}

type extensionMessengerMirror struct {
	ctx          context.Context
	conversation *extensionMessengerConversation
	runner       *channel.Runner
}

func (m *extensionMessengerMirror) MirrorTurn(sessionID string, primary acp.UpdateSender) (acp.UpdateSender, func()) {
	binding, ok := m.conversation.binding(sessionID)
	if !ok {
		return primary, func() {}
	}
	features := m.conversation.presentationFor(binding.peer)
	before := len(binding.state.GetMessages())
	origin := fmt.Sprintf("%s:%d:%d", sessionID, before, time.Now().UnixNano())
	sender := &extensionMessengerMirrorSender{
		primary: primary,
		extensionMessengerSender: extensionMessengerSender{
			extensionChannelSender: extensionChannelSender{}, sessionDir: binding.state.GetPersistedSessionDir(),
			conversation: m.conversation, delivery: channel.Delivery{Channel: m.runner.Name(), Peer: binding.peer, TurnID: m.runner.TurnID(binding.peer, "mirror:"+origin)}, turnCtx: m.ctx, features: &features,
		},
	}
	return sender, func() {
		sender.finish(m.ctx, binding.state.IsUserCancelledTurn())
		timer := time.NewTimer(3 * time.Second)
		go func() {
			defer timer.Stop()
			select {
			case <-m.ctx.Done():
				return
			case <-timer.C:
			}
			if binding.state.IsUserCancelledTurn() {
				return
			}
			text := sender.remaining()
			if text == "" && len(sender.files) == 0 {
				return
			}
			messages := binding.state.GetMessages()
			answer := channel.Answer{
				SessionID: sessionID, Text: text, Format: "markdown",
				Attachments: sender.artifacts(messages, before), OriginID: origin,
			}
			ctx, cancel := context.WithTimeout(m.ctx, 5*time.Minute)
			defer cancel()
			if _, err := m.runner.Publish(ctx, binding.peer, answer); err != nil && m.ctx.Err() == nil {
				m.conversation.runtime.Log.Warn("extension channel mirrored answer failed", "channel", m.runner.Name(), "session", sessionID, "err", err)
			}
		}()
	}
}

type extensionMessengerMirrorSender struct {
	extensionMessengerSender
	primary acp.UpdateSender
}

func (s *extensionMessengerMirrorSender) SendSessionUpdate(sessionID string, update interface{}) error {
	_ = s.extensionMessengerSender.SendSessionUpdate(sessionID, update)
	return s.primary.SendSessionUpdate(sessionID, update)
}

func (s *extensionMessengerMirrorSender) RequestPermission(ctx context.Context, params acp.PermissionRequestParams) (*acp.PermissionResult, error) {
	return s.primary.RequestPermission(ctx, params)
}

func (s *extensionMessengerMirrorSender) RequestQuestion(ctx context.Context, params acp.QuestionRequestParams) (*acp.QuestionResult, error) {
	return s.primary.RequestQuestion(ctx, params)
}
