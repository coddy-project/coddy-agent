package llm

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/openai/openai-go"
	"github.com/openai/openai-go/option"
)

func TestPromptCacheResponsesProjectionAuxiliary(t *testing.T) {
	ctx := t.Context()
	opts := responsesWireOptions{losslessReplay: true, scope: "scope", leadingDeveloper: true, project: true}
	system := Message{Role: RoleSystem, Content: "legacy", DynamicSystem: "standing"}
	user := Message{Role: RoleUser, Content: "ask"}
	tail := Message{Role: RoleUser, Ephemeral: true, Runtime: &RuntimeContext{
		AppendOnly:             &ResponsesRuntimeState{Workspace: ResponsesRuntimeWorkspace{CWD: "/project"}},
		AppendOnlyInstructions: "policy", AppendOnlyAuthority: "authority",
	}}
	instruction := Message{Role: RoleUser, Content: "summarize", Ephemeral: true}
	_, main := buildResponsesRequest("fixture", "", nil, []Message{system, user, tail}, nil, opts)
	if p := main.projection; !p.Valid() || !p.Runtime() || p.EstimatedInputTokens() <= 0 || p.EstimatedTokens() <= p.EstimatedInputTokens() {
		t.Fatalf("missing main projection or metrics: valid=%v runtime=%v tokens=%d input=%d", p.Valid(), p.Runtime(), p.EstimatedTokens(), p.EstimatedInputTokens())
	}
	terminal := sealedRuntimeFixture(t, main)
	for _, tc := range []struct {
		name string
		kind ResponsesAuxiliaryKind
		hist []Message
		edit func(*responsesWireOptions)
		want bool
	}{
		{"fold accepts a strict wire prefix", ResponsesAuxiliaryFold, []Message{system, user, instruction}, nil, true},
		{"suggestion replays terminal runtime and output", ResponsesAuxiliarySuggestion, []Message{system, user, terminal, instruction}, nil, true},
		{"suggestion refuses missing terminal runtime", ResponsesAuxiliarySuggestion, []Message{system, user, instruction}, nil, false},
		{"fold refuses more than main input", ResponsesAuxiliaryFold, []Message{system, user, terminal, instruction}, nil, false},
		{"suggestion refuses unrelated appended user message", ResponsesAuxiliarySuggestion, []Message{system, user, terminal, user, instruction}, nil, false},
		{"fold refuses changed scope", ResponsesAuxiliaryFold, []Message{system, user, instruction}, func(o *responsesWireOptions) { o.scope = "other" }, false},
		{"fold refuses changed standing policy", ResponsesAuxiliaryFold, []Message{{Role: RoleSystem, Content: "other"}, user, instruction}, nil, false},
		{"fold refuses a typed main tail", ResponsesAuxiliaryFold, []Message{system, user, tail, instruction}, nil, false},
		{"fold requires exactly one final ephemeral instruction", ResponsesAuxiliaryFold, []Message{system, user, instruction, instruction}, nil, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := opts
			if tc.edit != nil {
				tc.edit(&cfg)
			}
			observed := false
			ctx := WithResponsesProjection(ctx, func(ResponsesProjection) { observed = true })
			ctx = WithResponsesAuxiliary(ctx, ResponsesProjection{data: main.projection.data, accepted: true}, tc.kind)
			cfg = cfg.withProjection(ctx, "")
			params, req := buildResponsesRequest("fixture", "", nil, tc.hist, nil, cfg)
			err := req.beforeDispatch(ctx)
			if (err == nil) != tc.want || err != nil && !errors.Is(err, ErrResponsesAuxiliaryIncompatible) || observed || req.active() || req.projection.Valid() {
				t.Fatalf("dispatch=%v observed=%v replay=%v projection=%v", err, observed, req.active(), req.projection.Valid())
			}
			if tc.want {
				body := replayWireBody(t, params)
				if !strings.Contains(body, "summarize") || !strings.Contains(body, "policy") || strings.Contains(body, "legacy") {
					t.Fatalf("wrong standing lane or instruction: %s", body)
				}
			}
		})
	}
}

