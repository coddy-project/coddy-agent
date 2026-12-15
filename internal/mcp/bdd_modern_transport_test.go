package mcp

import (
	"fmt"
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
	}, Options: &godog.Options{Format: "progress", Paths: []string{"../../features/mcp_modern_transport.feature"}, TestingT: t}}
	if suite.Run() != 0 {
		t.Fatal("MCP modern transport feature failed")
	}
}
