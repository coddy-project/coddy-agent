package remote

// Edge and error cases for the remote client. The happy paths live in
// features/remote_client.feature (godog harness in external/httpserver).

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/EvilFreelancer/coddy-agent/internal/acp"
	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
)

// collectSender records updates and scripts prompt answers.
type collectSender struct {
	mu      sync.Mutex
	updates []interface{}
	answers [][]string
}

func (c *collectSender) SendSessionUpdate(_ string, u interface{}) error {
	c.mu.Lock()
	c.updates = append(c.updates, u)
	c.mu.Unlock()
	return nil
}

func (c *collectSender) RequestPermission(context.Context, acp.PermissionRequestParams) (*acp.PermissionResult, error) {
	return &acp.PermissionResult{Outcome: "allow", OptionID: "allow"}, nil
}

func (c *collectSender) RequestQuestion(context.Context, acp.QuestionRequestParams) (*acp.QuestionResult, error) {
	return &acp.QuestionResult{Answers: c.answers}, nil
}

func (c *collectSender) texts() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	var out []string
	for _, u := range c.updates {
		if chunk, ok := u.(acp.MessageChunkUpdate); ok {
			out = append(out, chunk.Content.Type+":"+chunk.Content.Text)
		}
	}
	return out
}

// blockingPermissionSender blocks RequestPermission until its context dies,
// mimicking a modal the operator never answers.
type blockingPermissionSender struct {
	collectSender
	started chan struct{}
	once    sync.Once
}

func (b *blockingPermissionSender) RequestPermission(ctx context.Context, _ acp.PermissionRequestParams) (*acp.PermissionResult, error) {
	b.once.Do(func() { close(b.started) })
	<-ctx.Done()
	return &acp.PermissionResult{Outcome: "cancelled", OptionID: "reject"}, nil
}

// ---- readSSE ----

func TestReadSSEParsesNamedEventsMultilineDataAndSkipsNoise(t *testing.T) {
	stream := "id: 1\n" +
		": keepalive\n" +
		"event: tool_call\n" +
		"data: {\"a\":1,\n" +
		"data: \"b\":2}\n" +
		"\n" +
		"data: [DONE]\n\n"
	var frames []sseFrame
	err := readSSE(strings.NewReader(stream), func(f sseFrame) error {
		frames = append(frames, f)
		return nil
	})
	if err != nil {
		t.Fatalf("readSSE: %v", err)
	}
	if len(frames) != 2 {
		t.Fatalf("frames: %#v", frames)
	}
	if frames[0].event != "tool_call" || frames[0].data != "{\"a\":1,\n\"b\":2}" {
		t.Fatalf("first frame: %#v", frames[0])
	}
	if frames[1].event != "" || frames[1].data != "[DONE]" {
		t.Fatalf("second frame: %#v", frames[1])
	}
}

func TestReadSSEDiscardsUnterminatedFramesAtEOF(t *testing.T) {
	// Per the SSE spec an event without its terminating blank line is
	// dropped: a truncated [DONE] must not pass for a clean completion.
	var frames []sseFrame
	err := readSSE(strings.NewReader("data: [DONE]"), func(f sseFrame) error {
		frames = append(frames, f)
		return nil
	})
	if err != nil || len(frames) != 0 {
		t.Fatalf("err=%v frames=%#v", err, frames)
	}
}

// ---- Resolve ----

func TestResolveMapsNamesAddressesAndTokens(t *testing.T) {
	cfg := &config.Config{HTTPServer: config.HTTPServerConfig{Remotes: []config.HTTPRemote{
		{Name: "nas02", URL: "http://nas02:19980/"},
		{Name: "broken", URL: ""},
	}}}
	t.Setenv(TokenEnvVar, "env-token")

	opts, err := Resolve(cfg, "nas02", "")
	if err != nil || opts == nil {
		t.Fatalf("named remote: %v %v", opts, err)
	}
	if opts.BaseURL != "http://nas02:19980" || opts.Token != "env-token" {
		t.Fatalf("named remote resolved to %+v", opts)
	}

	opts, err = Resolve(cfg, "box.example:19980", "flag-token")
	if err != nil || opts.BaseURL != "http://box.example:19980" || opts.Token != "flag-token" {
		t.Fatalf("bare host: %+v %v", opts, err)
	}

	opts, err = Resolve(cfg, "https://box.example/", "")
	if err != nil || opts.BaseURL != "https://box.example" {
		t.Fatalf("https url: %+v %v", opts, err)
	}

	if opts, err = Resolve(cfg, "", "ignored"); err != nil || opts != nil {
		t.Fatalf("empty remote must resolve to local mode, got %+v %v", opts, err)
	}
	if _, err = Resolve(cfg, "broken", ""); err == nil {
		t.Fatal("configured remote without url must fail")
	}
	if _, err = Resolve(cfg, "ftp://box", ""); err == nil {
		t.Fatal("non-http scheme must fail")
	}
	if _, err = Resolve(cfg, "http://box:1/?access_token=x", ""); err == nil {
		t.Fatal("query strings must be rejected")
	}
	if _, err = Resolve(cfg, "http://user:pass@box:1", ""); err == nil {
		t.Fatal("credentials in the URL must be rejected")
	}

	opts, err = Resolve(cfg, "box.example:19980", "t")
	if err != nil || !opts.Insecure {
		t.Fatalf("plain http off-box must flag Insecure, got %+v %v", opts, err)
	}
	opts, err = Resolve(cfg, "127.0.0.1:19980", "t")
	if err != nil || opts.Insecure {
		t.Fatalf("loopback must not flag Insecure, got %+v %v", opts, err)
	}
	opts, err = Resolve(cfg, "https://box.example:19980", "t")
	if err != nil || opts.Insecure {
		t.Fatalf("https must not flag Insecure, got %+v %v", opts, err)
	}
}

// A remote entry may carry its token (issue #401). The flag still wins; the
// entry's token is the one the operator bound to that destination, so it wins
// over the variable, which names no destination at all; a node mounted under a
// configured relay is reached with the relay's client token.
func TestResolveTakesTheTokenAConfiguredRemoteCarries(t *testing.T) {
	cfg := &config.Config{HTTPServer: config.HTTPServerConfig{Remotes: []config.HTTPRemote{
		{Name: "office-relay", URL: "http://relay.lan:12346/", Token: "relay-client"},
		{Name: "nas02", URL: "http://nas02:19980"},
	}}}
	t.Setenv(TokenEnvVar, "env-token")

	cases := []struct {
		name, remote, flag, want string
	}{
		{"by name", "office-relay", "", "relay-client"},
		{"by name, case aside", "OFFICE-RELAY", "", "relay-client"},
		{"the flag wins", "office-relay", "flag-token", "flag-token"},
		{"by its address", "http://relay.lan:12346", "", "relay-client"},
		{"a node mounted under it", "http://relay.lan:12346/swarm/nodes/worker-a", "", "relay-client"},
		{"two hops under it", "relay.lan:12346/swarm/nodes/inner/swarm/nodes/gpu", "", "relay-client"},
		{"an entry without a token", "nas02", "", "env-token"},
		{"another server on the same host", "http://relay.lan:12347", "", "env-token"},
		{"a path that only starts like the entry", "http://relay.lan:12346/swarmish", "", "env-token"},
		{"another scheme", "https://relay.lan:12346", "", "env-token"},
	}
	for _, tc := range cases {
		opts, err := Resolve(cfg, tc.remote, tc.flag)
		if err != nil || opts == nil {
			t.Fatalf("%s: %v %v", tc.name, opts, err)
		}
		if opts.Token != tc.want {
			t.Errorf("%s: token = %q, want %q", tc.name, opts.Token, tc.want)
		}
	}
}