func TestPromptCacheResponsesProjectionOpaqueEstimate(t *testing.T) {
	small := `{"type":"reasoning","summary":[{"type":"summary_text","text":"model-visible summary"}],"encrypted_content":"token"}`
	large := strings.Replace(small, `"token"`, `"`+strings.Repeat("a", 100000)+`"`, 1)
	sm, _ := estimateResponsesItem([]byte(small))
	lg, _ := estimateResponsesItem([]byte(large))
	if sm <= 16 || lg <= sm || lg > 4200 {
		t.Fatalf("opaque input estimate too small or counted as model text: small=%d large=%d", sm, lg)
	}
	image := `{"type":"message","content":[{"type":"input_image","image_url":"data:image/png;base64,` + strings.Repeat("a", 100000) + `"}]}`
	if n, _ := estimateResponsesItem([]byte(image)); n < 100 || n > 3000 {
		t.Fatalf("encoded image estimated as model text: %d", n)
	}
}

func TestPromptCacheResponsesProjectionAtAdapterDispatch(t *testing.T) {
	var requests, observed, dispatches int
	transport := replayRoundTripper(func(req *http.Request) (*http.Response, error) {
		requests++
		if call := modelRequestDispatch(req.Context()); call != nil {
			call()
		}
		if observed != 1 {
			t.Fatalf("projection callback calls before dispatch: %d", observed)
		}
		return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(`{"status":"completed","output":[` + replayTextItem + `]}`))}, nil
	})
	p := &apiResponsesProvider{
		client:       openai.NewClient(option.WithBaseURL("https://fixture.invalid/v1/"), option.WithHTTPClient(&http.Client{Transport: transport}), option.WithAPIKey("fixture"), option.WithMaxRetries(0)),
		input:        ProviderInput{Model: "fixture"},
		capabilities: responsesCapabilities{losslessReplay: true},
		scope:        "fixture",
	}
	ctx := WithModelRequestDispatch(t.Context(), func() { dispatches++ })
	var proof ResponsesProjection
	ctx = WithResponsesProjection(ctx, func(p ResponsesProjection) { proof = p; observed++ })
	user := Message{Role: RoleUser, Content: "test"}
	main := []Message{user, appendRuntimeTail(ResponsesRuntimeState{}, "")}
	resp, err := p.Complete(ctx, main, nil)
	if err != nil || resp == nil || !proof.Valid() || !proof.Runtime() || !resp.ResponsesProjection.accepted || resp.ResponsesProjection.data != proof.data || requests != 1 || dispatches != 1 {
		t.Fatalf("main proof not attached: observed=%d requests=%d dispatches=%d err=%v", observed, requests, dispatches, err)
	}
	estimate := EstimateAppendOnlyResponsesProjection(ctx, p, main, nil, ResponsesProjection{})
	if estimate.EstimatedTokens() != proof.EstimatedTokens() || estimate.EstimatedInputTokens() != proof.EstimatedInputTokens() || requests != 1 || observed != 1 {
		t.Fatal("pure estimate diverged or dispatched")
	}
	auxiliary := []Message{user, {Role: RoleUser, Content: "fold", Ephemeral: true}}
	aux := WithResponsesAuxiliary(ctx, resp.ResponsesProjection, ResponsesAuxiliaryFold)
	matching := &fallbackChain{candidates: []FallbackCandidate{{Provider: p}, {Provider: p}}}
	terminalCalls := 0
	if _, err := matching.responsesAuxiliary(resp.ResponsesProjection, func(Provider) (*Response, error) {
		terminalCalls++
		return nil, errResponsesAuxiliaryTransformed
	}); !errors.Is(err, errResponsesAuxiliaryTransformed) || terminalCalls != 1 {
		t.Fatalf("already dispatched auxiliary call retried: calls=%d err=%v", terminalCalls, err)
	}
	for _, refused := range []struct {
		ctx context.Context
		p   *apiResponsesProvider
	}{
		{WithResponsesAuxiliaryInputLimit(aux, 1), p},
		{WithResponsesAuxiliaryValidity(aux, func() bool { return false }), p},
		{WithResponsesAuxiliary(ctx, estimate, ResponsesAuxiliaryFold), p},
		{aux, &apiResponsesProvider{input: p.input, capabilities: p.capabilities, scope: "new account"}},
	} {
		if got, err := refused.p.Complete(refused.ctx, auxiliary, nil); got != nil || !errors.Is(err, ErrResponsesAuxiliaryIncompatible) || requests != 1 {
			t.Fatalf("did not reject before dispatch: response=%v requests=%d err=%v", got != nil, requests, err)
		}
	}
	resp, err = p.Complete(aux, auxiliary, nil)
	if err != nil || resp == nil || resp.ResponsesProjection.Valid() || resp.ResponsesReplay != nil || requests != 2 || dispatches != 1 {
		t.Fatalf("auxiliary attached main metadata or dispatched incorrectly: requests=%d dispatches=%d err=%v", requests, dispatches, err)
	}
}

