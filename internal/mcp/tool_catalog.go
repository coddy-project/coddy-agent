package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
)

// The connection's list and the schema used to mirror arguments must describe
// the same snapshot. A Settings probe reads a fresh list without changing it.
func (c *conn) listTools(ctx context.Context) error {
	tools, schemas, err := c.readToolCatalog(ctx)
	if err != nil {
		return err
	}
	c.tools, c.schemas = tools, schemas
	return nil
}

func (c *conn) fetchTools(ctx context.Context) ([]ToolInfo, error) {
	tools, _, err := c.readToolCatalog(ctx)
	return tools, err
}

type toolPage struct {
	ResultType json.RawMessage `json:"resultType"`
	Tools      []struct {
		Name         string `json:"name"`
		Description  string `json:"description"`
		InputSchema  any    `json:"inputSchema"`
		OutputSchema any    `json:"outputSchema"`
	} `json:"tools"`
	NextCursor *string `json:"nextCursor"`
}

func (c *conn) readToolCatalog(ctx context.Context) ([]ToolInfo, map[string]*toolSchema, error) {
	if c.noTools {
		return nil, nil, nil
	}
	_, httpTransport := c.tr.(*streamableHTTPTransport)
	modernHTTP := httpTransport && c.protocol == perRequestVersion
	var tools []ToolInfo
	schemas := make(map[string]*toolSchema)
	seen := make(map[string]bool)
	var params map[string]any
	// Bound the aggregate wire size as well as a server producing endless
	// distinct cursors. The empty string is a cursor, not the end of the list.
	remaining := transportMaxMessage
	for len(seen) < 1024 {
		result, err := c.call(ctx, "tools/list", params)
		if err != nil {
			return nil, nil, err
		}
		remaining -= len(result)
		if remaining < 0 {
			return nil, nil, errors.New("mcp: tool catalog exceeds message limit")
		}
		var page toolPage
		if err := json.Unmarshal(result, &page); err != nil {
			return nil, nil, fmt.Errorf("parse tools/list: %w", err)
		}
		if err := checkResultType(page.ResultType); err != nil {
			return nil, nil, err
		}
		if page.Tools == nil {
			return nil, nil, errors.New("mcp: tools/list response lacks a tools array")
		}
		for _, tool := range page.Tools {
			if err := ctx.Err(); err != nil {
				return nil, nil, err
			}
			schema, err := validateToolSchema(tool.InputSchema, tool.OutputSchema, modernHTTP)
			if err != nil || tool.Name == "" {
				if c.log != nil {
					// Validator errors may quote untrusted schema contents or reference URLs.
					reason := "invalid x-mcp-header"
					switch {
					case tool.Name == "":
						reason = "missing tool name"
					case errors.Is(err, errInputSchema):
						reason = errInputSchema.Error()
					case errors.Is(err, errOutputSchema):
						reason = errOutputSchema.Error()
					}
					c.log.Warn("mcp skipped invalid tool definition", "server", c.name, "tool", tool.Name, "reason", reason)
				}
				continue
			}
			if _, exists := schemas[tool.Name]; exists {
				return nil, nil, fmt.Errorf("mcp: duplicate tool %q", tool.Name)
			}
			schemas[tool.Name] = schema
			tools = append(tools, ToolInfo{Name: tool.Name, Description: tool.Description, InputSchema: tool.InputSchema})
		}
		if page.NextCursor == nil {
			return tools, schemas, nil
		}
		cursor := *page.NextCursor
		if seen[cursor] {
			return nil, nil, errors.New("mcp: repeated tools/list cursor")
		}
		seen[cursor] = true
		params = map[string]any{"cursor": cursor}
	}
	return nil, nil, errors.New("mcp: too many tools/list pages")
}

func modernHeaders(method string) http.Header {
	h := make(http.Header)
	h.Set("MCP-Protocol-Version", perRequestVersion)
	h.Set("Mcp-Method", method)
	return h
}

func (c *conn) requestHeaders(method string, params map[string]any) (http.Header, error) {
	h := modernHeaders(method)
	if method == ResourceRead {
		uri, _ := params["uri"].(string)
		h.Set("Mcp-Name", encodeMCPHeader(uri))
	}
	if method == "tools/call" {
		name, _ := params["name"].(string)
		h.Set("Mcp-Name", encodeMCPHeader(name))
		if schema := c.schemas[name]; schema != nil && len(schema.headers) != 0 {
			args, _ := params["arguments"].(json.RawMessage)
			values, err := schema.paramHeaders(args)
			if err != nil {
				return nil, fmt.Errorf("mcp: invalid header arguments for %s: %w", name, err)
			}
			for k, v := range values {
				h[k] = v
			}
		}
	}
	return h, nil
}
