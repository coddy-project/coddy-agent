package serve

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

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
	if err := conversation.resumeSession(peer, first); err != nil {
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

func TestBindingStoreRejectsActiveClear(t *testing.T) {
	conversation, _, _ := commandConversationForTest(t)
	peer := channel.Peer{UserID: "u1"}
	id, err := conversation.sessionFor(peer)
	if err != nil {
		t.Fatal(err)
	}
	conversation.enter(id)
	defer conversation.leave(id)
	if _, err := conversation.clearSession(peer); err == nil {
		t.Fatal("clear during an active turn was allowed")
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
	if err := conversation.resumeSession(peer, private.SessionID); err == nil {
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
	if err := conversation.resumeSession(peer, "sess_private"); err == nil {
		t.Fatal("legacy private session remained resumable")
	}
}
