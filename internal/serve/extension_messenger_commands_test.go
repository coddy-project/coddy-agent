package serve

import (
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/EvilFreelancer/coddy-agent/internal/acp"
	"github.com/EvilFreelancer/coddy-agent/internal/channel"
	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/extensions"
	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
)

type commandNoopSender struct{}

func (commandNoopSender) SendSessionUpdate(string, interface{}) error { return nil }
func (commandNoopSender) RequestPermission(context.Context, acp.PermissionRequestParams) (*acp.PermissionResult, error) {
	return &acp.PermissionResult{Outcome: "cancelled"}, nil
}
func (commandNoopSender) RequestQuestion(context.Context, acp.QuestionRequestParams) (*acp.QuestionResult, error) {
	return &acp.QuestionResult{}, nil
}

func commandConversationForTest(t *testing.T) (*extensionMessengerConversation, *channel.BindingStore, string) {
	t.Helper()
	root := t.TempDir()
	cfg := &config.Config{Paths: config.Paths{Home: root, CWD: root}}
	cfg.Models = []config.ModelEntry{{Model: "test/model"}}
	cfg.Extensions.Channels = map[string]config.ExtensionChannelPolicy{
		"max/prod": {Admins: []string{"u1"}, DefaultAccess: "deny", Chats: map[string]config.ExtensionChannelChatPolicy{
			"g1": {Access: "allow"},
		}},
	}
	store, err := channel.OpenBindingStore(filepath.Join(root, "bindings.json"))
	if err != nil {
		t.Fatal(err)
	}
	mgr := session.NewManager(cfg, commandNoopSender{}, nil, slog.Default(), root, &session.FileStore{Root: filepath.Join(root, "sessions")})
	conversation := &extensionMessengerConversation{
		runtime:  &Runtime{Paths: cfg.Paths, Mgr: mgr, Log: slog.Default()},
		entry:    extensions.Entry{Manifest: extensions.Manifest{ID: "max"}},
		channel:  extensions.ChannelManifest{ID: "prod"},
		sessions: store,
	}
	return conversation, store, filepath.Join(root, "bindings.json")
}

func TestSessionBindingSurvivesRestartClearAndResume(t *testing.T) {
	conversation, _, storePath := commandConversationForTest(t)
	peer := channel.Peer{UserID: "u1"}
	first, err := conversation.sessionFor(peer)
	if err != nil {
		t.Fatal(err)
	}
	fresh, err := conversation.clearSession(peer)
	if err != nil {
		t.Fatal(err)
	}
	if fresh == first {
		t.Fatal("clear reused the previous session")
	}
	reopened, err := channel.OpenBindingStore(storePath)
	if err != nil {
		t.Fatal(err)
	}
	conversation.sessions = reopened
	current, err := conversation.sessionFor(peer)
	if err != nil || current != fresh {
		t.Fatalf("current %q, want %q, err %v", current, fresh, err)
	}
	if err := conversation.resumeSession(t.Context(), peer, first); err != nil {
		t.Fatal(err)
	}
	current, err = conversation.sessionFor(peer)
	if err != nil || current != first {
		t.Fatalf("resumed %q, want %q, err %v", current, first, err)
	}
}

func TestCommandAccessRequiresNamedAdministrator(t *testing.T) {
	conversation, _, _ := commandConversationForTest(t)
	for _, test := range []struct {
		name    string
		command string
		peer    channel.Peer
		allowed bool
	}{
		{name: "admin can switch model", command: "model", peer: channel.Peer{UserID: "u1", ChatID: "g1", IsGroup: true}, allowed: true},
		{name: "other user cannot switch model", command: "model", peer: channel.Peer{UserID: "u2", ChatID: "g1", IsGroup: true}, allowed: false},
		{name: "unnamed group refused", command: "model", peer: channel.Peer{UserID: "u1", ChatID: "g2", IsGroup: true}, allowed: false},
		{name: "stop needs no admin", command: "stop", peer: channel.Peer{UserID: "u2", ChatID: "g1", IsGroup: true}, allowed: true},
		{name: "direct user refused by default", command: "resume", peer: channel.Peer{UserID: "u2"}, allowed: false},
	} {
		t.Run(test.name, func(t *testing.T) {
			err := conversation.checkCommandAccess(test.command, test.peer)
			if (err == nil) != test.allowed {
				t.Fatalf("access = %v, want allowed %v", err, test.allowed)
			}
		})
	}
}

