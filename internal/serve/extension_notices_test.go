package serve

import (
	"encoding/json"
	"io"
	"log/slog"
	"path/filepath"
	"testing"
	"time"

	"github.com/EvilFreelancer/coddy-agent/internal/bgtask"
	"github.com/EvilFreelancer/coddy-agent/internal/channel"
	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/extensions"
	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
)

func TestNoticeSchedulerRouting(t *testing.T) {
	c, _, _ := commandConversationForTest(t)
	c.entry.API = 4
	c.channel.Driver = "messenger"
	c.channel.Features.Notice = true
	cfg := c.runtime.Mgr.Cfg()
	policy := c.channelPolicy()
	policy.BackgroundNotices = true
	policy.SchedulerNotices = []config.SchedulerNoticeRoute{
		{Job: "daily", UserID: "u1"}, {Job: "daily", UserID: "denied"}, {Job: "daily", UserID: "u1", Workspace: t.TempDir(), ChatID: "g1"},
	}
	cfg.Extensions.Channels["max/prod"] = policy
	platform := &messengerTestPlatform{}
	box, err := channel.OpenOutbox(filepath.Join(t.TempDir(), "box"))
	if err != nil {
		t.Fatal(err)
	}
	c.runner, err = channel.NewRunner(channel.RunnerOptions{
		Entry: c.entry, Channel: c.channel, Platform: platform, Outbox: box, Conversation: c, AllowNotice: c.allowNotice,
		NewService: func(extensions.Host) (channel.LongService, error) { return nil, nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	stop := c.subscribeNotices(t.Context(), slog.Default())
	defer stop()
	r := session.SchedulerReport{JobID: "daily", RunID: "run1", CWD: cfg.Paths.CWD, Status: "completed"}
	c.runtime.Mgr.PublishSchedulerReport(r)
	c.runtime.Mgr.PublishSchedulerReport(r)
	c.mirrorWG.Wait()
	peer := channel.Peer{UserID: "u1"}
	sid, err := c.sessionFor(peer)
	if err != nil {
		t.Fatal(err)
	}
	c.bind(sid, peer, &session.State{ID: sid, CWD: cfg.Paths.CWD})
	pool := bgtask.Default()
	defer pool.ReleaseSession(sid)
	h := &heldTask{release: make(chan struct{})}
	delivered := make(chan struct{}, 1)
	platform.answer = func(call messengerTestCall) (json.RawMessage, error) {
		if call.operation == channel.OpNotice {
			delivered <- struct{}{}
		}
		return json.RawMessage(`{"ok":true}`), nil
	}
	if _, err = pool.Adopt(bgtask.Spec{SessionID: sid, Label: "Build", Command: "fixture", Kind: bgtask.KindCommand}, func(io.Writer) (bgtask.Handle, error) { return h, nil }); err != nil {
		t.Fatal(err)
	}
	h.finish()
	select {
	case <-delivered:
	case <-time.After(5 * time.Second):
		t.Fatal("missing background notice")
	}
	c.mirrorWG.Wait()
	stop()
	r.RunID = "run2"
	c.runtime.Mgr.PublishSchedulerReport(r)
	if platform.count(channel.OpNotice) != 2 || platform.calls[1].payload.(channel.SendRequest).Kind != "background.completed" {
		t.Fatal(platform.calls)
	}
	request := platform.calls[0].payload.(channel.SendRequest)
	if request.Kind != "scheduler.report" || request.Peer.UserID != "u1" || request.Peer.IsGroup {
		t.Fatal(request)
	}
}

func TestNoticeReportContent(t *testing.T) {
	n := channel.Notice{Text: "completed"}
	fillReport(&n, &session.LoadedSnapshot{Messages: []llm.Message{
		{Role: llm.RoleUser, Content: "private prompt"},
		{Role: llm.RoleAssistant, Content: "public answer"},
		{Role: llm.RoleTool, Content: "private output"},
		{Role: llm.RoleAssistant, Content: "ephemeral", Ephemeral: true},
	}}, false)
	if n.Text != "public answer" {
		t.Fatal(n)
	}
}
