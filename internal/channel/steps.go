package channel

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/EvilFreelancer/coddy-agent/internal/extensions"
)

const OpStep = "channel.step"

const maxStepStates = 1000

type Step struct {
	ToolCallID string    `json:"tool_call_id"`
	Name       string    `json:"name,omitempty"`
	Kind       string    `json:"kind,omitempty"`
	Title      string    `json:"title"`
	Status     string    `json:"status"`
	Text       string    `json:"text,omitempty"`
	Seq        uint64    `json:"seq"`
	StartedAt  time.Time `json:"started_at,omitempty"`
	FinishedAt time.Time `json:"finished_at,omitempty"`
}

type StepRequest struct {
	Channel      string `json:"channel"`
	Conversation string `json:"conversation"`
	Peer         Peer   `json:"peer"`
	TurnID       string `json:"turn_id"`
	Key          string `json:"key"`
	MessageKey   string `json:"message_key,omitempty"`
	Step         Step   `json:"step"`
}

type StepResponse struct {
	OK         bool   `json:"ok"`
	MessageKey string `json:"message_key,omitempty"`
	Queued     bool   `json:"queued,omitempty"`
}

type stepState struct {
	MessageKey string `json:"message_key,omitempty"`
	Seq        uint64 `json:"seq"`
	Status     string `json:"status"`
}

type StepStore struct {
	path string

	mu     sync.Mutex
	states map[string]stepState
	order  []string
}

func StepStorePath(home, extensionID, channelID string) string {
	return filepath.Join(home, "extension-data", extensionID, "channel-"+channelID+"-steps.json")
}

func OpenStepStore(path string) (*StepStore, error) {
	store := &StepStore{path: path, states: map[string]stepState{}}
	if path == "" {
		return store, nil
	}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return store, nil
	}
	if err != nil {
		return nil, err
	}
	if len(data) == 0 {
		return store, nil
	}
	var stored struct {
		States map[string]stepState `json:"states"`
		Order  []string             `json:"order"`
	}
	if err := json.Unmarshal(data, &stored); err != nil {
		return nil, fmt.Errorf("read step state: %w", err)
	}
	if stored.States != nil {
		store.states = stored.States
	}
	store.order = stored.Order
	return store, nil
}

func (s *StepStore) Get(key string) (stepState, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	state, ok := s.states[key]
	return state, ok
}

func (s *StepStore) Put(key string, state stepState) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, exists := s.states[key]; !exists {
		s.order = append(s.order, key)
	}
	s.states[key] = state
	for len(s.order) > maxStepStates {
		delete(s.states, s.order[0])
		s.order = s.order[1:]
	}
	if s.path == "" {
		return nil
	}
	data, err := json.Marshal(map[string]any{"states": s.states, "order": s.order})
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0o700); err != nil {
		return err
	}
	temp := s.path + ".tmp"
	if err := os.WriteFile(temp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(temp, s.path)
}

func stepTerminal(status string) bool {
	switch status {
	case "completed", "failed", "cancelled":
		return true
	default:
		return false
	}
}

func (r *Runner) Step(ctx context.Context, delivery Delivery, step Step) (StepResponse, error) {
	r.sendMu.Lock()
	defer r.sendMu.Unlock()
	return r.step(ctx, delivery, step)
}

