package acpcursor

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestHandlesOnlyCursorPrefix(t *testing.T) {
	ext := New()
	if !ext.Handles("cursor/ask_question") {
		t.Fatal("expected cursor/* handled")
	}
	if ext.Handles("session/update") {
		t.Fatal("core ACP methods must stay out of this extension")
	}
}

func TestUnknownCursorMethodCancels(t *testing.T) {
	ext := New()
	raw, err := ext.Handle(t.Context(), "cursor/nope", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(raw)
	if !strings.Contains(string(body), `"cancelled"`) {
		t.Fatalf("body=%s", body)
	}
}
