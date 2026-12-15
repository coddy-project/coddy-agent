package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// A server accepting both eras isolates the result and pagination tests
// from whether the client uses discovery or initialize to start.
func protocolFixture(t *testing.T, reply func(method string, params map[string]any) string) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Errorf("unexpected %s after the server answered", r.Method)
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		var req struct {
			ID     int
			Method string
			Params map[string]any
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
			return
		}
		if req.ID == 0 {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		var result string
		switch req.Method {
		case "server/discover":
			result = `{"resultType":"complete","supportedVersions":["2026-07-28"],"capabilities":{"tools":{}}}`
		case "initialize":
			result = `{"protocolVersion":"2025-11-25","capabilities":{"tools":{}}}`
		default:
			result = reply(req.Method, req.Params)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%d,"result":%s}`, req.ID, result)
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

func TestMCPResultTypes(t *testing.T) {
	for _, kind := range []string{`"input_required"`, `"not_registered"`, `null`, `false`, `""`} {
		t.Run(kind, func(t *testing.T) {
			var calls atomic.Int32
			endpoint := protocolFixture(t, func(method string, params map[string]any) string {
				if method == "tools/list" {
					return `{"tools":[{"name":"echo","inputSchema":{"type":"object"}}]}`
				}
				calls.Add(1)
				return `{"resultType":` + kind + `,"requestState":"opaque","content":[{"type":"text","text":"not complete"}]}`
			})
			c, err := NewHTTPClient(testCtx(t), "types", endpoint, nil, slog.Default())
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = c.Close() }()
			text, err := c.CallTool(testCtx(t), "echo", `{}`)
			if err == nil || text != "" || calls.Load() != 1 || strings.Contains(err.Error(), "opaque") {
				t.Fatalf("result %q, err=%v, calls=%d", text, err, calls.Load())
			}
		})
	}
}

func TestMCPToolPages(t *testing.T) {
	endpoint := protocolFixture(t, func(_ string, params map[string]any) string {
		switch params["cursor"] {
		case nil:
			return `{"tools":[],"nextCursor":""}`
		case "":
			return `{"tools":[{"name":"first","inputSchema":{"type":"object"}}],"nextCursor":" /+= "}`
		case " /+= ":
			return `{"tools":[{"name":"second","inputSchema":{"type":"object"}}]}`
		default:
			t.Errorf("unexpected cursor: %v", params["cursor"])
			return `{}`
		}
	})
	c, err := NewHTTPClient(testCtx(t), "pages", endpoint, nil, slog.Default())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close() }()
	if tools := c.Tools(); len(tools) != 2 || tools[0].Name != "first" || tools[1].Name != "second" {
		t.Fatalf("tools = %v", tools)
	}
}

func TestMCPInvalidToolPages(t *testing.T) {
	for _, page := range []string{`null`, `{}`, `{"tools":null}`, `{"tools":[],"nextCursor":"loop"}`, `{"resultType":"future","tools":[]}`, `{"resultType":"input_required","requestState":"secret"}`} {
		var n atomic.Int32
		endpoint := protocolFixture(t, func(_ string, _ map[string]any) string {
			if n.Add(1) > 2 {
				t.Error("continued after repeated cursor")
				return `{"tools":[]}`
			}
			return page
		})
		c, err := NewHTTPClient(testCtx(t), "invalid", endpoint, nil, slog.Default())
		if err == nil {
			_ = c.Close()
			t.Errorf("accepted %s", page)
		}
	}
}

func TestMCPStructuredResult(t *testing.T) {
	for _, tc := range []struct {
		kind, result, want string
		reject             bool
	}{
		{"array", `{"content":[],"structuredContent":[1]}`, `[1]`, false},
		{"null", `{"content":[],"structuredContent":null}`, `null`, false},
		{"array", `{"content":[],"structuredContent":null}`, ``, true},
		{"object", `null`, ``, true},
	} {
		endpoint := protocolFixture(t, func(method string, _ map[string]any) string {
			if method == "tools/list" {
				return `{"tools":[{"name":"echo","inputSchema":{"type":"object"},"outputSchema":{"type":"` + tc.kind + `"}}]}`
			}
			return tc.result
		})
		ctx := testCtx(t)
		c, err := NewHTTPClient(ctx, "schema", endpoint, nil, slog.Default())
		if err != nil {
			t.Fatal(err)
		}
		out, err := c.CallToolResult(ctx, "echo", `{}`)
		_ = c.Close()
		if (err != nil) != tc.reject || string(out.StructuredContent) != tc.want {
			t.Errorf("schema %s, result %s: got %q, err=%v", tc.kind, tc.result, out.StructuredContent, err)
		}
	}
}

func TestMCPEmptyHTTPResponse(t *testing.T) {
	for _, status := range []int{200, 202, 204} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(status) }))
		ctx, cancel := context.WithTimeout(testCtx(t), time.Second)
		c, err := NewHTTPClient(ctx, "empty", server.URL, nil, slog.Default())
		cancel()
		server.Close()
		if c != nil {
			_ = c.Close()
		}
		if err == nil || errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("empty HTTP %d: want immediate protocol error, got %v", status, err)
		}
	}
}

func TestMCPMissingCapabilityDoesNotDowngrade(t *testing.T) {
	for _, bearer := range []string{"", modernBearer} {
		var calls atomic.Int32
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if calls.Add(1) > 1 {
				w.WriteHeader(http.StatusInternalServerError)
				return
			}
			serveModernHTTP(t, w, r, 0, bearer, 400, `{"code":-32021,"message":"sensitive`+strings.Repeat("x", 70000)+`"}`)
		}))
		c, err := openModernHTTP(t, testCtx(t), server.URL, bearer)
		server.Close()
		if c != nil {
			_ = c.Close()
		}
		if err == nil || calls.Load() != 1 || strings.Contains(err.Error(), "sensitive") {
			t.Errorf("expected one request and a sanitized error, got %d calls, error %.80v", calls.Load(), err)
		}
	}
}
