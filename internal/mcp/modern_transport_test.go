package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/oauth2"
)

const (
	modernVersion  = "2026-07-28"
	modernBearer   = "Bearer stored-modern-token"
	modernDiscover = `{"resultType":"complete","supportedVersions":["2026-07-28"],"capabilities":{"tools":{}},"_meta":{"io.modelcontextprotocol/serverInfo":{"name":"strict-fixture","version":"1"}}}`
	modernTools    = `{"resultType":"complete","tools":[{"name":"tenant_echo","inputSchema":{"type":"object","properties":{"tenant":{"type":"string","x-mcp-header":"Tenant"}},"required":["tenant"]}}]}`
	modernToolOK   = `{"resultType":"complete","content":[{"type":"text","text":"tenant:example"}]}`
)

var modernMethods = [...]string{"server/discover", "tools/list", "tools/call"}
var modernResults = [...]string{modernDiscover, modernTools, modernToolOK}

type modernWireRequest struct {
	Version string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Method  string          `json:"method"`
	Params  struct {
		Meta            map[string]json.RawMessage `json:"_meta"`
		ProtocolVersion string                     `json:"protocolVersion"`
		Name            string                     `json:"name"`
		Arguments       map[string]string          `json:"arguments"`
		RequestID       json.RawMessage            `json:"requestId"`
	} `json:"params"`
}

func (r modernWireRequest) validate(step int) error {
	if step >= len(modernMethods) || r.Method != modernMethods[step] || r.Version != "2.0" || len(r.ID) == 0 || bytes.Equal(r.ID, []byte("null")) {
		return fmt.Errorf("unexpected JSON-RPC request at step %d: method=%q version=%q id=%s", step+1, r.Method, r.Version, r.ID)
	}
	var version string
	if json.Unmarshal(r.Params.Meta["io.modelcontextprotocol/protocolVersion"], &version) != nil || version != modernVersion {
		return fmt.Errorf("%s: missing or incorrect protocolVersion in _meta: %q", r.Method, version)
	}
	var capabilities map[string]json.RawMessage
	if json.Unmarshal(r.Params.Meta["io.modelcontextprotocol/clientCapabilities"], &capabilities) != nil || capabilities == nil {
		return fmt.Errorf("%s: missing or invalid clientCapabilities in _meta", r.Method)
	}
	var info struct{ Name, Version string }
	if json.Unmarshal(r.Params.Meta["io.modelcontextprotocol/clientInfo"], &info) != nil || info.Name == "" || info.Version == "" {
		return fmt.Errorf("%s: missing or invalid clientInfo in _meta", r.Method)
	}
	if r.Method == "tools/call" && (r.Params.Name != "tenant_echo" || r.Params.Arguments["tenant"] != "example") {
		return fmt.Errorf("unexpected tool name or arguments: %q %v", r.Params.Name, r.Params.Arguments)
	}
	return nil
}

