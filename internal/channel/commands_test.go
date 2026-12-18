package channel

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/EvilFreelancer/coddy-agent/internal/extensions"
)

type commandConversation struct {
	ConversationFunc
	result CommandResult
	err    error
}

func (c *commandConversation) Command(context.Context, CommandRequest) (CommandResult, error) {
	return c.result, c.err
}

func TestRunnerCommandNeedsFeatureAndScope(t *testing.T) {
	conversation := &commandConversation{result: CommandResult{Kind: "answer", Text: "ok"}}
	runner := runnerForTest(t, &fakePlatform{}, conversation, func(extensions.Host) LongService { return nil })
	request := CommandRequest{Channel: "max/prod", Peer: Peer{UserID: "u1"}, Message: CommandMessage{Key: "mid-1", Name: "context"}}
	if _, err := runner.Command(context.Background(), request); err == nil {
		t.Fatal("command without features.commands was accepted")
	}
	runner.sender.features.Commands = true
	if _, err := runner.Command(context.Background(), request); err == nil {
		t.Fatal("command without channels.commands scope was accepted")
	}
	runner.entry.Permissions = []string{"channels.commands"}
	result, err := runner.Command(context.Background(), request)
	if err != nil || !result.OK || result.Kind != "answer" || result.Text != "ok" {
		t.Fatalf("result %+v, err %v", result, err)
	}
}

func TestRunnerCommandTurnsExpectedFailuresIntoVisibleAnswers(t *testing.T) {
	runner := runnerForTest(t, &fakePlatform{}, &commandConversation{err: &extensions.HostCallError{Code: "permission_denied", Message: "this chat is not allowed"}}, func(extensions.Host) LongService { return nil })
	runner.sender.features.Commands = true
	runner.entry.Permissions = []string{"channels.commands"}
	result, err := runner.Command(context.Background(), CommandRequest{Channel: "max/prod", Peer: Peer{UserID: "u1"}, Message: CommandMessage{Key: "mid-1", Name: "model"}})
	if err != nil || !result.OK || result.Kind != "answer" || result.Text != "this chat is not allowed" {
		t.Fatalf("result %+v, err %v", result, err)
	}
}

func TestRunnerPromptCommandReturnsBeforeCardAnswer(t *testing.T) {
	platform := &fakePlatform{}
	started := make(chan Delivery, 1)
	conversation := &commandConversation{result: CommandResult{Kind: "prompt", Text: "/goal test"}}
	var runner *Runner
	conversation.ConversationFunc = func(ctx context.Context, delivery Delivery) (Answer, error) {
		started <- delivery
		answer, err := runner.Ask(ctx, AskRequest{
			Channel: "max/prod", Conversation: delivery.Peer.Conversation(), UserID: delivery.Peer.UserID,
			AskID: "ask-command", Kind: "permission", Text: "Allow?", TimeoutMS: 5000,
			Options: []AskOption{{ID: "allow", Label: "Allow"}},
		})
		if err != nil {
			return Answer{}, err
		}
		return Answer{Text: answer.Choice}, nil
	}
	runner = runnerForTest(t, platform, conversation, func(extensions.Host) LongService {
		return longServiceFunc(func(ctx context.Context) (json.RawMessage, error) {
			<-ctx.Done()
			return nil, ctx.Err()
		})
	})
	runner.sender.features.Commands = true
	runner.entry.Permissions = []string{"channels.commands"}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- runner.Run(ctx) }()
	defer func() {
		cancel()
		if err := <-done; !errors.Is(err, context.Canceled) {
			t.Errorf("runner shutdown: %v", err)
		}
	}()

	request := CommandRequest{
		Channel: "max/prod", Peer: Peer{UserID: "u1"}, Message: CommandMessage{Key: "mid-1", Name: "goal"},
	}
	body, _ := json.Marshal(request)
	raw, err := runner.ChannelHost().Call(context.Background(), extensions.HostRequest{Operation: "channel.command", Data: body})
	if err != nil {
		t.Fatal(err)
	}
	var result CommandResult
	if err := json.Unmarshal(raw, &result); err != nil {
		t.Fatal(err)
	}
	if !result.OK || result.Kind != "answer" || result.Text != "" {
		t.Fatalf("command result %+v", result)
	}
	var delivery Delivery
	select {
	case delivery = <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("prompt command did not start its asynchronous turn")
	}
	if delivery.TurnID == "" || delivery.Message.Key != "mid-1:prompt" {
		t.Fatalf("delivery %+v", delivery)
	}
	deadline := time.Now().Add(2 * time.Second)
	for platform.count(OpAsk) == 0 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if platform.count(OpAsk) != 1 {
		t.Fatal("permission card was not published")
	}
	body, _ = json.Marshal(AskAnswer{Channel: "max/prod", AskID: "ask-command", Choice: "allow", Peer: delivery.Peer})
	raw, err = runner.ChannelHost().Call(context.Background(), extensions.HostRequest{Operation: "channel.answer", Data: body})
	if err != nil {
		t.Fatal(err)
	}
	var answer struct {
		Applied bool `json:"applied"`
	}
	if err := json.Unmarshal(raw, &answer); err != nil || !answer.Applied {
		t.Fatalf("answer response %s, err %v", raw, err)
	}
	for len(sentRequests(platform)) == 0 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	sent := sentRequests(platform)
	if len(sent) != 1 || sent[0].Text != "allow" || sent[0].Key == "" {
		t.Fatalf("sent %+v", sent)
	}
}

func TestCommandFailureUsesChannelSetting(t *testing.T) {
	r := runnerForTest(t, &fakePlatform{}, &commandConversation{err: errors.New("internal details")}, nil)
	r.entry.Permissions = []string{"channels.commands"}
	r.sender.features.Commands = true
	r.settings = map[string]string{"command_error_text": "Try later"}
	result, err := r.Command(t.Context(), CommandRequest{Channel: r.Name(), Peer: Peer{UserID: "alice"}, Message: CommandMessage{Key: "m1", Name: "model"}})
	if err != nil || result.Text != "Try later" {
		t.Fatalf("result %+v, %v", result, err)
	}
}

func TestAdmissionRequiresScopeChannelAndPeer(t *testing.T) {
	r := runnerForTest(t, &fakePlatform{}, &commandConversation{}, nil)
	for _, tc := range []struct{ body, code string }{
		{`{"channel":"max/prod","peer":{"user_id":"alice"}}`, "permission_denied"},
		{`{"channel":"max/other","peer":{"user_id":"alice"}}`, "invalid_request"},
		{`{"channel":"max/prod","peer":{"user_id":"alice","is_group":true}}`, "invalid_request"},
		{`{"channel":"max/prod","peer":{"user_id":"alice"}}`, "unavailable"},
	} {
		_, err := r.ChannelHost().Call(t.Context(), extensions.HostRequest{Operation: "channel.admitted", Data: json.RawMessage(tc.body)})
		var callErr *extensions.HostCallError
		if !errors.As(err, &callErr) || callErr.Code != tc.code {
			t.Fatalf("%s: %v, want %s", tc.body, err, tc.code)
		}
		r.entry.Permissions = []string{"channels.serve"}
	}
}
