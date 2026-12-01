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
	operations := map[string]any{}
	for _, method := range []string{"get", "post", "put", "patch", "delete"} {
		operations[method] = map[string]any{
			"operationId": "callExtensionBackend" + strings.ToUpper(method), "summary": "Call the extension WASM backend HTTP adapter", "parameters": append(append([]any{}, params...), map[string]any{"name": "path", "in": "path", "required": true, "schema": str}, map[string]any{"name": "sha256", "in": "query", "required": true, "schema": str}),
			"responses": map[string]any{"200": map[string]any{"description": "Backend-defined bytes or JSON"}, "204": map[string]any{"description": "No content"}, "409": errResponse, "502": errResponse},
		}
	}
	paths["/coddy/extensions/{id}/api/{path}"] = operations
}