func (r modernWireRequest) reply(w io.Writer, field, body string) error {
	_, err := fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%s,"%s":%s}`+"\n", r.ID, field, body)
	return err
}

func serveModernHTTP(t *testing.T, w http.ResponseWriter, req *http.Request, step int, bearer string, status int, rpcError string) {
	t.Helper()
	reject := func(err error) {
		t.Error(err)
		http.Error(w, err.Error(), http.StatusBadRequest)
	}
	if req.Method != http.MethodPost || req.Header.Get("Authorization") != bearer || req.Header.Get("Mcp-Session-Id") != "" {
		reject(fmt.Errorf("unexpected HTTP request at step %d: method=%s authorization=%q session=%q", step+1, req.Method, req.Header.Get("Authorization"), req.Header.Get("Mcp-Session-Id")))
		return
	}
	var rpc modernWireRequest
	if err := json.NewDecoder(req.Body).Decode(&rpc); err != nil {
		reject(err)
		return
	}
	if err := rpc.validate(step); err != nil {
		reject(err)
		return
	}
	for name, want := range map[string]string{
		"Mcp-Protocol-Version": modernVersion,
		"Mcp-Method":           rpc.Method,
		"Mcp-Name":             rpc.Params.Name,
		"Mcp-Param-Tenant":     rpc.Params.Arguments["tenant"],
	} {
		if got := req.Header.Get(name); got != want {
			reject(fmt.Errorf("%s: header %s = %q, want %q", rpc.Method, name, got, want))
			return
		}
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	field, body := "result", modernResults[step]
	if rpcError != "" {
		field, body = "error", rpcError
	}
	if err := rpc.reply(w, field, body); err != nil {
		t.Errorf("reply to %s: %v", rpc.Method, err)
	}
}

func openModernHTTP(t *testing.T, ctx context.Context, address, bearer string) (*Client, error) {
	t.Helper()
	if bearer == "" {
		return NewHTTPClient(ctx, "modern", address, nil, slog.Default())
	}
	cfg, srv := oauthFixture(t, address)
	storeOAuthFixture(t, srv, cfg.Paths.Home, oauth2.Token{AccessToken: "stored-modern-token"})
	pool := NewPool(nil)
	t.Cleanup(pool.Close)
	return NewTrustGate(cfg).Acquire(ctx, pool, srv, "")
}

func startModernStdio(t *testing.T, ctx context.Context, barrier string) (*Client, error) {
	t.Helper()
	command, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	return NewStdioClient(ctx, "modern", command, []string{"-test.run=^TestMCPModernStdioHelper$"}, []string{"CODDY_TEST_MODERN_STDIO=1", "CODDY_TEST_MODERN_BARRIER=" + barrier}, slog.Default())
}

func TestMCPModernStdioHelper(t *testing.T) {
	if os.Getenv("CODDY_TEST_MODERN_STDIO") != "1" {
		return
	}
	if err := runModernStdioFixture(os.Stdin, os.Stdout, os.Getenv("CODDY_TEST_MODERN_BARRIER")); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	os.Exit(0) // Keep the Go test runner's output off the MCP wire.
}

func runModernStdioFixture(in io.Reader, out io.Writer, barrier string) error {
	dec := json.NewDecoder(in)
	var cancelled modernWireRequest
	for step := 0; ; step++ {
		var rpc modernWireRequest
		if err := dec.Decode(&rpc); err != nil {
			if err == io.EOF {
				return nil
			}
			return err
		}
		if barrier != "" && step == 3 {
			if rpc.Method != "notifications/cancelled" || rpc.Version != "2.0" || len(rpc.ID) != 0 || !bytes.Equal(rpc.Params.RequestID, cancelled.ID) {
				return fmt.Errorf("expected cancellation for id %s, got method %q notification id %s requestId %s", cancelled.ID, rpc.Method, rpc.ID, rpc.Params.RequestID)
			}
			continue
		}
		requestStep := step
		if barrier != "" && step == 4 {
			requestStep = 2
		}
		if err := rpc.validate(requestStep); err != nil {
			return err
		}
		if barrier != "" && step == 2 {
			cancelled = rpc
			if err := signalModernStdioBarrier(barrier); err != nil {
				return err
			}
			continue
		}
		if barrier != "" && step == 4 {
			if err := cancelled.reply(out, "result", `{"resultType":"complete","content":[{"type":"text","text":"late cancelled reply"}]}`); err != nil {
				return err
			}
		}
		if err := rpc.reply(out, "result", modernResults[requestStep]); err != nil {
			return err
		}
	}
}

func signalModernStdioBarrier(address string) error {
	client := &http.Client{Timeout: 5 * time.Second}
	response, err := client.Post(address, "text/plain", nil)
	if err != nil {
		return fmt.Errorf("signal stdio barrier: %w", err)
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode != http.StatusNoContent {
		return fmt.Errorf("signal stdio barrier: %s", response.Status)
	}
	return nil
}

func TestMCPModernStdioCancellation(t *testing.T) {
	seen := make(chan struct{}, 1)
	barrier := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		seen <- struct{}{}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer barrier.Close()
	ctx := testCtx(t)
	client, err := startModernStdio(t, ctx, barrier.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = client.Close() }()
	callCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := client.CallTool(callCtx, "tenant_echo", `{"tenant":"example"}`)
		done <- err
	}()
	select {
	case <-seen:
	case err := <-done:
		t.Fatalf("tool call returned before subprocess saw it: %v", err)
	case <-ctx.Done():
		t.Fatal("subprocess did not receive the tool call")
	}
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("cancelled call returned %v, want context.Canceled", err)
		}
	case <-ctx.Done():
		t.Fatal("cancelled call did not return")
	}
	got, err := client.CallTool(ctx, "tenant_echo", `{"tenant":"example"}`)
	if err != nil || got != "tenant:example" {
		t.Fatalf("next tool call after cancellation: got %q, err %v", got, err)
	}
}

func TestMCPLegacyHTTPNegotiatedVersion(t *testing.T) {
	for _, tc := range []struct {
		version string
		accept  bool
	}{
		{version: "2025-11-25", accept: true},
		{version: "2099-01-01"},
	} {
		t.Run(tc.version, func(t *testing.T) {
			var requests atomic.Int32
			methods := [...]string{"server/discover", "initialize", "notifications/initialized", "tools/list", "tools/call"}
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				step := int(requests.Add(1)) - 1
				if step >= len(methods) || r.Method != http.MethodPost {
					t.Errorf("unexpected HTTP request at step %d: %s", step+1, r.Method)
					w.WriteHeader(http.StatusMethodNotAllowed)
					return
				}
				var rpc modernWireRequest
				if err := json.NewDecoder(r.Body).Decode(&rpc); err != nil || rpc.Method != methods[step] {
					t.Errorf("step %d: method=%q, want %q; decode error=%v", step+1, rpc.Method, methods[step], err)
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				if step == 0 {
					http.Error(w, "must initialize first", http.StatusBadRequest)
					return
				}
				if rpc.Params.Meta != nil || r.Header.Get("Mcp-Method") != "" || r.Header.Get("Mcp-Name") != "" || r.Header.Get("Mcp-Param-Tenant") != "" {
					t.Errorf("legacy request %s carries modern metadata or headers", rpc.Method)
				}
				if step >= 2 && (!tc.accept || r.Header.Get("Mcp-Protocol-Version") != tc.version) {
					t.Errorf("unexpected legacy request %s after negotiating %s: protocol header %q", rpc.Method, tc.version, r.Header.Get("Mcp-Protocol-Version"))
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				var result string
				switch rpc.Method {
				case "initialize":
					result = fmt.Sprintf(`{"protocolVersion":%q,"capabilities":{"tools":{}},"serverInfo":{"name":"legacy-fixture","version":"1"}}`, tc.version)
				case "notifications/initialized":
					w.WriteHeader(http.StatusAccepted)
					return
				case "tools/list":
					result = `{"tools":[{"name":"tenant_echo","inputSchema":{"type":"object"}}]}`
				case "tools/call":
					result = `{"content":[{"type":"text","text":"legacy"}]}`
				}
				w.Header().Set("Content-Type", "application/json")
				if err := rpc.reply(w, "result", result); err != nil {
					t.Errorf("reply to %s: %v", rpc.Method, err)
				}
			}))
			defer server.Close()
			ctx := testCtx(t)
			client, err := openModernHTTP(t, ctx, server.URL, "")
			if client != nil {
				defer func() { _ = client.Close() }()
			}
			if !tc.accept {
				if client != nil || err == nil || !strings.Contains(err.Error(), tc.version) || requests.Load() != 2 {
					t.Fatalf("unsupported version: client opened=%v, error=%v, HTTP requests=%d; want rejection after initialize", client != nil, err, requests.Load())
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			got, err := client.CallTool(ctx, "tenant_echo", `{}`)
			if err != nil || got != "legacy" || requests.Load() != 5 {
				t.Fatalf("legacy call: got %q, err %v, HTTP requests=%d", got, err, requests.Load())
			}
		})
	}
}

func TestMCPModernHTTPRecognized400DoesNotDowngrade(t *testing.T) {
	for _, auth := range []struct{ name, bearer string }{{"plain", ""}, {"OAuth", modernBearer}} {
		for _, tc := range []struct{ name, reply string }{
			{"header-mismatch", `{"code":-32020,"message":"Header mismatch"}`},
			{"unsupported-version", `{"code":-32022,"message":"Unsupported protocol version","data":{"requested":"2026-07-28","supported":["2099-01-01"]}}`},
		} {
			t.Run(auth.name+"/"+tc.name, func(t *testing.T) {
				var requests atomic.Int32
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if requests.Add(1) != 1 {
						t.Errorf("unexpected request after recognized modern HTTP 400: %s", r.Method)
						w.WriteHeader(http.StatusMethodNotAllowed)
						return
					}
					serveModernHTTP(t, w, r, 0, auth.bearer, http.StatusBadRequest, tc.reply)
				}))
				defer server.Close()
				client, err := openModernHTTP(t, testCtx(t), server.URL, auth.bearer)
				if client != nil {
					defer func() { _ = client.Close() }()
				}
				if err == nil || client != nil || requests.Load() != 1 {
					t.Fatalf("client opened=%v, err=%v, HTTP requests=%d; want a single discovery request and an error", client != nil, err, requests.Load())
				}
			})
		}
	}
}

func TestMCPModernHTTPDoesNotReplayToolCall(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		step := int(requests.Add(1)) - 1
		if step < 2 {
			serveModernHTTP(t, w, r, step, "", http.StatusOK, "")
			return
		}
		if step > 2 {
			t.Errorf("unexpected request after tool call: %s", r.Method)
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		// Once discovery selected the era, a generic 400 cannot trigger legacy fallback.
		serveModernHTTP(t, w, r, step, "", http.StatusBadRequest, `{"code":-32602,"message":"tool rejected after dispatch"}`)
	}))
	defer server.Close()
	ctx := testCtx(t)
	client, err := openModernHTTP(t, ctx, server.URL, "")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = client.Close() }()
	if got, err := client.CallTool(ctx, "tenant_echo", `{"tenant":"example"}`); err == nil || requests.Load() != 3 {
		t.Fatalf("failed tool call: got %q, err %v, HTTP requests=%d; want exactly one tool call and no fallback", got, err, requests.Load())
	}
}

func TestMCPPostRedirect(t *testing.T) {
	for _, code := range []int{307, 308} {
		for _, legacy := range []bool{false, true} {
			t.Run(fmt.Sprintf("%d/SSE=%v", code, legacy), func(t *testing.T) {
				var calls atomic.Int32
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if calls.Add(1) == 1 {
						w.Header().Set("Location", "/again")
						w.WriteHeader(code)
						return
					}
					w.WriteHeader(http.StatusBadRequest)
				}))
				defer server.Close()
				ctx := testCtx(t)
				data := []byte(`{"jsonrpc":"2.0","method":"tools/call","id":1,"params":{"name":"send"}}`)
				var err error
				if legacy {
					tr := sseTransport{stream: ctx, hc: http.DefaultClient, endpoint: server.URL}
					err = tr.Send(ctx, data)
				} else {
					tr := streamableHTTPTransport{life: ctx, hc: http.DefaultClient, url: server.URL}
					err = tr.send(ctx, data, modernHeaders("tools/call"))
				}
				if err == nil || calls.Load() != 1 {
					t.Errorf("redirect: %d requests, error %v", calls.Load(), err)
				}
			})
		}
	}
}

// legacyFallbackFixture describes a Streamable HTTP server that rejects
// server/discover and serves the classic handshake the way legacy servers do.
type legacyFallbackFixture struct {
	bearer string
	tool   string
	text   string
	reject func(w http.ResponseWriter, rpc modernWireRequest)
}

// replyMethodNotFound answers a JSON-RPC request the way a server without
// server/discover does: HTTP 404 with a JSON-RPC -32601 method error.
func replyMethodNotFound(w http.ResponseWriter, rpc modernWireRequest, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusNotFound)
	_, _ = fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%s,"error":{"code":-32601,"message":%q,"data":{"method":%q}}}`, rpc.ID, message, rpc.Method)
}

