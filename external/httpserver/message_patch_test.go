//go:build http

package httpserver

import (
	"bytes"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/acp"
)

func TestMessagePatchStrictOpenAIFlushesFinalText(t *testing.T) {
	response := httptest.NewRecorder()
	filter := newOpenAIStreamFilter(response, "test", false)
	sender := NewSender(nil, filter, true, "test")
	for _, update := range []acp.MessagePatchUpdate{
		{MessageID: "msg_1", Revision: 1, Patches: []acp.MessagePatch{{Op: "append", Text: "changed"}}},
		{MessageID: "msg_1", Revision: 1, Patches: []acp.MessagePatch{{Op: "append", Text: "stale"}}},
		{MessageID: "msg_1", Revision: 2, Patches: []acp.MessagePatch{{Op: "append", Text: "!"}}},
	} {
		if err := sender.SendSessionUpdate("sess_1", update); err != nil {
			t.Fatal(err)
		}
	}
	if strings.Contains(response.Body.String(), `"content":"changed`) {
		t.Fatal("strict OpenAI stream exposed a patch before the final result")
	}
	if err := sender.FinishStream(); err != nil {
		t.Fatal(err)
	}
	body := response.Body.String()
	if strings.Contains(body, "event:") || !strings.Contains(body, `"content":"changed!"`) || strings.Contains(body, "stale") || !strings.Contains(body, "data: [DONE]") {
		t.Fatalf("strict stream: %q", body)
	}
}

func TestMessagePatchUpdateBecomesNamedSSEFrame(t *testing.T) {
	var stream bytes.Buffer
	sender := NewSender(nil, &stream, true, "test")
	start, end := 0, 4
	if err := sender.SendSessionUpdate("sess_1", acp.MessagePatchUpdate{
		SessionUpdate: acp.UpdateTypeMessagePatch,
		MessageID:     "msg_1",
		Revision:      2,
		Patches:       []acp.MessagePatch{{Op: "replace", Start: &start, End: &end, Text: "new"}},
	}); err != nil {
		t.Fatal(err)
	}
	if got := stream.String(); !bytes.Contains([]byte(got), []byte("event: message_patch")) || !bytes.Contains([]byte(got), []byte(`"revision":2`)) {
		t.Fatalf("stream: %q", got)
	}
}
