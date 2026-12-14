package channel

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"strings"
	"time"

	"github.com/EvilFreelancer/coddy-agent/internal/extensions"
)

const OpAskCancel = "channel.ask_cancel"

type AskOption struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	Hint  string `json:"hint,omitempty"`
}

type AskRequest struct {
	Channel      string      `json:"channel"`
	Conversation string      `json:"conversation"`
	UserID       string      `json:"user_id,omitempty"`
	AskID        string      `json:"ask_id"`
	Kind         string      `json:"kind"`
	Text         string      `json:"text"`
	Options      []AskOption `json:"options"`
	Custom       bool        `json:"custom,omitempty"`
	Multiple     bool        `json:"multiple,omitempty"`
	TimeoutMS    int         `json:"timeout_ms"`
}

type AskAnswer struct {
	Channel string   `json:"channel"`
	AskID   string   `json:"ask_id"`
	Choice  string   `json:"choice,omitempty"`
	Choices []string `json:"choices,omitempty"`
	Text    string   `json:"text,omitempty"`
	Peer    Peer     `json:"peer"`
}

type AskResult struct {
	Choice    string   `json:"choice,omitempty"`
	Choices   []string `json:"choices,omitempty"`
	Text      string   `json:"text,omitempty"`
	Cancelled bool     `json:"cancelled,omitempty"`
}

type pendingAsk struct {
	request AskRequest
	answer  chan AskAnswer
}

func (r *Runner) Ask(ctx context.Context, request AskRequest) (AskResult, error) {
	if request.Channel != r.name || request.Kind != "permission" && request.Kind != "question" || strings.TrimSpace(request.Text) == "" || len(request.Text) > 64<<10 {
		return AskResult{}, &extensions.HostCallError{Code: "invalid_request", Message: "invalid channel.ask request"}
	}
	if request.Conversation == "" || len(request.Options) > 32 || len(request.Options) == 0 && !request.Custom {
		return AskResult{}, &extensions.HostCallError{Code: "invalid_request", Message: "channel.ask needs a conversation and 1 to 32 options"}
	}
	seen := map[string]bool{}
	for index := range request.Options {
		option := &request.Options[index]
		if option.ID == "" {
			option.ID = fmt.Sprintf("%c", 'a'+index)
		}
		if option.ID == "" || len(option.ID) > 128 || len(option.Label) > 4096 || seen[option.ID] {
			return AskResult{}, &extensions.HostCallError{Code: "invalid_request", Message: "channel.ask options are invalid or duplicated"}
		}
		seen[option.ID] = true
	}
	if request.AskID == "" {
		request.AskID = newAskID()
	}
	if request.TimeoutMS == 0 {
		request.TimeoutMS = r.manifestAskTimeout()
	}
	if request.TimeoutMS < 1000 || request.TimeoutMS > 3600000 {
		return AskResult{}, &extensions.HostCallError{Code: "invalid_request", Message: "channel.ask timeout is outside 1 second to 1 hour"}
	}
	pending := &pendingAsk{request: request, answer: make(chan AskAnswer, 1)}
	r.askMu.Lock()
	if r.asks == nil {
		r.asks = map[string]*pendingAsk{}
	}
	if r.asks[request.AskID] != nil {
		r.askMu.Unlock()
		return AskResult{}, &extensions.HostCallError{Code: "invalid_request", Message: "ask_id is already waiting"}
	}
	r.asks[request.AskID] = pending
	r.askMu.Unlock()
	defer func() {
		r.askMu.Lock()
		if r.asks[request.AskID] == pending {
			delete(r.asks, request.AskID)
		}
		r.askMu.Unlock()
	}()
	if err := r.sender.call(ctx, request.Conversation, true, OpAsk, request, nil); err != nil {
		return AskResult{Cancelled: true}, err
	}
	timer := time.NewTimer(time.Duration(request.TimeoutMS) * time.Millisecond)
	defer timer.Stop()
	select {
	case answer := <-pending.answer:
		return AskResult{Choice: answer.Choice, Choices: answer.Choices, Text: answer.Text}, nil
	case <-ctx.Done():
		r.cancelAsk(request)
		return AskResult{Cancelled: true}, ctx.Err()
	case <-timer.C:
		r.cancelAsk(request)
		return AskResult{Cancelled: true}, nil
	}
}

func (r *Runner) AnswerAsk(answer AskAnswer) (bool, error) {
	if answer.Channel != r.name {
		return false, &extensions.HostCallError{Code: "invalid_request", Message: "channel.answer names another channel"}
	}
	r.askMu.Lock()
	pending := r.asks[answer.AskID]
	r.askMu.Unlock()
	if pending == nil {
		return false, nil
	}
	request := pending.request
	if answer.Peer.Conversation() != request.Conversation || request.UserID != "" && answer.Peer.UserID != request.UserID {
		return false, &extensions.HostCallError{Code: "permission_denied", Message: "this person cannot answer the card in another conversation"}
	}
	if request.Kind == "permission" && (answer.Choice == "" || len(answer.Choices) != 0 || answer.Text != "") {
		return false, &extensions.HostCallError{Code: "invalid_request", Message: "a permission answer needs exactly one choice"}
	}
	if answer.Text != "" && request.Kind == "question" && !request.Custom {
		return false, &extensions.HostCallError{Code: "invalid_request", Message: "this question does not accept a custom answer"}
	}
	choices := answer.Choices
	if answer.Choice != "" {
		choices = []string{answer.Choice}
	}
	if answer.Text == "" && len(choices) == 0 {
		return false, &extensions.HostCallError{Code: "invalid_request", Message: "an answer needs a choice or text"}
	}
	if len(choices) > 1 && !request.Multiple {
		return false, &extensions.HostCallError{Code: "invalid_request", Message: "this card accepts only one choice"}
	}
	valid := map[string]bool{}
	for _, option := range request.Options {
		valid[option.ID] = true
	}
	for _, choice := range choices {
		if !valid[choice] {
			return false, &extensions.HostCallError{Code: "invalid_request", Message: "unknown choice"}
		}
	}
	r.askMu.Lock()
	if r.asks[answer.AskID] != pending {
		r.askMu.Unlock()
		return false, nil
	}
	delete(r.asks, answer.AskID)
	r.askMu.Unlock()
	select {
	case pending.answer <- answer:
	default:
	}
	r.log.Info("extension channel card answered", "channel", r.name, "peer", answer.Peer.Conversation(), "user", answer.Peer.UserID, "ask", answer.AskID, "choice", answer.Choice, "custom", answer.Text != "")
	return true, nil
}

func (r *Runner) cancelAsk(request AskRequest) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = r.sender.call(ctx, request.Conversation, false, OpAskCancel, map[string]string{"channel": r.name, "ask_id": request.AskID}, nil)
}

func (r *Runner) manifestAskTimeout() int {
	if r.channelTimeout != 0 {
		return r.channelTimeout
	}
	return 300000
}

func newAskID() string {
	data := make([]byte, 12)
	if _, err := rand.Read(data); err != nil {
		return fmt.Sprintf("ask_%d", time.Now().UnixNano())
	}
	return "ask_" + hex.EncodeToString(data)
}