// startLegacyFallbackFixture serves server/discover through reject and then
// initialize, notifications/initialized, tools/list and tools/call, checking
// that the legacy requests carry no modern metadata or headers.
func startLegacyFallbackFixture(t *testing.T, fixture legacyFallbackFixture) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	var requests atomic.Int32
	methods := [...]string{"server/discover", "initialize", "notifications/initialized", "tools/list", "tools/call"}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		step := int(requests.Add(1)) - 1
		if step >= len(methods) || r.Method != http.MethodPost {
			t.Errorf("unexpected HTTP request at step %d: %s", step+1, r.Method)
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		if got := r.Header.Get("Authorization"); got != fixture.bearer {
			t.Errorf("step %d: authorization=%q, want %q", step+1, got, fixture.bearer)
		}
		var rpc modernWireRequest
		if err := json.NewDecoder(r.Body).Decode(&rpc); err != nil || rpc.Method != methods[step] {
			t.Errorf("step %d: method=%q, want %q; decode error=%v", step+1, rpc.Method, methods[step], err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if step == 0 {
			if rpc.Params.Meta == nil || r.Header.Get("Mcp-Method") != rpc.Method || r.Header.Get("Mcp-Protocol-Version") != modernVersion {
				t.Errorf("discovery request is not modern: method=%q meta=%v headers=%v", rpc.Method, rpc.Params.Meta != nil, r.Header)
			}
			fixture.reject(w, rpc)
			return
		}
		if rpc.Params.Meta != nil || r.Header.Get("Mcp-Method") != "" || r.Header.Get("Mcp-Name") != "" || r.Header.Get("Mcp-Param-Tenant") != "" {
			t.Errorf("legacy request %s carries modern metadata or headers", rpc.Method)
		}
		if step >= 2 && r.Header.Get("Mcp-Protocol-Version") != latestHandshakeVersion {
			t.Errorf("legacy request %s: protocol header %q, want %q", rpc.Method, r.Header.Get("Mcp-Protocol-Version"), latestHandshakeVersion)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		var result string
		switch rpc.Method {
		case "initialize":
			if rpc.Params.ProtocolVersion != latestHandshakeVersion {
				t.Errorf("initialize protocolVersion=%q, want %q", rpc.Params.ProtocolVersion, latestHandshakeVersion)
			}
			result = `{"protocolVersion":"2025-11-25","capabilities":{"tools":{"listChanged":false}},"serverInfo":{"name":"Official GitLab MCP Server","version":"19.7.0"}}`
		case "notifications/initialized":
			w.WriteHeader(http.StatusAccepted)
			return
		case "tools/list":
			result = fmt.Sprintf(`{"tools":[{"name":%q,"inputSchema":{"type":"object"}}]}`, fixture.tool)
		case "tools/call":
			if rpc.Params.Name != fixture.tool {
				t.Errorf("tools/call name=%q, want %q", rpc.Params.Name, fixture.tool)
			}
			result = fmt.Sprintf(`{"content":[{"type":"text","text":%q}]}`, fixture.text)
		}
		w.Header().Set("Content-Type", "application/json")
		if err := rpc.reply(w, "result", result); err != nil {
			t.Errorf("reply to %s: %v", rpc.Method, err)
		}
	}))
	t.Cleanup(server.Close)
	return server, &requests
}

