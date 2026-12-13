package channel

import (
	"context"
	"testing"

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