func TestCommandModelOffersChoicesAndAppliesSelection(t *testing.T) {
	conversation, _, _ := commandConversationForTest(t)
	request := channel.CommandRequest{Channel: "max/prod", Peer: channel.Peer{UserID: "u1"}, Message: channel.CommandMessage{Key: "mid-1", Name: "model"}}
	result, err := conversation.commandDispatch(context.Background(), request)
	if err != nil || result.Kind != "options" || result.Name != "model" || len(result.Options) != 1 || result.Options[0].ID != "test/model" {
		t.Fatalf("result %+v, err %v", result, err)
	}
	request.Message.Arguments = "test/model"
	result, err = conversation.commandDispatch(context.Background(), request)
	if err != nil || result.Kind != "answer" || result.SessionID == "" {
		t.Fatalf("result %+v, err %v", result, err)
	}
}

func TestCommandResumeReturnsOptionsOrBindsOneSession(t *testing.T) {
	conversation, _, _ := commandConversationForTest(t)
	peer := channel.Peer{UserID: "u1"}
	id, err := conversation.sessionFor(peer)
	if err != nil {
		t.Fatal(err)
	}
	state, err := conversation.commandState(peer)
	if err != nil {
		t.Fatal(err)
	}
	state.AddMessage(llm.Message{Role: llm.RoleUser, Content: "hello"})
	result, err := conversation.commandResume(context.Background(), channel.CommandRequest{Peer: peer, Message: channel.CommandMessage{Key: "mid-1", Name: "resume", Arguments: id}})
	if err != nil || result.Kind != "answer" || result.SessionID != id {
		t.Fatalf("result %+v, err %v", result, err)
	}
	result, err = conversation.commandResume(context.Background(), channel.CommandRequest{Peer: peer, Message: channel.CommandMessage{Key: "mid-2", Name: "resume"}})
	if err != nil || result.Kind != "options" || result.Name != "resume" || len(result.Options) == 0 {
		t.Fatalf("result %+v, err %v", result, err)
	}
}

func TestBindingStoreClearsDuringAnActiveTurn(t *testing.T) {
	conversation, _, _ := commandConversationForTest(t)
	peer := channel.Peer{UserID: "u1"}
	id, err := conversation.sessionFor(peer)
	if err != nil {
		t.Fatal(err)
	}
	conversation.enter(id)
	defer conversation.leave(id)
	fresh, err := conversation.clearSession(peer)
	if err != nil || fresh == "" || fresh == id || !conversation.sessionBusy(id) {
		t.Fatalf("clear during turn in %q returned %q, err %v", id, fresh, err)
	}
	if err := conversation.resumeSession(t.Context(), peer, id); err == nil {
		t.Fatal("resumed the busy session")
	}
	if got, err := conversation.sessionFor(peer); err != nil || got != fresh {
		t.Fatalf("current %q, want %q, err %v", got, fresh, err)
	}
}

func TestMessengerBusyMessage(t *testing.T) {
	c, _, _ := commandConversationForTest(t)
	peer := channel.Peer{UserID: "u1"}
	state, err := c.commandState(peer)
	if err != nil {
		t.Fatal(err)
	}
	unlock, err := c.runtime.Mgr.AcquireComposerTurnLock(state.GetID(), state)
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	if err := c.resumeSession(t.Context(), peer, state.GetID()); err != nil {
		t.Errorf("reselecting the current session: %v", err)
	}
	c.channel.Settings = map[string]string{"session_busy_text": "Please wait"}
	_, err = c.Deliver(t.Context(), channel.Delivery{Channel: "max/prod", Peer: peer, Message: channel.IncomingMessage{Key: "busy", Text: "hello"}})
	if e, ok := err.(*extensions.HostCallError); !ok || e.Code != "busy" || e.Message != "Please wait" {
		t.Fatalf("busy message: %v", err)
	}
}

