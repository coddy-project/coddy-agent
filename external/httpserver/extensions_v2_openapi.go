//go:build http

package httpserver

import "strings"

func mergeExtensionV2OpenAPI(paths map[string]interface{}, str map[string]any, response func(string, any) map[string]any, errResponse map[string]any, params []any) {
	object := func(props map[string]any) map[string]any {
		return map[string]any{"type": "object", "properties": props}
	}
	paths["/coddy/modes"] = map[string]any{"get": map[string]any{
		"operationId": "listExtensionModes", "summary": "List built-in and enabled extension session modes",
		"responses": map[string]any{"200": response("Session modes", object(map[string]any{"items": map[string]any{"type": "array", "items": object(map[string]any{"id": str, "base": str, "label": map[string]any{"type": "object", "additionalProperties": str}, "description": str, "color": str, "source": str})}}))},
	}}
	paths["/coddy/extensions-events"] = map[string]any{"get": map[string]any{
		"operationId": "streamExtensionBackendEvents", "summary": "Stream extension and file-edit events",
		"description": "Server-Sent Events with event extension_backend_event and a JSON {type, session_id, data} payload. The stream sends comment keepalives.",
		"responses":   map[string]any{"200": map[string]any{"description": "Extension event stream", "content": map[string]any{"text/event-stream": map[string]any{"schema": str}}}},
	}}
	paths["/coddy/extensions/{id}/methods/call"] = map[string]any{"post": map[string]any{
		"operationId": "callExtensionMethod", "summary": "Call a published API 4 WASM method", "parameters": params,
		"description": "Requires the exact enabled digest and a method listed in contributes.api_methods. The backend receives api.call with method and positional args. Maximum request size 1 MiB.",
		"requestBody": map[string]any{"required": true, "content": map[string]any{"application/json": map[string]any{"schema": map[string]any{
			"type": "object", "required": []string{"sha256", "method", "args"}, "properties": map[string]any{"sha256": str, "method": str, "args": map[string]any{"type": "array", "items": map[string]any{}}},
		}}}},
		"responses": map[string]any{"200": response("Guest JSON result", object(map[string]any{"result": map[string]any{}})), "400": errResponse, "403": errResponse, "409": errResponse, "413": errResponse, "415": errResponse, "502": errResponse},
	}}
	operations := map[string]any{}
	for _, method := range []string{"get", "post", "put", "patch", "delete"} {
		operations[method] = map[string]any{
			"operationId": "callExtensionBackend" + strings.ToUpper(method), "summary": "Call the extension WASM backend HTTP adapter", "parameters": append(append([]any{}, params...), map[string]any{"name": "path", "in": "path", "required": true, "schema": str}, map[string]any{"name": "sha256", "in": "query", "required": true, "schema": str}),
			"description": "Machine API of the exact enabled backend digest. API 2 request bodies are inline base64 up to 2 MiB. API 3 accepts up to 128 MiB and larger bodies cross to the guest through body_handle with body_size; small bodies use base64. Backend answers may use base64, JSON or, on API 3, body_handle. Responses are forced to attachment disposition with nosniff and a sandboxing CSP, so backend HTML or SVG cannot become active Coddy-origin content; programmatic clients can still read the body.",
			"responses":   map[string]any{"200": map[string]any{"description": "Backend-defined bytes or JSON"}, "204": map[string]any{"description": "No content"}, "409": errResponse, "413": errResponse, "502": errResponse},
		}
	}
	paths["/coddy/extensions/{id}/api/{path}"] = operations
	actionRequest := map[string]any{"required": true, "content": map[string]any{"application/json": map[string]any{"schema": map[string]any{"type": "object", "additionalProperties": true}}}}
	actionResponses := map[string]any{"200": response("Extension action result", object(map[string]any{})), "400": errResponse, "403": errResponse, "404": errResponse, "409": errResponse}
	for _, route := range []struct {
		path, id, summary string
	}{
		{"/coddy/extensions/{id}/tools/call", "callExtensionTool", "Call an allowed tool with JSON arguments through the ordinary permission and output boundaries"},
		{"/coddy/extensions/{id}/questions/ask", "askExtensionQuestion", "Publish a question and wait for its answers or timeout"},
		{"/coddy/extensions/{id}/questions/answer", "answerExtensionQuestion", "Answer a question owned by this extension"},
		{"/coddy/sessions/{id}/messages/append", "appendExtensionSessionMessage", "Append a user or assistant message without rewriting history"},
	} {
		paths[route.path] = map[string]any{"post": map[string]any{"operationId": route.id, "summary": route.summary, "parameters": params, "requestBody": actionRequest, "responses": actionResponses}}
	}
}