// ---- session ids ----

func TestNewRemoteSessionIDsAreValidFolderIDs(t *testing.T) {
	seen := map[string]bool{}
	for range 32 {
		id := session.NewSessionID()
		if err := session.ValidateFolderSessionID(id); err != nil {
			t.Fatalf("generated id %q invalid: %v", id, err)
		}
		if seen[id] {
			t.Fatalf("duplicate id %q", id)
		}
		seen[id] = true
	}
}

// ---- prompt error surfaces ----

func promptOnce(t *testing.T, srv *httptest.Server, sender acp.UpdateSender) (*acp.SessionPromptResult, error) {
	t.Helper()
	h, err := NewHandler(Options{BaseURL: srv.URL})
	if err != nil {
		t.Fatal(err)
	}
	h.SetServer(sender)
	return h.HandleSessionPromptWithSender(context.Background(), acp.SessionPromptParams{
		SessionID: "sess_test",
		Prompt:    []acp.ContentBlock{{Type: "text", Text: "hi"}},
	}, sender, nil)
}

func TestPromptSurfacesUnauthorizedAsAFriendlyError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("WWW-Authenticate", `Bearer realm="coddy"`)
		http.Error(w, "unauthorized", http.StatusUnauthorized)
	}))
	defer srv.Close()
	_, err := promptOnce(t, srv, &collectSender{})
	if err == nil || !strings.Contains(err.Error(), "unauthorized (check --remote-token") {
		t.Fatalf("err = %v", err)
	}
}

func TestPromptSurfacesBusySessionsAndErrorFrames(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusConflict)
		_, _ = w.Write([]byte(`{"error":{"message":"session busy: another agent turn is in progress"}}`))
	}))
	defer srv.Close()
	_, err := promptOnce(t, srv, &collectSender{})
	if err == nil || !strings.Contains(err.Error(), "busy") {
		t.Fatalf("409 err = %v", err)
	}

	srv2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("data: {\"error\":{\"message\":\"model exploded\"}}\n\ndata: [DONE]\n\n"))
	}))
	defer srv2.Close()
	_, err = promptOnce(t, srv2, &collectSender{})
	if err == nil || !strings.Contains(err.Error(), "model exploded") {
		t.Fatalf("error frame err = %v", err)
	}
}

func TestPromptRejectsStreamsThatEndWithoutDone(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("data: {\"object\":\"chat.completion.chunk\",\"choices\":[{\"delta\":{\"content\":\"part\"}}]}\n\n"))
	}))
	defer srv.Close()
	sender := &collectSender{}
	_, err := promptOnce(t, srv, sender)
	if err == nil || !strings.Contains(err.Error(), "before [DONE]") {
		t.Fatalf("err = %v", err)
	}
	if texts := sender.texts(); len(texts) != 1 || texts[0] != "text:part" {
		t.Fatalf("partial text should still have streamed, got %v", texts)
	}
}

func TestPromptStreamsReasoningDeltasAsReasoningChunks(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("data: {\"object\":\"chat.completion.chunk\",\"choices\":[{\"delta\":{\"reasoning_content\":\"thinking\"}}]}\n\n" +
			"data: {\"object\":\"chat.completion.chunk\",\"choices\":[{\"delta\":{\"content\":\"answer\"}}]}\n\n" +
			"data: [DONE]\n\n"))
	}))
	defer srv.Close()
	sender := &collectSender{}
	res, err := promptOnce(t, srv, sender)
	if err != nil || res.StopReason != acp.StopReasonEndTurn {
		t.Fatalf("res=%+v err=%v", res, err)
	}
	texts := sender.texts()
	if len(texts) != 2 || texts[0] != "reasoning:thinking" || texts[1] != "text:answer" {
		t.Fatalf("texts = %v", texts)
	}
}

func TestQuestionEventsRoundTripThroughTheAnswerEndpoint(t *testing.T) {
	var answered struct {
		RequestID string     `json:"requestId"`
		Answers   [][]string `json:"answers"`
	}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/responses", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("event: question\n" +
			"data: {\"sessionId\":\"sess_test\",\"requestId\":\"q_1\",\"questions\":[{\"question\":\"Pick\",\"options\":[{\"label\":\"A\"}]}]}\n\n" +
			"data: [DONE]\n\n"))
	})
	mux.HandleFunc("POST /coddy/sessions/{id}/question", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&answered)
		w.WriteHeader(http.StatusNoContent)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	sender := &collectSender{answers: [][]string{{"A"}}}
	if _, err := promptOnce(t, srv, sender); err != nil {
		t.Fatalf("prompt: %v", err)
	}
	if answered.RequestID != "q_1" || len(answered.Answers) != 1 || answered.Answers[0][0] != "A" {
		t.Fatalf("answer payload = %+v", answered)
	}
}

func TestCancelAbortsATurnBlockedOnAPermissionModal(t *testing.T) {
	// The stream delivers a permission event and then nothing: the reader is
	// blocked inside RequestPermission. session/cancel must abort the turn
	// context, unblock the round-trip, and report the cancelled stop reason.
	cancelled := make(chan struct{})
	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/responses", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("event: permission\n" +
			"data: {\"sessionId\":\"sess_test\",\"toolCall\":{\"toolCallId\":\"perm-1\",\"status\":\"pending\"},\"options\":[{\"optionId\":\"allow\",\"name\":\"Allow\",\"kind\":\"allow_once\"}]}\n\n"))
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	})
	mux.HandleFunc("POST /coddy/sessions/{id}/cancel", func(w http.ResponseWriter, _ *http.Request) {
		close(cancelled)
		_, _ = w.Write([]byte(`{"object":"coddy.session_cancelled","id":"sess_test"}`))
	})
	mux.HandleFunc("POST /coddy/sessions/{id}/permission", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	h, err := NewHandler(Options{BaseURL: srv.URL})
	if err != nil {
		t.Fatal(err)
	}
	sender := &blockingPermissionSender{started: make(chan struct{})}
	h.SetServer(sender)
	done := make(chan struct{})
	var res *acp.SessionPromptResult
	go func() {
		defer close(done)
		res, _ = h.HandleSessionPromptWithSender(context.Background(), acp.SessionPromptParams{
			SessionID: "sess_test",
			Prompt:    []acp.ContentBlock{{Type: "text", Text: "hi"}},
		}, sender, nil)
	}()
	select {
	case <-sender.started:
	case <-time.After(3 * time.Second):
		t.Fatal("permission round-trip never started")
	}
	h.HandleSessionCancel(acp.SessionCancelParams{SessionID: "sess_test"})
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("cancel did not unblock the permission round-trip")
	}
	select {
	case <-cancelled:
	case <-time.After(3 * time.Second):
		t.Fatal("the server never received the cancel request")
	}
	if res == nil || res.StopReason != acp.StopReasonCancelled {
		t.Fatalf("res = %+v", res)
	}
}

func TestServerStopReasonAndCancelledMetaWin(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("event: coddy_meta\ndata: {\"metadata\":{\"model\":\"m\",\"stop_reason\":\"max_turns\",\"stop_notice\":\"Stopped after 3 steps.\"}}\n\n" +
			"data: [DONE]\n\n"))
	}))
	defer srv.Close()
	sender := &collectSender{}
	res, err := promptOnce(t, srv, sender)
	if err != nil || res.StopReason != acp.StopReasonMaxTurns {
		t.Fatalf("res=%+v err=%v", res, err)
	}
	// The server's words for why the turn stopped reach the remote console.
	if res.StopNotice != "Stopped after 3 steps." {
		t.Fatalf("StopNotice = %q", res.StopNotice)
	}
}

