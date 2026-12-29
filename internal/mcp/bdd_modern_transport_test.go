package mcp

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/cucumber/godog"
)

func TestMCPModernTransportFeature(t *testing.T) {
	suite := godog.TestSuite{ScenarioInitializer: func(sc *godog.ScenarioContext) {
		var transport, got string
		var requests atomic.Int32
		sc.Step(`^a strict modern MCP server over (HTTP with OAuth|HTTP|stdio)$`, func(kind string) {
			transport = kind
		})
		sc.Step(`^Coddy connects and calls its advertised tool$`, func() error {
			ctx := testCtx(t)
			var client *Client
			var err error
			if transport == "stdio" {
				client, err = startModernStdio(t, ctx, "")
			} else {
				var bearer string
				if transport == "HTTP with OAuth" {
					bearer = modernBearer
				}
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					step := int(requests.Add(1)) - 1
					serveModernHTTP(t, w, r, step, bearer, http.StatusOK, "")
				}))
				defer server.Close()
				client, err = openModernHTTP(t, ctx, server.URL, bearer)
			}
			if err != nil {
				return err
			}
			defer func() { _ = client.Close() }()
			if tools := client.Tools(); len(tools) != 1 || tools[0].Name != "tenant_echo" {
				return fmt.Errorf("unexpected tools: %v", tools)
			}
			got, err = client.CallTool(ctx, "tenant_echo", `{"tenant":"example"}`)
			return err
		})
		sc.Step(`^the modern server returns the tool result$`, func() error {
			if got != "tenant:example" {
				return fmt.Errorf("unexpected tool result: %q", got)
			}
			if strings.HasPrefix(transport, "HTTP") && requests.Load() != 3 {
				return fmt.Errorf("got %d HTTP requests, want discovery, tool listing and tool call", requests.Load())
			}
			return nil
		})
		var legacy *httptest.Server
		var legacyRequests *atomic.Int32
		var legacyGot string
		sc.Step(`^a legacy Streamable HTTP server that rejects server/discover with JSON-RPC -32601$`, func() {
			legacy, legacyRequests = startLegacyFallbackFixture(t, legacyFallbackFixture{
				tool: "get_mcp_server_version",
				text: "19.7.0",
				reject: func(w http.ResponseWriter, rpc modernWireRequest) {
					replyMethodNotFound(w, rpc, "Method not found")
				},
			})
		})
		sc.Step(`^Coddy connects to the legacy server and calls its advertised tool$`, func() error {
			ctx := testCtx(t)
			client, err := openModernHTTP(t, ctx, legacy.URL, "")
			if err != nil {
				return err
			}
			defer func() { _ = client.Close() }()
			tools := client.Tools()
			if len(tools) != 1 || tools[0].Name != "get_mcp_server_version" {
				return fmt.Errorf("unexpected tools: %v", tools)
			}
			legacyGot, err = client.CallTool(ctx, "get_mcp_server_version", `{}`)
			return err
		})
		sc.Step(`^the legacy server returns the tool result$`, func() error {
			if legacyGot != "19.7.0" {
				return fmt.Errorf("unexpected tool result: %q", legacyGot)
			}
			if legacyRequests.Load() != 5 {
				return fmt.Errorf("got %d HTTP requests, want discovery, initialize, initialized, tool listing and tool call", legacyRequests.Load())
			}
			return nil
		})
		var endpoint string
		var logs bytes.Buffer
		var catalog *Client
		sc.Step(`^an MCP server offering issue\.get and 2nd_lookup-v1$`, func() {
			endpoint = protocolFixture(t, func(method string, params map[string]any) string {
				if method == "tools/list" {
					return `{"tools":[{"name":"issue.get","inputSchema":{"type":"object"}},{"name":"2nd_lookup-v1","inputSchema":{"type":"object"}}]}`
				}
				if method != "tools/call" || params["name"] != "2nd_lookup-v1" {
					t.Errorf("unexpected call %s %v", method, params)
				}
				return `{"content":[{"type":"text","text":"ok"}]}`
			})
		})
		sc.Step(`^Coddy loads the tool catalog$`, func() error {
			var err error
			catalog, err = NewHTTPClient(testCtx(t), "issues", endpoint, nil, slog.New(slog.NewJSONHandler(&logs, &slog.HandlerOptions{Level: slog.LevelWarn})))
			if err == nil {
				t.Cleanup(func() { _ = catalog.Close() })
			}
			return err
		})
		sc.Step(`^only 2nd_lookup-v1 is listed and callable$`, func() error {
			if tools := catalog.Tools(); len(tools) != 1 || tools[0].Name != "2nd_lookup-v1" {
				return fmt.Errorf("tools: %v", tools)
			}
			text, err := catalog.CallTool(testCtx(t), "2nd_lookup-v1", `{}`)
			if err != nil || text != "ok" {
				return fmt.Errorf("result %q, err=%v", text, err)
			}
			return nil
		})
		sc.Step(`^a warning identifies the server, the skipped tool and the name rule$`, func() error {
			return checkToolWarnings(logs.String(), "issues", "invalid tool name: expected ^[A-Za-z0-9_-]+$", "issue.get")
		})
	}, Options: &godog.Options{Format: "progress", Paths: []string{"../../features/mcp_modern_transport.feature"}, TestingT: t}}
	if suite.Run() != 0 {
		t.Fatal("MCP modern transport feature failed")
	}
}