func TestResumeRefusesSessionOwnedByAnotherSurface(t *testing.T) {
	conversation, _, _ := commandConversationForTest(t)
	peer := channel.Peer{UserID: "u1"}
	if _, err := conversation.sessionFor(peer); err != nil {
		t.Fatal(err)
	}
	private, err := conversation.runtime.Mgr.HandleSessionNew(context.Background(), acp.SessionNewParams{CWD: conversation.runtime.Paths.CWD})
	if err != nil {
		t.Fatal(err)
	}
	if err := conversation.resumeSession(t.Context(), peer, private.SessionID); err == nil {
		t.Fatal("an unrelated session was resumed")
	}
	result, err := conversation.commandResume(context.Background(), channel.CommandRequest{Peer: peer, Message: channel.CommandMessage{Key: "mid-private", Name: "resume", Arguments: private.SessionID}})
	if err != nil || result.Kind != "answer" || result.SessionID == private.SessionID {
		t.Fatalf("private resume result %+v, %v", result, err)
	}
}

func TestContributedCommandModeRequiresAdministrator(t *testing.T) {
	conversation, _, _ := commandConversationForTest(t)
	request := channel.CommandRequest{Peer: channel.Peer{UserID: "u2", ChatID: "g1", IsGroup: true}}
	if _, err := conversation.finishContributedCommand(context.Background(), request, contributedCommandResult{Mode: "agent"}, nil); err == nil {
		t.Fatal("a non-admin changed session mode")
	}
}

