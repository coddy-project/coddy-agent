//go:build http

package httpserver

func mergeProjectArchiveOpenAPI(doc map[string]interface{}) {
	paths := doc["paths"].(map[string]interface{})
	str := map[string]interface{}{"type": "string"}
	integer := map[string]interface{}{"type": "integer", "format": "int64", "minimum": 0}
	strings := map[string]interface{}{"type": "array", "items": str}
	root := map[string]interface{}{
		"type":     "object",
		"required": []string{"name", "path", "access"},
		"properties": map[string]interface{}{
			"name":   str,
			"path":   str,
			"access": str,
		},
	}
	info := map[string]interface{}{
		"type":     "object",
		"required": []string{"kind", "name", "cwd", "roots", "files", "bytes", "chats", "archived", "requiredBytes"},
		"properties": map[string]interface{}{
			"kind":          map[string]interface{}{"type": "string", "enum": []string{"project", "source", "session"}},
			"id":            str,
			"name":          str,
			"cwd":           str,
			"roots":         map[string]interface{}{"type": "array", "items": root},
			"files":         integer,
			"bytes":         integer,
			"chats":         integer,
			"archived":      integer,
			"requiredBytes": integer,
			"excluded":      strings,
			"sensitive":     strings,
			"warnings":      strings,
			"blocked":       strings,
			"models":        strings,
			"conflict":      map[string]interface{}{"type": "boolean"},
			"sessionIds":    strings,
			"review":        str,
			"group":         map[string]string{"$ref": "#/components/schemas/CoddyWorkspaceGroup"},
		},
	}
	jsonBody := func(description string) map[string]interface{} {
		return map[string]interface{}{
			"description": description,
			"content": map[string]interface{}{
				"application/json": map[string]interface{}{"schema": info},
			},
		}
	}
	err := errorResponseRef()
	plaintext := func(description string) map[string]interface{} {
		return map[string]interface{}{"description": description, "content": map[string]interface{}{"text/plain": map[string]interface{}{"schema": str}}}
	}
	binary := map[string]interface{}{"schema": map[string]interface{}{"type": "string", "format": "binary"}}
	query := func(name, description string) map[string]interface{} {
		return map[string]interface{}{
			"name":        name,
			"in":          "query",
			"required":    false,
			"description": description,
			"schema":      str,
		}
	}
	flag := func(name, description string) map[string]interface{} {
		p := query(name, description)
		p["schema"] = map[string]interface{}{"type": "string", "enum": []string{"1"}}
		return p
	}
	exportParams := []interface{}{
		map[string]interface{}{"name": "id", "in": "path", "required": true, "schema": str, "description": "Saved stable project identity."},
		flag("preview", "Return the portable archive inventory without writing it."),
		query("path", "Optional exact primary-folder hint for a legacy project record."),
		flag("source", "Export only editable project sources; omit Coddy metadata and chats."),
		flag("dotfiles", "Include ordinary dotfiles in a source export. Full project exports always include them."),
		query("review", "Review token returned by the matching export preview; required for a download."),
	}
	exportResponses := map[string]interface{}{
		"200": map[string]interface{}{
			"description": "Archive preview as JSON, or a full ZIP download when preview is absent. Range requests are not supported.",
			"content": map[string]interface{}{
				"application/json": map[string]interface{}{"schema": info},
				"application/zip":  binary,
			},
		},
		"400": err,
		"401": plaintext("Unauthorized"),
		"403": plaintext("Origin refused"),
		"404": err,
		"409": err,
		"413": err,
		"507": err,
		"500": err,
	}
	paths["/coddy/projects/{id}/export"] = map[string]interface{}{
		"get": map[string]interface{}{
			"operationId": "coddyProjectArchiveExport",
			"summary":     "Preview or download a portable project archive",
			"parameters":  exportParams,
			"responses":   exportResponses,
		},
	}
	importParams := []interface{}{
		flag("preview", "Inspect the archive without creating a project or sessions."),
		query("name", "Replacement project name for the import."),
		query("model", "Replacement model for restored chats."),
	}
	paths["/coddy/projects/import"] = map[string]interface{}{
		"post": map[string]interface{}{
			"operationId": "coddyProjectArchiveImport",
			"summary":     "Preview or restore a portable project archive",
			"parameters":  importParams,
			"requestBody": map[string]interface{}{
				"required": true,
				"content": map[string]interface{}{
					"application/zip": binary,
				},
			},
			"responses": map[string]interface{}{
				"200": jsonBody("Archive preview; no project or sessions were created"),
				"201": jsonBody("Restored project with fresh project and session identities"),
				"400": err,
				"401": plaintext("Unauthorized"),
				"403": plaintext("Origin refused"),
				"404": err,
				"409": err,
				"413": err,
				"415": err,
				"422": err,
				"507": err,
				"500": err,
			},
		},
	}
}