// A server that rejects server/discover with HTTP 404 and JSON-RPC -32601
// only lacks discovery: the client continues with the classic handshake.
func TestMCPDiscoveryMethodNotFoundHTTP404FallsBack(t *testing.T) {
	for _, mode := range []string{"plain", "OAuth"} {
		t.Run(mode, func(t *testing.T) {
			bearer := ""
			if mode == "OAuth" {
				bearer = modernBearer
			}
			server, requests := startLegacyFallbackFixture(t, legacyFallbackFixture{
				bearer: bearer,
				tool:   "tenant_echo",
				text:   "legacy",
				reject: func(w http.ResponseWriter, rpc modernWireRequest) {
					replyMethodNotFound(w, rpc, "sensitive")
				},
			})
			ctx := testCtx(t)
			client, err := openModernHTTP(t, ctx, server.URL, bearer)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = client.Close() }()
			got, err := client.CallTool(ctx, "tenant_echo", `{}`)
			if err != nil || got != "legacy" || requests.Load() != 5 {
				t.Fatalf("legacy call: got %q, err %v, HTTP requests=%d", got, err, requests.Load())
			}
		})
	}
}

// GitLab MCP 19.7.0 answers server/discover with HTTP 404 JSON-RPC -32601 and
// serves the classic 2025-11-25 handshake; the tool call must work.
func TestMCPGitLabDiscoveryFallback(t *testing.T) {
	server, requests := startLegacyFallbackFixture(t, legacyFallbackFixture{
		tool: "get_mcp_server_version",
		text: "19.7.0",
		reject: func(w http.ResponseWriter, rpc modernWireRequest) {
			replyMethodNotFound(w, rpc, "Method not found")
		},
	})
	ctx := testCtx(t)
	client, err := openModernHTTP(t, ctx, server.URL, "")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = client.Close() }()
	tools := client.Tools()
	if len(tools) != 1 || tools[0].Name != "get_mcp_server_version" {
		t.Fatalf("tools: %v", tools)
	}
	got, err := client.CallTool(ctx, "get_mcp_server_version", `{}`)
	if err != nil || got != "19.7.0" || requests.Load() != 5 {
		t.Fatalf("tool call: got %q, err %v, HTTP requests=%d", got, err, requests.Load())
	}
}