func checkToolWarnings(logs, server, reason string, tools ...string) error {
	lines := strings.Split(strings.TrimSpace(logs), "\n")
	if len(lines) != len(tools) {
		return fmt.Errorf("expected %d warnings, got %s", len(tools), logs)
	}
	for i, line := range lines {
		var record struct{ Level, Msg, Server, Tool, Reason string }
		if err := json.Unmarshal([]byte(line), &record); err != nil {
			return err
		}
		if record.Level != "WARN" || record.Msg != "mcp skipped invalid tool definition" || record.Server != server || record.Tool != tools[i] || record.Reason != reason {
			return fmt.Errorf("unexpected warning: %s", line)
		}
	}
	return nil
}

func TestMCPInvalidServerPrefix(t *testing.T) {
	for _, server := range []string{"demo.v1", "1demo", "_demo", "-demo", "тест"} {
		t.Run(server, func(t *testing.T) {
			endpoint := protocolFixture(t, func(string, map[string]any) string {
				return `{"tools":[{"name":"one","inputSchema":{"type":"object"}},{"name":"two","inputSchema":{"type":"object"}}]}`
			})
			var logs bytes.Buffer
			c, err := NewHTTPClient(testCtx(t), server, endpoint, nil, slog.New(slog.NewJSONHandler(&logs, &slog.HandlerOptions{Level: slog.LevelWarn})))
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = c.Close() }()
			if len(c.Tools()) != 0 {
				t.Fatalf("unexpected tools: %v", c.Tools())
			}
			if err := checkToolWarnings(logs.String(), server, "invalid server name: expected ^[A-Za-z][A-Za-z0-9_-]*$", "one", "two"); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestMCPHiddenNameKeepsRPCSchema(t *testing.T) {
	endpoint := protocolFixture(t, func(method string, _ map[string]any) string {
		if method == "tools/list" {
			return `{"tools":[{"name":"issue.get","inputSchema":{"type":"object","properties":{"tenant":{"type":"string","x-mcp-header":"Tenant"}}},"outputSchema":{"type":"object","required":["id"]}}]}`
		}
		return `{"content":[],"structuredContent":{}}`
	})
	c, err := NewHTTPClient(testCtx(t), "issues", endpoint, nil, slog.Default())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close() }()
	const args = `{"tenant":"example"}`
	headers, err := c.conn.requestHeaders("tools/call", map[string]any{"name": "issue.get", "arguments": json.RawMessage(args)})
	if err != nil || headers.Get("Mcp-Param-Tenant") != "example" {
		t.Errorf("headers=%v err=%v", headers, err)
	}
	if _, err := c.CallTool(testCtx(t), "issue.get", args); err == nil || !strings.Contains(err.Error(), "outputSchema") {
		t.Fatalf("expected outputSchema error, got %v", err)
	}
}