func TestPromptCacheResponsesProjectionColdScopeAndReasoningTokens(t *testing.T) {
	p := &codexProvider{model: "fixture", capabilities: responsesCapabilities{losslessReplay: true}}
	user := Message{Role: RoleUser, Content: "test"}
	tail := appendRuntimeTail(ResponsesRuntimeState{}, "")
	_, request := p.buildRequest(t.Context(), []Message{user, tail}, nil, "scope")
	row := sealedRuntimeFixture(t, request)
	row.ReasoningTokens = 9000
	messages := []Message{user, row, tail}
	_, actual := p.buildRequest(t.Context(), messages, nil, "scope")
	_, wrongScope := p.buildRequest(t.Context(), messages, nil, "other")
	previous := ResponsesProjection{data: wrongScope.projection.data, accepted: true}
	prediction := EstimateAppendOnlyResponsesProjection(t.Context(), p, messages, nil, previous)
	limit := (actual.projection.EstimatedTokens() + wrongScope.projection.EstimatedTokens()) / 2
	if prediction.StableEstimate() || prediction.EstimatedTokens() >= limit {
		t.Fatal("fixture did not predict the smaller history of the previous account")
	}
	ctx := WithResponsesInputThreshold(t.Context(), limit)
	if err := actual.beforeDispatch(ctx); !errors.Is(err, ErrResponsesInputThreshold) {
		t.Fatalf("larger authenticated projection was not stopped before dispatch: %v", err)
	}
	if err := wrongScope.beforeDispatch(ctx); err != nil {
		t.Fatalf("smaller authenticated projection unnecessarily requested a fold: %v", err)
	}
	estimate := EstimateAppendOnlyResponsesProjection(t.Context(), p, messages, nil, ResponsesProjection{})
	if n := estimate.EstimatedInputTokens(); n != actual.projection.EstimatedInputTokens() || n-wrongScope.projection.EstimatedInputTokens() < 8900 {
		t.Fatalf("accepted opaque reasoning not budgeted exactly once: estimate=%d actual=%d rejected=%d", n, actual.projection.EstimatedInputTokens(), wrongScope.projection.EstimatedInputTokens())
	}
	messages[0].Content = "edited question"
	_, wrongPrefix := p.buildRequest(t.Context(), messages, nil, "scope")
	estimate = EstimateAppendOnlyResponsesProjection(t.Context(), p, messages, nil, ResponsesProjection{})
	if estimate.EstimatedInputTokens() != wrongPrefix.projection.EstimatedInputTokens() {
		t.Fatal("cold estimate trusted an attachment from an incompatible prefix")
	}
}