// The same method-not-found answer on initialize stays a fatal method error:
// it does not trigger a legacy SSE request and does not reflect the server's
// message field back to the caller.
func TestMCPInitializeMethodNotFoundHTTP404IsFatal(t *testing.T) {
	for _, discoveryNotFound := range []bool{false, true} {
		name := "legacy discovery"
		if discoveryNotFound {
			name = "discovery method not found"
		}
		t.Run(name, func(t *testing.T) {
			var requests atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				step := int(requests.Add(1)) - 1
				if r.Method != http.MethodPost {
					t.Errorf("unexpected %s request after initialize failed", r.Method)
					w.WriteHeader(http.StatusMethodNotAllowed)
					return
				}
				var rpc modernWireRequest
				if err := json.NewDecoder(r.Body).Decode(&rpc); err != nil {
					t.Errorf("decode: %v", err)
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				switch {
				case step == 0 && rpc.Method == "server/discover" && discoveryNotFound:
					w.Header().Set("Content-Type", "application/json")
					w.WriteHeader(http.StatusNotFound)
					_ = rpc.reply(w, "error", `{"code":-32601,"message":"sensitive","data":{"method":"server/discover"}}`)
				case step == 0 && rpc.Method == "server/discover":
					http.Error(w, "must initialize first", http.StatusBadRequest)
				case step == 1 && rpc.Method == "initialize":
					w.Header().Set("Content-Type", "application/json")
					w.WriteHeader(http.StatusNotFound)
					_ = rpc.reply(w, "error", `{"code":-32601,"message":"sensitive"}`)
				default:
					t.Errorf("unexpected request %d: %s", step+1, rpc.Method)
					w.WriteHeader(http.StatusInternalServerError)
				}
			}))
			defer server.Close()
			ctx := testCtx(t)
			client, err := openModernHTTP(t, ctx, server.URL, "")
			if client != nil {
				_ = client.Close()
			}
			if err == nil || !strings.Contains(err.Error(), "-32601") || strings.Contains(err.Error(), "sensitive") || errors.Is(err, errTryLegacySSE) || requests.Load() != 2 {
				t.Fatalf("initialize method not found: client opened=%v, error=%v, HTTP requests=%d", client != nil, err, requests.Load())
			}
		})
	}
}

