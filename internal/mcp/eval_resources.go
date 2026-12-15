package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
)

const (
	ResourceRead = "resources/read"
	ResourceList = "resources/list"
)

// ResourceLink keeps a tool's links usable without parsing its display text.
type ResourceLink struct {
	URI  string `json:"uri"`
	Name string `json:"name,omitempty"`
}

func advertisesResources(capabilities map[string]json.RawMessage) bool {
	raw := capabilities["resources"]
	return len(raw) > 0 && raw[0] == '{'
}

// HasResourceMethod excludes collisions with tools sharing the same policy name.
func (c *Client) HasResourceMethod(method string) bool {
	return c.conn.resources && (method == ResourceList || method == ResourceRead) && !slices.ContainsFunc(c.Tools(), func(t ToolInfo) bool { return t.Name == method })
}

// EvalResource sends only the resource parameters, never a caller-supplied
// RPC envelope or _meta. The URI is opaque to Coddy, even for file and HTTP.
func (c *Client) EvalResource(ctx context.Context, method, argsJSON string) (string, error) {
	if c.closed.Load() || !c.HasResourceMethod(method) {
		return "", fmt.Errorf("mcp %s: resources unavailable", c.name)
	}
	var args struct {
		URI    string  `json:"uri"`
		Cursor *string `json:"cursor"`
	}
	if err := json.Unmarshal([]byte(argsJSON), &args); err != nil {
		return "", fmt.Errorf("invalid resource arguments: %w", err)
	}
	params := map[string]any{}
	switch method {
	case ResourceRead:
		if strings.TrimSpace(args.URI) == "" {
			return "", errors.New("resources/read requires a non-empty uri")
		}
		params["uri"] = args.URI
	case ResourceList:
		if args.Cursor != nil {
			params["cursor"] = *args.Cursor
		}
	}
	raw, err := c.conn.call(ctx, method, params)
	if err != nil {
		return "", err
	}
	return decodeEvalResource(method, raw)
}

func decodeEvalResource(method string, raw json.RawMessage) (string, error) {
	if len(raw) > evalMaxToolResultBytes {
		return "", fmt.Errorf("mcp: %s: a %d-byte result is over the %d MiB eval limit", method, len(raw), evalMaxToolResultBytes>>20)
	}
	var result struct {
		ResultType json.RawMessage `json:"resultType"`
		Resources  json.RawMessage `json:"resources"`
		NextCursor *string         `json:"nextCursor"`
		Contents   []struct {
			Text *string `json:"text"`
			Blob *string `json:"blob"`
		} `json:"contents"`
	}
	if err := json.Unmarshal(raw, &result); err != nil {
		return "", fmt.Errorf("mcp: invalid %s result: %w", method, err)
	}
	if err := checkResultType(result.ResultType); err != nil {
		return "", err
	}
	if method == ResourceList {
		if len(result.Resources) == 0 || result.Resources[0] != '[' {
			return "", errors.New("mcp: resources/list response lacks a resources array")
		}
		page, err := json.Marshal(struct {
			Resources  json.RawMessage `json:"resources"`
			NextCursor *string         `json:"nextCursor,omitempty"`
		}{result.Resources, result.NextCursor})
		return string(page), err
	}
	if result.Contents == nil {
		return "", errors.New("mcp: resources/read response lacks a contents array")
	}
	values := make([]json.RawMessage, 0, len(result.Contents))
	for _, item := range result.Contents {
		if item.Blob != nil && *item.Blob != "" {
			return "", errors.New("mcp: binary resources are unavailable in scripts")
		}
		if item.Text == nil {
			return "", errors.New("mcp: resource lacks text")
		}
		if len(result.Contents) == 1 {
			return *item.Text, nil
		}
		value := json.RawMessage(*item.Text)
		if !json.Valid(value) {
			var err error
			value, err = json.Marshal(*item.Text)
			if err != nil {
				return "", err
			}
		}
		values = append(values, value)
	}
	encoded, err := json.Marshal(values)
	return string(encoded), err
}
