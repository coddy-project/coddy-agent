//go:build scheduler

package schedtools

import (
	"context"
	"strings"
	"testing"

	schedservice "github.com/EvilFreelancer/coddy-agent/external/scheduler/service"
	"github.com/EvilFreelancer/coddy-agent/internal/tooling"
)

func TestChatHandoffArguments(t *testing.T) {
	submit := func(_ context.Context, req ChatRequest, _ *tooling.Env) (string, error) { return req.SessionID, nil }
	for _, create := range []bool{false, true} {
		tool := ChatHandoffTool(schedservice.ChatGrant{Create: create}, submit)
		for _, bad := range []string{`{}`, `{"request_id":"a","task":"x"}`, `{"request_id":"a","session_id":"../bad","task":"x"}`, `{"request_id":"a","new_chat":true,"session_id":"sess_A","task":"x"}`, `{"request_id":"a","new_chat":true,"task":" "}`, `{"session_id":"sess_A","task":"x"}`, `{"request_id":"a","session_id":"sess_A","cwd":"/tmp","task":"x"}`, `{"request_id":"a","session_id":"sess_A","task":"` + strings.Repeat("x", 16385) + `"}`} {
			if _, err := tool.Execute(t.Context(), bad, nil); err == nil {
				t.Errorf("accepted %.90s", bad)
			}
		}
		if id, err := tool.Execute(t.Context(), `{"session_id":"sess_A","task":"x","request_id":"a"}`, nil); err != nil || id != "sess_A" {
			t.Fatalf("existing: %s %v", id, err)
		}
		if _, err := tool.Execute(t.Context(), `{"new_chat":true,"task":"x","request_id":"a"}`, nil); (err == nil) != create {
			t.Errorf("create=%v: %v", create, err)
		}
	}
}

func TestChatHandoffOnlyAdvertisedArguments(t *testing.T) {
	for _, tc := range []struct {
		g     schedservice.ChatGrant
		extra string
	}{
		{schedservice.ChatGrant{SessionID: "sess_a"}, `"session_id":""`},
		{schedservice.ChatGrant{SessionID: "sess_a"}, `"new_chat":false`},
		{schedservice.ChatGrant{SessionID: "sess_a"}, `"Task":"changed"`},
		{schedservice.ChatGrant{SessionID: "sess_a"}, `"task":"changed"`},
		{schedservice.ChatGrant{Create: true, NewOnly: true}, `"session_id":null,"new_chat":true`},
		{schedservice.ChatGrant{}, `"session_id":"sess_a","new_chat":false`},
		{schedservice.ChatGrant{Create: true}, `"session_id":"sess_a","new_chat":false`},
		{schedservice.ChatGrant{Create: true}, `"session_id":"","new_chat":true`},
		{schedservice.ChatGrant{Create: true}, `"session_id":"sess_a","session_id":"sess_b"`},
	} {
		tool := ChatHandoffTool(tc.g, func(context.Context, ChatRequest, *tooling.Env) (string, error) { return "unexpected", nil })
		if _, err := tool.Execute(t.Context(), `{"task":"ask","request_id":"x",`+tc.extra+`}`, nil); err == nil {
			t.Errorf("accepted %s", tc.extra)
		}
	}
}