func TestAStaleCancelDoesNotPoisonTheNextTurn(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/cancel") {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("data: {\"object\":\"chat.completion.chunk\",\"choices\":[{\"delta\":{\"content\":\"fine\"}}]}\n\ndata: [DONE]\n\n"))
	}))
	defer srv.Close()
	h, err := NewHandler(Options{BaseURL: srv.URL})
	if err != nil {
		t.Fatal(err)
	}
	sender := &collectSender{}
	h.SetServer(sender)
	// Cancel while nothing runs, then run a clean turn.
	h.HandleSessionCancel(acp.SessionCancelParams{SessionID: "sess_test"})
	res, err := h.HandleSessionPromptWithSender(context.Background(), acp.SessionPromptParams{
		SessionID: "sess_test",
		Prompt:    []acp.ContentBlock{{Type: "text", Text: "hi"}},
	}, sender, nil)
	if err != nil || res.StopReason != acp.StopReasonEndTurn {
		t.Fatalf("res=%+v err=%v", res, err)
	}
}

func TestAFailedPermissionAnswerFailsTheTurnInsteadOfDeadlocking(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/responses", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("event: permission\n" +
			"data: {\"sessionId\":\"sess_test\",\"toolCall\":{\"toolCallId\":\"perm-1\",\"status\":\"pending\"},\"options\":[]}\n\n"))
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	})
	mux.HandleFunc("POST /coddy/sessions/{id}/permission", func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, `{"error":{"message":"boom"}}`, http.StatusInternalServerError)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	sender := &collectSender{}
	_, err := promptOnce(t, srv, sender)
	if err == nil || !strings.Contains(err.Error(), "permission answer") {
		t.Fatalf("err = %v", err)
	}
}

// An editor's embedded resource reaches the server as an attachment whose
// literal body is the resource text, never as text inside the input: the
// server resolves the "@" references of what was typed and must not scan a
// file's contents for them. A resource_link names something on the editor's
// machine and travels as the link it is.
func TestResourceBlocksReachTheRemoteAsAttachments(t *testing.T) {
	var got struct {
		Input       string `json:"input"`
		Attachments []struct {
			Path   string `json:"path"`
			Source struct {
				Literal string `json:"literal"`
			} `json:"source"`
		} `json:"attachments"`
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&got)
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("data: [DONE]\n\n"))
	}))
	defer srv.Close()
	h, err := NewHandler(Options{BaseURL: srv.URL})
	if err != nil {
		t.Fatal(err)
	}
	sender := &collectSender{}
	h.SetServer(sender)
	_, err = h.HandleSessionPromptWithSender(context.Background(), acp.SessionPromptParams{
		SessionID: "sess_test",
		Prompt: []acp.ContentBlock{
			{Type: "text", Text: "explain this"},
			{Type: "resource", Resource: &acp.Resource{URI: "file:///a.go", Text: "package a // @/etc/passwd"}},
			{Type: "resource_link", URI: "file:///b/", Name: "b"},
		},
	}, sender, nil)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(got.Input, "package a") || !strings.HasPrefix(got.Input, "explain this") || !strings.Contains(got.Input, "[b](file:///b/)") {
		t.Fatalf("input %q", got.Input)
	}
	if len(got.Attachments) != 1 || got.Attachments[0].Path != "file:///a.go" || got.Attachments[0].Source.Literal != "package a // @/etc/passwd" {
		t.Fatalf("attachments %+v", got.Attachments)
	}
}

// The language of the surface crosses the wire as metadata.lang: the server's
// turn reads it into PromptRunOpts.Lang (langFromHTTP), so the documentation
// the turn's @coddy: mentions attach speaks the language the person reads.
func TestPromptSendsTheSurfaceLanguageAsMetadata(t *testing.T) {
	var got struct {
		Metadata map[string]string `json:"metadata"`
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&got)
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("data: [DONE]\n\n"))
	}))
	defer srv.Close()
	h, err := NewHandler(Options{BaseURL: srv.URL})
	if err != nil {
		t.Fatal(err)
	}
	sender := &collectSender{}
	h.SetServer(sender)
	_, err = h.HandleSessionPromptWithSender(context.Background(), acp.SessionPromptParams{
		SessionID: "sess_test",
		Prompt:    []acp.ContentBlock{{Type: "text", Text: "hi"}},
	}, sender, &session.PromptRunOpts{Lang: "ru"})
	if err != nil {
		t.Fatal(err)
	}
	if got.Metadata["lang"] != "ru" {
		t.Fatalf("metadata = %v", got.Metadata)
	}
}

// SearchMentions puts the surface's language on the query, so the server's
// "@coddy:" candidates are named in it.
func TestSearchMentionsSendsTheSurfaceLanguage(t *testing.T) {
	var gotURL *url.URL
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotURL = r.URL
		_, _ = w.Write([]byte(`{"items":[],"total":0}`))
	}))
	defer srv.Close()
	h, err := NewHandler(Options{BaseURL: srv.URL})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.SearchMentions(context.Background(), session.MentionSearch{Query: "coddy:", Lang: "ru"}); err != nil {
		t.Fatal(err)
	}
	if got := gotURL.Query().Get("lang"); got != "ru" {
		t.Fatalf("lang query = %q", got)
	}
	if gotURL.Query().Has("limit") {
		t.Fatalf("limit should not be sent when unset: %s", gotURL.RawQuery)
	}
}

func TestPreferredReopenPropagatesServerFailures(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "/messages") {
			http.Error(w, `{"error":{"message":"disk on fire"}}`, http.StatusInternalServerError)
			return
		}
		_, _ = w.Write([]byte(`{"object":"list","data":[{"id":"remote/alpha","default":true,"owned_by":"r"}]}`))
	}))
	defer srv.Close()
	h, err := NewHandler(Options{BaseURL: srv.URL})
	if err != nil {
		t.Fatal(err)
	}
	h.SetServer(&collectSender{})
	h.SetPreferredSessionID("sess_existing")
	if _, err := h.HandleSessionNew(context.Background(), acp.SessionNewParams{}); err == nil || !strings.Contains(err.Error(), "disk on fire") {
		t.Fatalf("err = %v", err)
	}
}

// The server marks the row a session with no model of its own runs on, and
// that is the model the client shows and checks reasoning levels against - not
// the first backend it lists.
func TestRemoteDefaultModelIsTheRowTheServerMarks(t *testing.T) {
	for _, tc := range []struct {
		name, beta, want string
	}{
		{"the marked row", `,"default":true`, "remote/beta"},
		// A server with no agent.model, or one from before the flag, marks
		// nothing: the first backend is the best guess.
		{"no row marked", "", "remote/alpha"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				_, _ = w.Write([]byte(`{"object":"list","data":[
					{"id":"agent","owned_by":"coddy"},
					{"id":"remote/alpha","owned_by":"remote"},
					{"id":"remote/beta","owned_by":"remote"` + tc.beta + `}]}`))
			}))
			defer srv.Close()
			h, err := NewHandler(Options{BaseURL: srv.URL})
			if err != nil {
				t.Fatal(err)
			}
			if err := h.ensureModels(context.Background()); err != nil {
				t.Fatal(err)
			}
			if h.defModel != tc.want {
				t.Fatalf("default model = %q, want %q", h.defModel, tc.want)
			}
		})
	}
}

