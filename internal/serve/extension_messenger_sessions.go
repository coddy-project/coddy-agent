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
	if c.sessions == nil {
		return channel.SessionID(c.entry.ID, c.channel.ID, peer), nil
	}
	conversation := peer.Conversation()
	if selected := c.selectedSession(peer); selected != "" {
		return selected, nil
	}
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

// Keep the ordinary group session available to everyone else, including
// after the operator withdraws an administrator's grant.
func (c *extensionMessengerConversation) selectedSession(peer channel.Peer) string {
	if c.canBrowseSessions(peer) {
		return c.sessions.Selected(peer.Conversation())
	}
	return ""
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
		return "", &extensions.HostCallError{Code: "busy", Message: c.reply("clear_busy_text", "Stop the active turn before starting a new session.")}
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
	if c.sessionBusy(current) || c.sessionBusy(sessionID) {
		return &extensions.HostCallError{Code: "busy", Message: c.reply("resume_busy_text", "Stop the active turn before resuming another session.")}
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
