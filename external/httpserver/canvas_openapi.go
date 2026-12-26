//go:build http

package httpserver

// mergeCanvasOpenAPI adds the canvas routes: the boards of a chat (.canvas
// files of its workspace), their frames, the browser's reports and the frames'
// own addresses.
func mergeCanvasOpenAPI(doc map[string]interface{}) {
	paths := doc["paths"].(map[string]interface{})
	prop := func(kind string) map[string]interface{} { return map[string]interface{}{"type": kind} }
	object := func(props map[string]interface{}, required ...string) map[string]interface{} {
		schema := map[string]interface{}{"type": "object", "properties": props}
		if len(required) > 0 {
			schema["required"] = required
		}
		return schema
	}
	id := map[string]interface{}{"name": "id", "in": "path", "required": true, "schema": prop("string"), "description": "Session id; a subagent's id acts on the canvas of the top session of its spawn tree."}
	frameParam := map[string]interface{}{"name": "frame", "in": "path", "required": true, "schema": prop("string"), "description": "The id of the frame's node in the file."}
	fileParam := func(required bool, description string) map[string]interface{} {
		return map[string]interface{}{"name": "file", "in": "query", "required": required, "schema": prop("string"), "description": description}
	}
	theFile := fileParam(true, "The .canvas file, relative to the session's workspace, outside dot-named folders.")
	jsonBody := func(schema map[string]interface{}) map[string]interface{} {
		return map[string]interface{}{"required": true, "content": map[string]interface{}{"application/json": map[string]interface{}{"schema": schema}}}
	}
	editBody := func(schema map[string]interface{}) map[string]interface{} {
		body := jsonBody(schema)
		body["description"] = "Request body limited to 1 MiB. A board written by the request is limited to 8 MiB."
		return body
	}
	ok := func(description string, schema map[string]interface{}) map[string]interface{} {
		return map[string]interface{}{"description": description, "content": map[string]interface{}{"application/json": map[string]interface{}{"schema": schema}}}
	}
	hidden := map[string]interface{}{"type": "string", "enum": []string{"collapsed", "zoom"}}
	report := object(map[string]interface{}{
		"stamp": prop("string"), "loaded": prop("boolean"), "closed": prop("boolean"), "hidden": hidden, "error": prop("string"), "title": prop("string"),
		"errors": prop("integer"), "warnings": prop("integer"), "at": map[string]interface{}{"type": "string", "format": "date-time"},
	})
	frame := object(map[string]interface{}{
		"id": prop("string"), "path": prop("string"), "root": prop("string"), "title": prop("string"),
		"device": map[string]interface{}{"type": "string", "enum": []string{"desktop", "tablet", "phone"}},
		"width":  prop("integer"), "height": prop("integer"), "x": prop("integer"), "y": prop("integer"),
		"rank": prop("integer"), "zIndex": prop("number"), "color": prop("string"),
		"added_by":   prop("string"),
		"gen":        map[string]interface{}{"type": "integer", "description": "The frame's generation; its address is signed for it, and a rotate moves it on."},
		"stamp":      map[string]interface{}{"type": "string", "description": "Digest of the names, sizes and modification times of the files under the frame's root; it moves when they change."},
		"held":       map[string]interface{}{"type": "boolean", "description": "The page waits for the person: the board came with the workspace and tools.canvas.project_trust does not let this page run yet. A held frame has no url and no expires_at."},
		"url":        map[string]interface{}{"type": "string", "description": "The frame's address relative to the API base: /coddy/canvas/<capability>/<page>. Valid while the file holds the frame at this generation, for 12 hours. Absent while the frame is held."},
		"expires_at": map[string]interface{}{"type": "string", "format": "date-time"},
		"report":     report,
	})
	item := object(map[string]interface{}{
		"id": prop("string"), "type": map[string]interface{}{"type": "string", "enum": []string{"text", "file", "link", "group"}},
		"x": prop("integer"), "y": prop("integer"), "width": prop("integer"), "height": prop("integer"),
		"color": map[string]interface{}{"type": "string", "description": "A preset \"1\" to \"6\" or a hex color, as JSON Canvas writes it."},
		"text":  prop("string"), "file": prop("string"), "url": prop("string"), "label": prop("string"),
		"note": map[string]interface{}{"type": "string", "description": "Why a file node naming a page is not a live frame."},
		"rank": prop("integer"), "zIndex": prop("number"), "collapsed": prop("boolean"), "background": prop("string"), "backgroundStyle": prop("string"),
		"sketch":          map[string]interface{}{"type": "boolean", "description": "True for a file node that holds a saved Canvas sketch."},
		"truncated":       map[string]interface{}{"type": "boolean", "description": "The node's text or label is longer than the board sends; the file holds it whole."},
		"styleAttributes": map[string]interface{}{"type": "object", "additionalProperties": prop("string"), "description": "Advanced Canvas style attributes, as the file writes them."},
	})
	edge := object(map[string]interface{}{
		"id": prop("string"), "fromNode": prop("string"), "fromSide": prop("string"), "fromEnd": prop("string"),
		"toNode": prop("string"), "toSide": prop("string"), "toEnd": prop("string"), "color": prop("string"), "label": prop("string"),
		"truncated":       map[string]interface{}{"type": "boolean", "description": "The label is longer than the board sends; the file holds it whole."},
		"styleAttributes": map[string]interface{}{"type": "object", "additionalProperties": prop("string")},
	})
	strList := func(description string) map[string]interface{} {
		return map[string]interface{}{"type": "array", "items": prop("string"), "description": description}
	}
	undo := map[string]interface{}{"type": "string", "description": "An opaque, server-held token for POST .../canvas/restore; it does not contain board data."}
	editResult := object(map[string]interface{}{
		"id":       prop("string"),
		"ids":      map[string]interface{}{"type": "object", "additionalProperties": prop("string"), "description": "New IDs keyed by the original IDs for a clone, or by the supplied local ID for an add."},
		"stamp":    map[string]interface{}{"type": "string", "description": "The file's stamp after the write."},
		"revision": prop("integer"),
		"undo":     undo,
		"warning":  map[string]interface{}{"type": "string", "enum": []string{"trust_prune_failed"}, "description": "The move succeeded but page approvals on the source could not be pruned."},
		"skipped":  strList("What the write left out, with the reason."),
		"added":    strList("IDs recorded by the write: newly added nodes or edges, or the retained node ID for a sketch replacement. A link pull lists only newly added nodes."),
		"over":     strList("The ids of the nodes a sketch covers."),
		"x":        prop("integer"), "y": prop("integer"),
		"file": map[string]interface{}{"type": "string", "description": "The file a write created, relative to the workspace."},
	})
	editResult["required"] = []string{"stamp", "revision"}
	expect := map[string]interface{}{"type": "object", "additionalProperties": true, "description": "Expected current field values, or null for an absent optional field. Use styleAttributes.<key> or the whole styleAttributes object to check styles. A mismatch answers 409 without writing."}
	collapsedPatch := map[string]interface{}{"type": "boolean", "nullable": true, "enum": []interface{}{true, nil}, "description": "Only on a group: true collapses it; null removes the key."}
	nodeExpect := map[string]interface{}{"type": "object", "additionalProperties": true, "description": expect["description"], "properties": map[string]interface{}{"collapsed": collapsedPatch}}
	side := map[string]interface{}{"type": "string", "enum": []string{"top", "right", "bottom", "left"}}
	end := map[string]interface{}{"type": "string", "nullable": true, "enum": []interface{}{"none", "arrow", nil}}
	optionalString := map[string]interface{}{"type": "string", "nullable": true}
	stylePatch := map[string]interface{}{"type": "object", "nullable": true, "additionalProperties": optionalString}
	board := object(map[string]interface{}{
		"session_id": prop("string"),
		"file":       map[string]interface{}{"type": "string", "description": "The board's .canvas file, relative to the workspace; empty while the chat has no canvas."},
		"current":    map[string]interface{}{"type": "boolean", "description": "Whether the agent shows pages on this file when it names none."},
		"revision":   map[string]interface{}{"type": "integer", "description": "Moves with every change made through the canvas in any of the chat's files."},
		"stamp":      map[string]interface{}{"type": "string", "description": "Moves when the file changes, by whoever changed it; \"missing\" when it is gone."},
		"error":      map[string]interface{}{"type": "string", "description": "Why the file could not be read; nothing of it is shown or written then."},
		"metadata":   map[string]interface{}{"type": "object", "additionalProperties": true},
		"agentUndo":  map[string]interface{}{"type": "string", "description": "An opaque token for POST .../canvas/restore to undo the agent's last write, while the file is still as that write left it."},
		"frames":     map[string]interface{}{"type": "array", "items": frame},
		"items":      map[string]interface{}{"type": "array", "items": item, "description": "The file's nodes that are not live frames."},
		"edges":      map[string]interface{}{"type": "array", "items": edge},
		"trust": map[string]interface{}{"type": "object", "description": "Which pages of the board run; absent while the chat has no file or the file cannot be read.", "properties": map[string]interface{}{
			"policy":  map[string]interface{}{"type": "string", "enum": []string{"ask", "allow", "deny"}, "description": "tools.canvas.project_trust."},
			"digest":  map[string]interface{}{"type": "string", "description": "Digest of the board's pages (their paths, sorted): what POST .../canvas/trust sends back."},
			"trusted": map[string]interface{}{"type": "boolean", "description": "Every page of the board runs."},
		}},
	})
	errs := func(codes ...string) map[string]interface{} {
		out := map[string]interface{}{}
		for _, c := range codes {
			out[c] = errorResponseRef()
		}
		return out
	}
	with := func(base map[string]interface{}, code string, resp map[string]interface{}) map[string]interface{} {
		base[code] = resp
		return base
	}
	paths["/coddy/sessions/{id}/canvas"] = map[string]interface{}{"get": map[string]interface{}{
		"operationId": "coddyCanvasGet", "summary": "Read a canvas of the chat",
		"description": "A .canvas file of the session's workspace (JSON Canvas, the format of Obsidian's canvases) as the canvas shows it: its file nodes naming HTML pages as frames, each with its stamp, a fresh address (none for a held frame, whose page waits for the person) and the counts of the newest browser report, its other nodes, its edges and the trust decision it offers. Without file, the file the agent shows pages on, or an answer with an empty file while the chat has none. Reading writes nothing. 404 while tools.canvas.enable is false.",
		"parameters":  []interface{}{id, fileParam(false, "The .canvas file; default the chat's current one.")},
		"responses":   with(errs("400", "404", "409"), "200", ok("The board", board)),
	}}
	paths["/coddy/sessions/{id}/canvas/open"] = map[string]interface{}{"post": map[string]interface{}{
		"operationId": "coddyCanvasOpen", "summary": "Make a .canvas file the chat's canvas",
		"description": "The agent shows pages on this file from now on when it names none; the web UI calls it when the person opens the file. Writes nothing to the file. 400 for a file that is missing or does not parse.",
		"parameters":  []interface{}{id, theFile},
		"responses":   with(errs("400", "404", "409"), "200", ok("The board", board)),
	}}
	paths["/coddy/sessions/{id}/canvas/frames"] = map[string]interface{}{"post": map[string]interface{}{
		"operationId": "coddyCanvasFrameAdd", "summary": "Put a page of the workspace on a canvas",
		"description": "Adds a file node for the page to the file, or, for the same page at the same size, returns the frame already there with reason shown. Without file the page goes on the chat's current canvas, or on a new canvas/<page folder>.canvas (created says so). The page must be an .html or .htm file of the session's workspace outside dot-named folders; the root, by default the page's folder, must contain it. 409 past 24 frames.",
		"parameters":  []interface{}{id, fileParam(false, "An existing .canvas file; default the chat's current one.")},
		"requestBody": jsonBody(object(map[string]interface{}{"path": prop("string"), "root": prop("string"), "title": prop("string"), "device": prop("string"), "width": prop("integer"), "height": prop("integer")})),
		"responses": with(errs("400", "404", "409"), "200", ok("The frame", object(map[string]interface{}{
			"reason": prop("string"), "file": prop("string"), "created": prop("boolean"), "frame": frame, "revision": prop("integer"),
		}))),
	}}
	paths["/coddy/sessions/{id}/canvas/frames/{frame}"] = map[string]interface{}{"delete": map[string]interface{}{
		"operationId": "coddyCanvasFrameRemove", "summary": "Take a frame off a canvas",
		"description": "Removes the frame's node and the edges at it from the file; the page's files stay, and every address of the frame stops working.",
		"parameters":  []interface{}{id, frameParam, theFile},
		"responses":   with(errs("400", "404"), "200", ok("Removed", object(map[string]interface{}{"revision": prop("integer")}))),
	}}
	paths["/coddy/sessions/{id}/canvas/frames/{frame}/rotate"] = map[string]interface{}{"post": map[string]interface{}{
		"operationId": "coddyCanvasFrameRotate", "summary": "Revoke a frame's addresses",
		"description": "Moves the frame to its next generation, kept in the session and never in the file, so every address handed out before stops working; the web UI calls it when the frame's page navigated away from the canvas.",
		"parameters":  []interface{}{id, frameParam, theFile},
		"responses":   with(errs("400", "404"), "200", ok("The frame with its new address", object(map[string]interface{}{"frame": frame, "revision": prop("integer")}))),
	}}
	paths["/coddy/sessions/{id}/canvas/nodes"] = map[string]interface{}{
		"post": map[string]interface{}{
			"operationId": "coddyCanvasNodeAdd", "summary": "Put a node on a canvas",
			"description": "Adds one node - a text card, a note file, a link or a group - in one write, or, when the body names clone, copies the listed ids (a group with what lies inside it, and the edges between them) shifted by dx,dy and answers the new ids by the old. A file naming an HTML page is refused: a page goes on through POST .../canvas/frames (canvas_show). The server decides the op; one the body names is ignored. 400 for missing or invalid fields, 409 when the file changed since it was read.",
			"parameters":  []interface{}{id, theFile},
			"requestBody": editBody(object(map[string]interface{}{
				"type": map[string]interface{}{"type": "string", "enum": []string{"text", "file", "link", "group"}},
				"text": prop("string"), "file": prop("string"), "url": prop("string"), "label": prop("string"), "color": prop("string"),
				"x": prop("integer"), "y": prop("integer"), "width": prop("integer"), "height": prop("integer"),
				"styleAttributes": map[string]interface{}{"type": "object", "additionalProperties": prop("string")},
				"local":           prop("string"),
				"near":            map[string]interface{}{"type": "string", "description": "A node to place a new group near. Requires width and height instead of x and y."},
				"edge":            object(map[string]interface{}{"from": prop("string"), "fromSide": side}),
				"clone":           map[string]interface{}{"type": "array", "items": prop("string"), "description": "The node ids to copy instead of adding a new node."},
				"dx":              prop("integer"), "dy": prop("integer"),
			})),
			"responses": with(errs("400", "404", "409"), "200", ok("What the write did", editResult)),
		},
		"patch": map[string]interface{}{
			"operationId": "coddyCanvasNodesUpdate", "summary": "Change nodes of a canvas",
			"description": "Every element is one node's patch: id plus the keys to set - geometry (x, y, width, height, a frame's device) as the drag has always sent them, and content fields (text, file, url, label, color, styleAttributes, and collapsed on a group only) with expect naming each changed field's value as the board last sent it; a moved value answers 409 and changes nothing, and null removes an optional key (never a required one). All the elements, or none when one fails; the file is written once. At most 500.",
			"parameters":  []interface{}{id, theFile},
			"requestBody": editBody(object(map[string]interface{}{"nodes": map[string]interface{}{"type": "array", "minItems": 1, "maxItems": 500, "items": object(map[string]interface{}{
				"id": prop("string"), "x": prop("integer"), "y": prop("integer"), "width": prop("integer"), "height": prop("integer"),
				"device": map[string]interface{}{"type": "string", "enum": []string{"desktop", "tablet", "phone"}, "description": "A frame's size by name, instead of width and height."},
				"text":   prop("string"), "file": prop("string"), "url": prop("string"), "label": optionalString, "color": optionalString,
				"styleAttributes": stylePatch, "collapsed": collapsedPatch,
				"expect": nodeExpect,
			}, "id")}}, "nodes")),
			"responses": with(errs("400", "404", "409"), "200", ok("What the write did", editResult)),
		},
	}
	paths["/coddy/sessions/{id}/canvas/edges"] = map[string]interface{}{
		"post": map[string]interface{}{
			"operationId": "coddyCanvasEdgeAdd", "summary": "Draw an edge on a canvas",
			"description": "One edge between two nodes in one write; toNode may name a frame's node. 400 for a missing end or a side that is not top, right, bottom or left.",
			"parameters":  []interface{}{id, theFile},
			"requestBody": editBody(object(map[string]interface{}{
				"fromNode": prop("string"), "fromSide": side,
				"toNode": prop("string"), "toSide": side,
				"fromEnd": end, "toEnd": end, "color": optionalString, "label": optionalString,
				"local":           prop("string"),
				"styleAttributes": map[string]interface{}{"type": "object", "additionalProperties": prop("string")},
			})),
			"responses": with(errs("400", "404", "409"), "200", ok("What the write did", editResult)),
		},
		"patch": map[string]interface{}{
			"operationId": "coddyCanvasEdgesUpdate", "summary": "Change edges of a canvas",
			"description": "Every element is one edge's patch: id plus the keys to set (fromEnd, toEnd, fromSide, toSide, color, label, styleAttributes) with expect for each changed field. Use null to remove optional fields. The connected nodes cannot be changed through this route. The batch is atomic.",
			"parameters":  []interface{}{id, theFile},
			"requestBody": editBody(object(map[string]interface{}{"edges": map[string]interface{}{"type": "array", "minItems": 1, "maxItems": 500, "items": object(map[string]interface{}{
				"id": prop("string"), "fromSide": side, "toSide": side, "fromEnd": end, "toEnd": end,
				"color": optionalString, "label": optionalString,
				"styleAttributes": stylePatch,
				"expect":          expect,
			}, "id")}}, "edges")),
			"responses": with(errs("400", "404", "409"), "200", ok("What the write did", editResult)),
		},
	}
	paths["/coddy/sessions/{id}/canvas/delete"] = map[string]interface{}{
		"post": map[string]interface{}{
			"operationId": "coddyCanvasDelete", "summary": "Remove nodes and edges of a canvas",
			"description": "Deletes the selected nodes and edges in one undoable write. Any supplied stamp must match the current board. Without a stamp, every deleted node and edge needs complete expect values, including fields not exposed by GET; list each incident edge in the top-level edges with its own complete expect. Use the stamp for truncated nodes or edges. Naming a frame in frames requires a stamp and checks that it exists; remove the frame itself separately with DELETE .../canvas/frames/{frame}. Incomplete preconditions answer 400; stale stamps, mismatched expectations and changed incident edge lists answer 409. No changes are committed on either error.",
			"parameters":  []interface{}{id, theFile},
			"requestBody": editBody(object(map[string]interface{}{
				"nodes": map[string]interface{}{"type": "array", "items": object(map[string]interface{}{
					"id": prop("string"), "expect": expect,
					"edges": map[string]interface{}{"type": "array", "items": prop("string"), "description": "Incident edge IDs, excluding edges incident to frames selected in frames. Without a stamp these IDs also need entries with complete expect values in the top-level edges array."},
				})},
				"edges":  map[string]interface{}{"type": "array", "items": object(map[string]interface{}{"id": prop("string"), "expect": expect})},
				"frames": map[string]interface{}{"type": "array", "items": prop("string")},
				"stamp":  prop("string"),
			})),
			"responses": with(errs("400", "404", "409"), "200", ok("The removal, with its undo token", editResult)),
		},
	}
	restore := object(map[string]interface{}{"undo": undo})
	restore["required"] = []string{"undo"}
	paths["/coddy/sessions/{id}/canvas/restore"] = map[string]interface{}{
		"post": map[string]interface{}{
			"operationId": "coddyCanvasRestore", "summary": "Undo a canvas write",
			"description": "Restores a board using an opaque, server-held undo token scoped to the session, workspace and board. The full write response may be posted back unchanged. The token is single-use, may be evicted or lost on restart, and cannot overwrite a later edit. Unavailable, differently scoped, used or stale tokens answer 409. Restore does not restore deleted page frames or remove sketch files.",
			"parameters":  []interface{}{id, theFile},
			"requestBody": editBody(restore),
			"responses":   with(errs("400", "404", "409"), "200", ok("What the restore did", editResult)),
		},
	}
	point := object(map[string]interface{}{"x": prop("number"), "y": prop("number")})
	point["required"] = []string{"x", "y"}
	shape := object(map[string]interface{}{
		"kind":  map[string]interface{}{"type": "string", "enum": []string{"pen", "rect", "ellipse", "arrow", "text"}},
		"color": map[string]interface{}{"type": "string", "pattern": "^#[0-9a-fA-F]{6}$"},
		"width": prop("number"), "size": prop("number"), "text": prop("string"),
		"a": point, "b": point, "at": point,
		"points": map[string]interface{}{"type": "array", "items": point}, "pressures": map[string]interface{}{"type": "array", "items": prop("number")},
	})
	shape["required"] = []string{"kind", "color"}
	shape["description"] = "Board coordinates. Pen uses width, points and optional pressures; rect, ellipse and arrow use width, a and b; text uses size, at and text."
	sketch := object(map[string]interface{}{
		"shapes":  map[string]interface{}{"type": "array", "minItems": 1, "maxItems": 5000, "items": shape},
		"over":    map[string]interface{}{"type": "array", "maxItems": 50, "items": prop("string")},
		"replace": prop("string"), "stamp": prop("string"),
	})
	sketch["required"] = []string{"shapes"}
	paths["/coddy/sessions/{id}/canvas/sketches"] = map[string]interface{}{
		"post": map[string]interface{}{
			"operationId": "coddyCanvasSketch", "summary": "Save a drawing as a node of a canvas",
			"description": "Saves board-coordinate shapes as a new SVG under sketches/ beside the board. The generated SVG is limited to 4,000,000 bytes. over names the covered node IDs. To redraw an existing sketch node, send replace and the current board stamp; a stale stamp answers 409. Replacement retains the existing node ID, returned in id and added. The result names the new SVG in file and the retained covered IDs in over.",
			"parameters":  []interface{}{id, theFile},
			"requestBody": editBody(sketch),
			"responses":   with(errs("400", "404", "409"), "200", ok("The sketch node and its file", editResult)),
		},
	}
	paths["/coddy/sessions/{id}/canvas/links"] = map[string]interface{}{
		"post": map[string]interface{}{
			"operationId": "coddyCanvasLinks", "summary": "Pull a note's links onto a canvas",
			"description": "Pulls links from accessible, non-ignored Markdown notes. dir out pulls the selected note's links; dir in pulls backlinks. Adds at most 30 nodes and avoids duplicate edges. added lists new nodes and skipped lists skipped targets. If the filesystem scan budget is exhausted, the request answers 400 with link scan limit reached; no links were added, and the board is unchanged. If link resolution later reaches its own limits, the request can succeed with partial results and link scan limit reached in skipped. An invalid note or direction also answers 400.",
			"parameters":  []interface{}{id, theFile},
			"requestBody": editBody(object(map[string]interface{}{"node": prop("string"), "dir": map[string]interface{}{"type": "string", "enum": []string{"in", "out"}}}, "node", "dir")),
			"responses":   with(errs("400", "404", "409"), "200", ok("What the pull did", editResult)),
		},
	}
	paths["/coddy/sessions/{id}/canvas/metadata"] = map[string]interface{}{"patch": map[string]interface{}{
		"operationId": "coddyCanvasMetadataUpdate", "summary": "Change the presentation start node",
		"parameters":  []interface{}{id, theFile},
		"requestBody": editBody(object(map[string]interface{}{"startNode": optionalString, "expect": object(map[string]interface{}{"startNode": optionalString}, "startNode")}, "startNode", "expect")),
		"responses":   with(errs("400", "404", "409"), "200", ok("What the write did", editResult)),
	}}
	paths["/coddy/sessions/{id}/canvas/organize"] = map[string]interface{}{"post": map[string]interface{}{
		"operationId": "coddyCanvasOrganize", "summary": "Organize canvas nodes or reverse edges",
		"parameters":  []interface{}{id, theFile},
		"requestBody": editBody(object(map[string]interface{}{"action": map[string]interface{}{"type": "string", "enum": []string{"group", "swap", "horizontal", "vertical", "reverse"}}, "ids": map[string]interface{}{"type": "array", "items": prop("string")}, "stamp": prop("string")}, "action", "ids", "stamp")),
		"responses":   with(errs("400", "404", "409"), "200", ok("What the write did", editResult)),
	}}
	paths["/coddy/sessions/{id}/canvas/encapsulate"] = map[string]interface{}{"post": map[string]interface{}{
		"operationId": "coddyCanvasEncapsulate", "summary": "Encapsulate canvas nodes",
		"parameters":  []interface{}{id, theFile},
		"requestBody": editBody(object(map[string]interface{}{"ids": map[string]interface{}{"type": "array", "items": prop("string")}, "stamp": prop("string")}, "ids", "stamp")),
		"responses":   with(errs("400", "404", "409"), "200", ok("What the write did", editResult)),
	}}
	paths["/coddy/sessions/{id}/canvas/frames/{frame}/report"] = map[string]interface{}{"post": map[string]interface{}{
		"operationId": "coddyCanvasFrameReport", "summary": "Report what the browser saw in a frame",
		"description": "Kept in memory, the newest per frame, at most 20 console lines of at most 1,000 characters; canvas_inspect reads it. stamp names the files the frame was loaded for; closed says the frame was put away.",
		"parameters":  []interface{}{id, frameParam, theFile},
		"requestBody": jsonBody(object(map[string]interface{}{
			"stamp": prop("string"), "loaded": prop("boolean"), "closed": prop("boolean"), "hidden": hidden, "error": prop("string"), "title": prop("string"),
			"console": map[string]interface{}{"type": "array", "items": object(map[string]interface{}{"level": map[string]interface{}{"type": "string", "enum": []string{"error", "warning"}}, "message": prop("string"), "source": prop("string"), "line": prop("integer"), "column": prop("integer")})},
		})),
		"responses": with(errs("400", "404"), "204", map[string]interface{}{"description": "Stored"}),
	}}
	paths["/coddy/sessions/{id}/canvas/trust"] = map[string]interface{}{"post": map[string]interface{}{
		"operationId": "coddyCanvasTrust", "summary": "Let the pages of a canvas run",
		"description": "Records the person's approval of the pages the board shows now, in ${CODDY_HOME}/canvas-trust.json for this checkout under the project's key (a linked git worktree shares its main checkout's). digest is trust.digest of the board the person was shown; 409 when the board's pages changed since, and nothing is approved. The approval binds which pages run, not what they hold: a page the file names later waits again. 403 under tools.canvas.project_trust deny.",
		"parameters":  []interface{}{id, theFile},
		"requestBody": jsonBody(object(map[string]interface{}{"digest": prop("string")})),
		"responses":   with(errs("400", "403", "404", "409"), "200", ok("The board, its pages running", board)),
	}}
	paths["/coddy/sessions/{id}/canvas/untrust"] = map[string]interface{}{"post": map[string]interface{}{
		"operationId": "coddyCanvasUntrust", "summary": "Hold the pages of a canvas again",
		"description": "Removes every approval of the board and every page Coddy put on it, in every checkout of the project; its pages wait for the person again and the addresses handed out before answer 403.",
		"parameters":  []interface{}{id, theFile},
		"responses":   with(errs("400", "404"), "200", ok("The board, its pages held", board)),
	}}
	file := map[string]interface{}{
		"summary": "Serve a file of a frame",
		"description": "Authenticated by the capability in the path alone (no bearer, no cookie), valid while the .canvas file holds the frame at the generation it was signed for, in the session's working directory. Serves the files of the frame's root through os.Root: GET and HEAD, no dot-named paths, no symbolic links, a folder's index.html, never a listing. " +
			"Every response carries Content-Security-Policy: sandbox allow-scripts allow-forms allow-modals with the allowed sources, nosniff, Referrer-Policy: no-referrer, Access-Control-Allow-Origin: * and Cache-Control: no-store; an HTML page gets the bridge script at the start of its head. A preflight OPTIONS is answered with Access-Control-Allow-Origin: *. " +
			"Every other route refuses a request whose Origin is null (403).",
		"parameters": []interface{}{
			map[string]interface{}{"name": "capability", "in": "path", "required": true, "schema": prop("string")},
			map[string]interface{}{"name": "path", "in": "path", "required": true, "schema": prop("string"), "description": "The file, relative to the frame's root; .coddy/bridge.js is the bridge."},
		},
		"responses": map[string]interface{}{
			"200": map[string]interface{}{"description": "File bytes", "content": map[string]interface{}{"application/octet-stream": map[string]interface{}{"schema": map[string]interface{}{"type": "string", "format": "binary"}}}},
			"301": map[string]interface{}{"description": "A folder without its trailing slash"},
			"401": map[string]interface{}{"description": "The address is invalid, expired or no longer applies"},
			"403": map[string]interface{}{"description": "The frame's page waits for the person: its board is not trusted"},
			"404": map[string]interface{}{"description": "No such file of the frame"},
			"405": map[string]interface{}{"description": "Not GET or HEAD"},
		},
	}
	get := map[string]interface{}{"operationId": "coddyCanvasFileGet"}
	head := map[string]interface{}{"operationId": "coddyCanvasFileHead"}
	for k, v := range file {
		get[k] = v
		head[k] = v
	}
	paths["/coddy/canvas/{capability}/{path}"] = map[string]interface{}{"get": get, "head": head}
}