// A provider row may be named coddy (a coddy acp agent served as a model):
// its rows are owned_by coddy like the session profiles, and they are still
// models to pick; only the profile ids are profiles.
func TestRemoteKeepsTheModelsOfAProviderNamedCoddy(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"object":"list","data":[
			{"id":"agent","owned_by":"coddy"},
			{"id":"plan","owned_by":"coddy"},
			{"id":"ask","owned_by":"coddy"},
			{"id":"coddy/default","owned_by":"coddy","default":true},
			{"id":"coddy/neuraldeep/qwen3.8-27b","owned_by":"coddy"}]}`))
	}))
	defer srv.Close()
	h, err := NewHandler(Options{BaseURL: srv.URL})
	if err != nil {
		t.Fatal(err)
	}
	if err := h.ensureModels(context.Background()); err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, m := range h.models {
		ids = append(ids, m.ID)
	}
	if strings.Join(ids, ",") != "coddy/default,coddy/neuraldeep/qwen3.8-27b" || h.defModel != "coddy/default" {
		t.Fatalf("models = %v, default = %q", ids, h.defModel)
	}
}

// ---- config options ----

func TestSetConfigOptionValidatesModelsAndCarriesThePermissionMode(t *testing.T) {
	var input string
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/models", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"object":"list","data":[
			{"id":"agent","owned_by":"coddy"},
			{"id":"remote/alpha","default":true,"owned_by":"remote"}]}`))
	})
	// The session does not exist on the server until its first prompt.
	mux.HandleFunc("PATCH /coddy/sessions/{id}", func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, `{"error":{"message":"session not found"}}`, http.StatusNotFound)
	})
	mux.HandleFunc("POST /v1/responses", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Input string `json:"input"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		input = body.Input
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("data: [DONE]\n\n"))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	h, err := NewHandler(Options{BaseURL: srv.URL})
	if err != nil {
		t.Fatal(err)
	}
	h.SetServer(&collectSender{})
	if _, err := h.HandleSessionSetConfigOption(context.Background(), acp.SessionSetConfigOptionParams{
		SessionID: "sess_x", ConfigID: "model", Value: "remote/unknown",
	}); err == nil {
		t.Fatal("unknown model must fail")
	}
	// The server's setter decides; a session the server has not created yet
	// holds the change and sends it as a command with its first prompt.
	if _, err := h.HandleSessionSetConfigOption(context.Background(), acp.SessionSetConfigOptionParams{
		SessionID: "sess_x", ConfigID: "permission_mode", Value: "bypass",
	}); err != nil {
		t.Fatalf("permission mode: %v", err)
	}
	sender := &collectSender{}
	if _, err := h.HandleSessionPromptWithSender(context.Background(), acp.SessionPromptParams{
		SessionID: "sess_x", Prompt: []acp.ContentBlock{{Type: "text", Text: "go"}},
	}, sender, nil); err != nil {
		t.Fatalf("prompt: %v", err)
	}
	if input != "/permissions bypass\ngo" {
		t.Fatalf("first prompt input = %q, want the held command before it", input)
	}
	res, err := h.HandleSessionSetConfigOption(context.Background(), acp.SessionSetConfigOptionParams{
		SessionID: "sess_x", ConfigID: "model", Value: "remote/alpha",
	})
	if err != nil {
		t.Fatalf("known model: %v", err)
	}
	found := false
	for _, opt := range res.ConfigOptions {
		if opt.ID == "model" && opt.CurrentValue == "remote/alpha" {
			found = true
		}
	}
	if !found {
		t.Fatalf("model option not updated: %+v", res.ConfigOptions)
	}
}

func TestRemoteReasoningConfigOptionPersistsAndRestores(t *testing.T) {
	const sessionID = "sess_x"
	var patches []map[string]string
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/models", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"object":"list","data":[
			{"id":"agent","owned_by":"coddy"},
			{"id":"remote/terra","default":true,"owned_by":"remote","reasoning_levels":["minimal","low","medium","high"],"reasoning_default":"medium"}]}`))
	})
	mux.HandleFunc("GET /coddy/sessions/{id}/messages", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"messages":[],"selectedModelId":"remote/terra","selectedReasoning":"low"}`))
	})
	mux.HandleFunc("PATCH /coddy/sessions/{id}", func(w http.ResponseWriter, r *http.Request) {
		var patch map[string]string
		if err := json.NewDecoder(r.Body).Decode(&patch); err != nil {
			t.Errorf("decode patch: %v", err)
		}
		patches = append(patches, patch)
		w.WriteHeader(http.StatusNoContent)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	h, err := NewHandler(Options{BaseURL: srv.URL})
	if err != nil {
		t.Fatal(err)
	}
	h.SetServer(&collectSender{})
	h.SetPreferredSessionID(sessionID)
	newResult, err := h.HandleSessionNew(context.Background(), acp.SessionNewParams{})
	if err != nil {
		t.Fatalf("HandleSessionNew: %v", err)
	}
	assertRemoteReasoningOption(t, newResult.ConfigOptions, "low")

	setResult, err := h.HandleSessionSetConfigOption(context.Background(), acp.SessionSetConfigOptionParams{
		SessionID: sessionID, ConfigID: "reasoning", Value: " high ",
	})
	if err != nil {
		t.Fatalf("set reasoning: %v", err)
	}
	assertRemoteReasoningOption(t, setResult.ConfigOptions, "high")
	if len(patches) != 1 || patches[0]["selectedReasoning"] != "high" || len(patches[0]) != 1 {
		t.Fatalf("patches = %#v, want selectedReasoning high only", patches)
	}
	cleared, err := h.HandleSessionSetConfigOption(context.Background(), acp.SessionSetConfigOptionParams{
		SessionID: sessionID, ConfigID: "reasoning", Value: "  ",
	})
	if err != nil {
		t.Fatalf("clear reasoning: %v", err)
	}
	assertRemoteReasoningOption(t, cleared.ConfigOptions, "medium")
	if len(patches) != 2 || patches[1]["selectedReasoning"] != "" || len(patches[1]) != 1 {
		t.Fatalf("clear patches = %#v, want selectedReasoning empty only", patches)
	}

	if _, err := h.HandleSessionSetConfigOption(context.Background(), acp.SessionSetConfigOptionParams{
		SessionID: sessionID, ConfigID: "reasoning", Value: "ultra",
	}); err == nil || !strings.Contains(err.Error(), "unknown reasoning value") {
		t.Fatalf("invalid reasoning error = %v", err)
	}
	if len(patches) != 2 {
		t.Fatalf("invalid reasoning PATCHed: %#v", patches)
	}

	loaded, err := h.HandleSessionLoad(context.Background(), acp.SessionLoadParams{SessionID: sessionID})
	if err != nil {
		t.Fatalf("HandleSessionLoad: %v", err)
	}
	assertRemoteReasoningOption(t, loaded.ConfigOptions, "low")
}

// Loading a remote session adopts the settings snapshot the server answers
// with, so the console shows that session's model, level, mode and permission
// mode on entering it, not the ones of the session it left (#362).
func TestRemoteLoadAdoptsTheSessionsSettings(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/models", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"object":"list","data":[{"id":"remote/terra","default":true,"owned_by":"remote","reasoning_levels":["low","high"],"reasoning_default":"low"}]}`))
	})
	mux.HandleFunc("GET /coddy/sessions/{id}/messages", func(w http.ResponseWriter, r *http.Request) {
		_, _ = fmt.Fprintf(w, `{"messages":[],"selectedModelId":"remote/terra","selectedReasoning":"high","mode":"plan",
			"settings":{"sessionId":%q,"version":7,"model":"remote/terra","reasoning":"high","reasoningChoices":["low","high","off"],"mode":"plan","permissionMode":"bypass","configuredPermissionMode":"ask",
				"overrides":[{"setting":"model","value":"remote/terra","turnsLeft":2}]}}`, r.PathValue("id"))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	h, err := NewHandler(Options{BaseURL: srv.URL})
	if err != nil {
		t.Fatal(err)
	}
	h.SetServer(&collectSender{})
	loaded, err := h.HandleSessionLoad(context.Background(), acp.SessionLoadParams{SessionID: "sess_bypass"})
	if err != nil {
		t.Fatalf("HandleSessionLoad: %v", err)
	}
	current := map[string]string{}
	for _, opt := range loaded.ConfigOptions {
		current[opt.ID] = opt.CurrentValue
	}
	want := map[string]string{"mode": "plan", "model": "remote/terra", "reasoning": "high", "permission_mode": "bypass"}
	for id, value := range want {
		if current[id] != value {
			t.Fatalf("loaded config options %v, want %s = %q", current, id, value)
		}
	}
	// The whole snapshot is there for the console to show, the overrides of
	// the next turns included.
	snap, err := h.SessionSettings("sess_bypass")
	if err != nil {
		t.Fatal(err)
	}
	if snap.PermissionMode != "bypass" || snap.Version != 7 || len(snap.Overrides) != 1 || snap.Overrides[0].TurnsLeft != 2 {
		t.Fatalf("SessionSettings = %+v, want the loaded snapshot", snap)
	}
	// A load answered with an older snapshot than the one the client holds
	// leaves the client's alone: its top-level level is the running turn's.
	h.mirrorSettings("sess_bypass", acp.SessionSettings{SessionID: "sess_bypass", Version: 9, Model: "remote/terra", Reasoning: "low", Mode: "plan", PermissionMode: "bypass", ReasoningChoices: []string{"low", "high", "off"}})
	reloaded, err := h.HandleSessionLoad(context.Background(), acp.SessionLoadParams{SessionID: "sess_bypass"})
	if err != nil {
		t.Fatalf("second HandleSessionLoad: %v", err)
	}
	for _, opt := range reloaded.ConfigOptions {
		if opt.ID == "reasoning" && opt.CurrentValue != "low" {
			t.Fatalf("a stale load moved the level to %q, want the held low", opt.CurrentValue)
		}
	}
	// A later snapshot that names no off takes it away again.
	h.mirrorSettings("sess_bypass", acp.SessionSettings{SessionID: "sess_bypass", Version: 10, Model: "remote/terra", Reasoning: "high", PermissionMode: "bypass", ReasoningChoices: []string{"low", "high"}})
	if _, err := h.HandleSessionSetConfigOption(context.Background(), acp.SessionSetConfigOptionParams{
		SessionID: "sess_bypass", ConfigID: "reasoning", Value: "off",
	}); err == nil {
		t.Fatal("off is still accepted after a snapshot that no longer offers it")
	}

	// A session the server has not pinned yet runs under the mode the server
	// is configured with, which the snapshot named.
	fresh, err := h.HandleSessionNew(context.Background(), acp.SessionNewParams{})
	if err != nil {
		t.Fatalf("HandleSessionNew: %v", err)
	}
	for _, opt := range fresh.ConfigOptions {
		if opt.ID == "permission_mode" {
			if opt.CurrentValue != "ask" {
				t.Fatalf("a new session's permission mode = %q, want the server's ask", opt.CurrentValue)
			}
			return
		}
	}
	t.Fatalf("a new session has no permission option: %+v", fresh.ConfigOptions)
}

func TestRemoteReasoningConfigOptionClampsAfterModelSwitch(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/models", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"object":"list","data":[
			{"id":"remote/alpha","default":true,"owned_by":"remote","reasoning_levels":["minimal","high"],"reasoning_default":"minimal"},
			{"id":"remote/beta","owned_by":"remote","reasoning_levels":["minimal","low"],"reasoning_default":"minimal"}]}`))
	})
	mux.HandleFunc("PATCH /coddy/sessions/{id}", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	h, err := NewHandler(Options{BaseURL: srv.URL})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.HandleSessionSetConfigOption(context.Background(), acp.SessionSetConfigOptionParams{
		SessionID: "sess_x", ConfigID: "reasoning", Value: "high",
	}); err != nil {
		t.Fatalf("set reasoning: %v", err)
	}
	result, err := h.HandleSessionSetConfigOption(context.Background(), acp.SessionSetConfigOptionParams{
		SessionID: "sess_x", ConfigID: "model", Value: "remote/beta",
	})
	if err != nil {
		t.Fatalf("switch model: %v", err)
	}
	assertRemoteReasoningOptionLevels(t, result.ConfigOptions, "minimal", []string{"minimal", "low"})
}

func TestRemoteReasoningConfigOptionRetainsSelectionBeforeFirstPrompt(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/models", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"object":"list","data":[{"id":"remote/terra","default":true,"owned_by":"remote","reasoning_levels":["low","high"],"reasoning_default":"low"}]}`))
	})
	mux.HandleFunc("PATCH /coddy/sessions/{id}", func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, `{"error":{"message":"session not found"}}`, http.StatusNotFound)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	h, err := NewHandler(Options{BaseURL: srv.URL})
	if err != nil {
		t.Fatal(err)
	}
	sender := &collectSender{}
	h.SetServer(sender)
	result, err := h.HandleSessionSetConfigOption(context.Background(), acp.SessionSetConfigOptionParams{
		SessionID: "sess_fresh", ConfigID: "reasoning", Value: "high",
	})
	if err != nil {
		t.Fatalf("set reasoning before first prompt: %v", err)
	}
	assertRemoteReasoningOptionLevels(t, result.ConfigOptions, "high", []string{"low", "high"})
	assertRemoteReasoningOptionLevels(t, h.configOptions(h.session("sess_fresh")), "high", []string{"low", "high"})

	sender.mu.Lock()
	defer sender.mu.Unlock()
	for _, update := range sender.updates {
		if optionUpdate, ok := update.(acp.ConfigOptionUpdate); ok {
			assertRemoteReasoningOptionLevels(t, optionUpdate.ConfigOptions, "high", []string{"low", "high"})
			return
		}
	}
	t.Fatalf("config option update missing: %#v", sender.updates)
}