func TestMCPLegacyStdioExit(t *testing.T) {
	if os.Getenv("CODDY_TEST_LEGACY_EXIT") == "1" {
		dec := json.NewDecoder(os.Stdin)
		for _, method := range []string{"initialize", "notifications/initialized", "tools/list"} {
			var req modernWireRequest
			if dec.Decode(&req) != nil || req.Method != method {
				os.Exit(1)
			}
			if req.Method == "notifications/initialized" {
				continue
			}
			result := `{"protocolVersion":"2025-11-25"}`
			if method == "tools/list" {
				result = `{"tools":[]}`
			}
			if req.reply(os.Stdout, "result", result) != nil {
				os.Exit(2)
			}
		}
		_, _ = io.Copy(io.Discard, os.Stdin)
		os.Exit(0)
	}
	cmd, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	c, err := NewStdioClient(testCtx(t), "legacy-exit", cmd, []string{"-test.run=^TestMCPLegacyStdioExit$"}, []string{"CODDY_TEST_LEGACY_EXIT=1"}, slog.Default())
	if err != nil {
		t.Fatal(err)
	}
	_ = c.Close()
}

func TestMCPDiscoveryVersionAndCapabilities(t *testing.T) {
	for _, version := range []string{modernVersion, "2099-01-01"} {
		t.Run(version, func(t *testing.T) {
			var calls atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if calls.Add(1) != 1 || r.Method != http.MethodPost || r.Header.Get("Mcp-Method") != "server/discover" || r.Header.Get("Mcp-Protocol-Version") != modernVersion || r.Header.Get("Mcp-Session-Id") != "" || r.Header.Get("Mcp-Name") != "" || r.Header.Get("Mcp-Param-Tenant") != "" || r.Header.Get("X-Test") != "allowed" {
					t.Errorf("unexpected %s with headers %v", r.Method, r.Header)
					w.WriteHeader(500)
					return
				}
				var rpc modernWireRequest
				if err := json.NewDecoder(r.Body).Decode(&rpc); err != nil {
					t.Error(err)
					return
				}
				w.Header().Set("Mcp-Session-Id", "ignored")
				if err := rpc.reply(w, "result", `{"supportedVersions":["`+version+`"],"capabilities":{}}`); err != nil {
					t.Error(err)
				}
			}))
			defer server.Close()
			headers := map[string]string{"mcp-protocol-version": "wrong", "mcp-method": "wrong", "MCP-NAME": "wrong", "Mcp-Session-Id": "wrong", "Mcp-Param-tenant": "wrong", "X-Test": "allowed"}
			c, err := NewHTTPClient(testCtx(t), "no-tools", server.URL, headers, slog.Default())
			if c != nil {
				if len(c.Tools()) != 0 {
					t.Error("unexpected tools")
				}
				_ = c.Close()
				<-c.conn.stopped()
			}
			if (err == nil) != (version == modernVersion) || calls.Load() != 1 {
				t.Errorf("version=%s: %v, %d requests", version, err, calls.Load())
			}
		})
	}
}
