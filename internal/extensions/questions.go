package extensions

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"sync"
	"time"
)

type extensionQuestionWait struct {
	owner     string
	sessionID string
	answer    chan extensionQuestionAnswer
}

type extensionQuestionAnswer struct {
	result json.RawMessage
	err    error
}

type ExtensionQuestionBroker struct {
	home  string
	mu    sync.Mutex
	waits map[string]extensionQuestionWait
}

var extensionQuestionBrokers sync.Map

func QuestionBrokerForHome(home string) *ExtensionQuestionBroker {
	if broker, ok := extensionQuestionBrokers.Load(home); ok {
		return broker.(*ExtensionQuestionBroker)
	}
	broker := &ExtensionQuestionBroker{home: home, waits: map[string]extensionQuestionWait{}}
	actual, _ := extensionQuestionBrokers.LoadOrStore(home, broker)
	return actual.(*ExtensionQuestionBroker)
}

func (b *ExtensionQuestionBroker) Ask(ctx context.Context, home, owner, sessionID string, data json.RawMessage) (json.RawMessage, error) {
	var body struct {
		Questions []json.RawMessage `json:"questions"`
		TimeoutMS int               `json:"timeout_ms,omitempty"`
	}
	if len(data) > 64<<10 || json.Unmarshal(data, &body) != nil || len(body.Questions) == 0 {
		return nil, errors.New("questions.ask requires a nonempty questions array of at most 64 KiB")
	}
	for _, question := range body.Questions {
		var value map[string]any
		if err := json.Unmarshal(question, &value); err != nil {
			return nil, errors.New("each question must be an object with question text")
		}
		text, ok := value["question"].(string)
		if !ok || strings.TrimSpace(text) == "" {
			return nil, errors.New("each question must be an object with question text")
		}
	}
	timeout := 30 * time.Second
	if body.TimeoutMS > 0 {
		if body.TimeoutMS > 300000 {
			return nil, errors.New("question timeout_ms exceeds 300000")
		}
		timeout = time.Duration(body.TimeoutMS) * time.Millisecond
	}
	var random [16]byte
	if _, err := rand.Read(random[:]); err != nil {
		return nil, err
	}
	requestID := "qext_" + hex.EncodeToString(random[:])
	wait := extensionQuestionWait{owner: owner, sessionID: sessionID, answer: make(chan extensionQuestionAnswer, 1)}
	b.mu.Lock()
	b.waits[requestID] = wait
	b.mu.Unlock()
	defer func() {
		b.mu.Lock()
		delete(b.waits, requestID)
		b.mu.Unlock()
	}()
	payload, _ := json.Marshal(map[string]any{
		"request_id": requestID, "extension": owner, "session_id": sessionID, "questions": body.Questions,
	})
	EventBusForHome(home).PublishEvent(Event{Type: "question.asked", SessionID: sessionID, Data: payload})
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-timer.C:
		return nil, errors.New("question timed out without an answer")
	case answer := <-wait.answer:
		return answer.result, answer.err
	}
}

func (b *ExtensionQuestionBroker) Answer(owner, sessionID, requestID string, data json.RawMessage) error {
	var body struct {
		Answers [][]string `json:"answers"`
		Error   string     `json:"error,omitempty"`
	}
	if err := json.Unmarshal(data, &body); err != nil {
		return err
	}
	b.mu.Lock()
	wait, ok := b.waits[requestID]
	if !ok || wait.owner != owner || wait.sessionID != sessionID {
		b.mu.Unlock()
		return errors.New("question is not waiting or belongs to another extension")
	}
	delete(b.waits, requestID)
	b.mu.Unlock()
	answer := extensionQuestionAnswer{}
	if strings.TrimSpace(body.Error) != "" {
		answer.err = errors.New(body.Error)
	} else {
		answer.result, _ = json.Marshal(map[string]any{"answers": body.Answers})
	}
	wait.answer <- answer
	EventBusForHome(b.home).PublishEvent(Event{Type: "question.answered", SessionID: sessionID, Data: json.RawMessage(`{"request_id":` + strconv.Quote(requestID) + `}`)})
	return nil
}