func TestRemotePromptSendsPrePromptReasoningSelection(t *testing.T) {
	var request responsesRequest
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/models", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"object":"list","data":[{"id":"remote/terra","default":true,"owned_by":"remote","reasoning_levels":["low","high"],"reasoning_default":"low"}]}`))
	})
	mux.HandleFunc("PATCH /coddy/sessions/{id}", func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, `{"error":{"message":"session not found"}}`, http.StatusNotFound)
	})
	mux.HandleFunc("POST /v1/responses", func(w http.ResponseWriter, r *http.Request) {
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Errorf("decode responses request: %v", err)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("data: [DONE]\n\n"))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	h, err := NewHandler(Options{BaseURL: srv.URL})
	if err != nil {
		t.Fatal(err)
	}
	sender := &collectSender{}
	h.SetServer(sender)
	if _, err := h.HandleSessionSetConfigOption(context.Background(), acp.SessionSetConfigOptionParams{
		SessionID: "sess_fresh", ConfigID: "reasoning", Value: "high",
	}); err != nil {
		t.Fatalf("set reasoning before first prompt: %v", err)
	}
	if _, err := h.HandleSessionPromptWithSender(context.Background(), acp.SessionPromptParams{
		SessionID: "sess_fresh",
		Prompt:    []acp.ContentBlock{{Type: "text", Text: "hi"}},
	}, sender, nil); err != nil {
		t.Fatalf("first prompt: %v", err)
	}
	if request.Metadata["reasoning"] != "high" {
		t.Fatalf("response metadata = %#v, want reasoning high", request.Metadata)
	}
}

