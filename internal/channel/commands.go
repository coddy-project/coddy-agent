package channel

import (
	"context"
	"errors"

	"github.com/EvilFreelancer/coddy-agent/internal/extensions"
)

type CommandMessage struct {
	Key       string `json:"key"`
	Name      string `json:"name"`
	Arguments string `json:"arguments,omitempty"`
}

type CommandRequest struct {
	Channel string         `json:"channel"`
	Peer    Peer           `json:"peer"`
	Message CommandMessage `json:"message"`
}

type CommandOption struct {
	ID    string `json:"id"`
	Label string `json:"label"`
}

type CommandResult struct {
	OK        bool            `json:"ok"`
	Kind      string          `json:"kind,omitempty"`
	Name      string          `json:"name,omitempty"`
	Text      string          `json:"text,omitempty"`
	Format    string          `json:"format,omitempty"`
	SessionID string          `json:"session_id,omitempty"`
	Options   []CommandOption `json:"options,omitempty"`
	Message   string          `json:"message,omitempty"`
	Prompt    string          `json:"prompt,omitempty"`
	Mode      string          `json:"mode,omitempty"`
}

type Commander interface {
	Command(context.Context, CommandRequest) (CommandResult, error)
}

func (r *Runner) Command(ctx context.Context, request CommandRequest) (CommandResult, error) {
	if !r.sender.features.Commands {
		return CommandResult{}, &extensions.HostCallError{Code: "unavailable", Message: "the extension did not declare features.commands"}
	}
	if !r.entry.AllowsHostOperation("channel.command") {
		return CommandResult{}, &extensions.HostCallError{Code: "permission_denied", Message: "host operation is not granted: channel.command"}
	}
	if request.Channel != r.name || request.Message.Key == "" || request.Message.Name == "" {
		return CommandResult{}, &extensions.HostCallError{Code: "invalid_request", Message: "channel.command needs channel, message key and name"}
	}
	if err := r.validatePeer(request.Peer); err != nil {
		return CommandResult{}, err
	}
	commander, ok := r.conversation.(Commander)
	if !ok {
		return CommandResult{}, errors.New("channel commands are unavailable")
	}
	result, err := commander.Command(ctx, request)
	if err != nil {
		return CommandResult{}, err
	}
	result.OK = true
	if result.Kind == "" {
		result.Kind = "answer"
	}
	return result, nil
}