func (r *Runner) step(ctx context.Context, delivery Delivery, step Step) (StepResponse, error) {
	if !r.sender.features.Steps {
		return StepResponse{}, &extensions.HostCallError{Code: "unavailable", Message: "the extension did not declare features.steps"}
	}
	if delivery.Channel != r.name || delivery.TurnID == "" || step.ToolCallID == "" || step.Seq == 0 || len(step.ToolCallID) > 256 || len(step.Title) > 4096 || len(step.Text) > 256<<10 {
		return StepResponse{}, &extensions.HostCallError{Code: "invalid_request", Message: "invalid channel.step request"}
	}
	switch step.Status {
	case "pending", "in_progress", "completed", "failed", "cancelled":
	default:
		return StepResponse{}, &extensions.HostCallError{Code: "invalid_request", Message: "unknown step status"}
	}
	if err := r.validatePeer(delivery.Peer); err != nil {
		return StepResponse{}, err
	}
	key := delivery.TurnID + ":" + step.ToolCallID
	previous, found := r.steps.Get(key)
	if found && (step.Seq <= previous.Seq || stepTerminal(previous.Status)) {
		return StepResponse{OK: true, MessageKey: previous.MessageKey}, nil
	}
	request := StepRequest{
		Channel: r.name, Conversation: delivery.Peer.Conversation(), Peer: delivery.Peer,
		TurnID: delivery.TurnID, Key: key, MessageKey: previous.MessageKey, Step: step,
	}
	entry := OutboxEntry{Conversation: request.Conversation, SessionID: delivery.SessionID, Peer: &delivery.Peer, Key: key, StepRequest: &request}
	if r.outbox.Has(request.Conversation, key) {
		if err := r.outbox.Park(entry); err != nil {
			return StepResponse{}, err
		}
		return StepResponse{OK: true, MessageKey: previous.MessageKey, Queued: true}, nil
	}
	ctx = r.withSessionCheck(ctx, delivery.Peer, delivery.SessionID)
	response, err := r.sender.Step(ctx, request)
	if errors.Is(err, errSessionChanged) {
		return StepResponse{OK: true}, nil
	}
	if err != nil {
		r.recordError()
		if TransientFailure(err) {
			if parkErr := r.outbox.Park(entry); parkErr != nil {
				return StepResponse{}, parkErr
			}
			return StepResponse{OK: true, MessageKey: previous.MessageKey, Queued: true}, nil
		}
		return StepResponse{}, err
	}
	if response.MessageKey == "" {
		response.MessageKey = previous.MessageKey
	}
	response.OK = true
	if err := r.steps.Put(key, stepState{MessageKey: response.MessageKey, Seq: step.Seq, Status: step.Status}); err != nil {
		return StepResponse{}, err
	}
	r.recordDelivery()
	return response, nil
}

func (s *Sender) StepOnce(ctx context.Context, request StepRequest) (StepResponse, error) {
	var response StepResponse
	err := s.call(ctx, request.Conversation, true, OpStep, request, &response)
	return response, err
}

func (s *Sender) Step(ctx context.Context, request StepRequest) (StepResponse, error) {
	var response StepResponse
	pauses := s.retry.TextMS
	for attempt := 0; ; attempt++ {
		err := s.call(ctx, request.Conversation, true, OpStep, request, &response)
		if err == nil {
			return response, nil
		}
		if !TransientFailure(err) || attempt >= len(pauses) {
			return StepResponse{}, err
		}
		wait := time.Duration(pauses[attempt]) * time.Millisecond
		var failure *Failure
		if errors.As(err, &failure) && failure.RetryAfterMS > 0 {
			wait = min(time.Duration(failure.RetryAfterMS)*time.Millisecond, maxFailureWait)
		}
		if err := s.clock.wait(ctx, wait); err != nil {
			return StepResponse{}, err
		}
	}
}

func (r *Runner) validatePeer(peer Peer) error {
	if len(peer.UserID) == 0 || len(peer.UserID) > maxPeerID || peer.IsGroup && (len(peer.ChatID) == 0 || len(peer.ChatID) > maxPeerID) {
		return &extensions.HostCallError{Code: "invalid_request", Message: "peer.user_id is required, and a group also needs peer.chat_id"}
	}
	if len(peer.Display) > maxPeerName || strings.ContainsAny(peer.UserID+peer.ChatID, "\x00\r\n") {
		return &extensions.HostCallError{Code: "invalid_request", Message: "peer identity holds an invalid character or is too long"}
	}
	return nil
}
