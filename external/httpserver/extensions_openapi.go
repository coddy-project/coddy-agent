//go:build http

package httpserver

func mergeExtensionsOpenAPI(doc map[string]interface{}) {
	paths := doc["paths"].(map[string]interface{})
	str := map[string]any{"type": "string"}
	boolean := map[string]any{"type": "boolean"}
	object := func(props map[string]any) map[string]any {
		return map[string]any{"type": "object", "properties": props}
	}
	array := func(items any) map[string]any {
		return map[string]any{"type": "array", "items": items}
	}
	entry := object(map[string]any{"api": map[string]any{"type": "integer", "enum": []int{1, 2, 3, 4, 5}}, "id": str, "name": str, "version": str, "description": str, "permissions": array(str), "required_features": array(str), "engines": object(map[string]any{"coddy": str}), "sha256": str, "entry_sha256": str, "enabled": boolean, "ui": object(map[string]any{"entry": str, "styles": array(str), "compat_styles": array(str)}), "backend": object(map[string]any{"type": str, "entry": str, "abi": map[string]any{"type": "integer"}}), "views": map[string]any{"type": "object"}, "contributes": map[string]any{"type": "object"}})
	response := func(desc string, schema any) map[string]any {
		return map[string]any{"description": desc, "content": map[string]any{"application/json": map[string]any{"schema": schema}}}
	}
	errResponse := map[string]any{"description": "JSON error"}
	viewBody := func(schema any) any {
		return map[string]any{"required": true, "content": map[string]any{"application/json": map[string]any{"schema": schema}}}
	}
	anyObject := map[string]any{"type": "object"}
	integer := map[string]any{"type": "integer"}
	paths["/coddy/extensions/views"] = map[string]any{"post": map[string]any{"operationId": "refreshPortableViews", "summary": "Open, update or close a tab's portable views", "requestBody": viewBody(object(map[string]any{"session": str, "token": str, "width": integer, "height": integer, "browser": boolean, "close": boolean, "input": anyObject})), "responses": map[string]any{"200": response("View snapshots", object(map[string]any{"token": str, "frames": array(anyObject), "accepted": boolean})), "204": map[string]any{"description": "Closed"}, "400": errResponse, "404": errResponse, "409": errResponse, "503": errResponse}}}
	paths["/coddy/extensions/views/preferences"] = map[string]any{
		"get": map[string]any{"operationId": "listPortableViewPreferences", "responses": map[string]any{"200": response("Surface overrides", anyObject), "500": errResponse}},
		"put": map[string]any{"operationId": "setPortableViewPreference", "requestBody": viewBody(object(map[string]any{"id": str, "sha256": str, "contribution": str, "surface": str, "visible": map[string]any{"type": "boolean", "nullable": true}})), "responses": map[string]any{"204": map[string]any{"description": "Saved"}, "400": errResponse, "409": errResponse}},
	}
	pathBatch := object(map[string]any{"paths": array(str)})
	paths["/coddy/workspace/relativize"] = map[string]any{"post": map[string]any{
		"operationId": "workspaceRelativize", "summary": "Resolve existing paths inside the selected workspace",
		"parameters":  []any{map[string]any{"name": "path", "in": "query", "schema": str}, map[string]any{"name": "X-Coddy-Session-ID", "in": "header", "schema": str}},
		"requestBody": map[string]any{"required": true, "content": map[string]any{"application/json": map[string]any{"schema": pathBatch}}},
		"responses":   map[string]any{"200": response("Relative paths in request order", pathBatch), "400": errResponse}}}
	params := []any{map[string]any{"name": "id", "in": "path", "required": true, "schema": str}}
	mergeExtensionV2OpenAPI(paths, str, response, errResponse, params)
	paths["/coddy/extensions/{id}/editor"] = map[string]any{"post": map[string]any{
		"operationId": "extensionEditor", "summary": "Poll or answer one private editor call", "parameters": params,
		"description": "The JSON request must fit in 2 MiB. The decoded result.output must fit in 1 MiB of UTF-8. Exceeding either limit returns HTTP 400.",
		"requestBody": map[string]any{"required": true, "content": map[string]any{"application/json": map[string]any{"schema": object(map[string]any{"key": str, "nonce": str, "result": object(map[string]any{"status": str, "output": str, "error": str, "version": str})})}}},
		"responses":   map[string]any{"200": response("Editor call", object(map[string]any{"nonce": str, "call": object(map[string]any{"workspace": str, "session_id": str, "tool_call_id": str, "tool": str, "arguments": map[string]any{}, "deadline": map[string]any{"type": "integer"}, "preview": object(map[string]any{"path": str, "before": str, "after": str, "version": str})})})), "204": map[string]any{"description": "Poll timeout or answer received"}, "400": errResponse, "404": errResponse, "409": errResponse, "410": errResponse}}}
	paths["/coddy/extensions"] = map[string]any{
		"get":  map[string]any{"operationId": "listUIExtensions", "summary": "List operator-installed UI extensions", "responses": map[string]any{"200": response("Installed packages", object(map[string]any{"items": map[string]any{"type": "array", "items": entry}})), "500": errResponse}},
		"post": map[string]any{"operationId": "installUIExtension", "parameters": []any{map[string]any{"name": "expected_id", "in": "query", "schema": str, "description": "Require an API 5 views package with this exact ID"}}, "summary": "Install a ZIP as a disabled UI extension", "description": "Raw ZIP up to 32 MiB, at most 128 entries and 64 MiB expanded. Root manifest.json with api 1 to 5. API 5 adds portable views. API 4 adds submission context, synchronous hooks and delegated tools. API 1 requires ui.entry naming one bundled ES module; API 2 also accepts manifest-only packages and a wazero backend with a .wasm entry and static contributions. API 3 adds to the backend a network policy, secrets that stay out of the module, bodies by handle and messenger channels. Optional permissions name scopes of a closed vocabulary and ui.compat_styles names CSS files of the archive applied on legacy engines. Existing ids are refused; installation runs no JavaScript.", "requestBody": map[string]any{"required": true, "content": map[string]any{"application/zip": map[string]any{"schema": map[string]any{"type": "string", "format": "binary"}}}}, "responses": map[string]any{"201": response("Installed and disabled", entry), "400": errResponse, "409": errResponse, "413": errResponse, "500": errResponse}},
	}
	paths["/coddy/extensions/{id}"] = map[string]any{
		"put":    map[string]any{"operationId": "setUIExtensionEnabled", "summary": "Enable or disable the exact installed digest", "parameters": params, "description": "Enabling requires accept_risk:true. UI code runs in the application origin. Reload every affected browser to revoke previously executed code.", "requestBody": map[string]any{"required": true, "content": map[string]any{"application/json": map[string]any{"schema": map[string]any{"type": "object", "required": []string{"sha256", "enabled"}, "additionalProperties": false, "properties": map[string]any{"sha256": str, "enabled": boolean, "accept_risk": boolean}}}}}, "responses": map[string]any{"200": response("Current state", entry), "400": errResponse, "404": errResponse, "409": errResponse, "500": errResponse}},
		"delete": map[string]any{"operationId": "removeUIExtension", "summary": "Remove an installed UI extension", "parameters": params, "responses": map[string]any{"204": map[string]any{"description": "Removed; reload browsers to revoke executed code"}, "400": errResponse, "404": errResponse, "500": errResponse}},
	}
	paths["/coddy/channels/{id}/{channel}/webhook"] = map[string]any{
		"post": map[string]any{"operationId": "callExtensionChannelWebhook", "summary": "Receive a verified public messenger webhook", "parameters": append(append([]any{}, params...), map[string]any{"name": "channel", "in": "path", "required": true, "schema": str}), "description": "API 3 messenger callback. HMAC-SHA256 or JWT-HS256 verification is performed by the host with the declared environment secret. The body is capped at 2 MiB and crosses as inline base64; the host call includes base64, body_handle and body_size fields.", "responses": map[string]any{"200": response("Webhook accepted", object(map[string]any{})), "400": errResponse, "401": errResponse, "404": errResponse, "413": errResponse, "500": errResponse, "502": errResponse, "503": errResponse}},
	}
	paths["/coddy/extensions/{id}/blobs/{token}"] = map[string]any{
		"get": map[string]any{"operationId": "readPublishedExtensionBlob", "summary": "Read a short-lived public blob capability", "parameters": append(append([]any{}, params...), map[string]any{"name": "token", "in": "path", "required": true, "schema": str}), "description": "Streams a file published with blob.publish as an attachment with a sandboxing CSP. The random token expires; no account credential is required because the capability itself authorizes the read.", "responses": map[string]any{"200": map[string]any{"description": "Blob bytes", "content": map[string]any{"application/octet-stream": map[string]any{"schema": map[string]any{"type": "string", "format": "binary"}}}}, "404": errResponse}},
	}
	paths["/coddy/extensions/{id}/assets/{file}"] = map[string]any{"get": map[string]any{"operationId": "readUIExtensionAsset", "summary": "Fetch an asset of an enabled, digest-matched extension", "parameters": append(append([]any{}, params...), map[string]any{"name": "file", "in": "path", "required": true, "schema": str}, map[string]any{"name": "sha256", "in": "query", "required": true, "schema": str}), "responses": map[string]any{"200": map[string]any{"description": "Asset bytes; attachment, no-store, sandbox CSP", "content": map[string]any{"application/octet-stream": map[string]any{"schema": map[string]any{"type": "string", "format": "binary"}}}}, "400": errResponse, "404": errResponse, "409": errResponse, "500": errResponse}}}
	request := object(map[string]any{
		"sha256": str, "url": map[string]any{"type": "string", "format": "uri", "maxLength": 8192},
		"method":  map[string]any{"type": "string", "default": "GET", "enum": []string{"GET", "HEAD", "POST", "PUT", "PATCH", "DELETE", "OPTIONS"}},
		"headers": map[string]any{"type": "object", "additionalProperties": str},
		"body":    map[string]any{"type": "string", "format": "byte", "description": "Base64 bytes, at most 4 MiB decoded"},
	})
	request["required"] = []string{"sha256", "url"}
	request["additionalProperties"] = false
	result := object(map[string]any{
		"status": map[string]any{"type": "integer", "minimum": 200, "maximum": 599}, "status_text": str,
		"headers": map[string]any{"type": "object", "additionalProperties": map[string]any{"type": "array", "items": str}},
		"body":    map[string]any{"type": "string", "format": "byte", "nullable": true, "description": "Base64 bytes, at most 8 MiB decoded; null for an empty body"},
	})
	paths["/coddy/extensions/{id}/fetch"] = map[string]any{"post": map[string]any{
		"operationId": "fetchForUIExtension", "summary": "Send an HTTP(S) request from this Coddy server for an approved UI extension", "parameters": params,
		"description": "Requires the exact enabled package digest and normal API authentication. Allows loopback and private targets. JSON envelope up to 6 MiB, decoded body up to 4 MiB, request headers up to 32 KiB; response up to 8 MiB and 64 KiB headers, timeout 30 seconds. No redirects, browser cookies, ambient API credentials or environment/provider proxies. Explicit target Authorization is allowed; cookie, routing, hop-by-hop, Origin/Referer and Sec-* headers are refused. Returns target statuses, headers and bytes inside JSON, never as an active same-origin document. Disable/removal on this server cancels admitted requests; effects already sent cannot be undone.",
		"requestBody": map[string]any{"required": true, "content": map[string]any{"application/json": map[string]any{"schema": request}}},
		"responses":   map[string]any{"200": response("Target response, including target HTTP errors and unfollowed redirects", result), "400": errResponse, "401": errResponse, "403": errResponse, "409": errResponse, "413": errResponse, "415": errResponse, "502": errResponse, "504": errResponse},
	}}
	paths["/coddy/extensions/{id}/events"] = map[string]any{"post": map[string]any{
		"operationId": "publishUIExtensionEvent", "summary": "Publish one host event for an approved UI extension", "parameters": params,
		"description": "Requires the exact enabled package digest. JSON `{sha256, type, data}` with a lowercase event type (`^[a-z][a-z0-9-]{0,63}$`) and one JSON value. Publishes `event: extension_event` on GET /coddy/events (`{object: coddy.extension_event, extension, type, data}`) for hook handlers and an IDE bridge to answer; the SDK also delivers it to the extension's own `ext.<id>.<type>` listeners. Body up to 64 KiB.",
		"requestBody": map[string]any{"required": true, "content": map[string]any{"application/json": map[string]any{"schema": map[string]any{"type": "object", "required": []any{"sha256", "type"}, "properties": map[string]any{"sha256": str, "type": str, "data": map[string]any{"description": "One JSON value delivered with the event"}}}}}},
		"responses":   map[string]any{"204": map[string]any{"description": "Event published"}, "400": errResponse, "401": errResponse, "403": errResponse, "409": errResponse},
	}}
	paths["/coddy/extensions/{id}/request"] = map[string]any{"post": map[string]any{
		"operationId": "requestForUIExtension", "summary": "Send one host request and wait for its answer", "parameters": params,
		"description": "Requires the exact enabled package digest. JSON `{sha256, type, data?, timeout_ms?}` - the same event shape as /events plus an optional wait between 1 and 60000 ms (default 30000). Publishes `event: extension_request` on GET /coddy/events (`{object: coddy.extension_request, extension, request_id, nonce, type, data}`) and waits for whoever handles it to answer through POST /coddy/extensions/{id}/requests/{requestId}. Returns `{request_id, answered: true, data}` when answered and `{request_id, answered: false}` at the timeout.",
		"requestBody": map[string]any{"required": true, "content": map[string]any{"application/json": map[string]any{"schema": map[string]any{"type": "object", "required": []any{"sha256", "type"}, "properties": map[string]any{"sha256": str, "type": str, "data": map[string]any{"description": "One JSON value carried with the request"}, "timeout_ms": map[string]any{"type": "integer", "description": "Wait for the answer, 1-60000 ms (default 30000)"}}}}}},
		"responses":   map[string]any{"200": response("The answer, or answered false at the timeout", map[string]any{"type": "object", "properties": map[string]any{"request_id": str, "answered": map[string]any{"type": "boolean"}, "data": map[string]any{"description": "The responder's JSON value when answered"}}}), "400": errResponse, "401": errResponse, "403": errResponse, "409": errResponse},
	}}
	paths["/coddy/extensions/{id}/config"] = map[string]any{"post": map[string]any{
		"operationId": "writeUIExtensionConfig", "summary": "Write one configuration path for an approved UI extension", "parameters": params,
		"description": "Requires the exact enabled package digest and the `config.write` manifest scope. JSON `{sha256, path, value}` writes one dot path of the configuration document - an object key, an array index, or `+` to append - through the same transaction a settings save runs under: a minimal write over the file as it is, comments preserved, the result installed. Another extension's `extension_values` are refused. Body up to 256 KiB.",
		"requestBody": map[string]any{"required": true, "content": map[string]any{"application/json": map[string]any{"schema": map[string]any{"type": "object", "required": []any{"sha256", "path"}, "properties": map[string]any{"sha256": str, "path": str, "value": map[string]any{"description": "One JSON value to write at the path (missing is null)"}}}}}},
		"responses":   map[string]any{"204": map[string]any{"description": "Written and reloaded"}, "400": errResponse, "401": errResponse, "403": errResponse, "409": errResponse, "503": errResponse},
	}}
	providerUpsertSchema := object(map[string]any{
		"sha256": str,
		"provider": object(map[string]any{
			"name": str, "type": str, "api_key": str, "api_base": str, "proxy": str,
			"timeout_ms": map[string]any{"type": "integer"}, "usage_limits_panel": boolean,
		}),
		"models": array(object(map[string]any{
			"model": str, "max_tokens": map[string]any{"type": "integer"},
			"multimodal": boolean, "stream": boolean,
		})),
	})
	providerUpsertSchema["required"] = []string{"sha256", "provider"}
	providerUpsertSchema["additionalProperties"] = false
	paths["/coddy/extensions/{id}/providers/upsert"] = map[string]any{"post": map[string]any{
		"operationId": "upsertUIExtensionProvider", "summary": "Create or update a provider and its models by name", "parameters": params,
		"description": "Requires the exact enabled package digest and the `config.write` manifest scope. The provider is matched by `name`, each model by `model`; numeric array indices are never accepted. Omitted fields survive, and provider plus models are installed in one configuration transaction.",
		"requestBody": map[string]any{"required": true, "content": map[string]any{"application/json": map[string]any{"schema": providerUpsertSchema}}},
		"responses":   map[string]any{"204": map[string]any{"description": "Written and reloaded"}, "400": errResponse, "401": errResponse, "403": errResponse, "409": errResponse, "503": errResponse},
	}}
	paths["/coddy/extensions/{id}/requests/{requestId}"] = map[string]any{"post": map[string]any{
		"operationId": "answerUIExtensionRequest", "summary": "Answer one published host request", "parameters": append(append([]any{}, params...), map[string]any{"name": "requestId", "in": "path", "required": true, "schema": str}),
		"description": "The answer channel of a hook handler or an IDE bridge. JSON `{nonce, data}` - the nonce comes with the published `extension_request` frame, so a caller that did not see the event cannot complete the request. One answer per request; a second is refused.",
		"requestBody": map[string]any{"required": true, "content": map[string]any{"application/json": map[string]any{"schema": map[string]any{"type": "object", "required": []any{"nonce"}, "properties": map[string]any{"nonce": str, "data": map[string]any{"description": "One JSON value returned to the requester"}}}}}},
		"responses":   map[string]any{"204": map[string]any{"description": "Answer delivered"}, "400": errResponse, "401": errResponse, "403": errResponse, "404": errResponse, "409": errResponse},
	}}
}
