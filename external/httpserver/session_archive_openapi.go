//go:build http

package httpserver

func mergeSessionArchiveOpenAPI(doc map[string]interface{}) {
	paths := doc["paths"].(map[string]interface{})
	str := map[string]interface{}{"type": "string"}
	info := map[string]interface{}{"type": "object", "required": []string{"id", "title", "cwd", "model", "createdAt", "updatedAt", "files", "bytes"}, "properties": map[string]interface{}{
		"id": str, "title": str, "cwd": str, "model": str, "createdAt": str, "updatedAt": str,
		"tags":  map[string]interface{}{"type": "array", "items": str, "description": "Root conversation tags; omitted when empty."},
		"files": map[string]interface{}{"type": "integer"}, "bytes": map[string]interface{}{"type": "integer", "format": "int64"},
		"excluded": map[string]interface{}{"type": "array", "items": str}, "dependencies": map[string]interface{}{"type": "array", "items": str}, "modelAvailable": map[string]interface{}{"type": "boolean"},
	}}
	jsonResponse := func(description string) map[string]interface{} {
		return map[string]interface{}{"description": description, "content": map[string]interface{}{"application/json": map[string]interface{}{"schema": info}}}
	}
	preview := map[string]interface{}{"name": "preview", "in": "query", "schema": map[string]interface{}{"type": "string", "enum": []string{"1"}}, "description": "Set to 1 to preview without creating an archive or session."}
	paths["/coddy/sessions/{id}/export"] = map[string]interface{}{"get": map[string]interface{}{
		"operationId": "exportSessionArchive", "summary": "Export a portable session archive", "parameters": []interface{}{map[string]interface{}{"name": "id", "in": "path", "required": true, "schema": str}, preview},
		"responses": map[string]interface{}{"200": map[string]interface{}{"description": "Preview JSON or ZIP download", "content": map[string]interface{}{"application/json": map[string]interface{}{"schema": info}, "application/zip": map[string]interface{}{"schema": map[string]interface{}{"type": "string", "format": "binary"}}}}, "404": map[string]interface{}{"description": "Session not found"}, "409": map[string]interface{}{"description": "Session is busy"}, "500": map[string]interface{}{"description": "Archive creation failed"}},
	}}
	params := []interface{}{preview}
	for _, p := range []struct{ name, desc string }{{"cwd", "Absolute existing destination folder; defaults to server cwd."}, {"projectId", "Local saved project ID for the destination folder, including legacy projects."}, {"model", "Enabled chat model selector on the destination."}} {
		params = append(params, map[string]interface{}{"name": p.name, "in": "query", "schema": str, "description": p.desc})
	}
	paths["/coddy/sessions/import"] = map[string]interface{}{"post": map[string]interface{}{
		"operationId": "importSessionArchive", "summary": "Preview or import a portable session archive", "parameters": params,
		"requestBody": map[string]interface{}{"required": true, "content": map[string]interface{}{"application/zip": map[string]interface{}{"schema": map[string]interface{}{"type": "string", "format": "binary"}}}},
		"responses":   map[string]interface{}{"200": jsonResponse("Preview without creating a session"), "201": jsonResponse("Created session with a new ID"), "400": map[string]interface{}{"description": "Invalid archive or destination"}, "413": map[string]interface{}{"description": "Archive exceeds limits"}, "415": map[string]interface{}{"description": "Expected application/zip"}, "422": map[string]interface{}{"description": "Destination model must be selected"}, "500": map[string]interface{}{"description": "Import failed"}},
	}}
	for _, entry := range []struct{ path, method string }{{"/coddy/sessions/{id}/export", "get"}, {"/coddy/sessions/import", "post"}} {
		operation := paths[entry.path].(map[string]interface{})[entry.method].(map[string]interface{})
		operation["description"] = "Unknown or repeated query parameters are rejected. Responses are not cached. Requires the server's normal authentication."
		if entry.method == "get" {
			operation["description"] = "ZIP downloads use the session ID as the filename. " + operation["description"].(string)
		}
		responses := operation["responses"].(map[string]interface{})
		responses["400"] = map[string]interface{}{"description": "Invalid query, metadata, archive or destination"}
		responses["401"] = map[string]interface{}{"description": "Authentication required"}
		responses["413"] = map[string]interface{}{"description": "Archive exceeds limits"}
		responses["507"] = map[string]interface{}{"description": "Insufficient disk space"}
	}
}
