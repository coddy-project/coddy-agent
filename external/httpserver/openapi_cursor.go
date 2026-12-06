//go:build http

package httpserver

func mergeCursorAuthOpenAPI(doc map[string]interface{}) {
	paths := doc["paths"].(map[string]interface{})
	schemas := doc["components"].(map[string]interface{})["schemas"].(map[string]interface{})
	status := func(required []string, properties map[string]interface{}) map[string]interface{} {
		properties["ok"] = map[string]string{"type": "boolean"}
		properties["connected"] = map[string]string{"type": "boolean"}
		return map[string]interface{}{"type": "object", "required": append([]string{"ok", "connected"}, required...), "properties": properties}
	}
	text := map[string]string{"type": "string"}
	schemas["CursorAuthStatus"] = status([]string{"authenticated", "source"}, map[string]interface{}{
		"authenticated": map[string]interface{}{"type": "boolean", "description": "Same value as connected."},
		"source":        map[string]interface{}{"type": "string", "enum": []string{"cli", "none"}},
	})
	schemas["CursorLoginStart"] = status([]string{"login_id", "verification_url", "status"}, map[string]interface{}{
		"login_id":         text,
		"verification_url": map[string]string{"type": "string", "format": "uri"},
		"status":           map[string]interface{}{"type": "string", "enum": []string{"pending"}},
	})
	schemas["CursorLoginStatus"] = status([]string{"status"}, map[string]interface{}{
		"status": map[string]interface{}{"type": "string", "enum": []string{"pending", "completed", "failed"}},
		"error":  text,
	})
	proxy := map[string]string{"type": "string", "description": "Omitted uses the saved row. Empty or inherit follows the process proxy; none connects directly. Cursor CLI accepts HTTP(S) proxy URLs."}
	name := []interface{}{codexProviderNameParameter()}
	route := []interface{}{codexProviderNameParameter(), map[string]interface{}{"name": "proxy", "in": "query", "schema": proxy}}
	login := []interface{}{codexProviderNameParameter(), map[string]interface{}{"name": "loginID", "in": "path", "required": true, "schema": text}}
	op := func(id, summary, description, schema string, parameters []interface{}, errs ...string) map[string]interface{} {
		responses := map[string]interface{}{"200": jsonSchemaResponse(summary+".", "#/components/schemas/"+schema), "400": errorResponseRef(), "500": errorResponseRef()}
		for _, code := range errs {
			responses[code] = errorResponseRef()
		}
		return map[string]interface{}{"summary": summary, "description": description, "operationId": id, "parameters": parameters, "responses": responses}
	}
	paths[cursorAuthPath] = map[string]interface{}{
		"get":    op("getProviderCursorAuth", "Get Cursor CLI sign-in status", "Accepts a valid unsaved row name. Runs agent status --format json and returns only the authentication boolean and its source. Does not expose account details or credentials.", "CursorAuthStatus", route, "502"),
		"delete": op("deleteProviderCursorAuth", "Sign out of Cursor CLI", "Cancels a pending login, waits for the process to exit and runs agent logout. Other rows and terminal sessions using the same native CLI profile are also signed out. Environment-based keys are not removed.", "CursorAuthStatus", route, "502", "503"),
	}
	start := op("startProviderCursorLogin", "Start a Cursor CLI link sign-in", "Starts agent login without opening the server's browser. Open verification_url to authorize; there is no user code or callback to paste. The CLI owns credential storage. A new start cancels the previous Cursor attempt. Valid unsaved row names are accepted.", "CursorLoginStart", name, "415", "502", "503", "504")
	start["requestBody"] = map[string]interface{}{"required": false, "content": map[string]interface{}{"application/json": map[string]interface{}{"schema": map[string]interface{}{"type": "object", "properties": map[string]interface{}{"proxy": proxy}}}}}
	paths[cursorAuthPath+"/device"] = map[string]interface{}{"post": start}
	paths[cursorAuthPath+"/device/{loginID}"] = map[string]interface{}{
		"get":    op("getProviderCursorLogin", "Poll Cursor CLI sign-in", "Returns pending, completed or failed. The attempt must belong to this provider name.", "CursorLoginStatus", login, "404"),
		"delete": op("cancelProviderCursorLogin", "Cancel a pending Cursor CLI sign-in", "Stops the pending CLI process and returns failed with a cancellation message. A completed attempt is not signed out by this route.", "CursorLoginStatus", login, "404"),
	}
}
