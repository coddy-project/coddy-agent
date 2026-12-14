package llm

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"testing"

	"github.com/tidwall/gjson"
)

func TestPromptCacheCodexDiagnosticReplayRetryAndRuntime(t *testing.T) {
	t.Setenv("CODDY_CODEX_CACHE_DIAGNOSTICS", "1")
	var logs bytes.Buffer
	d := NewCodexCacheDiagnostics(t.Context(), slog.New(slog.NewJSONHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	var bodies []string
	transport := diagnosticRoundTripFunc(func(r *http.Request) (*http.Response, error) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			return nil, err
		}
		if err := r.Body.Close(); err != nil {
			return nil, err
		}
		bodies = append(bodies, string(body))
		if len(bodies) == 1 {
			return nil, errors.New("fixture-private-transport-error")
		}
		var stream bytes.Buffer
		sseCompleted(&stream)
		return &http.Response{StatusCode: 200, Request: r, Body: io.NopCloser(&stream)}, nil
	})
	auth := writeCodexAuth(t, t.TempDir(), codexAuthFile{AuthMode: codexAuthModeChatGPT, Tokens: codexTokens{AccessToken: "fixture-auth"}})
	p := newCodexProvider("test-model", auth, false, "https://fixture.invalid", &http.Client{Transport: transport}, 0, "")
	p.capabilities = responsesCapabilities{}
	_, scope, err := p.apiClient(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	legacy := Message{Role: RoleAssistant, ReasoningSignature: p.encodeReasoningItems([]json.RawMessage{json.RawMessage(replayThinkItem)}, scope)}
	wrongScope := Message{Role: RoleAssistant, ReasoningSignature: p.encodeReasoningItems([]json.RawMessage{json.RawMessage(replayThinkItem)}, "fixture-other-scope")}
	tail := Message{Role: RoleUser, Content: "fixture-static-runtime", Ephemeral: true, Runtime: &RuntimeContext{
		Instructions: "fixture-dynamic-runtime", UserData: "fixture-user-data", FallbackReason: RuntimeFallbackUnsupportedCapability,
	}}
	ctx, call := d.Begin(t.Context(), 1, 0, 0, true)
	if _, err := p.Complete(ctx, []Message{legacy, tail}, nil); err == nil {
		t.Fatal("transport fixture should fail")
	}
	if _, err := p.Complete(ctx, []Message{legacy, wrongScope, tail}, nil); err != nil {
		t.Fatal(err)
	}
	call.Finish(true)
	ctx, call = d.Begin(t.Context(), 2, 1, 0, true)
	p.capabilities.dynamicInstructions = true
	if _, err := p.Complete(ctx, []Message{tail}, nil); err != nil {
		t.Fatal(err)
	}
	call.Finish(true)
	ctx, call = d.Begin(t.Context(), 3, 2, 0, true)
	p.capabilities = responsesCapabilities{losslessReplay: true}
	if _, err := p.Complete(ctx, []Message{appendRuntimeTail(ResponsesRuntimeState{}, "")}, nil); err != nil {
		t.Fatal(err)
	}
	call.Finish(true)
	if len(bodies) != 4 || !strings.Contains(bodies[1], "fixture-opaque") || !strings.Contains(bodies[1], "fixture-static-runtime") ||
		gjson.Get(bodies[2], "instructions").Str != "fixture-dynamic-runtime" || !strings.Contains(bodies[3], "coddy_runtime_state") {
		t.Fatal("fixture did not serialize all three modes")
	}
	var entries []gjson.Result
	for _, line := range strings.Split(strings.TrimSpace(logs.String()), "\n") {
		entry := gjson.Parse(line)
		if entry.Get("msg").Str == "codex cache wire" {
			entries = append(entries, entry)
		}
	}
	if len(entries) != 4 {
		t.Fatalf("got %d wire records", len(entries))
	}
	if entries[0].Get("status").Str != "route_unconfirmed" || entries[0].Get("reasoning_items_sent").Exists() || entries[0].Get("runtime_mode").Exists() {
		t.Error("unconfirmed attempt asserted a wire shape")
	}
	if retry := entries[1]; retry.Get("send").Int() != 1 || retry.Get("baseline_reason").Str != "retry_send" ||
		retry.Get("legacy_reasoning_items_sent").Int() != 1 || retry.Get("reasoning_items_sent").Int() != 1 ||
		retry.Get("local_rejections.legacy_scope_mismatch").Int() != 1 || retry.Get("runtime_mode").Str != "legacy" ||
		retry.Get("runtime_fallback_reason").Str != RuntimeFallbackUnsupportedCapability {
		t.Errorf("unexpected retry diagnostics: %s", retry.Raw)
	}
	if entries[2].Get("runtime_mode").Str != "dynamic" || entries[2].Get("runtime_fallback_reason").Exists() || entries[3].Get("runtime_mode").Str != "append_only" {
		t.Error("runtime mode did not follow each actual wire attempt")
	}
	if strings.Contains(logs.String(), "fixture-") {
		t.Fatal("private material escaped into retry diagnostics")
	}
}

func TestPromptCacheCodexReplayCaptureOmission(t *testing.T) {
	for _, tc := range []struct{ name, fields, want string }{
		{"transformed", `,"output":[` + replayTextItem + `],"input_transformations":[{"type":"reasoning"}]`, "input_transformed"},
		{"empty output", `,"output":[]`, "output_not_replayable"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, request := buildResponsesRequest("fixture", "", nil, []Message{{Role: RoleUser, Content: "test"}}, nil,
				responsesWireOptions{losslessReplay: true, scope: "scope", project: true})
			var omission string
			request.captureOmitted = func(reason string) { omission = reason }
			resp, err := replayFixtureStream(t, request, replayCompleted(tc.fields))
			if err != nil || resp == nil || resp.ResponsesReplay != nil || omission != tc.want {
				t.Fatalf("expected completed response without replay and omission %q; got %q (%v)", tc.want, omission, err)
			}
		})
	}
}