func assertRemoteReasoningOption(t *testing.T, options []acp.ConfigOption, current string) {
	t.Helper()
	for _, option := range options {
		if option.ID != "reasoning" {
			continue
		}
		if option.Type != "select" || option.CurrentValue != current {
			t.Fatalf("reasoning option = %+v, want select with current %q", option, current)
		}
		want := []string{"minimal", "low", "medium", "high"}
		if len(option.Options) != len(want) {
			t.Fatalf("reasoning options = %+v, want %v", option.Options, want)
		}
		for i, value := range want {
			if option.Options[i].Value != value {
				t.Fatalf("reasoning option %d = %q, want %q", i, option.Options[i].Value, value)
			}
		}
		return
	}
	t.Fatalf("reasoning config option missing: %+v", options)
}

func TestRemoteReasoningPatchFailureDoesNotUpdateLocalState(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/models", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"object":"list","data":[{"id":"remote/terra","default":true,"owned_by":"remote","reasoning_levels":["low","high"],"reasoning_default":"low"}]}`))
	})
	mux.HandleFunc("PATCH /coddy/sessions/{id}", func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, `{"error":{"message":"disk on fire"}}`, http.StatusInternalServerError)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	h, err := NewHandler(Options{BaseURL: srv.URL})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.HandleSessionSetConfigOption(context.Background(), acp.SessionSetConfigOptionParams{
		SessionID: "sess_x", ConfigID: "reasoning", Value: "high",
	}); err == nil || !strings.Contains(err.Error(), "disk on fire") {
		t.Fatalf("reasoning PATCH error = %v", err)
	}
	assertRemoteReasoningOptionLevels(t, h.configOptions(h.session("sess_x")), "low", []string{"low", "high"})
}

func assertRemoteReasoningOptionLevels(t *testing.T, options []acp.ConfigOption, current string, levels []string) {
	t.Helper()
	for _, option := range options {
		if option.ID != "reasoning" {
			continue
		}
		if option.CurrentValue != current {
			t.Fatalf("reasoning current = %q, want %q", option.CurrentValue, current)
		}
		if len(option.Options) != len(levels) {
			t.Fatalf("reasoning options = %+v, want %v", option.Options, levels)
		}
		for i, level := range levels {
			if option.Options[i].Value != level {
				t.Fatalf("reasoning option %d = %q, want %q", i, option.Options[i].Value, level)
			}
		}
		return
	}
	t.Fatalf("reasoning config option missing: %+v", options)
}

func TestHandleSessionNewFailsFastWhenTheRemoteIsUnreachable(t *testing.T) {
	h, err := NewHandler(Options{BaseURL: "http://127.0.0.1:1"})
	if err != nil {
		t.Fatal(err)
	}
	h.SetServer(&collectSender{})
	if _, err := h.HandleSessionNew(context.Background(), acp.SessionNewParams{}); err == nil {
		t.Fatal("unreachable remote must fail session/new")
	} else if !strings.Contains(err.Error(), "remote coddy") {
		t.Fatalf("err = %v", err)
	}
}

func TestNewHandlerRequiresABaseURL(t *testing.T) {
	if _, err := NewHandler(Options{}); err == nil {
		t.Fatal("empty base URL must fail")
	}
	h, err := NewHandler(Options{BaseURL: " http://box:1/ "})
	if err != nil {
		t.Fatal(err)
	}
	if h.BaseURL() != "http://box:1" {
		t.Fatalf("base = %q", h.BaseURL())
	}
}

func TestRemoteErrorTruncatesLongOpaqueBodies(t *testing.T) {
	h, _ := NewHandler(Options{BaseURL: "http://box"})
	res := &http.Response{StatusCode: http.StatusBadGateway, Status: "502 Bad Gateway"}
	err := h.remoteError(res, []byte(strings.Repeat("x", 500)))
	if err == nil || len(err.Error()) > 260 {
		t.Fatalf("err = %v (len %d)", err, len(fmt.Sprint(err)))
	}
}

// A 409 is not always the turn lock: the ask-mode refusal of a plan run uses
// the same status with an actionable message that must reach the operator.
func TestPromptPassesThroughAskModeRefusalOn409(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusConflict)
		_, _ = w.Write([]byte(`{"error":{"message":"plan cannot be run in ask mode: switch to agent mode first"}}`))
	}))
	defer srv.Close()
	_, err := promptOnce(t, srv, &collectSender{})
	if err == nil || !strings.Contains(err.Error(), "ask mode") {
		t.Fatalf("409 refusal was not passed through: %v", err)
	}
	if strings.Contains(err.Error(), "busy") {
		t.Fatalf("409 refusal was mistaken for the turn lock: %v", err)
	}
}

// A permission answer the server refuses with 404 (the prompt was withdrawn:
// a subagent's relayed prompt after the child stopped) or 409 is stale, not
// fatal: the client keeps reading the stream and the turn completes.
func TestAStaleAnswerToAWithdrawnPromptKeepsTheTurnAlive(t *testing.T) {
	for _, status := range []int{http.StatusNotFound, http.StatusConflict} {
		mux := http.NewServeMux()
		mux.HandleFunc("POST /v1/responses", func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = w.Write([]byte("event: permission\n" +
				`data: {"sessionId":"s1","toolCall":{"toolCallId":"child-1","title":"[subagent explore] Run: run_command","status":"pending"},"options":[{"optionId":"allow","name":"Allow","kind":"allow_once"}]}` + "\n\n" +
				`data: {"choices":[{"delta":{"content":"after the withdrawn prompt"}}]}` + "\n\n" +
				"data: [DONE]\n\n"))
		})
		mux.HandleFunc("POST /coddy/sessions/{id}/permission", func(w http.ResponseWriter, _ *http.Request) {
			http.Error(w, `{"error":{"message":"no pending permission for this toolCallId"}}`, status)
		})
		srv := httptest.NewServer(mux)
		sender := &collectSender{}
		res, err := promptOnce(t, srv, sender)
		srv.Close()
		if err != nil {
			t.Fatalf("status %d: a stale permission answer failed the turn: %v", status, err)
		}
		if res == nil || res.StopReason != acp.StopReasonEndTurn {
			t.Fatalf("status %d: result = %+v", status, res)
		}
		if got := strings.Join(sender.texts(), ""); !strings.Contains(got, "after the withdrawn prompt") {
			t.Fatalf("status %d: the stream was not read past the stale answer: %q", status, got)
		}
	}
}

// An id the server does not know still starts a fresh remote session: every
// session id has the same shape now, so nothing about one says it belongs to a
// transcript the client may not write to.
func TestRemoteSessionNewAcceptsAnUnknownPreferredID(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/models", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"object":"list","data":[{"id":"agent","owned_by":"coddy"},{"id":"remote/alpha","owned_by":"remote"}]}`))
	})
	mux.HandleFunc("GET /coddy/sessions/{id}/messages", func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, `{"error":{"message":"session not found"}}`, http.StatusNotFound)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	h, err := NewHandler(Options{BaseURL: srv.URL, Log: slog.Default()})
	if err != nil {
		t.Fatal(err)
	}
	h.SetServer(&collectSender{})
	h.SetPreferredSessionID("sess_fresh_remote")
	if _, err := h.HandleSessionNew(context.Background(), acp.SessionNewParams{}); err != nil {
		t.Fatalf("an unknown preferred id must be accepted: %v", err)
	}
}

