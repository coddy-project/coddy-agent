package serve

import (
	"context"
	"log/slog"
	"strings"
	"time"

	"github.com/EvilFreelancer/coddy-agent/internal/bgtask"
	"github.com/EvilFreelancer/coddy-agent/internal/channel"
	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
)

func (c *extensionMessengerConversation) subscribeNotices(ctx context.Context, log *slog.Logger) func() {
	pool := bgtask.Default()
	key := "channel.notice:" + c.runner.Name()
	publish := func(peer channel.Peer, notice channel.Notice) {
		sendCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
		defer cancel()
		result, err := c.runner.PublishNotice(sendCtx, peer, notice)
		if err != nil || result.Failed {
			log.Warn("extension notice failed", "kind", notice.Kind, "err", err)
		}
	}
	stop := c.runtime.Mgr.SubscribeSchedulerReports(func(report session.SchedulerReport) {
		if ctx.Err() != nil || !c.admitMirror() {
			return
		}
		defer c.mirrorWG.Done()
		peers := c.schedulerRecipients(report)
		if len(peers) == 0 {
			return
		}
		n := channel.Notice{Scope: channel.NoticeScope{Job: report.JobID, Workspace: report.Workspace, CWD: report.CWD}, Kind: "scheduler.report", Key: report.RunID, Title: report.JobID, Text: report.Status}
		if store := c.runtime.Mgr.FileStore(); store != nil {
			if saved, err := store.ReadSnapshot(report.RunID); err == nil {
				fillReport(&n, saved, c.channel.Features.Files)
			}
		}
		for _, peer := range peers {
			if !c.admitMirror() {
				return
			}
			go func() {
				defer c.mirrorWG.Done()
				if c.allowsNotice(peer, report.CWD) {
					publish(peer, n)
				}
			}()
		}
	})
	pool.SubscribeKeyed(key, func(s bgtask.Snapshot) {
		if !s.Status.Finished() || s.SystemTask() || ctx.Err() != nil || !c.channelPolicy().BackgroundNotices || !c.admitMirror() {
			return
		}
		go func() {
			defer c.mirrorWG.Done()
			b, ok := c.noticeBinding(s.SessionID)
			if !ok || !c.ownsSession(b.peer, s.SessionID) {
				return
			}
			title := strings.TrimSpace(s.Label)
			if title == "" {
				title = string(s.Kind)
			}
			publish(b.peer, channel.Notice{Scope: channel.NoticeScope{Session: s.SessionID, CWD: b.state.GetCWD()}, Kind: "background.completed", Key: s.SessionID + "/" + s.ID, Title: title, Text: string(s.Status)})
		}()
	})
	return func() { stop(); pool.SubscribeKeyed(key, nil) }
}

func (c *extensionMessengerConversation) allowNotice(peer channel.Peer, scope channel.NoticeScope) bool {
	if scope.Session != "" {
		return c.channelPolicy().BackgroundNotices && c.ownsSession(peer, scope.Session) && c.allowsNotice(peer, scope.CWD)
	}
	for _, dest := range c.schedulerRecipients(session.SchedulerReport{JobID: scope.Job, Workspace: scope.Workspace, CWD: scope.CWD}) {
		if dest == peer {
			return true
		}
	}
	return false
}

func (c *extensionMessengerConversation) allowsNotice(peer channel.Peer, cwd string) bool {
	if c.checkPeerAccess(peer) != nil {
		return false
	}
	path, promised, err := c.workspaceFor(peer)
	return err == nil && (!promised || session.SameWorkspacePath(path, cwd))
}

func matchesSchedulerRoute(route config.SchedulerNoticeRoute, report session.SchedulerReport) bool {
	if route.Job != report.JobID {
		return false
	}
	if route.Workspace == "" || report.Workspace == "" {
		return route.Workspace == report.Workspace
	}
	return session.SameWorkspacePath(route.Workspace, report.Workspace)
}

func (c *extensionMessengerConversation) schedulerRecipients(report session.SchedulerReport) []channel.Peer {
	var peers []channel.Peer
	for _, route := range c.channelPolicy().SchedulerNotices {
		if !matchesSchedulerRoute(route, report) {
			continue
		}
		peer := channel.Peer{UserID: route.UserID, ChatID: route.ChatID, IsGroup: route.ChatID != "", TargetID: route.TargetID}
		if c.allowsNotice(peer, report.CWD) {
			peers = append(peers, peer)
		}
	}
	return peers
}

// Only the final answer and explicitly produced artifacts may leave Coddy.
// A tool log, reasoning or the job prompt is never a fallback for a report.
func fillReport(n *channel.Notice, saved *session.LoadedSnapshot, files bool) {
	var artifacts []llm.Artifact
	for _, m := range saved.Messages {
		if m.Role == llm.RoleAssistant && !m.Ephemeral && len(m.ToolCalls) == 0 && strings.TrimSpace(m.Content) != "" {
			n.Text = m.Content
		}
		if files && (m.Role == llm.RoleAssistant || m.Role == llm.RoleTool) {
			artifacts = append(artifacts, m.Artifacts...)
		}
	}
	if len(artifacts) > 0 {
		sender := extensionMessengerSender{sessionDir: saved.Dir}
		n.Attachments = sender.artifacts(artifacts)
	}
}
