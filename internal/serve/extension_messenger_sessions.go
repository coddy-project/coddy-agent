package serve

import (
	"context"
	"fmt"
	"time"

	channel "github.com/EvilFreelancer/coddy-agent/internal/channel"
	"github.com/EvilFreelancer/coddy-agent/internal/extensions"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
)

func (c *extensionMessengerConversation) sessionFor(peer channel.Peer) (string, error) {
	if c.sessions == nil {
		return channel.SessionID(c.entry.ID, c.channel.ID, peer), nil
	}
	conversation := peer.Conversation()
	current, err := c.sessions.Current(conversation)
	if err != nil {
		return "", err
	}
	if current != "" && c.ownsSession(peer, current) {
		return current, nil
	}
	current = channel.SessionID(c.entry.ID, c.channel.ID, peer)
	if err := c.sessions.Bind(conversation, current); err != nil {
		return "", err
	}
	return current, nil
}

func (c *extensionMessengerConversation) sessionBusy(sessionID string) bool {
	c.bindingMu.RLock()
	active := c.active[sessionID] != 0
	c.bindingMu.RUnlock()
	if active || c.runtime.Mgr.SessionTurnActiveInProcess(sessionID) {
		return true
	}
	state := c.runtime.Mgr.SessionByID(sessionID)
	return state != nil && session.TurnLockHeld(state.GetPersistedSessionDir())
}

func (c *extensionMessengerConversation) ownsSession(peer channel.Peer, sessionID string) bool {
	if sessionID == channel.SessionID(c.entry.ID, c.channel.ID, peer) {
		return true
	}
	return c.sessions != nil && c.sessions.Owns(peer.Conversation(), sessionID)
}

func (c *extensionMessengerConversation) clearSession(peer channel.Peer) (string, error) {
	c.rebindMu.Lock()
	defer c.rebindMu.Unlock()
	current, err := c.sessionFor(peer)
	if err != nil {
		return "", err
	}
	if c.sessionBusy(current) {
		return "", fmt.Errorf("stop the active turn before starting a new session")
	}
	fresh := channel.FreshSessionID(c.entry.ID, c.channel.ID, peer, fmt.Sprintf("%d", time.Now().UnixNano()))
	if err := c.sessions.Bind(peer.Conversation(), fresh); err != nil {
		return "", err
	}
	return fresh, nil
}

func (c *extensionMessengerConversation) resumeSession(peer channel.Peer, sessionID string) error {
	c.rebindMu.Lock()
	defer c.rebindMu.Unlock()
	if !c.ownsSession(peer, sessionID) {
		return &extensions.HostCallError{Code: "permission_denied", Message: "this session does not belong to the conversation"}
	}
	current, err := c.sessionFor(peer)
	if err != nil {
		return err
	}
	if current == sessionID {
		return nil
	}
	if c.sessionBusy(current) {
		return fmt.Errorf("stop the active turn before resuming another session")
	}
	cwd, _, err := c.workspaceFor(peer)
	if err != nil {
		return err
	}
	if _, err := c.runtime.Mgr.EnsureHTTPSessionAs(context.Background(), sessionID, cwd, ""); err != nil {
		return err
	}
	return c.sessions.Bind(peer.Conversation(), sessionID)
}
