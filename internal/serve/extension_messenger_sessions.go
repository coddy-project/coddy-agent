package serve

import (
	"context"
	"fmt"
	"time"

	channel "github.com/EvilFreelancer/coddy-agent/internal/channel"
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
	if current != "" {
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
	defer c.bindingMu.RUnlock()
	return c.active[sessionID] != 0
}

func (c *extensionMessengerConversation) clearSession(peer channel.Peer) (string, error) {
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
	if _, err := c.runtime.Mgr.EnsureHTTPSessionAs(context.Background(), sessionID, c.runtime.Paths.CWD, ""); err != nil {
		return err
	}
	return c.sessions.Bind(peer.Conversation(), sessionID)
}