func TestPromptCacheResponsesProjectionFailedPrimaryDoesNotReachFallback(t *testing.T) {
	var requests, observed, fallbackCalls int
	p := &apiResponsesProvider{
		client: openai.NewClient(option.WithBaseURL("https://fixture.invalid/v1/"), option.WithHTTPClient(&http.Client{Transport: replayRoundTripper(func(*http.Request) (*http.Response, error) {
			requests++
			return &http.Response{StatusCode: http.StatusServiceUnavailable, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(`{"error":{"message":"fixture"}}`))}, nil
		})}), option.WithAPIKey("fixture"), option.WithMaxRetries(0)),
		input:        ProviderInput{Model: "fixture"},
		capabilities: responsesCapabilities{losslessReplay: true},
		scope:        "fixture",
	}
	chat := &stubProvider{completeFn: func(context.Context, []Message, []ToolDefinition) (*Response, error) {
		fallbackCalls++
		return &Response{Content: "fallback"}, nil
	}}
	chain := NewFallbackChain([]FallbackCandidate{{Provider: p}, {Provider: chat}}, nil)
	var proof ResponsesProjection
	ctx := WithResponsesProjection(t.Context(), func(p ResponsesProjection) { proof = p; observed++ })
	user := Message{Role: RoleUser, Content: "test"}
	main := []Message{user, appendRuntimeTail(ResponsesRuntimeState{}, "")}
	if resp, err := chain.Complete(WithResponsesInputThreshold(t.Context(), 1), main, nil); resp != nil || !errors.Is(err, ErrResponsesInputThreshold) || requests != 0 || fallbackCalls != 0 {
		t.Fatalf("local threshold was treated as a failed provider attempt: requests=%d fallback=%d err=%v", requests, fallbackCalls, err)
	}
	resp, err := chain.Complete(ctx, main, nil)
	if err != nil || resp == nil || resp.Content != "fallback" || resp.ResponsesProjection.Valid() || !proof.Valid() || observed != 1 || requests != 1 || fallbackCalls != 1 {
		t.Fatalf("failed primary proof leaked onto fallback result: requests=%d observed=%d fallback=%d err=%v", requests, observed, fallbackCalls, err)
	}
	aux := WithResponsesAuxiliary(ctx, proof, ResponsesAuxiliaryFold)
	auxiliary := []Message{user, {Role: RoleUser, Content: "fold", Ephemeral: true}}
	resp, err = chain.Complete(aux, auxiliary, nil)
	if err == nil || resp != nil || observed != 1 || requests != 1 || fallbackCalls != 1 {
		t.Fatalf("auxiliary escaped to unsupported fallback: requests=%d observed=%d fallback=%d err=%v", requests, observed, fallbackCalls, err)
	}
}

func TestPromptCacheResponsesProjectionLongHistory(t *testing.T) {
	const turns, reasoningPerTurn = 48, 750
	p := &codexProvider{model: "fixture", capabilities: responsesCapabilities{losslessReplay: true}}
	var history []Message
	state := ResponsesRuntimeState{Workspace: ResponsesRuntimeWorkspace{CWD: "/work"}, Todo: ResponsesRuntimeTodo{Pending: 1}}
	for i := range turns {
		state.Todo.Revision = fmt.Sprintf("revision-%d", i)
		history = append(history, Message{Role: RoleUser, Content: "Continue the task."})
		_, req := p.buildRequest(t.Context(), append(history, appendRuntimeTail(state, "")), nil, "fixture")
		if !req.active() || req.runtimeBefore == "" {
			t.Fatalf("step %d did not anchor its runtime", i)
		}
		row := sealedRuntimeFixture(t, req)
		row.ReasoningTokens = reasoningPerTurn
		history = append(history, row, Message{Role: RoleTool, ToolCallID: row.ToolCalls[0].ID, Content: "tool result"})
	}
	state.Todo.Revision = "new-checkpoint"
	messages := append(history, appendRuntimeTail(state, strings.Repeat("xyz", 300)))
	params, actual := p.buildRequest(t.Context(), messages, nil, "fixture")
	if got := len(appendRuntimeWire(t, params)); got != 6*turns+2 {
		t.Fatalf("historical and live wire items: %d", got)
	}
	_, wrong := p.buildRequest(t.Context(), messages, nil, "wrong-account")
	cold := EstimateAppendOnlyResponsesProjection(t.Context(), p, messages, nil, ResponsesProjection{})
	if cold.EstimatedTokens() != actual.projection.EstimatedTokens() {
		t.Fatal("cold estimate missed the compatible historical projection")
	}
	diff := actual.projection.EstimatedTokens() - wrong.projection.EstimatedTokens()
	if diff < turns*reasoningPerTurn || diff > turns*(reasoningPerTurn+100) {
		t.Fatalf("projected difference %d: reasoning missing or counted twice", diff)
	}
}