// TestSessionListForwardsTheWorkspaceFilter: an editor lists the sessions of
// the folder it has open, so the cwd it sends has to reach the server instead
// of being dropped (which listed every session on the server).
func TestSessionListForwardsTheWorkspaceFilter(t *testing.T) {
	var gotCWD string
	mux := http.NewServeMux()
	mux.HandleFunc("GET /coddy/sessions", func(w http.ResponseWriter, r *http.Request) {
		gotCWD = r.URL.Query().Get("cwd")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"sessions":[{"id":"sess_ws","cwd":"/work/project","title":"one"}]}`))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	h, err := NewHandler(Options{BaseURL: srv.URL})
	if err != nil {
		t.Fatal(err)
	}
	cwd := "/work/project"
	res, err := h.HandleSessionList(context.Background(), acp.SessionListParams{CWD: &cwd})
	if err != nil {
		t.Fatal(err)
	}
	if gotCWD != cwd {
		t.Fatalf("server received cwd=%q, want %q", gotCWD, cwd)
	}
	if len(res.Sessions) != 1 || res.Sessions[0].SessionID != "sess_ws" || res.Sessions[0].CWD != cwd {
		t.Fatalf("sessions = %+v", res.Sessions)
	}
}

// A message the turn reads from the queue, or a deferred one that starts a
// prompt of its own, reaches the console as the operator's message, between
// the answers it sits between.
func TestPromptForwardsQueuedUserMessagesInPlace(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("data: {\"object\":\"chat.completion.chunk\",\"choices\":[{\"delta\":{\"content\":\"first answer\"}}]}\n\n" +
			"event: user_message\ndata: {\"sessionUpdate\":\"user_message_chunk\",\"content\":{\"type\":\"text\",\"text\":\"then update the changelog\"}}\n\n" +
			"event: user_message\ndata: {\"sessionUpdate\":\"user_message_chunk\",\"content\":{\"type\":\"text\",\"text\":\"  \"}}\n\n" +
			"data: {\"object\":\"chat.completion.chunk\",\"choices\":[{\"delta\":{\"content\":\"second answer\"}}]}\n\n" +
			"data: [DONE]\n\n"))
	}))
	defer srv.Close()
	sender := &collectSender{}
	if _, err := promptOnce(t, srv, sender); err != nil {
		t.Fatal(err)
	}
	var got []string
	sender.mu.Lock()
	for _, u := range sender.updates {
		if c, ok := u.(acp.MessageChunkUpdate); ok {
			got = append(got, c.SessionUpdate+":"+c.Content.Text)
		}
	}
	sender.mu.Unlock()
	want := []string{
		acp.UpdateTypeAgentMessageChunk + ":first answer",
		acp.UpdateTypeUserMessageChunk + ":then update the changelog",
		acp.UpdateTypeAgentMessageChunk + ":second answer",
	}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("chunks = %q, want %q", got, want)
	}
}

// Saving the queue mode changes that one key: a field this client does not
// know - a server newer than the console - goes back exactly as it came.
func TestSetQueueModePreferenceKeepsWhatItDoesNotKnow(t *testing.T) {
	var put map[string]json.RawMessage
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/coddy/config":
			_, _ = w.Write([]byte(`{"agent":{"model":"stub/a","future_agent_key":7},"future_section":{"on":true}}`))
		case r.Method == http.MethodPut && r.URL.Path == "/coddy/config":
			if err := json.NewDecoder(r.Body).Decode(&put); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			_, _ = w.Write([]byte(`{"ok":true}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	h, err := NewHandler(Options{BaseURL: srv.URL})
	if err != nil {
		t.Fatal(err)
	}
	if err := h.SetQueueModePreference(session.QueueModeAfterTurn); err != nil {
		t.Fatal(err)
	}
	var agent map[string]json.RawMessage
	if err := json.Unmarshal(put["agent"], &agent); err != nil {
		t.Fatalf("agent section: %v (%s)", err, put["agent"])
	}
	if string(agent["queue_mode"]) != `"after_turn"` || string(agent["future_agent_key"]) != "7" || string(agent["model"]) != `"stub/a"` {
		t.Fatalf("agent section written back as %s", put["agent"])
	}
	if string(put["future_section"]) != `{"on":true}` {
		t.Fatalf("an unknown section was not kept: %s", put["future_section"])
	}
}

// The remote /mcp controls read the policy the server reports: a trust
// control exists only for a gated row under ask. An approval sends back the
// fingerprint the list reported, so the server can refuse it when the
// checkout rewrote the declaration in between; a withdrawal sends nothing.
func TestRemoteMCPTrustFollowsThePolicyAndNamesTheDeclarationShown(t *testing.T) {
	type call struct{ path, body string }
	var calls []call
	policy := "ask"
	mux := http.NewServeMux()
	mux.HandleFunc("GET /coddy/mcp", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"object": "coddy.mcp_list", "workspace": "/work", "project_trust": policy,
			"items": []any{
				map[string]any{"name": "proj", "source": "local", "origin": "project", "gated": true,
					"status": "needs_approval", "transport": "stdio", "command": "proj-mcp",
					"env": map[string]string{"TOKEN": "secret"}, "fingerprint": "sha256:shown", "tools": []any{}},
				map[string]any{"name": "glob", "source": "global", "origin": "home", "gated": false,
					"status": "connected", "transport": "stdio", "command": "glob-mcp",
					"fingerprint": "sha256:glob", "tools": []any{}},
			},
		})
	})
	record := func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		calls = append(calls, call{r.URL.Path, string(raw)})
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
	}
	mux.HandleFunc("POST /coddy/mcp/{name}/trust", record)
	mux.HandleFunc("POST /coddy/mcp/{name}/untrust", record)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	h, err := NewHandler(Options{BaseURL: srv.URL})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(h.Close)
	ctx := context.Background()

	for _, tc := range []struct {
		policy string
		want   map[string]bool
	}{
		{"ask", map[string]bool{"proj": true, "glob": false}},
		{"allow", map[string]bool{"proj": false, "glob": false}},
		{"deny", map[string]bool{"proj": false, "glob": false}},
	} {
		policy = tc.policy
		rows, err := h.MCPServers(ctx, "")
		if err != nil {
			t.Fatal(err)
		}
		for _, row := range rows {
			if row.Approvable != tc.want[row.Name] {
				t.Errorf("policy %s, row %s: Approvable = %v", tc.policy, row.Name, row.Approvable)
			}
			if row.Name == "proj" && (row.Fingerprint != "sha256:shown" || strings.Contains(row.Declaration, "secret")) {
				t.Errorf("proj row = %+v", row)
			}
		}
	}

	if err := h.SetMCPTrust(ctx, "", "proj", "sha256:shown", true); err != nil {
		t.Fatal(err)
	}
	if err := h.SetMCPTrust(ctx, "", "proj", "", false); err != nil {
		t.Fatal(err)
	}
	if len(calls) != 2 || calls[0].path != "/coddy/mcp/proj/trust" || !strings.Contains(calls[0].body, `"fingerprint":"sha256:shown"`) ||
		calls[1].path != "/coddy/mcp/proj/untrust" || calls[1].body != "" {
		t.Fatalf("calls = %+v", calls)
	}
}

// ---- /mcp ----

// The server lists no env or header value, only "<redacted>" in its place,
// and names the variables a declaration reads in reads: the approval summary
// of /mcp in --remote mode takes them from there. A server from before sends
// the values and no reads, and the summary reads them from the values.
func TestMCPServersNameTheVariablesTheServerLists(t *testing.T) {
	for _, tc := range []struct{ name, item, want string }{
		{"current server", `{"name":"tracker","transport":"stdio","command":"tracker-mcp","env":{"KEY":"<redacted>"},"headers":{"X-Team":"<redacted>"},"reads":["TRACKER_KEY"],"gated":true}`,
			"stdio · tracker-mcp · env: KEY · headers: X-Team · reads: ${TRACKER_KEY}"},
		{"older server", `{"name":"tracker","transport":"stdio","command":"tracker-mcp","env":{"KEY":"${TRACKER_KEY}"},"gated":true}`,
			"stdio · tracker-mcp · env: KEY · reads: ${TRACKER_KEY}"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/coddy/mcp" {
					http.NotFound(w, r)
					return
				}
				_, _ = w.Write([]byte(`{"workspace":"/w","project_trust":"ask","items":[` + tc.item + `]}`))
			}))
			defer srv.Close()
			h, err := NewHandler(Options{BaseURL: srv.URL})
			if err != nil {
				t.Fatal(err)
			}
			rows, err := h.MCPServers(context.Background(), "")
			if err != nil || len(rows) != 1 {
				t.Fatalf("rows = %+v, %v", rows, err)
			}
			if !strings.HasPrefix(rows[0].Declaration, tc.want) || strings.Contains(rows[0].Declaration, "redacted") {
				t.Fatalf("declaration = %q, want it to start with %q", rows[0].Declaration, tc.want)
			}
		})
	}
}

