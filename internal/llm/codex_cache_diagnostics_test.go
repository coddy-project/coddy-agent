package llm

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/tidwall/gjson"
)

func TestPromptCacheCodexDiagnosticAllowlistAndScope(t *testing.T) {
	t.Setenv("CODDY_CODEX_CACHE_DIAGNOSTICS", "1")
	var logs bytes.Buffer
	if NewCodexCacheDiagnostics(t.Context(), slog.New(slog.NewJSONHandler(&logs, nil))) != nil {
		t.Fatal("instrumentation enabled without debug logger")
	}
	log := slog.New(slog.NewJSONHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	d := NewCodexCacheDiagnostics(t.Context(), log)
	other := NewCodexCacheDiagnostics(t.Context(), log)
	const body = `{"input":[{"type":"private-type","call_id":"private-call"}],"instructions":"private-instructions","tools":["private-tool"],"private-option":"private-value"}`
	sends := 0
	send := func(c *CodexCacheDiagnostics, id uint64, payload string, normal bool, count int) {
		t.Helper()
		ctx, call := c.Begin(t.Context(), id, 0, 0, normal)
		for range count {
			req := httptest.NewRequestWithContext(ctx, http.MethodPost, "/private-path", strings.NewReader(payload))
			req.Header.Set("Authorization", "private-auth")
			req.GetBody = func() (io.ReadCloser, error) { return io.NopCloser(strings.NewReader(payload)), nil }
			if payload == "unreadable" {
				req.GetBody = func() (io.ReadCloser, error) { return nil, errors.New("private-error") }
			}
			_, err := call.middleware(codexDigest{}, false)(req, func(next *http.Request) (*http.Response, error) {
				sends++
				got, err := io.ReadAll(next.Body)
				if err != nil || string(got) != payload || next != req || req.Header.Get("Authorization") != "private-auth" {
					t.Fatal("middleware changed the request")
				}
				return &http.Response{StatusCode: 200, Request: next}, nil
			})
			if err != nil {
				t.Fatal(err)
			}
		}
		call.Finish(true)
	}
	send(d, 1, body, true, 1)
	send(other, 2, body, true, 1) // other turn, same fixture
	changed := strings.ReplaceAll(body, "private-", "private-next-")
	send(d, 3, changed, true, 2) // only the first outbound send compares
	send(d, 4, body, true, 1)    // multi-send step did not seed a baseline
	send(d, 5, body, false, 1)   // recovery never compares or seeds
	send(d, 6, "unreadable", true, 1)
	if sends != 7 {
		t.Fatal("extra sends")
	}
	text := logs.String()
	if strings.Contains(text, "private-") || strings.Count(text, `"previous_call_id":`) != 1 {
		t.Fatal("private data or unexpected comparison in records")
	}
	for _, want := range []string{`"previous_call_id":1`, `"current_type":"other"`, `"instructions_changed":true`, `"tools_changed":true`, `"options_changed":true`, `"field_layout_changed":true`, `"send":1`, `"phase":"recovery"`, `"status":"unreadable"`} {
		if !strings.Contains(text, want) {
			t.Errorf("missing %s", want)
		}
	}
}

func TestPromptCacheCodexDiagnosticDynamicInstructions(t *testing.T) {
	t.Setenv("CODDY_CODEX_CACHE_DIAGNOSTICS", "1")
	var logs bytes.Buffer
	log := slog.New(slog.NewJSONHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	d := NewCodexCacheDiagnostics(t.Context(), log)
	send := func(id uint64, instructions string, dynamic bool) {
		t.Helper()
		ctx, call := d.Begin(t.Context(), id, int(id), 0, true)
		payload := fmt.Sprintf(`{"input":[{"role":"developer","content":"private-stable"}],"instructions":%q}`, instructions)
		req := httptest.NewRequestWithContext(ctx, http.MethodPost, "/responses", strings.NewReader(payload))
		req.GetBody = func() (io.ReadCloser, error) { return io.NopCloser(strings.NewReader(payload)), nil }
		if _, err := call.middleware(codexDigest{}, true, dynamic)(req, func(req *http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: 200, Request: req}, nil
		}); err != nil {
			t.Fatal(err)
		}
		if id == 2 {
			logCodexInputTransformations(ctx, `{"input_transformations":[{"type":"reasoning","action":"removed","reason":"prefix_mismatch","id":"private-opaque"},{"type":"reasoning","action":"removed","reason":"private-other"},{"type":"message","action":"removed","reason":"prefix_mismatch"}]}`)
		}
		call.Finish(true)
	}
	send(1, "private-old", true)
	send(2, "private-new", true)
	send(3, "private-new", false)
	send(4, "private-legacy", false)
	seen := make(map[int64]bool)
	for _, line := range strings.Split(strings.TrimSpace(logs.String()), "\n") {
		entry := gjson.Parse(line)
		id := entry.Get("call_id").Int()
		if entry.Get("msg").Str == "codex cache input transformations" {
			if id != 2 || entry.Get("transformations").Int() != 3 || entry.Get("reasoning_prefix_mismatch_removed").Int() != 1 {
				t.Fatal("wrong transformation counts or call association")
			}
			seen[-1] = true
		} else if entry.Get("stable_prefix_changed").Exists() {
			if entry.Get("stable_prefix_changed").Bool() != (id != 2) ||
				entry.Get("dynamic_instructions_changed").Bool() != (id == 2) ||
				entry.Get("instruction_routing_changed").Bool() != (id == 3) {
				t.Fatalf("wrong instruction or prefix classification for call %d", id)
			}
			seen[id] = true
		}
	}
	if len(seen) != 4 || strings.Contains(logs.String(), "private-") {
		t.Fatal("missing diagnostic records or private data escaped")
	}
}

func TestPromptCacheCodexDiagnosticWireIdentity(t *testing.T) {
	t.Setenv("CODDY_CODEX_CACHE_DIAGNOSTICS", "1")
	var logs bytes.Buffer
	log := slog.New(slog.NewJSONHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	const sessionID = 2
	t.Cleanup(func() { codexBaselines.discard(sessionID) })
	dir := t.TempDir()
	expBase := time.Now()
	credential := func(subject, claim, account string, hours time.Duration) codexAuthFile {
		payload := fmt.Sprintf(`{"exp":%d,"sub":%q,"https://api.openai.com/auth":{"chatgpt_account_id":%q}}`, expBase.Add(hours*time.Hour).Unix(), subject, claim)
		return codexAuthFile{AuthMode: codexAuthModeChatGPT, Tokens: codexTokens{
			AccessToken: "eyJhbGciOiJub25lIn0." + base64.RawURLEncoding.EncodeToString([]byte(payload)) + ".sig",
			AccountID:   account,
		}}
	}
	const account = "private-account"
	sends := 0
	var sentSession string
	client := &http.Client{Transport: diagnosticRoundTripFunc(func(r *http.Request) (*http.Response, error) {
		sends++
		sentSession = r.Header.Get("session_id")
		if err := r.Body.Close(); err != nil {
			return nil, err
		}
		var stream bytes.Buffer
		sseCompleted(&stream)
		return &http.Response{StatusCode: 200, Request: r, Body: io.NopCloser(&stream)}, nil
	})}
	provider := newCodexProvider("test-model", writeCodexAuth(t, dir, credential("private-user", account, account, 1)), false, "https://private-first.invalid", client, 0, "")
	provider.scopeSession("private-conversation", "private-profile", "none")
	var previousSession string
	otherDir := t.TempDir()
	for i, tc := range []struct {
		name, user, claim, stored string
		hours                     time.Duration
		compare, wireSame         bool
	}{
		{"first", "private-user", account, account, 1, false, false},
		{"refresh", "private-user", account, account, 2, true, true},
		{"user changes", "private-other-user", account, account, 2, false, false},
		{"new user steady", "private-other-user", account, account, 2, true, true},
		{"account changes", "private-other-user", "private-new-account", "private-new-account", 2, false, false},
		{"unconfirmed workspace", "private-other-user", "", "private-new-account", 2, false, false},
		{"unconfirmed bearer changes", "private-other-user", "", "private-new-account", 3, false, false},
		{"endpoint changes", "private-other-user", "", "private-new-account", 3, false, true},
		{"scoped login steady", "private-user", account, account, 2, false, false},
		{"provider row changes", "private-user", account, account, 2, false, false},
		{"proxy changes", "private-user", account, account, 2, false, false},
		{"unscoped instance", "private-user", account, account, 2, false, false},
		{"unscoped exact bearer", "private-user", account, account, 2, true, true},
		{"unscoped bearer changes", "private-other-user", account, account, 2, false, true},
		{"unscoped login source changes", "private-other-user", account, account, 2, false, true},
	} {
		switch tc.name {
		case "endpoint changes":
			provider.baseURL = "https://private-second.invalid"
		case "scoped login steady":
			provider.scopeSession("private-conversation", "private-profile", "none")
		case "provider row changes":
			provider.scopeSession("private-conversation", "private-other-profile", "none")
		case "proxy changes":
			provider.scopeSession("private-conversation", "private-other-profile", "http://private-proxy.invalid")
		case "unscoped instance":
			provider.hasSessionScope = false
		}
		auth := credential(tc.user, tc.claim, tc.stored, tc.hours)
		if tc.name == "unscoped login source changes" {
			provider.auth = newManagedCodexAuthSource(writeCodexAuth(t, otherDir, auth), false, client)
		} else {
			writeCodexAuth(t, dir, auth)
		}
		logs.Reset()
		kind := RequestTurnUser
		if i%2 != 0 {
			kind = RequestTurnBackgroundWake
		}
		d := BeginCodexCacheTurn(t.Context(), log, sessionID, kind)
		ctx, call := d.Begin(t.Context(), uint64(i+1), 0, 0, true)
		_, err := provider.Complete(ctx, []Message{{Role: RoleUser, Content: "private-content"}}, nil)
		call.Finish(err == nil)
		d.EndTurn(false, err != nil)
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if sentSession == "" || (sentSession == previousSession) != tc.wireSame {
			t.Errorf("%s: unexpected wire session continuity", tc.name)
		}
		previousSession = sentSession
		if strings.Contains(logs.String(), "private-") || strings.Contains(logs.String(), sentSession) || strings.Contains(logs.String(), auth.Tokens.AccessToken) {
			t.Fatalf("%s: private wire data escaped", tc.name)
		}
		var record struct {
			Previous uint64 `json:"previous_call_id"`
			Reason   string `json:"baseline_reason"`
		}
		if err := json.Unmarshal(logs.Bytes(), &record); err != nil {
			t.Fatal(err)
		}
		wantPrevious := uint64(0)
		if tc.compare {
			wantPrevious = uint64(i)
		}
		if record.Previous != wantPrevious {
			t.Errorf("%s: comparison targets %d; want %d", tc.name, record.Previous, wantPrevious)
		}
		if i > 0 && !tc.compare && record.Reason != "scope_changed" {
			t.Errorf("%s: missing scope reset reason: %q", tc.name, record.Reason)
		}
	}
	logs.Reset()
	if _, err := provider.Complete(t.Context(), []Message{{Role: RoleUser, Content: "side call"}}, nil); err != nil {
		t.Fatal(err)
	}
	if sends != 16 || logs.Len() != 0 {
		t.Fatal("extra sends or side call was observed")
	}
}

func TestPromptCacheCodexDiagnosticTurnFailures(t *testing.T) {
	t.Setenv("CODDY_CODEX_CACHE_DIAGNOSTICS", "1")
	for _, tc := range []struct {
		name, reason                             string
		success, recovery, cancelled, unreadable bool
		sends                                    int
	}{
		{name: "failed response", sends: 1, reason: "call_failed"},
		{name: "cancelled", sends: 1, cancelled: true, reason: "turn_cancelled"},
		{name: "retry", sends: 2, success: true, reason: "retried_send"},
		{name: "unreadable", sends: 1, success: true, unreadable: true, reason: "unreadable"},
		{name: "no send", reason: "no_observed_send"},
		{name: "recovery", sends: 1, success: true, recovery: true, reason: "recovery"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const sid = 3
			t.Cleanup(func() { codexBaselines.discard(sid) })
			var logs bytes.Buffer
			log := slog.New(slog.NewJSONHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
			begin := func() *CodexCacheDiagnostics { return BeginCodexCacheTurn(t.Context(), log, sid, RequestTurnUser) }
			send := func(d *CodexCacheDiagnostics, id uint64, step, count int, normal, success, unreadable bool) gjson.Result {
				t.Helper()
				logs.Reset()
				ctx, call := d.Begin(t.Context(), id, step, 0, normal)
				const payload = `{"input":[{"role":"system","content":[]}]}`
				for range count {
					req := httptest.NewRequestWithContext(ctx, http.MethodPost, "/responses", strings.NewReader(payload))
					req.GetBody = func() (io.ReadCloser, error) {
						if unreadable {
							return nil, errors.New("private-body-error")
						}
						return io.NopCloser(strings.NewReader(payload)), nil
					}
					_, err := call.middleware(codexDigest{}, false)(req, func(r *http.Request) (*http.Response, error) {
						return &http.Response{StatusCode: 200, Request: r}, nil
					})
					if err != nil {
						t.Fatal(err)
					}
				}
				call.Finish(success)
				return gjson.Parse(logs.String())
			}
			d := begin()
			send(d, 1, 0, 1, true, true, false)
			d.EndTurn(false, false)

			d = begin()
			send(d, 2, 0, tc.sends, !tc.recovery, tc.success, tc.unreadable)
			d.EndTurn(tc.cancelled, !tc.success)
			d = begin()
			got := send(d, 3, 0, 1, true, true, false)
			// No baseline from two user turns ago should leak across the failure.
			if got.Get("baseline_reason").Str != tc.reason || got.Get("previous_call_id").Exists() {
				t.Errorf("unexpected missing-baseline record: %s", got.Raw)
			}
			send(d, 4, 1, tc.sends, !tc.recovery, tc.success, tc.unreadable)
			d.EndTurn(tc.cancelled, !tc.success)

			d = begin()
			got = send(d, 5, 0, 1, true, true, false)
			d.EndTurn(false, false)
			if got.Get("previous_call_id").Uint() != 3 || got.Get("first_diff").Int() != -1 {
				t.Errorf("did not retain the last eligible request of the preceding turn: %s", got.Raw)
			}
		})
	}
}

func TestPromptCacheCodexDiagnosticLimits(t *testing.T) {
	req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader("x"))
	req.ContentLength = codexDiagnosticMaxBytes + 1
	req.GetBody = func() (io.ReadCloser, error) {
		t.Fatal("oversized body should be skipped without reading")
		return nil, nil
	}
	if shape, status := codexShape(req); shape != nil || status != "body_limit" {
		t.Fatalf("oversized body: status = %s", status)
	}
	for _, n := range []int{codexDiagnosticMaxItems, codexDiagnosticMaxItems + 1} {
		body := `{"input":[` + strings.Repeat(`{},`, n-1) + `{}]}`
		req.ContentLength = int64(len(body))
		req.GetBody = func() (io.ReadCloser, error) { return io.NopCloser(strings.NewReader(body)), nil }
		shape, status := codexShape(req)
		if n == codexDiagnosticMaxItems && (status != "ok" || shape == nil || len(shape.items) != n) ||
			n > codexDiagnosticMaxItems && (status != "item_limit" || shape != nil) {
			t.Errorf("%d items: status = %s", n, status)
		}
	}
}

func TestPromptCacheCodexDiagnosticBodyLength(t *testing.T) {
	const body = `{"input":[]}`
	for _, tc := range []struct {
		name   string
		length int
		copy   string
		status string
	}{
		{"exact", len(body), body, "ok"},
		{"short copy", len(body) + 1, body, "body_length_mismatch"},
		{"long copy", len(body) - 1, body, "body_length_mismatch"},
		{"empty copy", len(body), "", "body_length_mismatch"},
		{"over byte limit", codexDiagnosticMaxBytes, body + strings.Repeat(" ", codexDiagnosticMaxBytes+1-len(body)), "body_limit"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body))
			req.ContentLength = int64(tc.length)
			req.GetBody = func() (io.ReadCloser, error) { return io.NopCloser(strings.NewReader(tc.copy)), nil }
			shape, status := codexShape(req)
			if status != tc.status || (shape != nil) != (tc.status == "ok") {
				t.Errorf("shape present = %t, status = %q; want %q", shape != nil, status, tc.status)
			}
			got, err := io.ReadAll(req.Body)
			if err != nil || string(got) != body {
				t.Fatalf("observer modified the original body: %v", err)
			}
		})
	}
}

