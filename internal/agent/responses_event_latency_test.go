package agent

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/EvilFreelancer/coddy-agent/internal/acp"
	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/llm"
)

func TestRequestLatencyResponsesEventBeforeTimeout(t *testing.T) {
	for _, tc := range []struct {
		name, frame string
		events      int
		last        string
		level       slog.Level
	}{
		{"created", `data: {"type":"response.created","response":{"id":"PRIVATE_SENTINEL","status":"in_progress"}}`, 1, "response.created", slog.LevelDebug},
		{"comment only", ": ping PRIVATE_SENTINEL", 0, "", slog.LevelDebug},
		{"unknown", `data: {"type":"response.created"}` + "\n\n" + `data: {"type":"response.PRIVATE_SENTINEL","delta":"PRIVATE_SENTINEL"}`, 2, "unknown", slog.LevelWarn},
		{"no delta", `data: {"type":"response.reasoning.delta","delta":""}` + "\n\n" + `data: {"type":"response.output_item.added","item":{"type":"reasoning","id":"PRIVATE_SENTINEL"}}`, 2, "response.output_item.added", slog.LevelWarn},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "text/event-stream")
				if _, err := io.WriteString(w, tc.frame+"\n\n"); err != nil {
					t.Error(err)
					return
				}
				w.(http.Flusher).Flush()
				select {
				case <-r.Context().Done():
				case <-time.After(5 * time.Second):
					t.Error("guard did not cancel stream")
				}
			}))
			defer srv.Close()
			provider, err := llm.NewProvider(llm.ProviderInput{Name: "fake", Type: "openai", Model: "model", APIKey: "fixture", BaseURL: srv.URL + "/v1", ProxyURL: "none", Responses: config.ResponsesModelOptions{UseAPI: true}})
			if err != nil {
				t.Fatal(err)
			}
			a, _ := outputLimitAgentWith(t, provider, llmRetryMax(0), resumePermissionSender{})
			ms := 1000
			a.cfg.Agent.LLMFirstTokenTimeoutMS = &ms
			var buf bytes.Buffer
			a.log = slog.New(slog.NewJSONHandler(&buf, &slog.HandlerOptions{Level: tc.level}))
			stop, err := runOutputLimitTurn(a)
			if stop != string(acp.StopReasonRefused) || err == nil {
				t.Fatalf("stop=%s err=%v", stop, err)
			}
			if bytes.Contains(buf.Bytes(), []byte("PRIVATE_SENTINEL")) {
				t.Fatal("event content leaked")
			}
			var summary, warning, transport map[string]any
			dec := json.NewDecoder(&buf)
			for dec.More() {
				var r map[string]any
				if err := dec.Decode(&r); err != nil {
					t.Fatal(err)
				}
				if r["msg"] == "llm http request latency" {
					transport = r
				}
				if r["msg"] == "llm request latency" {
					summary = r
				}
				if r["reason"] == "first_token_timeout" {
					warning = r
				}
			}
			if warning["http_status"] != float64(200) || warning["first_byte_ms"] == nil || warning["sse_events"] != float64(tc.events) || (warning["last_event_ms"] != nil) != (tc.events > 0) || tc.events > 0 && warning["last_event_type"] != tc.last {
				t.Fatalf("missing or incorrect timeout metadata: %v", warning)
			}
			if tc.level == slog.LevelWarn {
				return
			}
			if transport["status_code"] != float64(200) || summary["first_meaningful_ms"] != nil || warning == nil || warning["call_id"] != summary["call_id"] {
				t.Fatalf("expected timeout after headers without model output: %v / %v / %v", transport, summary, warning)
			}
			event, present := summary["first_responses_event_ms"]
			if present != (tc.events > 0) {
				t.Fatalf("event present=%t, want %t: %v", present, (tc.events > 0), summary)
			}
			if value, ok := event.(float64); present && (!ok || value < 0) {
				t.Fatalf("invalid event timing: %v", event)
			}
		})
	}
}
