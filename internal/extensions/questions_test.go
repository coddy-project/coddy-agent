package extensions

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestWASMQuestionAskPublishesAndWaitsForAnswer(t *testing.T) {
	home := t.TempDir()
	wasm, err := os.ReadFile(filepath.Join("testdata", "ask_question.wasm"))
	if err != nil {
		t.Fatal(err)
	}
	manifest := `{"api":2,"id":"asker","name":"Asker","version":"1","permissions":["questions.ask","questions.answer","events.read","events.content.read"],"backend":{"type":"wazero","entry":"backend.wasm","abi":1}}`
	store := NewStore(home)
	entry, err := store.Install(archive(t, map[string]string{"manifest.json": manifest, "backend.wasm": string(wasm)}))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.SetEnabled(entry.ID, entry.SHA256, true); err != nil {
		t.Fatal(err)
	}
	runtime, err := NewRuntime(home)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = runtime.Close(context.Background()) }()
	events, unsubscribe := EventBusForHome(home).Subscribe()
	defer unsubscribe()
	type answer struct {
		response json.RawMessage
		err      error
	}
	done := make(chan answer, 1)
	go func() {
		response, err := runtime.InvokeSession(context.Background(), entry, "test", SessionContext{ID: "sess_question", CWD: t.TempDir()}, nil, &LocalHost{Home: home})
		done <- answer{response: response, err: err}
	}()
	var requestID string
	for requestID == "" {
		select {
		case event := <-events:
			if event.Type != "question.asked" {
				continue
			}
			var payload struct {
				RequestID string `json:"request_id"`
			}
			if err := json.Unmarshal(event.Data, &payload); err != nil {
				t.Fatal(err)
			}
			requestID = payload.RequestID
		case <-time.After(3 * time.Second):
			t.Fatal("question.asked was not published")
		}
	}
	broker := QuestionBrokerForHome(home)
	if err := broker.Answer("other", "sess_question", requestID, json.RawMessage(`{"answers":[["yes"]]}`)); err == nil {
		t.Fatal("another extension answered the question")
	}
	if err := broker.Answer(entry.ID, "sess_question", requestID, json.RawMessage(`{"answers":[["yes"]]}`)); err != nil {
		t.Fatal(err)
	}
	select {
	case answer := <-done:
		if answer.err != nil || !bytes.Contains(answer.response, []byte(`"yes"`)) {
			t.Fatalf("answer: %s, %v", answer.response, answer.err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("WASM question did not finish")
	}
}