// The server's snapshot decides whether there is a toolset to pick: its
// choices become the console's toolset option, and a pick goes to the server
// as selectedToolset.
func TestRemoteToolsetConfigOptionFollowsTheServer(t *testing.T) {
	var patched map[string]interface{}
	mux := http.NewServeMux()
	mux.HandleFunc("PATCH /coddy/sessions/{id}", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&patched)
		_, _ = w.Write([]byte(`{"settings":{"sessionId":"sess_x","version":9,"model":"remote/alpha","mode":"agent","permissionMode":"ask","configuredPermissionMode":"ask","toolset":"lean","toolsetChoices":["lean","default"]}}`))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	h, err := NewHandler(Options{BaseURL: srv.URL})
	if err != nil {
		t.Fatal(err)
	}
	h.SetServer(&collectSender{})
	st := h.session("sess_x")
	for _, opt := range h.configOptions(st) {
		if opt.ID == "toolset" {
			t.Fatalf("a toolset option before the server named any: %+v", opt)
		}
	}
	h.mirrorSettings("sess_x", acp.SessionSettings{SessionID: "sess_x", Version: 1, Model: "remote/alpha", Toolset: "default", ToolsetChoices: []string{"lean", "default"}})
	res, err := h.HandleSessionSetConfigOption(context.Background(), acp.SessionSetConfigOptionParams{SessionID: "sess_x", ConfigID: "toolset", Value: "lean"})
	if err != nil {
		t.Fatal(err)
	}
	if patched["selectedToolset"] != "lean" {
		t.Fatalf("PATCH body = %v", patched)
	}
	var opt *acp.ConfigOption
	for i := range res.ConfigOptions {
		if res.ConfigOptions[i].ID == "toolset" {
			opt = &res.ConfigOptions[i]
		}
	}
	if opt == nil || opt.CurrentValue != "lean" || len(opt.Options) != 2 {
		t.Fatalf("toolset option = %+v", opt)
	}
}

// A session the server has not created yet has no snapshot of its own, so the
// console offers the presets GET /coddy/info names and shows the toolset the
// session's model names until another is picked.
func TestRemoteToolsetBeforeTheFirstPrompt(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/models", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"object":"list","data":[
			{"id":"agent","owned_by":"coddy"},
			{"id":"remote/small","default":true,"owned_by":"remote","toolset":"lean"}]}`))
	})
	mux.HandleFunc("GET /coddy/info", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"object":"coddy.info","toolsets":["lean","wide"]}`))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	h, err := NewHandler(Options{BaseURL: srv.URL})
	if err != nil {
		t.Fatal(err)
	}
	if err := h.ensureModels(context.Background()); err != nil {
		t.Fatal(err)
	}
	var opt *acp.ConfigOption
	for _, o := range h.configOptions(h.session("sess_new")) {
		if o.ID == "toolset" {
			oo := o
			opt = &oo
		}
	}
	if opt == nil || opt.CurrentValue != "lean" || len(opt.Options) != 3 || opt.Options[2].Value != "default" {
		t.Fatalf("toolset option = %+v", opt)
	}
}

// A prompt the local surface dismissed or could not show is posted as a
// cancelled outcome, not as the reject option a person chooses: the server
// tells the two apart for a command the decisions check stopped.
func TestPermissionAnswerTellsADismissalFromAReject(t *testing.T) {
	cases := []struct {
		name string
		res  *acp.PermissionResult
		err  error
		want map[string]string
	}{
		{"allowed", &acp.PermissionResult{Outcome: "selected", OptionID: "allow"}, nil, map[string]string{"toolCallId": "c1", "optionId": "allow"}},
		{"bare allow", &acp.PermissionResult{Outcome: "allow"}, nil, map[string]string{"toolCallId": "c1", "optionId": "allow"}},
		{"rejected", &acp.PermissionResult{Outcome: "selected", OptionID: "reject"}, nil, map[string]string{"toolCallId": "c1", "optionId": "reject"}},
		{"dismissed", &acp.PermissionResult{Outcome: "cancelled", OptionID: "reject"}, nil, map[string]string{"toolCallId": "c1", "outcome": "cancelled"}},
		{"not shown", nil, errors.New("no surface"), map[string]string{"toolCallId": "c1", "outcome": "cancelled"}},
	}
	for _, c := range cases {
		got := permissionAnswer("c1", c.res, c.err)
		if !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: answer = %v, want %v", c.name, got, c.want)
		}
	}
}

// A woken turn's prompt asked aside is answered from here only when this
// surface answered it: one it could not show (an editor that failed or
// withdrew it) stays open for the web UI.
func TestAnsweredHereLeavesAPromptNobodyShowedOpen(t *testing.T) {
	cases := []struct {
		name string
		res  *acp.PermissionResult
		err  error
		want bool
	}{
		{"chosen", &acp.PermissionResult{Outcome: "selected", OptionID: "allow"}, nil, true},
		{"dismissed in a modal", &acp.PermissionResult{Outcome: "cancelled", OptionID: "reject"}, nil, true},
		{"withdrawn by an editor", &acp.PermissionResult{Outcome: "cancelled"}, nil, false},
		{"not delivered", nil, errors.New("closed"), false},
		{"no answer", nil, nil, false},
	}
	for _, c := range cases {
		if got := answeredHere(c.res, c.err); got != c.want {
			t.Errorf("%s: answeredHere = %v, want %v", c.name, got, c.want)
		}
	}
}

func TestRemotePersistentChoiceAndUpdateReplay(t *testing.T) {
	h, err := NewHandler(Options{BaseURL: "http://127.0.0.1:1"})
	if err != nil {
		t.Fatal(err)
	}
	h.models = []remoteModel{{ID: "work/fixture", ReasoningLevels: []string{"high", "persistent"}}}
	st := &sessionState{modelID: "work/fixture", reasoning: "persistent"}
	options := h.modelConfigOptions(st)
	assertRemoteReasoningOptionLevels(t, options, "persistent", []string{"high", "persistent"})
	for _, opt := range options {
		if opt.ID == "reasoning" && opt.Options[1].Name != "∞ Persistent" {
			t.Errorf("reasoning option = %+v", opt.Options[1])
		}
	}
	sender := &collectSender{}
	h.SetServer(sender)
	var rows []messageRow
	if err := json.Unmarshal([]byte(`[
		{"role":"tool","tool_call_id":"question","content":"Sent","agent_update":"Which test?"},
		{"role":"tool","tool_call_id":"other","content":"Skipped"},
		{"role":"assistant","content":"Ready"},
		{"role":"user","content":"Do not resume.","interrupted_turn":true}
	]`), &rows); err != nil {
		t.Fatal(err)
	}
	h.replayMessages("session", rows, nil)
	if got := strings.Join(sender.texts(), "|"); got != "text:Which test?|text:Ready" {
		t.Fatalf("replayed messages = %q", got)
	}
}
