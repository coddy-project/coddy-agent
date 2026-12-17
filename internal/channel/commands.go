package channel

import (
	"context"
	"errors"
	"strings"

	"github.com/EvilFreelancer/coddy-agent/internal/extensions"
)

type CommandMessage struct {
	Page      int    `json:"page,omitempty"`
	PageSize  int    `json:"page_size,omitempty"`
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

type HistoryLine struct {
	Role string `json:"role"`
	At   string `json:"at,omitempty"`
	Text string `json:"text"`
}

// HistoryPage holds either the latest lines or one zero-based transcript page.
type HistoryPage struct {
	Title   string        `json:"title,omitempty"`
	Total   int           `json:"total"`
	Lines   []HistoryLine `json:"lines,omitempty"`
	Page    int           `json:"page"`
	Pages   int           `json:"pages,omitempty"`
	Text    string        `json:"text,omitempty"`
	HasMore bool          `json:"has_more,omitempty"`
}

type CommandResult struct {
	Page      int             `json:"page,omitempty"`
	Pages     int             `json:"pages,omitempty"`
	Total     int             `json:"total,omitempty"`
	History   *HistoryPage    `json:"history,omitempty"`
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
	if err == nil && result.Kind == "prompt" {
		key := request.Message.Key + ":prompt"
		if len(key) > maxMessageKey {
			key = turnID("prompt", "", request.Message.Key) + ":prompt"
		}
		_, err = r.Deliver(ctx, Delivery{
			Channel: r.name, Peer: request.Peer, Async: true,
			Message: IncomingMessage{Key: key, Text: result.Text},
		})
		if err == nil {
			result = CommandResult{Kind: "answer"}
		}
	}
	if err != nil {
		text := r.setting("command_error_text", "The command could not be completed.")
		var callError *extensions.HostCallError
		if errors.As(err, &callError) {
			text = callError.Message
		} else if strings.HasPrefix(err.Error(), "usage:") || strings.Contains(err.Error(), "needs a value") {
			text = err.Error()
		} else {
			r.log.Warn("extension channel command failed", "channel", r.name, "command", request.Message.Name, "err", err)
		}
		result = CommandResult{Text: text}
	}
	result.OK = true
	if result.Kind == "" {
		result.Kind = "answer"
	}
	return result, nil
}
