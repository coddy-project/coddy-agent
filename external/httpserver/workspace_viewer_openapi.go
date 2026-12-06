//go:build http

package httpserver

func mergeWorkspaceViewerOpenAPI(doc map[string]interface{}) {
	paths := doc["paths"].(map[string]interface{})
	property := func(kind string) map[string]interface{} { return map[string]interface{}{"type": kind} }
	param := func(name, kind, description string) map[string]interface{} {
		return map[string]interface{}{"name": name, "in": "query", "schema": property(kind), "description": description}
	}
	id := map[string]interface{}{"name": "id", "in": "path", "required": true, "schema": property("string")}
	path := param("path_rel", "string", "Workspace-relative path. Empty selects the tree root; raw and text require a file. No absolute paths or traversal.")
	response := func(schema map[string]interface{}) map[string]interface{} {
		return map[string]interface{}{"description": "Workspace preview", "content": map[string]interface{}{"application/json": map[string]interface{}{"schema": schema}}}
	}
	object := func(props map[string]interface{}) map[string]interface{} {
		return map[string]interface{}{"type": "object", "properties": props}
	}
	entry := object(map[string]interface{}{"name": property("string"), "path_rel": property("string"), "kind": map[string]interface{}{"type": "string", "enum": []string{"file", "directory", "symlink", "special"}}, "size_bytes": property("integer"), "mod_time": map[string]interface{}{"type": "string", "format": "date-time"}})
	paths["/coddy/sessions/{id}/workspace/tree"] = map[string]interface{}{"get": map[string]interface{}{
		"operationId": "coddyWorkspaceTreeGet", "summary": "List one workspace directory",
		"description": "Folders first, then files, each group sorted by name; one level only. Symlinks and special files are listed without following them. Hidden names, node_modules and vendor are hidden unless include_hidden=1; this is a navigation filter, not access control.",
		"parameters":  []interface{}{id, path, param("limit", "integer", "Default 200; 1..1000."), param("cursor", "string", "next_cursor of the previous page, passed back as it is; an opaque position in the listing (folders first, then files, each by name)."), param("include_hidden", "string", "Set to 1 to list hidden entries.")},
		"responses":   map[string]interface{}{"200": response(object(map[string]interface{}{"entries": map[string]interface{}{"type": "array", "items": entry}, "next_cursor": property("string"), "has_more": property("boolean")})), "400": errorResponseRef(), "404": errorResponseRef(), "500": errorResponseRef()},
	}}
	raw := map[string]interface{}{
		"summary":     "Read a regular workspace file",
		"description": "os.Root confines access to the session workspace. Fixed extension-plus-byte allowlist permits inline raster images, audio, video, PDF and plain .txt. HTML, SVG and unknown formats always download as application/octet-stream. If supplied, access_token is the only credential checked for this route, including HEAD and Range. An empty, malformed or invalid capability returns 401 even if the caller otherwise has access. Omit it to use normal API authentication. It binds session, workspace, path and download mode for at most one hour. Responses set private,no-cache, a weak metadata ETag, nosniff, no-referrer and sandbox CSP.",
		"parameters":  []interface{}{id, path, param("download", "string", "1 forces an attachment; otherwise view mode."), param("access_token", "string", "Optional signed capability minted by media-token."), map[string]interface{}{"name": "Range", "in": "header", "schema": property("string")}, map[string]interface{}{"name": "If-None-Match", "in": "header", "schema": property("string")}},
		"responses":   map[string]interface{}{"200": map[string]interface{}{"description": "File bytes (no body for HEAD)", "content": map[string]interface{}{"application/octet-stream": map[string]interface{}{"schema": map[string]interface{}{"type": "string", "format": "binary"}}}}, "206": map[string]interface{}{"description": "Requested byte range with Content-Range and Accept-Ranges"}, "304": map[string]interface{}{"description": "Unchanged file"}, "400": errorResponseRef(), "401": errorResponseRef(), "404": errorResponseRef(), "416": map[string]interface{}{"description": "Unsatisfiable range"}, "500": errorResponseRef()},
	}
	get := make(map[string]interface{}, len(raw)+1)
	head := make(map[string]interface{}, len(raw)+1)
	for key, value := range raw {
		get[key] = value
		head[key] = value
	}
	get["operationId"] = "coddyWorkspaceRawGet"
	head["operationId"] = "coddyWorkspaceRawHead"
	paths["/coddy/sessions/{id}/workspace/raw"] = map[string]interface{}{"get": get, "head": head}
	textProps := map[string]interface{}{"path_rel": property("string"), "lines": map[string]interface{}{"type": "array", "items": property("string")}, "offset": property("integer"), "next_offset": property("integer"), "has_more": property("boolean"), "total_lines_known": property("boolean"), "mod_time": map[string]interface{}{"type": "string", "format": "date-time"}, "size_bytes": property("integer"), "etag": property("string"), "charset": property("string")}
	for name, kind := range map[string]string{"object": "string", "content": "string", "edit_etag": "string", "newline": "string", "bom": "boolean", "final_newline": "boolean", "line_count": "integer", "unchanged": "boolean"} {
		textProps[name] = property(kind)
	}
	paths["/coddy/sessions/{id}/workspace/text"] = map[string]interface{}{"get": map[string]interface{}{
		"operationId": "coddyWorkspaceTextGet", "summary": "Read a streaming UTF-8 line window",
		"description": "Detects a bounded encoding sample and decodes incrementally, including legacy encodings. No 512 KiB file cap. Lines have no terminators; offset is zero-based and the UI numbers lines from one. Each page and each line are bounded to 1 MiB. total_lines_known is true when EOF was reached. A changed expected ETag or a concurrent replacement returns 409.",
		"parameters":  []interface{}{id, path, param("whole", "string", "Set to 1 for a complete pinned editing snapshot, bounded to 4 MiB raw, 4 MiB decoded and 50000 lines. Newlines are canonical LF; newline is lf, crlf or cr."), param("offset", "integer", "Zero-based line offset, default 0; maximum 10000000."), param("max_lines", "integer", "Default 300; 1..1000."), param("etag", "string", "Expected file version from a previous page."), map[string]interface{}{"name": "If-None-Match", "in": "header", "schema": property("string")}},
		"responses":   map[string]interface{}{"200": response(object(textProps)), "304": map[string]interface{}{"description": "Unchanged file"}, "400": errorResponseRef(), "404": errorResponseRef(), "409": errorResponseRef(), "413": errorResponseRef(), "415": errorResponseRef(), "422": errorResponseRef(), "500": errorResponseRef()},
	}}
	paths["/coddy/sessions/{id}/workspace/text"].(map[string]interface{})["put"] = map[string]interface{}{
		"operationId": "coddyWorkspaceTextPut", "summary": "Save an existing workspace text file",
		"description": "Requires operator authentication. The strong edit_etag and newline, bom and final_newline identify the snapshot being edited. Content uses LF; encoding and original newline style are retained. The candidate must decode to the submitted text in the original charset with the original BOM, or 422 is returned before replacement. The body limit is 24 MiB plus 64 KiB; the raw and decoded limits remain 4 MiB each. Whole reads and saves reject symlinked parent components. A read-only target returns 403; malformed JSON and unpaired surrogate escapes in content return 400. An identical retry succeeds without rewriting even with a stale edit_etag. The target and parent are rechecked before atomic rename; an OS race remains between the checks and rename.",
		"parameters":  []interface{}{id}, "requestBody": map[string]interface{}{"required": true, "content": map[string]interface{}{"application/json": map[string]interface{}{"schema": map[string]interface{}{"type": "object", "required": []string{"path_rel", "content", "edit_etag", "newline", "bom", "final_newline"}, "properties": map[string]interface{}{"path_rel": property("string"), "content": property("string"), "edit_etag": property("string"), "newline": map[string]interface{}{"type": "string", "enum": []string{"lf", "crlf", "cr"}}, "bom": property("boolean"), "final_newline": property("boolean")}}}}},
		"responses": map[string]interface{}{"200": response(object(textProps)), "400": errorResponseRef(), "401": errorResponseRef(), "403": errorResponseRef(), "404": errorResponseRef(), "409": errorResponseRef(), "413": errorResponseRef(), "422": errorResponseRef(), "500": errorResponseRef()},
	}
	paths["/coddy/sessions/{id}/workspace/entry"] = map[string]interface{}{"post": map[string]interface{}{
		"operationId": "coddyWorkspaceEntryPost", "summary": "Create, rename or delete a workspace entry",
		"description": "Operator authentication required; media capabilities are refused. Create makes an empty file or directory; rename changes one sibling name without overwriting; delete accepts supported editable text or an empty directory only. File rename also requires supported editable text. Reserved names, names with surrounding whitespace or '..', and symlinks are refused. Rename uses an atomic no-replace primitive on Linux and macOS; other systems or filesystems without it return 501. Entry changes serialize with editor writes in this process. External changes can race the final source check and mutation.",
		"parameters":  []interface{}{id}, "requestBody": map[string]interface{}{"required": true, "content": map[string]interface{}{"application/json": map[string]interface{}{"schema": map[string]interface{}{"type": "object", "required": []string{"action", "kind", "path_rel"}, "properties": map[string]interface{}{"action": map[string]interface{}{"type": "string", "enum": []string{"create", "rename", "delete"}}, "kind": map[string]interface{}{"type": "string", "enum": []string{"file", "directory"}}, "path_rel": property("string"), "new_name": property("string")}}}}},
		"responses": map[string]interface{}{"200": response(object(map[string]interface{}{"ok": property("boolean"), "path_rel": property("string"), "kind": property("string")})), "400": errorResponseRef(), "401": errorResponseRef(), "403": errorResponseRef(), "404": errorResponseRef(), "409": errorResponseRef(), "413": errorResponseRef(), "422": errorResponseRef(), "500": errorResponseRef(), "501": errorResponseRef()},
	}}
	paths["/coddy/sessions/{id}/workspace/media-token"] = map[string]interface{}{"post": map[string]interface{}{
		"operationId": "coddyWorkspaceMediaTokenPost", "summary": "Mint a scoped native media or download URL token",
		"description": "Requires normal API authentication. Validates a regular file first. The signature key is domain-separated from the configured API credential (or password login hash), so matching replicas and restarts preserve URLs; an unauthenticated server uses a random per-process key. Rotating the credential invalidates outstanding tokens. Cache-Control: no-store.",
		"parameters":  []interface{}{id}, "requestBody": map[string]interface{}{"required": true, "content": map[string]interface{}{"application/json": map[string]interface{}{"schema": map[string]interface{}{"type": "object", "required": []string{"path_rel"}, "properties": map[string]interface{}{"path_rel": property("string"), "download": property("boolean")}}}}},
		"responses": map[string]interface{}{"200": response(object(map[string]interface{}{"token": property("string"), "expires_at": map[string]interface{}{"type": "string", "format": "date-time"}})), "400": errorResponseRef(), "401": errorResponseRef(), "404": errorResponseRef()},
	}}
	statEntry := object(map[string]interface{}{"path_rel": map[string]interface{}{"type": "string", "description": "The path as it was asked."}, "kind": map[string]interface{}{"type": "string", "enum": []string{"file", "directory", "symlink", "special"}}})
	paths["/coddy/sessions/{id}/workspace/stat"] = map[string]interface{}{"post": map[string]interface{}{
		"operationId": "coddyWorkspaceStatPost", "summary": "Tell which workspace-relative paths exist, and as what",
		"description": "The web UI asks it which of the paths an answer names are files of the session workspace, so only a file the Files window can open becomes a link. os.Root confines every lookup; a link is reported as a symlink and never followed. Each entry carries the path as it was asked. A path that is malformed, absolute, leaves the workspace or names nothing is left out of entries rather than failing the request; a path asked twice is reported once. At most 256 paths per request. Cache-Control: no-store.",
		"parameters":  []interface{}{id}, "requestBody": map[string]interface{}{"required": true, "content": map[string]interface{}{"application/json": map[string]interface{}{"schema": map[string]interface{}{"type": "object", "required": []string{"paths"}, "properties": map[string]interface{}{"paths": map[string]interface{}{"type": "array", "maxItems": workspaceStatMaxPaths, "items": property("string")}}}}}},
		"responses": map[string]interface{}{"200": response(object(map[string]interface{}{"object": map[string]interface{}{"type": "string", "enum": []string{"coddy.workspace_stat"}}, "entries": map[string]interface{}{"type": "array", "items": statEntry}})), "400": errorResponseRef(), "404": errorResponseRef()},
	}}
}