func TestLegacyBindingWithoutProvenanceResetsToChannelSession(t *testing.T) {
	conversation, _, storePath := commandConversationForTest(t)
	peer := channel.Peer{UserID: "u1"}
	if err := os.WriteFile(storePath, []byte(`{"user:u1":"sess_private"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	store, err := channel.OpenBindingStore(storePath)
	if err != nil {
		t.Fatal(err)
	}
	conversation.sessions = store
	id, err := conversation.sessionFor(peer)
	if err != nil {
		t.Fatal(err)
	}
	if id != channel.SessionID("max", "prod", peer) || id == "sess_private" {
		t.Fatalf("legacy binding resolved to %q", id)
	}
	if err := conversation.resumeSession(t.Context(), peer, "sess_private"); err == nil {
		t.Fatal("legacy private session remained resumable")
	}
}

func TestGroupAccessChecksThePersonAndNarrowsTheirTools(t *testing.T) {
	conversation, _, _ := commandConversationForTest(t)
	policy := conversation.runtime.Mgr.Cfg().Extensions.Channels["max/prod"]
	policy.DefaultAccess = "admins"
	policy.Chats = map[string]config.ExtensionChannelChatPolicy{
		"admins-only": {Access: "admins"},
		"listed":      {Access: "allow", Users: []string{"u2"}},
		"open":        {Access: "allow"},
		"denied":      {Access: "deny"},
		"inherited":   {},
	}
	conversation.runtime.Mgr.Cfg().Extensions.Channels["max/prod"] = policy
	for _, test := range []struct {
		chatID  string
		userID  string
		allowed bool
	}{
		{chatID: "admins-only", userID: "u1", allowed: true},
		{chatID: "admins-only", userID: "u2"},
		{chatID: "listed", userID: "u1", allowed: true},
		{chatID: "listed", userID: "u2", allowed: true},
		{chatID: "listed", userID: "u3"},
		{chatID: "open", userID: "u3", allowed: true},
		{chatID: "denied", userID: "u1"},
		{chatID: "inherited", userID: "u1", allowed: true},
		{chatID: "inherited", userID: "u2"},
	} {
		t.Run(test.chatID+"/"+test.userID, func(t *testing.T) {
			peer := channel.Peer{UserID: test.userID, ChatID: test.chatID, IsGroup: true}
			if err := conversation.checkPeerAccess(peer); (err == nil) != test.allowed {
				t.Fatalf("access = %v, want allowed %v", err, test.allowed)
			}
		})
	}
	if got := conversation.restrictionFor(channel.Peer{UserID: "u1", ChatID: "open", IsGroup: true}); got != nil {
		t.Fatalf("admin restriction = %+v", got)
	}
	for _, userID := range []string{"u2", "u3"} {
		got := conversation.restrictionFor(channel.Peer{UserID: userID, ChatID: "open", IsGroup: true})
		if got == nil || !got.AskAlways || !got.ConfineToWorkspace || got.Allows("run_command") || !got.Allows("read") {
			t.Fatalf("non-admin restriction = %+v", got)
		}
	}
	if got := conversation.restrictionFor(channel.Peer{UserID: "u3"}); got == nil || !got.AskAlways || !got.ConfineToWorkspace || got.Allows("run_command") {
		t.Fatalf("direct non-admin restriction = %+v", got)
	}
}

func TestDirectPermissionCardShowsPromptBody(t *testing.T) {
	sender, platform, runner, _ := messengerSenderForTest(t, extensions.ChannelFeatures{Cards: true})
	conversation, _, _ := commandConversationForTest(t)
	conversation.channel.Features.Cards = true
	conversation.channel.PermissionsSurface = true
	conversation.runner = runner
	sender.conversation = conversation
	var card channel.AskRequest
	platform.answer = func(call messengerTestCall) (json.RawMessage, error) {
		card = call.payload.(channel.AskRequest)
		_, err := runner.AnswerAsk(channel.AskAnswer{
			Channel: card.Channel, AskID: card.AskID, Choice: "allow", Peer: sender.delivery.Peer,
		})
		return json.RawMessage(`{"ok":true}`), err
	}
	const body = `Arguments: {"command":"ls -la"}`
	result, err := sender.RequestPermission(t.Context(), acp.PermissionRequestParams{
		ToolCall: acp.PermissionToolCall{Name: "run_command", Title: "Run: run_command", Content: []acp.ToolCallResultItem{
			{Type: "content", Content: acp.ContentBlock{Type: "text", Text: body}},
		}},
		Options: []acp.PermissionOption{{OptionID: "allow", Name: "Allow"}},
	})
	if err != nil || result.Outcome != "selected" || result.OptionID != "allow" {
		t.Fatalf("answer %+v, err %v", result, err)
	}
	if card.Conversation != "user:u1" || card.Text != "Run: run_command\n\n"+body {
		t.Fatalf("permission card %+v", card)
	}
}

func TestGroupPermissionReachesAdminsDespiteGroupCardsBeingDisabled(t *testing.T) {
	conversation, _, _ := commandConversationForTest(t)
	conversation.channel.Driver = "messenger"
	conversation.channel.Settings = map[string]string{"approval_requested_text": "Запрос отправлен администратору."}
	conversation.channel.Features.Cards = true
	conversation.channel.PermissionsSurface = true
	platform := &messengerTestPlatform{}
	outbox, err := channel.OpenOutbox(filepath.Join(t.TempDir(), "outbox.json"))
	if err != nil {
		t.Fatal(err)
	}
	runner, err := channel.NewRunner(channel.RunnerOptions{
		Entry: extensions.Entry{Manifest: extensions.Manifest{API: 3, ID: "max"}}, Channel: conversation.channel,
		Platform: platform, Conversation: conversation, Outbox: outbox,
		NewService: func(extensions.Host) (channel.LongService, error) { return nil, nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	conversation.runner = runner
	policy := conversation.runtime.Mgr.Cfg().Extensions.Channels["max/prod"]
	policy.Admins = []string{"u1", "u2"}
	disabled := false
	policy.Chats["g1"] = config.ExtensionChannelChatPolicy{Access: "allow", Presentation: &config.ExtensionChannelPresentation{Cards: &disabled}}
	conversation.runtime.Mgr.Cfg().Extensions.Channels["max/prod"] = policy
	peer := channel.Peer{UserID: "u3", ChatID: "g1", IsGroup: true}
	features := conversation.presentationFor(peer)
	sender := &extensionMessengerSender{conversation: conversation, delivery: channel.Delivery{Channel: "max/prod", Peer: peer, TurnID: "turn-group"}, features: &features}
	type result struct {
		answer *acp.PermissionResult
		err    error
	}
	done := make(chan result, 1)
	go func() {
		answer, err := sender.RequestPermission(context.Background(), acp.PermissionRequestParams{
			ToolCall: acp.PermissionToolCall{Name: "http_request", Content: []acp.ToolCallResultItem{
				{Content: acp.ContentBlock{Type: "text", Text: "GET /private HTTP/1.1\nHost: example.org"}},
			}},
			Options: []acp.PermissionOption{{OptionID: "allow", Name: "Allow"}},
		})
		done <- result{answer: answer, err: err}
	}()
	deadline := time.Now().Add(2 * time.Second)
	for platform.count(channel.OpAsk) < 2 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	platform.mu.Lock()
	var requests []channel.AskRequest
	var notices []channel.SendRequest
	for _, call := range platform.calls {
		if call.operation == channel.OpSend {
			notices = append(notices, call.payload.(channel.SendRequest))
		}
		if call.operation == channel.OpAsk {
			requests = append(requests, call.payload.(channel.AskRequest))
		}
	}
	platform.mu.Unlock()
	if len(requests) != 2 {
		t.Fatalf("%d permission cards, want 2", len(requests))
	}
	if requests[0].UserID != "u1" {
		requests[0], requests[1] = requests[1], requests[0]
	}
	for index, adminID := range []string{"u1", "u2"} {
		if requests[index].Conversation != "user:"+adminID || requests[index].UserID != adminID {
			t.Fatalf("request %d = %+v", index, requests[index])
		}
		if !strings.HasSuffix(requests[index].Text, "\nhttp_request\n\nGET /private HTTP/1.1\nHost: example.org") {
			t.Errorf("missing request body for %s: %q", adminID, requests[index].Text)
		}
	}
	applied, err := runner.AnswerAsk(channel.AskAnswer{
		Channel: "max/prod", AskID: requests[1].AskID, Choice: "allow", Peer: channel.Peer{UserID: "u2"},
	})
	if err != nil || !applied {
		t.Fatalf("answer applied %v, err %v", applied, err)
	}
	outcome := <-done
	if outcome.err != nil || outcome.answer.Outcome != "selected" || outcome.answer.OptionID != "allow" {
		t.Fatalf("permission result %+v, err %v", outcome.answer, outcome.err)
	}
	for platform.count(channel.OpAskCancel) == 0 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if got := platform.count(channel.OpAskCancel); got != 1 {
		t.Fatalf("%d cancelled cards, want 1", got)
	}
	if len(notices) != 1 || notices[0].Conversation != "chat:g1" || notices[0].Text != "Запрос отправлен администратору." {
		t.Fatalf("group notice: %+v", notices)
	}
}

func TestDirectPermissionWithCardsDisabledExplainsRefusal(t *testing.T) {
	conversation, _, _ := commandConversationForTest(t)
	conversation.channel.Features.Cards = true
	conversation.channel.PermissionsSurface = true
	disabled := false
	features := extensions.ChannelFeatures{Cards: disabled}
	sender := &extensionMessengerSender{conversation: conversation, delivery: channel.Delivery{Channel: "max/prod", Peer: channel.Peer{UserID: "u1"}}, features: &features}
	result, err := sender.RequestPermission(context.Background(), acp.PermissionRequestParams{
		Options: []acp.PermissionOption{{OptionID: "allow", Name: "Allow"}},
	})
	if err != nil || result.Outcome != "cancelled" || result.Reason == "" {
		t.Fatalf("result %+v, err %v", result, err)
	}
}

func TestContributedCommandRequiresAdminBeforeExecution(t *testing.T) {
	conversation, _, _ := commandConversationForTest(t)
	if err := conversation.checkContributedCommandAccess(channel.Peer{UserID: "u2", ChatID: "g1", IsGroup: true}); err == nil {
		t.Fatal("non-admin allowed")
	}
	if err := conversation.checkContributedCommandAccess(channel.Peer{UserID: "u1"}); err != nil {
		t.Fatal(err)
	}
}

func TestContributedCommandHostUsesConversationWorkspace(t *testing.T) {
	conversation, _, _ := commandConversationForTest(t)
	base := &extensions.LocalHost{Home: "home", CWD: "base"}
	conversation.host = base
	host := conversation.commandHost("conversation").(*extensions.LocalHost)
	if host.CWD != "conversation" || host.Home != "home" || base.CWD != "base" {
		t.Fatalf("host = %+v, base = %+v", host, base)
	}
}

func TestDirectNonAdminCannotApproveOwnPermission(t *testing.T) {
	conversation, _, _ := commandConversationForTest(t)
	policy := conversation.runtime.Mgr.Cfg().Extensions.Channels["max/prod"]
	policy.Admins = nil
	conversation.runtime.Mgr.Cfg().Extensions.Channels["max/prod"] = policy
	conversation.channel.Driver = "messenger"
	conversation.channel.Features.Cards = true
	conversation.channel.PermissionsSurface = true
	outbox, err := channel.OpenOutbox(filepath.Join(t.TempDir(), "outbox.json"))
	if err != nil {
		t.Fatal(err)
	}
	runner, err := channel.NewRunner(channel.RunnerOptions{Entry: extensions.Entry{Manifest: extensions.Manifest{API: 3, ID: "max"}}, Channel: conversation.channel, Platform: &messengerTestPlatform{}, Conversation: conversation, Outbox: outbox, NewService: func(extensions.Host) (channel.LongService, error) { return nil, nil }})
	if err != nil {
		t.Fatal(err)
	}
	conversation.runner = runner
	sender := &extensionMessengerSender{conversation: conversation, delivery: channel.Delivery{Channel: "max/prod", Peer: channel.Peer{UserID: "u2"}}}
	result, err := sender.RequestPermission(context.Background(), acp.PermissionRequestParams{Options: []acp.PermissionOption{{OptionID: "allow", Name: "Allow"}}})
	if err != nil || result.Outcome != "cancelled" {
		t.Fatalf("result %+v, err %v", result, err)
	}
}

func TestResumeAllPolicyAndSelection(t *testing.T) {
	c, _, path := commandConversationForTest(t)
	direct := channel.Peer{UserID: "u1"}
	group := channel.Peer{UserID: "u1", ChatID: "g1", IsGroup: true}
	member := channel.Peer{UserID: "u2", ChatID: "g1", IsGroup: true, IsAdmin: true}
	local, err := c.commandState(direct)
	if err != nil {
		t.Fatal(err)
	}
	local.AddMessage(llm.Message{Role: llm.RoleUser, Content: "direct"})
	other, err := c.commandState(group)
	if err != nil {
		t.Fatal(err)
	}
	other.AddMessage(llm.Message{Role: llm.RoleUser, Content: "group"})
	web, err := c.runtime.Mgr.EnsureHTTPSessionAs(t.Context(), "sess_web", c.runtime.Paths.CWD, "webui")
	if err != nil {
		t.Fatal(err)
	}
	web.AddMessage(llm.Message{Role: llm.RoleUser, Content: "web title"})
	run := func(peer channel.Peer, query string) channel.CommandResult {
		t.Helper()
		result, err := c.Command(t.Context(), channel.CommandRequest{Peer: peer, Message: channel.CommandMessage{Name: "resume", Arguments: query}})
		if err != nil {
			t.Fatal(err)
		}
		return result
	}
	policies := c.runtime.Mgr.Cfg().Extensions.Channels
	p := policies["max/prod"]
	p.ResumeAll = []string{"u1"}
	policies["max/prod"] = p
	labels := map[string]string{}
	for _, option := range run(direct, "").Options {
		labels[option.ID] = option.Label
	}
	if !strings.HasPrefix(labels[local.GetID()], "[this chat]") || !strings.HasPrefix(labels[other.GetID()], "[chat:g1]") || !strings.HasPrefix(labels[web.GetID()], "[web]") {
		t.Fatalf("labels %v", labels)
	}
	if result := run(group, ""); len(result.Options) != 1 || result.Options[0].ID != other.GetID() {
		t.Fatalf("direct grant leaked to group %+v", result)
	}
	if result := run(direct, "web title"); result.SessionID != web.GetID() {
		t.Fatalf("title selection %+v", result)
	}
	c.sessions, err = channel.OpenBindingStore(path)
	if err != nil {
		t.Fatal(err)
	}
	check := func(peer channel.Peer, want string) {
		t.Helper()
		if got, err := c.sessionFor(peer); err != nil || got != want {
			t.Fatalf("peer %+v got %q want %q err %v", peer, got, want, err)
		}
	}
	check(direct, web.GetID())
	if c.ownsSession(direct, web.GetID()) {
		t.Fatal("selection transferred ownership")
	}
	c.bind(web.GetID(), direct, web)
	p.ResumeAll = nil
	p.Chats["g1"] = config.ExtensionChannelChatPolicy{Access: "allow", ResumeAll: []string{"u1"}}
	policies["max/prod"] = p
	check(direct, local.GetID())
	if _, ok := c.binding(web.GetID()); ok {
		t.Fatal("revoked session still mirrored")
	}
	if result := run(group, web.GetID()); result.SessionID != web.GetID() {
		t.Fatalf("group selection %+v", result)
	}
	check(member, other.GetID())
	check(group, web.GetID())
	if !c.SessionCurrent(member, other.GetID()) || c.SessionCurrent(member, web.GetID()) ||
		!c.SessionCurrent(group, web.GetID()) || c.SessionCurrent(group, other.GetID()) {
		t.Fatal("outgoing group messages did not follow the original sender's session")
	}
	if _, err := c.Command(t.Context(), channel.CommandRequest{Peer: member, Message: channel.CommandMessage{Name: "resume"}}); err == nil {
		t.Fatal("guest admin flag granted access")
	}
}

func TestResumeAllHonorsWorkspaceAndBusySession(t *testing.T) {
	c, _, _ := commandConversationForTest(t)
	peer := channel.Peer{UserID: "u1"}
	c.runtime.Mgr.Cfg().Extensions.Channels["max/prod"] = config.ExtensionChannelPolicy{Admins: []string{"u1"}, ResumeAll: []string{"u1"}}
	c.channel.Settings = map[string]string{"resume_busy_text": "Busy", "resume_workspace_template": "Wrong {actual}"}
	state, err := c.runtime.Mgr.EnsureHTTPSessionAs(t.Context(), "sess_other", c.runtime.Paths.CWD, "web")
	if err != nil {
		t.Fatal(err)
	}
	c.enter(state.GetID())
	if err := c.resumeSession(t.Context(), peer, state.GetID()); err == nil || !strings.Contains(err.Error(), "Busy") {
		t.Fatalf("busy: %v", err)
	}
	c.leave(state.GetID())
	c.channel.Workspace = t.TempDir()
	if err := c.resumeSession(t.Context(), peer, state.GetID()); err == nil || !strings.Contains(err.Error(), "Wrong "+state.GetCWD()) {
		t.Fatalf("workspace: %v", err)
	}
	if c.sessions.Selected(peer.Conversation()) != "" {
		t.Fatal("failed switch changed selection")
	}
}

func TestMessengerContextTitleModelAndTemplates(t *testing.T) {
	c, _, _ := commandConversationForTest(t)
	peer := channel.Peer{UserID: "u1"}
	cfg := c.runtime.Mgr.Cfg()
	cfg.Agent.Model = "test/model"
	cfg.Models[0].MaxContextTokens = 42000
	state, err := c.commandState(peer)
	if err != nil {
		t.Fatal(err)
	}
	state.SetTitlePinned("Pinned {model}")
	state.SetLastContextBreakdown(&session.ContextBreakdown{Conversation: 23, EstimatedTotal: 23})
	c.channel.Settings = map[string]string{"context_header_template": "Usage {title}", "context_conversation_text": "Messages", "context_row_template": "{label}={tokens}", "context_total_template": "Sum {tokens}"}
	result, err := c.commandContext(t.Context(), channel.CommandRequest{Peer: peer})
	if err != nil {
		t.Fatal(err)
	}
	for _, part := range []string{"Usage Pinned {model}", "test/model", "42000", "Messages=23", "Sum 23"} {
		if !strings.Contains(result.Text, part) {
			t.Fatalf("missing %q in %q", part, result.Text)
		}
	}
	if strings.Contains(result.Text, state.GetID()) {
		t.Fatalf("id in %q", result.Text)
	}
}
