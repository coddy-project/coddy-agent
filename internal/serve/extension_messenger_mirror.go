package serve

import (
	"context"
	"fmt"
	"sync"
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
	binding, ok := c.bindings[sessionID]
	ok = ok && c.active[sessionID] == 0
	c.bindingMu.RUnlock()
	if !ok || c.checkPeerAccess(binding.peer) != nil {
		return messengerBinding{}, false
	}
	if c.sessions != nil {
		current, err := c.sessions.Current(binding.peer.Conversation())
		if err != nil || current != sessionID {
			return messengerBinding{}, false
		}
	}
	return binding, true
}

type extensionMessengerMirror struct {
	ctx          context.Context
	conversation *extensionMessengerConversation
	runner       *channel.Runner
}

func (c *extensionMessengerConversation) admitMirror() bool {
	if c.mirrorClosed.Load() {
		return false
	}
	c.mirrorWG.Add(1)
	if c.mirrorClosed.Load() {
		c.mirrorWG.Done()
		return false
	}
	return true
}

func (m *extensionMessengerMirror) MirrorTurn(sessionID string, primary acp.UpdateSender) (acp.UpdateSender, func()) {
	if !m.conversation.admitMirror() {
		return primary, func() {}
	}
	binding, ok := m.conversation.binding(sessionID)
	if !ok {
		m.conversation.mirrorWG.Done()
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
	var releaseOnce sync.Once
	return sender, func() {
		releaseOnce.Do(func() {
			cancelled := binding.state.IsUserCancelledTurn()
			sender.finish(m.ctx, cancelled)
			text := sender.remaining()
			messages := binding.state.GetMessages()
			answer := channel.Answer{
				SessionID: sessionID, Text: text, Format: "markdown",
				Attachments: sender.artifacts(messages, before), OriginID: origin,
			}
			if answer.Text == "" && len(answer.Attachments) == 0 {
				m.conversation.mirrorWG.Done()
				return
			}
			go func() {
				defer m.conversation.mirrorWG.Done()
				timer := time.NewTimer(3 * time.Second)
				defer timer.Stop()
				base := m.ctx
				select {
				case <-m.ctx.Done():
					base = context.Background()
				case <-timer.C:
				}
				current, ok := m.conversation.binding(sessionID)
				if !ok {
					return
				}
				ctx, cancel := context.WithTimeout(base, 5*time.Minute)
				defer cancel()
				if _, err := m.runner.Publish(ctx, current.peer, answer); err != nil && m.ctx.Err() == nil {
					m.conversation.runtime.Log.Warn("extension channel mirrored answer failed", "channel", m.runner.Name(), "session", sessionID, "err", err)
				}
			}()
		})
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
