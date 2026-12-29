package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/EvilFreelancer/coddy-agent/internal/version"
)

const (
	perRequestVersion      = "2026-07-28"
	latestHandshakeVersion = "2025-11-25"
	methodDiscover         = "server/discover"
)

func clientInfo() map[string]string {
	return map[string]string{"name": "coddy-agent", "version": version.Get()}
}

func requestMeta() map[string]any {
	return map[string]any{
		"io.modelcontextprotocol/protocolVersion":    perRequestVersion,
		"io.modelcontextprotocol/clientCapabilities": map[string]any{},
		"io.modelcontextprotocol/clientInfo":         clientInfo(),
	}
}

func initializeParams(preferred string) map[string]any {
	return map[string]any{"protocolVersion": preferred, "capabilities": map[string]any{}, "clientInfo": clientInfo()}
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func (e *rpcError) Error() string { return fmt.Sprintf("jsonrpc error %d: %s", e.Code, e.Message) }

// A server that recognizes the per-request version must never be treated
// as an uninitialized legacy session, even when it rejects our request.
func (e *rpcError) modern() bool {
	return e.Code == -32020 || e.Code == -32021 || e.Code == -32022
}

// Only a complete, bounded reply can justify retrying in legacy mode.
func readProtocolError(resp *http.Response) ([]byte, error) {
	const limit = 1 << 20
	body, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil || len(body) > limit {
		return nil, fmt.Errorf("mcp: could not read complete HTTP %d error within 1 MiB", resp.StatusCode)
	}
	if e := modernHTTPError(resp.StatusCode, body); e != nil {
		return nil, e
	}
	return body, nil
}

// Keep only known codes from an HTTP error. In particular, never reflect a
// server-supplied message, version list or body back to an OAuth caller.
func modernHTTPError(status int, body []byte) error {
	var response struct {
		Error struct {
			Code int `json:"code"`
		} `json:"error"`
	}
	if json.Unmarshal(body, &response) != nil {
		return nil
	}
	e := &rpcError{Code: response.Error.Code}
	switch e.Code {
	case -32601:
		// A missing method is not a missing endpoint. Never retry it over SSE.
		if status != http.StatusNotFound {
			return nil
		}
		return errHTTPMethodNotFound
	case -32020:
		e.Message = "MCP request header mismatch"
	case -32021:
		e.Message = "required client capability missing"
	case -32022:
		e.Message = "unsupported MCP protocol version " + perRequestVersion
	default:
		return nil
	}
	return e
}

var (
	errHTTPMethodNotFound = errors.New("mcp: HTTP 404: JSON-RPC -32601 method not found")
	errTryLegacySSE       = errors.New("legacy HTTP handshake rejected")
	errConnClosed         = errors.New("connection closed")
	errProbeClosed        = errors.New("stdio closed during discovery")
)

func legacyHTTPStatus(err error) bool {
	var status *httpStatusError
	return errors.As(err, &status) && (status.status == http.StatusBadRequest || status.status == http.StatusNotFound || status.status == http.StatusMethodNotAllowed)
}

func (c *conn) initialize(ctx context.Context) error {
	preferred := latestHandshakeVersion
	if _, legacy := c.tr.(*sseTransport); legacy {
		preferred = "2024-11-05"
	} else if tr, ok := c.tr.(*stdioTransport); !ok || !tr.skipDiscovery {
		c.protocol = perRequestVersion
		modern, err := c.discover(ctx)
		if err != nil || modern {
			return err
		}
		c.protocol = ""
	}
	result, err := c.call(ctx, "initialize", initializeParams(preferred))
	if err != nil {
		if legacyHTTPStatus(err) {
			return fmt.Errorf("%w: %w", errTryLegacySSE, err)
		}
		return err
	}
	var hello struct {
		Version      string                     `json:"protocolVersion"`
		Capabilities map[string]json.RawMessage `json:"capabilities"`
	}
	if err := json.Unmarshal(result, &hello); err != nil {
		return fmt.Errorf("invalid initialize result: %w", err)
	}
	c.resources = advertisesResources(hello.Capabilities)
	// Older tool servers can omit capabilities altogether.
	_, tools := hello.Capabilities["tools"]
	c.noTools = c.resources && !tools
	switch hello.Version {
	case latestHandshakeVersion, "2025-06-18", "2025-03-26", "2024-11-05":
		c.protocol = hello.Version
	default:
		return fmt.Errorf("unsupported MCP protocol version %q", hello.Version)
	}
	if tr, ok := c.tr.(*streamableHTTPTransport); ok {
		tr.legacyVersion = c.protocol
	}
	return c.notify(ctx, "notifications/initialized", nil)
}

func (c *conn) discover(ctx context.Context) (bool, error) {
	probe := ctx
	_, stdio := c.tr.(*stdioTransport)
	if stdio {
		// Old subprocesses may silently ignore requests before initialize.
		var cancel context.CancelFunc
		probe, cancel = context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
	}
	result, err := c.call(probe, methodDiscover, nil)
	if err != nil {
		if ctx.Err() != nil {
			return false, ctx.Err()
		}
		if stdio && errors.Is(err, errConnClosed) {
			return false, errProbeClosed
		}
		var rpc *rpcError
		if errors.As(err, &rpc) {
			if rpc.modern() {
				return false, err
			}
			return false, nil
		}
		// Some initialization-based servers reject server/discover as an unknown method.
		if errors.Is(err, errHTTPMethodNotFound) || legacyHTTPStatus(err) || (stdio && errors.Is(err, context.DeadlineExceeded)) {
			return false, nil
		}
		return false, err
	}
	var response struct {
		Versions     []string                   `json:"supportedVersions"`
		ResultType   json.RawMessage            `json:"resultType"`
		Capabilities map[string]json.RawMessage `json:"capabilities"`
	}
	if err := json.Unmarshal(result, &response); err != nil {
		return false, fmt.Errorf("invalid discovery result: %w", err)
	}
	if err := checkResultType(response.ResultType); err != nil {
		return false, err
	}
	// Some legacy servers answer every unknown method with null or {}.
	if response.Versions == nil && response.ResultType == nil {
		return false, nil
	}
	if !slices.Contains(response.Versions, perRequestVersion) {
		return false, fmt.Errorf("no supported MCP version in common (client requests %s)", perRequestVersion)
	}
	_, tools := response.Capabilities["tools"]
	c.noTools = !tools
	c.resources = advertisesResources(response.Capabilities)
	return true, nil
}

func checkResultType(raw json.RawMessage) error {
	if raw == nil {
		return nil
	}
	switch jsonString(raw) {
	case "complete":
		return nil
	case "input_required":
		// We advertise no sampling, elicitation or roots capability. Do not
		// resubmit an operation or expose its opaque requestState.
		return errors.New("mcp: input_required: operation incomplete; server requires additional input")
	default:
		return errors.New("mcp: invalid or unsupported resultType")
	}
}

func (c *conn) cancelStdio(id int64, method string) {
	if _, ok := c.tr.(*stdioTransport); !ok || method == "initialize" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 250*time.Millisecond)
	defer cancel()
	if err := c.notify(ctx, "notifications/cancelled", map[string]any{"requestId": id}); err != nil && c.log != nil {
		c.log.Debug("mcp cancellation failed", "server", c.name, "error", err)
	}
}

func reservedMCPHeader(name string) bool {
	name = strings.ToLower(name)
	return name == "mcp-protocol-version" || name == "mcp-method" || name == "mcp-name" || name == "mcp-session-id" || strings.HasPrefix(name, "mcp-param-")
}
