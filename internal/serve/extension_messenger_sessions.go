package serve

import (
	"context"
	"fmt"
	"slices"
	"time"

	channel "github.com/EvilFreelancer/coddy-agent/internal/channel"
	"github.com/EvilFreelancer/coddy-agent/internal/extensions"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
)

func (c *extensionMessengerConversation) sessionFor(peer channel.Peer) (string, error) {
	defaultID := channel.SessionID(c.entry.ID, c.channel.ID, peer)
	if c.sessions == nil {
		return defaultID, nil
	}
	conversation := peer.Conversation()
	if current := c.sessions.BoundSession(conversation, defaultID, c.canBrowseSessions(peer)); current != "" {
		return current, nil
	}
	if err := c.sessions.Bind(conversation, defaultID); err != nil {
		return "", err
	}
	return defaultID, nil
}

func (c *extensionMessengerConversation) sessionBusy(sessionID string) bool {
	c.bindingMu.RLock()
	active := c.active[sessionID] != 0
	c.bindingMu.RUnlock()
	if active || c.runtime.Mgr.SessionTurnActiveInProcess(sessionID) {
		return true
	}
	state := c.runtime.Mgr.SessionByID(sessionID)
	if state != nil {
		return session.TurnLockHeld(state.GetPersistedSessionDir())
	}
	if store := c.runtime.Mgr.FileStore(); store != nil && store.Root != "" {
		return session.TurnLockHeld(store.SessionPath(sessionID))
	}
	return false
}

// A direct-message grant never exposes the menu in a group.
func (c *extensionMessengerConversation) canBrowseSessions(peer channel.Peer) bool {
	policy := c.channelPolicy()
	ids := policy.ResumeAll
	if peer.IsGroup {
		ids = policy.Chats[peer.ChatID].ResumeAll
	}
	return slices.Contains(policy.Admins, peer.UserID) && slices.Contains(ids, peer.UserID)
}

// SessionCurrent checks the original sender's view of the chat without
// creating a binding or granting other group members an admin's selection.
func (c *extensionMessengerConversation) SessionCurrent(peer channel.Peer, sessionID string) bool {
	defaultID := channel.SessionID(c.entry.ID, c.channel.ID, peer)
	if c.sessions == nil {
		return sessionID == defaultID
	}
	return c.sessions.BoundSession(peer.Conversation(), defaultID, c.canBrowseSessions(peer)) == sessionID
}

// AllowSessionReplay checks policy that may have changed while the channel
// was offline. Never open or create a session to retry an outgoing message.
func (c *extensionMessengerConversation) AllowSessionReplay(peer channel.Peer, id string) bool {
	if c.checkPeerAccess(peer) != nil {
		return false
	}
	cwd, promised, err := c.workspaceFor(peer)
	if err != nil || !promised {
		return err == nil
	}
	if state := c.runtime.Mgr.SessionByID(id); state != nil {
		return session.SameWorkspacePath(state.GetCWD(), cwd)
	}
	store := c.runtime.Mgr.FileStore()
	if store == nil || store.Root == "" {
		return false
	}
	meta, err := store.ReadMeta(id)
	return err == nil && !meta.IsSubagentRun() && session.SameWorkspacePath(meta.CWD, cwd)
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
	if _, err := c.sessionFor(peer); err != nil {
		return "", err
	}
	fresh := channel.FreshSessionID(c.entry.ID, c.channel.ID, peer, fmt.Sprintf("%d", time.Now().UnixNano()))
	if err := c.sessions.Bind(peer.Conversation(), fresh); err != nil {
		return "", err
	}
	return fresh, nil
}

func (c *extensionMessengerConversation) resumeSession(ctx context.Context, peer channel.Peer, sessionID string) error {
	c.rebindMu.Lock()
	defer c.rebindMu.Unlock()
	owned := c.ownsSession(peer, sessionID)
	if !owned && !c.canBrowseSessions(peer) {
		return &extensions.HostCallError{Code: "permission_denied", Message: c.reply("resume_denied_text", "This session does not belong to the conversation.")}
	}
	current, err := c.sessionFor(peer)
	if err != nil {
		return err
	}
	// Moving the chat leaves the original turn running in its own session.
	if sessionID != current && c.sessionBusy(sessionID) {
		return &extensions.HostCallError{Code: "busy", Message: c.reply("resume_busy_text", "A turn is already running in the selected session. Wait for it to finish before resuming.")}
	}
	if _, err := c.messengerState(ctx, peer, sessionID, ""); err != nil {
		return err
	}
	if current == sessionID {
		return nil
	}
	if !owned {
		return c.sessions.Select(peer.Conversation(), sessionID)
	}
	return c.sessions.Bind(peer.Conversation(), sessionID)
}

// A saved selection can outlive a workspace policy or a deleted session.
// Only the chat's own sessions may be created on demand.
func (c *extensionMessengerConversation) messengerState(ctx context.Context, peer channel.Peer, sessionID, origin string) (*session.State, error) {
	owned := c.ownsSession(peer, sessionID)
	if !owned && !c.canBrowseSessions(peer) {
		return nil, &extensions.HostCallError{Code: "permission_denied", Message: c.reply("resume_denied_text", "This session does not belong to the conversation.")}
	}
	cwd, promised, err := c.workspaceFor(peer)
	if err != nil {
		return nil, err
	}
	var state *session.State
	if owned {
		state, err = c.runtime.Mgr.EnsureHTTPSessionAs(ctx, sessionID, cwd, origin)
	} else {
		state, err = c.runtime.Mgr.LoadHTTPSession(ctx, sessionID)
	}
	if err != nil {
		return nil, err
	}
	if state == nil || state.IsSubagentRun() {
		return nil, &extensions.HostCallError{Code: "not_found", Message: c.reply("resume_empty_text", "No sessions to resume yet.")}
	}
	if promised && !session.SameWorkspacePath(state.GetCWD(), cwd) {
		return nil, &extensions.HostCallError{Code: "permission_denied", Message: c.reply("resume_workspace_template", "This conversation lives in {actual}, but the channel promises {expected}.", "{actual}", state.GetCWD(), "{expected}", cwd)}
	}
	return state, nil
}