func TestPromptCacheCodexDiagnosticReplayLifecycle(t *testing.T) {
	t.Setenv("CODDY_CODEX_CACHE_DIAGNOSTICS", "1")
	var logs bytes.Buffer
	log := slog.New(slog.NewJSONHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	d := NewCodexCacheDiagnostics(t.Context(), log)
	var requests []string
	transport := diagnosticRoundTripFunc(func(r *http.Request) (*http.Response, error) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			return nil, err
		}
		if err := r.Body.Close(); err != nil {
			return nil, err
		}
		requests = append(requests, string(body))
		var stream bytes.Buffer
		for _, ev := range []string{replayDone(0, replayThinkItem), replayDone(1, replayTextItem), replayCompleted(`,"output":[` + replayThinkItem + `,` + replayTextItem + `]`)} {
			fmt.Fprintf(&stream, "data: %s\n\n", ev)
		}
		return &http.Response{StatusCode: 200, Request: r, Body: io.NopCloser(&stream)}, nil
	})
	dir := t.TempDir()
	auth := writeCodexAuth(t, dir, codexAuthFile{AuthMode: codexAuthModeChatGPT, Tokens: codexTokens{AccessToken: "fixture-auth"}})
	p := newCodexProvider("test-model", auth, false, "https://fixture.invalid", &http.Client{Transport: transport}, 0, "")
	p.capabilities.losslessReplay = true
	user := Message{Role: RoleUser, Content: "fixture-private-question"}
	ctx, call := d.Begin(t.Context(), 1, 0, 0, true)
	response, err := p.Complete(ctx, []Message{user}, nil)
	call.Finish(err == nil)
	if err != nil || response.ResponsesReplay == nil {
		t.Fatalf("capture fixture failed: %v", err)
	}
	row := Message{Role: RoleAssistant, Content: response.Content, Reasoning: response.Reasoning, ResponsesReplay: response.ResponsesReplay}
	history := []Message{user, row}
	ctx, call = d.Begin(t.Context(), 2, 1, 0, true)
	_ = EstimateAppendOnlyResponsesProjection(ctx, p, history, nil, ResponsesProjection{})
	if _, err := p.Complete(ctx, history, nil); err != nil {
		t.Fatal(err)
	}
	call.Finish(true)
	ctx, call = d.Begin(t.Context(), 3, 2, 0, true)
	edited := user
	edited.Content += " edited"
	if _, err := p.Complete(ctx, []Message{edited, row}, nil); err != nil {
		t.Fatal(err)
	}
	call.Finish(true)
	ctx, call = d.Begin(WithResponsesInputThreshold(t.Context(), 1), 4, 3, 0, true)
	if _, err := p.Complete(ctx, history, nil); err != ErrResponsesInputThreshold {
		t.Fatalf("dispatch guard: %v", err)
	}
	call.Finish(false)
	ctx, call = d.Begin(t.Context(), 5, 3, 0, true)
	withOverlay := []Message{user, appendRuntimeTail(ResponsesRuntimeState{}, "fixture-private-overlay")}
	response, err = p.Complete(ctx, withOverlay, nil)
	call.Finish(err == nil)
	if err != nil || response.ResponsesReplay != nil {
		t.Fatalf("overlay fixture should prevent capture: %v", err)
	}
	if len(requests) != 4 || !strings.Contains(requests[1], "fixture-opaque") || strings.Contains(requests[2], "fixture-opaque") || !strings.Contains(requests[3], "fixture-private-overlay") {
		t.Fatal("fixture did not exercise replay and sanitized fallback")
	}
	seen := map[string]bool{}
	for _, line := range strings.Split(strings.TrimSpace(logs.String()), "\n") {
		entry := gjson.Parse(line)
		id := entry.Get("call_id").Int()
		switch entry.Get("msg").Str {
		case "codex cache replay capture":
			if id != 5 || entry.Get("captured_envelopes").Raw != "0" || entry.Get("reason").Str != "transient_input" || entry.Get("send").Raw != "0" {
				t.Fatalf("unexpected capture diagnostic: %s", entry.Raw)
			}
			seen["capture omission"] = true
		case "codex cache replay preparation":
			if id == 4 && entry.Get("status").Str == "input_threshold" && !entry.Get("send").Exists() {
				seen["veto"] = true
			}
		case "codex cache wire":
			switch id {
			case 1:
				if entry.Get("replay_envelopes_sent").Raw == "0" {
					seen["initial"] = true
				}
			case 2:
				if entry.Get("replay_envelopes_sent").Int() == 1 && entry.Get("replay_items_sent").Int() == 2 && entry.Get("replay_reasoning_items_sent").Int() == 1 && entry.Get("reasoning_items_sent").Int() == 1 {
					seen["wire"] = true
				}
			case 3:
				if entry.Get("replay_envelopes_sent").Raw == "0" && entry.Get("local_rejections.prefix_mismatch").Int() == 1 {
					seen["rejected"] = true
				}
			case 5:
				if entry.Get("runtime_mode").Str == "append_only" && entry.Get("replay_envelopes_sent").Raw == "0" {
					seen["overlay wire"] = true
				}
			default:
				t.Fatal("blocked request reported a send")
			}
		}
	}
	for _, want := range []string{"capture omission", "veto", "initial", "wire", "rejected", "overlay wire"} {
		if !seen[want] {
			t.Errorf("missing %s diagnostics: %s", want, logs.String())
		}
	}
	if strings.Contains(logs.String(), "fixture-") || strings.Contains(logs.String(), "Checking") {
		t.Fatal("private request/output material escaped into diagnostics")
	}
}