func TestPromptCacheCodexDiagnosticRedirects(t *testing.T) {
	t.Setenv("CODDY_CODEX_CACHE_DIAGNOSTICS", "1")
	const payload = `{"input":[{"type":"message"}]}`
	const target = "https://private-host.invalid/private-route"
	type hop struct {
		status   int
		location string
	}
	const failure = "private-dial-error"
	cases := []struct {
		name   string
		hops   []hop
		policy error
		status string
	}{
		{"307 self", []hop{{307, target}, {200, ""}}, nil, "redirected"},
		{"308 away and back", []hop{{308, "/private-other"}, {307, target}, {200, ""}}, nil, "redirected"},
		{"308 transport failure", []hop{{308, "/private-other"}, {0, ""}}, nil, "route_unconfirmed"},
		{"308 refused by policy", []hop{{308, "/private-other"}}, http.ErrUseLastResponse, "route_unconfirmed"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var logs bytes.Buffer
			d := NewCodexCacheDiagnostics(t.Context(), slog.New(slog.NewJSONHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
			type result struct {
				requests []string
				policies int
				status   int
				err      string
			}
			send := func(hops []hop, policy error, callID uint64, diagnostics bool) result {
				t.Helper()
				var got result
				client := &http.Client{Transport: diagnosticRoundTripFunc(func(r *http.Request) (*http.Response, error) {
					idx := len(got.requests)
					body, err := io.ReadAll(r.Body)
					if err != nil {
						t.Fatal(err)
					}
					if err := r.Body.Close(); err != nil {
						t.Fatal(err)
					}
					if idx >= len(hops) || string(body) != payload {
						t.Fatal("unexpected send or changed body during replay")
					}
					got.requests = append(got.requests, r.Method+" "+r.URL.String()+" "+string(body))
					if hops[idx].status == 0 {
						return nil, errors.New(failure)
					}
					h := make(http.Header)
					h.Set("Location", hops[idx].location)
					return &http.Response{StatusCode: hops[idx].status, Header: h, Request: r, Body: http.NoBody}, nil
				}), CheckRedirect: func(_ *http.Request, via []*http.Request) error {
					got.policies++
					if len(via) != got.policies {
						t.Fatal("unexpected redirect history")
					}
					return policy
				}}
				ctx := t.Context()
				var call *CodexCacheCall
				if diagnostics {
					ctx, call = d.Begin(ctx, callID, 0, 0, true)
				}
				req, err := http.NewRequestWithContext(ctx, http.MethodPost, target, strings.NewReader(payload))
				if err != nil {
					t.Fatal(err)
				}
				do := client.Do
				if call != nil {
					do = func(req *http.Request) (*http.Response, error) {
						return call.middleware(codexDigest{}, false)(req, client.Do)
					}
				}
				res, err := do(req)
				if err != nil {
					got.err = err.Error()
				}
				if res != nil {
					got.status = res.StatusCode
					if err := res.Body.Close(); err != nil {
						t.Fatal(err)
					}
				}
				call.Finish(err == nil)
				return got
			}
			direct := []hop{{200, ""}}
			check := func(hops []hop, policy error, id, wantPrevious uint64, wantStatus string) {
				t.Helper()
				logs.Reset()
				want, got := send(hops, policy, id, false), send(hops, policy, id, true)
				if !slices.Equal(got.requests, want.requests) || len(got.requests) != len(hops) || got.policies != want.policies || got.status != want.status || got.err != want.err {
					t.Fatal("diagnostics changed requests, redirect policy or result")
				}
				if strings.Contains(logs.String(), "private-") {
					t.Fatal("private route or error escaped")
				}
				var rec struct {
					Previous uint64 `json:"previous_call_id"`
					Status   string `json:"status"`
					Send     int    `json:"send"`
				}
				if err := json.Unmarshal(logs.Bytes(), &rec); err != nil {
					t.Fatal(err)
				}
				if rec.Previous != wantPrevious || rec.Status != wantStatus || rec.Send != 0 {
					t.Errorf("call %d: %+v; want previous=%d status=%s send=0", id, rec, wantPrevious, wantStatus)
				}
			}
			check(tc.hops, tc.policy, 1, 0, tc.status)
			check(direct, nil, 2, 0, "ok")
			check(direct, nil, 3, 2, "ok")
			check(tc.hops, tc.policy, 4, 0, tc.status)
			check(direct, nil, 5, 0, "ok")
			check(direct, nil, 6, 5, "ok")
		})
	}
}
