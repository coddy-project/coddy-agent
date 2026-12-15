package mcp

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestEvalResourceOnlyServer(t *testing.T) {
	for _, modern := range []bool{false, true} {
		t.Run(fmt.Sprintf("modern=%t", modern), func(t *testing.T) {
			const uri = "https://example.invalid/report?key=a%2Fb"
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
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
				if r.Header.Get("Authorization") != "Bearer fixture" {
					t.Error("lost MCP credentials")
				}
				result := `{}`
				switch req.Method {
				case methodDiscover:
					if modern {
						result = `{"supportedVersions":["2026-07-28"],"capabilities":{"resources":{}}}`
					}
				case "initialize":
					result = `{"protocolVersion":"2025-11-25","capabilities":{"resources":{}}}`
				case ResourceList:
					if req.Params["cursor"] != "" {
						t.Errorf("cursor: %v", req.Params)
					}
					result = `{"resources":[],"nextCursor":" /+= "}`
				case ResourceRead:
					if req.Params["uri"] != uri || req.Params["extra"] != nil {
						t.Errorf("unexpected parameters: %v", req.Params)
					}
					if modern && (r.Header.Get("Mcp-Method") != ResourceRead || r.Header.Get("Mcp-Name") != uri || req.Params["_meta"] == nil) {
						t.Error("missing modern metadata")
					}
					result = `{"contents":[{"uri":"data:1","text":"42"},{"uri":"data:2","text":"ok"}]}`
				default:
					t.Errorf("unexpected method %s", req.Method)
				}
				w.Header().Set("Content-Type", "application/json")
				if _, err := fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%d,"result":%s}`, req.ID, result); err != nil {
					t.Error(err)
				}
			}))
			defer srv.Close()
			c, err := NewHTTPClient(testCtx(t), "catalog", srv.URL, map[string]string{"Authorization": "Bearer fixture"}, slog.Default())
			if err != nil {
				t.Fatal(err)
			}
			defer func() {
				if err := c.Close(); err != nil {
					t.Error(err)
				}
			}()
			if got, err := c.EvalResource(testCtx(t), ResourceList, `{"cursor":""}`); err != nil || got != `{"resources":[],"nextCursor":" /+= "}` {
				t.Fatalf("list: %s %v", got, err)
			}
			if got, err := c.EvalResource(testCtx(t), ResourceRead, `{"uri":"`+uri+`","extra":1}`); err != nil || got != `[42,"ok"]` {
				t.Fatalf("read: %s %v", got, err)
			}
			if _, err := c.EvalResource(testCtx(t), "tools/call", `{}`); err == nil {
				t.Fatal("accepted arbitrary method")
			}
		})
	}
}

func TestEvalResourceRequiresDistinctCapability(t *testing.T) {
	c := &Client{conn: &conn{tools: []ToolInfo{{Name: ResourceRead}}}}
	if c.HasResourceMethod(ResourceList) {
		t.Fatal("allowed a resource RPC without a resource capability")
	}
	c.conn.resources = true
	if c.HasResourceMethod(ResourceRead) || !c.HasResourceMethod(ResourceList) {
		t.Fatal("a literal resources/read tool should mask only the corresponding RPC")
	}
}

func TestEvalResourceRejectsInvalidResults(t *testing.T) {
	if _, err := decodeEvalResource(ResourceRead, make(json.RawMessage, evalMaxToolResultBytes+1)); err == nil || !strings.Contains(err.Error(), "eval limit") {
		t.Errorf("size guard: %v", err)
	}
	for _, raw := range []string{`null`, `{}`, `{"contents":null}`, `{"contents":[{}]}`, `{"contents":[{"blob":"YQ=="}]}`, `{"resultType":"input_required","requestState":"opaque","contents":[]}`, `{"contents":[{"text":"partial"},{"blob":"YQ=="}]}`} {
		if got, err := decodeEvalResource(ResourceRead, json.RawMessage(raw)); err == nil || got != "" || strings.Contains(err.Error(), "opaque") {
			t.Errorf("%s: %q, %v", raw, got, err)
		}
	}
	if _, err := decodeEvalResource(ResourceList, json.RawMessage(`{"resources":{}}`)); err == nil {
		t.Error("accepted malformed page")
	}
}
