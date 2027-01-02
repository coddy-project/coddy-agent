//go:build http

package httpserver

import (
	"bytes"
	"encoding/json"
	"net/http"
	"strconv"

	"github.com/EvilFreelancer/coddy-agent/internal/session"
	"github.com/EvilFreelancer/coddy-agent/internal/update"
	"github.com/EvilFreelancer/coddy-agent/internal/version"
	"gopkg.in/yaml.v3"
)

// openAPISpec builds the OpenAPI 3 document for the Coddy HTTP gateway.
// Keep this in sync with routes registered in New.
func openAPISpec() map[string]interface{} {
	ver := version.Get()
	doc := map[string]interface{}{
		"openapi": "3.0.3",
		"info": map[string]interface{}{
			"title": "Coddy HTTP API",
			"description": "OpenAI-compatible endpoints backed by Coddy sessions and agents. **`GET /v1/models`** returns one list: **agent**, **plan**, and **ask** first (**`owned_by`**: **`coddy`**), then every chat-capable **`models[].model`** row (**`id`** is the YAML selector, **`owned_by`** is the provider prefix; a provider row named **`coddy`** gives its rows **`owned_by`** **`coddy`** too, a session profile carries **`profile: true`**). **`providers[].enable: false`** hides the provider's chat models without removing them. An explicit **`model`** or **`metadata.model`** selecting one returns **400** (**`provider_disabled`**), as does a profile request with no remaining chat model after disabling providers. " +
				"Classify POST **model** values: **agent** / **plan** / **ask** run the ReAct agent; a selector with **provider/rest** form (see config) that appears in **`models`** runs one provider call with the client's messages and function tools; Coddy does not execute those tools. " +
				"**`metadata.model`** may appear only on agent/plan/ask requests to set the session **`SelectedModelID`**; it is **not** allowed on direct completion. " +
				"**`metadata.reasoning`** (optional, agent/plan/ask only) sets the reasoning level; it must be one of the effective model's **`reasoning_levels`**, or **`off`** where the model's provider can turn thinking off (null/empty clears). **`metadata.toolset`** (optional, agent/plan/ask only) picks a **`toolsets[]`** preset for the session, or **`default`** for every tool of the mode; a name the configuration does not have is **400**. Levels map to provider controls (**`reasoning_effort`**; **`qwen3*`** models on OpenAI-compatible providers also pin **`chat_template_kwargs.enable_thinking`**, off included). " +
				"For both profile POST routes, **`metadata.surface: \"webui\"`** selects the web UI formatting instructions. **`metadata.worktree: true`** adds the worktree instruction if the workspace is already in a linked worktree or Git can open one there. HTTP background wakes rebuild those instructions from the last HTTP agent turn; a profile turn without the web UI marker clears them. " +
				"These values change the session only where they differ from it, quietly (no transcript notice); **`metadata.settingsVersion`**, the **version** of the last settings snapshot the client applied, makes the server ignore them when a newer snapshot has been published since (the model was switched from another surface). " +
				"An **input** that starts with settings commands (**`/model`**, **`/reasoning`**, **`/think`**, **`/nothink`**, **`/toolset`**, **`/agent`**, **`/plan`**, **`/ask`**, **`/permissions`**, each with **`--once`** or **`--count=N`**) applies them first; when nothing else is left no turn runs and the answer is a one-line notice. " +
				"Profile JSON and SSE responses include **`metadata`** with the effective YAML model selector (**`metadata.model`**); streamed profile turns over **`POST /v1/responses`** emit a final **`event: coddy_meta`** JSON payload with the same map before **`data: [DONE]`**, while **`POST /v1/chat/completions`** streams the plain OpenAI contract (see that operation). " +
				"Optional header **X-Coddy-Session-ID** names the session of a turn, created when it does not exist yet. Without it an **agent**, **plan** or **ask** turn creates a session and names it in the same response header, and a call to a **`models[].model`** selector is stateless: nothing is stored and no session is named.",
			"version": ver,
		},
		"servers": []interface{}{
			map[string]interface{}{
				"url":         "/",
				"description": "Server root (same host/port as the API coddy serve exposes). **`GET /`**, **`/index.html`**, **`/app.js`**, **`/events-worker.js`** (the SharedWorker that holds **`GET /coddy/events`** for every tab of one environment), **`/styles.css`**, favicon paths (**`/coddy-favicon.svg`**, **`/coddy-favicon-alert.svg`**, **`/favicon-32.png`**, **`/favicon.ico`**, **`/apple-touch-icon.png`**), and what makes the web UI an installable app - the web app manifest **`/manifest.webmanifest`** (**`application/manifest+json`**), its icons **`/icon-192.png`**, **`/icon-512.png`**, **`/icon-maskable-512.png`** and the service worker **`/sw.js`**, which caches nothing and shows the notifications - set **`Cache-Control: no-cache`**. The renderers the page loads on demand live under **`/chunks/`** with content-hashed names and **`Cache-Control: public, max-age=31536000, immutable`**.",
			},
		},
		// Optional auth: an empty requirement plus the two schemes means requests may be
		// unauthenticated (default), carry a token when httpserver.auth_token is configured,
		// or carry the session cookie a browser gets from POST /coddy/auth/login.
		"security": []interface{}{
			map[string]interface{}{},
			map[string]interface{}{"bearerAuth": []interface{}{}},
			map[string]interface{}{"cookieAuth": []interface{}{}},
		},
		"paths": map[string]interface{}{
			"/v1/models": map[string]interface{}{
				"get": map[string]interface{}{
					"summary": "List models (profiles and configured LLM backends)",
					"description": "Returns **agent**, **plan**, **ask**, then enabled extension modes (all with **`profile: true`** and **`owned_by`**: **`coddy`**), then each chat-capable **`models[].model`** from configuration (decision-only entries are excluded) (**`owned_by`**: provider segment of **`id`**; a profile is marked by **`profile: true`**, since a provider row may be named **`coddy`**). " +
						"The row a session that selects no model runs on carries **`default: true`**: configured **`agent.model`**, the first chat-capable **`models[]`** row when it names an unavailable model, no row while it is empty. " +
						"Choose any returned **`id`** as the HTTP **`model`** on **`POST /v1/chat/completions`** or **`POST /v1/responses`**.",
					"operationId": "listModels",
					"responses": map[string]interface{}{
						"200": map[string]interface{}{
							"description": "Model list",
							"content": map[string]interface{}{
								"application/json": map[string]interface{}{
									"schema": map[string]interface{}{
										"$ref": "#/components/schemas/ModelList",
									},
								},
							},
						},
					},
				},
			},
			"/v1/models/{id}": map[string]interface{}{
				"get": map[string]interface{}{
					"summary":     "Retrieve one model row",
					"description": "Returns the single listing entry for **`{id}`** - a profile (**`agent`**, **`plan`**, **`ask`**) or a configured **`models[].model`** selector, the same object **`GET /v1/models`** serves in **`data`**. An id with a slash (**`local/qwen3-1.7b`**) works plain or percent-escaped (**`local%2Fqwen3-1.7b`**). **404** in the OpenAI error shape for an id the listing does not know.",
					"operationId": "retrieveModel",
					"parameters": []interface{}{
						map[string]interface{}{
							"name":        "id",
							"in":          "path",
							"required":    true,
							"description": "The model id as `GET /v1/models` lists it, slashes included or percent-escaped.",
							"schema":      map[string]string{"type": "string"},
						},
					},
					"responses": map[string]interface{}{
						"200": map[string]interface{}{
							"description": "The model row",
							"content": map[string]interface{}{
								"application/json": map[string]interface{}{
									"schema": map[string]interface{}{
										"$ref": "#/components/schemas/Model",
									},
								},
							},
						},
						"404": openAIErrorResponseRef(),
					},
				},
			},
			"/v1/limits": map[string]interface{}{
				"get": map[string]interface{}{
					"summary": "Account usage limits of a provider",
					"description": "The account quota behind a provider row, in the NeuralDeep hub's schema-1 shape (**`schema`**, **`tier`**, **`chat`** windows, **`decision`**, **`wallet`**, **`key`**) that NeuralDeep clients already read from **`GET {api_base}/limits`**, plus a **`coddy`** member carrying the whole provider usage update Coddy serves on its own surfaces (**GET /coddy/providers/{name}/usage**, the **provider_usage** events), so windows schema-1 cannot express survive in the same answer. " +
						"**`provider`** names the provider row, **`model`** any **`id`** from **`GET /v1/models`** whose row is meant; with neither, the provider of the default model is used, or the one usage-capable row when the default has none. **`refresh=1`** bypasses the usage cache; a fresh read still waits out the pacing floor. " +
						"**404** when the named provider or model is unknown or has no usage source (an upstream without a limits endpoint is marked unsupported after a single probe, so it is not asked on every read); **502** when the upstream read fails with nothing cached.",
					"operationId": "getLimits",
					"parameters": []interface{}{
						map[string]interface{}{"name": "provider", "in": "query", "schema": map[string]interface{}{"type": "string"}, "description": "Provider row name to read the usage of."},
						map[string]interface{}{"name": "model", "in": "query", "schema": map[string]interface{}{"type": "string"}, "description": "A model `id` from `GET /v1/models`; the provider behind it is read."},
						map[string]interface{}{"name": "refresh", "in": "query", "schema": map[string]interface{}{"type": "string"}, "description": "`1`/`true`/`yes` bypasses the usage cache and asks for a fresh read; the read still waits out the pacing floor."},
					},
					"responses": map[string]interface{}{
						"200": map[string]interface{}{
							"description": "The provider's account usage",
							"content": map[string]interface{}{
								"application/json": map[string]interface{}{
									"schema": map[string]interface{}{
										"type": "object",
									},
								},
							},
						},
						"404": map[string]interface{}{"description": "Unknown provider or model, or a provider with no usage source"},
						"502": map[string]interface{}{"description": "The upstream usage read failed with nothing cached"},
					},
				},
			},
			"/v1/chat/completions": map[string]interface{}{
				"post": map[string]interface{}{
					"summary": "Create chat completion",
					"description": "Request bodies are limited by `httpserver.max_body_bytes` (512 MiB by default); an oversized body returns 413. Chat completion in OpenAI-compatible shape. **`model`** must match an **`id`** from **`GET /v1/models`**: **`agent`** / **`plan`** / **`ask`** (ReAct) or a configured **`models[].model`** YAML selector (single direct completion). " +
						"A direct **`models[].model`** id sends the request's **`max_tokens`** (or **`max_completion_tokens`**), **`temperature`** and **`reasoning_effort`** for that one request in place of the configured values (the model's **`reasoning_default`** when no level is given), and refuses with **400**, before a session is created or the provider is contacted, a value its provider or model cannot take as asked. " +
						"Optional **`metadata`** on agent/plan/ask only: **`metadata.model`** sets the backed LLM (**`models[].model`**); omit or omit the key to use session defaults. " +
						"**`metadata`** must not carry **`model`** for direct-completion **`model`** values. " +
						"When **stream** is true the response is **text/event-stream** in the strict OpenAI **`chat.completion.chunk`** contract a third-party client parses literally (VS Code Copilot, the openai SDKs): a first chunk with **`delta.role`** `assistant`, **`delta.content`**, **`delta.reasoning_content`** and **`delta.tool_calls`** deltas with **`finish_reason: null`**, a final chunk whose **`finish_reason`** is **`stop`** (**`length`** when the turn hit **`max_turns`** / **`max_tokens`**, **`tool_calls`** when a direct model called one of the client's tools, **`content_filter`** when the provider's content filter cut a direct answer short), a usage chunk with an empty **`choices`** array when **`stream_options.include_usage`** is true and provider counters are available, then **`data: [DONE]`**. No named **`event:`** frame is sent here (each leaves an SSE comment in its place, so the connection stays busy through a tool phase); the coddy events (**`tool_call`**, **`token_usage`**, **`coddy_meta`**, ...) belong to the profile **`POST /v1/responses`** stream and the composer relay. Otherwise JSON. " +
						"A non-streaming JSON completion includes **`usage`** with **`prompt_tokens`**, **`completion_tokens`** and **`total_tokens`** when the provider reported token counts, summing the model calls of an agent turn's own loop (a spawned subagent and a compaction are not counted); **`prompt_tokens_details.cached_tokens`** is included when positive. If no counts were reported, **`usage`** is omitted rather than invented as zero. " +
						"A direct **`models[].model`** id is coddy standing in for the provider: the client's **`tools`** are offered to the model as they are (**`tool_choice`** `none` withholds them, `auto` leaves the choice to the model), a call the model makes comes back as **`delta.tool_calls`** chunks (streamed) or **`message.tool_calls`** (JSON) with **`finish_reason`** **`tool_calls`**, the client replays the assistant's **`tool_calls`** and answers with **`tool`** messages, which may end the request, and **`content`** parts of type **`image_url`** reach a model configured **`multimodal`** as images (an https address is handed to the provider, never fetched); for a model without **`multimodal`** a picture in the last message is refused with **400** and **`error.param`** `messages[i].content`, as OpenAI refuses it, while pictures in the replayed history are dropped, never flattened into text. Bounds: 128 tools (**`httpserver.max_client_tools`**), 256 KiB of **`parameters`** per tool (**`httpserver.max_client_tool_schema_bytes`**), 16 images per message, 20 MiB per image URL string, else **400**; a broken tool bound answers **`error.param`** `tools` and **`error.code`** `too_many_tools` or `tool_parameters_too_large`. The **agent** / **plan** / **ask** profiles run coddy's own tools and reject client tools, and take no trailing **`tool`** message. " +
						"**409** when **X-Coddy-Session-ID** names a child session spawned by **spawn_agent**: those transcripts are read-only for every model kind, and the error names the parent session to prompt instead. " +
						"A direct completion on a session whose turn lock is already held answers **409** before changing its transcript or contacting the provider. " +
						"A streamed response that has produced no frame for 15s sends an SSE comment keepalive, so an idle-timeout proxy does not drop a turn whose model is answering slowly. " +
						"This **`stream`** field selects the response shape for the client; **`models[].stream`** in **config.yaml** separately selects the transport coddy uses to reach the LLM. " +
						"Every **agent**/**plan**/**ask** turn is published to the session's composer relay whatever **`stream`** is set to, so other clients can watch it live over **GET /coddy/sessions/{id}/composer-stream**; with **`stream: false`** this response body is unchanged. A session already running a turn answers **409** for both shapes. " +
						"The last entry in **messages** must have role **user**, or **tool** for a direct model. Unsupported top-level and nested message fields return **400** with the field path in **`error.param`**, including **`messages[].name`** and **`image_url.detail`**. Non-null **`stream_options`** requires **`stream: true`**. A direct request rejects **`metadata.reasoning`**, including null; use **`reasoning_effort`** instead. Profile requests reject generation options and client tools. **`developer`** messages are treated as **`system`**. Direct requests accept **`top_p`** from 0 to 1 for supported providers." +
						" A failure of the model provider keeps its status: a provider **4xx** is answered with the same status (**429** with **Retry-After** when the provider named a pause), a **5xx** with **502** (with the pause of a **503** that named one) and a **504** or a timeout with **504**, and the error object carries **`type: upstream_error`** and, when the provider returned a status, **`upstream_status`**; a streamed request carries the same error object in its error frame. **500** is left for failures of coddy itself.",
					"operationId": "createChatCompletion",
					"parameters": []interface{}{
						map[string]interface{}{
							"name": "X-Coddy-Session-ID", "in": "header", "required": false,
							"schema":      map[string]string{"type": "string"},
							"description": "Session id; a session that does not exist yet is created. If absent, an agent, plan or ask turn creates a session and a call to a models[].model selector is stateless: nothing is stored and no session is named.",
						},
						map[string]interface{}{
							"name": "X-Coddy-Session-Origin", "in": "header", "required": false,
							"schema":      map[string]interface{}{"type": "string", "enum": []string{"print"}},
							"description": "Where a session this request creates comes from. **`print`** marks the run of one-shot print mode (a remote **`coddy -p`** sends it), which **GET /coddy/sessions** and the session pickers leave out unless asked. Recorded only when this request creates the session, never on one that exists already; any other value is a **400**.",
						},
					},
					"requestBody": map[string]interface{}{
						"required": true,
						"content": map[string]interface{}{
							"application/json": map[string]interface{}{
								"schema": map[string]interface{}{
									"$ref": "#/components/schemas/ChatCompletionRequest",
								},
							},
						},
					},
					"responses": map[string]interface{}{
						"200": map[string]interface{}{
							"description": "Completion JSON with `usage` when provider token counts are known, or the strict OpenAI SSE stream: `chat.completion.chunk` lines only, every choice carrying `finish_reason`, exactly one of them non-null (`stop`, `length` for a turn cut by `max_turns` / `max_tokens`, `tool_calls`, or `content_filter`), an optional usage chunk, then `data: [DONE]`. A provider stream cut before its terminal event is an error, not a finished choice.",
							"headers": map[string]interface{}{
								"X-Coddy-Ignored-Params": map[string]interface{}{
									"description": "Comma-separated request output-cap fields accepted but not enforced by a codex backend (max_tokens and/or max_completion_tokens). Absent when every supplied cap is enforced.",
									"schema":      map[string]interface{}{"type": "string", "example": "max_tokens"},
								},
							},
							"content": map[string]interface{}{
								"application/json": map[string]interface{}{
									"schema": map[string]interface{}{
										"$ref": "#/components/schemas/ChatCompletionResponse",
									},
								},
								"text/event-stream": map[string]interface{}{
									"schema": map[string]interface{}{
										"type":        "string",
										"format":      "binary",
										"description": "Server-Sent Events stream of OpenAI `chat.completion.chunk` lines; no coddy-specific `event:` frames.",
									},
								},
							},
						},
						"400": openAIErrorResponseRef(),
						"404": openAIErrorResponseRef(),
						"409": openAIErrorResponseRef(),
						"413": openAIErrorResponseRef(),
						"429": openAIErrorResponseRef(),
						"500": openAIErrorResponseRef(),
						"502": openAIErrorResponseRef(),
						"504": openAIErrorResponseRef(),
					},
				},
			},
			"/v1/responses": map[string]interface{}{
				"post": map[string]interface{}{
					"summary": "Create response",
					"description": "Request bodies are limited by `httpserver.max_body_bytes` (512 MiB by default); an oversized body returns 413. Responses-style call with **`model`**, **`input`** text, optional **`stream`** (SSE). **`model`** is any **`id`** from **`GET /v1/models`**. " +
						"**409** when **X-Coddy-Session-ID** names a child session spawned by **spawn_agent**: those transcripts are read-only for every model kind, and the error names the parent session to prompt instead. " +
						"A direct completion on a session whose turn lock is already held answers **409** before changing its transcript or contacting the provider. " +
						"**`metadata.model`** applies only when **`model`** is **`agent`**, **`plan`**, or **`ask`**. **`attachments`** (workspace-relative **`path`** rows) hydrate text file bodies from session **cwd** on **`agent`** / **`plan`** / **`ask`** only; a file stored in another detected encoding (Windows-1251 and other legacy charsets) is converted to UTF-8. Every **agent**/**plan**/**ask** turn is published to the session's composer relay whatever **`stream`** is set to, so other clients can watch it live over **GET /coddy/sessions/{id}/composer-stream**; with **`stream: false`** this response body is unchanged. A session already running a turn answers **409** for both shapes. A turn started with **`stream: false`** is cancelled when its HTTP request is dropped; a streamed one keeps running. A streamed response that has produced no frame for 15s sends an SSE comment keepalive, so an idle-timeout proxy does not drop a turn whose model is answering slowly. This **`stream`** field selects the response shape for the client; **`models[].stream`** in **config.yaml** separately selects the transport coddy uses to reach the LLM." +
						" A failure of the model provider keeps its status: a provider **4xx** is answered with the same status (**429** with **Retry-After** when the provider named a pause), a **5xx** with **502** (with the pause of a **503** that named one) and a **504** or a timeout with **504**, and the error object carries **`type: upstream_error`** and, when the provider returned a status, **`upstream_status`**; a streamed request carries the same error object in its error frame. **500** is left for failures of coddy itself.",
					"operationId": "createResponse",
					"parameters": []interface{}{
						map[string]interface{}{
							"name": "X-Coddy-Swarm-Depth", "in": "header", "required": false,
							"schema":      map[string]interface{}{"type": "integer", "minimum": 1, "maximum": 2},
							"description": "Used by swarm delegation to count delegated agent turns. At depth 2 the agent cannot dispatch more work. This header does not grant authorization; omit it for ordinary requests.",
						},
						map[string]interface{}{
							"name": "X-Coddy-Session-ID", "in": "header", "required": false,
							"schema":      map[string]string{"type": "string"},
							"description": "Session id; a session that does not exist yet is created. If absent, an agent, plan or ask turn creates a session and a call to a models[].model selector is stateless: nothing is stored and no session is named.",
						},
						map[string]interface{}{
							"name": "X-Coddy-Session-Origin", "in": "header", "required": false,
							"schema":      map[string]interface{}{"type": "string", "enum": []string{"print"}},
							"description": "Where a session this request creates comes from. **`print`** marks the run of one-shot print mode (a remote **`coddy -p`** sends it), which **GET /coddy/sessions** and the session pickers leave out unless asked. Recorded only when this request creates the session, never on one that exists already; any other value is a **400**.",
						},
					},
					"requestBody": map[string]interface{}{
						"required": true,
						"content": map[string]interface{}{
							"application/json": map[string]interface{}{
								"schema": map[string]interface{}{
									"$ref": "#/components/schemas/ResponsesCreateRequest",
								},
							},
						},
					},
					"responses": map[string]interface{}{
						"200": map[string]interface{}{
							"description": "Completed JSON or streamed SSE (when **stream** is true). SSE default lines are OpenAI-style `data: { ... chat.completion.chunk ... }`. Named events: **message_patch** (`sessionUpdate: message_patch`, `messageId`, an increasing `revision` and `patches`: `append`, `replace` with Unicode code-point `[start, end)` ranges, or `clear`; clients ignore older revisions, and a transformer failure rolls back to the original text), **assistant_images** (`sessionUpdate: assistant_images`, `messageId: msg_<index>`, `images: [{name, mime_type, asset, url, preview_url?}]`; completed native image output belongs to that assistant message and is stored with session assets), **tool_call** (a call the agent behind a model of type acp ran on its own side carries `_meta.coddy.agentTool`: its title names what it works on, and nothing runs it), **tool_call_update** (a successful wallpaper_set carries `_meta.coddy.wallpaper` with kind, name, url and an id for artifacts, for a user-confirmed preview in the initiating web chat; pending calls may include `_meta.coddy.toolInputProgress.input_preview`, an optional cumulative UTF-8 prefix up to 1 KiB of an allowlisted argument such as a command, query, pattern or path; for run_evals_tool, preview_server and spawn_agent it carries description, not script code or the subagent prompt; for run_command and ssh_run_command it follows the first non-empty description or command encountered without switching during streaming. The model is instructed to put description first; after parsing, description supplies the title regardless of order. This display-only text is sent at most five times per second per call plus a final flush. Pending file-writing calls may additionally include `_meta.coddy.toolInputProgress` fields: `path`, decoded `bytes` and `lines`, raw `argumentBytes`, and a bounded draft `preview`; at most five updates per second per call plus a final flush; this never authorizes execution; a completed call that returned a picture - **read** on an image file, or an MCP tool whose result carried image blocks - carries `_meta.coddy.images` with each picture's `name`, `mime_type`, `asset`, `url` and `preview_url`), **plan**, **token_usage** (completed model-call counters: **`inputTokens`**, **`outputTokens`**, **`totalTokens`**, **`cachedInputTokens`**, and **`reasoningTokens`** - the part of the output the call spent reasoning, when the provider breaks it out; **`sessionTotals`** carries cumulative session counters when known and based on persisted statistics), **usage_update** (`used` / `size` for the current context window), **turn_progress** (the running turn's clock and generated tokens: **`startedAt`**, **`elapsedMs`**, **`outputTokens`**, **`estimated`**; the first one, sent as soon as the turn is taken and before it brings in its MCP servers and waits for its model's context window, also carries **`phase: \"preparing\"`**; then sent when the loop starts, at most once a second while a model call streams and after every call, so a client shows the elapsed time alone before the first token and the count after it), **background_wake** (the first frame of a turn nobody typed: background tasks the model started ended with their wake on (**notify_on_finish**, on by default) and the server woke the agent; **`tasks`** lists each with **`id`**, **`kind`**, **`label`**, **`agent`**, **`status`**, **`exitCode`**, **`durationMs`** and **`error`**; the turn's first message is persisted with the same tasks as **`background_wake`**, so no client shows the instruction as a user bubble, live or after a reload - the bundled UI shows nothing in its place, and the task row says **woke_agent**), **session_settings** (the session's whole settings snapshot with its **version** and the **source** of the change, whenever a setting changes during the stream: a leading settings command, the permission dialog's session switch, the model's **switch_model**; a **notice** of what changed only when the agent made the change itself - its **switch_model**, a skill's frontmatter), **session_goal** (the session goal whenever it changes during the stream - set by **/goal**, checked by the supervisor, continued, paused, cleared: **`{goal, version, notice}`** in the shape of **GET /coddy/sessions/{id}/goal**), **goal_turn** (the first frame of a turn the session supervisor started - **`kind`** kickoff, continue, recover, resume or wrapup, **`index`** of **`limit`**, **`objective`**, **`reason`**, **`remaining`**; the turn's first message is persisted with the same marker as **`goal_turn`**, so a client shows a one-line row instead of the instruction text the model reads), **`coddy_meta`** (effective **`metadata`** map last; for agent/plan/ask turns it also carries **`stop_reason`** - `end_turn`, `cancelled`, `max_turns`, ... - so remote clients recover the ACP stop reason, and **`settings_only`** `\"true\"` when the prompt was settings commands only and no turn ran: the notices were the answer, and the transcript keeps nothing of the exchange), then **`[DONE]`**.",
							"content": map[string]interface{}{
								"application/json": map[string]interface{}{
									"schema": map[string]interface{}{
										"$ref": "#/components/schemas/ResponsesCreateResponse",
									},
								},
								"text/event-stream": map[string]interface{}{
									"schema": map[string]interface{}{
										"type":        "string",
										"format":      "binary",
										"description": "SSE including optional `event:` lines",
									},
								},
							},
						},
						"400": openAIErrorResponseRef(),
						"404": openAIErrorResponseRef(),
						"409": openAIErrorResponseRef(),
						"413": openAIErrorResponseRef(),
						"429": openAIErrorResponseRef(),
						"500": openAIErrorResponseRef(),
						"502": openAIErrorResponseRef(),
						"504": openAIErrorResponseRef(),
					},
				},
			},
			"/v1/responses/{id}": map[string]interface{}{
				"get": map[string]interface{}{
					"summary":     "Get response/session by id (MVP)",
					"description": "Returns metadata when **id** is an active session id in this process.",
					"operationId": "getResponse",
					"parameters": []interface{}{
						map[string]interface{}{
							"name": "id", "in": "path", "required": true,
							"schema":      map[string]string{"type": "string"},
							"description": "Session id (same as stored server-side for the conversation).",
						},
					},
					"responses": map[string]interface{}{
						"200": map[string]interface{}{
							"description": "Response metadata",
							"content": map[string]interface{}{
								"application/json": map[string]interface{}{
									"schema": map[string]interface{}{
										"$ref": "#/components/schemas/ResponsesGetResponse",
									},
								},
							},
						},
						"404": openAIErrorResponseRef(),
					},
				},
			},
			"/coddy/sessions": map[string]interface{}{
				"get": map[string]interface{}{
					"summary": "List persisted chat sessions",
					"description": "Rows are ordered by **session.json** **updatedAt** (newest first), then **id** when timestamps tie. " +
						"The envelope's **active_count** is the global number of eligible active parent conversations in History's normal scope (not the page or active filters). Each parent counts once when its own turn is active or it has a running background process or subagent. Archived sessions, scheduler job sessions with their runs and print runs with their children are excluded. " +
						"**updatedAt** advances when session state is persisted (messages, titles, etc.); loading a snapshot into memory for HTTP does not rewrite it. " +
						"Bundles created for **scheduler runs** (cron or manual) carry **schedulerRun** metadata and are **hidden** from this list unless **include_scheduler=true**. " +
						"Only root conversations are listed. Child sessions of subagent runs (**subagentRun** metadata, stored inside the parent's bundle) never become rows; the listing does not enumerate **subagents/** directories. " +
						"The runs of one-shot print mode (**`coddy -p`**, **origin** **`print`**) are hidden unless **include_print=true** or **origin=print**, and the children they spawned with them. " +
						"Sessions the operator **archived** are hidden unless **archived** says otherwise, and a row carries **tags**, **archived** / **archivedAt**, **origin** and **pinned** / **pinnedAt** when it has them. " +
						"A session that holds no message - opened and left without a prompt - is not listed unless it is pinned or has an active turn or running background work; the **all** and **archived** scopes of **POST /coddy/sessions/bulk-delete** still remove it. " +
						"A **pinned** session leads the listing whatever **sort** says - a pin that worked in one order only would not be one - and the pins are ordered among themselves by **pinnedRank**, the order the operator dragged them into, newest pin first until one is dragged. " +
						"A row inside a git checkout also carries **repoRoot**, the main checkout path shared by its worktrees, so clients can group conversations by project. " +
						"**sort** and **order** replace the default ordering; they are applied to the whole filtered listing before paging, so page two of a sorted listing continues page one.",
					"parameters": append(coddyPagingParams(), map[string]any{"name": "workspace_tab", "in": "query", "schema": map[string]string{"type": "string"}, "description": "Filter by extension ID/tab ID before pagination."}, map[string]interface{}{
						"name":   "cwd",
						"in":     "query",
						"schema": map[string]string{"type": "string"},
						"description": "Only the sessions of this workspace (an absolute path). The path names a folder rather than a string: it is cleaned, symlinks are resolved, and Windows and macOS compare case-insensitively, " +
							"so a session the console stored under the logical path of a symlinked checkout is listed for the physical path an editor sends. Sessions of a parent or a child folder are not included.",
					}, map[string]interface{}{
						"name":        "include_scheduler",
						"in":          "query",
						"schema":      map[string]string{"type": "boolean"},
						"description": "When true, include scheduler-run session directories in the list.",
					}, map[string]interface{}{
						"name":        "include_print",
						"in":          "query",
						"schema":      map[string]string{"type": "boolean"},
						"description": "When true, include the runs of one-shot print mode (**`coddy -p`**, **origin** **`print`**), which the default listing leaves out like scheduler runs and subagent children.",
					}, map[string]interface{}{
						"name":        "archived",
						"in":          "query",
						"schema":      map[string]interface{}{"type": "string", "enum": []string{"exclude", "only", "all"}},
						"description": "Which side of the archive to list: **`exclude`** (the default, the working list), **`only`** (the archive) or **`all`**. An unknown value is a **400** rather than a silent default.",
					}, map[string]interface{}{
						"name":   "tags",
						"in":     "query",
						"schema": map[string]string{"type": "string"},
						"description": "Comma separated tags; a session is kept when it carries **any** of them. Values are normalized the same way stored tags are (lower case, inner whitespace as a hyphen), " +
							"so **`Backend`** finds what was stored as **`backend`**.",
					}, map[string]interface{}{
						"name":   "origin",
						"in":     "query",
						"schema": map[string]interface{}{"type": "string", "enum": []string{"local", "gateway", "print"}},
						"description": "Keeps the sessions of one surface: **`local`** for the ones a person opened on this host, **`gateway`** for the chats a messenger gateway is holding, **`print`** for the runs of one-shot print mode (it lists them without **include_print**; **`local`** never does). " +
							"Omit it for every surface but print runs. A row a gateway started carries **`origin`** (**`gateway:telegram`**), a print run **`print`**, written once by the surface that created the session. An unknown value is a **400**.",
					}, map[string]interface{}{
						"name":   "sort",
						"in":     "query",
						"schema": map[string]interface{}{"type": "string", "enum": []string{"updated", "created", "title", "messages", "tokens"}},
						"description": "The column the listing is ordered by; **`updated`** by default. A session the column says nothing about (no creation stamp, no title) sorts **last in both directions**, and ties break by id so paging is stable. " +
							"**`tokens`** reads each bundle's **stats.json**, so it costs one extra small file read per session and only when it is the column asked for. An unknown key is a **400**.",
					}, map[string]interface{}{
						"name":        "order",
						"in":          "query",
						"schema":      map[string]interface{}{"type": "string", "enum": []string{"desc", "asc"}},
						"description": "Direction of **sort**; **`desc`** by default. An unknown value is a **400**.",
					}, map[string]interface{}{
						"name":        "include_groups",
						"in":          "query",
						"schema":      map[string]string{"type": "boolean"},
						"description": "Include grouping fields for unpinned matches after this page without changing the order, limit or cursor.",
					}, map[string]interface{}{
						"name":        "group_since",
						"in":          "query",
						"schema":      map[string]interface{}{"type": "array", "maxItems": 4, "items": map[string]string{"type": "integer", "format": "int64"}},
						"description": "With include_groups=true, repeat up to four times for date group boundaries in Unix seconds (inclusive).",
					}, map[string]interface{}{
						"name":   "include_activity",
						"in":     "query",
						"schema": map[string]string{"type": "boolean"},
						"description": "When true, each session row includes **turnActive**, **activitySeq**, **readActivitySeq**, **lastErrorSeq**, **unreadComplete**, **permissionPending**, **questionPending** and **backgroundRunning** for composer UI. **turnActive** describes only the session's own turn. **questionPending** is process-local: it is reported only by the Coddy server process that owns the interactive wait. " +
							"**backgroundRunning** is how many of the session's background processes and delegated subagent runs are still in flight - detached work outlives the turn that started it, so it can be above zero while **turnActive** is false. " +
							"System tasks (the runtime's own children) and finished tasks are not counted.",
					}, map[string]interface{}{
						"name":   "include_stats",
						"in":     "query",
						"schema": map[string]string{"type": "boolean"},
						"description": "When true, each row also carries what the session management table renders: **messageCount** (persisted transcript rows of every role), **tokenUsage** " +
							"(**`{inputTokens, outputTokens, totalTokens}`** from the bundle's **stats.json**; null when usage is explicitly unknown, an object with zeroes when known to be zero or when no stats are available), **createdAt** and **model**. " +
							"**createdAt** is omitted for a bundle stored before the field existed - the moment it was started is not recoverable and is not invented - and **model** is omitted for a session " +
							"that never overrode **`agent.model`**, so a client renders those as unknown rather than as a value. Each row costs one extra small file read.",
					}),
					"responses": map[string]interface{}{
						"200": map[string]interface{}{
							"description": "Paged session identifiers with a global count of active parent conversations",
							"content": map[string]interface{}{
								"application/json": map[string]interface{}{
									"schema": map[string]interface{}{
										"type": "object",
										"properties": map[string]interface{}{
											"object": map[string]string{"type": "string"},
											"sessions": map[string]interface{}{"type": "array", "items": map[string]interface{}{
												"type": "object",
												"properties": map[string]interface{}{
													"workspaceTab":       map[string]string{"type": "string", "description": "Extension ID/tab ID."},
													"workspaceGroupName": map[string]interface{}{"type": "string", "description": "Name of the session project, including a project with only the primary folder."},
													"workspaceGroupId":   map[string]interface{}{"type": "string", "description": "Stable identity of the session's workspace group snapshot."},
													"tokenUsage": map[string]interface{}{
														"type": "object", "nullable": true,
														"description": "Present with include_stats=true; null when usage is explicitly unknown. Known zero and missing stats are represented by zero counters.",
														"properties": map[string]interface{}{
															"inputTokens":  map[string]interface{}{"type": "integer"},
															"outputTokens": map[string]interface{}{"type": "integer"},
															"totalTokens":  map[string]interface{}{"type": "integer"},
														},
														"required": []string{"inputTokens", "outputTokens", "totalTokens"},
													},
												},
											}},
											"groupHints": map[string]interface{}{
												"type":        "array",
												"description": "With include_groups=true and hasMore=true, grouping fields from the last unpinned match per folder, tag and date range within each project. One match can cover multiple groups.",
												"items": map[string]interface{}{
													"type":     "object",
													"required": []string{"id"},
													"properties": map[string]interface{}{
														"id":                 map[string]string{"type": "string"},
														"cwd":                map[string]string{"type": "string"},
														"repoRoot":           map[string]string{"type": "string"},
														"workspaceGroupId":   map[string]string{"type": "string"},
														"workspaceGroupName": map[string]string{"type": "string"},
														"updatedAt":          map[string]string{"type": "string"},
														"tags":               map[string]interface{}{"type": "array", "items": map[string]string{"type": "string"}},
													},
												},
											},
											"nextCursor":   map[string]interface{}{"type": "string", "nullable": true},
											"hasMore":      map[string]string{"type": "boolean"},
											"active_count": map[string]string{"type": "integer", "minimum": "0", "description": "Eligible active parent conversations in the normal History scope, each counted once for its own active turn or any running background process or subagent, independent of pagination and filters."},
										},
									},
								},
							},
						},
						"400": errorResponseRef(),
						"503": errorResponseRef(),
					},
				},
			},
			"/coddy/dashboard": map[string]interface{}{
				"get": map[string]interface{}{
					"summary": "The session dashboard of this server",
					"description": "One card per root conversation of this server, each with the status it is in: **waiting** (a permission or a question prompt holds it), **working** (its own turn runs), **background** (its own turn is not active and work it started is still in flight - a background process or a delegated subagent run, nested ones counted under the root - or a finished run's automatic continuation is on its way to resume the session), **error** (its latest outcome failed and nothing runs there now) or **idle** (finished). A waiting session wins over every other state its open turn or its work would give it, and a running turn stays in **working** even when background work also runs. " +
						"Statuses come in that order, and inside one status rows are newest first by **updatedAt**; on the dashboard screen **working** and **background** share the Working column - the status says which of the two a card is in. Only the **idle** rows are cut, at **dashboard.idle_window_hours** of this server's configuration (default 24): a failure stays until a later successful turn clears it, as in History. " +
						"Optional **all=true** (or **1**) returns every eligible row from one scan in a single answer, ignoring **limit** and **cursor**, with **nextCursor** null and **hasMore** false; the dashboard screen reads the board this way so its columns cannot shift under it while it reads. " +
						"Without it rows are paged like **GET /coddy/sessions**: **limit** (capped at 100) and a numeric **cursor** offset, with **nextCursor** (null on the last page) and **hasMore** in the answer. The columns are sorted before paging, so every eligible session beyond the idle window stays reachable page by page rather than silently disappearing; offsets are not a snapshot when sessions change between requests. " +
						"Like **GET /coddy/sessions**, only root conversations are listed - subagent children never become rows - and a conversation nobody wrote in is left out unless it is pinned, something runs there or a continuation is on its way to it. " +
						"A row carries **gitBranch** when the session working directory is in a checkout with HEAD on a readable local branch. It is omitted outside Git, with detached HEAD, or when the branch cannot be read. " +
						"A row carries **model** when the session overrode the default, **todoDone** / **todoTotal** when its todo checklist has entries, **workMs** for how long this session's own turns have run (the clocks they left, plus the turn this process is still running), **tasksRunning** / **tasksTotal** for background tasks as the session header counts them (this session's own, system tasks left out, finished ones in the total), **turnStartedAt** / **turnElapsedMs** while this process runs its turn, and **unread** when its activity is newer than the reader's cursor. " +
						"**turnActive** describes only the session's own turn, and **backgroundRunning** only the tasks actually in flight - running background work, a child's included, folded into this root - so it reads zero while a finished run's result is being handed back to the session, the gap the **background** status still covers. " +
						"The dashboard is per server: a client attached to another node reads that node's sessions, and nothing is aggregated across a swarm. Provider limits are not part of this answer; they are served by the providers usage route and read on demand.",
					"parameters": []interface{}{
						map[string]interface{}{
							"name":        "limit",
							"in":          "query",
							"schema":      map[string]string{"type": "integer"},
							"description": "How many rows the answer carries, capped at 100. The columns are sorted before the limit applies, so a smaller page keeps the sessions that need the reader most.",
						},
						map[string]interface{}{
							"name":        "cursor",
							"in":          "query",
							"schema":      map[string]string{"type": "integer"},
							"description": "Numeric offset from a previous answer's **nextCursor**, to read the next page of the sorted columns.",
						},
						map[string]interface{}{
							"name":        "all",
							"in":          "query",
							"schema":      map[string]string{"type": "string"},
							"description": "Return every eligible row in one answer (accepts **true** or **1**), ignoring **limit** and **cursor**; the dashboard board reads the whole snapshot this way. Paginated clients keep using **limit** and **cursor**.",
						},
					},
					"responses": map[string]interface{}{
						"200": map[string]interface{}{
							"description": "The sessions of this server in their columns",
							"content": map[string]interface{}{
								"application/json": map[string]interface{}{
									"schema": map[string]interface{}{
										"type": "object",
										"properties": map[string]interface{}{
											"object":          map[string]string{"type": "string"},
											"generatedAt":     map[string]string{"type": "string"},
											"activeCount":     map[string]string{"type": "integer"},
											"idleWindowHours": map[string]string{"type": "integer"},
											"nextCursor":      map[string]interface{}{"type": "string", "nullable": true},
											"hasMore":         map[string]string{"type": "boolean"},
											"sessions": map[string]interface{}{
												"type": "array",
												"items": map[string]interface{}{
													"type": "object",
													"properties": map[string]interface{}{
														"id":                map[string]string{"type": "string"},
														"status":            map[string]interface{}{"type": "string", "enum": []string{"waiting", "working", "background", "error", "idle"}},
														"title":             map[string]string{"type": "string"},
														"model":             map[string]string{"type": "string"},
														"cwd":               map[string]string{"type": "string"},
														"repoRoot":          map[string]string{"type": "string"},
														"gitBranch":         map[string]string{"type": "string"},
														"updatedAt":         map[string]string{"type": "string"},
														"turnStartedAt":     map[string]string{"type": "string"},
														"turnElapsedMs":     map[string]string{"type": "integer"},
														"workMs":            map[string]string{"type": "integer"},
														"todoDone":          map[string]string{"type": "integer"},
														"todoTotal":         map[string]string{"type": "integer"},
														"tasksRunning":      map[string]string{"type": "integer"},
														"tasksTotal":        map[string]string{"type": "integer"},
														"unread":            map[string]string{"type": "boolean"},
														"pinned":            map[string]string{"type": "boolean"},
														"turnActive":        map[string]string{"type": "boolean"},
														"backgroundRunning": map[string]string{"type": "integer"},
														"permissionPending": map[string]string{"type": "boolean"},
														"questionPending":   map[string]string{"type": "boolean"},
													},
												},
											},
										},
									},
								},
							},
						},
					},
				},
			},
			"/coddy/sessions/pins/reorder": map[string]interface{}{
				"post": map[string]interface{}{
					"summary": "Write the order of the pinned sessions",
					"description": "Rewrites **pinnedRank** across the pinned sessions so they list in the order given. The **whole** order is sent, not the id that moved: a list rewritten from what the client was looking at cannot interleave with a concurrent change into an order nobody asked for. " +
						"Every id is checked before anything is written - it must be a valid id, name a stored session, be **pinned**, and appear once - so a refused request leaves every pin exactly where it was. " +
						"A session pinned afterwards goes **above** them all; unpinning forgets the placement, so pinning again is a new pin rather than a return to an old seat.",
					"operationId": "coddySessionPinsReorder",
					"requestBody": map[string]interface{}{
						"required": true,
						"content": map[string]interface{}{
							"application/json": map[string]interface{}{
								"schema": map[string]interface{}{
									"type": "object",
									"properties": map[string]interface{}{
										"ids": map[string]interface{}{
											"type":        "array",
											"items":       map[string]string{"type": "string"},
											"description": "The pinned session ids, top first.",
										},
									},
									"required": []string{"ids"},
								},
							},
						},
					},
					"responses": map[string]interface{}{
						"200": map[string]interface{}{"description": "The order that was written"},
						"400": errorResponseRef(),
						"503": errorResponseRef(),
					},
				},
			},
			"/coddy/sessions/bulk-delete": map[string]interface{}{
				"post": map[string]interface{}{
					"summary": "Delete many sessions in one request",
					"description": "Removes several session trees with the same semantics as **DELETE /coddy/sessions/{id}** applied to each id: background tasks and subagent children stopped, bundles removed deepest first. " +
						"The body names either an explicit **ids** list, **scope** **`all`**, or **scope** **`archived`**, either of the two scopes with an optional **except** list of ids to keep. The scopes are resolved on the server against the session listing " +
						"(scheduler runs excluded, subagent children going with their parents), so they mean the whole stored history rather than the page a client happens to have loaded. " +
						"**`all`** reaches into the archive as well - a scope that left sessions behind because they were put aside would not be the whole history - while **`archived`** empties the archive and touches nothing else. " +
						"An **except** entry is a promise that the session survives, so it is checked before anything is removed: a malformed id, or one with no bundle on disk, is a **400** and nothing is deleted - a misspelt exception would otherwise turn *keep this one* into *delete everything*. " +
						"Sparing a session spares its **ancestors** too, because the delete takes a whole tree: excepting a child keeps the parent it hangs from, which the listing names and the child does not. **except** is refused beside an **ids** list, where nothing would consult it. " +
						"One id that cannot be removed does not abandon the rest: every id is attempted and the answer lists **deleted** and **failed** separately, so a table can drop the rows that went and keep the others with their reason. " +
						"A **failed** entry carries the retryable conflict verbatim (a turn that would not settle, an unstable tree) and a generic **`delete failed`** for anything else, which is logged rather than returned. " +
						"A duplicate id is deleted once, and an id with no bundle on disk counts as deleted, exactly as the single-session route answers **200** for it.",
					"operationId": "coddySessionsBulkDelete",
					"requestBody": map[string]interface{}{
						"required": true,
						"content": map[string]interface{}{
							"application/json": map[string]interface{}{
								"schema": map[string]interface{}{
									"type": "object",
									"properties": map[string]interface{}{
										"scope": map[string]interface{}{
											"type":        "string",
											"enum":        []string{"ids", "all", "archived"},
											"description": "**`ids`** (the default) deletes exactly the **ids** list; **`all`** deletes every stored session minus **except**, the archive included; **`archived`** deletes only the sessions in the archive.",
										},

										"ids": map[string]interface{}{
											"type":        "array",
											"items":       map[string]string{"type": "string"},
											"description": "Session ids to remove. Required and non-empty for scope **`ids`**; rejected together with scope **`all`** or **`archived`**.",
										},
										"except": map[string]interface{}{
											"type":        "array",
											"items":       map[string]string{"type": "string"},
											"description": "Session ids to keep, for the **`all`** and **`archived`** scopes only (a **400** beside an **ids** list). Each one must be a valid id **and** name a stored bundle, or the whole request is a **400** and nothing is removed. Keeping a session keeps its ancestors as well.",
										},
									},
								},
							},
						},
					},
					"responses": map[string]interface{}{
						"200": map[string]interface{}{
							"description": "What went and what stayed",
							"content": map[string]interface{}{
								"application/json": map[string]interface{}{
									"schema": map[string]interface{}{
										"type": "object",
										"properties": map[string]interface{}{
											"object":    map[string]string{"type": "string", "example": "coddy.sessions_bulk_deleted"},
											"requested": map[string]string{"type": "integer"},
											"deleted": map[string]interface{}{
												"type":  "array",
												"items": map[string]string{"type": "string"},
											},
											"failed": map[string]interface{}{
												"type": "array",
												"items": map[string]interface{}{
													"type": "object",
													"properties": map[string]interface{}{
														"id":    map[string]string{"type": "string"},
														"error": map[string]string{"type": "string"},
													},
												},
											},
										},
									},
								},
							},
						},
						"400": errorResponseRef(),
						"500": errorResponseRef(),
						"503": errorResponseRef(),
					},
				},
			},
			"/coddy/describe": map[string]interface{}{
				"post": map[string]interface{}{
					"summary": "Generate a short text description",
					"description": "Accepts arbitrary text and returns a short phrase describing what it is about, plus the **tags** the model proposed for filing the conversation. " +
						"The tags ride on the call that already names a new chat, so a session is filed without a second request to the model; a model that ignores the instruction answers the phrase alone and **tags** is empty. " +
						"Every text is asked about, however short: a first message of two words is the one that needs the labels most, and echoing it back would leave the shortest conversations unfiled. " +
						"A **/name** word that names a skill or a built-in action of the workspace is described to the model (the catalog row of that command), so a first message such as **/rpa-init** is named by what the command does; a phrase that is only a command name is not taken as the title, which falls back to the user's own words around the command, or to the command as typed when it was typed alone. " +
						"Settings commands at the start of the text (**/model**, **/plan**, ...) are taken off it; a text made of nothing else names nothing and answers an empty **short** without asking the model. " +
						"The workspace is the session in **X-Coddy-Session-ID** when the server holds it, else the folder in **cwd**, else the server's default; an unknown session or an unusable folder falls back instead of failing the call. " +
						"A configured /model command at the start of text, including --once, takes precedence over the optional model field; a turn-scoped model takes precedence over a session-scoped one. The server builds a provider for the chosen model, falling back to the session's effective model and then the server default if it cannot build one. A Complete error does not trigger a retry with another provider. An ACP model is replaced by the first configured non-ACP model.",
					"operationId": "coddyDescribe",
					"parameters": []interface{}{
						map[string]interface{}{
							"name": "X-Coddy-Session-ID", "in": "header", "required": false,
							"schema":      map[string]string{"type": "string"},
							"description": "Session whose workspace supplies the command catalog. Ignored when the server does not hold the session.",
						},
						map[string]interface{}{
							"name": "cwd", "in": "query", "required": false,
							"schema": map[string]string{"type": "string"},
							"description": "Absolute path of the folder whose command catalog is read when no session is behind the request: the folder a new chat picked before its session exists. " +
								"A relative path or a missing folder falls back to the server's default workspace.",
						},
					},
					"requestBody": map[string]interface{}{
						"required": true,
						"content": map[string]interface{}{
							"application/json": map[string]interface{}{
								"schema": map[string]interface{}{
									"type": "object",
									"properties": map[string]interface{}{
										"text":  map[string]string{"type": "string"},
										"model": map[string]string{"type": "string", "description": "Optional configured model for naming."},
									},
									"required": []string{"text"},
								},
							},
						},
					},
					"responses": map[string]interface{}{
						"200": map[string]interface{}{
							"description": "Description payload",
							"content": map[string]interface{}{
								"application/json": map[string]interface{}{
									"schema": map[string]interface{}{
										"type": "object",
										"properties": map[string]interface{}{
											"object": map[string]string{"type": "string", "example": "coddy.describe"},
											"short": map[string]interface{}{
												"type":        "string",
												"description": "The phrase that names the text; empty when the text was only settings commands.",
											},
											"tags": map[string]interface{}{
												"type":        "array",
												"items":       map[string]string{"type": "string"},
												"description": "Normalized topic labels, empty when the model proposed none.",
											},
										},
										"required": []string{"object", "short"},
									},
								},
							},
						},
						"400": errorResponseRef(),
						"502": errorResponseRef(),
						"503": errorResponseRef(),
					},
				},
			},
			"/coddy/enhance-prompt": map[string]interface{}{
				"post": map[string]interface{}{
					"summary": "Improve a draft prompt",
					"description": "Rewrites a user's draft prompt into a clearer, more specific, and more effective prompt. The draft is treated only as source text to improve, never as a request to answer. " +
						"The rewrite uses the model selected by the session in **X-Coddy-Session-ID**. Without a usable session, it falls back to **`agent.model`**, then the first chat-capable **`models[]`** row. " +
						"Unknown or invalid session ids fall back without creating a session. Returns **503** when no model is configured.",
					"operationId": "coddyEnhancePrompt",
					"parameters": []interface{}{
						map[string]interface{}{
							"name": "X-Coddy-Session-ID", "in": "header", "required": false,
							"schema":      map[string]string{"type": "string"},
							"description": "Existing session id, used to select the rewrite model.",
						},
					},
					"requestBody": map[string]interface{}{
						"required": true,
						"content": map[string]interface{}{
							"application/json": map[string]interface{}{
								"schema": map[string]interface{}{
									"type": "object",
									"properties": map[string]interface{}{
										"text": map[string]string{"type": "string"},
									},
									"required": []string{"text"},
								},
							},
						},
					},
					"responses": map[string]interface{}{
						"200": map[string]interface{}{
							"description": "Enhanced prompt payload",
							"content": map[string]interface{}{
								"application/json": map[string]interface{}{
									"schema": map[string]interface{}{
										"type": "object",
										"properties": map[string]interface{}{
											"object": map[string]string{"type": "string", "example": "coddy.enhance_prompt"},
											"text":   map[string]string{"type": "string"},
										},
										"required": []string{"object", "text"},
									},
								},
							},
						},
						"400": errorResponseRef(),
						"502": errorResponseRef(),
						"503": errorResponseRef(),
					},
				},
			},
			"/coddy/slash-commands": map[string]interface{}{
				"get": map[string]interface{}{
					"summary": "List slash commands from skills (paginated)",
					"description": "Returns skill-derived slash command **`name`** and **`description`** rows sorted by name. " +
						"**`page`** (1-based) and **`page_size`** (1 to 200) are required. Optional **`prefix`** filters by case-insensitive name prefix. " +
						"When **X-Coddy-Session-ID** names a session (a persisted one is loaded on demand), listing uses that session **cwd** when resolving **`${CWD}`** in configured skill directories; otherwise the folder in **`cwd`** applies (a new chat's picked folder), else the server default cwd.",
					"operationId": "listSlashCommands",
					"parameters": []interface{}{
						map[string]interface{}{
							"name": "X-Coddy-Session-ID", "in": "header", "required": false,
							"schema":      map[string]string{"type": "string"},
							"description": "Optional session whose cwd scopes skill path expansion.",
						},
						listingCWDParam(),
						map[string]interface{}{
							"name": "page", "in": "query", "required": true,
							"schema":      map[string]interface{}{"type": "integer", "minimum": 1},
							"description": "Page index (1-based).",
						},
						map[string]interface{}{
							"name": "page_size", "in": "query", "required": true,
							"schema": map[string]interface{}{
								"type": "integer", "minimum": 1, "maximum": 200,
							},
							"description": "Rows per page.",
						},
						map[string]interface{}{
							"name": "prefix", "in": "query", "required": false,
							"schema":      map[string]string{"type": "string"},
							"description": "Case-insensitive name prefix.",
						},
						slashSearchParam(),
					},
					"responses": map[string]interface{}{
						"200": map[string]interface{}{
							"description": "Paged slash command rows",
							"content": map[string]interface{}{
								"application/json": map[string]interface{}{
									"schema": map[string]interface{}{
										"$ref": "#/components/schemas/CoddySlashCommandsPage",
									},
								},
							},
						},
						"400": errorResponseRef(),
						"404": errorResponseRef(),
						"500": errorResponseRef(),
					},
				},
			},
			"/coddy/commands": map[string]interface{}{
				"get": map[string]interface{}{
					"summary":     "List built-in slash commands",
					"description": "Returns the built-in commands that run without an LLM turn, so the composer can show a **Commands** group alongside skills: the settings commands first (**`/model`**, **`/reasoning`**, **`/think`**, **`/nothink`**, **`/agent`**, **`/plan`**, **`/ask`**, **`/permissions`**; **kind** **setting**, with the **setting** they change, an argument **hint**, **aliases**, the **choices** of their argument for the session named by **X-Coddy-Session-ID** or the fixed **value** a command without one sets), then the deterministic actions (**`/compact`** only while **`compaction.enable`** is true, **`/goal`**, **`/export`**, **`/plugin`**; **kind** **action**). **duringTurn** says a command may be sent while a turn runs. Optional **`prefix`** filters by case-insensitive name prefix. These are intentionally not part of **`/coddy/slash-commands`** (skills only).",
					"operationId": "listBuiltinCommands",
					"parameters": []interface{}{
						map[string]interface{}{
							"name": "prefix", "in": "query", "required": false,
							"schema":      map[string]string{"type": "string"},
							"description": "Case-insensitive name prefix.",
						},
						slashSearchParam(),
					},
					"responses": map[string]interface{}{
						"200": map[string]interface{}{
							"description": "Built-in command rows",
							"content": map[string]interface{}{
								"application/json": map[string]interface{}{
									"schema": map[string]interface{}{
										"type": "object",
										"properties": map[string]interface{}{
											"object": map[string]string{"type": "string"},
											"items": map[string]interface{}{
												"type": "array",
												"items": map[string]interface{}{
													"type": "object",
													"properties": map[string]interface{}{
														"name":        map[string]string{"type": "string"},
														"description": map[string]string{"type": "string"},
														"kind":        map[string]interface{}{"type": "string", "enum": []string{"setting", "action"}},
														"setting":     map[string]interface{}{"type": "string", "enum": []string{"model", "reasoning", "toolset", "mode", "permission_mode"}},
														"hint":        map[string]string{"type": "string"},
														"aliases":     map[string]interface{}{"type": "array", "items": map[string]string{"type": "string"}},
														"choices":     map[string]interface{}{"type": "array", "items": map[string]string{"type": "string"}},
														"value":       map[string]string{"type": "string"},
														"duringTurn":  map[string]string{"type": "boolean"},
													},
												},
											},
										},
									},
								},
							},
						},
					},
				},
			},
			"/coddy/workspace/files": map[string]interface{}{
				"get": map[string]interface{}{
					"summary": "List workspace files under session cwd (paginated)",
					"description": "**`page`** (1-based) and **`page_size`** (1 to 200) are required. **Case-insensitive** **`prefix`** substring filter over **`path_rel`** (non-empty substring required; omit or blank **`prefix`** yields an empty **`items`** page without scanning). " +
						"Optional **`dirs=true`** adds **`kind`** **`dir`** rows with **`path_rel`** ending in **`/`** for navigation-only rows. Responses are sorted **`path_rel`** ascending. Paths never escape session **cwd**.",
					"operationId": "listWorkspaceFiles",
					"parameters": []interface{}{
						map[string]interface{}{
							"name": "X-Coddy-Session-ID", "in": "header", "required": false,
							"schema":      map[string]string{"type": "string"},
							"description": "Session whose **cwd** is the listing root.",
						},
						map[string]interface{}{
							"name": "page", "in": "query", "required": true,
							"schema":      map[string]interface{}{"type": "integer", "minimum": 1},
							"description": "Page index (1-based).",
						},
						map[string]interface{}{
							"name": "page_size", "in": "query", "required": true,
							"schema": map[string]interface{}{
								"type": "integer", "minimum": 1, "maximum": 200,
							},
							"description": "Rows per page.",
						},
						map[string]interface{}{
							"name": "prefix", "in": "query", "required": false,
							"schema":      map[string]string{"type": "string"},
							"description": "Case-insensitive substring filter applied to **`path_rel`**. When empty, **`items`** is empty.",
						},
						map[string]interface{}{
							"name": "dirs", "in": "query", "required": false,
							"schema": map[string]interface{}{
								"type": "string",
								"enum": []interface{}{"", "true", "false", "1", "0", "yes"},
							},
							"description": "Include directory rows (**`dirs=true`** / **`yes`**). File-only attachments still require non-folder paths.",
						},
					},
					"responses": map[string]interface{}{
						"200": map[string]interface{}{
							"description": "Paged workspace file rows relative to cwd",
							"content": map[string]interface{}{
								"application/json": map[string]interface{}{
									"schema": map[string]interface{}{
										"$ref": "#/components/schemas/CoddyWorkspaceFilesPage",
									},
								},
							},
						},
						"400": errorResponseRef(),
						"404": errorResponseRef(),
						"500": errorResponseRef(),
					},
				},
			},
			"/coddy/docs": map[string]interface{}{
				"get": map[string]interface{}{
					"summary": "Contents of the built-in documentation",
					"description": "Every group of **`docs/nav.yaml`** with its pages, as this binary carries them: the documentation is embedded at build time, so **`version`** is the binary's and no page is fetched from a site. " +
						"A page's **`slug`** is its path under **`docs/`** without **`.md`**, the same address as **`https://coddy.dev/docs/<slug>`** and **`@coddy:<slug>`**. Pages the map keeps outside **`docs/`** (the contributing guide, the design contract, the agent notes) are not carried. " +
						"The documentation exists in English and Russian (**`docs/ru/`**); **`lang`** picks the language, and the response says which one it is.",
					"operationId": "getDocsContents",
					"parameters": []interface{}{
						map[string]interface{}{
							"name": "lang", "in": "query", "required": false,
							"schema":      map[string]string{"type": "string", "example": "ru"},
							"description": "The language of the documentation, any spelling of a locale (**`ru`**, **`ru-RU`**, **`ru_RU.UTF-8`**): **`en`** or **`ru`**. Omitted, or a language the documentation is not translated into, is English.",
						},
					},
					"responses": map[string]interface{}{
						"200": jsonSchemaResponse("The contents", "#/components/schemas/CoddyDocs"),
						"500": errorResponseRef(),
					},
				},
			},
			"/coddy/docs/page": map[string]interface{}{
				"get": map[string]interface{}{
					"summary": "One page of the built-in documentation",
					"description": "The page **`ref`** names, whole, with its headings and its neighbours in map order. **`ref`** takes a slug (**`features/mentions`**), the file path with or without **`docs/`** and **`.md`**, a **`coddy:`** link, an **`@coddy:`** mention, a **`coddy.dev/docs`** address, a file name only one page has, or a title; a **`#section`** is returned as **`anchor`** for the reader to scroll to. " +
						"In **`markdown`** a link to another page is written **`coddy:<slug>#<anchor>`**, and an image or a repository file is an address on GitHub at the release the binary was built from (**`main`** for a development build). " +
						"A section has one anchor in every language, the one GitHub gives its English heading: a Russian page answers to it (and to the anchor of its Russian heading, which **`ref`** may name as well), and its **`headings`** carry the Russian text under the shared **`anchor`**. **`lang`** of the response is the language of the page's text: English for a page the translation lacks.",
					"operationId": "getDocsPage",
					"parameters": []interface{}{
						map[string]interface{}{
							"name": "ref", "in": "query", "required": true,
							"schema":      map[string]string{"type": "string"},
							"description": "The page, optionally with **`#section`**.",
						},
						map[string]interface{}{
							"name": "lang", "in": "query", "required": false,
							"schema":      map[string]string{"type": "string", "example": "ru"},
							"description": "The language of the documentation, any spelling of a locale (**`ru`**, **`ru-RU`**, **`ru_RU.UTF-8`**): **`en`** or **`ru`**. Omitted, or a language the documentation is not translated into, is English.",
						},
					},
					"responses": map[string]interface{}{
						"200": jsonSchemaResponse("The page", "#/components/schemas/CoddyDocsPage"),
						"400": errorResponseRef(),
						"404": errorResponseRef(),
						"500": errorResponseRef(),
					},
				},
			},
			"/coddy/docs/search": map[string]interface{}{
				"get": map[string]interface{}{
					"summary": "Search the built-in documentation",
					"description": "Sections of the documentation in **`lang`** ranked against **`q`** with BM25 over the page title, the section heading and the text (the title and the heading weigh more). Words match case-insensitively after stemming (a light English one, the Snowball stemmer for Russian words, **ё** read as **е**), and a word of three letters or more also finds the words it begins, so a query typed letter by letter finds pages before it is finished. " +
						"At most three sections of one page are returned. A hit without **`anchor`** is the part of a page above its first section. **`snippet`** is the run of the section's text holding the most matched words, split into fragments with **`hit`** set on the matched ones. An empty **`q`** answers no hits.",
					"operationId": "searchDocs",
					"parameters": []interface{}{
						map[string]interface{}{
							"name": "q", "in": "query", "required": false,
							"schema":      map[string]string{"type": "string"},
							"description": "The words to look for.",
						},
						map[string]interface{}{
							"name": "limit", "in": "query", "required": false,
							"schema":      map[string]interface{}{"type": "integer", "minimum": 1, "maximum": 50, "default": 10},
							"description": "Most sections to return.",
						},
						map[string]interface{}{
							"name": "lang", "in": "query", "required": false,
							"schema":      map[string]string{"type": "string", "example": "ru"},
							"description": "The language of the documentation, any spelling of a locale (**`ru`**, **`ru-RU`**, **`ru_RU.UTF-8`**): **`en`** or **`ru`**. Omitted, or a language the documentation is not translated into, is English.",
						},
					},
					"responses": map[string]interface{}{
						"200": jsonSchemaResponse("Ranked sections", "#/components/schemas/CoddyDocsSearch"),
						"400": errorResponseRef(),
						"500": errorResponseRef(),
					},
				},
			},
			"/coddy/mentions": map[string]interface{}{
				"get": map[string]interface{}{
					"summary": "Candidates for an \"@\" mention in a draft",
					"description": "What the **`@`** picker offers for **`q`**, the text after **`@`** (a leading **`\"`** opens a quoted path). " +
						"Without a scheme it ranks the files and folders of the session **cwd** against **`q`** (fuzzy: the file name first, then path segments, then letters in order; inside a git checkout the index follows **`.gitignore`** and keeps dotfiles) and merges in the rules, subagents and plans whose names match. " +
						"**`q`** starting with **`/`**, **`~`**, **`./`**, **`../`** or a drive letter browses the folder typed so far, filtered by the name after its last separator. " +
						"**`session:`**, **`rule:`** and **`agent:`** list that kind (**`rule:`** puts first, as **`continue`** steps, the folders one level below the folder typed - folders of a rule folder and subfolders that keep a **`.coddy/rules/`** - then every rule whose address starts with it); **`coddy:`** lists the pages of the documentation built into the binary, finds pages by slug or title and sections by their words, and after **`<page>#`** the sections of that page. An empty **`q`** offers the four scheme hints and the top of the workspace, and a **`q`** that starts a scheme's name puts that scheme's hint first. " +
						"**`refresh=1`** rebuilds the workspace index even when the last build is fresh (the picker just opened). **`total`** counts every match before the cut to **`limit`**; **`indexing`** says the first index of the workspace is still being built.",
					"operationId": "searchMentions",
					"parameters": []interface{}{
						map[string]interface{}{
							"name": "X-Coddy-Session-ID", "in": "header", "required": false,
							"schema":      map[string]string{"type": "string"},
							"description": "Session the draft belongs to: its **cwd**, rules and plans answer. Without it the folder in **`cwd`** is searched, else the server's default cwd.",
						},
						listingCWDParam(),
						map[string]interface{}{
							"name": "q", "in": "query", "required": false,
							"schema":      map[string]string{"type": "string"},
							"description": "The text after **`@`**.",
						},
						map[string]interface{}{
							"name": "limit", "in": "query", "required": false,
							"schema":      map[string]interface{}{"type": "integer", "minimum": 1, "maximum": 200, "default": 50},
							"description": "Most candidates to return.",
						},
						map[string]interface{}{
							"name": "refresh", "in": "query", "required": false,
							"schema":      map[string]interface{}{"type": "string", "enum": []interface{}{"", "1", "true", "yes", "0", "false"}},
							"description": "Rebuild the workspace index before answering.",
						},
						map[string]interface{}{
							"name": "lang", "in": "query", "required": false,
							"schema":      map[string]string{"type": "string", "example": "ru"},
							"description": "The language of the surface: **`coddy:`** pages and sections are named in it (**`detail`**), the inserted address is the same in every language. Omitted, the language of **`q`** (Cyrillic means Russian).",
						},
					},
					"responses": map[string]interface{}{
						"200": map[string]interface{}{
							"description": "Ranked candidates",
							"content": map[string]interface{}{
								"application/json": map[string]interface{}{
									"schema": map[string]interface{}{"$ref": "#/components/schemas/CoddyMentions"},
								},
							},
						},
						"400": errorResponseRef(),
						"404": errorResponseRef(),
						"500": errorResponseRef(),
					},
				},
			},
			"/coddy/mentions/check": map[string]interface{}{
				"post": map[string]interface{}{
					"summary": "Which \"@\" mentions of a draft resolve",
					"description": "The composer highlights a mention only once the server says sending would attach it. **`text`** is read with the grammar and the resolver a sent prompt goes through, run dry: a file is looked at and never read, a folder is not listed, a session is found and not summarised, a page is not fetched. " +
						"**`mentions`** lists every **`@`** token of the draft in document order (one in a fenced block, an inline code span or a quoted line is prose and is left out). **`token`** is the whole token as the grammar reads it; **`typed`** is the part that resolves - **`@src/a.go`** of **`@src/a.go b.go`** - and **`kind`** what it names. Both are absent for a token that names nothing, such as **`@google/genai`** in **`npm install @google/genai`**. " +
						"A draft over 256 KiB yields **413**.",
					"operationId": "checkMentions",
					"parameters": []interface{}{
						map[string]interface{}{
							"name": "X-Coddy-Session-ID", "in": "header", "required": false,
							"schema":      map[string]string{"type": "string"},
							"description": "Session the draft would be sent to: its **cwd**, rules, plans and scope answer. Without it the server's default cwd is used, as for a first message.",
						},
						listingCWDParam(),
					},
					"requestBody": map[string]interface{}{
						"required": true,
						"content": map[string]interface{}{
							"application/json": map[string]interface{}{
								"schema": map[string]interface{}{
									"type":       "object",
									"properties": map[string]interface{}{"text": map[string]string{"type": "string"}},
									"required":   []string{"text"},
								},
							},
						},
					},
					"responses": map[string]interface{}{
						"200": map[string]interface{}{
							"description": "The mentions of the draft",
							"content": map[string]interface{}{
								"application/json": map[string]interface{}{
									"schema": map[string]interface{}{"$ref": "#/components/schemas/CoddyMentionCheck"},
								},
							},
						},
						"400": errorResponseRef(),
						"404": errorResponseRef(),
						"413": errorResponseRef(),
						"500": errorResponseRef(),
					},
				},
			},
			"/coddy/workspace/file": map[string]interface{}{
				"get": map[string]interface{}{
					"summary": "Read one workspace text file as display lines",
					"description": "Backs the composer's line-range picker, the panel that opens while typing **`@path:`** so a ranged mention (**`@path:21-31`**) can be pointed at. " +
						"**`path_rel`** is workspace-relative and never escapes session **cwd**. Legacy encodings are decoded to UTF-8 and files over 512 KiB are refused. " +
						"A trailing newline adds no empty last line and CRLF files lose the stray **`\\r`**. **`max_lines`** (1 to 5000, default 2000) caps **`lines`**; **`total_lines`** always counts the whole file and **`truncated`** says whether the cap applied. " +
						"A directory, a binary or otherwise undecodable file, and a traversing path yield **400**; a missing file yields **404**.",
					"operationId": "coddyWorkspaceFileGet",
					"parameters": []interface{}{
						map[string]interface{}{
							"name": "X-Coddy-Session-ID", "in": "header", "required": false,
							"schema":      map[string]string{"type": "string"},
							"description": "Session whose **cwd** is the read root.",
						},
						listingCWDParam(),
						map[string]interface{}{
							"name": "path_rel", "in": "query", "required": true,
							"schema":      map[string]string{"type": "string"},
							"description": "Workspace-relative file path.",
						},
						map[string]interface{}{
							"name": "max_lines", "in": "query", "required": false,
							"schema": map[string]interface{}{
								"type": "integer", "minimum": 1, "maximum": 5000, "default": 2000,
							},
							"description": "Cap on returned lines.",
						},
					},
					"responses": map[string]interface{}{
						"200": map[string]interface{}{
							"description": "File content split into display lines",
							"content": map[string]interface{}{
								"application/json": map[string]interface{}{
									"schema": map[string]interface{}{
										"$ref": "#/components/schemas/CoddyWorkspaceFile",
									},
								},
							},
						},
						"400": errorResponseRef(),
						"404": errorResponseRef(),
						"500": errorResponseRef(),
					},
				},
			},
			"/coddy/workspace/context": map[string]interface{}{
				"get": map[string]interface{}{
					"summary": "Workspace context for the composer chips (folder, git branch, worktree)",
					"description": "Describes the workspace of the session in **`X-Coddy-Session-ID`** (or the server default cwd without the header). " +
						"With **`path`** the given folder is described instead (pre-session preview); a missing folder yields **400**. A session context can include its applied **`group`**; previews never do. " +
						"Inside a git repository the payload adds **`repo_root`** (the main checkout path), **`base_branch`** (the branch named by origin/HEAD, when available), **`branch`**, **`branches`** (local), **`remote_branches`** (branches that exist on a configured remote and not locally, named as a local branch would be, each once, as the last fetch left them; **POST /coddy/workspace/fetch** refreshes them), and **`worktrees`** (from `git worktree list`); **`is_worktree`** is true when the workspace is a linked (non-main) worktree. **`shell`** is the interpreter `run_command` executes through on the server host.",
					"operationId": "coddyWorkspaceContextGet",
					"parameters": []interface{}{
						map[string]interface{}{
							"name": "home", "in": "query", "required": false,
							"schema":      map[string]string{"type": "boolean"},
							"description": "Preview the server user's home directory instead of path, the session or the server cwd. Returns 400 if unavailable.",
						},
						map[string]interface{}{
							"name": "X-Coddy-Session-ID", "in": "header", "required": false,
							"schema":      map[string]string{"type": "string"},
							"description": "Session whose **cwd** is described (ignored when **`path`** is set).",
						},
						map[string]interface{}{
							"name": "path", "in": "query", "required": false,
							"schema":      map[string]string{"type": "string"},
							"description": "Absolute folder to describe instead of the session cwd.",
						},
					},
					"responses": map[string]interface{}{
						"200": map[string]interface{}{
							"description": "Workspace context",
							"content": map[string]interface{}{
								"application/json": map[string]interface{}{
									"schema": map[string]interface{}{
										"$ref": "#/components/schemas/CoddyWorkspaceContext",
									},
								},
							},
						},
						"400": errorResponseRef(),
						"404": errorResponseRef(),
						"500": errorResponseRef(),
					},
				},
			},
			"/coddy/workspace/group": workspaceGroupPathSpec(),
			"/coddy/workspace/groups": map[string]interface{}{"get": map[string]interface{}{
				"summary": "List saved workspace groups",
				"responses": map[string]interface{}{"200": map[string]interface{}{
					"description": "Saved named groups, including groups without sessions",
					"content": map[string]interface{}{"application/json": map[string]interface{}{"schema": map[string]interface{}{
						"type": "object", "required": []string{"groups"}, "properties": map[string]interface{}{"groups": map[string]interface{}{
							"type": "array", "items": map[string]interface{}{"type": "object", "required": []string{"id", "name"}, "properties": map[string]interface{}{
								"id": map[string]string{"type": "string"}, "name": map[string]string{"type": "string"},
							}},
						}},
					}}},
				}, "500": errorResponseRef()},
			}},
			"/coddy/workspace/fetch": map[string]interface{}{
				"post": map[string]interface{}{
					"summary": "Refresh the remote branches when the branch list opens",
					"description": "Fetches every configured remote of the workspace's git repository, the way `git fetch --all --prune` does, and answers with the workspace context read afterwards plus a **`fetch`** block. " +
						"Only remote-tracking refs move: the working tree, the index, HEAD, local branches and tags are never touched (tags are not fetched, a remote whose fetch refspec writes outside `refs/remotes/` is left out and reported, remotes with `skipFetchAll` are left out). " +
						"Credentials come from the repository's own git configuration (credential helpers, the ssh agent); nothing is prompted for, no askpass program included. Without the git binary (the go-git fallback) only remotes that need no credentials, or take ssh keys from the agent, can be refreshed. Concurrent calls for one repository share a single fetch; the whole refresh is bounded to 20 seconds. " +
						"**`fetch.status`** is **`ok`** (with **`remotes`** and **`fetched_at`**), **`failed`** (with **`remotes`** it set out to fetch and **`error`**, credentials in URLs masked; the branches in the context are the cached ones and must not be presented as fresh), or **`skipped`** (with **`reason`**: **`not a git repository`**, or **`no remotes to fetch`** when there is none or every one is marked **`skipFetchAll`**). A failed fetch is still **200**. " +
						"The folder is chosen like **GET /coddy/workspace/context**: **`path`** when given (a new chat before its session exists), else the session in **`X-Coddy-Session-ID`**, else the server default cwd. A missing folder yields **400**.",
					"operationId": "coddyWorkspaceFetchPost",
					"parameters": []interface{}{
						map[string]interface{}{
							"name": "X-Coddy-Session-ID", "in": "header", "required": false,
							"schema":      map[string]string{"type": "string"},
							"description": "Session whose **cwd** is refreshed (ignored when **`path`** is set).",
						},
						map[string]interface{}{
							"name": "path", "in": "query", "required": false,
							"schema":      map[string]string{"type": "string"},
							"description": "Absolute folder to refresh instead of the session cwd.",
						},
					},
					"responses": map[string]interface{}{
						"200": map[string]interface{}{
							"description": "Workspace context after the refresh, with the **`fetch`** outcome",
							"content": map[string]interface{}{
								"application/json": map[string]interface{}{
									"schema": map[string]interface{}{
										"$ref": "#/components/schemas/CoddyWorkspaceContext",
									},
								},
							},
						},
						"400": errorResponseRef(),
						"404": errorResponseRef(),
						"500": errorResponseRef(),
					},
				},
			},
			"/coddy/workspace/branches": map[string]interface{}{"post": workspaceBranchesOpenAPI()},
			"/coddy/workspace/graph":    map[string]interface{}{"get": workspaceGraphOpenAPI()},
			"/coddy/workspace/folders": map[string]interface{}{
				"get": map[string]interface{}{
					"summary": "List subfolders for the workspace folder picker",
					"description": "Lists direct subfolders of **`path`** (default: session cwd via **`X-Coddy-Session-ID`**, else the server default cwd). " +
						"Hidden folders are included only with **`show_hidden=true`** and **`node_modules`** is always skipped; rows are sorted by name. Directory symlinks carry their resolved target and non-directory symlinks are skipped. A missing folder yields **400**. " +
						"**`path=:drives:`** lists the machine's drive roots instead (Windows only; **400** elsewhere), and the **`parent`** " +
						"of a drive root is **`:drives:`** so the picker can walk up out of a volume.",
					"operationId": "coddyWorkspaceFoldersGet",
					"parameters": []interface{}{
						map[string]interface{}{
							"name": "X-Coddy-Session-ID", "in": "header", "required": false,
							"schema":      map[string]string{"type": "string"},
							"description": "Session whose **cwd** is the default listing root.",
						},
						map[string]interface{}{
							"name": "path", "in": "query", "required": false,
							"schema":      map[string]string{"type": "string"},
							"description": "Absolute folder to list, or **`:drives:`** for the drive level.",
						},
						map[string]interface{}{
							"name": "show_hidden", "in": "query", "required": false,
							"schema":      map[string]interface{}{"type": "boolean", "default": false},
							"description": "Include hidden direct subfolders. **`node_modules`** remains excluded.",
						},
					},
					"responses": map[string]interface{}{
						"200": map[string]interface{}{
							"description": "Folder listing",
							"content": map[string]interface{}{
								"application/json": map[string]interface{}{
									"schema": map[string]interface{}{
										"type": "object",
										"properties": map[string]interface{}{
											"object": map[string]interface{}{"type": "string", "example": "coddy.workspace_folders"},
											"path":   map[string]interface{}{"type": "string"},
											"parent": map[string]interface{}{"type": "string"},
											"drives": map[string]interface{}{
												"type":        "boolean",
												"description": "Present and **`true`** only on the **`:drives:`** level, whose rows are drive roots rather than folders.",
											},
											"folders": map[string]interface{}{
												"type": "array",
												"items": map[string]interface{}{
													"type": "object",
													"properties": map[string]interface{}{
														"name": map[string]interface{}{"type": "string"},
														"path": map[string]interface{}{"type": "string"},
														"hidden": map[string]interface{}{
															"type":        "boolean",
															"description": "Present and true for a hidden folder when requested.",
														},
														"symlink": map[string]interface{}{
															"type":        "boolean",
															"description": "Present and true when the folder row is a directory symlink.",
														},
														"target": map[string]interface{}{
															"type":        "string",
															"description": "Resolved target of a directory symlink.",
														},
													},
												},
											},
										},
									},
								},
							},
						},
						"400": errorResponseRef(),
						"404": errorResponseRef(),
						"500": errorResponseRef(),
					},
				},
				"post": map[string]interface{}{
					"summary": "Create a subfolder for the workspace folder picker",
					"description": "Creates **`name`** inside **`path`** (default: session cwd via **`X-Coddy-Session-ID`**, else the server default cwd) and answers with the " +
						"**listing of the folder just created**, so the picker can step into it and open it as the workspace. " +
						"**`name`** must be a single new entry: an empty name, **`.`**, **`..`**, a volume name, or anything containing **`/`** or **`\\`** yields **400**, and so does a " +
						"parent that does not exist (the chain is never created) or the **`:drives:`** level, which has no directory behind it. " +
						"An existing folder of that name yields **409**.",
					"operationId": "coddyWorkspaceFoldersPost",
					"parameters": []interface{}{
						map[string]interface{}{
							"name": "X-Coddy-Session-ID", "in": "header", "required": false,
							"schema":      map[string]string{"type": "string"},
							"description": "Session whose **cwd** is the default parent folder.",
						},
					},
					"requestBody": map[string]interface{}{
						"required": true,
						"content": map[string]interface{}{
							"application/json": map[string]interface{}{
								"schema": map[string]interface{}{
									"type":     "object",
									"required": []interface{}{"name"},
									"properties": map[string]interface{}{
										"path": map[string]interface{}{
											"type":        "string",
											"description": "Absolute folder the new one is created in. Defaults to the session **cwd**.",
										},
										"name": map[string]interface{}{
											"type":        "string",
											"description": "Name of the new folder: one entry, no path separators.",
										},
									},
								},
							},
						},
					},
					"responses": map[string]interface{}{
						"200": map[string]interface{}{
							"description": "Listing of the folder that was created (empty **`folders`**)",
							"content": map[string]interface{}{
								"application/json": map[string]interface{}{
									"schema": map[string]interface{}{
										"type": "object",
										"properties": map[string]interface{}{
											"object":  map[string]interface{}{"type": "string", "example": "coddy.workspace_folders"},
											"path":    map[string]interface{}{"type": "string"},
											"parent":  map[string]interface{}{"type": "string"},
											"folders": map[string]interface{}{"type": "array", "items": map[string]interface{}{"type": "object"}},
										},
									},
								},
							},
						},
						"400": errorResponseRef(),
						"404": errorResponseRef(),
						"409": errorResponseRef(),
						"500": errorResponseRef(),
					},
				},
			},
			"/coddy/remotes/{id}/{path}": managedRemoteOpenAPIPath(),
			"/coddy/config/schema": map[string]interface{}{
				"get": map[string]interface{}{
					"summary":     "JSON Schema for Coddy YAML configuration (UI)",
					"description": "Returns a JSON Schema document describing the JSON shape accepted by **PUT** `/coddy/config` and returned by **GET** `/coddy/config`. Includes **`providers[].name`** pattern, optional **`x-coddy-provider-api-key-env-placeholder`** on **`providers[].api_key`**, and other UI hints. Exposes **api_key**, optional per-provider **proxy**, and other secrets when combined with **GET** - use only on trusted networks.",
					"operationId": "coddyConfigSchemaGet",
					"responses": map[string]interface{}{
						"200": map[string]interface{}{
							"description": "JSON Schema (draft 2020-12)",
							"content": map[string]interface{}{
								"application/json": map[string]interface{}{
									"schema": map[string]interface{}{"type": "object"},
								},
							},
						},
						"500": errorResponseRef(),
					},
				},
			},
			"/coddy/config/reasoning-levels": map[string]interface{}{
				"get": map[string]interface{}{
					"summary":     "Reasoning levels a model id offers (UI)",
					"description": "Resolves the reasoning levels a logical model id would offer with **no** **`models[].reasoning_levels`** override configured, so the settings form can fill that field instead of relying on the operator knowing each family's tiers. For saved Codex and OpenCode providers, the gateway reads effort tiers from the provider catalog unless the form selects another provider type. If the Codex catalog is unavailable, the gateway falls back to the model id. Without effort metadata, detection is model-id based (**`gpt-5*`** and **`gpt-6*`** -> **`minimal,low,medium,high`**; OpenAI **`o`**-series, **`gpt-oss*`**, **`qwen3*`**, and Claude extended-thinking models -> **`low,medium,high`**). The provider type decides the Codex remap (**`minimal`** becomes **`none`**): **`provider_type`**, when sent, is the type currently chosen in the settings form and wins over the saved config, so an unsaved or just-retyped provider row is honoured; without it the **`model`** provider prefix is looked up in the active config. When the saved provider is **`acp`**, the gateway asks the agent instead of guessing from the id: the levels are the values of its **`thought_level`** option for the model the agent is currently on, without selecting another model; a different model is reported as not detected. A model id with no reasoning support is **not** an error: it answers **`{\"ok\":true,\"levels\":[],\"detected\":false}`**. When the form type is **`acp`** but no saved row carries the agent command, the answer is **`ok:false`** rather than id-name detection. A malformed id (the form is mid-edit) answers **200** with **`ok:false`** and an **`error`** for inline display; only a missing **`model`** parameter is **400**, reported as the flat **`{\"ok\":false,\"error\":...}`** the other **`/coddy/config`** routes use.",
					"operationId": "coddyConfigReasoningLevelsGet",
					"parameters": []interface{}{
						map[string]interface{}{
							"name":        "model",
							"in":          "query",
							"required":    true,
							"description": "Logical model id in the form **`provider_name/api_model_id`**. It need not be saved in **`models[]`** yet.",
							"schema":      map[string]interface{}{"type": "string"},
							"example":     "valera/qwen3.8-27b",
						},
						map[string]interface{}{
							"name":        "provider_type",
							"in":          "query",
							"required":    false,
							"description": "Wire type of the provider currently chosen for this model in the settings form (**`openai`**, **`anthropic`**, **`neuraldeep`**, **`codex`**, **`acp`**). Overrides the saved provider's type for the Codex remap and decides whether the agent of a saved **`acp`** row is asked, so a just-retyped provider row resolves the way the form shows it; omit to use the saved config. An unsaved **`acp`** row cannot be asked because the request does not carry its command.",
							"schema":      map[string]interface{}{"type": "string"},
							"example":     "codex",
						},
					},
					"responses": map[string]interface{}{
						"200": map[string]interface{}{
							"description": "Resolved levels, or `ok:false` with `error` for a malformed model id",
							"content": map[string]interface{}{
								"application/json": map[string]interface{}{
									"schema": map[string]interface{}{"$ref": "#/components/schemas/CoddyReasoningLevelsResponse"},
								},
							},
						},
						"400": coddyConfigErrorResponse("Missing `model` query parameter"),
						"500": coddyConfigErrorResponse("Configuration unavailable"),
					},
				},
			},
			"/coddy/info": map[string]interface{}{
				"get": map[string]interface{}{
					"summary":     "Which build serves this API, and where",
					"description": "Names the version of the coddy binary serving this API, the same string `coddy -v` prints, the host name of the machine it runs on, and the permission mode a new session starts under (the one chosen last on any surface, **`ask`** until one is chosen - the **configuredPermissionMode** of every settings snapshot). The web UI shows the version in the start screen's footer, for the server the page is talking to (the local one, a remote or a node reached through a relay), and names the machine the page runs on by its host name on the swarm map. Its start screen has no session yet, so its permission chip shows **permissionMode** and sends a mode picked there with the first message (as **`/permissions <mode>`**) when it differs from this one; it reads the answer again after every reload of the configuration (**event: config_reloaded** on **GET /coddy/events**), and a session switched anywhere moves it at once through that session's **event: session_settings**, whose snapshot names the same mode as **configuredPermissionMode**. **toolsets** names the **`toolsets[]`** presets of the configuration (empty without one): the start screen offers a toolset selector only while there is one, and sends a pick with the first message as **`/toolset <name>`**.",
					"operationId": "coddyInfoGet",
					"responses": map[string]interface{}{
						"200": map[string]interface{}{
							"description": "The build and the machine",
							"content": map[string]interface{}{
								"application/json": map[string]interface{}{
									"schema": map[string]interface{}{
										"type":     "object",
										"required": []string{"object", "version", "hostname", "permissionMode"},
										"properties": map[string]interface{}{
											"object":       map[string]interface{}{"type": "string", "enum": []string{"coddy.info"}},
											"version":      map[string]interface{}{"type": "string", "example": "1.2.35"},
											"hostname":     map[string]interface{}{"type": "string", "description": "The machine's host name; empty when the system does not say."},
											"capabilities": nodeCapabilitiesSchema(),
											"permissionMode": map[string]interface{}{
												"type":        "string",
												"enum":        []string{"ask", "accept_edits", "bypass"},
												"description": "The permission mode a new session starts under: the one chosen last on any surface (a session switched to it), `ask` until one is chosen.",
											},
											"toolsets": map[string]interface{}{
												"type":        "array",
												"items":       map[string]string{"type": "string"},
												"description": "The toolsets[] presets by name, in the order of the configuration; empty without one.",
											},
											"product": map[string]interface{}{"type": "object", "description": "Optional public product identity and defaults. Logo and icon are image data URLs.", "properties": map[string]interface{}{
												"id": map[string]string{"type": "string"}, "name": map[string]string{"type": "string"},
												"branding": map[string]interface{}{"type": "object", "additionalProperties": map[string]string{"type": "string"}},
												"defaults": map[string]interface{}{"type": "object", "additionalProperties": map[string]string{"type": "string"}},
											}},
											"extension_features": map[string]interface{}{"type": "array", "items": map[string]string{"type": "string"}, "description": "Optional extension capabilities this server supports, including assets.bytes and backend.wazero."},
											"ui": map[string]interface{}{
												"type":        "object",
												"description": "The deployment's UI defaults, present only while CODDY_UI_THEME or CODDY_UI_WALLPAPER is set: theme names the theme a browser without its own cookie opens on, wallpaper a file of the server's wallpaper gallery shown until the person picks a background.",
												"properties": map[string]interface{}{
													"theme":     map[string]interface{}{"type": "string", "example": "neuraldeep"},
													"wallpaper": map[string]interface{}{"type": "string", "example": "night.png"},
												},
											},
										},
									},
								},
							},
						},
						"401": errorResponseRef(),
					},
				},
			},
			"/coddy/update": map[string]interface{}{
				"get": map[string]interface{}{
					"tags": []string{"coddy"}, "summary": "Read the cached update status", "operationId": "coddyUpdateGet",
					"responses": map[string]interface{}{
						"200": map[string]interface{}{"description": "The in-memory update state and the sessions and background tasks a restart would interrupt.", "content": jsonContentRef("#/components/schemas/UpdateStatus")},
						"503": errorResponseRef(),
					},
				},
				"post": map[string]interface{}{
					"tags": []string{"coddy"}, "summary": "Install a confirmed release", "operationId": "coddyUpdateInstall",
					"requestBody": map[string]interface{}{"required": true, "content": jsonContentRef("#/components/schemas/UpdateVersionRequest")},
					"responses": map[string]interface{}{
						"202": map[string]interface{}{"description": "The install is running in the background; update_progress events report its phases."},
						"400": errorResponseRef(), "403": errorResponseRef(), "409": errorResponseRef(), "415": errorResponseRef(), "503": errorResponseRef(),
					},
				},
			},
			"/coddy/update/check": map[string]interface{}{
				"post": map[string]interface{}{
					"tags": []string{"coddy"}, "summary": "Refresh the cached release check", "operationId": "coddyUpdateCheck",
					"requestBody": map[string]interface{}{"required": true, "content": map[string]interface{}{"application/json": map[string]interface{}{"schema": map[string]interface{}{"type": "object", "additionalProperties": false}}}},
					"responses": map[string]interface{}{
						"202": map[string]interface{}{"description": "The release check completed and the cached status is current."},
						"400": errorResponseRef(), "403": errorResponseRef(), "409": errorResponseRef(), "415": errorResponseRef(), "502": errorResponseRef(), "503": errorResponseRef(),
					},
				},
			},
			"/coddy/update/restart": map[string]interface{}{
				"post": map[string]interface{}{
					"tags": []string{"coddy"}, "summary": "Restart into an installed release", "operationId": "coddyUpdateRestart",
					"requestBody": map[string]interface{}{"required": true, "content": jsonContentRef("#/components/schemas/UpdateVersionRequest")},
					"responses": map[string]interface{}{
						"202": map[string]interface{}{"description": "The server accepted the restart request."},
						"400": errorResponseRef(), "403": errorResponseRef(), "409": errorResponseRef(), "415": errorResponseRef(), "500": errorResponseRef(), "503": errorResponseRef(),
					},
				},
			},
			"/coddy/config": map[string]interface{}{
				"get": map[string]interface{}{
					"summary":     "Get current configuration as JSON",
					"description": "Returns the active process configuration (in ordinary mode, including **api_key** and optional **proxy** fields on providers, and the **token** of an **`httpserver.remotes`** entry that carries one: the page presents it to that remote). Per-session path fields (**`skills.dirs`**, **`subagents.dirs`**, **`hooks.files`**, **`prompts.dir`**) are returned as written in **config.yaml**, including a **`${CWD}`** placeholder, which each session resolves against its own workspace; **`${CODDY_HOME}`** and the process-scoped directories are returned expanded. The document carries a **`revision`** naming the configuration it was read from; send it back with a **PUT**. With a protected credential host, GET returns **host_credentials: true**, **providers[].api_key_configured**, **httpserver.remotes[].token_configured**, and a string **httpserver.remotes[].token_route** where available. It omits protected secret values and references.",
					"operationId": "coddyConfigGet",
					"responses": map[string]interface{}{
						"200": map[string]interface{}{
							"description": "Configuration JSON (ConfigJSON)",
							"content": map[string]interface{}{
								"application/json": map[string]interface{}{
									"schema": map[string]interface{}{"$ref": "#/components/schemas/CoddyConfigJSON"},
								},
							},
						},
						"500": errorResponseRef(),
					},
				},
				"put": map[string]interface{}{
					"summary":     "Replace configuration from JSON",
					"description": "Validates the body, writes **config.yaml** atomically over its current content - comments, commented-out keys, the existing key order and the spelling of every value the body did not change survive the save (a **`${VAR}`** reference, **`${CODDY_HOME}`**, **`~`**, quotes, a list written on one line), a file with no **`# yaml-language-server: $schema=`** header gets the published one (**`https://coddy.dev/config.schema.json`**), and a header naming another schema is left alone - and reloads in-process config. A value sent back as the client read it keeps what the file says now: what the process runs differently from the file (a command-line flag, the relay address **coddy serve** fills in, a pairing token from the environment) is not written into it by an unrelated save, and a value another save changed after the client's **GET** is not put back. \"As the client read it\" is measured against the configuration the body's **`revision`** names, else against the one live when the **PUT** arrives. A list is one value: an edited list is written as sent. **`agent.model`** is optional and stored as sent: calls that need a default model (`coddy -p`, `coddy acp`, **`POST /v1/responses`** without **`metadata.model`**) report a missing model when it is empty. Keys the file never had appear only when their value differs from the built-in defaults and from what the file loads them as: unset optional fields are omitted rather than written as **`null`**, so commented-out sections stay out of the file, and an entry of a list (a provider, a model) keeps only the fields it named plus the ones the body set. MCP servers are not part of this document (they live in **`<home>/mcp.json`** and the project's **`.coddy/mcp.json`**, see `/coddy/mcp`); a changed **`mcp.project_trust`** reconnects them in active sessions, re-running the workspace trust gate so unapproved project declarations stay cold; a session with a turn in flight is reconnected when that turn ends, not mid-turn, while ACP client-provided session servers stay connected. On installation failure, restores the primary and backup from separate in-memory snapshots. If restoration fails, reports the error and retains both credential generations. In protected mode, a blank or omitted **api_key** or **token** keeps it only for the same target. A nonempty value replaces it. Use **clear_api_key: true** or **clear_token: true** on the row to remove it; do not combine removal and replacement. A change of target identity never carries the old credential forward.",
					"operationId": "coddyConfigPut",
					"requestBody": map[string]interface{}{
						"required": true,
						"content": map[string]interface{}{
							"application/json": map[string]interface{}{
								"schema": map[string]interface{}{"$ref": "#/components/schemas/CoddyConfigJSON"},
							},
						},
					},
					"responses": map[string]interface{}{
						"200": map[string]interface{}{
							"description": "`{\"ok\":true}` on success",
							"content": map[string]interface{}{
								"application/json": map[string]interface{}{
									"schema": map[string]interface{}{"$ref": "#/components/schemas/CoddyConfigValidateResponse"},
								},
							},
						},
						"400": errorResponseRef(),
						"500": errorResponseRef(),
					},
				},
			},
			"/coddy/config/validate": map[string]interface{}{
				"post": map[string]interface{}{
					"summary":     "Validate configuration JSON without writing",
					"description": "Runs the same validation as **PUT** `/coddy/config` without persisting. In protected mode this validates the same credential inputs without writing credentials or configuration.",
					"operationId": "coddyConfigValidatePost",
					"requestBody": map[string]interface{}{
						"required": true,
						"content": map[string]interface{}{
							"application/json": map[string]interface{}{
								"schema": map[string]interface{}{"$ref": "#/components/schemas/CoddyConfigJSON"},
							},
						},
					},
					"responses": map[string]interface{}{
						"200": map[string]interface{}{
							"description": "`{\"ok\":true}`",
							"content": map[string]interface{}{
								"application/json": map[string]interface{}{
									"schema": map[string]interface{}{"$ref": "#/components/schemas/CoddyConfigValidateResponse"},
								},
							},
						},
						"400": map[string]interface{}{
							"description": "`{\"ok\":false,\"error\":\"...\"}`",
							"content": map[string]interface{}{
								"application/json": map[string]interface{}{
									"schema": map[string]interface{}{"$ref": "#/components/schemas/CoddyConfigValidateResponse"},
								},
							},
						},
					},
				},
			},
			"/coddy/sessions/{id}/stats": map[string]interface{}{
				"get": map[string]interface{}{
					"summary":     "Session token statistics and context window",
					"description": "Returns session stats and contextWindow. When stats.contextBreakdown is present, windowUsage is the projected window usage for the effective model; estimatedTotal and the category values remain raw estimates, and tokenUsageTotal remains the provider's cumulative counters. Stats is null when no stats file exists.",
					"parameters":  []interface{}{map[string]interface{}{"name": "id", "in": "path", "required": true, "schema": map[string]string{"type": "string"}}},
					"responses": map[string]interface{}{
						"200": map[string]interface{}{"description": "Session statistics", "content": map[string]interface{}{"application/json": map[string]interface{}{"schema": map[string]interface{}{
							"type": "object", "properties": map[string]interface{}{
								"object": map[string]interface{}{"type": "string"}, "sessionId": map[string]interface{}{"type": "string"},
								"contextWindow": map[string]interface{}{"type": "object"},
								"stats": map[string]interface{}{"type": "object", "nullable": true, "properties": map[string]interface{}{
									"contextBreakdown": map[string]interface{}{"type": "object", "properties": map[string]interface{}{
										"windowUsage":    map[string]interface{}{"type": "integer", "description": "Projected context window usage for the effective model."},
										"estimatedTotal": map[string]interface{}{"type": "integer", "description": "Raw estimated total."},
									}},
								}},
							},
						}}}},
						"404": errorResponseRef(), "500": errorResponseRef(), "503": errorResponseRef(),
					},
				},
			},
			"/coddy/sessions/{id}/activity": map[string]interface{}{
				"get": map[string]interface{}{
					"summary":     "Composer activity for a session",
					"description": "Returns **turnActive** (a turn running in this server process, or the exclusive turn lock held by another one), **activitySeq**, **readActivitySeq**, **lastErrorSeq**, **unreadComplete** and **questionPending** for multi-surface UI. **questionPending** is true while an interactive `question` tool waits for an answer, and is process-local to the Coddy server process that owns the wait. **lastErrorSeq** is the activity generation of the latest real failure, or zero when the latest outcome was not an error. While this process runs the turn it also carries the turn's progress - **turnStartedAt** (RFC3339), **turnElapsedMs**, **turnOutputTokens**, **turnTokensEstimated** and optional **turnTokensPerSecond**, the numbers of the **turn_progress** stream event - so a client that joins the turn late (a reloaded tab is not replayed the frames its transcript snapshot covers) still shows the right clock and token count. A turn finished background tasks started (**notify_on_finish**) also carries **backgroundWake** (**`{tasks}`**, in the shape of the **background_wake** stream frame), so a client resuming the session mid-turn learns that nobody typed it. A turn held by another process leaves those fields out.",
					"parameters": []interface{}{
						map[string]interface{}{
							"name": "id", "in": "path", "required": true,
							"schema":      map[string]string{"type": "string"},
							"description": "Session id.",
						},
					},
					"responses": map[string]interface{}{
						"200": map[string]interface{}{"description": "Activity payload"},
						"404": errorResponseRef(),
						"500": errorResponseRef(),
					},
				},
			},
			"/coddy/sessions/{id}/prompt-suggestion": map[string]interface{}{
				"get": map[string]interface{}{
					"summary":     "Predicted next prompt for a session",
					"description": "After a turn ends, predicts what the operator might type next over the session's recorded conversation: one hidden side call to the session's model with no tools, nothing written to the transcript (the same call the console makes for its dim composer hint). The answer is cleaned and validated - 2-12 words, one line, never the assistant's own voice - and empty when the turn has nothing to offer (too little conversation, the model stayed silent, the back-off of ignored suggestions). Enabled by **`agent.prompt_suggestions`** (default on).",
					"operationId": "coddySessionPromptSuggestion",
					"parameters": []interface{}{
						map[string]interface{}{
							"name": "id", "in": "path", "required": true,
							"schema":      map[string]string{"type": "string"},
							"description": "Session id.",
						},
					},
					"responses": map[string]interface{}{
						"200": map[string]interface{}{
							"description": "Suggestion payload (empty text when there is none)",
							"content": map[string]interface{}{
								"application/json": map[string]interface{}{
									"schema": map[string]interface{}{
										"type": "object",
										"properties": map[string]interface{}{
											"object":    map[string]string{"type": "string", "example": "coddy.prompt_suggestion"},
											"sessionId": map[string]string{"type": "string"},
											"text":      map[string]string{"type": "string"},
										},
										"required": []string{"object", "sessionId", "text"},
									},
								},
							},
						},
						"404": errorResponseRef(),
					},
				},
			},
			"/coddy/sessions/{id}/prompt-suggestion/outcome": map[string]interface{}{
				"post": map[string]interface{}{
					"summary":     "Report what became of a shown suggestion",
					"description": "Feeds the suggestion back-off: **accepted** (taken into the composer, or retyped by hand) resets the unused streak, ignored grows it; past 20 unused in a row only every 10th turn offers one.",
					"operationId": "coddySessionPromptSuggestionOutcome",
					"parameters": []interface{}{
						map[string]interface{}{
							"name": "id", "in": "path", "required": true,
							"schema":      map[string]string{"type": "string"},
							"description": "Session id.",
						},
					},
					"requestBody": map[string]interface{}{
						"required": true,
						"content": map[string]interface{}{
							"application/json": map[string]interface{}{
								"schema": map[string]interface{}{
									"type": "object",
									"properties": map[string]interface{}{
										"accepted": map[string]string{"type": "boolean"},
									},
									"required": []string{"accepted"},
								},
							},
						},
					},
					"responses": map[string]interface{}{
						"200": map[string]interface{}{"description": "Outcome recorded"},
						"400": errorResponseRef(),
					},
				},
			},
			"/coddy/sessions/{id}/subagent-message": map[string]interface{}{
				"post": map[string]interface{}{
					"summary":     "Send operator text or attachments directly to a delegated child",
					"description": "Queues text and/or attachments as steering for a locally running child at any nesting depth, or resumes a finished native child in the same transcript through its original promptable parent's restricted runner. Resume startup is limited to 30 seconds; a disconnect or deadline before admission cancels startup. Once admitted, the child runs independently of the request. Generic prompt APIs still reject child sessions. Text is not interpreted as session settings. Cursor CLI and ACP children receive steering on the next provider prompt without interrupting the current prompt. A stopped turn or step limit can discard unread steering. Attachments are copied into child session assets. PNG, JPEG, GIF, and WebP images require a multimodal child model. SVG is handled as text.",
					"parameters": []interface{}{map[string]interface{}{
						"name": "id", "in": "path", "required": true, "schema": map[string]string{"type": "string"},
					}},
					"requestBody": map[string]interface{}{"required": true, "content": map[string]interface{}{
						"application/json": map[string]interface{}{"schema": map[string]interface{}{
							"type": "object", "additionalProperties": false,
							"anyOf": []interface{}{
								map[string]interface{}{"required": []string{"text"}, "properties": map[string]interface{}{"text": map[string]interface{}{"pattern": `\S`}}},
								map[string]interface{}{"required": []string{"attachments"}, "properties": map[string]interface{}{"attachments": map[string]interface{}{"minItems": 1}}},
							},
							"properties": map[string]interface{}{
								"text": map[string]interface{}{"type": "string", "maxLength": 32768, "description": "At most 32768 bytes. Required if no attachments are supplied."},
								"attachments": map[string]interface{}{
									"type": "array", "maxItems": maxChildAttachments, "description": "At most 4 MiB decoded per file and 8 MiB decoded in total.",
									"items": map[string]interface{}{
										"type": "object", "required": []string{"name", "mimeType", "data"}, "additionalProperties": false,
										"properties": map[string]interface{}{
											"name":     map[string]interface{}{"type": "string", "minLength": 1, "maxLength": 128, "description": "Safe basename, at most 128 UTF-8 bytes: Unicode letters, marks and numbers, ASCII spaces, dots, underscores, hyphens and parentheses. No leading or trailing spaces or dots, paths, or Windows device names."},
											"mimeType": map[string]interface{}{"type": "string", "description": "Media type without parameters."},
											"data":     map[string]interface{}{"type": "string", "format": "byte", "description": "Nonempty standard base64 bytes. No file paths, URLs, or data URI prefix."},
										},
									},
								},
							},
						}},
					}},
					"responses": map[string]interface{}{
						"202": map[string]interface{}{"description": "Steering queued or a detached restricted turn admitted.", "content": map[string]interface{}{
							"application/json": map[string]interface{}{"schema": map[string]interface{}{
								"type": "object", "required": []string{"status", "session_id", "task_id"},
								"properties": map[string]interface{}{
									"status":     map[string]interface{}{"type": "string", "enum": []string{"steered", "resumed"}},
									"session_id": map[string]string{"type": "string"}, "task_id": map[string]string{"type": "string"},
								},
							}},
						}},
						"400": errorResponseRef(), "404": errorResponseRef(), "409": errorResponseRef(),
					},
				},
			},
			"/coddy/sessions/{id}/queue": map[string]interface{}{
				"get": map[string]interface{}{
					"summary":     "Follow-ups queued for the running turn",
					"description": "Lists messages waiting in this process: each row carries **id**, **text**, **mode** (**steer** or **after_turn**), optional **imageParts** (each image's **name**, **mimeType** and **sizeBytes** - never its bytes, which come back only to **DELETE**), and **createdAt**. The answer carries the same **version** as **message_queue** SSE updates. Steer rows enter the running turn at its next ReAct step. After-turn rows start separate prompts after the answer; Stop retains them without auto-starting, so an idle session can have waiting rows.",
					"parameters": []interface{}{
						map[string]interface{}{
							"name": "id", "in": "path", "required": true,
							"schema":      map[string]string{"type": "string"},
							"description": "Session id.",
						},
					},
					"responses": map[string]interface{}{
						"200": map[string]interface{}{"description": "The queue as it stands"},
						"400": errorResponseRef(),
						"404": errorResponseRef(),
					},
				},
				"post": map[string]interface{}{
					"summary":     "Queue a follow-up for the running turn",
					"description": "Adds a message to the queue of the turn in flight and answers **201** with the stored **message** and whole **messages** list. **mode** is **steer** (default, read at the next ReAct step) or **after_turn** (a new prompt after the current answer). **inline_files** carries images with the text as base64 **data:image/...** URIs; any other value is a **400** with code **invalid_request**, and a session model without **multimodal: true** refuses a non-empty **inline_files** with **400** and code **images_not_supported**, as **POST /v1/responses** does with **error.param** **inline_files**. Settings commands at the start of **text** apply at once and remain applied if the image check refuses the message; only the rest is queued; a command-only request without images answers **200**, and one with images follows the same capability check and queues them only for a multimodal model. A **`--once`** or **`--count=N`** command followed by a message answers **409** with code **turn_scoped_follow_up**. No active turn answers **409** with **no_active_turn**; past " + strconv.Itoa(session.MaxQueuedMessages) + " messages answers **queue_full**; a child session answers **subagent_read_only**. Stop drops steer messages but leaves after_turn messages waiting without auto-starting them.",
					"parameters": []interface{}{
						map[string]interface{}{
							"name": "id", "in": "path", "required": true,
							"schema":      map[string]string{"type": "string"},
							"description": "Session id.",
						},
					},
					"requestBody": map[string]interface{}{
						"required": true,
						"content": map[string]interface{}{
							"application/json": map[string]interface{}{
								"schema": map[string]interface{}{
									"type": "object",
									"properties": map[string]interface{}{
										"text":         map[string]interface{}{"type": "string", "description": "What the operator wrote. May be empty when inline_files is non-empty."},
										"mode":         map[string]interface{}{"type": "string", "enum": []interface{}{"steer", "after_turn"}, "description": "When the message is read: **steer** (default) at the next step of the running turn, **after_turn** as a prompt of its own after the answer."},
										"inline_files": map[string]interface{}{"type": "array", "description": "Images sent with the message, each a base64 **data:image/...** URI.", "items": map[string]interface{}{"type": "object", "properties": map[string]interface{}{"name": map[string]string{"type": "string"}, "data_url": map[string]string{"type": "string"}}}},
									},
								},
							},
						},
					},
					"responses": map[string]interface{}{
						"201": map[string]interface{}{"description": "The queued message and the queue"},
						"400": errorResponseRef(),
						"404": errorResponseRef(),
						"409": errorResponseRef(),
					},
				},
				"delete": map[string]interface{}{
					"summary":     "Drop every queued follow-up",
					"description": "Empties the queue of the running turn and answers with the (now empty) **messages** list.",
					"parameters": []interface{}{
						map[string]interface{}{
							"name": "id", "in": "path", "required": true,
							"schema":      map[string]string{"type": "string"},
							"description": "Session id.",
						},
					},
					"responses": map[string]interface{}{
						"200": map[string]interface{}{"description": "The empty queue"},
						"400": errorResponseRef(),
						"404": errorResponseRef(),
					},
				},
			},
			"/coddy/sessions/{id}/goal": map[string]interface{}{
				"get": map[string]interface{}{
					"summary":     "The session goal",
					"description": "Answers **{object: \"coddy.session_goal\", sessionId, goal, version}**: **goal** is null without one, else **id**, **objective**, **status** (**active**, **paused**, **blocked**, **complete**, **limited**), **statusReason**, **setAt**, **updatedAt**, **continuations** of **maxContinuations**, **checks**, **activeMs**, **tokensUsed** and **tokenBudget** (0 for none), **lastCheck** (**verdict** met / not_met / needs_user / impossible, **reason**, **remaining**, **verified**, **at**, **model**) and **checklist** (**text**, **status** met / not_met / unverified, **evidence**), and **model** / **reasoning**, the checker **/goal --model** and **--reasoning** chose (absent when the goal follows the configuration), and **checkModel** / **checkReasoning**, what the next check runs on: **model**, else **supervisor.model**, else the session's model, at **reasoning**, else that model's **reasoning_default** (**default** when the model offers levels but configures none, absent when it offers none). A goal of a chain also carries **thenFile**, the follow-up file **/goal --then-file** named (once the goal is met, its text becomes the goal of a new session in the same workspace), **chainIndex**, its place in the chain (0 for the goal the operator set, N in the N-th session the chain opened), and **continuedFrom** / **continuedIn**, the sessions on either side. **version** orders it against the **session_goal** frames of **GET /coddy/events** and of a turn's stream. Setting a goal and starting work on it is a prompt, **/goal <objective>**, sent through **POST /v1/responses**; so is **/goal resume**.",
					"parameters": []interface{}{
						map[string]interface{}{"name": "id", "in": "path", "required": true, "schema": map[string]string{"type": "string"}, "description": "Session id."},
					},
					"responses": map[string]interface{}{
						"200": map[string]interface{}{"description": "The goal and its version"},
						"400": errorResponseRef(),
						"404": errorResponseRef(),
					},
				},
				"patch": map[string]interface{}{
					"summary":     "Pause the goal or set its objective",
					"description": "Send exactly one of **status** or **objective**. **status: \"paused\"** stops the automatic continuations and keeps the goal (a turn working on it finishes its step); no goal answers **409** with code **no_goal**, any other status **400** with **invalid_request**. **objective** replaces the goal with a fresh active one without starting a turn, its follow-up file and its place in a chain dropped with the rest: the next prompt works under it; an empty one or one over 4000 characters is a **400**. Answers like **GET**.",
					"parameters": []interface{}{
						map[string]interface{}{"name": "id", "in": "path", "required": true, "schema": map[string]string{"type": "string"}, "description": "Session id."},
					},
					"requestBody": map[string]interface{}{
						"required": true,
						"content": map[string]interface{}{
							"application/json": map[string]interface{}{
								"schema": map[string]interface{}{
									"type": "object",
									"properties": map[string]interface{}{
										"status":    map[string]interface{}{"type": "string", "enum": []interface{}{"paused"}},
										"objective": map[string]interface{}{"type": "string", "maxLength": 4000},
									},
								},
							},
						},
					},
					"responses": map[string]interface{}{
						"200": map[string]interface{}{"description": "The goal and its version"},
						"400": errorResponseRef(),
						"404": errorResponseRef(),
						"409": errorResponseRef(),
					},
				},
				"delete": map[string]interface{}{
					"summary":     "Clear the goal",
					"description": "Removes the goal; a turn working on it finishes its step and gets no continuation. Answers like **GET** with **goal: null**.",
					"parameters": []interface{}{
						map[string]interface{}{"name": "id", "in": "path", "required": true, "schema": map[string]string{"type": "string"}, "description": "Session id."},
					},
					"responses": map[string]interface{}{
						"200": map[string]interface{}{"description": "The goal (null) and its version"},
						"400": errorResponseRef(),
						"404": errorResponseRef(),
					},
				},
			},
			"/coddy/sessions/{id}/queue/{message_id}": map[string]interface{}{
				"patch": map[string]interface{}{
					"summary":     "Change a queued message's mode",
					"description": "Switches a message the agent has not read yet between **steer** and **after_turn** and answers with the whole queue and its **version**. Another mode is a **400** with code **invalid_request**; a message the turn read a moment ago answers **404** with code **not_found**.",
					"parameters":  []interface{}{map[string]interface{}{"name": "id", "in": "path", "required": true, "schema": map[string]string{"type": "string"}}, map[string]interface{}{"name": "message_id", "in": "path", "required": true, "schema": map[string]string{"type": "string"}}},
					"requestBody": map[string]interface{}{
						"required": true,
						"content": map[string]interface{}{
							"application/json": map[string]interface{}{
								"schema": map[string]interface{}{
									"type":     "object",
									"required": []interface{}{"mode"},
									"properties": map[string]interface{}{
										"mode": map[string]interface{}{"type": "string", "enum": []interface{}{"steer", "after_turn"}},
									},
								},
							},
						},
					},
					"responses": map[string]interface{}{"200": map[string]interface{}{"description": "Updated queue"}, "400": errorResponseRef(), "404": errorResponseRef()},
				},
				"delete": map[string]interface{}{
					"summary":     "Take one queued follow-up back",
					"description": "Removes a message the agent has not read yet and answers with the rest of the queue, plus **message**: the message taken back, with its images in full under **inline_files** (**[{name, data_url}]**, the shape POST takes), so a client can put it back into its draft. A message the turn read a moment ago is gone from the queue and answers **404** with code **not_found** - losing that race is ordinary, and the message is already part of the conversation.",
					"parameters": []interface{}{
						map[string]interface{}{
							"name": "id", "in": "path", "required": true,
							"schema":      map[string]string{"type": "string"},
							"description": "Session id.",
						},
						map[string]interface{}{
							"name": "message_id", "in": "path", "required": true,
							"schema":      map[string]string{"type": "string"},
							"description": "Queued message id (for example **q_3**).",
						},
					},
					"responses": map[string]interface{}{
						"200": map[string]interface{}{"description": "The queue without that message"},
						"400": errorResponseRef(),
						"404": errorResponseRef(),
					},
				},
			},
			"/coddy/sessions/{id}/background-tasks": map[string]interface{}{
				"get": map[string]interface{}{
					"summary":     "Background tasks of a session",
					"description": "Background run_evals_tool calls have kind automation. The command field holds the JavaScript source. They have no process exit code. Lists the tasks of the session: commands the agent started with **run_command** **`background: true`** (**kind** **command**) and subagent runs started with **spawn_agent** (**kind** **agent**, with **agent** **`{name, session_id, model, reasoning, input_tokens, output_tokens}`** naming the definition, the child session whose transcript **GET /coddy/sessions/{session_id}/messages** serves, the model the child runs on, the reasoning level it calls that model with (absent for a model that offers none) and what its model calls have spent so far: the input every call sent, summed, and the output generated, the call in flight estimated until the provider reports it; a system run also has **system** **true**, and a child with **isolation** **worktree** has **worktree** and **branch**, the git worktree it works in and its branch, the worktree gone once a run that left nothing there ended) and preview servers started with **preview_server** (**kind** **server**, with **url**: the address the static file server answers at; such a row has no process, **timeout_seconds** **0** means it runs until it is stopped). Each row carries **id**, **kind**, **label**, **command**, **status** (**queued**, **running**, **succeeded**, **failed**, **timed_out**, **stopped**, **orphaned**), **started_at**, **finished_at**, **exit_code**, **expected_seconds** (the model's own estimate), **timeout_seconds** (the hard limit), **notify_on_finish** (the task wakes the agent when it ends; recorded only where a wake can happen - a process that runs no waker, a subagent and a scheduled run never set it), **woke_agent** (the task's end started a turn: set when that turn begins, kept in the record, and what the web UI's bell on a finished card stands for), plus the server-computed **elapsed_seconds**, **overdue**, and **running**. A running **agent** row also carries **pending_permission** while a **detached** child - one whose spawning turn has ended - is blocked on a permission prompt: the payload of the SSE **permission** event (**sessionId** is the *child* session, **toolCall**, **options**) plus **parent_session_id**, **task_id**, **agent_name** and **asked_at**. The web UI shows it in the chat of the parent session; it is answered through **POST /coddy/sessions/{child}/permission**, announced on **GET /coddy/events** as **subagent_permission**, and never persisted. The task pool lives in the running **coddy** process; tasks recorded by an earlier process are merged in from the session bundle with status **orphaned**. Poll this endpoint for the status ticker: background tasks outlive the SSE stream of the turn that started them.",
					"parameters": []interface{}{
						map[string]interface{}{
							"name": "id", "in": "path", "required": true,
							"schema":      map[string]string{"type": "string"},
							"description": "Session id.",
						},
					},
					"responses": map[string]interface{}{
						"200": backgroundTaskResponse(true),
						"404": errorResponseRef(),
					},
				},
				"delete": map[string]interface{}{
					"summary":     "Clear the finished background tasks of a session",
					"description": "Drops every terminal task of the session, in memory and from the session bundle, and answers with **cleared**. Running tasks are left alone. History accumulates on its own and is deleted with the session, so this is the operator's explicit way to throw it away early.",
					"parameters": []interface{}{
						map[string]interface{}{
							"name": "id", "in": "path", "required": true,
							"schema":      map[string]string{"type": "string"},
							"description": "Session id.",
						},
					},
					"responses": map[string]interface{}{
						"200": map[string]interface{}{"description": "Number of cleared tasks"},
						"404": errorResponseRef(),
					},
				},
			},
			"/coddy/sessions/{id}/background-tasks/{task_id}": map[string]interface{}{
				"get": map[string]interface{}{
					"summary":     "One background task with its captured output",
					"description": "Returns the task row plus **output**. For commands this is the combined stdout and stderr captured so far. A successful automation task writes its JSON result here. Works while the task is still running. A task the pool no longer holds is answered from the session bundle log.",
					"parameters": []interface{}{
						map[string]interface{}{
							"name": "id", "in": "path", "required": true,
							"schema":      map[string]string{"type": "string"},
							"description": "Session id.",
						},
						map[string]interface{}{
							"name": "task_id", "in": "path", "required": true,
							"schema":      map[string]string{"type": "string"},
							"description": "Background task id (for example **bg_1**).",
						},
						map[string]interface{}{
							"name": "tail", "in": "query", "required": false,
							"schema":      map[string]string{"type": "integer"},
							"description": "Return only the last N lines of output. Omit for everything retained. A non-integer or negative value is a **400**. A log read back from the session bundle is capped at its last 256 KiB and flags the truncation.",
						},
					},
					"responses": map[string]interface{}{
						"200": backgroundTaskResponse(false),
						"400": errorResponseRef(),
						"404": errorResponseRef(),
					},
				},
			},
			"/coddy/sessions/{id}/background-tasks/{task_id}/stop": map[string]interface{}{
				"post": map[string]interface{}{
					"summary":     "Stop a running background task",
					"description": "Terminates the task and the whole process group it started, then returns the final row and its output. Stopping a task that already finished changes nothing and still returns **200**. An unknown id is a **404**; a task that exists but could not be terminated is a **500**, never a 404.",
					"parameters": []interface{}{
						map[string]interface{}{
							"name": "id", "in": "path", "required": true,
							"schema":      map[string]string{"type": "string"},
							"description": "Session id.",
						},
						map[string]interface{}{
							"name": "task_id", "in": "path", "required": true,
							"schema":      map[string]string{"type": "string"},
							"description": "Background task id (for example **bg_1**).",
						},
					},
					"responses": map[string]interface{}{
						"200": backgroundTaskResponse(false),
						"404": errorResponseRef(),
						"500": errorResponseRef(),
					},
				},
			},
			"/coddy/sessions/{id}/terminal": map[string]interface{}{
				"get": map[string]interface{}{
					"summary":     "Start or snapshot the integrated terminal",
					"description": "Starts one host shell in the session workspace when none exists and returns its bounded output (the last 512 KiB, decoded from the host console code page and stripped of terminal control sequences), shell path and running state. The process retains cwd and environment between commands; a shell nobody has read or written for 30 minutes is stopped by a sweep of the server. A read leaves a shell that has ended alone, so its last output and exit_error stay readable.",
					"parameters":  []interface{}{map[string]interface{}{"name": "id", "in": "path", "required": true, "schema": map[string]string{"type": "string"}, "description": "Session id."}},
					"responses":   map[string]interface{}{"200": map[string]interface{}{"description": "Terminal snapshot"}, "400": errorResponseRef(), "404": errorResponseRef(), "500": errorResponseRef()},
				},
				"post": map[string]interface{}{
					"summary":     "Write a command to the integrated terminal",
					"description": "Writes **input** followed by a newline to the chat's persistent host shell and returns the immediate snapshot. A command is one line: input holding a newline is refused with **409**, since the lines after the first would run unseen. A shell that has ended is replaced by a fresh one, so the endpoint never wedges; a failure to start one is a **500**.",
					"parameters":  []interface{}{map[string]interface{}{"name": "id", "in": "path", "required": true, "schema": map[string]string{"type": "string"}, "description": "Session id."}},
					"requestBody": map[string]interface{}{"required": true, "content": map[string]interface{}{"application/json": map[string]interface{}{"schema": map[string]interface{}{"type": "object", "required": []interface{}{"input"}, "properties": map[string]interface{}{"input": map[string]interface{}{"type": "string"}}}}}},
					"responses":   map[string]interface{}{"200": map[string]interface{}{"description": "Terminal snapshot"}, "400": errorResponseRef(), "404": errorResponseRef(), "409": errorResponseRef(), "500": errorResponseRef()},
				},
				"delete": map[string]interface{}{
					"summary":     "Restart the integrated terminal",
					"description": "Stops and forgets the chat's shell. The next GET or POST starts a clean shell in the session workspace.",
					"parameters":  []interface{}{map[string]interface{}{"name": "id", "in": "path", "required": true, "schema": map[string]string{"type": "string"}, "description": "Session id."}},
					"responses":   map[string]interface{}{"204": map[string]interface{}{"description": "Terminal stopped"}, "400": errorResponseRef(), "404": errorResponseRef()},
				},
			},
			"/coddy/subagents": map[string]interface{}{
				"get": map[string]interface{}{
					"summary": "Subagent definitions visible from a workspace",
					"description": "Lists the subagent definitions a session with this **cwd** would see: the embedded built-ins (**general**, **explore**, and the hidden orchestrator **crossreview**), user-scope files under **`~/.agents/agents`** and **`${CODDY_HOME}/agents`**, project-scope files under the workspace's **`.agents/agents`** and **`.coddy/agents`**, then the extra directories of **`subagents.dirs`**, later directories overriding earlier ones by name. " +
						"Each item carries **name**, **description**, **scope** (**builtin**, **user**, **project**), **path**, **digest** (SHA-256 of the file), **model**, **mode**, **builtin**, **hidden**, the bounds the definition declares (**tools**, **disallowed_tools**, **permission_mode**, **timeout_seconds**, **max_turns**, **background**, **spawns**, **role_bytes**; a bound the file does not declare is absent, which means it inherits) so an approval surface can show what it is approving, and the trust decision for this workspace: **trust** (**trusted** or **needs_approval**), mirrored as the booleans **trusted** and **needs_approval**. The role body itself is never served. Errors are **`{\"error\":{\"message\"}}`** JSON. " +
						"Under **`subagents.project_trust: ask`** a project-scope file needs a receipt for its current content; under **allow** it is trusted; under **deny** project directories are not read at all. **workspace** is the canonical path the receipts are keyed by and **policy** the effective project trust policy.",
					"operationId": "listSubagents",
					"parameters": []interface{}{
						map[string]interface{}{
							"name": "cwd", "in": "query", "required": false,
							"schema":      map[string]string{"type": "string"},
							"description": "Absolute workspace path. Defaults to the server's default cwd. A relative path is a **400**.",
						},
					},
					"responses": map[string]interface{}{
						"200": map[string]interface{}{
							"description": "Catalog for the workspace",
							"content": map[string]interface{}{
								"application/json": map[string]interface{}{
									"schema": map[string]interface{}{
										"type": "object",
										"properties": map[string]interface{}{
											"object":    map[string]string{"type": "string", "example": "coddy.subagent_list"},
											"workspace": map[string]string{"type": "string", "description": "Canonical workspace path the receipts are keyed by: the workspace, or for a linked git worktree the same folder of its main checkout, whose receipts the worktree shares."},
											"policy":    map[string]interface{}{"type": "string", "enum": []string{"ask", "allow", "deny"}},
											"items": map[string]interface{}{
												"type":  "array",
												"items": map[string]interface{}{"$ref": "#/components/schemas/SubagentCatalogEntry"},
											},
										},
										"required": []string{"object", "workspace", "policy", "items"},
									},
								},
							},
						},
						"400": errorResponseRef(),
					},
				},
			},
			"/coddy/subagents/{name}/trust": map[string]interface{}{
				"post": map[string]interface{}{
					"summary": "Approve a project subagent definition for a workspace",
					"description": "Records a receipt in **`<home>/subagents-trust.json`** binding the workspace, the definition name and the digest of its current file content, so **spawn_agent** may run it under **`subagents.project_trust: ask`**. Rewriting the file changes the digest and withdraws the approval. " +
						"Optional body **`{\"cwd\": ..., \"digest\": ...}`** selects the workspace (default: the server's default cwd) and names the content the operator was shown: a file rewritten since is refused with **409**. **404** when no definition of that name is visible from the workspace; **400** for a built-in or user-scope definition (nothing to approve), a malformed body, or a relative **cwd**. Answers with the refreshed catalog entry. Settings -> Subagents approves through this route.",
					"operationId": "trustSubagent",
					"parameters":  []interface{}{subagentNameParam()},
					"requestBody": subagentTrustRequestBody(),
					"responses": map[string]interface{}{
						"200": subagentEntryResponse("Approval recorded; the entry now reports **trusted**."),
						"400": errorResponseRef(),
						"404": errorResponseRef(),
						"409": errorResponseRef(),
						"500": errorResponseRef(),
					},
				},
			},
			"/coddy/subagents/{name}/untrust": map[string]interface{}{
				"post": map[string]interface{}{
					"summary":     "Withdraw a project subagent approval",
					"description": "Removes the receipt of the named definition for the workspace (optional body **`{\"cwd\": ...}`**, default: the server's default cwd). Withdrawing an approval that was never on file, or naming a built-in or user-scope definition, changes nothing and still answers with the current entry. **404** when no definition of that name is visible from the workspace; **400** for a malformed body or a relative **cwd**.",
					"operationId": "untrustSubagent",
					"parameters":  []interface{}{subagentNameParam()},
					"requestBody": subagentTrustRequestBody(),
					"responses": map[string]interface{}{
						"200": subagentEntryResponse("Approval withdrawn (or none was on file); the entry reports its current trust state."),
						"400": errorResponseRef(),
						"404": errorResponseRef(),
						"500": errorResponseRef(),
					},
				},
			},
			"/coddy/auth/me": map[string]interface{}{
				"get": map[string]interface{}{
					"summary": "Whether this server wants a sign-in, and whether the caller has one",
					"description": "Public: this is how the bundled UI decides between the sign-in screen and the app, so it answers without a credential. " +
						"**login_required** is true when OIDC is enabled or when a password account is configured (in `httpserver.login` or in CODDY_HTTP_USER / CODDY_HTTP_PASSWORD) and not switched off with `httpserver.login.enable: false`. " +
						"**auth_required** is true when any credential gates the API, including a bearer-only server the browser cannot sign in to. " +
						"**authenticated** reports this request: a live session cookie, or a valid bearer token. **user** and **expires_at** are present only for a signed-in browser. " +
						"**second_factor** is `totp` when the form also asks for a one-time code from an authenticator app (`httpserver.login.totp_secret`, enrolled in the web UI under Settings, Authentication). See https://coddy.dev/docs/operate/remote.",
					"operationId": "getAuthState",
					"security":    []interface{}{map[string]interface{}{}},
					"responses": map[string]interface{}{
						"200": map[string]interface{}{
							"description": "Sign-in state",
							"content": map[string]interface{}{
								"application/json": map[string]interface{}{
									"schema": map[string]interface{}{
										"type": "object",
										"properties": map[string]interface{}{
											"login_required":     map[string]string{"type": "boolean", "description": "Browser sign-in is configured."},
											"oidc_enabled":       map[string]string{"type": "boolean", "description": "External OIDC sign-in replaces the password, TOTP, Telegram and extension sign-in routes."},
											"auth_required":      map[string]string{"type": "boolean", "description": "Some credential gates /v1/* and /coddy/*."},
											"authenticated":      map[string]string{"type": "boolean", "description": "This request carries a valid session cookie or bearer token."},
											"mode":               map[string]interface{}{"type": "string", "enum": []string{"password"}, "description": "How a browser signs in. Absent when no form is configured."},
											"second_factor":      map[string]interface{}{"type": "string", "enum": []string{"totp"}, "description": "The form also asks for the six-digit one-time code of an authenticator app. Absent when the password alone signs in."},
											"remember_available": map[string]interface{}{"type": "boolean", "description": "Whether the sign-in form can issue a persistent cookie."},
											"user":               map[string]string{"type": "string", "description": "Signed-in account; absent otherwise."},
											"expires_at":         map[string]string{"type": "string", "format": "date-time", "description": "When the session ends; absent otherwise."},
											"telegram_login":     map[string]string{"type": "boolean", "description": "A page opened as the Telegram bot's Mini App can sign in with its launch data (POST /coddy/auth/telegram), the bot's admins only."},
											"browser_login":      map[string]string{"type": "boolean", "description": "A page opened in the side panel of Coddy for Browser can sign in with the ticket the extension's endpoint gave it (POST /coddy/auth/browser)."},
										},
										"required": []string{"login_required", "auth_required", "authenticated", "oidc_enabled"},
									},
								},
							},
						},
					},
				},
			},
			"/coddy/auth/login": map[string]interface{}{
				"post": map[string]interface{}{
					"summary": "Sign a browser in with the configured account",
					"description": "Public: it is the way through the gate, and it takes the password only. Optional `remember: true` requests the persistent cookie of `session_ttl_hours` (24 by default); omitted or false uses a browser-session cookie. On success sets an HttpOnly, SameSite=Strict `" + sessionCookieBaseName + "_<host digest>` cookie (Secure when the request arrived over TLS or through a proxy sending `X-Forwarded-Proto: https`). " +
						"When `httpserver.login.totp_secret` is set, a correct password signs nobody in yet: the answer is `second_factor: \"totp\"` with a `challenge` instead of a session, no cookie is set, and the challenge opens `POST /coddy/auth/login/verify` for one attempt within three minutes. " +
						"A wrong password and an unknown user get the same **401** and the same body (with `second_factor: \"totp\"` when codes are on); repeated failures from one non-loopback address are answered progressively more slowly. **400** when no sign-in is configured, **403** for a cross-site attempt, **503** when `httpserver.login.enable` is true with no account behind it. " +
						"API clients do not use this route: they present `Authorization: Bearer <token>` instead.",
					"operationId": "authLogin",
					"security":    []interface{}{map[string]interface{}{}},
					"requestBody": map[string]interface{}{
						"required": true,
						"content": map[string]interface{}{
							"application/json": map[string]interface{}{
								"schema": map[string]interface{}{
									"type": "object",
									"properties": map[string]interface{}{
										"user":     map[string]string{"type": "string"},
										"password": map[string]string{"type": "string", "format": "password"},
										"remember": map[string]interface{}{"type": "boolean", "default": false},
									},
									"required": []string{"user", "password"},
								},
							},
						},
					},
					"responses": map[string]interface{}{
						"200": map[string]interface{}{
							"description": "Signed in (the session cookie is set) or, with `httpserver.login.totp_secret`, the challenge the second step is taken with",
							"content": map[string]interface{}{
								"application/json": map[string]interface{}{
									"schema": map[string]interface{}{
										"oneOf": []interface{}{
											map[string]interface{}{
												"type":        "object",
												"description": "Signed in; the session cookie is set.",
												"properties": map[string]interface{}{
													"ok":         map[string]string{"type": "boolean"},
													"user":       map[string]string{"type": "string"},
													"expires_at": map[string]string{"type": "string", "format": "date-time"},
												},
												"required": []string{"ok", "user"},
											},
											map[string]interface{}{
												"type":        "object",
												"description": "Password accepted; the one-time code still has to be verified. No cookie is set.",
												"properties": map[string]interface{}{
													"second_factor": map[string]interface{}{"type": "string", "enum": []string{"totp"}},
													"challenge":     map[string]string{"type": "string", "description": "One-use token `POST /coddy/auth/login/verify` takes, good for three minutes and bound to the account it was issued for."},
												},
												"required": []string{"second_factor", "challenge"},
											},
										},
									},
								},
							},
						},
						"400": errorResponseRef(),
						"401": errorResponseRef(),
						"403": errorResponseRef(),
						"503": errorResponseRef(),
					},
				},
			},
			"/coddy/auth/login/verify": map[string]interface{}{
				"post": map[string]interface{}{
					"summary": "Complete a two-step sign-in with the one-time code",
					"description": "Public: the second step of the form for an account with `httpserver.login.totp_secret`. `challenge` is the token `POST /coddy/auth/login` answered with - single-use, three minutes to live, bound to the account it was issued for - and `code` is the six-digit code of the authenticator app (RFC 6238: SHA-1, 30-second step, one step of clock drift either way, each code accepted once) or one backup code of the shape `XXXXXXXX-XXXXXXXX`, each spent once. " +
						"On success sets the same session cookie `POST /coddy/auth/login` sets. **401** for an unknown, expired or spent challenge and for a wrong or reused code - the same body as a wrong password, counted against the same throttle - **400** for an unreadable body, **403** for a cross-site attempt, **500** when a spent backup code could not be recorded.",
					"operationId": "authLoginVerify",
					"security":    []interface{}{map[string]interface{}{}},
					"requestBody": map[string]interface{}{
						"required": true,
						"content": map[string]interface{}{
							"application/json": map[string]interface{}{
								"schema": map[string]interface{}{
									"type": "object",
									"properties": map[string]interface{}{
										"challenge": map[string]string{"type": "string"},
										"code":      map[string]string{"type": "string", "description": "Six-digit TOTP of the authenticator app, or one backup code."},
									},
									"required": []string{"challenge", "code"},
								},
							},
						},
					},
					"responses": map[string]interface{}{
						"200": map[string]interface{}{
							"description": "Signed in; the session cookie is set",
							"content": map[string]interface{}{
								"application/json": map[string]interface{}{
									"schema": map[string]interface{}{
										"type": "object",
										"properties": map[string]interface{}{
											"ok":         map[string]string{"type": "boolean"},
											"user":       map[string]string{"type": "string"},
											"expires_at": map[string]string{"type": "string", "format": "date-time"},
										},
										"required": []string{"ok", "user"},
									},
								},
							},
						},
						"400": errorResponseRef(),
						"401": errorResponseRef(),
						"403": errorResponseRef(),
						"500": errorResponseRef(),
					},
				},
			},
			"/coddy/auth/telegram": map[string]interface{}{
				"post": map[string]interface{}{
					"summary": "Sign a Telegram Mini App in with its launch data (the bot's admins only)",
					"description": "Public: the way through the gate for the web UI opened as the Telegram bot's Mini App. `init_data` is the launch data Telegram signed with the bot's token (`tgWebAppData`); the server checks the signature as Telegram documents for Mini Apps, refuses launch data older than an hour or used before, and signs in only a user listed in `gateways.telegram.admins`. " +
						"On success sets an HttpOnly, SameSite=Strict `" + tgSessionCookieBaseName + "_<host digest>` cookie that opens what the sign-in form's cookie opens, also behind a token-only gate; it ends when the bot's token changes, the bot is disabled or the person is no longer an admin. " +
						"**400** without an enabled Telegram bot with a token, **401** for bad, stale or replayed launch data, **403** for somebody who is not an admin, a cross-site attempt or a sign-in policy change before the session is issued, **500** when the record of used launches cannot be read or durably written; a launch may already be spent if the write committed before durability failed, so retry with a new Mini App launch.",
					"operationId": "authTelegram",
					"security":    []interface{}{map[string]interface{}{}},
					"requestBody": map[string]interface{}{
						"required": true,
						"content": map[string]interface{}{
							"application/json": map[string]interface{}{
								"schema": map[string]interface{}{
									"type":       "object",
									"properties": map[string]interface{}{"init_data": map[string]string{"type": "string"}},
									"required":   []string{"init_data"},
								},
							},
						},
					},
					"responses": map[string]interface{}{
						"200": map[string]interface{}{
							"description": "Signed in; the Mini App session cookie is set",
							"content": map[string]interface{}{
								"application/json": map[string]interface{}{
									"schema": map[string]interface{}{
										"type": "object",
										"properties": map[string]interface{}{
											"ok":         map[string]string{"type": "boolean"},
											"user":       map[string]string{"type": "string", "description": "`telegram:<user id>`"},
											"expires_at": map[string]string{"type": "string", "format": "date-time"},
										},
										"required": []string{"ok", "user"},
									},
								},
							},
						},
						"400": errorResponseRef(),
						"401": errorResponseRef(),
						"403": errorResponseRef(),
						"500": errorResponseRef(),
					},
				},
			},
			"/coddy/auth/browser": map[string]interface{}{
				"post": map[string]interface{}{
					"summary": "Sign the side panel of Coddy for Browser in with its ticket",
					"description": "Public: the way through the gate for the web UI the extension shows in its side panel. `ticket` is the one-time ticket the extension's endpoint (`browser.token`) gave a browser that connected with the extension key, over its socket (`panel/open`); it is good for one sign-in within a minute. " +
						"On success sets an HttpOnly, SameSite=Strict `" + browserSessionCookieBaseName + "_<host digest>` cookie that opens what the sign-in form's cookie opens, also behind a token-only gate; it ends when `browser.token` changes or `browser.enable` is turned off. " +
						"**400** without an enabled endpoint with a key, **401** for an unknown, used or expired ticket, **403** for a cross-site attempt.",
					"operationId": "authBrowser",
					"security":    []interface{}{map[string]interface{}{}},
					"requestBody": map[string]interface{}{
						"required": true,
						"content": map[string]interface{}{
							"application/json": map[string]interface{}{
								"schema": map[string]interface{}{
									"type":       "object",
									"properties": map[string]interface{}{"ticket": map[string]string{"type": "string"}},
									"required":   []string{"ticket"},
								},
							},
						},
					},
					"responses": map[string]interface{}{
						"200": map[string]interface{}{
							"description": "Signed in; the panel's session cookie is set",
							"content": map[string]interface{}{
								"application/json": map[string]interface{}{
									"schema": map[string]interface{}{
										"type": "object",
										"properties": map[string]interface{}{
											"ok":         map[string]string{"type": "boolean"},
											"user":       map[string]string{"type": "string", "description": "`browser:<browser id>`"},
											"expires_at": map[string]string{"type": "string", "format": "date-time"},
										},
										"required": []string{"ok", "user"},
									},
								},
							},
						},
						"400": errorResponseRef(),
						"401": errorResponseRef(),
						"403": errorResponseRef(),
					},
				},
			},
			"/coddy/auth/totp/setup": map[string]interface{}{
				"post": map[string]interface{}{
					"summary": "Start an authenticator enrollment",
					"description": "The enrollment the web UI runs under Settings, Authentication. Signed-in browser only: the request has to carry the session cookie and pass the same-origin check - a bearer token manages no second factor. " +
						"`secret` is optional: absent, a fresh 160-bit secret is generated; supplied, it is accepted in base32 or base16 (a string that decodes as both is read as base32) and canonicalized to base32. The answer carries the canonical secret, the `otpauth://` URI (`Coddy:<user>`, issuer `Coddy`, SHA-1, 6 digits, 30-second period) and `qr_png`, a PNG of that URI as a `data:` URL. Nothing is stored at this step: the key lands in `httpserver.login.totp_secret` only through `POST /coddy/auth/totp/enable` with a code the app already produces. " +
						"Answers are `Cache-Control: no-store`. **400** for an unreadable body or an unusable secret, **401** for no live session, **403** for a cross-site request, **500** when the setup could not be built.",
					"operationId": "authTotpSetup",
					"security":    []interface{}{map[string]interface{}{"cookieAuth": []interface{}{}}},
					"requestBody": map[string]interface{}{
						"content": map[string]interface{}{
							"application/json": map[string]interface{}{
								"schema": map[string]interface{}{
									"type": "object",
									"properties": map[string]interface{}{
										"secret": map[string]string{"type": "string", "description": "Base32 or base16 TOTP secret; a string that decodes as both is read as base32. Empty or absent generates one."},
									},
								},
							},
						},
					},
					"responses": map[string]interface{}{
						"200": map[string]interface{}{
							"description": "The enrollment material; nothing stored yet",
							"content": map[string]interface{}{
								"application/json": map[string]interface{}{
									"schema": map[string]interface{}{
										"type": "object",
										"properties": map[string]interface{}{
											"secret": map[string]string{"type": "string", "description": "The canonical base32 secret."},
											"uri":    map[string]string{"type": "string", "description": "The `otpauth://totp/...` URI."},
											"qr_png": map[string]string{"type": "string", "description": "A `data:image/png;base64,...` URL with the QR of `uri`."},
										},
										"required": []string{"secret", "uri", "qr_png"},
									},
								},
							},
						},
						"400": errorResponseRef(),
						"401": errorResponseRef(),
						"403": errorResponseRef(),
						"500": errorResponseRef(),
					},
				},
			},
			"/coddy/auth/totp/enable": map[string]interface{}{
				"post": map[string]interface{}{
					"summary": "Turn one-time codes on after a verified code",
					"description": "Finishes the enrollment `POST /coddy/auth/totp/setup` opened: the `code` the authenticator app shows for `secret` has to match before anything is written, so a scan that went wrong locks nobody out. On success `httpserver.login.totp_secret` and a fresh set of ten backup codes are written into `config.yaml` and the current browser receives a refreshed session and every other session the account opened before ends on its next request. " +
						"The answer's `codes` are the plaintext backup codes (`XXXXXXXX-XXXXXXXX`), shown once - the config keeps their SHA-256 hashes, and `backup_codes_generation` is the opaque id of the set. Same session-cookie and same-origin rules as the rest of the enrollment, `Cache-Control: no-store`. **400** for an invalid body, secret or code, **401** for no live session (a session that ended while the config lock was held included), **403** cross-site, **500** when the write could not be applied.",
					"operationId": "authTotpEnable",
					"security":    []interface{}{map[string]interface{}{"cookieAuth": []interface{}{}}},
					"requestBody": map[string]interface{}{
						"required": true,
						"content": map[string]interface{}{
							"application/json": map[string]interface{}{
								"schema": map[string]interface{}{
									"type": "object",
									"properties": map[string]interface{}{
										"secret": map[string]string{"type": "string"},
										"code":   map[string]string{"type": "string", "description": "Six-digit code the app shows for `secret`."},
									},
									"required": []string{"secret", "code"},
								},
							},
						},
					},
					"responses": map[string]interface{}{
						"200": map[string]interface{}{
							"description": "One-time codes on; the plaintext backup codes, shown once",
							"content": map[string]interface{}{
								"application/json": map[string]interface{}{
									"schema": map[string]interface{}{
										"type": "object",
										"properties": map[string]interface{}{
											"codes":                   map[string]interface{}{"type": "array", "items": map[string]string{"type": "string"}, "description": "Ten backup codes in plaintext; the config keeps only their hashes."},
											"backup_codes_generation": map[string]string{"type": "string", "description": "Opaque id of the backup-code set."},
										},
										"required": []string{"codes", "backup_codes_generation"},
									},
								},
							},
						},
						"400": errorResponseRef(),
						"401": errorResponseRef(),
						"403": errorResponseRef(),
						"500": errorResponseRef(),
					},
				},
			},
			"/coddy/auth/totp/disable": map[string]interface{}{
				"post": map[string]interface{}{
					"summary":     "Turn one-time codes off",
					"description": "Clears `httpserver.login.totp_secret` and the backup-code set from `config.yaml`; the password alone signs in afterwards, the current browser receives a refreshed session, and every other session the account opened ends on its next request. Same session-cookie and same-origin rules as the rest of the enrollment. **401** for no live session, **403** cross-site, **500** when the write could not be applied.",
					"operationId": "authTotpDisable",
					"security":    []interface{}{map[string]interface{}{"cookieAuth": []interface{}{}}},
					"responses": map[string]interface{}{
						"200": map[string]interface{}{
							"description": "One-time codes off",
							"content": map[string]interface{}{
								"application/json": map[string]interface{}{
									"schema": map[string]interface{}{
										"type": "object",
										"properties": map[string]interface{}{
											"ok": map[string]string{"type": "boolean"},
										},
										"required": []string{"ok"},
									},
								},
							},
						},
						"401": errorResponseRef(),
						"403": errorResponseRef(),
						"500": errorResponseRef(),
					},
				},
			},
			"/coddy/auth/backup-codes/regenerate": map[string]interface{}{
				"post": map[string]interface{}{
					"summary": "Issue a new set of backup codes",
					"description": "Replaces the backup-code set of an account that has one-time codes on: ten new codes are written into `config.yaml` and the old set stops working, while the spent codes of the old set stay spent - the ledger in `$CODDY_HOME/webauth-backup-consumed.json` records consumed codes across generations. " +
						"The answer's `codes` are the plaintext codes, shown once; `backup_codes_generation` is the opaque id of the new set. Same session-cookie and same-origin rules as the rest of the enrollment, `Cache-Control: no-store`. **400** when one-time codes are not on, **401** for no live session, **403** cross-site, **500** when the write could not be applied.",
					"operationId": "authBackupCodesRegenerate",
					"security":    []interface{}{map[string]interface{}{"cookieAuth": []interface{}{}}},
					"responses": map[string]interface{}{
						"200": map[string]interface{}{
							"description": "The new plaintext backup codes, shown once",
							"content": map[string]interface{}{
								"application/json": map[string]interface{}{
									"schema": map[string]interface{}{
										"type": "object",
										"properties": map[string]interface{}{
											"codes":                   map[string]interface{}{"type": "array", "items": map[string]string{"type": "string"}},
											"backup_codes_generation": map[string]string{"type": "string", "description": "Opaque id of the new backup-code set."},
										},
										"required": []string{"codes", "backup_codes_generation"},
									},
								},
							},
						},
						"400": errorResponseRef(),
						"401": errorResponseRef(),
						"403": errorResponseRef(),
						"500": errorResponseRef(),
					},
				},
			},
			"/coddy/browser/setup": map[string]interface{}{
				"get": map[string]interface{}{
					"summary":     "What the settings screen needs while a browser is being connected",
					"description": "Coddy for Browser: whether the endpoint has an extension key (`browser.token`) and which browsers are on its socket right now, as each named itself in `initialize`. The Browser tab of Settings reads it while a person connects a browser, so the card can say that it is waiting for the extension, then that the browser arrived, and list the browsers connected now. Unlike the two routes below it is not gated on `browser.serve_remote`: whoever holds this server's credentials is configuring this very endpoint, and the answer carries no key, no tab and no address.",
					"operationId": "browserSetup",
					"responses": map[string]interface{}{
						"200": map[string]interface{}{
							"description": "The endpoint's state",
							"content": map[string]interface{}{
								"application/json": map[string]interface{}{
									"schema": map[string]interface{}{
										"type": "object",
										"properties": map[string]interface{}{
											"key_set": map[string]interface{}{"type": "boolean", "description": "browser.token is set, so the endpoint can accept an extension."},
											"connected": map[string]interface{}{
												"type": "array",
												"items": map[string]interface{}{
													"type": "object",
													"properties": map[string]interface{}{
														"id":      map[string]string{"type": "string", "description": "The browser's id on this endpoint."},
														"name":    map[string]string{"type": "string", "description": "What the extension called this browser."},
														"version": map[string]string{"type": "string", "description": "Its version, when the extension gave one."},
													},
													"required": []string{"id", "name"},
												},
												"description": "The browsers on the socket right now.",
											},
										},
										"required": []string{"key_set", "connected"},
									},
								},
							},
						},
						"401": errorResponseRef(),
						"404": errorResponseRef(),
					},
				},
			},
			"/browser/v1/connect": map[string]interface{}{
				"get": map[string]interface{}{
					"summary":     "Open the Coddy for Browser WebSocket",
					"description": "The extension sends its key in the first `initialize` message after the upgrade. This endpoint does not use HTTP API credentials.",
					"operationId": "browserConnect",
					"security":    []interface{}{},
					"parameters": []interface{}{
						map[string]interface{}{"in": "header", "name": "Origin", "required": true, "schema": map[string]string{"type": "string"}, "description": "A chrome-extension://, moz-extension://, or safari-web-extension:// origin."},
						map[string]interface{}{"in": "header", "name": "Connection", "required": true, "schema": map[string]string{"type": "string"}, "description": "Must include the Upgrade token."},
						map[string]interface{}{"in": "header", "name": "Upgrade", "required": true, "schema": map[string]string{"type": "string", "example": "websocket"}},
						map[string]interface{}{"in": "header", "name": "Sec-WebSocket-Key", "required": true, "schema": map[string]string{"type": "string"}},
						map[string]interface{}{"in": "header", "name": "Sec-WebSocket-Version", "required": true, "schema": map[string]string{"type": "string", "example": "13"}},
					},
					"responses": map[string]interface{}{
						"101": map[string]interface{}{"description": "Switching protocols to WebSocket"},
						"400": map[string]interface{}{"description": "Missing or invalid WebSocket upgrade, regardless of Accept-Encoding"},
						"403": map[string]interface{}{"description": "Missing or invalid extension origin"},
						"404": map[string]interface{}{"description": "Browser endpoint disabled or no extension key configured"},
					},
				},
			},
			"/coddy/browser/v1/browsers": map[string]interface{}{
				"get": map[string]interface{}{
					"summary": "List the browsers connected to this server, for a chat of another Coddy process",
					"description": "Coddy for Browser: the browsers whose extension connected to this server and the tabs they share, as the chat `node`/`session_id` sees them (`yours` for its own tab group, `busy` for another chat's). A console or an editor on this machine and the nodes of the swarm call it, behind this server's ordinary credentials; the extension key does not open it. " +
						"**404** unless `browser.serve_remote` is on (and `browser.token` set).",
					"operationId": "browserList",
					"parameters": []interface{}{
						map[string]interface{}{"name": "node", "in": "query", "schema": map[string]string{"type": "string"}, "description": "Where the calling chat runs, as it names itself."},
						map[string]interface{}{"name": "session_id", "in": "query", "schema": map[string]string{"type": "string"}, "description": "The calling chat's session id."},
					},
					"responses": map[string]interface{}{
						"200": map[string]interface{}{
							"description": "The connected browsers",
							"content": map[string]interface{}{
								"application/json": map[string]interface{}{
									"schema": map[string]interface{}{
										"type": "object",
										"properties": map[string]interface{}{
											"browsers": map[string]interface{}{"type": "array", "items": browserSnapshotSchema()},
										},
										"required": []string{"browsers"},
									},
								},
							},
						},
						"400": errorResponseRef(),
						"401": errorResponseRef(),
						"404": errorResponseRef(),
					},
				},
			},
			"/coddy/browser/v1/call": map[string]interface{}{
				"post": map[string]interface{}{
					"summary": "Ask a browser connected to this server for one action, for a chat of another Coddy process",
					"description": "Coddy for Browser: one action of the `browser` tool (`snapshot`, `click`, `navigate`, `upload_file`, `download_file` and the rest; docs/reference/browser-protocol.md) sent to the extension of `browser_id`. The calling chat owns tabs as `<node>/<session_id>`, and the extension asks the person before its first action and before every new website. `upload_file` carries the file in `file` (base64 `data`), `download_file` names it there and gets the bytes back in the answer, 32 MiB at most. The call lasts as long as the action and is never retried; dropping the request cancels it. " +
						"**404** unless `browser.serve_remote` is on, **400** for an invalid caller or body, **409** when the browser refuses or fails the action (the message says why), **413** for a file over the limit.",
					"operationId": "browserCall",
					"requestBody": map[string]interface{}{
						"required": true,
						"content": map[string]interface{}{
							"application/json": map[string]interface{}{
								"schema": map[string]interface{}{
									"type": "object",
									"properties": map[string]interface{}{
										"browser_id": map[string]string{"type": "string"},
										"action":     map[string]string{"type": "string"},
										"tab_id":     map[string]string{"type": "integer"},
										"params":     map[string]string{"type": "object", "description": "The action's parameters, as the browser tool takes them."},
										"caller": map[string]interface{}{
											"type": "object",
											"properties": map[string]interface{}{
												"node":       map[string]string{"type": "string", "description": "Where the chat runs: 1 to 64 letters, digits, dots, dashes or underscores. Shown to the person, not trusted."},
												"session_id": map[string]string{"type": "string"},
												"title":      map[string]string{"type": "string", "description": "Names the chat's tab group."},
											},
											"required": []string{"node", "session_id"},
										},
										"file": browserFileSchema(),
									},
									"required": []string{"browser_id", "action", "caller"},
								},
							},
						},
					},
					"responses": map[string]interface{}{
						"200": map[string]interface{}{
							"description": "What the extension answered",
							"content": map[string]interface{}{
								"application/json": map[string]interface{}{
									"schema": map[string]interface{}{
										"type": "object",
										"properties": map[string]interface{}{
											"result": map[string]string{"type": "object", "description": "The extension's answer, untrusted page data."},
											"file":   browserFileSchema(),
										},
									},
								},
							},
						},
						"400": errorResponseRef(),
						"401": errorResponseRef(),
						"404": errorResponseRef(),
						"409": errorResponseRef(),
						"413": errorResponseRef(),
					},
				},
			},
			oidcStartPath:      authOIDCStartOperation(),
			oidcCallbackPath:   authRedirectOperation("completeOIDCSignIn", "Complete external browser sign-in", "303 to the Coddy root with a new opaque session cookie, after validating the ID token and exact operator role.", "400", "401", "429", "503"),
			logoutContinuePath: authRedirectOperation("continueBrowserLogout", "Continue browser logout", "303 to the configured static destination once for a valid continuation, otherwise to the Coddy root."),
			"/coddy/auth/logout": map[string]interface{}{
				"post": map[string]interface{}{
					"summary":     "End the browser session on the server",
					"description": "Drops the session server-side and expires the cookie - the sign-in form's and, when the browser holds one, the Telegram Mini App's (`" + tgSessionCookieBaseName + "_<host digest>`) and the Coddy for Browser side panel's (`" + browserSessionCookieBaseName + "_<host digest>`) - so a copy of it taken elsewhere stops working too. Idempotent: a request with no cookie, or with one this server no longer knows, still answers **200**. **403** for a cross-site attempt. Also atomically revokes external sessions and pending external sign-in. When the response carries `X-Coddy-Logout-Continue: 1`, the browser may navigate to `GET /coddy/auth/logout/continue`.",
					"operationId": "authLogout",
					"security":    []interface{}{map[string]interface{}{}},
					"responses": map[string]interface{}{
						"200": map[string]interface{}{
							"description": "Signed out",
							"headers":     map[string]any{logoutContinueHeader: map[string]any{"description": "1 when this browser may navigate to the same-origin logout continuation.", "schema": map[string]any{"type": "string", "enum": []string{"1"}}}},
							"content": map[string]interface{}{
								"application/json": map[string]interface{}{
									"schema": map[string]interface{}{
										"type":       "object",
										"properties": map[string]interface{}{"ok": map[string]string{"type": "boolean"}},
										"required":   []string{"ok"},
									},
								},
							},
						},
						"403": errorResponseRef(),
					},
				},
			},
			"/coddy/hooks": map[string]interface{}{
				"get": map[string]interface{}{
					"summary": "Hook definition files visible from a workspace",
					"description": "Lists the hook definition files a session with this **cwd** would load, in load order (**`hooks.files`**: the operator's **`${CODDY_HOME}/hooks.json`**, then the workspace's **`.claude/settings.json`**, **`.claude/settings.local.json`** and **`.coddy/hooks.json`**). " +
						"Each item carries **file** (the name receipts use: the workspace-relative path for project scope, the absolute path otherwise), **path**, **scope** (**user**, **project**), **digest** (SHA-256 of the file), the trust decision for this workspace (**trust**, mirrored as **trusted** and **needs_approval**), **error** for a file that does not parse, **warnings**, and **hooks**: one row per handler with its event, matcher, command and flags. " +
						"Under **`hooks.project_trust: ask`** a project-scope file needs a receipt for its current content before any of its hooks runs; under **allow** it is trusted; under **deny** project files are not read at all. **workspace** is the canonical path the receipts are keyed by and **policy** the effective project trust policy. See https://coddy.dev/docs/features/hooks.",
					"operationId": "listHooks",
					"parameters": []interface{}{
						map[string]interface{}{
							"name": "cwd", "in": "query", "required": false,
							"schema":      map[string]string{"type": "string"},
							"description": "Absolute workspace path. Defaults to the server's default cwd. A relative path is a **400**.",
						},
					},
					"responses": map[string]interface{}{
						"200": map[string]interface{}{
							"description": "Catalog for the workspace",
							"content": map[string]interface{}{
								"application/json": map[string]interface{}{
									"schema": map[string]interface{}{
										"type": "object",
										"properties": map[string]interface{}{
											"object":    map[string]string{"type": "string", "example": "coddy.hook_list"},
											"workspace": map[string]string{"type": "string", "description": "Canonical workspace path the receipts are keyed by: the workspace, or for a linked git worktree the same folder of its main checkout, whose receipts the worktree shares."},
											"policy":    map[string]interface{}{"type": "string", "enum": []string{"ask", "allow", "deny"}},
											"items": map[string]interface{}{
												"type":  "array",
												"items": map[string]interface{}{"$ref": "#/components/schemas/HookCatalogEntry"},
											},
										},
										"required": []string{"object", "workspace", "policy", "items"},
									},
								},
							},
						},
						"400": errorResponseRef(),
					},
				},
			},
			"/coddy/hooks/trust": map[string]interface{}{
				"post": map[string]interface{}{
					"summary": "Approve a project hooks file for a workspace",
					"description": "Records a receipt in **`<home>/hooks-trust.json`** binding the workspace, the file and the digest of its current content, so its hooks run under **`hooks.project_trust: ask`** from the next turn. Rewriting the file changes the digest and withdraws the approval. " +
						"Body **`{\"cwd\": ..., \"file\": ...}`**: **cwd** selects the workspace (default: the server's default cwd; it must be the session's server-side workspace, since receipts are keyed by that path) and **file** names the file as **GET /coddy/hooks** lists it. **404** when no such file is visible from the workspace; **400** for a user-scope file (nothing to approve), a file that does not parse, a missing **file**, a malformed body, or a relative **cwd**. Answers with the refreshed catalog entry.",
					"operationId": "trustHooksFile",
					"requestBody": hookTrustRequestBody(),
					"responses": map[string]interface{}{
						"200": hookEntryResponse("Approval recorded; the entry now reports **trusted**."),
						"400": errorResponseRef(),
						"404": errorResponseRef(),
						"500": errorResponseRef(),
					},
				},
			},
			"/coddy/hooks/untrust": map[string]interface{}{
				"post": map[string]interface{}{
					"summary":     "Withdraw a project hooks file approval",
					"description": "Removes the receipt of the named file for the workspace (same body as the trust route). Withdrawing an approval that was never on file changes nothing and still answers with the current entry. **404** when no such file is visible from the workspace; **400** for a missing **file**, a malformed body or a relative **cwd**.",
					"operationId": "untrustHooksFile",
					"requestBody": hookTrustRequestBody(),
					"responses": map[string]interface{}{
						"200": hookEntryResponse("Approval withdrawn (or none was on file); the entry reports its current trust state."),
						"400": errorResponseRef(),
						"404": errorResponseRef(),
						"500": errorResponseRef(),
					},
				},
			},
			"/coddy/sessions/{id}": map[string]interface{}{
				"patch": map[string]interface{}{
					"summary": "Patch session composer metadata",
					"description": "Set **title** (pinned title), **tags** (the session's labels), **archived** (put the session aside or take it back), **pinned** (hold it at the top of every listing), **selectedModelId** (YAML **`models[].model`** selector for this session, empty to go back to the configured agent model), **selectedReasoning** (reasoning level; one of the effective model's **`reasoning_levels`**, **`off`** where the provider can turn thinking off, empty to clear), **selectedToolset** (a **`toolsets[].name`** preset the session is offered its tools by, or **`default`** for every tool of the mode; kept in **`session.json`**), **mode** (**agent**, **plan**, **ask**), **permissionMode** (**ask**, **accept_edits**, **bypass**; persisted as **`session.json.sessionPermissionMode`**, so it survives a restart; a change for the session also becomes the mode new sessions start in), and/or **markActivityRead** (boolean) to advance the read cursor for **activitySeq**. " +
						"With **turns** > 0 the settings of the request change for that many turns instead of for the session (the **`--count=N`** of a command). Settings go through the same setter as every other surface: the answer carries the whole **settings** snapshot, and every client watching the session hears **event: session_settings**. " +
						"**tags** replaces the whole set rather than merging into it, so an empty array clears them; omitting the field leaves them alone. Values are normalized (lower case, inner whitespace as a hyphen, duplicates dropped, at most 8 of at most 32 characters). " +
						"**titleIfUnpinned** marks **title** as a suggestion rather than a rename: the describe call that names a new chat sends it, and the title is then stored only while the session has no pinned title of its own, so a name written during that first turn (in the chat header, or by the agent's **session_describe** tool) is not overwritten by an answer that was already in flight. The response reports the title the session kept. " +
						"**markActivityRead** updates only activity counters in **session.json** and does not change **updatedAt** (history order stays stable until new chat content is saved).",
					"parameters": []interface{}{
						map[string]interface{}{
							"name": "id", "in": "path", "required": true,
							"schema":      map[string]string{"type": "string"},
							"description": "Session id.",
						},
					},
					"requestBody": map[string]interface{}{
						"required": true,
						"content": map[string]interface{}{
							"application/json": map[string]interface{}{
								"schema": map[string]interface{}{
									"type": "object",
									"properties": map[string]interface{}{
										"title": map[string]string{"type": "string"},
										"tags": map[string]interface{}{
											"type":  "array",
											"items": map[string]string{"type": "string"},
										},
										"archived":          map[string]string{"type": "boolean"},
										"pinned":            map[string]string{"type": "boolean"},
										"selectedModelId":   map[string]string{"type": "string"},
										"selectedReasoning": map[string]string{"type": "string"},
										"selectedToolset":   map[string]string{"type": "string"},
										"mode":              map[string]interface{}{"type": "string", "enum": []string{"agent", "plan", "ask"}},
										"permissionMode":    map[string]interface{}{"type": "string", "enum": []string{"ask", "accept_edits", "bypass"}},
										"turns":             map[string]interface{}{"type": "integer", "minimum": 0, "maximum": session.MaxOverrideTurns},
										"titleIfUnpinned":   map[string]string{"type": "boolean"},
										"markActivityRead":  map[string]string{"type": "boolean"},
									},
								},
							},
						},
					},
					"responses": map[string]interface{}{
						"200": map[string]interface{}{"description": "Patched session"},
						"400": errorResponseRef(),
						"404": errorResponseRef(),
					},
				},
				"delete": map[string]interface{}{
					"summary": "Delete a persisted session",
					"description": "Removes the whole session directory (messages, **`tool_calls/`**, **`stats.json`**, assets, background task logs) and the in-memory MCP clients, after stopping anything the session left running. " +
						"The delete covers the session tree: every child session spawned by **spawn_agent** (found by **parentSessionId**, nested descendants included) goes with it. The task representing each child run is stopped and awaited first, root to leaf, then every remaining task of every node, and only then are the bundles removed deepest first. Prompt locks are held where supported, and detected foreign active process tasks prevent removal; arbitrary writers are not excluded. Deleting a child session directly removes that child and its own descendants and stops its task in the parent's tasks drawer. " +
						"Deleting an id with no bundle on disk still answers **200**.",
					"operationId": "coddySessionDelete",
					"parameters": []interface{}{
						map[string]interface{}{
							"name": "id", "in": "path", "required": true,
							"schema":      map[string]string{"type": "string"},
							"description": "Session id.",
						},
					},
					"responses": map[string]interface{}{
						"200": map[string]interface{}{
							"description": "Session deleted",
							"content": map[string]interface{}{
								"application/json": map[string]interface{}{
									"schema": map[string]interface{}{
										"type": "object",
										"properties": map[string]interface{}{
											"object": map[string]string{"type": "string"},
											"id":     map[string]string{"type": "string"},
										},
									},
								},
							},
						},
						"400": errorResponseRef(),
						"409": map[string]interface{}{
							"description": "No bundles were removed: a cancelled turn or stopped task did not settle, the tree kept growing, another process held a prompt lock, or a foreign active task was detected. The response identifies the affected session for unsettled tasks and foreign work. Retry once the tree is quiet.",
							"content": map[string]interface{}{
								"application/json": map[string]interface{}{
									"schema": map[string]interface{}{"$ref": "#/components/schemas/ErrorEnvelope"},
								},
							},
						},
						"500": map[string]interface{}{"description": "Delete failed. A removal failure may have already removed some files or descendant bundles; preflight failures do not remove bundles.", "content": map[string]interface{}{"application/json": map[string]interface{}{"schema": map[string]interface{}{"$ref": "#/components/schemas/ErrorEnvelope"}}}},
						"503": errorResponseRef(),
					},
				},
			},
			"/coddy/sessions/{id}/rewind": map[string]interface{}{
				"post": map[string]interface{}{
					"summary": "Rewind the session history to a user message",
					"description": "Truncates the conversation **in place**: the user message at **userMessageIndex** (0-based over **`user`** rows, a background wake counting as one) and everything after it are dropped, so resending an edited version of that message continues the same session rather than forking a new one. " +
						"The truncation bumps **messagesRev**, removes legacy **branches.json** and **diffs/** artifacts from the bundle, clears a pending permission prompt whose tool call left the transcript, moves the **`tool_calls/`** entries and **`ui_log`** rows of the dropped turns into the bundle's undo snapshot, which **POST /coddy/sessions/{id}/rewind/undo** restores. " +
						"A **`session_rewound`** event is published on **`GET /coddy/events`** so other watchers of the session refetch their transcript. The session must be idle: a turn in flight is refused.",
					"operationId": "coddyRewind",
					"parameters": []interface{}{
						map[string]interface{}{
							"name": "id", "in": "path", "required": true,
							"schema":      map[string]string{"type": "string"},
							"description": "Session id.",
						},
					},
					"requestBody": map[string]interface{}{
						"required": true,
						"content": map[string]interface{}{
							"application/json": map[string]interface{}{
								"schema": map[string]interface{}{
									"type":     "object",
									"required": []interface{}{"userMessageIndex"},
									"properties": map[string]interface{}{
										"userMessageIndex": map[string]interface{}{
											"type": "integer", "minimum": 0,
											"description": "0-based index of the user message the history rewinds to (the message itself is dropped).",
										},
									},
								},
							},
						},
					},
					"responses": map[string]interface{}{
						"200": map[string]interface{}{
							"description": "History truncated in place",
							"content": map[string]interface{}{
								"application/json": map[string]interface{}{
									"schema": map[string]interface{}{
										"type": "object",
										"properties": map[string]interface{}{
											"object":      map[string]string{"type": "string"},
											"sessionId":   map[string]string{"type": "string"},
											"messagesRev": map[string]string{"type": "integer"},
										},
									},
								},
							},
						},
						"400": errorResponseRef(),
						"404": errorResponseRef(),
						"409": map[string]interface{}{
							"description": "The session is a read-only transcript (a subagent child or the session of a scheduler job), or a turn is in flight.",
							"content": map[string]interface{}{
								"application/json": map[string]interface{}{
									"schema": map[string]interface{}{"$ref": "#/components/schemas/ErrorEnvelope"},
								},
							},
						},
						"500": errorResponseRef(),
					},
				},
			},
			"/coddy/sessions/{id}/changes": map[string]interface{}{
				"get": map[string]interface{}{
					"summary": "List what git reports for the session's folder",
					"description": "The working copy changes of the session's folder, as git reports them: every tracked file that differs from **`HEAD`** (staged or not) and every new file git does not ignore, whoever made the change - the agent, a shell command or an editor next to it. Nothing is recorded per turn. " +
						"When the session runs in a subfolder of a repository only that folder is reported, by paths relative to it. Without the git binary on PATH the server answers through its built-in implementation, which does not detect renames (a staged rename reads as a deletion plus an addition). " +
						"**`status`** is **`added`**, **`modified`**, or **`deleted`**; a **`binary`** file carries no line counts and no patch. " +
						"Each row carries a **`digest`**, a SHA-256 fingerprint of its status and both raw sides, plus **`image`** (a raster image told by its bytes) broken down per side as **`beforeImage`** and **`afterImage`**, and **`beforeSize`** and **`afterSize`** - the exact byte lengths of the two sides - so a viewer can fingerprint, size and render the file without fetching its content. " +
						"By default only stats are returned - **`include=patch`** adds the unified diff and **`include=content`** the decoded before/after sides (both may be combined, comma separated). " +
						"A patch cut short at 256 KB sets **`truncated`**; **`additions`** and **`deletions`** still describe the whole file. " +
						"New files are read up to 500 of them and 2 MB each, regular files only; **`skipped`** counts the ones left out (a symbolic link and a nested repository included). In a repository with no commit yet, every file of the index is an addition. **`vcs`** is **`git`**, or empty when the folder is in no repository, and the list is then empty. " +
						"This is what the SPA's edits window and git's count on the plate over the composer read.",
					"operationId": "coddySessionChangesList",
					"parameters": []interface{}{
						map[string]interface{}{
							"name": "id", "in": "path", "required": true,
							"schema":      map[string]string{"type": "string"},
							"description": "Session id.",
						},
						map[string]interface{}{
							"name": "include", "in": "query", "required": false,
							"schema":      map[string]string{"type": "string"},
							"description": "Comma-separated extras: `patch`, `content`.",
						},
					},
					"responses": map[string]interface{}{
						"200": map[string]interface{}{
							"description": "Working copy changes",
							"content": map[string]interface{}{
								"application/json": map[string]interface{}{
									"schema": map[string]interface{}{
										"type": "object",
										"properties": map[string]interface{}{
											"object":    map[string]string{"type": "string"},
											"sessionId": map[string]string{"type": "string"},
											"vcs": map[string]interface{}{
												"type":        "string",
												"enum":        []interface{}{"git", ""},
												"description": "`git` when the folder is inside a repository, empty otherwise.",
											},
											"skipped": map[string]interface{}{
												"type":        "integer",
												"description": "New files not listed: past the cap of 500, larger than 2 MB, or not a regular file (a symbolic link, a nested repository).",
											},
											"files": map[string]interface{}{
												"type":  "array",
												"items": sessionChangeFileSchema(),
											},
											"totals": map[string]interface{}{
												"type": "object",
												"properties": map[string]interface{}{
													"files":     map[string]string{"type": "integer"},
													"additions": map[string]string{"type": "integer"},
													"deletions": map[string]string{"type": "integer"},
												},
											},
										},
									},
								},
							},
						},
						"400": errorResponseRef(),
						"404": errorResponseRef(),
						"500": errorResponseRef(),
					},
				},
			},
			"/coddy/sessions/{id}/worktree": map[string]interface{}{
				"get": map[string]interface{}{
					"summary": "What leaving the session's worktree would touch",
					"description": "The linked git worktree the session works in and what removing it would touch, read before the web UI asks whether to keep the worktree or remove it. Changes nothing. " +
						"**`in_worktree`** is false in the main checkout and outside git, and the other fields are then empty. **`uncommitted`** counts changed, staged and untracked entries; **`unpushed`** the commits no remote branch holds; **`loose_commit`** names a commit no branch, remote branch or tag holds (a detached HEAD with work of its own). " +
						"**`removable`** says whether the worktree can be removed now, **`needs_discard`** whether only by discarding its uncommitted work (kept as a snapshot under `refs/coddy/worktree-snapshots/`), and **`refusal`** why not: a worktree Coddy did not open, a locked one, loose commits, initialised submodules, **`nested`** git repositories of their own among its untracked folders, **`other_sessions`** that work in it, or **`running_tasks`** of any session there. " +
						"The same checks refuse `worktree_exit` with `action: remove` and `/worktree exit --remove`.",
					"operationId": "coddySessionWorktree",
					"parameters": []interface{}{
						map[string]interface{}{
							"name": "id", "in": "path", "required": true,
							"schema":      map[string]string{"type": "string"},
							"description": "Session id.",
						},
					},
					"responses": map[string]interface{}{
						"200": map[string]interface{}{
							"description": "The session's worktree",
							"content": map[string]interface{}{
								"application/json": map[string]interface{}{
									"schema": map[string]interface{}{
										"type": "object",
										"properties": map[string]interface{}{
											"object":        map[string]string{"type": "string"},
											"sessionId":     map[string]string{"type": "string"},
											"in_worktree":   map[string]string{"type": "boolean"},
											"path":          map[string]string{"type": "string"},
											"branch":        map[string]string{"type": "string"},
											"main_checkout": map[string]string{"type": "string"},
											"managed":       map[string]interface{}{"type": "boolean", "description": "The worktree is under the main checkout's `.coddy/worktrees/`, the only kind Coddy removes."},
											"uncommitted":   map[string]string{"type": "integer"},
											"unpushed":      map[string]string{"type": "integer"},
											"loose_commit":  map[string]string{"type": "string"},
											"locked":        map[string]string{"type": "boolean"},
											"submodules":    map[string]string{"type": "boolean"},
											"nested": map[string]interface{}{
												"type": "array", "items": map[string]string{"type": "string"},
												"description": "Untracked folders that are git repositories of their own, relative to the worktree: a snapshot cannot keep them, so they refuse a removal.",
											},
											"other_sessions": map[string]interface{}{
												"type": "array",
												"items": map[string]interface{}{
													"type": "object",
													"properties": map[string]interface{}{
														"id":    map[string]string{"type": "string"},
														"title": map[string]string{"type": "string"},
													},
												},
											},
											"running_tasks": map[string]string{"type": "integer"},
											"removable":     map[string]string{"type": "boolean"},
											"needs_discard": map[string]string{"type": "boolean"},
											"refusal":       map[string]string{"type": "string"},
										},
									},
								},
							},
						},
						"400": errorResponseRef(),
						"404": errorResponseRef(),
						"500": errorResponseRef(),
					},
				},
			},
			"/coddy/sessions/{id}/changes/file": map[string]interface{}{
				"get": map[string]interface{}{
					"summary": "Read one changed file of the session's folder",
					"description": "One file of **GET .../changes**, always carrying **`patch`**, **`before`** and **`after`**; only that file is read. " +
						"**`path`** is matched against what git reports, never resolved on disk, so this route cannot be pointed at a file outside the change set: an unchanged, ignored, unknown or traversing path yields **404**. Either separator names the same file. " +
						"With **`raw=1`** the route serves the exact bytes of one side instead of the JSON document: **`side`** picks **`before`** (default) or **`after`**, the Content-Type is the raster format the bytes carry (PNG, JPEG, GIF, WebP, BMP), a side the file does not have is **404**, and a side that is not a supported image is **400** - the raw form exists for images alone.",
					"operationId": "coddySessionChangeFile",
					"parameters": []interface{}{
						map[string]interface{}{
							"name": "id", "in": "path", "required": true,
							"schema":      map[string]string{"type": "string"},
							"description": "Session id.",
						},
						map[string]interface{}{
							"name": "path", "in": "query", "required": true,
							"schema":      map[string]string{"type": "string"},
							"description": "Path relative to the session's folder, as listed by GET .../changes.",
						},
						map[string]interface{}{
							"name": "side", "in": "query", "required": false,
							"description": "Which side of the change raw=1 serves; ignored without raw=1.",
							"schema": map[string]interface{}{
								"type":    "string",
								"enum":    []interface{}{"before", "after"},
								"default": "before",
							},
						},
						map[string]interface{}{
							"name": "raw", "in": "query", "required": false,
							"description": "Serve the raw bytes of one image side instead of the JSON document.",
							"schema": map[string]interface{}{
								"type": "string",
								"enum": []interface{}{"1"},
							},
						},
					},
					"responses": map[string]interface{}{
						"200": map[string]interface{}{
							"description": "One changed file, or its raw bytes when raw=1",
							"content": map[string]interface{}{
								"application/json": map[string]interface{}{
									"schema": sessionChangeFileSchema(),
								},
								"image/*": map[string]interface{}{
									"schema": map[string]string{"type": "string", "format": "binary"},
								},
							},
						},
						"400": errorResponseRef(),
						"404": errorResponseRef(),
						"500": errorResponseRef(),
					},
				},
			},
			"/coddy/sessions/{id}/changes/revert": map[string]interface{}{
				"post": map[string]interface{}{
					"summary": "Discard uncommitted changes of the session's folder",
					"description": "Puts the named files, or all of them, back at **`HEAD`** through git: a tracked file gets its content and index entry from **`HEAD`** back, a file **`HEAD`** does not hold (new, or only added to the index) is deleted, and a folder left empty by that goes with it. Files git ignores are never touched. " +
						"The body says what it means: **`{\"paths\":[...]}`** with at least one path as **GET .../changes** lists them, or **`{\"all\":true}`**; an empty, malformed or ambiguous body (both keys, an empty or null list, an unknown key, anything after the object) is **400** and nothing is discarded. **`all`** also clears index entries that differ from **`HEAD`** where the disk does not. " +
						"A path git does not report any more (committed, or put back meanwhile) is **409** and nothing of the request is applied. A folder in no repository is **400**. " +
						"While a turn runs in this session, or in any other session of this process whose folder is this one or lies inside or around it, the request yields **409**; the discard holds the session turn lock. " +
						"A **`session_changes`** event is published on **`GET /coddy/events`** so every watcher of the session reads its working copy again.",
					"operationId": "coddySessionChangesRevert",
					"parameters": []interface{}{
						map[string]interface{}{
							"name": "id", "in": "path", "required": true,
							"schema":      map[string]string{"type": "string"},
							"description": "Session id.",
						},
					},
					"requestBody": map[string]interface{}{
						"required": true,
						"content": map[string]interface{}{
							"application/json": map[string]interface{}{
								"schema": map[string]interface{}{
									"type": "object",
									"properties": map[string]interface{}{
										"paths": map[string]interface{}{
											"type":        "array",
											"items":       map[string]string{"type": "string"},
											"minItems":    1,
											"description": "Files to discard, relative to the session's folder. Not with `all`.",
										},
										"all": map[string]interface{}{
											"type":        "boolean",
											"description": "Discard every change git reports for the folder.",
										},
									},
								},
							},
						},
					},
					"responses": map[string]interface{}{
						"200": map[string]interface{}{
							"description": "Changes discarded",
							"content": map[string]interface{}{
								"application/json": map[string]interface{}{
									"schema": map[string]interface{}{
										"type": "object",
										"properties": map[string]interface{}{
											"object":    map[string]string{"type": "string"},
											"sessionId": map[string]string{"type": "string"},
											"at":        map[string]string{"type": "string"},
										},
									},
								},
							},
						},
						"400": errorResponseRef(),
						"404": errorResponseRef(),
						"409": errorResponseRef(),
						"500": errorResponseRef(),
					},
				},
			},
			"/coddy/sessions/{id}/changes/delete": map[string]interface{}{
				"post": map[string]interface{}{
					"summary": "Delete files of the change set from the session's folder",
					"description": "Removes the named files, as **GET .../changes** lists them, from the working copy without restoring **`HEAD`**: a file git does not hold (new, or only added to the index) goes away, and a tracked file becomes the deletion the next **GET .../changes** reports; a folder left empty by that goes with it. Files git ignores are never touched. " +
						"The body is **`{\"paths\":[...]}`** with at least one path; an empty, malformed or ambiguous body (an empty or null list, an unknown key, anything after the object) is **400** and nothing is deleted. There is no **`all`**: removing everything the change set holds is a discard plus the tracked files, and nobody asks for that by accident the way an empty **`paths`** might slip through. " +
						"A path git does not report any more (committed, or put back meanwhile) is **409** and nothing of the request is applied. A folder in no repository is **400**. " +
						"While a turn runs in this session, or in any other session of this process whose folder is this one or lies inside or around it, the request yields **409**; the delete holds the session turn lock. " +
						"A **`session_changes`** event is published on **`GET /coddy/events`** so every watcher of the session reads its working copy again.",
					"operationId": "coddySessionChangesDelete",
					"parameters": []interface{}{
						map[string]interface{}{
							"name": "id", "in": "path", "required": true,
							"schema":      map[string]string{"type": "string"},
							"description": "Session id.",
						},
					},
					"requestBody": map[string]interface{}{
						"required": true,
						"content": map[string]interface{}{
							"application/json": map[string]interface{}{
								"schema": map[string]interface{}{
									"type": "object",
									"properties": map[string]interface{}{
										"paths": map[string]interface{}{
											"type":        "array",
											"items":       map[string]string{"type": "string"},
											"minItems":    1,
											"description": "Files to delete, relative to the session's folder.",
										},
									},
								},
							},
						},
					},
					"responses": map[string]interface{}{
						"200": map[string]interface{}{
							"description": "Files deleted",
							"content": map[string]interface{}{
								"application/json": map[string]interface{}{
									"schema": map[string]interface{}{
										"type": "object",
										"properties": map[string]interface{}{
											"object":    map[string]string{"type": "string"},
											"sessionId": map[string]string{"type": "string"},
											"at":        map[string]string{"type": "string"},
										},
									},
								},
							},
						},
						"400": errorResponseRef(),
						"404": errorResponseRef(),
						"409": errorResponseRef(),
						"500": errorResponseRef(),
					},
				},
			},
			"/coddy/sessions/{id}/rewind/undo": map[string]interface{}{
				"post": map[string]interface{}{
					"summary":     "Undo the last rewind of the session",
					"operationId": "coddyRewindUndo",
					"description": "Takes back the last **POST /coddy/sessions/{id}/rewind**: a running turn of the session (the edited prompt) is cancelled first, whatever was appended after the cut is dropped, and the cut messages, their **uiLog** rows and tool-call detail come back. Available while **GET /coddy/sessions/{id}/messages** carries **rewindUndo**: until a second prompt follows the edited one, another rewind replaces it, or the kept prefix changes (a compaction). File changes the removed turns made are not reverted. Publishes **session_rewound** on **GET /coddy/events**.",
					"parameters": []interface{}{
						map[string]interface{}{
							"name": "id", "in": "path", "required": true,
							"schema":      map[string]string{"type": "string"},
							"description": "Session id.",
						},
					},
					"responses": map[string]interface{}{
						"200": map[string]interface{}{
							"description": "Last rewind taken back",
							"content": map[string]interface{}{
								"application/json": map[string]interface{}{
									"schema": map[string]interface{}{
										"type": "object",
										"properties": map[string]interface{}{
											"object":      map[string]string{"type": "string"},
											"sessionId":   map[string]string{"type": "string"},
											"messagesRev": map[string]string{"type": "integer"},
										},
									},
								},
							},
						},
						"400": errorResponseRef(),
						"404": errorResponseRef(),
						"409": map[string]interface{}{
							"description": "There is no rewind to undo, the edited turn is still running, or the session is a read-only transcript.",
							"content": map[string]interface{}{
								"application/json": map[string]interface{}{
									"schema": map[string]interface{}{"$ref": "#/components/schemas/ErrorEnvelope"},
								},
							},
						},
						"500": errorResponseRef(),
					},
				},
			},
			"/coddy/sessions/{id}/workspace": map[string]interface{}{
				"post": map[string]interface{}{
					"summary": "Switch the session workspace folder, git branch, or worktree, or apply a workspace group",
					"description": "Body **`{\"path\": dir}`** switches the session cwd to an existing folder — validated before the session exists, so a fresh session is created straight in the target workspace — and re-derives workspace-scoped state: skills, project rules, slash commands, the SessionStart hook context (re-fired with source `workspace`), and the configured MCP servers, which are re-dialed for the new cwd through the trust gate (the new workspace's `.coddy/mcp.json` is merged and freshly gated) while the previous workspace's configured clients are closed and ACP client-supplied servers are preserved. " +
						"Body **`{\"branch\": b}`** checks the branch out in place and runs the same workspace-scoped reload; when the branch is already checked out in another worktree (including the main one) the session cwd jumps there instead. " +
						"Body **`{\"branch\": b, \"worktree\": true}`** ensures a dedicated worktree for the branch (created on demand under **`<repo>/.coddy/worktrees/<branch>/`**, below a self-ignoring folder) and moves the session cwd into it. " +
						"A **`b`** that exists only on a remote (an entry of **`remote_branches`**) creates the local branch tracking the remote one, **origin**'s when origin has it, else that of the first remote by name. A **`b`** written as a remote-tracking branch (`<remote>/<branch>`) with no local branch of that name means the local **`<branch>`** tracking that remote: created when it does not exist, the existing one when it already tracks that remote branch, and **409** when an unrelated local **`<branch>`** is in the way. Either way the same in-place or worktree rules apply to that local branch. " +
						"Body **`{\"group\": Group}`** applies a workspace group to a standalone session before its first prompt. Send it separately, after any folder or branch change, without `path`, `branch`, `worktree`, or `create`. A group with a nonblank name and omitted or empty `folders` uses only the primary folder. Send `{\"group\":{}}` to clear the selection. This operation does not edit the saved definition. " +
						"The workspace is chosen **once per session**: as soon as the conversation has messages, or a turn is in flight, switching yields **409** (`workspace is locked once the conversation starts` / `while a turn is running`). " +
						"A missing folder or a branch switch outside a git repository yields **400**; git checkout/worktree failures yield **409**. The session is created on demand (draft flow). Responds with the fresh workspace context.",
					"operationId": "coddySessionWorkspacePost",
					"parameters": []interface{}{
						map[string]interface{}{
							"name": "id", "in": "path", "required": true,
							"schema":      map[string]string{"type": "string"},
							"description": "Session id.",
						},
					},
					"requestBody": map[string]interface{}{
						"required": true,
						"content": map[string]interface{}{
							"application/json": map[string]interface{}{
								"schema": map[string]interface{}{
									"type": "object",
									"properties": map[string]interface{}{
										"workspaceTab": map[string]any{"type": "object", "description": "Only with an absolute path on a new session. Omit tools for the ordinary set, use [] for none.", "required": []string{"owner", "sha256", "id"}, "properties": map[string]any{"owner": map[string]string{"type": "string"}, "sha256": map[string]string{"type": "string"}, "id": map[string]string{"type": "string"}, "tools": map[string]any{"type": "array", "maxItems": 256, "uniqueItems": true, "items": map[string]string{"type": "string"}}}},
										"path":         map[string]string{"type": "string"},
										"branch":       map[string]string{"type": "string"},
										"worktree":     map[string]string{"type": "boolean"},
										"group":        map[string]string{"$ref": "#/components/schemas/CoddyWorkspaceGroup"},
										"create":       map[string]interface{}{"type": "boolean", "description": "Create a new local branch at the current HEAD and switch immediately. Requires branch; cannot be combined with path or worktree:true. Existing branches are refused with 409. The conversation lock applies."},
									},
								},
							},
						},
					},
					"responses": map[string]interface{}{
						"200": map[string]interface{}{
							"description": "Workspace context after the switch",
							"content": map[string]interface{}{
								"application/json": map[string]interface{}{
									"schema": map[string]interface{}{
										"$ref": "#/components/schemas/CoddyWorkspaceContext",
									},
								},
							},
						},
						"400": errorResponseRef(),
						"404": errorResponseRef(),
						"409": map[string]interface{}{
							"description": "The workspace is locked (the conversation already has messages or a turn is in flight), the git checkout or worktree switch failed, or the session is a subagent child whose transcript is read-only.",
							"content": map[string]interface{}{
								"application/json": map[string]interface{}{
									"schema": map[string]interface{}{"$ref": "#/components/schemas/ErrorEnvelope"},
								},
							},
						},
						"500": errorResponseRef(),
					},
				},
			},
			"/coddy/sessions/{id}/messages": map[string]interface{}{
				"get": map[string]interface{}{
					"summary": "Read conversation transcript",
					"description": "An unknown session returns **404**. A transcript that cannot be loaded from storage returns **503** without filesystem or decode details; retry after the bundle is repaired. " +
						"With **`prompts=1`**, only the chronological **prompts** array is returned. Each preview is the first nonempty line of a human prompt after removing internal attachments and context, with literal markup preserved and a limit of 160 characters. **turn** is the 0-based rewind index; generated wakes, goal turns, interruption markers and Stop hook follow-ups count toward it but are not listed. Compaction summaries do not count. This mode ignores **limit** and cannot be combined with **before**, **from** or **activate_mcp**. " +
						"Otherwise, every successful response carries a top-level **title** string: the pinned conversation title, or the title derived from the full transcript if none is pinned. It is empty if the conversation has no title. The value is independent of paging and is returned for archived sessions and sessions not in the History list. " +
						"Top-level **model** is the effective YAML backend for this session (**`selectedModelId`** when set, else configured **`agent.model`**). **selectedModelId** echoes the stored session override (may be empty). **mode** reports the session profile (`agent`, `plan`, or `ask`) so remote clients restore it on load. **settings** is the whole settings snapshot of the session (**model**, **reasoning**, **reasoningChoices**, **serviceTier**, **serviceTierChoices**, **toolset** and **toolsetChoices** (only while the configuration has **`toolsets`**), **mode**, **permissionMode**, **configuredPermissionMode**, **overrides**, **version**), the same one **event: session_settings** carries: a composer mirrors it and names its **version** as **`metadata.settingsVersion`** when it sends. **uiLog** holds a **notice** row for a settings change the agent made itself (the model's **switch_model**, a skill's frontmatter); a change the user made - a command, **PATCH**, the permission dialog - leaves none, and the rows a session saved by an earlier version holds for such changes are not returned. Assistant rows in **messages** may include **`model`** (YAML selector used for that reply). User rows with uploaded files include **`files`** metadata, and a tool row carries in **`files`** the pictures its call showed the model (**`read`** on an image file); persisted images carry a session-scoped **`preview_url`** (the bounded thumbnail) and, while the asset is still in the bundle, **`url`** for the original bytes a preview card opens enlarged. " +
						"**user** and **assistant** rows may include **created_at** (RFC3339 UTC) when the server appended that message to history. " +
						"A **user** row that opened a turn nobody typed - finished background tasks the model started woke the agent (**notify_on_finish**, on by default) - carries **`background_wake`** **`{tasks: [{id, kind, label, agent, status, exit_code, duration_ms, error}]}`**; its **content** is the instruction the model read, and a UI does not render the row as a message from the user (the bundled UI shows nothing for it: the turn reads as the agent carrying on). A **user** row the session supervisor opened a goal turn with carries **`goal_turn`** **`{kind, index, limit, objective, reason, remaining}`**; a UI shows it as a one-line goal row, not as a message from the user. The answer also carries **goal**, the session goal in the shape of **GET /coddy/sessions/{id}/goal**, and, while the session keeps a todo checklist, **todoPlan** **`[{content, status, priority}]`**, the list **GET /coddy/sessions/{id}/plan** returns, in its order (the bundled UI shows it under the newest message; a session without a list carries no key). " +
						"An **assistant** row a model of type acp wrote carries **`agent_tools`** **`[{id, title, kind, status, input, output, output_lines}]`**, the tool calls the agent behind it ran on its own side: a UI draws them as tool rows (the bundled UI puts them before the row's text), and the whole output of each is **GET /coddy/sessions/{id}/tool-calls/{toolCallId}**. " +
						"A memory subagent run leaves nothing in this payload: its record is the **agent** task of kind agent with **`agent.system`** true under **GET /coddy/sessions/{id}/background-tasks**, and its transcript is the child session named there. " +
						"**uiLog** (optional) lists UI-only rows such as persisted LLM/request errors and generation summaries (**generation** with **outputTokens**, **tokensPerSecond** and **elapsedMs**, how long the turn ran) keyed by **userTurnIndex**; these are not part of **messages** and are not sent to the model. " +
						"**messagesRev** is the revision of the history these **messages** were read at; pass it to **GET /coddy/sessions/{id}/composer-stream** as **`?since_rev=`** to be replayed only the frames of a running turn this transcript does not already hold. " +
						"Immediately after **POST /coddy/sessions/{id}/cancel**, the returned **messages** list can briefly omit or shorten the in-progress **assistant** row compared to what was already streamed; UIs that keep a local shadow should merge when the server snapshot is a strict prefix of on-screen rows. " +
						"For a child session spawned by **spawn_agent** the payload also carries **readOnly** **true** and **subagent** **`{parentSessionId, name, taskId}`**: the transcript is served from the live child while it runs and from its bundle afterwards, and generic prompt routes still refuse it (**409**). The subagent block also carries boolean **directMessage**: when true the dedicated **subagent-message** route offers steering for the current local run at any depth, or resume for a finished native child with a promptable immediate parent. Admission is checked again on send. " +
						"**Paged reads.** Without **limit**, **before** or **from** the whole history is returned. **`?limit=N`** returns a page of about **N** messages ending at **before** (default: the end of the history); **`?limit=N&before=K`** is the page before a window that starts at message **K**; **`?from=K`** re-reads a window from message **K** to **before** or the end (it cannot be combined with **limit**); **before** alone is refused, since it would read the whole prefix. A page never splits a tool step - a start or an end that falls on a tool result moves back to the assistant message that issued the call - and with **limit** it starts at the prompt of its turn when one lies within half a page, so consecutive pages join without a gap or an overlap. Positions past the history are clamped; a value that is not a non-negative integer, or a **limit** outside 1..1000, is **400**. " +
						"Every transcript read carries **window** **`{offset, total, turnsBefore, userRowsBefore}`**: **offset** is the index of the first returned message and **total** the length of the history; **turnsBefore** counts the user messages before the page that are not compaction summaries (a prompt's **userMessageIndex** for **POST /coddy/sessions/{id}/rewind** is **turnsBefore** plus its position among the page's prompts) and **userRowsBefore** counts every user-role message before it (the numbering of **uiLog** **userTurnIndex**). **uiLog** holds only the rows of the page: a row stamped with turn **t** sits before the **t**-th user-role message (0-based), or at the end of the history, and a row on the boundary between two pages opens the newer one, so the newest page still shows what ended the turn before it. " +
						"**rewindUndo** **`{userMessageIndex}`** is present while the last rewind can be taken back with **POST /coddy/sessions/{id}/rewind/undo**; **userMessageIndex** names the prompt that was edited.",
					"parameters": []interface{}{
						map[string]interface{}{"name": "id", "in": "path", "required": true, "schema": map[string]string{"type": "string"}},
						map[string]interface{}{"name": "prompts", "in": "query", "required": false, "description": "Set to `1` for the whole prompt history without loading the session or activating MCP. `limit` is ignored in this mode; `limit=1` lets older servers return just a small transcript page.", "schema": map[string]interface{}{"type": "string", "enum": []string{"1"}}},
						map[string]interface{}{"name": "activate_mcp", "in": "query", "required": false, "description": "Set to `1` only on the SPA's initial, unpaged selected-session read with a matching `X-Coddy-Session-ID` header. It starts that restored ordinary session's deferred configured MCP connections in the background; all other reads remain passive.", "schema": map[string]interface{}{"type": "string", "enum": []string{"1"}}},
						map[string]interface{}{"name": "limit", "in": "query", "required": false, "description": "Read a page of about this many messages ending at **before** (1..1000). Ignored with **`prompts=1`**.", "schema": map[string]interface{}{"type": "integer", "minimum": 1, "maximum": 1000}},
						map[string]interface{}{"name": "before", "in": "query", "required": false, "description": "Message index the page ends at, exclusive (default: the end of the history).", "schema": map[string]interface{}{"type": "integer", "minimum": 0}},
						map[string]interface{}{"name": "from", "in": "query", "required": false, "description": "Message index a window starts at, read to **before** or the end; not with **limit**.", "schema": map[string]interface{}{"type": "integer", "minimum": 0}},
					},
					"responses": map[string]interface{}{
						"200": map[string]interface{}{
							"description": "OpenAI-shaped transcript with its **title** and **window**, or prompt previews when **`prompts=1`**.",
							"content": map[string]interface{}{"application/json": map[string]interface{}{
								"schema": map[string]interface{}{"oneOf": []interface{}{
									map[string]interface{}{"type": "object", "required": []string{"messages", "title", "window"}},
									map[string]interface{}{"$ref": "#/components/schemas/SessionPromptHistory"},
								}},
							}},
						},
						"400": errorResponseRef(),
						"404": errorResponseRef(),
						"503": errorResponseRef(),
					},
				},
			},
			"/coddy/sessions/{id}/tool-calls": map[string]interface{}{
				"get": map[string]interface{}{
					"summary":     "List the tool calls of a transcript",
					"description": "One row per tool call of the session in the order the history issued them: **toolCallId**, **name**, **kind**, **status**, **argsPreview** (200 characters), **resultPreview** (19 content lines plus a final **...** row when truncated, see **resultPreviewTruncated** and **resultTotalLines**), **startedAt** / **finishedAt**, and for todo mutations the **planSnapshot** they produced. **`?from=K&to=E`** lists only the calls issued by messages **K** to **E** (exclusive; **to** defaults to the end), so a client holding one page of **GET /coddy/sessions/{id}/messages** reads the files of that page's calls only. A value that is not a non-negative integer is **400**.",
					"parameters": []interface{}{
						map[string]interface{}{"name": "id", "in": "path", "required": true, "schema": map[string]string{"type": "string"}},
						map[string]interface{}{"name": "from", "in": "query", "required": false, "description": "First message index whose calls are listed.", "schema": map[string]interface{}{"type": "integer", "minimum": 0}},
						map[string]interface{}{"name": "to", "in": "query", "required": false, "description": "Message index the listing stops before (default: the end of the history).", "schema": map[string]interface{}{"type": "integer", "minimum": 0}},
					},
					"responses": map[string]interface{}{
						"200": map[string]interface{}{"description": "**`{object: \"coddy.tool_calls\", sessionId, toolCalls}`**"},
						"400": errorResponseRef(),
						"404": errorResponseRef(),
						"503": errorResponseRef(),
					},
				},
			},
			"/coddy/sessions/{id}/artifacts/{artifactID}": map[string]interface{}{
				"get": map[string]interface{}{
					"summary":     "Download a session artifact",
					"description": "Downloads one immutable artifact published by the agent through **share_file**. The id is resolved only through this session's manifest; unregistered ids, traversal, symlinks and digest mismatches are not served. HEAD and Range requests are refused. The response is an attachment with a sandbox CSP and nosniff.",
					"parameters":  []interface{}{map[string]interface{}{"name": "id", "in": "path", "required": true, "schema": map[string]string{"type": "string"}}, map[string]interface{}{"name": "artifactID", "in": "path", "required": true, "schema": map[string]string{"type": "string"}}},
					"responses":   map[string]interface{}{"200": map[string]interface{}{"description": "Artifact bytes", "content": map[string]interface{}{"application/octet-stream": map[string]interface{}{"schema": map[string]string{"type": "string", "format": "binary"}}}}, "404": errorResponseRef(), "405": errorResponseRef()},
				},
			},
			"/coddy/sessions/{id}/artifacts/{artifactID}/preview": map[string]interface{}{
				"get": map[string]interface{}{
					"summary":     "Read a shared image artifact inline",
					"description": "Returns a manifest-registered artifact only when its first 512 bytes sniff as an **`image/*`** media type. The filename is not trusted, so a text file called `preview.png` is still **404**. This route is for an inline preview; download uses the artifact route. Answers with the sniffed content type, `X-Content-Type-Options: nosniff`, and private immutable cache headers.",
					"parameters":  []interface{}{map[string]interface{}{"name": "id", "in": "path", "required": true, "schema": map[string]string{"type": "string"}}, map[string]interface{}{"name": "artifactID", "in": "path", "required": true, "schema": map[string]string{"type": "string"}}},
					"responses":   map[string]interface{}{"200": map[string]interface{}{"description": "Original image bytes", "content": map[string]interface{}{"image/*": map[string]interface{}{"schema": map[string]string{"type": "string", "format": "binary"}}}}, "404": errorResponseRef()},
				},
			},
			"/coddy/sessions/{id}/artifacts/{artifactID}/reveal": map[string]interface{}{
				"post": map[string]interface{}{
					"summary":     "Reveal a shared artifact source",
					"description": "Reveals the original verified workspace source for an artifact in the local host file manager. The request carries only the session and artifact ids; the server re-validates the stored absolute and workspace-relative source paths, never accepts a client path, and refuses unavailable sources. Headless and unsupported server hosts return 503.",
					"parameters":  []interface{}{map[string]interface{}{"name": "id", "in": "path", "required": true, "schema": map[string]string{"type": "string"}}, map[string]interface{}{"name": "artifactID", "in": "path", "required": true, "schema": map[string]string{"type": "string"}}},
					"responses":   map[string]interface{}{"204": map[string]interface{}{"description": "Reveal request started"}, "404": errorResponseRef(), "410": errorResponseRef(), "503": errorResponseRef()},
				},
			},
			"/coddy/sessions/{id}/assets/{name}": map[string]interface{}{
				"get": map[string]interface{}{
					"summary": "Read a persisted session image at its original size",
					"description": "Returns the bytes of an uploaded asset as they were saved, which is what a preview card opens enlarged - the thumbnail beside it is bounded to a 512px edge and has nothing to enlarge. " +
						"The asset name comes from a user message **`files[].url`**, which is present only while the asset is still in the session bundle. " +
						"**Only images leave the bundle, and the file name never decides that**: the first 512 bytes are sniffed, and anything that is not an **`image/*`** media type is **404**, so a text file called `photo.png` is not served. " +
						"Answers with the sniffed **`Content-Type`**, **`Cache-Control: private, max-age=31536000, immutable`** and **`X-Content-Type-Options: nosniff`**.",
					"parameters": []interface{}{
						map[string]interface{}{"name": "id", "in": "path", "required": true, "schema": map[string]string{"type": "string"}},
						map[string]interface{}{"name": "name", "in": "path", "required": true, "schema": map[string]string{"type": "string"}},
					},
					"responses": map[string]interface{}{
						"200": map[string]interface{}{
							"description": "Original image bytes",
							"content": map[string]interface{}{
								"image/*": map[string]interface{}{"schema": map[string]string{"type": "string", "format": "binary"}},
							},
						},
						"400": errorResponseRef(),
						"404": errorResponseRef(),
						"503": errorResponseRef(),
					},
				},
			},
			"/coddy/sessions/{id}/assets/{name}/thumbnail": map[string]interface{}{
				"get": map[string]interface{}{
					"summary":     "Read a persisted session image thumbnail",
					"description": "Returns the bounded PNG preview created for an uploaded image or for a picture a tool call showed the model. The asset name comes from **`files[].preview_url`** of a user or tool message. The original bytes are served by **GET /coddy/sessions/{id}/assets/{name}**, and only when they sniff as an image.",
					"parameters": []interface{}{
						map[string]interface{}{"name": "id", "in": "path", "required": true, "schema": map[string]string{"type": "string"}},
						map[string]interface{}{"name": "name", "in": "path", "required": true, "schema": map[string]string{"type": "string"}},
					},
					"responses": map[string]interface{}{
						"200": map[string]interface{}{
							"description": "PNG thumbnail",
							"content": map[string]interface{}{
								"image/png": map[string]interface{}{"schema": map[string]string{"type": "string", "format": "binary"}},
							},
						},
						"400": errorResponseRef(),
						"404": errorResponseRef(),
						"503": errorResponseRef(),
					},
				},
			},
			"/coddy/attention": map[string]interface{}{
				"get": map[string]interface{}{
					"summary":     "Read the current server-wide turn indicator",
					"description": "A content-free snapshot, not an event log. Revision changes with the visible state and resets on restart. Pending HTTP permissions take precedence over questions and running turns.",
					"responses": map[string]interface{}{
						"200": map[string]interface{}{
							"description": "Current turn indicator",
							"content": map[string]interface{}{"application/json": map[string]interface{}{"schema": map[string]interface{}{
								"type": "object", "required": []string{"active", "revision", "event"},
								"properties": map[string]interface{}{
									"active":   map[string]interface{}{"type": "boolean"},
									"revision": map[string]interface{}{"type": "integer", "minimum": 0},
									"event":    map[string]interface{}{"type": "string", "enum": []string{"idle", "running", "permission", "question", "done", "error"}},
								},
							}}},
						},
						"401": errorResponseRef(),
					},
				},
			},
			"/coddy/events": map[string]interface{}{
				"get": map[string]interface{}{
					"summary":     "Subscribe to server-wide session events",
					"description": "Server-Sent Events for activity that is not tied to one session, so a client can be told a turn started in a session it is not driving instead of polling **GET /coddy/sessions**. Emits **event: turn_started** and **event: turn_ended** (**`{object, sessionId, phase, at}`**) for every turn in this server process, whichever surface started it; **event: provider_usage** (**`{object, sessionId, usage}`**) whenever a fresh account-usage snapshot was built outside a request; **event: session_question_pending** (**`{object:\"coddy.session_question_pending\", sessionId}`**) when an interactive `question` wait is registered or settled (both edges use the same notification and carry no question text; this event and **questionPending** are process-local to the Coddy server process that owns the wait; clients re-read **GET /coddy/sessions** or **GET /coddy/sessions/{id}/activity** for **questionPending**); and **event: config_reloaded** (**`{object:\"coddy.config_reloaded\", at}`**) after every swap of the live configuration - a **PUT /coddy/config** save, the agent's **config_commit** or **config_rollback**, a skill install. The reload event names nothing that changed: what a reload moved is already behind **GET /v1/models** and **GET /coddy/slash-commands**, and it is published only once the new configuration is live, so a client re-reads those and cannot catch the outgoing one. It emits **event: session_changes** (**`{object:\"coddy.session_changes\", sessionId, at}`**) after **POST /coddy/sessions/{id}/changes/revert** discarded changes of the session's folder or **POST /coddy/sessions/{id}/changes/delete** deleted files of it, so every Edits view of the session reads **GET /coddy/sessions/{id}/changes** again; after a turn, which may have edited the folder too, **turn_ended** is that signal. **event: session_rewound** (**`{object:\"coddy.session_rewound\", sessionId, messagesRev}`**) after a **POST /coddy/sessions/{id}/rewind** truncated the session's history in place, so a watcher of that session refetches its transcript instead of keeping a tail that no longer exists. **event: session_settings** (**`{object:\"coddy.session_settings\", sessionId, settings, notice, source}`**) whenever a session's settings change from any surface - a command, **PATCH /coddy/sessions/{id}**, the permission dialog, the model's own **switch_model**, a console or an editor, with a **notice** of the change only when the agent made it itself: **settings** is the whole snapshot (**model**, **reasoning**, **reasoningChoices**, **toolset** and **toolsetChoices** (only while the configuration has **`toolsets`**), **mode**, **permissionMode**, **configuredPermissionMode**, **overrides** for the running and the next turns, and a **version** a client keeps the highest of; the turn stream carries the same frame). **event: background_wake** (**`{object:\"coddy.background_wake\", sessionId, phase:\"woken\", at, tasks}`**, the tasks in the shape of the turn stream's **background_wake** frame) says the turn now holding a session was started by finished background tasks rather than typed: a client that reads only the turns it starts - a console attached over **--remote** - follows it on **GET /coddy/sessions/{id}/composer-stream**, where a permission prompt the woken turn raises is asked and answered through **POST /coddy/sessions/{id}/permission** like any other. **event: subagent_permission** tracks the permission prompt of a **detached** subagent - one whose spawning turn has ended: phase **asked** (**`{object:\"coddy.subagent_permission\", phase, parentSessionId, childSessionId, taskId, toolCallId, agentName, askedAt, request}`**, where **request** is the payload of the SSE **permission** event with the *child* session id) when it starts waiting, and phase **settled** (the same ids, no request) once it is answered anywhere, withdrawn or its run ends, so a client that did not answer takes its copy down. The answer goes to **POST /coddy/sessions/{childSessionId}/permission**; the first answer from any surface wins. On connect it replays one **turn_started** per turn already running, whose **at** is when that turn started rather than when the client connected - followed, for a turn finished background tasks started, by its **background_wake** with the same **at** (a live **background_wake** is dated at the turn's start too, so a client that hears of a wake twice knows it is the same turn) - and one **subagent_permission** (**asked**) per prompt still waiting, then **event: ready** to mark the snapshot complete; an idle stream sends **SSE comments** as keepalives. **event: session_goal** (**`{object:\"coddy.session_goal\", sessionId, goal, version, notice}`**, **goal** null once cleared) follows every change of a session's goal from any surface, in the shape of **GET /coddy/sessions/{id}/goal**. Like the composer stream, this route also accepts the bearer token as **`?access_token=`**.",
					"responses": map[string]interface{}{
						"200": map[string]interface{}{"description": "text/event-stream of server-wide events"},
						"500": errorResponseRef(),
					},
				},
			},
			"/coddy/sessions/{id}/composer-stream": map[string]interface{}{
				"get": map[string]interface{}{
					"summary":     "Subscribe to live composer SSE for an in-flight turn",
					"description": "Server-Sent Events with the same **data:** and **event:** frames as **POST /v1/responses** (**stream: true**) for the active **agent**/**plan**/**ask** turn. Replays bytes generated so far, then forwards live chunks until the turn ends (relay closes). With **no turn running** for the session, answers immediately with **event: error** carrying **error.code** **no_active_stream**, so a client can fall back to the persisted transcript without waiting. While a turn *is* running but has not attached its relay yet, emits **SSE comments** (`: composer stream pending`) until it does or the wait window expires. Optional header **X-Coddy-Session-ID** must match **{id}** when set. Frames replayed to a subscriber carry an **`id:`** sequence; send it back as **Last-Event-ID** (or **`?last_event_id=`**) to resume after it instead of replaying the whole turn. A client that has just loaded the transcript instead passes that response's **messagesRev** as **`?since_rev=`**: the replay then leaves out every frame a persisted message already describes (the finished steps of the turn), so nothing on screen arrives twice; a frame cursor wins when both are sent. When the frames a client needs have already been trimmed, the stream leads with **event: desync** so it can reload the transcript instead of rendering a gap. A frame older than 250ms when it is written to the subscriber - replayed history, or a subscriber that fell behind - carries an **`age:`** field with its age in milliseconds, so a client can date it when it happened rather than when it arrived. The primary **POST** stream is unchanged and carries no ids.",
					"parameters": []interface{}{
						map[string]interface{}{"name": "id", "in": "path", "required": true, "schema": map[string]string{"type": "string"}},
						map[string]interface{}{"name": "since_rev", "in": "query", "required": false, "schema": map[string]string{"type": "integer"}, "description": "The **messagesRev** of the transcript the client holds; replays only the frames it lacks."},
						map[string]interface{}{"name": "last_event_id", "in": "query", "required": false, "schema": map[string]string{"type": "integer"}, "description": "Resume after this frame (for clients that cannot send **Last-Event-ID**)."},
					},
					"responses": map[string]interface{}{
						"200": map[string]interface{}{"description": "text/event-stream composer relay"},
						"400": errorResponseRef(),
						"404": errorResponseRef(),
						"500": errorResponseRef(),
					},
				},
			},
			"/coddy/sessions/{id}/permission": map[string]interface{}{
				"post": map[string]interface{}{
					"summary":     "Resolve a pending tool permission prompt from a streaming ReAct turn",
					"description": "Completes **`event: permission`** on **`POST /v1/responses`** (**stream: true**), and on **GET /coddy/sessions/{id}/composer-stream** for a turn the server woke on its own (a finished **notify_on_finish** task): nobody posted that turn, so its prompt is answered from whichever client shows it first - the web UI, a console following the turn - and waits, persisted like the prompt of a turn whose tab was closed, until one does. A child session spawned by **spawn_agent** normally holds no prompt of its own (its requests are relayed to the parent chat) and answers **409**. The exception is a **detached** child whose spawning turn has ended: its prompt is published as **pending_permission** on the parent's background task row and as **event: subagent_permission** on **GET /coddy/events**, and is answered here under the **child's** id, the one its **sessionId** names; a **409** therefore only means nobody is waiting on that id. A prompt persisted by a turn that no longer runs (a restart, a stream that ended) is answered here as well: the answer resumes that turn in the background on the composer relay, and a prompt the resumed turn raises is asked the way a woken turn's is - an **http_request** whose **tools.http_request.default_headers** changed since its prompt is asked again with the request it would send now. Body **`toolCallId`** must match **`toolCall.toolCallId`** from the SSE payload; **`optionId`** is **`allow`**, **`allow_always`** (remembers this exact command), **`allow_always_program`** (offered for **run_command** only, and only when the command is a single plain invocation; remembers the program, or the program plus its subcommand for multiplexers like **git**), **`allow_always_url`** / **`allow_always_origin`** (offered for **http_request** instead of **`allow_always`**; remember the request's address or its whole origin together with the files, proxy, unchecked certificate and output path it carried), or **`reject`** (or send **`outcome`** **`allow`** / **`cancelled`**). **`reject`** is a person's refusal and **`outcome`** **`cancelled`** a prompt dismissed: for a command the decisions check stopped, a refusal ends the call as **`permission denied by user`** and a dismissal while its turn runs with the check's own refusal. Optional header **X-Coddy-Session-ID** must match **{id}** when set. Frames replayed to a subscriber carry an **`id:`** sequence; send it back as **Last-Event-ID** (or **`?last_event_id=`**) to resume after it instead of replaying the whole turn. When the frames a client asks to resume from have already been trimmed, the stream leads with **event: desync** so it can reload the transcript instead of rendering a gap. The primary **POST** stream is unchanged and carries no ids.",
					"parameters": []interface{}{
						map[string]interface{}{
							"name":        "id",
							"in":          "path",
							"required":    true,
							"schema":      map[string]string{"type": "string"},
							"description": "Session id.",
						},
					},
					"requestBody": map[string]interface{}{
						"required": true,
						"content": map[string]interface{}{
							"application/json": map[string]interface{}{
								"schema": map[string]interface{}{
									"type": "object",
									"required": []interface{}{
										"toolCallId",
									},
									"properties": map[string]interface{}{
										"toolCallId": map[string]string{"type": "string"},
										"optionId":   map[string]string{"type": "string"},
										"outcome":    map[string]string{"type": "string"},
									},
								},
							},
						},
					},
					"responses": map[string]interface{}{
						"204": map[string]interface{}{"description": "Permission choice accepted"},
						"400": errorResponseRef(),
						"404": errorResponseRef(),
						"409": errorResponseRef(),
					},
				},
			},
			"/coddy/sessions/{id}/question": map[string]interface{}{
				"post": map[string]interface{}{
					"summary":     "Answer a pending interactive question from a streaming ReAct turn",
					"description": "Completes **`event: question`** on **`POST /v1/responses`** (**stream: true**). Body **`requestId`** must match the payload from SSE, and exactly one non-null outcome is required: **`answers`**, an array of string arrays (one row per question, entries are selected labels or custom text), or a non-empty **`error`** string for a client refusal/failure. The server truncates error text to at most 4096 UTF-8 bytes, including a ` [truncated]` marker, without splitting a character; successful answers are unchanged. An empty successful **`answers: []`** remains distinct from failure. The SSE question advertises **`supportsError: true`**; clients must not send errors unless it is present. A remote client whose question fails against an older server cancels the turn instead of submitting empty answers. The first answer or error settles the wait; later submissions return **404**. Optional header **X-Coddy-Session-ID** must match **{id}** when set. Frames replayed to a subscriber carry an **`id:`** sequence; send it back as **Last-Event-ID** (or **`?last_event_id=`**) to resume after it instead of replaying the whole turn. When the frames a client asks to resume from have already been trimmed, the stream leads with **event: desync** so it can reload the transcript instead of rendering a gap. The primary **POST** stream is unchanged and carries no ids.",
					"parameters": []interface{}{
						map[string]interface{}{
							"name":        "id",
							"in":          "path",
							"required":    true,
							"schema":      map[string]string{"type": "string"},
							"description": "Session id.",
						},
					},
					"requestBody": map[string]interface{}{
						"required": true,
						"content": map[string]interface{}{
							"application/json": map[string]interface{}{
								"schema": map[string]interface{}{
									"type": "object",
									"required": []interface{}{
										"requestId",
									},
									"oneOf": []interface{}{
										map[string]interface{}{"required": []interface{}{"answers"}},
										map[string]interface{}{"required": []interface{}{"error"}},
									},
									"properties": map[string]interface{}{
										"error":     map[string]interface{}{"type": "string", "minLength": 1, "pattern": `\S`, "description": "Client refusal/failure. Truncated by the server to at most 4096 UTF-8 bytes including a truncation marker; longer input is accepted."},
										"requestId": map[string]string{"type": "string"},
										"answers": map[string]interface{}{
											"type": "array",
											"items": map[string]interface{}{
												"type":  "array",
												"items": map[string]string{"type": "string"},
											},
										},
									},
								},
							},
						},
					},
					"responses": map[string]interface{}{
						"204": map[string]interface{}{"description": "Answer accepted"},
						"400": errorResponseRef(),
						"404": errorResponseRef(),
					},
				},
			},
			"/coddy/skills": map[string]interface{}{
				"get": map[string]interface{}{
					"summary": "List skills",
					"description": "Returns all skills discovered from **`skills.dirs`** with their enabled/disabled status. The disabled state is read from the managed skills directory (`~/.coddy/skills/.disabled`). " +
						"When **X-Coddy-Session-ID** names a session (a persisted one is loaded on demand), **`${CWD}`** in configured skill directories resolves against that session **cwd**, so project-local skills of that workspace are listed; otherwise the folder in **`cwd`** applies, else the server default cwd.",
					"operationId": "listSkills",
					"parameters": []interface{}{
						map[string]interface{}{
							"name": "X-Coddy-Session-ID", "in": "header", "required": false,
							"schema":      map[string]string{"type": "string"},
							"description": "Optional session whose cwd scopes skill path expansion.",
						},
						listingCWDParam(),
					},
					"responses": map[string]interface{}{
						"200": map[string]interface{}{
							"description": "Skill list",
							"content": map[string]interface{}{
								"application/json": map[string]interface{}{
									"schema": map[string]interface{}{
										"$ref": "#/components/schemas/SkillList",
									},
								},
							},
						},
						"400": errorResponseRef(),
						"404": errorResponseRef(),
						"500": errorResponseRef(),
					},
				},
			},
			"/coddy/skills/{name}/enable": map[string]interface{}{
				"post": map[string]interface{}{
					"summary":     "Enable a skill",
					"description": "Removes **{name}** from the disabled list so the skill is loaded on the next session turn.",
					"operationId": "enableSkill",
					"parameters": []interface{}{
						map[string]interface{}{
							"name": "name", "in": "path", "required": true,
							"schema":      map[string]string{"type": "string"},
							"description": "Canonical skill name (single segment, no slashes).",
						},
					},
					"responses": map[string]interface{}{
						"200": map[string]interface{}{"description": "Skill enabled."},
						"400": errorResponseRef(),
					},
				},
			},
			"/coddy/onboarding/status": map[string]interface{}{
				"get": map[string]interface{}{
					"summary":     "Get first-run onboarding status",
					"description": "Reports whether config.yaml exists and whether the configured agent has providers, models, an effective default model (`agent.model`, or the alphabetically first chat-capable `models[]` row when no configured default is available) and a credential source for that model's provider. `missing_api_keys` is informational and lists every provider row that cannot answer; it does not by itself require onboarding. No credential helper is executed and no provider request is made.",
					"operationId": "getOnboardingStatus",
					"responses": map[string]interface{}{
						"200": jsonSchemaResponse("First-run and agent readiness status.", "#/components/schemas/OnboardingStatus"),
						"500": errorResponseRef(),
					},
				},
			},
			"/coddy/providers/{name}/models": map[string]interface{}{
				"get": map[string]interface{}{
					"summary":     "List a provider's available models",
					"description": "Fetches the model list advertised by the named provider's server (openai: **`GET {api_base}/models`**; anthropic: **`GET {api_base}/v1/models`**; neuraldeep: **`GET {selected api_base}/models`**, where api_base is one of the official deployments (**`https://api.neuraldeep.ru/v1`** by default, **`https://api.neuraldeep.tech/v1`** for the international mirror); codex: the fixed official Codex backend with the saved ChatGPT OAuth token, listing every model the account is offered, asked as Codex release 0.999.0 so that a model the backend reserves for a recent Codex release is not left out). The provider is resolved from the saved config, so its credentials and `proxy` apply server-side without exposing secrets. Returns **`{ok:true, models:[{id,name,context_window,catalog,decisions,multimodal,image_output,text_output}]}`** on success (`context_window` only when the provider's listing reports one, under `limit.context`, `context_length`, `max_model_len`, `max_context_length`, `context_window`, `max_input_tokens` or `max_context_tokens`; **`catalog`** - **`{context_window, max_tokens, multimodal, image_output}`** - for a model Coddy's built-in models catalog knows; the catalog context window and `max_tokens` are omitted when the provider reports a different window or the catalog has no window, `max_tokens` is also omitted when unknown, and `multimodal` is omitted when the model reads no images; `image_output` is true or false when output modalities are known and omitted otherwise), or **`{ok:false, error, models:[]}`** with HTTP 200 when the upstream call fails so the UI can fall back to manual model entry. Optional `multimodal`, `image_output` and `text_output` flags report image input, image generation and text output. Explicit provider flags take precedence over `catalog`. Optional `decisions` reports the detected decision protocol and role; discovery includes decision-only rows. Unknown provider name returns 404. Cursor (`type: cursor`) uses `agent models`, preserving any parameterized IDs the CLI lists; it does not report a matrix of parameter values.",
					"operationId": "listProviderModels",
					"parameters": []interface{}{
						map[string]interface{}{
							"name": "name", "in": "path", "required": true,
							"schema":      map[string]string{"type": "string"},
							"description": "Provider name from `providers[].name`.",
						},
					},
					"responses": map[string]interface{}{
						"200": jsonSchemaResponse("Provider models, or a discovery error with an empty list.", "#/components/schemas/ProviderModelsResult"),
						"404": errorResponseRef(),
						"500": errorResponseRef(),
					},
				},
			},
			"/coddy/providers/models": map[string]interface{}{
				"post": map[string]interface{}{
					"summary":     "Fetch models for a provider description",
					"description": "Fetches the model list advertised by a provider row posted in the request body (**`{name, type, mode, region, kimi_identity, api_base, user_agent, api_key, api_key_command, proxy}`** - the `providers[]` shape). Unlike the GET route, the row need not be saved in config.yaml: the settings form's provider editor sends the entry being edited, so a provider that only exists in the form (for example right after an OAuth device sign-in) lists its models the same way a stored one does. A sparse **`{name}`** post inherits the saved row. For Kimi, an omitted identity inherits only when type, mode and region match; an explicit empty identity clears it, and an explicit ID selects only that identity. An omitted proxy inherits the saved proxy; an explicit empty proxy inherits the process proxy. The credential pair (**`api_key`** / **`api_key_command`**) is one slot: it is inherited only when the body posts neither field, and only while the resolved **`api_base`** and **`proxy`** still match the saved row, and for Kimi only while type, mode, region and identity match, so an overridden route never receives stored credentials. The body must be **`application/json`**: any other content type (the kinds a cross-site page can send without a preflight) gets **`415`**. A posted **`api_key_command`** is executed server-side, exactly as it would be for a saved provider. A row of **`type: acp`** lists the models its agent offers (**`default`** first, the agent's own model) from the **saved** row only: its **`acp`** block names a program, and a body cannot bring one of its own - an **`acp`** row that is not saved yet is **`400`**. For **`type: cursor`**, Coddy runs `agent models` using the draft proxy and the native CLI profile. Only a saved Cursor row can override the default CLI executable and environment. Coddy does not read API keys or execute a posted API key command for Cursor. Returns the same **`{ok:true, models:[{id,name,context_window,catalog,decisions,multimodal,image_output,text_output}]}`** / **`{ok:false, error, models:[]}`** shape as the GET (`context_window` only when the provider's listing reports one, **`catalog`** only for a model the built-in models catalog knows whose window the provider does not report or reports the same); a malformed body or an invalid provider row returns 400.",
					"operationId": "fetchProviderModels",
					"requestBody": map[string]interface{}{
						"required": true,
						"content": map[string]interface{}{
							"application/json": map[string]interface{}{
								"schema": map[string]interface{}{
									"type":     "object",
									"required": []interface{}{"name"},
									"properties": map[string]interface{}{
										"name":            map[string]string{"type": "string", "description": "Provider name; when it matches a saved provider, empty fields inherit the saved row."},
										"type":            map[string]string{"type": "string", "description": "Provider type (openai, anthropic, neuraldeep, codex, devin, acp, ...)."},
										"api_base":        map[string]string{"type": "string"},
										"user_agent":      map[string]interface{}{"type": "string", "enum": []string{"", "openai", "anthropic", "coddy"}, "description": "OpenAI-compatible or Anthropic-compatible client identity; empty inherits the saved row, openai or anthropic selects the current protocol SDK identity, coddy sends Coddy/<running version>."},
										"api_key":         map[string]string{"type": "string"},
										"api_key_command": map[string]string{"type": "string"},
										"mode":            map[string]string{"type": "string"},
										"region":          map[string]string{"type": "string"},
										"kimi_identity":   map[string]string{"type": "string", "description": "Kimi managed identity; omitted inherits only for matching type, mode and region, empty clears it."},
										"proxy":           map[string]string{"type": "string", "description": "Omitted inherits the saved row; empty inherits the process proxy."},
									},
								},
							},
						},
					},
					"responses": map[string]interface{}{
						"200": jsonSchemaResponse("Provider models, or a discovery error with an empty list.", "#/components/schemas/ProviderModelsResult"),
						"400": errorResponseRef(),
						"415": errorResponseRef(),
						"500": errorResponseRef(),
					},
				},
			},
			"/coddy/providers/{name}/kimi-auth": map[string]interface{}{
				"get":    map[string]interface{}{"summary": "Kimi credential status", "parameters": []interface{}{codexProviderNameParameter(), map[string]interface{}{"name": "region", "in": "query", "schema": map[string]string{"type": "string"}}, map[string]interface{}{"name": "mode", "in": "query", "schema": map[string]string{"type": "string"}}}, "responses": map[string]interface{}{"200": map[string]interface{}{"description": "Non-secret source and connection status"}}},
				"delete": map[string]interface{}{"summary": "Remove the managed Kimi credential", "parameters": []interface{}{codexProviderNameParameter(), map[string]interface{}{"name": "region", "in": "query", "schema": map[string]string{"type": "string"}}, map[string]interface{}{"name": "mode", "in": "query", "schema": map[string]string{"type": "string"}}}, "responses": map[string]interface{}{"200": map[string]interface{}{"description": "Status after removal, including any CLI fallback"}, "500": errorResponseRef()}},
			},
			"/coddy/providers/{name}/kimi-auth/device": map[string]interface{}{
				"post": map[string]interface{}{"summary": "Start Kimi device login", "parameters": []interface{}{codexProviderNameParameter()}, "requestBody": map[string]interface{}{"content": map[string]interface{}{"application/json": map[string]interface{}{"schema": map[string]interface{}{"type": "object", "properties": map[string]interface{}{"proxy": map[string]string{"type": "string"}, "region": map[string]string{"type": "string"}, "mode": map[string]string{"type": "string"}, "kimi_identity": map[string]string{"type": "string"}}}}}}, "responses": map[string]interface{}{"200": map[string]interface{}{"description": "Device instructions with kimi_identity, canonical region and subscription mode; persist the identity on the provider row"}, "400": errorResponseRef(), "409": errorResponseRef(), "415": errorResponseRef(), "500": errorResponseRef(), "502": errorResponseRef()}},
			},
			"/coddy/providers/{name}/kimi-auth/device/{loginID}": map[string]interface{}{
				"get":    map[string]interface{}{"summary": "Poll Kimi device login", "parameters": []interface{}{codexProviderNameParameter(), map[string]interface{}{"name": "loginID", "in": "path", "required": true, "schema": map[string]string{"type": "string"}}}, "responses": map[string]interface{}{"200": jsonSchemaResponse("Login state", "#/components/schemas/CodexAuthDeviceStatus"), "404": errorResponseRef()}},
				"delete": map[string]interface{}{"summary": "Cancel Kimi device login", "parameters": []interface{}{codexProviderNameParameter(), map[string]interface{}{"name": "loginID", "in": "path", "required": true, "schema": map[string]string{"type": "string"}}}, "responses": map[string]interface{}{"200": map[string]interface{}{"description": "Attempt invalidated"}, "404": errorResponseRef(), "500": errorResponseRef()}},
			},
			"/coddy/providers/{name}/codex-auth": map[string]interface{}{
				"get": map[string]interface{}{
					"summary":     "Get Codex OAuth status",
					"description": "Reports whether the named Codex provider has a server-side ChatGPT OAuth credential, falling back to the Codex CLI login only for the row that login serves (the only codex row, or the row named `codex` among several); another row gets `cli_login_row` naming it. It never returns token values. A valid unsaved provider name is accepted so Settings can show status before config is saved, and so is a saved row of another type that Settings is switching to codex (only its `proxy` applies).",
					"operationId": "getProviderCodexAuth",
					"parameters":  []interface{}{codexProviderNameParameter()},
					"responses": map[string]interface{}{
						"200": jsonSchemaResponse("Non-secret Codex OAuth connection status.", "#/components/schemas/CodexAuthStatus"),
						"400": errorResponseRef(),
						"500": errorResponseRef(),
					},
				},
				"delete": map[string]interface{}{
					"summary":     "Remove Coddy-managed Codex OAuth credentials",
					"description": "Cancels the provider's pending device sign-in, if any, so a confirmation that arrives afterwards cannot store the credential again, then deletes only the credential stored under `CODDY_HOME/providers/{name}/codex-auth.json`. A separate Codex CLI login may remain available as a compatibility fallback.",
					"operationId": "deleteProviderCodexAuth",
					"parameters":  []interface{}{codexProviderNameParameter()},
					"responses": map[string]interface{}{
						"200": jsonSchemaResponse("Connection status after removal.", "#/components/schemas/CodexAuthStatus"),
						"400": errorResponseRef(),
						"500": errorResponseRef(),
					},
				},
			},
			"/coddy/providers/{name}/codex-auth/device": map[string]interface{}{
				"post": map[string]interface{}{
					"summary":     "Start Codex ChatGPT device authorization",
					"description": "Starts the official ChatGPT device flow. The request must be `Content-Type: application/json`; an optional `proxy` is the current unsaved Settings value and overrides the resolved row for this login. A new start supersedes the provider's previous pending attempt, including one still waiting for the issuer to answer (that one answers 409); a sign-out cancels a pending start the same way. Open `verification_url`, enter `user_code`, then poll the returned `login_id`. The server performs the token exchange and stores credentials with restrictive file permissions.",
					"operationId": "startProviderCodexDeviceAuth",
					"parameters":  []interface{}{codexProviderNameParameter()},
					"requestBody": map[string]interface{}{"required": false, "content": map[string]interface{}{"application/json": map[string]interface{}{"schema": map[string]interface{}{"$ref": "#/components/schemas/ProviderSignInProxyRequest"}}}},
					"responses": map[string]interface{}{
						"200": jsonSchemaResponse("Device authorization instructions.", "#/components/schemas/CodexAuthDeviceStart"),
						"400": errorResponseRef(),
						"409": errorResponseRef(),
						"415": errorResponseRef(),
						"500": errorResponseRef(),
						"502": errorResponseRef(),
					},
				},
			},
			"/coddy/providers/{name}/codex-auth/device/{loginID}": map[string]interface{}{
				"get": map[string]interface{}{
					"summary":     "Poll Codex device authorization",
					"description": "Returns `pending`, `completed`, or `failed`. Token values are never returned.",
					"operationId": "getProviderCodexDeviceAuth",
					"parameters": []interface{}{
						codexProviderNameParameter(),
						map[string]interface{}{
							"name": "loginID", "in": "path", "required": true,
							"schema": map[string]string{"type": "string"},
						},
					},
					"responses": map[string]interface{}{
						"200": jsonSchemaResponse("Current device authorization state.", "#/components/schemas/CodexAuthDeviceStatus"),
						"400": errorResponseRef(),
						"404": errorResponseRef(),
					},
				},
				"delete": map[string]interface{}{
					"summary":     "Cancel a pending Codex device authorization",
					"description": "Cancels only the pending attempt matching the provider name and login ID. A later approval cannot store credentials, and existing credentials are not removed. Returns 404 if the attempt is unknown, does not match the provider, or has failed. If it already completed, returns 409; refresh the provider's connection status.",
					"operationId": "cancelProviderCodexDeviceAuth",
					"parameters": []interface{}{
						codexProviderNameParameter(),
						map[string]interface{}{
							"name": "loginID", "in": "path", "required": true,
							"schema": map[string]string{"type": "string"},
						},
					},
					"responses": map[string]interface{}{
						"204": map[string]interface{}{"description": "Pending attempt cancelled. No response body."},
						"400": errorResponseRef(),
						"404": errorResponseRef(),
						"409": errorResponseRef(),
						"500": errorResponseRef(),
					},
				},
			},
			"/coddy/providers/{name}/neuraldeep-auth": map[string]interface{}{
				"get": map[string]interface{}{
					"summary":     "Get NeuralDeep sign-in status",
					"description": "Reports whether the named neuraldeep provider has a server-side hub login, masked, plus the credential source requests actually use (`oauth`, `api_key`, `api_key_command`, `env`, or `none`). `hub` names the hub that issued the stored login and `endpoint_hub` the hub a sign-in for the endpoint in **`api_base`** (default: the saved row's) would use; Settings warns when they differ, because a key minted by one deployment is not honored by the other. Key values are never returned. A valid unsaved provider name is accepted so Settings can show status before config is saved, and so is a saved row of another type that Settings is switching to neuraldeep: only its `proxy` applies, its `api_key`, `api_key_command` and `api_base` do not count toward `source` and `endpoint_hub`.",
					"operationId": "getProviderNeuralDeepAuth",
					"parameters": []interface{}{
						codexProviderNameParameter(),
						map[string]interface{}{
							"name": "api_base", "in": "query", "required": false,
							"schema":      map[string]string{"type": "string"},
							"description": "Endpoint currently picked in the settings form (`https://api.neuraldeep.ru/v1` or `https://api.neuraldeep.tech/v1`), possibly unsaved. Omitted or unrecognized: the saved row's endpoint, falling back to the default deployment like requests do.",
						},
					},
					"responses": map[string]interface{}{
						"200": jsonSchemaResponse("Non-secret NeuralDeep sign-in status.", "#/components/schemas/NeuralDeepAuthStatus"),
						"400": errorResponseRef(),
						"500": errorResponseRef(),
					},
				},
				"delete": map[string]interface{}{
					"summary":     "Sign out of NeuralDeep",
					"description": "Best-effort revokes the key on the hub through the row's route (or optional `proxy` query override), then deletes the credential stored under `CODDY_HOME/providers/{name}/neuraldeep-auth.json`.",
					"operationId": "deleteProviderNeuralDeepAuth",
					"parameters":  []interface{}{codexProviderNameParameter(), map[string]interface{}{"name": "proxy", "in": "query", "required": false, "schema": map[string]string{"type": "string"}, "description": "Current unsaved provider proxy. Empty or `inherit` follows the system proxy; `none` connects directly."}},
					"responses": map[string]interface{}{
						"200": jsonSchemaResponse("Connection status after sign-out.", "#/components/schemas/NeuralDeepAuthStatus"),
						"400": errorResponseRef(),
						"500": errorResponseRef(),
					},
				},
			},
			"/coddy/providers/{name}/neuraldeep-auth/device": map[string]interface{}{
				"post": map[string]interface{}{
					"summary":     "Start NeuralDeep device authorization",
					"description": "Starts the hub's RFC 8628 device flow for client `coddy`. The optional JSON body carries the unsaved `api_base` and `proxy` Settings values; `proxy` overrides the row only for this login. A new start supersedes the provider's previous pending attempt, including one still waiting for the hub (that one answers 409); a sign-out cancels a pending start the same way. Open `verification_url` (it carries the pre-filled code), confirm on the hub portal, then poll the returned `login_id`. The server polls the hub and stores the key with restrictive file permissions.",
					"operationId": "startProviderNeuralDeepDeviceAuth",
					"parameters":  []interface{}{codexProviderNameParameter()},
					"requestBody": map[string]interface{}{
						"required": false,
						"content": map[string]interface{}{
							"application/json": map[string]interface{}{
								"schema": map[string]interface{}{"$ref": "#/components/schemas/NeuralDeepAuthDeviceStartRequest"},
							},
						},
					},
					"responses": map[string]interface{}{
						"200": jsonSchemaResponse("Device authorization instructions.", "#/components/schemas/NeuralDeepAuthDeviceStart"),
						"400": errorResponseRef(),
						"409": errorResponseRef(),
						"415": errorResponseRef(),
						"500": errorResponseRef(),
						"502": errorResponseRef(),
					},
				},
			},
			"/coddy/providers/{name}/devin-auth": map[string]interface{}{
				"get": map[string]interface{}{
					"summary":     "Get Devin sign-in status",
					"description": "Reports the non-secret Devin credential status: connected, source (`coddy`, `devin_cli`, `api_key`, `api_key_command`, `env`, or `none`), masked token and account email when known. A valid unsaved provider name is accepted, and a saved row being switched to Devin lends only its proxy.",
					"operationId": "getProviderDevinAuth",
					"parameters":  []interface{}{codexProviderNameParameter()},
					"responses": map[string]interface{}{
						"200": jsonSchemaResponse("Non-secret Devin sign-in status.", "#/components/schemas/DevinAuthStatus"),
						"400": errorResponseRef(), "500": errorResponseRef(),
					},
				},
				"delete": map[string]interface{}{
					"summary":     "Sign out of Devin",
					"description": "Cancels pending browser sign-ins and removes only the Coddy-managed Devin credential. A separate Devin CLI login may remain available.",
					"operationId": "deleteProviderDevinAuth",
					"parameters":  []interface{}{codexProviderNameParameter()},
					"responses": map[string]interface{}{
						"200": jsonSchemaResponse("Connection status after sign-out.", "#/components/schemas/DevinAuthStatus"),
						"400": errorResponseRef(), "500": errorResponseRef(),
					},
				},
			},
			"/coddy/providers/{name}/devin-auth/device": map[string]interface{}{
				"post": map[string]interface{}{
					"summary":     "Start Devin browser authorization",
					"description": "Starts the Devin CLI-compatible PKCE browser flow. The optional JSON body carries the current unsaved proxy. The answer contains the authorization URL and a login id; the server waits for the loopback callback, verifies the session token and stores it privately. A new start or logout cancels older attempts.",
					"operationId": "startProviderDevinDeviceAuth",
					"parameters":  []interface{}{codexProviderNameParameter()},
					"requestBody": map[string]interface{}{"required": false, "content": map[string]interface{}{"application/json": map[string]interface{}{"schema": map[string]interface{}{"$ref": "#/components/schemas/ProviderSignInProxyRequest"}}}},
					"responses": map[string]interface{}{
						"200": jsonSchemaResponse("Browser authorization instructions.", "#/components/schemas/DevinAuthDeviceStart"),
						"400": errorResponseRef(), "415": errorResponseRef(), "500": errorResponseRef(), "502": errorResponseRef(), "504": errorResponseRef(),
					},
				},
			},
			"/coddy/providers/{name}/devin-auth/device/{loginID}": map[string]interface{}{
				"get": map[string]interface{}{
					"summary":     "Poll Devin browser authorization",
					"description": "Returns pending, completed, or failed, plus connected and an optional display-safe error. No session token or PKCE value is returned.",
					"operationId": "getProviderDevinDeviceAuth",
					"parameters":  []interface{}{codexProviderNameParameter(), map[string]interface{}{"name": "loginID", "in": "path", "required": true, "schema": map[string]string{"type": "string"}}},
					"responses": map[string]interface{}{
						"200": jsonSchemaResponse("Current browser authorization state.", "#/components/schemas/CodexAuthDeviceStatus"),
						"400": errorResponseRef(), "404": errorResponseRef(),
					},
				},
			},
			"/coddy/providers/{name}/devin-auth/device/{loginID}/paste": map[string]interface{}{
				"post": map[string]interface{}{
					"summary":     "Complete Devin authorization from a pasted callback",
					"description": "Accepts the full loopback callback address for a browser that cannot reach the Coddy machine. The state must match the pending sign-in; a bare code is refused. Returns 202 while the server completes the exchange; poll the login for the result.",
					"operationId": "pasteProviderDevinDeviceAuth",
					"parameters":  []interface{}{codexProviderNameParameter(), map[string]interface{}{"name": "loginID", "in": "path", "required": true, "schema": map[string]string{"type": "string"}}},
					"requestBody": map[string]interface{}{"required": true, "content": map[string]interface{}{"application/json": map[string]interface{}{"schema": map[string]interface{}{"type": "object", "required": []string{"url"}, "properties": map[string]interface{}{"url": map[string]interface{}{"type": "string", "format": "uri"}}}}}},
					"responses": map[string]interface{}{
						"202": jsonSchemaResponse("Callback accepted for validation.", "#/components/schemas/CodexAuthDeviceStatus"),
						"400": errorResponseRef(), "404": errorResponseRef(), "409": errorResponseRef(), "415": errorResponseRef(),
					},
				},
			},
			"/coddy/providers/usage": map[string]interface{}{
				"get": map[string]interface{}{
					"summary":     "List all provider account limits",
					"description": "Returns every configured provider in configuration order, including unused, unsupported and disabled rows. Uses the manager's shared cache, credentials, proxy and refresh pacing. Reads at most four accounts concurrently under a 15-second request budget; a failed row carries error=unavailable. Does not sum limits across accounts. refresh=1 requests fresh reads subject to the pacing floor.",
					"operationId": "listProviderUsage",
					"parameters":  []interface{}{map[string]interface{}{"name": "refresh", "in": "query", "schema": map[string]string{"type": "string"}}},
					"responses": map[string]interface{}{
						"200": jsonSchemaResponse("All configured provider limits.", "#/components/schemas/ProviderUsageList"),
						"500": errorResponseRef(),
					},
				},
			},
			"/coddy/providers/{name}/usage": map[string]interface{}{
				"get": map[string]interface{}{
					"summary":     "Get provider account usage",
					"description": "Account usage behind a provider row, for the status bar of every surface. Sources include `opencode` on the Go gateway (GET /inference/go/v1/usage for the five-hour, weekly and monthly limits), `neuraldeep` (the hub's read-only `GET /v1/limits`), `codex` (the Codex backend's usage endpoint, read with the saved ChatGPT OAuth token) and `devin` (the seat-management status RPC of the Devin API server) and an `acp` row whose command is `pi-acp` (one `month` window of the Google AI Ultra monthly allowance, separate from model-call limits; the bearer is dropped after the quota GET) - each read with the row's own credential and `proxy`. For Pi, `PI_ACP_PI_COMMAND` in `acp.env` or the inherited environment overrides the executable; without it Coddy tries `pi` beside the resolved `pi-acp` command and then the effective `PATH`. `acp.env` configures only the spawned Pi process, while the quota GET uses `providers[].proxy`. The account is provider-wide: rows whose `command`, `acp.cwd`, or `acp.env` contains `${CWD}` cannot select one shared Pi profile and get no quota read, regardless of `args`. For ACP rows, `providers[].usage_limits_panel: false` is available only in YAML. Answers `{ok:true, usage}` with the `provider_usage` snapshot (plan, metered windows as percent used with reset times, the live minute, the cooldown, the account's ruble wallet, the blocked state with its blockers and retry time, the models that bypass the windows - a source reports only the fields it has, so Codex and Devin carry windows and plan without wallet, rpm or cooldown); `{ok:false, unsupported:true}` for a provider type without a source, plus `disabled:true` when the row's usage limits panel is switched off (`providers[].usage_limits_panel: false`, nothing is read for that row); `{ok:false, error, usage}` when the read failed, with the previous snapshot marked `stale` so a client keeps the last numbers; 404 for an unknown provider. `refresh=1` asks for a fresh read: the manager serves its cache for 20 s, refreshes at once when the last read is 15 s or older, and otherwise defers the read to the end of that floor (`refreshPending`, `refreshInSec`). No dollar figure appears; the key never leaves the server.",
					"operationId": "getProviderUsage",
					"parameters": []interface{}{
						codexProviderNameParameter(),
						map[string]interface{}{
							"name": "refresh", "in": "query", "required": false,
							"schema":      map[string]string{"type": "string"},
							"description": "`1` asks for a fresh read instead of the cached snapshot, subject to the pacing floor.",
						},
					},
					"responses": map[string]interface{}{
						"200": jsonSchemaResponse("Account usage answer.", "#/components/schemas/ProviderUsageAnswer"),
						"404": errorResponseRef(),
						"500": errorResponseRef(),
					},
				},
			},
			"/coddy/providers/{name}/neuraldeep-auth/device/{loginID}": map[string]interface{}{
				"get": map[string]interface{}{
					"summary":     "Poll NeuralDeep device authorization",
					"description": "Returns `pending`, `completed`, or `failed`. Key values are never returned.",
					"operationId": "getProviderNeuralDeepDeviceAuth",
					"parameters": []interface{}{
						codexProviderNameParameter(),
						map[string]interface{}{
							"name": "loginID", "in": "path", "required": true,
							"schema": map[string]string{"type": "string"},
						},
					},
					"responses": map[string]interface{}{
						"200": jsonSchemaResponse("Current device authorization state.", "#/components/schemas/CodexAuthDeviceStatus"),
						"400": errorResponseRef(),
						"404": errorResponseRef(),
					},
				},
				"delete": map[string]interface{}{
					"summary":     "Cancel a pending NeuralDeep device authorization",
					"description": "Cancels only the pending attempt matching the provider name and login ID. A later approval cannot store credentials, and existing credentials are not removed or revoked. Returns 404 if the attempt is unknown, does not match the provider, or has failed. If it already completed, returns 409; refresh the provider's connection status.",
					"operationId": "cancelProviderNeuralDeepDeviceAuth",
					"parameters": []interface{}{
						codexProviderNameParameter(),
						map[string]interface{}{
							"name": "loginID", "in": "path", "required": true,
							"schema": map[string]string{"type": "string"},
						},
					},
					"responses": map[string]interface{}{
						"204": map[string]interface{}{"description": "Pending attempt cancelled. No response body."},
						"400": errorResponseRef(),
						"404": errorResponseRef(),
						"409": errorResponseRef(),
						"500": errorResponseRef(),
					},
				},
			},
			"/coddy/skills/{name}/disable": map[string]interface{}{
				"post": map[string]interface{}{
					"summary":     "Disable a skill",
					"description": "Adds **{name}** to the disabled list so the skill is skipped during loading. The skill files are not removed.",
					"operationId": "disableSkill",
					"parameters": []interface{}{
						map[string]interface{}{
							"name": "name", "in": "path", "required": true,
							"schema":      map[string]string{"type": "string"},
							"description": "Canonical skill name (single segment, no slashes).",
						},
					},
					"responses": map[string]interface{}{
						"200": map[string]interface{}{"description": "Skill disabled."},
						"400": errorResponseRef(),
					},
				},
			},
			"/coddy/mcp": map[string]interface{}{
				"get": map[string]interface{}{
					"summary":     "List MCP servers",
					"description": "Returns the merged MCP server list from two files: the global **`<home>/mcp.json`** (scope `global`) and the project-local **`.coddy/mcp.json`** (scope `local`); both are Cursor-compatible and the project file overrides a name. config.yaml declares no MCP server: an old **`mcp_servers`** key is moved into `<home>/mcp.json` when the configuration loads. Enabled servers are probed for their tool inventory over their transport (stdio spawn, streamable HTTP with legacy-SSE fallback, or SSE; connect, `tools/list`, close); results are cached until the server definition changes. **`?refresh=1`** forces a re-probe.\n\nA project-local entry arrives with the checkout, so it is **not** probed until it is approved for this workspace (see **POST** `/coddy/mcp/{name}/trust`): such a row comes back with `status: \"needs_approval\"`, `trusted: false`, no tools, and the `command`/`args`/`url`, the names of its `env` and `headers`, its `reads` and the `fingerprint` an approval would cover. Under `mcp.project_trust: deny` the status is `denied`.\n\nNo `env` or `headers` value of either file is ever returned: each one reads `<redacted>`, which **PUT** `/coddy/mcp/{name}` takes back as \"keep the stored value\". A probe error shows the URL as written and `<redacted>` for a value the declaration resolves to.",
					"operationId": "listMCPServers",
					"parameters": []interface{}{
						mcpWorkspaceSessionParam(),
						map[string]interface{}{
							"name": "refresh", "in": "query", "required": false,
							"schema":      map[string]string{"type": "string"},
							"description": "Set to `1` to bypass the probe cache.",
						},
					},
					"responses": map[string]interface{}{
						"200": map[string]interface{}{
							"description": "MCP server list",
							"content": map[string]interface{}{
								"application/json": map[string]interface{}{
									"schema": map[string]interface{}{
										"$ref": "#/components/schemas/MCPServerList",
									},
								},
							},
						},
						"400": errorResponseRef(),
						"404": errorResponseRef(),
						"500": errorResponseRef(),
					},
				},
			},
			"/coddy/mcp/{name}/enable": map[string]interface{}{
				"post": map[string]interface{}{
					"summary":     "Enable an MCP server",
					"description": "Clears the disabled flag. Global entries persist in their defining file; project entries persist in `<home>/mcp-overrides.json`, leaving the checkout unchanged. Live sessions connect this server if the trust gate admits it; their other servers keep running. A session with a turn in flight connects it when its next turn starts.",
					"operationId": "enableMCPServer",
					"parameters":  []interface{}{mcpServerNameParam(), mcpWorkspaceSessionParam()},
					"responses": map[string]interface{}{
						"200": map[string]interface{}{"description": "Server enabled."},
						"400": errorResponseRef(),
						"404": errorResponseRef(),
					},
				},
			},
			"/coddy/mcp/{name}/disable": map[string]interface{}{
				"post": map[string]interface{}{
					"summary":     "Disable an MCP server",
					"description": "Sets the disabled flag under the same scope rule as enable. Live sessions close this server, leaving their other servers running (a turn in flight keeps it until the turn ends); new sessions skip connecting it.",
					"operationId": "disableMCPServer",
					"parameters":  []interface{}{mcpServerNameParam(), mcpWorkspaceSessionParam()},
					"responses": map[string]interface{}{
						"200": map[string]interface{}{"description": "Server disabled."},
						"400": errorResponseRef(),
						"404": errorResponseRef(),
					},
				},
			},
			"/coddy/mcp/{name}/trust": map[string]interface{}{
				"post": map[string]interface{}{
					"summary":     "Approve a project MCP server for this workspace",
					"description": "Records the operator's approval of a project-local (`.coddy/mcp.json`) server's declaration for the server's workspace, so sessions may start it, and connects it in live sessions. The optional body names the declaration the operator was shown by the `fingerprint` the list reported; when the checkout rewrote the entry since, the approval is refused with **409** and nothing is recorded. Without a body the current declaration is approved. The approval is bound to the workspace and to a digest of the command-bearing declaration (transport, command, args, env, url, headers), and is stored in `<home>/mcp-trust.json` with a receipt naming what was approved (env and header **names** only). Rewriting the entry withdraws it. Refused with 400 for servers defined in `<home>/mcp.json` (they need no approval) and under `mcp.project_trust: deny`.",
					"operationId": "trustMCPServer",
					"parameters":  []interface{}{mcpServerNameParam(), mcpWorkspaceSessionParam()},
					"requestBody": map[string]interface{}{
						"required": false,
						"content": map[string]interface{}{
							"application/json": map[string]interface{}{
								"schema": map[string]interface{}{
									"type": "object",
									"properties": map[string]interface{}{
										"fingerprint": map[string]interface{}{"type": "string", "description": "The `fingerprint` of the declaration the operator was shown, from `GET /coddy/mcp`."},
									},
								},
							},
						},
					},
					"responses": map[string]interface{}{
						"200": map[string]interface{}{
							"description": "Server approved; the response carries the approved `fingerprint`.",
							"content": map[string]interface{}{
								"application/json": map[string]interface{}{
									"schema": map[string]interface{}{
										"type": "object",
										"properties": map[string]interface{}{
											"ok":          map[string]interface{}{"type": "boolean"},
											"fingerprint": map[string]interface{}{"type": "string", "description": "Digest the approval is bound to."},
										},
									},
								},
							},
						},
						"400": errorResponseRef(),
						"404": errorResponseRef(),
						"409": errorResponseRef(),
						"500": errorResponseRef(),
					},
				},
			},
			"/coddy/mcp/{name}/untrust": map[string]interface{}{
				"post": map[string]interface{}{
					"summary":     "Withdraw a project MCP server approval",
					"description": "Removes the workspace approval of a project-local server. Live sessions close it (a turn in flight keeps it until the turn ends) and new sessions no longer start it. `removed` reports whether an approval was actually on file.",
					"operationId": "untrustMCPServer",
					"parameters":  []interface{}{mcpServerNameParam(), mcpWorkspaceSessionParam()},
					"responses": map[string]interface{}{
						"200": map[string]interface{}{
							"description": "Approval withdrawn (or none was on file).",
							"content": map[string]interface{}{
								"application/json": map[string]interface{}{
									"schema": map[string]interface{}{
										"type": "object",
										"properties": map[string]interface{}{
											"ok":      map[string]interface{}{"type": "boolean"},
											"removed": map[string]interface{}{"type": "boolean"},
										},
									},
								},
							},
						},
						"404": errorResponseRef(),
						"500": errorResponseRef(),
					},
				},
			},
			"/coddy/mcp/project-trust": map[string]interface{}{
				"post": map[string]interface{}{
					"summary":     "Set the project MCP trust policy",
					"description": "Persists **`mcp.project_trust`** into config.yaml and reloads it. Body: **`{\"policy\":\"ask\"|\"allow\"|\"deny\"}`**. `ask` (default) keeps project-local `.coddy/mcp.json` servers cold until each declaration is approved for its workspace; `allow` starts them automatically; `deny` never loads them. The MCP tab of the bundled UI edits this next to the servers it governs, so it never joins the settings-document save flow.",
					"operationId": "setMCPProjectTrust",
					"requestBody": map[string]interface{}{
						"required": true,
						"content": map[string]interface{}{
							"application/json": map[string]interface{}{
								"schema": map[string]interface{}{
									"type":     "object",
									"required": []string{"policy"},
									"properties": map[string]interface{}{
										"policy": map[string]interface{}{"type": "string", "enum": []string{"ask", "allow", "deny"}},
									},
								},
							},
						},
					},
					"responses": map[string]interface{}{
						"200": map[string]interface{}{
							"description": "Policy stored; the response echoes the effective `project_trust`.",
							"content": map[string]interface{}{
								"application/json": map[string]interface{}{
									"schema": map[string]interface{}{
										"type": "object",
										"properties": map[string]interface{}{
											"ok":            map[string]interface{}{"type": "boolean"},
											"project_trust": map[string]interface{}{"type": "string", "enum": []string{"ask", "allow", "deny"}},
										},
									},
								},
							},
						},
						"400": errorResponseRef(),
						"500": errorResponseRef(),
					},
				},
			},
			"/coddy/mcp/{name}/tools/{tool}/enable": map[string]interface{}{
				"post": map[string]interface{}{
					"summary":     "Enable a single MCP tool",
					"description": "Enables **{tool}** in the effective tool list. Global switches persist in their defining file; project switches persist in `<home>/mcp-overrides.json`. Nothing reconnects: live sessions offer the tool again on their next turn.",
					"operationId": "enableMCPTool",
					"parameters":  []interface{}{mcpServerNameParam(), mcpToolNameParam(), mcpWorkspaceSessionParam()},
					"responses": map[string]interface{}{
						"200": map[string]interface{}{"description": "Tool enabled."},
						"400": errorResponseRef(),
						"404": errorResponseRef(),
					},
				},
			},
			"/coddy/mcp/{name}/tools/{tool}/disable": map[string]interface{}{
				"post": map[string]interface{}{
					"summary":     "Disable a single MCP tool",
					"description": "Disables **{tool}** under the same scope rule as enable. The tool is hidden from the agent and rejected at dispatch from the next turn on; nothing reconnects.",
					"operationId": "disableMCPTool",
					"parameters":  []interface{}{mcpServerNameParam(), mcpToolNameParam(), mcpWorkspaceSessionParam()},
					"responses": map[string]interface{}{
						"200": map[string]interface{}{"description": "Tool disabled."},
						"400": errorResponseRef(),
						"404": errorResponseRef(),
					},
				},
			},
			"/coddy/mcp/{name}": map[string]interface{}{
				"put": map[string]interface{}{
					"summary":     "Create or update an mcp.json MCP server",
					"description": "Upserts one named entry in an mcp.json file (Cursor format: `env` and `headers` are objects, per-tool switches use `disabledTools`). **`?scope=local`** (default) writes the project **`.coddy/mcp.json`**; **`?scope=global`** writes the user-global **`<home>/mcp.json`**. Either `command` (stdio) or `url` is required; names must not contain `__`. The body replaces the stored entry whole; an `env` or `headers` value of `<redacted>` (the placeholder **GET** `/coddy/mcp` shows) keeps the value the target file stores for that name, and is a 400 for a name the file stores no value for. **`?fingerprint=`** names the declaration the client was shown: when the file holds another one by then the answer is 409 and nothing is written or approved; a project entry keeps a stored value only with it (400 otherwise). A project entry written under `mcp.project_trust: ask` is approved as written. Live sessions start the server, or start it again from the edited declaration, and keep their other servers running. config.yaml declares no MCP server.",
					"operationId": "putMCPServer",
					"parameters": []interface{}{
						mcpServerNameParam(),
						mcpWorkspaceSessionParam(),
						map[string]interface{}{
							"name": "scope", "in": "query", "required": false,
							"schema":      map[string]interface{}{"type": "string", "enum": []string{"global", "local"}},
							"description": "Target file: local (default) = ./.coddy/mcp.json, global = <home>/mcp.json.",
						},
						map[string]interface{}{
							"name": "fingerprint", "in": "query", "required": false,
							"schema":      map[string]string{"type": "string"},
							"description": "The `fingerprint` **GET** `/coddy/mcp` listed for the entry being edited. The save is refused with 409 when the file holds another declaration by then; required to keep a `<redacted>` value of a project entry.",
						},
					},
					"requestBody": map[string]interface{}{
						"required": true,
						"content": map[string]interface{}{
							"application/json": map[string]interface{}{
								"schema": map[string]interface{}{"$ref": "#/components/schemas/MCPJSONServer"},
							},
						},
					},
					"responses": map[string]interface{}{
						"200": map[string]interface{}{"description": "Server saved."},
						"400": errorResponseRef(),
						"404": errorResponseRef(),
						"409": errorResponseRef(),
						"500": errorResponseRef(),
					},
				},
				"delete": map[string]interface{}{
					"summary":     "Delete an mcp.json MCP server",
					"description": "Removes the named entry from the mcp.json file that defines it (project **`.coddy/mcp.json`** or global **`<home>/mcp.json`**); a project entry's switches in `<home>/mcp-overrides.json` go with it. Live sessions close the server.",
					"operationId": "deleteMCPServer",
					"parameters":  []interface{}{mcpServerNameParam(), mcpWorkspaceSessionParam()},
					"responses": map[string]interface{}{
						"200": map[string]interface{}{"description": "Server deleted."},
						"400": errorResponseRef(),
						"404": errorResponseRef(),
					},
				},
			},
			"/coddy/skills/sync": map[string]interface{}{
				"post": map[string]interface{}{
					"summary":     "Read the skill marketplaces and report newer versions",
					"description": "Reads again the list of every marketplace and source in effect for the session workspace (the server default workspace without **X-Coddy-Session-ID**): the built-in **`rpa-skills`**, the entries of **`<home>/marketplaces.json`** and those of the workspace's **`.coddy/marketplaces.json`** the trust gate admits. It records the list of each marketplace and answers with the installed skills a newer version is published for, the skills of the standard delivery included. It installs and updates nothing: **`POST /coddy/skills/update`** installs the newer versions, **`POST /coddy/skills/install`** a plugin or a source. A project entry the gate holds back (**`skills.project_trust`**) is reported in **`held`** and not read. Manual only - never runs automatically.",
					"operationId": "syncSkills",
					"parameters": []interface{}{
						map[string]interface{}{
							"name": "source", "in": "query", "required": false,
							"schema":      map[string]string{"type": "string"},
							"description": "Read only this marketplace (by name) or source (by address), and report only the skills installed from it. Omit to read everything in effect. A project entry the trust gate holds back is refused with 400, and so is a key nothing in effect answers to.",
						},
					},
					"responses": map[string]interface{}{
						"200": map[string]interface{}{
							"description": "What was read and the updates it found.",
							"content": map[string]interface{}{
								"application/json": map[string]interface{}{
									"schema": map[string]interface{}{"$ref": "#/components/schemas/SkillIndexResult"},
								},
							},
						},
						"400": errorResponseRef(),
						"500": errorResponseRef(),
					},
				},
			},
			"/coddy/skills/sources": map[string]interface{}{
				"get": map[string]interface{}{
					"summary":     "List skill sources and marketplaces",
					"description": "Lists what is declared for the session workspace (the server default workspace without **X-Coddy-Session-ID**, as the MCP tab does): the built-in source, the entries of **`<home>/marketplaces.json`** and those of the workspace's **`.coddy/marketplaces.json`**, each once, with its kind, origin, file and trust state. A project entry takes effect only as **`skills.project_trust`** allows: under `ask` once approved for the workspace (`POST /coddy/skills/sources/trust`).",
					"operationId": "listSkillSources",
					"responses": map[string]interface{}{
						"200": map[string]interface{}{
							"description": "Declared sources and marketplaces.",
							"content": map[string]interface{}{
								"application/json": map[string]interface{}{
									"schema": map[string]interface{}{
										"type": "object",
										"properties": map[string]interface{}{
											"object":        map[string]string{"type": "string", "example": "coddy.skills_sources"},
											"workspace":     map[string]string{"type": "string", "description": "The workspace whose project file was read."},
											"project_trust": map[string]interface{}{"type": "string", "enum": []string{"ask", "allow", "deny"}, "description": "The skills.project_trust in force."},
											"items":         map[string]interface{}{"type": "array", "items": map[string]string{"type": "string"}, "description": "The sources installed whole that are in effect: the operator's, then the project's the gate admits."},
											"system":        map[string]interface{}{"type": "array", "items": map[string]string{"type": "string"}, "description": "The addresses of the marketplaces Coddy brings itself (`EvilFreelancer/rpa-skills`, listed in entries as the marketplace `rpa-skills`). They are in no file, always trusted, DELETE refuses them by name or address, and a client should offer no remove control for them."},
											"entries": map[string]interface{}{
												"type":  "array",
												"items": map[string]interface{}{"$ref": "#/components/schemas/SkillSourceEntry"},
											},
											"errors": map[string]interface{}{"type": "array", "items": map[string]string{"type": "string"}, "description": "A marketplaces.json that could not be read; it declares nothing until repaired."},
										},
									},
								},
							},
						},
					},
				},
				"post": map[string]interface{}{
					"summary":     "Declare a skill source or marketplace",
					"description": "Declares a source (installed whole when it is installed: every plugin it publishes at that moment) or, with **`kind: marketplace`**, a catalog whose plugins are installed one by one (its **`marketplace.json`** is read for its name). **`scope: global`** (default) writes **`<home>/marketplaces.json`**; **`scope: local`** writes the session workspace's **`.coddy/marketplaces.json`** and approves the entry for that workspace, the operator having typed it. Set **`sync:true`** to also install every plugin of a source this call declares; a source declared already and the built-in catalogue install nothing (the answer says **`added:false`** and carries no **`sync`**), and with **`kind: marketplace`** it is a 400, because declaring a marketplace installs nothing. Declaring alone installs nothing, and nothing installs the source later but **`POST /coddy/skills/install`**. config.yaml is not touched.",
					"operationId": "addSkillSource",
					"requestBody": map[string]interface{}{
						"required": true,
						"content": map[string]interface{}{
							"application/json": map[string]interface{}{
								"schema": map[string]interface{}{
									"type": "object",
									"properties": map[string]interface{}{
										"source": map[string]string{"type": "string", "description": "owner/repo[@ref], a git URL, or a marketplace.json URL."},
										"sync":   map[string]interface{}{"type": "boolean", "description": "Install every plugin of the source when this call declares it (kind source only); nothing for a source declared already or the built-in catalogue."},
										"scope":  map[string]interface{}{"type": "string", "enum": []string{"global", "local"}, "description": "global: <home>/marketplaces.json (default); local: the workspace's .coddy/marketplaces.json."},
										"kind":   map[string]interface{}{"type": "string", "enum": []string{"source", "marketplace"}, "description": "source (default): installed whole; marketplace: a catalog."},
									},
									"required": []interface{}{"source"},
								},
							},
						},
					},
					"responses": map[string]interface{}{
						"200": map[string]interface{}{"description": "Declared (added:false when it was declared already), with an optional sync result."},
						"400": errorResponseRef(),
						"500": errorResponseRef(),
					},
				},
				"delete": map[string]interface{}{
					"summary":     "Remove a skill source or marketplace",
					"description": "Takes every source and marketplace **`source`** names (a marketplace by name, either kind by source in any spelling; a marketplace removed by name takes a source of its address with it) out of **`<home>/marketplaces.json`** and the session workspace's **`.coddy/marketplaces.json`** (only out of the one **`origin`** names, when given), with the approvals of the project entries removed. Already-installed skills remain until removed. Missing **`source`** returns 400, and so do an unknown **`origin`** and a source listed under **`system`** by `GET /coddy/skills/sources`: those are built into Coddy and are in no file.",
					"operationId": "removeSkillSource",
					"parameters": []interface{}{
						map[string]interface{}{
							"name": "source", "in": "query", "required": true,
							"schema":      map[string]string{"type": "string"},
							"description": "A marketplace name, or a source address.",
						},
						map[string]interface{}{
							"name": "origin", "in": "query", "required": false,
							"schema":      map[string]interface{}{"type": "string", "enum": []string{"home", "project"}},
							"description": "Remove only from this file (the origin of the row a client showed): home is <home>/marketplaces.json, project the workspace's .coddy/marketplaces.json. Omitted: both.",
						},
					},
					"responses": map[string]interface{}{
						"200": map[string]interface{}{"description": "Removed (or absent, with removed:false)."},
						"400": errorResponseRef(),
					},
				},
			},
			"/coddy/skills/sources/trust": map[string]interface{}{
				"post": map[string]interface{}{
					"summary":     "Approve a project skill source",
					"description": "Records the operator's approval of an entry of the session workspace's **`.coddy/marketplaces.json`** for that workspace, so it is read and can be installed from. Approving installs nothing. The optional **`fingerprint`** names the entry the operator was shown (`GET /coddy/skills/sources`); when the checkout rewrote it since, the answer is **409** and nothing is recorded. Receipts live in **`<home>/skills-trust.json`**. **400** for an entry no file declares, one of the operator's own or the built-in one (they need no approval), and under **`skills.project_trust: deny`**.",
					"operationId": "trustSkillSource",
					"requestBody": map[string]interface{}{
						"required": true,
						"content": map[string]interface{}{
							"application/json": map[string]interface{}{
								"schema": map[string]interface{}{
									"type": "object",
									"properties": map[string]interface{}{
										"key":         map[string]string{"type": "string", "description": "A marketplace name, or a source address."},
										"fingerprint": map[string]string{"type": "string", "description": "The fingerprint the listing reported for the entry."},
									},
									"required": []interface{}{"key"},
								},
							},
						},
					},
					"responses": map[string]interface{}{
						"200": map[string]interface{}{"description": "Approved: {\"ok\": true, \"fingerprint\": \"sha256:...\"}."},
						"400": errorResponseRef(),
						"409": errorResponseRef(),
					},
				},
			},
			"/coddy/skills/sources/untrust": map[string]interface{}{
				"post": map[string]interface{}{
					"summary":     "Withdraw the approval of a project skill source",
					"description": "Removes the receipt of the entry **`key`** names for the session workspace. Skills it installed stay until removed.",
					"operationId": "untrustSkillSource",
					"requestBody": map[string]interface{}{
						"required": true,
						"content": map[string]interface{}{
							"application/json": map[string]interface{}{
								"schema": map[string]interface{}{
									"type":       "object",
									"properties": map[string]interface{}{"key": map[string]string{"type": "string", "description": "A marketplace name, or a source address."}},
									"required":   []interface{}{"key"},
								},
							},
						},
					},
					"responses": map[string]interface{}{
						"200": map[string]interface{}{"description": "{\"ok\": true, \"removed\": bool}."},
						"400": errorResponseRef(),
					},
				},
			},
			"/coddy/skills/available": map[string]interface{}{
				"get": map[string]interface{}{
					"summary":     "List installable marketplace plugins",
					"description": "Fetches the manifest of every source and marketplace in effect for the workspace (network / git) and returns the plugins they advertise, each flagged with `installed`; a project entry the trust gate holds back offers nothing. `failed` names the marketplaces and sources that could not be read (a marketplace by name, a source by address), so the search can say why it finds nothing there; a source with no marketplace.json is no catalogue and is not listed in it. Backs the browse/filter install control.",
					"operationId": "listAvailablePlugins",
					"parameters":  []interface{}{listingCWDParam()},
					"responses": map[string]interface{}{
						"200": map[string]interface{}{"description": "Available plugins (items: name, description, version, source, installed) and the lists that could not be read (failed: source, error)."},
						"500": errorResponseRef(),
					},
				},
			},
			"/coddy/skills/install": map[string]interface{}{
				"post": map[string]interface{}{
					"summary":     "Install one plugin from a marketplace, or a source whole",
					"description": "With **`plugin`**, installs that single plugin from a marketplace source. Without it, installs every plugin the **`source`** publishes, every skill of a repository without a marketplace.json: a source the session workspace's files declare as it is (a project source once approved), any other declared in **`<home>/marketplaces.json`** first. Answers 400 when the plugin or the source is unknown, and when nothing could be installed (an archive refused, a plugin without skills), with the reason in the error message.",
					"operationId": "installPlugin",
					"requestBody": map[string]interface{}{
						"required": true,
						"content": map[string]interface{}{
							"application/json": map[string]interface{}{
								"schema": map[string]interface{}{
									"type": "object",
									"properties": map[string]interface{}{
										"source": map[string]string{"type": "string", "description": "Marketplace source the plugin comes from, or the source to install whole."},
										"plugin": map[string]string{"type": "string", "description": "Plugin name to install; omit to install every plugin of the source."},
									},
									"required": []interface{}{"source"},
								},
							},
						},
					},
					"responses": map[string]interface{}{
						"200": map[string]interface{}{"description": "Install result (added/updated/failed)."},
						"400": errorResponseRef(),
					},
				},
			},
			"/coddy/skills/updates": map[string]interface{}{
				"get": map[string]interface{}{
					"summary":     "Check installed remote skills for updates",
					"description": "For every installed remote skill, and every skill of the standard delivery still on disk (counted as installed from the built-in `rpa-skills` catalogue under its own name), fetches its marketplace source and compares the installed version against the latest declared upstream. Performs network / git access. Returns one entry per remote skill with **`update_available`** set when a newer version exists. For a zip-archive plugin without a declared version the upstream value is the archive **`sha256`** its entry declares, and any change of it is an update. A source a project of the workspace declares (**X-Coddy-Session-ID**, else the optional **`cwd`** query, else the server default cwd) that the trust gate holds back is not contacted and reports no update.",
					"operationId": "checkSkillUpdates",
					"parameters":  []interface{}{listingCWDParam()},
					"responses": map[string]interface{}{
						"200": map[string]interface{}{
							"description": "Per-skill update status.",
							"content": map[string]interface{}{
								"application/json": map[string]interface{}{
									"schema": map[string]interface{}{"$ref": "#/components/schemas/SkillUpdateList"},
								},
							},
						},
						"500": errorResponseRef(),
					},
				},
			},
			"/coddy/skills/update": map[string]interface{}{
				"post": map[string]interface{}{
					"summary":     "Update every skill that has a newer version",
					"description": "Installs the newer version of every installed skill whose marketplace or source publishes one (the check of `GET /coddy/skills/updates`), the skills of the standard delivery included. Only installed skills are written: a skill the operator removed is not installed back, not even as part of a plugin whose other skill is updated, and a copy newer than the published one is left as it is. Skills from a project source of the session workspace the trust gate holds back are skipped.",
					"operationId": "updateSkills",
					"responses": map[string]interface{}{
						"200": map[string]interface{}{
							"description": "Update result.",
							"content": map[string]interface{}{
								"application/json": map[string]interface{}{
									"schema": map[string]interface{}{"$ref": "#/components/schemas/SkillSyncResult"},
								},
							},
						},
						"400": errorResponseRef(),
					},
				},
			},
			"/coddy/skills/{name}/update": map[string]interface{}{
				"post": map[string]interface{}{
					"summary":     "Update a skill to its latest version",
					"description": "Reinstalls **{name}** - an installed skill, or the installed skills of the plugin of that name - from the marketplace or source it came from, at the version published now, unless what is installed is known to be that version or newer (then it is listed in **`current`** and nothing is written). Only the plugin's installed skills are written, never another plugin of the marketplace. Fails with 400 when the skill was not installed from a marketplace or a source, and when that source is a project entry of the session workspace the trust gate holds back (approval withdrawn, or `skills.project_trust: deny`). A source no file of the workspace declares any more stays updatable.",
					"operationId": "updateSkill",
					"parameters": []interface{}{
						map[string]interface{}{
							"name": "name", "in": "path", "required": true,
							"schema":      map[string]string{"type": "string"},
							"description": "Canonical skill name, or the name of a plugin (single segment, no slashes).",
						},
					},
					"responses": map[string]interface{}{
						"200": map[string]interface{}{
							"description": "Update result.",
							"content": map[string]interface{}{
								"application/json": map[string]interface{}{
									"schema": map[string]interface{}{"$ref": "#/components/schemas/SkillSyncResult"},
								},
							},
						},
						"400": errorResponseRef(),
					},
				},
			},
			"/coddy/skills/{name}": map[string]interface{}{
				"delete": map[string]interface{}{
					"summary":     "Remove a remote skill",
					"description": "Deletes any on-disk skill by name (its directory, and its remote provenance entry when synced). Bundled (read-only) skills cannot be deleted and return 400; so do skills outside the configured skill directories. The skill is looked up in the workspace of the session in **X-Coddy-Session-ID**, else the folder in **`cwd`**, else the server default cwd, the way the skills list resolves it. A skill linked into a skills directory from elsewhere is removed as the link: what it points at stays on disk.",
					"operationId": "removeRemoteSkill",
					"parameters": []interface{}{
						map[string]interface{}{
							"name": "name", "in": "path", "required": true,
							"schema":      map[string]string{"type": "string"},
							"description": "Canonical skill name (single segment, no slashes).",
						},
						listingCWDParam(),
					},
					"responses": map[string]interface{}{
						"200": map[string]interface{}{"description": "Remote skill removed."},
						"400": errorResponseRef(),
					},
				},
			},
			"/coddy/sessions/{id}/cancel": map[string]interface{}{
				"post": map[string]interface{}{
					"summary": "Cancel active generation for a session",
					"description": "Best-effort cancellation of the current ReAct or direct completion turn. The optional JSON body takes **continue_queue** (default **false**). With **true**, an eligible in-process ordinary profile prompt reserves every pending queue row in FIFO order, including duplicates and images, interrupts only its current child run, and continues under the same root admission. An accepted reservation returns **queueContinued: true** without writing a disk cancel signal; this acknowledges acceptance, not completion of the continuation. " +
						"An empty queue, a pending cancellation or an unsupported admission falls back to legacy full cancellation. Direct completions, explicit plan runs and permission-resume admissions do not support queue interruption. Legacy cancellation drops pending steer rows and retains after_turn rows without auto-starting them; it returns no **queueContinued** field and writes a cross-process cancel signal for persisted bundles so another **coddy** process holding the turn can observe cooperative cancel. Provider failures do not by themselves request continuation. " +
						"An empty body, **null** or **{}** keeps legacy behavior. Malformed JSON, a non-boolean **continue_queue**, trailing JSON or a body over 1 KiB answers **400** before cancellation. When assistant tokens were already streamed, the server persists that partial **assistant** message before the interrupted run ends. Optional header **X-Coddy-Session-ID** must match **{id}** when set.",
					"parameters": []interface{}{
						map[string]interface{}{
							"name":        "id",
							"in":          "path",
							"required":    true,
							"schema":      map[string]string{"type": "string"},
							"description": "Session id.",
						},
					},
					"requestBody": map[string]interface{}{
						"required": false,
						"content": map[string]interface{}{
							"application/json": map[string]interface{}{
								"schema": map[string]interface{}{
									"type": "object", "nullable": true,
									"properties": map[string]interface{}{
										"continue_queue": map[string]interface{}{
											"type": "boolean", "default": false,
											"description": "Request queue interruption on an eligible in-process ordinary profile prompt; otherwise use legacy full cancellation.",
										},
									},
								},
							},
						},
					},
					"responses": map[string]interface{}{
						"200": map[string]interface{}{
							"description": "Cancellation requested, or queue interruption accepted. Neither confirms that the running turn has completed.",
							"content": map[string]interface{}{
								"application/json": map[string]interface{}{
									"schema": map[string]interface{}{
										"type": "object", "required": []string{"object", "id"},
										"properties": map[string]interface{}{
											"object": map[string]interface{}{"type": "string", "enum": []string{"coddy.session_cancelled"}},
											"id":     map[string]interface{}{"type": "string"},
											"queueContinued": map[string]interface{}{
												"type":        "boolean",
												"description": "Present and true only when queue interruption was accepted, not when its continuation completed. Absent on legacy full cancellation.",
											},
										},
									},
								},
							},
						},
						"400": errorResponseRef(),
						"404": errorResponseRef(),
					},
				},
			},
			"/coddy/sessions/{id}/plans/{slug}": map[string]interface{}{
				"patch": map[string]interface{}{
					"summary":     "Run a design plan",
					"description": "Body **`{\"runPlan\": true}`** runs **RunPlan** synchronously: the session switches to **agent** mode, the plan document is injected and one agent turn runs. Prefer **POST /v1/responses** with **`metadata.runPlanSlug`** for streaming. The run is admitted like any other turn (turn lock, registration, cancellation) and selects the neutral formatting profile for later HTTP wakes.",
					"operationId": "coddyDesignPlanRun",
					"parameters": []interface{}{
						map[string]interface{}{
							"name": "id", "in": "path", "required": true,
							"schema":      map[string]string{"type": "string"},
							"description": "Session id.",
						},
						map[string]interface{}{
							"name": "slug", "in": "path", "required": true,
							"schema":      map[string]string{"type": "string"},
							"description": "Plan slug (the file name under the session's plans/ directory without the .plan.md suffix).",
						},
					},
					"requestBody": map[string]interface{}{
						"required": true,
						"content": map[string]interface{}{
							"application/json": map[string]interface{}{
								"schema": map[string]interface{}{
									"type":     "object",
									"required": []interface{}{"runPlan"},
									"properties": map[string]interface{}{
										"runPlan": map[string]interface{}{"type": "boolean", "description": "Must be true; any other patch is rejected."},
									},
								},
							},
						},
					},
					"responses": map[string]interface{}{
						"200": map[string]interface{}{
							"description": "Plan run finished",
							"content": map[string]interface{}{
								"application/json": map[string]interface{}{
									"schema": map[string]interface{}{
										"type": "object",
										"properties": map[string]interface{}{
											"object":     map[string]string{"type": "string"},
											"stopReason": map[string]string{"type": "string"},
										},
									},
								},
							},
						},
						"400": errorResponseRef(),
						"404": errorResponseRef(),
						"409": map[string]interface{}{
							"description": "The session is in **ask** mode (read-only: switch the mode first, then run), the session is a subagent child whose transcript is read-only, or another turn already holds the session turn lock.",
							"content": map[string]interface{}{
								"application/json": map[string]interface{}{
									"schema": map[string]interface{}{"$ref": "#/components/schemas/ErrorEnvelope"},
								},
							},
						},
						"500": errorResponseRef(),
					},
				},
			},
			"/coddy/sessions/{id}/compact": map[string]interface{}{
				"post": map[string]interface{}{
					"summary":     "Compact (summarize) older session history",
					"description": "Summarizes conversation history into a single summary row inserted into the transcript. As a manual trigger it forces compaction, folding whatever exists even below the keep-recent boundary (**compaction.keep_recent_turns**, default 2 user turns) by reducing the kept tail as needed; nothing_to_compact is returned only when there is no prior conversation. Later LLM prompts replay only the summary plus the kept tail; the persisted transcript keeps every original message. Equivalent to the built-in **/compact** prompt command (**model** is its **--model** option, **reasoning** its **--reasoning**). It runs as a turn of the session: **GET /coddy/events** publishes **turn_started** and **turn_ended** for it, so a client watching the session reloads the smaller context usage, and a second turn meanwhile is refused. **400** when compaction is disabled, the body is malformed, **model** names no single configured model or **reasoning** is a level the summarizer does not offer (checked before the session is admitted: no turn starts for it). **409** when another agent turn is running or the session is being deleted; a child session spawned by **spawn_agent** is a read-only transcript and answers **409** as well. A history larger than the summarizer's own context window is folded in several passes rather than refused, each pass carrying the summary so far; **steps** reports how many it took, and the progress is published as a **compact_context** tool-call row on the session stream.",
					"parameters": []interface{}{
						map[string]interface{}{
							"name":        "id",
							"in":          "path",
							"required":    true,
							"schema":      map[string]string{"type": "string"},
							"description": "Session id.",
						},
					},
					"requestBody": map[string]interface{}{
						"required": false,
						"content": map[string]interface{}{
							"application/json": map[string]interface{}{
								"schema": map[string]interface{}{
									"type": "object",
									"properties": map[string]interface{}{
										"instructions": map[string]string{
											"type":        "string",
											"description": "Optional extra guidance for the summarizer (what to emphasize).",
										},
										"model": map[string]string{
											"type":        "string",
											"description": "Optional summarizer for this one compaction: a configured models[].model or its name without the provider (either in any letter case), or a part of one that matches exactly one model (case-insensitive). The configured chain (compaction.model, compaction.fallback_models, the session's model) stays behind it as the fallback when its provider fails. A name that matches no model, or more than one, is refused with 400 and nothing is compacted. Omitted or empty follows the configuration.",
										},
										"reasoning": map[string]string{
											"type":        "string",
											"description": "Optional reasoning level the summary is written at: a level the summarizer's model offers (the one model names, else compaction.model, else the session's), or default for its own. Fallback models that do not offer it run at their own level. A level the model does not offer is refused with 400 and nothing is compacted. The **/compact** command's **--reasoning** (**-r**).",
										},
									},
								},
							},
						},
					},
					"responses": map[string]interface{}{
						"200": map[string]interface{}{
							"description": "Compaction outcome.",
							"content": map[string]interface{}{
								"application/json": map[string]interface{}{
									"schema": map[string]interface{}{"$ref": "#/components/schemas/CompactResult"},
								},
							},
						},
						"400": errorResponseRef(),
						"404": errorResponseRef(),
						"409": errorResponseRef(),
					},
				},
			},
		},
		"components": map[string]interface{}{
			"securitySchemes": map[string]interface{}{
				"bearerAuth": map[string]interface{}{
					"type":        "http",
					"scheme":      "bearer",
					"description": "Optional. When httpserver.auth_token (or --auth-token / CODDY_HTTP_TOKEN) is set, every /v1/* and /coddy/* route requires `Authorization: Bearer <token>` and returns 401 otherwise. Disabled by default. /docs and /openapi.* are also protected unless httpserver.public_docs is true. The public `/coddy/auth/*` routes (`me`, `login`, `login/verify`, `logout`, `telegram`, `browser`) are always reachable without it; the enrollment routes under `/coddy/auth/totp/*` and `/coddy/auth/backup-codes/*` take the sign-in cookie instead. While no credential is configured and httpserver.allow_insecure is off, a request that arrived on a loopback address is answered with 421 when its Host is not a loopback name, and any request that changes state (any method but GET, HEAD and OPTIONS) with 403 when it carries an Origin that is neither the server's own nor one httpserver.cors admits.",
				},
				"cookieAuth": map[string]interface{}{
					"type": "apiKey",
					"in":   "cookie",
					"name": sessionCookieBaseName + "_<host digest>",
					"description": "Optional, for browsers. When httpserver.login is configured (or CODDY_HTTP_USER / CODDY_HTTP_PASSWORD are set), `POST /coddy/auth/login` returns an HttpOnly `" + sessionCookieBaseName + "_<digest of the request host>` cookie (the digest keeps two servers on one host from overwriting each other's session, since cookies are not scoped by port) that opens the same routes a bearer token opens, including the SSE streams (no ?access_token= needed, since a same-origin EventSource sends cookies). An account with one-time codes on gets the cookie from `POST /coddy/auth/login/verify` instead, the challenge of the password step in hand. " +
						"The cookie is `SameSite=Strict`, so it never travels with a request another site caused. Cookie-authenticated requests that change state are additionally refused with 403 unless `Sec-Fetch-Site` says same-origin (or none) or `Origin` matches the request host - a non-browser client driving this API with a cookie has to send an `Origin` header, or present a bearer token instead. Bearer requests are never subject to that check. Sign-in is off by default. See https://coddy.dev/docs/operate/remote.",
				},
			},
			"schemas": map[string]interface{}{
				"UpdateInstall": map[string]interface{}{
					"type": "object", "additionalProperties": false,
					"required": []string{"route", "can_install", "reason", "command"},
					"properties": map[string]interface{}{
						"route":       map[string]interface{}{"type": "string", "enum": []string{update.RouteArchive, update.RouteWindows, update.RoutePackage, update.RouteHomebrew, update.RouteContainer, update.RouteDev, update.RouteManual}},
						"can_install": map[string]interface{}{"type": "boolean"},
						"reason":      map[string]interface{}{"type": "string"},
						"command":     map[string]interface{}{"type": "string"},
					},
				},
				"UpdateRestart": map[string]interface{}{
					"type": "object", "additionalProperties": false, "required": []string{"route"},
					"properties": map[string]interface{}{"route": map[string]interface{}{"type": "string", "enum": []string{"dispatcher", "systemd", "foreground", "manual"}}},
				},
				"UpdateStatus": map[string]interface{}{
					"type": "object", "additionalProperties": false,
					"required": []string{"current", "latest", "notes", "phase", "error", "available", "percent", "install", "restart", "active_sessions", "background_tasks"},
					"properties": map[string]interface{}{
						"current": map[string]interface{}{"type": "string"}, "latest": map[string]interface{}{"type": "string"},
						"notes": map[string]interface{}{"type": "string"},
						"phase": map[string]interface{}{"type": "string", "enum": []string{update.PhaseIdle, update.PhaseChecking, update.PhaseInstalling, update.PhaseInstalled, update.PhaseFailed}},
						"error": map[string]interface{}{"type": "string"}, "available": map[string]interface{}{"type": "boolean"},
						"percent":          map[string]interface{}{"type": "integer", "minimum": 0, "maximum": 100},
						"install":          map[string]interface{}{"$ref": "#/components/schemas/UpdateInstall"},
						"restart":          map[string]interface{}{"$ref": "#/components/schemas/UpdateRestart"},
						"active_sessions":  map[string]interface{}{"type": "integer", "minimum": 0},
						"background_tasks": map[string]interface{}{"type": "integer", "minimum": 0},
					},
				},
				"UpdateVersionRequest": map[string]interface{}{
					"type": "object", "additionalProperties": false, "required": []string{"version"},
					"properties": map[string]interface{}{"version": map[string]interface{}{"type": "string", "minLength": 1}},
				},
				"SessionPromptHistory": map[string]interface{}{
					"type": "object", "required": []string{"prompts"}, "additionalProperties": false,
					"properties": map[string]interface{}{
						"prompts": map[string]interface{}{
							"type": "array",
							"items": map[string]interface{}{
								"type": "object", "required": []string{"turn", "text"}, "additionalProperties": false,
								"properties": map[string]interface{}{
									"turn":           map[string]interface{}{"type": "integer", "minimum": 0},
									"text":           map[string]interface{}{"type": "string", "maxLength": 160},
									"created_at_utc": map[string]interface{}{"type": "string", "format": "date-time", "description": "The message's stored UTC timestamp; omitted when unavailable in older conversations."},
								},
							},
						},
					},
				},
				"SubagentCatalogEntry": map[string]interface{}{
					"type":        "object",
					"description": "One subagent definition as the catalog shows it, with the trust decision for the requested workspace.",
					"properties": map[string]interface{}{
						"name":           map[string]string{"type": "string"},
						"description":    map[string]string{"type": "string"},
						"scope":          map[string]interface{}{"type": "string", "enum": []string{"builtin", "user", "project"}},
						"path":           map[string]string{"type": "string", "description": "Definition file; absent for built-ins."},
						"digest":         map[string]string{"type": "string", "description": "SHA-256 of the definition bytes (the embedded bytes for built-ins)."},
						"model":          map[string]string{"type": "string", "description": "models[].model id from the frontmatter, when set."},
						"mode":           map[string]string{"type": "string", "description": "agent or plan from the frontmatter, when set."},
						"builtin":        map[string]string{"type": "boolean"},
						"hidden":         map[string]string{"type": "boolean", "description": "Kept out of the model-facing catalog; still spawnable by name."},
						"trust":          map[string]interface{}{"type": "string", "enum": []string{"trusted", "needs_approval"}},
						"trusted":        map[string]string{"type": "boolean"},
						"needs_approval": map[string]string{"type": "boolean"},
						"tools": map[string]interface{}{
							"type": "array", "items": map[string]string{"type": "string"},
							"description": "Allowlist from the frontmatter (exact names, a bare * or prefix* patterns); absent means everything the spawning session can call.",
						},
						"skills": map[string]interface{}{
							"type": "array", "items": map[string]string{"type": "string"},
							"description": "Allowed skill names. Omitted means no additional limit; [] allows none. A spawn can only narrow the set.",
						},
						"disallowed_skills": map[string]interface{}{
							"type": "array", "items": map[string]string{"type": "string"},
							"description": "Skill names excluded even when listed in skills. Both lists are visible before approval.",
						},
						"disallowed_tools": map[string]interface{}{
							"type": "array", "items": map[string]string{"type": "string"},
							"description": "Denylist from the frontmatter; it wins over tools.",
						},
						"permission_mode": map[string]interface{}{"type": "string", "enum": []string{"ask", "accept_edits", "bypass"}, "description": "Requested permission mode; absent means inherit. It can only narrow the parent's mode."},
						"timeout_seconds": map[string]string{"type": "integer", "description": "The definition's own run limit; absent defers to the call and subagents.default_timeout_seconds."},
						"max_turns":       map[string]string{"type": "integer", "description": "Cap on the child's ReAct rounds; absent follows subagents.max_turns, then agent.max_turns."},
						"background":      map[string]string{"type": "boolean", "description": "The definition forces detached runs whatever the call asks for."},
						"isolation":       map[string]interface{}{"type": "string", "enum": []string{"worktree"}, "description": "worktree: the child works in a git worktree of its own, on a new branch at the commit the spawning session's checkout is on; absent means the spawning session's folder."},
						"spawns": map[string]interface{}{
							"type": "array", "items": map[string]string{"type": "string"},
							"description": "Spawn allowlist from the frontmatter (same pattern syntax as tools): names the child may delegate to, including one level past subagents.max_depth. Honored for builtin and user scope only; a project definition's declaration is shown but ignored.",
						},
						"role_bytes": map[string]string{"type": "integer", "description": "Size of the role body. The body itself is never served: an unapproved file's instructions must not reach a client that would render them."},
					},
					"required": []string{"name", "description", "scope", "builtin", "hidden", "trust", "trusted", "needs_approval"},
				},
				"HookCatalogHandler": map[string]interface{}{
					"type":        "object",
					"description": "One handler of a hooks file as the catalog shows it.",
					"properties": map[string]interface{}{
						"event":           map[string]string{"type": "string", "description": "Event name, for example PreToolUse."},
						"matcher":         map[string]string{"type": "string", "description": "Matcher of the group; absent or empty means every occurrence."},
						"type":            map[string]string{"type": "string", "description": "Handler type; only command runs."},
						"command":         map[string]string{"type": "string"},
						"args":            map[string]interface{}{"type": "array", "items": map[string]string{"type": "string"}, "description": "Present for the exec form."},
						"timeout_seconds": map[string]string{"type": "integer"},
						"async":           map[string]string{"type": "boolean"},
						"fail_closed":     map[string]string{"type": "boolean"},
						"unsupported":     map[string]string{"type": "string", "description": "Why the handler never runs (an unsupported type)."},
					},
					"required": []string{"event", "type"},
				},
				"HookCatalogEntry": map[string]interface{}{
					"type":        "object",
					"description": "One hook definition file as the catalog shows it, with the trust decision for the requested workspace.",
					"properties": map[string]interface{}{
						"file":           map[string]string{"type": "string", "description": "The name receipts and the CLI use: the workspace-relative path for project scope, the absolute path otherwise."},
						"path":           map[string]string{"type": "string", "description": "Absolute file path."},
						"scope":          map[string]interface{}{"type": "string", "enum": []string{"user", "project"}},
						"digest":         map[string]string{"type": "string", "description": "SHA-256 of the file bytes."},
						"trust":          map[string]interface{}{"type": "string", "enum": []string{"trusted", "needs_approval"}},
						"trusted":        map[string]string{"type": "boolean"},
						"needs_approval": map[string]string{"type": "boolean"},
						"error":          map[string]string{"type": "string", "description": "Parse or read error of an invalid file."},
						"warnings":       map[string]interface{}{"type": "array", "items": map[string]string{"type": "string"}},
						"hooks": map[string]interface{}{
							"type":  "array",
							"items": map[string]interface{}{"$ref": "#/components/schemas/HookCatalogHandler"},
						},
					},
					"required": []string{"file", "path", "scope", "trust", "trusted", "needs_approval", "hooks"},
				},
				"OpenAIErrorEnvelope": map[string]interface{}{
					"type":     "object",
					"required": []string{"error"},
					"properties": map[string]interface{}{
						"error": map[string]interface{}{
							"type":     "object",
							"required": []string{"message", "type", "code", "param"},
							"properties": map[string]interface{}{
								"message":         map[string]interface{}{"type": "string"},
								"type":            map[string]interface{}{"type": "string"},
								"code":            map[string]interface{}{"type": "string", "nullable": true},
								"param":           map[string]interface{}{"type": "string", "nullable": true},
								"upstream_status": map[string]interface{}{"type": "integer", "description": "Provider HTTP status, when available."},
								"retry_after":     map[string]interface{}{"type": "integer", "minimum": 1, "description": "Retry delay in seconds in a Chat Completions SSE error, when the provider named a pause. Blocking errors use the Retry-After header."},
							},
						},
					},
				},
				"ErrorEnvelope": map[string]interface{}{
					"type": "object",
					"properties": map[string]interface{}{
						"error": map[string]interface{}{
							"type": "object",
							"properties": map[string]interface{}{
								"message": map[string]string{"type": "string"},
								"type": map[string]string{
									"type":        "string",
									"description": "`upstream_error` when the failure came from the model's provider rather than from coddy (POST /v1/chat/completions and POST /v1/responses).",
								},
								"retry_after": map[string]interface{}{"type": "integer", "minimum": 1, "description": "Retry delay in seconds in a Chat Completions SSE error, when available."},
								"upstream_status": map[string]string{
									"type":        "integer",
									"description": "The HTTP status the provider answered with, when it answered one. The response status follows it: a provider 4xx is passed through, 429 with Retry-After when the provider named a pause, a 5xx becomes 502 (with the Retry-After of a 503 that named one) and a 504 or a timeout 504.",
								},
							},
						},
					},
				},
				"CompactResult": map[string]interface{}{
					"type": "object",
					"properties": map[string]interface{}{
						"compacted": map[string]interface{}{"type": "boolean", "description": "False when there was nothing to compact."},
						"reason":    map[string]string{"type": "string", "description": "Set to nothing_to_compact when compacted is false."},
						"summary":   map[string]string{"type": "string", "description": "Generated summary text (without the transcript preamble)."},
						"compacted_messages": map[string]interface{}{
							"type": "integer", "description": "How many history messages were folded into the summary.",
						},
						"kept_messages": map[string]interface{}{
							"type": "integer", "description": "How many messages after the summary stayed verbatim.",
						},
						"model": map[string]string{"type": "string", "description": "models[].model that produced the summary."},
						"steps": map[string]interface{}{
							"type":        "integer",
							"description": "How many summarization calls the fold took: 1 while the history fits one request, more when it was folded in passes because it did not.",
						},
					},
				},
				"SkillRow": map[string]interface{}{
					"type": "object",
					"properties": map[string]interface{}{
						"name":        map[string]string{"type": "string", "description": "Canonical skill name."},
						"description": map[string]string{"type": "string"},
						"file_path":   map[string]string{"type": "string"},
						"enabled":     map[string]interface{}{"type": "boolean", "description": "False when the skill is in the disabled list."},
						"version":     map[string]string{"type": "string", "description": "Installed version: the marketplace-declared version for synced skills, else `sha256:` and the first 12 hex digits of the archive for a plugin installed from a zip archive, else the SKILL.md frontmatter version. Absent when unknown."},
						"source":      map[string]string{"type": "string", "description": "The source the skill was installed from (as a marketplaces.json declares it, or as an install named it); absent for local/bundled skills."},
						"readonly":    map[string]interface{}{"type": "boolean", "description": "True for bundled skills, which cannot be deleted."},
					},
				},
				"SkillSyncResult": map[string]interface{}{
					"type": "object",
					"properties": map[string]interface{}{
						"ok":      map[string]interface{}{"type": "boolean"},
						"added":   map[string]interface{}{"type": "array", "items": map[string]string{"type": "string"}},
						"updated": map[string]interface{}{"type": "array", "items": map[string]string{"type": "string"}},
						"failed": map[string]interface{}{
							"type": "array",
							"items": map[string]interface{}{
								"type": "object",
								"properties": map[string]interface{}{
									"source": map[string]string{"type": "string"},
									"error":  map[string]string{"type": "string"},
								},
							},
						},
						"current": map[string]interface{}{"type": "array", "items": map[string]string{"type": "string"}, "description": "Skills an update by name left as they are: already the newest version, or newer."},
					},
				},
				"SkillIndexResult": map[string]interface{}{
					"type": "object",
					"properties": map[string]interface{}{
						"ok":   map[string]interface{}{"type": "boolean"},
						"read": map[string]interface{}{"type": "array", "items": map[string]string{"type": "string"}, "description": "What was read: a marketplace by its name, a source by its address."},
						"updates": map[string]interface{}{
							"type":        "array",
							"description": "Installed skills a newer version is published for; `POST /coddy/skills/update` installs them.",
							"items":       map[string]interface{}{"$ref": "#/components/schemas/SkillUpdateStatus"},
						},
						"failed": map[string]interface{}{
							"type": "array",
							"items": map[string]interface{}{
								"type": "object",
								"properties": map[string]interface{}{
									"source": map[string]string{"type": "string"},
									"error":  map[string]string{"type": "string"},
								},
							},
						},
						"held": map[string]interface{}{
							"type":        "array",
							"description": "Project entries the workspace trust gate kept out of the read.",
							"items":       map[string]interface{}{"$ref": "#/components/schemas/SkillSourceEntry"},
						},
					},
				},
				"SkillSourceEntry": map[string]interface{}{
					"type": "object",
					"properties": map[string]interface{}{
						"kind":        map[string]interface{}{"type": "string", "enum": []string{"source", "marketplace"}, "description": "source: installed whole; marketplace: a catalog whose plugins are installed one by one."},
						"name":        map[string]string{"type": "string", "description": "A marketplace's name, what <plugin>@<name> uses."},
						"source":      map[string]string{"type": "string", "description": "owner/repo, a git URL or a marketplace.json URL."},
						"origin":      map[string]interface{}{"type": "string", "enum": []string{"system", "home", "project"}, "description": "Built into Coddy, <home>/marketplaces.json, or the workspace's .coddy/marketplaces.json."},
						"source_path": map[string]string{"type": "string", "description": "The file it is declared in; absent for the built-in marketplace."},
						"gated":       map[string]interface{}{"type": "boolean", "description": "True for a project entry, the kind the trust gate decides on."},
						"trusted":     map[string]interface{}{"type": "boolean"},
						"status":      map[string]interface{}{"type": "string", "enum": []string{"ready", "needs_approval", "denied"}},
						"fingerprint": map[string]string{"type": "string", "description": "The digest an approval of a project entry binds to."},
					},
				},
				"SkillList": map[string]interface{}{
					"type": "object",
					"properties": map[string]interface{}{
						"object": map[string]string{"type": "string", "example": "coddy.skills_list"},
						"items": map[string]interface{}{
							"type":  "array",
							"items": map[string]interface{}{"$ref": "#/components/schemas/SkillRow"},
						},
					},
				},
				"SkillUpdateList": map[string]interface{}{
					"type": "object",
					"properties": map[string]interface{}{
						"object": map[string]string{"type": "string", "example": "coddy.skills_updates"},
						"items": map[string]interface{}{
							"type":  "array",
							"items": map[string]interface{}{"$ref": "#/components/schemas/SkillUpdateStatus"},
						},
					},
				},
				"SkillUpdateStatus": map[string]interface{}{
					"type": "object",
					"properties": map[string]interface{}{
						"name":             map[string]string{"type": "string", "description": "Installed remote skill name."},
						"source":           map[string]string{"type": "string", "description": "Configured source it was installed from; the built-in `EvilFreelancer/rpa-skills` for a skill of the standard delivery."},
						"version":          map[string]string{"type": "string", "description": "Installed version."},
						"latest":           map[string]string{"type": "string", "description": "Latest version declared by the source."},
						"update_available": map[string]interface{}{"type": "boolean", "description": "True when latest is newer than the installed version, or, when either is an archive digest (`sha256:` and 12 hex digits), different from it."},
					},
				},
				"MCPToolRow": map[string]interface{}{
					"type": "object",
					"properties": map[string]interface{}{
						"name":        map[string]string{"type": "string", "description": "Tool name as advertised by the server."},
						"description": map[string]string{"type": "string"},
						"enabled":     map[string]interface{}{"type": "boolean", "description": "False when the tool is in the server's disabled-tools list."},
					},
				},
				"MCPServerRow": map[string]interface{}{
					"type": "object",
					"properties": map[string]interface{}{
						"name":        map[string]string{"type": "string", "description": "Server name (unique across the merged list)."},
						"source":      map[string]interface{}{"type": "string", "enum": []string{"global", "local"}, "description": "Scope: global (<home>/mcp.json) or local (./.coddy/mcp.json)."},
						"origin":      map[string]interface{}{"type": "string", "enum": []string{"home", "project"}, "description": "File that owns the definition: <home>/mcp.json or ./.coddy/mcp.json."},
						"transport":   map[string]string{"type": "string", "description": "Effective transport: stdio, http (streamable, with legacy-SSE fallback), or sse."},
						"command":     map[string]string{"type": "string"},
						"args":        map[string]interface{}{"type": "array", "items": map[string]string{"type": "string"}},
						"url":         map[string]string{"type": "string"},
						"env":         map[string]interface{}{"type": "object", "additionalProperties": map[string]string{"type": "string"}, "description": "Names of the environment variables the declaration sets; every value is `<redacted>`."},
						"headers":     map[string]interface{}{"type": "object", "additionalProperties": map[string]string{"type": "string"}, "description": "Names of the HTTP headers sent to http/sse servers; every value is `<redacted>`."},
						"reads":       map[string]interface{}{"type": "array", "items": map[string]string{"type": "string"}, "description": "Names of the environment variables of the Coddy process the declaration's values read (${NAME}), shown by an approval since header values are not."},
						"enabled":     map[string]interface{}{"type": "boolean", "description": "False when the server-level disabled switch is set."},
						"status":      map[string]interface{}{"type": "string", "enum": []string{"connected", "error", "disabled", "unsupported", "needs_approval", "denied"}, "description": "Probe result: connected (tools listed), error (probe failed), disabled (switched off), unsupported (unknown transport type), needs_approval (project entry awaiting workspace approval; not probed), denied (project entries switched off by mcp.project_trust)."},
						"error":       map[string]string{"type": "string", "description": "Probe error message when status is error or unsupported (the URL as written, `<redacted>` for a value the declaration resolves to), or why the trust gate refused the entry."},
						"source_path": map[string]string{"type": "string", "description": "File the declaration was read from."},
						"trusted":     map[string]interface{}{"type": "boolean", "description": "False only for a project entry the workspace trust gate holds back."},
						"gated":       map[string]interface{}{"type": "boolean", "description": "True for project-local entries, the ones the trust gate applies to."},
						"fingerprint": map[string]string{"type": "string", "description": "Digest of the command-bearing declaration; an approval binds to this value."},
						"tools": map[string]interface{}{
							"type":  "array",
							"items": map[string]interface{}{"$ref": "#/components/schemas/MCPToolRow"},
						},
						"disabled_tools": map[string]interface{}{"type": "array", "items": map[string]string{"type": "string"}},
					},
				},
				"MCPServerList": map[string]interface{}{
					"type": "object",
					"properties": map[string]interface{}{
						"object":        map[string]string{"type": "string", "example": "coddy.mcp_list"},
						"workspace":     map[string]string{"type": "string", "description": "The project the approvals are recorded against: the session workspace the rows were merged for, or for a linked git worktree the same folder of its main checkout, whose approvals the worktree shares."},
						"project_trust": map[string]interface{}{"type": "string", "enum": []string{"ask", "allow", "deny"}, "description": "Effective mcp.project_trust policy."},
						"items": map[string]interface{}{
							"type":  "array",
							"items": map[string]interface{}{"$ref": "#/components/schemas/MCPServerRow"},
						},
					},
				},
				"MCPJSONServer": map[string]interface{}{
					"type":        "object",
					"description": "One mcp.json entry (global <home>/mcp.json or project .coddy/mcp.json; Cursor-compatible).",
					"properties": map[string]interface{}{
						"type":          map[string]interface{}{"type": "string", "enum": []string{"stdio", "http", "sse"}, "description": "Transport; empty means stdio. Inferred as http for url-only entries."},
						"command":       map[string]string{"type": "string", "description": "Executable for stdio transport."},
						"args":          map[string]interface{}{"type": "array", "items": map[string]string{"type": "string"}},
						"env":           map[string]interface{}{"type": "object", "additionalProperties": map[string]string{"type": "string"}, "description": "Environment of a stdio server; on PUT a value of `<redacted>` keeps the stored one."},
						"url":           map[string]string{"type": "string", "description": "Remote endpoint for http/sse transports."},
						"headers":       map[string]interface{}{"type": "object", "additionalProperties": map[string]string{"type": "string"}, "description": "HTTP headers of an http/sse server; on PUT a value of `<redacted>` keeps the stored one."},
						"disabled":      map[string]interface{}{"type": "boolean"},
						"disabledTools": map[string]interface{}{"type": "array", "items": map[string]string{"type": "string"}},
					},
				},
				"DecisionModelCapability": map[string]interface{}{
					"type": "object", "required": []string{"enable"},
					"properties": map[string]interface{}{
						"enable": map[string]string{"type": "boolean", "description": "Whether the model can be used for decisions."},
						"api":    map[string]interface{}{"type": "string", "enum": []string{"systemone", "decisions"}, "description": "Decision protocol. Omit in a model override to use automatic detection."},
						"only":   map[string]string{"type": "boolean", "description": "Decision-only role. Such a model is not offered for chat, even when decisions are disabled."},
					},
				},
				"ProviderModelsResult": map[string]interface{}{
					"type": "object", "required": []string{"ok", "models"},
					"properties": map[string]interface{}{
						"ok":    map[string]string{"type": "boolean"},
						"error": map[string]string{"type": "string"},
						"models": map[string]interface{}{"type": "array", "items": map[string]interface{}{
							"type": "object", "required": []string{"id"},
							"properties": map[string]interface{}{
								"id":                map[string]string{"type": "string"},
								"name":              map[string]string{"type": "string"},
								"context_window":    map[string]string{"type": "integer"},
								"max_output_tokens": map[string]string{"type": "integer", "description": "Output ceiling reported by OpenCode."},
								"max_tokens":        map[string]string{"type": "integer", "description": "Starting completion budget after reserving prompt space."},
								"reasoning_levels":  map[string]any{"type": "array", "items": map[string]string{"type": "string"}, "description": "Codex or OpenCode effort tiers. An explicit empty list disables detection."},
								"reasoning_default": map[string]string{"type": "string", "description": "Advertised default among the effort tiers."},
								"price": map[string]any{
									"type": "object", "description": "OpenCode base text prices in USD per million tokens.",
									"required": []string{"input", "output"},
									"properties": map[string]any{
										"input":  map[string]string{"type": "number"},
										"output": map[string]string{"type": "number"},
										"cached": map[string]string{"type": "number"},
									},
								},
								"catalog":      map[string]string{"type": "object"},
								"multimodal":   map[string]string{"type": "boolean", "description": "The model accepts images as input."},
								"image_output": map[string]string{"type": "boolean", "description": "The model generates images."},
								"text_output":  map[string]string{"type": "boolean", "description": "The model generates text."},
								"decisions":    map[string]string{"$ref": "#/components/schemas/DecisionModelCapability"},
							},
						}},
					},
				},
				"CoddyConfigJSON": map[string]interface{}{
					"type":        "object",
					"description": "Coddy configuration as JSON (same logical fields as **config.yaml**). See **GET** `/coddy/config/schema` for the machine-readable JSON Schema.",
					"properties": map[string]interface{}{
						"host_credentials": map[string]interface{}{
							"type": "boolean", "readOnly": true,
							"description": "True when the process has a protected credential host; not a configuration setting.",
						},
						"providers": map[string]interface{}{"type": "array", "items": map[string]interface{}{
							"type": "object",
							"properties": map[string]interface{}{
								"api_key":            map[string]string{"type": "string", "description": "In protected mode, a nonempty replacement submitted on write; omitted on read."},
								"api_key_configured": map[string]interface{}{"type": "boolean", "readOnly": true},
								"clear_api_key":      map[string]interface{}{"type": "boolean", "writeOnly": true},
							},
						}},
						"httpserver": map[string]interface{}{"type": "object", "properties": map[string]interface{}{
							"remotes": map[string]interface{}{"type": "array", "items": map[string]interface{}{
								"type": "object",
								"properties": map[string]interface{}{
									"token":            map[string]string{"type": "string", "description": "In protected mode, a nonempty replacement submitted on write; omitted on read."},
									"token_configured": map[string]interface{}{"type": "boolean", "readOnly": true},
									"token_route":      map[string]interface{}{"type": "string", "readOnly": true},
									"clear_token":      map[string]interface{}{"type": "boolean", "writeOnly": true},
								},
							}},
						}},
						"models": map[string]interface{}{"type": "array", "items": map[string]interface{}{
							"type": "object",
							"properties": map[string]interface{}{
								"model": map[string]string{"type": "string", "description": "Qualified selector `provider_name/api_model_id`."},
								"decisions": map[string]interface{}{
									"allOf":       []interface{}{map[string]string{"$ref": "#/components/schemas/DecisionModelCapability"}},
									"properties":  map[string]interface{}{"detected": map[string]string{"type": "boolean", "description": "Imported capabilities can be refreshed on sign-in. Omit this flag for a manual override."}},
									"description": "Optional stored capability override. Omit the block to use automatic detection. An override cannot make a detected decision-only model chat-capable.",
								},
							},
						}},
						"decisions": map[string]interface{}{
							"type": "object",
							"properties": map[string]interface{}{
								"enable":    map[string]string{"type": "boolean"},
								"model":     map[string]string{"type": "string", "description": "Required when enabled. Choose a configured `provider_name/api_model_id`. Older configurations can keep an explicit bare NeuralDeep ID."},
								"threshold": map[string]string{"type": "number"},
							},
						},
						"decisions_model_capabilities": map[string]interface{}{
							"type": "object", "readOnly": true,
							"description":          "Detected decisions metadata keyed by qualified model selector. Returned by GET when available; not a configuration setting or a source of overrides on write.",
							"additionalProperties": map[string]string{"$ref": "#/components/schemas/DecisionModelCapability"},
						},
						"extension_values": map[string]any{
							"type": "object", "description": "Persistent UI extension scalar values, keyed by extension id then field id. Ordinary readable configuration; at most 128 fields per extension and 256 KiB total.",
							"additionalProperties": map[string]any{"type": "object", "maxProperties": 128, "additionalProperties": map[string]any{"anyOf": []any{map[string]any{"type": "string", "nullable": true}, map[string]any{"type": "number", "nullable": true}, map[string]any{"type": "boolean", "nullable": true}}}},
						},
						"revision": map[string]interface{}{
							"type":        "string",
							"description": "The configuration a **GET** document was read from; not a setting. Sent back unchanged with a **PUT**, it makes the save measure the values a client left alone against what that client read, so a save does not put back what another save changed in between.",
						},
					},
				},
				"CoddyConfigValidateResponse": map[string]interface{}{
					"type": "object",
					"properties": map[string]interface{}{
						"ok":    map[string]string{"type": "boolean"},
						"error": map[string]string{"type": "string"},
					},
				},
				"CoddyReasoningLevelsResponse": map[string]interface{}{
					"type": "object",
					"properties": map[string]interface{}{
						"ok":    map[string]string{"type": "boolean"},
						"error": map[string]string{"type": "string"},
						"model": map[string]string{"type": "string"},
						"levels": map[string]interface{}{
							"type":        "array",
							"items":       map[string]string{"type": "string"},
							"description": "Levels detected for this model id, in the order the composer offers them. Empty for a model without reasoning support.",
						},
						"detected": map[string]interface{}{
							"type":        "boolean",
							"description": "False when the model id matches no reasoning family, so the UI can say so instead of writing an override.",
						},
					},
					"required": []string{"ok", "levels", "detected"},
				},
				"OnboardingStatus": map[string]interface{}{
					"type": "object",
					"properties": map[string]interface{}{
						"first_run":             map[string]string{"type": "boolean"},
						"has_config":            map[string]string{"type": "boolean"},
						"has_providers":         map[string]string{"type": "boolean"},
						"has_models":            map[string]string{"type": "boolean"},
						"has_agent_model":       map[string]string{"type": "boolean"},
						"has_agent_credentials": map[string]string{"type": "boolean"},
						"missing_api_keys": map[string]interface{}{
							"type": "array", "items": map[string]string{"type": "string"},
							"description": "Provider rows with no usable credential source. Informational; only the agent's own provider gates the picker.",
						},
					},
					"required": []string{"first_run", "has_config", "has_providers", "has_models", "has_agent_model", "has_agent_credentials", "missing_api_keys"},
				},
				"DevinAuthStatus": map[string]interface{}{
					"type": "object",
					"properties": map[string]interface{}{
						"connected": map[string]string{"type": "boolean"},
						"source":    map[string]interface{}{"type": "string", "enum": []string{"coddy", "devin_cli", "api_key", "api_key_command", "env", "none"}},
						"masked":    map[string]string{"type": "string"},
						"email":     map[string]string{"type": "string"},
					},
					"required": []string{"connected", "source"},
				},
				"DevinAuthDeviceStart": map[string]interface{}{
					"type": "object",
					"properties": map[string]interface{}{
						"login_id":         map[string]string{"type": "string"},
						"verification_url": map[string]interface{}{"type": "string", "format": "uri"},
						"status":           map[string]string{"type": "string", "example": "pending"},
						"connected":        map[string]string{"type": "boolean"},
					},
					"required": []string{"login_id", "verification_url", "status", "connected"},
				},
				"CodexAuthStatus": map[string]interface{}{
					"type": "object",
					"properties": map[string]interface{}{
						"connected": map[string]string{"type": "boolean"},
						"source": map[string]interface{}{
							"type": "string", "enum": []string{"coddy", "codex_cli"},
						},
						"account_id": map[string]string{"type": "string"},
						"cli_login_row": map[string]interface{}{
							"type":        "string",
							"description": "Set when this row is not signed in while a Codex CLI login exists on the server that it may not use: the row that login serves. The Codex CLI login is one account and stands in for one codex row - the only one, or the row named `codex` among several.",
						},
					},
					"required": []string{"connected"},
				},
				"CodexAuthDeviceStart": map[string]interface{}{
					"type": "object",
					"properties": map[string]interface{}{
						"login_id":         map[string]string{"type": "string"},
						"verification_url": map[string]interface{}{"type": "string", "format": "uri"},
						"user_code":        map[string]string{"type": "string"},
						"status":           map[string]string{"type": "string", "example": "pending"},
						"connected":        map[string]string{"type": "boolean"},
					},
					"required": []string{"login_id", "verification_url", "user_code", "status", "connected"},
				},
				"CodexAuthDeviceStatus": map[string]interface{}{
					"type": "object",
					"properties": map[string]interface{}{
						"status": map[string]interface{}{
							"type": "string", "enum": []string{"pending", "completed", "failed"},
						},
						"connected": map[string]string{"type": "boolean"},
						"error":     map[string]string{"type": "string"},
					},
					"required": []string{"status", "connected"},
				},
				"NeuralDeepAuthDeviceStartRequest": map[string]interface{}{
					"type": "object",
					"properties": map[string]interface{}{
						"api_base": map[string]interface{}{
							"type":        "string",
							"enum":        []string{"https://api.neuraldeep.ru/v1", "https://api.neuraldeep.tech/v1"},
							"description": "Deployment to sign in against; decides which hub mints the key. Empty or absent: the saved provider row's `api_base`, else the default deployment.",
						},
						"proxy": map[string]interface{}{"type": "string", "description": "Current unsaved provider proxy. Absent keeps the resolved row; empty or `inherit` follows the system proxy; `none` connects directly."},
					},
				},
				"ProviderSignInProxyRequest": map[string]interface{}{"type": "object", "properties": map[string]interface{}{"proxy": map[string]interface{}{"type": "string", "description": "Current unsaved provider proxy. Absent keeps the resolved row; empty or `inherit` follows the system proxy; `none` connects directly."}}},
				"NeuralDeepAuthDeviceStart": map[string]interface{}{
					"type": "object",
					"properties": map[string]interface{}{
						"login_id": map[string]string{"type": "string"},
						"verification_url": map[string]interface{}{
							"type": "string", "format": "uri",
							"description": "Hub portal page to open: the complete URI with the pre-filled code when the hub provides one, otherwise the plain verification URI (the complete form is optional in RFC 8628).",
						},
						"user_code": map[string]string{"type": "string"},
						"status":    map[string]string{"type": "string", "example": "pending"},
						"connected": map[string]string{"type": "boolean"},
					},
					"required": []string{"login_id", "verification_url", "user_code", "status", "connected"},
				},
				"ProviderUsageList": map[string]interface{}{
					"type":     "object",
					"required": []string{"providers"},
					"properties": map[string]interface{}{
						"providers": map[string]interface{}{"type": "array", "items": map[string]interface{}{"$ref": "#/components/schemas/ProviderUsage"}},
					},
				},
				"ProviderUsageAnswer": map[string]interface{}{
					"type": "object",
					"properties": map[string]interface{}{
						"ok":           map[string]interface{}{"type": "boolean"},
						"unsupported":  map[string]interface{}{"type": "boolean", "description": "The provider type has no usage source, or the row's usage limits panel is switched off (then disabled is set too)."},
						"disabled":     map[string]interface{}{"type": "boolean", "description": "The row's usage limits panel is switched off in config (providers[].usage_limits_panel: false); nothing is read for it. Always paired with unsupported."},
						"provider":     map[string]interface{}{"type": "string", "description": "Provider row name, on the unsupported answer."},
						"providerType": map[string]interface{}{"type": "string", "description": "Provider wire type, on the unsupported answer."},
						"error":        map[string]interface{}{"type": "string", "description": "Failure kind of the latest read: unauthorized, unavailable, invalid."},
						"detail":       map[string]interface{}{"type": "string", "description": "What went wrong when the read itself failed (a cancelled request, no snapshot); absent otherwise."},
						"usage":        map[string]interface{}{"nullable": true, "allOf": []interface{}{map[string]interface{}{"$ref": "#/components/schemas/ProviderUsage"}}, "description": "The snapshot; null when a failed read has nothing stale to show."},
					},
				},
				"ProviderUsage": map[string]interface{}{
					"type":        "object",
					"description": "The provider_usage session update: the account quota behind a provider row. Relative durations are corrected for the snapshot's age at delivery.",
					"properties": map[string]interface{}{
						"sessionUpdate":   map[string]interface{}{"type": "string", "enum": []string{"provider_usage"}},
						"provider":        map[string]interface{}{"type": "string"},
						"providerType":    map[string]interface{}{"type": "string"},
						"observedAt":      map[string]interface{}{"type": "string", "description": "Hub timestamp of the counters, RFC3339."},
						"fetchedAt":       map[string]interface{}{"type": "string", "description": "Local time of the read, RFC3339."},
						"plan":            map[string]interface{}{"type": "string", "description": "Subscription tier: free, starter, pro."},
						"keyName":         map[string]interface{}{"type": "string"},
						"windows":         map[string]interface{}{"type": "array", "items": map[string]interface{}{"$ref": "#/components/schemas/UsageWindow"}},
						"rate":            map[string]interface{}{"type": "object", "properties": map[string]interface{}{"used": map[string]string{"type": "integer"}, "limit": map[string]string{"type": "integer"}, "remaining": map[string]string{"type": "integer"}, "resetInSec": map[string]string{"type": "integer"}}},
						"cooldownSec":     map[string]interface{}{"type": "integer"},
						"wallet":          map[string]interface{}{"type": "object", "properties": map[string]interface{}{"balanceRub": map[string]string{"type": "number"}, "spentRub30d": map[string]string{"type": "number"}}, "description": "The account's own rubles; the balance may be negative."},
						"blocked":         map[string]interface{}{"type": "boolean", "description": "A chat request would be refused now."},
						"blockers":        map[string]interface{}{"type": "array", "items": map[string]string{"type": "string"}, "description": "session_exhausted, week_exhausted, rpm_exhausted, session_cooldown, abuse_cooldown, daily_capacity_exhausted, key_blocked, key_cap_blocked, wallet_empty, user_blocked."},
						"retryAt":         map[string]interface{}{"type": "string"},
						"retryInSec":      map[string]interface{}{"type": "integer"},
						"unlimited":       map[string]interface{}{"type": "boolean", "description": "The key has no volume windows (wallet or bypass keys)."},
						"unlimitedModels": map[string]interface{}{"type": "array", "items": map[string]string{"type": "string"}, "description": "Upstream model ids that bypass the windows on a metered key."},
						"blockedModels": map[string]interface{}{"type": "array", "items": map[string]interface{}{"type": "object", "properties": map[string]interface{}{
							"model":      map[string]string{"type": "string"},
							"blocker":    map[string]string{"type": "string"},
							"retryAt":    map[string]string{"type": "string"},
							"retryInSec": map[string]string{"type": "integer"},
						}}, "description": "Upstream model ids the key may not call now, with the reason and when the gate lifts. These gates cover part of the catalogue, so blocked stays false and the account answers for every other model: match the list against your own selector."},
						"stale":          map[string]interface{}{"type": "boolean"},
						"error":          map[string]interface{}{"type": "string"},
						"unsupported":    map[string]interface{}{"type": "boolean"},
						"disabled":       map[string]interface{}{"type": "boolean", "description": "The row's usage limits panel is switched off (providers[].usage_limits_panel: false); paired with unsupported."},
						"refreshPending": map[string]interface{}{"type": "boolean"},
						"refreshInSec":   map[string]interface{}{"type": "integer"},
						"resuming":       map[string]interface{}{"type": "boolean", "description": "Sent by the agent on the turn stream while it waits for a hit limit to lift (agent.wait_for_limit_reset); the next turn-end read replaces it."},
					},
				},
				"UsageWindow": map[string]interface{}{
					"type": "object",
					"properties": map[string]interface{}{
						"id":          map[string]interface{}{"type": "string", "description": "Provider window identifier. OpenCode Go uses session (5h), week and month."},
						"label":       map[string]interface{}{"type": "string"},
						"used":        map[string]interface{}{"type": "integer"},
						"limit":       map[string]interface{}{"type": "integer"},
						"remaining":   map[string]interface{}{"type": "integer"},
						"usedPercent": map[string]interface{}{"type": "number"},
						"exhausted":   map[string]interface{}{"type": "boolean"},
						"resetsAt":    map[string]interface{}{"type": "string"},
						"resetInSec":  map[string]interface{}{"type": "integer"},
					},
				},
				"NeuralDeepAuthStatus": map[string]interface{}{
					"type": "object",
					"properties": map[string]interface{}{
						"connected": map[string]string{"type": "boolean"},
						"masked": map[string]interface{}{
							"type":        "string",
							"description": "Display mask of the stored key (`sk-ab…1234`); never the key itself.",
						},
						"key_name": map[string]string{"type": "string"},
						"source": map[string]interface{}{
							"type":        "string",
							"enum":        []string{"oauth", "api_key", "api_key_command", "env", "none"},
							"description": "Credential requests actually use. An explicit api_key / command / env var wins over a stored hub login.",
						},
						"hub": map[string]interface{}{
							"type":        "string",
							"format":      "uri",
							"description": "Hub that issued the stored login, as recorded in the credential file. Omitted when there is no stored login.",
						},
						"endpoint_hub": map[string]interface{}{
							"type":        "string",
							"format":      "uri",
							"description": "Hub a sign-in for the queried endpoint (`api_base`, default: the saved row's) would use. Differs from `hub` when the stored login belongs to the other deployment.",
						},
					},
					"required": []string{"connected", "source"},
				},
				"ModelList": map[string]interface{}{
					"type": "object",
					"properties": map[string]interface{}{
						"object": map[string]string{"type": "string", "example": "list"},
						"data": map[string]interface{}{
							"type":  "array",
							"items": map[string]interface{}{"$ref": "#/components/schemas/Model"},
						},
					},
				},
				"Model": map[string]interface{}{
					"type":        "object",
					"description": "One row of GET /v1/models and the answer of GET /v1/models/{id}: OpenAI's Model object plus what a client needs to size a request on the row.",
					"properties": map[string]interface{}{
						"id":       map[string]string{"type": "string"},
						"object":   map[string]string{"type": "string", "example": "model"},
						"created":  map[string]string{"type": "integer", "format": "int64"},
						"owned_by": map[string]string{"type": "string", "example": "coddy"},
						"profile":  map[string]string{"type": "boolean", "description": "True on a built-in or extension session mode, never on a provider backend row."},
						"max_context_tokens": map[string]string{
							"type":        "integer",
							"description": "Context window a session on this model measures its context usage and its automatic compaction threshold against: `models[].max_context_tokens`, else the window the provider's model listing reports, else 128000. The `agent`, `plan` and `ask` rows carry the window of the model an unconfigured session resolves to.",
						},
						"context_length": map[string]string{
							"type":        "integer",
							"description": "The same window as `max_context_tokens`, under the name OpenAI-compatible clients read (OpenRouter's spelling).",
						},
						"max_output_tokens": map[string]string{
							"type":        "integer",
							"description": "The bound on completion tokens a request on this row runs under: `models[].max_tokens`, which supplies the cap when the request names none and clamps `max_tokens`/`max_completion_tokens`/`max_output_tokens` that asks for more. On a profile row, the bound of the model an unconfigured session resolves to; a request on a profile takes no output cap of its own. Omitted for a row without a configured bound, on a model behind a `type: codex` provider whose backend takes no output cap, and on a model served by an `acp` agent, where no direct request can run under it.",
						},
						"multimodal": map[string]string{"type": "boolean"},
						"image_generation": map[string]string{
							"type":        "boolean",
							"description": "Present and true for a model with `models[].image_generation` enabled on an `openai` or `codex` provider. Account access is not checked.",
						},
						"supported_parameters": map[string]interface{}{
							"type":  "array",
							"items": map[string]string{"type": "string"},
							"description": "The request parameter names the two endpoints accept on this row, in both dialects (OpenRouter's supported_parameters convention): what a client may send instead of learning it from a **400**. The structural fields every request carries (`model`, `messages`, `input`, `stream`) are left out, and `store` is unlisted because only `store: false` passes. " +
								"A profile row (`agent`, `plan`, `ask`) takes `attachments`, `inline_files`, `metadata` and `stream_options`; a direct row takes `metadata`, `stream_options` and the generation parameters its provider type accepts - `max_tokens` and `max_completion_tokens` (chat dialect), `max_output_tokens` (Responses), `temperature`, `instructions`, `tools`, `tool_choice`, `top_p` (only behind a `type: openai` provider), `inline_files` (only on a multimodal row) and `reasoning_effort` plus `reasoning` (only when the row lists `reasoning_levels`) - minus temperature on `type: codex` models (their output caps are accepted but not enforced and are reported by `X-Coddy-Ignored-Params`), and everything on a model served by an `acp` agent, which refuses a direct completion wholesale.",
						},
						"reasoning_levels": map[string]interface{}{
							"type":        "array",
							"items":       map[string]string{"type": "string"},
							"description": "Reasoning levels offered for this model, in picker order. Codex uses the account catalog unless the configuration overrides it and maps `minimal` to `none`. Omitted for non-reasoning models.",
						},
						"reasoning_default": map[string]string{
							"type":        "string",
							"description": "Reasoning level pre-selected for new chats with this model. Codex can supply a catalog default. Omitted when no default applies.",
						},
						"toolset": map[string]string{
							"type":        "string",
							"description": "The `toolsets[]` preset this model names (`models[].toolset`): the tools a session on it is offered until it picks another. Omitted when the model names none.",
						},
						"default": map[string]string{
							"type":        "boolean",
							"description": "True on the one backend row a session that selects no model runs on: configured `agent.model`, or the first chat-capable `models[]` row when `agent.model` names an unavailable model. Omitted elsewhere, and on every row while `agent.model` is empty. The embedded UI keeps its own pick; the remote console shows this model.",
						},
						"limits": map[string]interface{}{
							"type":        "object",
							"description": "What a request on this row may carry, so a client sizes one before it sends it instead of being refused with **400**. The two tool bounds are the server's configured `httpserver.max_client_tools` and `httpserver.max_client_tool_schema_bytes`; the picture bounds are built in.",
							"properties": map[string]interface{}{
								"client_tools": map[string]string{
									"type":        "boolean",
									"description": "Whether this row takes the client's own `tools` at all. False on `agent`, `plan` and `ask`, which run coddy's tools and reject the client's; the two tool bounds are then left out rather than advertised as bounds that never apply.",
								},
								"tools": map[string]string{
									"type":        "integer",
									"description": "Most tools one request may offer. Refused with **400** and `error.code` `too_many_tools` past it. Present only when `client_tools` is true.",
								},
								"tool_schema_bytes": map[string]string{
									"type":        "integer",
									"description": "Largest `parameters` schema of one tool, in bytes. Refused with **400** and `error.code` `tool_parameters_too_large` past it. Present only when `client_tools` is true.",
								},
								"images_per_message": map[string]string{
									"type":        "integer",
									"description": "Most `image_url` parts one message may carry. `0` on a direct row whose model is not configured `multimodal`: a picture in the last message is refused with **400**, and pictures of the replayed history are dropped.",
								},
								"image_bytes": map[string]string{
									"type":        "integer",
									"description": "Longest `image_url` string, in bytes; a data URL carries the picture itself.",
								},
							},
							"required": []string{"client_tools", "images_per_message", "image_bytes"},
						},
					},
				},
				"OpenAIMessage": map[string]interface{}{
					"type":        "object",
					"description": "Unsupported message and nested content or tool call fields, including name and image_url.detail, are rejected with 400; error.param identifies the field path.",
					"properties": map[string]interface{}{
						"role": map[string]interface{}{
							"type":        "string",
							"enum":        []interface{}{"system", "developer", "user", "assistant", "tool"},
							"description": "developer is treated as system.",
						},
						"content": map[string]interface{}{
							"description": "A string, null, or an array of OpenAI content parts: `text` parts are joined, `image_url` parts (`{url}` object or a bare string, data URL or https) reach a multimodal direct model as images and are accepted on user messages only, refused with 400 on any other role, as is any other part type. For a direct model without `multimodal`, a picture in the last message is refused with 400 (error.param `messages[i].content`); pictures in the replayed history are dropped.",
							"oneOf": []interface{}{
								map[string]string{"type": "string"},
								map[string]interface{}{"type": "array", "items": map[string]interface{}{"type": "object", "additionalProperties": true}},
								map[string]string{"type": "null"},
							},
						},
						"tool_calls": map[string]interface{}{
							"type":        "array",
							"description": "On an assistant message: the calls it made, replayed by a client that runs the tools itself (`id`, `type: function`, `function.name`, `function.arguments`).",
							"items":       map[string]interface{}{"type": "object", "additionalProperties": true},
						},
						"reasoning_content": map[string]interface{}{
							"type":        "string",
							"nullable":    true,
							"description": "OpenAI-compatible alias of `reasoning` (Coddy transcript extension): the model's reasoning text alongside an assistant reply. Accepted as a string or null; empty or null carries none. The two spellings are interchangeable, and when both are present they must agree: two different nonempty values are **400** naming the field. On an assistant message the text is replayed to a direct model upstream as OpenAI `reasoning_content` (for a plain reply and for one carrying `tool_calls`); on any other role it is validated but ignored.",
						},
						"reasoning": map[string]interface{}{
							"type":        "string",
							"nullable":    true,
							"description": "Coddy transcript extension: the model's reasoning text alongside an assistant reply, the spelling `reasoning_content` is an alias of. Accepted as a string or null; empty or null carries none, and when both are present they must agree (two different nonempty values are **400**). On an assistant message the text is replayed to a direct model upstream as OpenAI `reasoning_content`; on any other role it is validated but ignored.",
						},
						"reasoning_duration_ms": map[string]interface{}{
							"type":        "integer",
							"format":      "int64",
							"description": "Wall-clock thinking span (ms). Coddy persists this for UI restores.",
						},
						"reasoning_tokens": map[string]interface{}{
							"type":        "integer",
							"description": "Coddy transcript extension: the tokens the reasoning of this assistant step cost, as the provider reported them (`usage.completion_tokens_details.reasoning_tokens` on an OpenAI-compatible server, `output_tokens_details.reasoning_tokens` on the Codex backend). Present on a step whose reasoning text the provider kept to itself too; omitted when the provider reported none.",
						},
						"model": map[string]interface{}{
							"type":        "string",
							"description": "YAML `models[].model` selector persisted on assistant replies (Coddy extension).",
						},
						"files": map[string]interface{}{
							"type":        "array",
							"readOnly":    true,
							"description": "Coddy transcript extension: the files uploaded with a user row, and on a tool row the pictures its call returned (read on an image file, an MCP tool's image blocks), which the bundled UI previews on the call's row.",
							"items":       map[string]interface{}{"$ref": "#/components/schemas/CoddyMessageFile"},
						},
						"images": map[string]interface{}{
							"type": "array", "readOnly": true,
							"description": "Assistant-owned generated image assets. The descriptor matches the assistant_images SSE event; no provider URL or inline base64 is returned.",
							"items":       map[string]interface{}{"$ref": "#/components/schemas/CoddyMessageFile"},
						},
						"tool_call_id": map[string]string{"type": "string"},
						"tool_cancelled": map[string]interface{}{
							"type": "boolean", "readOnly": true,
							"description": "Present and true on a cancelled clock.sleep tool result; absent on legacy and other results. Used for transcript replay, not provider input.",
						},
						"agent_update": map[string]interface{}{
							"type": "string", "readOnly": true,
							"description": "Text delivered to the user by an asynchronous tool, shown after this tool row on replay.",
						},
						"name": map[string]string{"type": "string"},
						"file_observation_paths": map[string]interface{}{
							"type":        "array",
							"readOnly":    true,
							"description": "Coddy transcript extension on a read or grep tool row: lexical and resolved paths observed at execution, used to decide whether a later filesystem mutation makes the result stale. Empty means no path was observed; omitted means a legacy row without execution evidence. These paths are not sent as prompt content.",
							"items":       map[string]string{"type": "string"},
						},
						"file_mutation_paths": map[string]interface{}{
							"type":        "array",
							"readOnly":    true,
							"description": "Coddy transcript extension on a built-in filesystem tool row: lexical and resolved paths changed by the call, used to invalidate matching earlier observations. Empty records execution evidence with no observed mutation; omitted means no evidence, including on legacy rows. These paths are not sent as prompt content.",
							"items":       map[string]string{"type": "string"},
						},
						"interrupted_turn": map[string]interface{}{
							"type": "boolean", "readOnly": true,
							"description": "A user-role row that records a cancellation. Display a stop notice in place of its instruction to the model.",
						},
						"compaction_summary": map[string]interface{}{
							"type":        "boolean",
							"description": "Coddy transcript extension: this row is a generated summary of earlier history (context compaction). The LLM reads the active chain of summary rows and the messages after its last row; covered messages stay in the transcript. A legacy summary with neither compaction_block nor compaction_keep_first resets the chain.",
						},
						"compaction_block": map[string]interface{}{
							"type":        "boolean",
							"description": "Coddy transcript extension: set with compaction_summary on new summary blocks and merges. A block without compaction_parents covers conversation since the previous summary; a merge replaces active summaries as described by compaction_parents.",
						},
						"compaction_keep_first": map[string]interface{}{
							"type":        "boolean",
							"description": "Legacy merge marker: replaces earlier active summary rows while retaining the first active summary. New merges use compaction_block and compaction_parents instead.",
						},
						"compaction_parents": map[string]interface{}{
							"type": "integer", "minimum": 2,
							"description": "Number of immediately preceding active summaries replaced by this merge, inserted after its last child in the raw transcript. Merges may be disjoint or nested; the first active summary and newest unmerged summary are retained.",
						},
						"compaction_depth": map[string]interface{}{
							"type": "integer", "minimum": 1,
							"description": "Merge depth, one greater than the maximum depth of its children. Ordinary blocks have depth zero and omit this field.",
						},
						"truncated": map[string]interface{}{
							"type":        "boolean",
							"description": "Coddy transcript extension: this assistant row's text stops partway because the model's output limit cut it off (or a provider failure cut off a part of an answer the model was continuing), and the assistant row after it, when there is one, goes on from its last character. Draw the two as one text, joined with nothing between; `content` is stored as streamed, whitespace at the join included.",
						},
						"background_wake": map[string]interface{}{
							"type":                 "object",
							"readOnly":             true,
							"description":          "Coddy transcript extension on a user row nobody typed: background tasks the model started ended with their wake on (notify_on_finish, on by default) and the server woke the agent. `tasks` lists each with `id`, `kind`, `label`, `agent`, `status`, `exit_code`, `duration_ms` and `error`. The row's content is the instruction the model read.",
							"additionalProperties": true,
						},
						"agent_tools": map[string]interface{}{
							"type":        "array",
							"readOnly":    true,
							"description": "Coddy transcript extension on an assistant row a model of type acp wrote: the tool calls the agent behind it ran on its own side while it wrote the answer, in the order it announced them. They are drawn as tool rows and are never tool calls of Coddy's: nothing runs them and no model is sent them. `output` holds the first lines of a call's output and `output_lines` how many it had when there were more; the whole output is GET /coddy/sessions/{id}/tool-calls/{toolCallId} with the row's `id`.",
							"items":       map[string]interface{}{"$ref": "#/components/schemas/CoddyAgentToolCall"},
						},
					},
					"required": []string{"role"},
				},
				"CoddyAgentToolCall": map[string]interface{}{
					"type": "object",
					"properties": map[string]interface{}{
						"id":           map[string]interface{}{"type": "string", "description": "The id of the call's tool row: `acp_` and the agent's own id."},
						"title":        map[string]interface{}{"type": "string", "description": "The call named by what it works on (`read notes.txt`)."},
						"tool_name":    map[string]interface{}{"type": "string", "description": "The programmatic name of the tool the agent invoked, when it reported one (ACP's `toolCall.name`); absent otherwise."},
						"kind":         map[string]interface{}{"type": "string", "description": "The agent's tool kind (ACP: read, edit, delete, move, search, execute, think, fetch, other)."},
						"status":       map[string]interface{}{"type": "string", "enum": []string{"completed", "failed", "cancelled"}},
						"input":        map[string]interface{}{"type": "string", "description": "What the call was given, as the agent reported it (JSON)."},
						"output":       map[string]interface{}{"type": "string", "description": "The first lines of what the call produced."},
						"output_lines": map[string]interface{}{"type": "integer", "description": "How many lines the output had when `output` holds only its first ones."},
					},
					"required": []string{"id", "title", "status"},
				},
				"CoddyMessageFile": map[string]interface{}{
					"type": "object",
					"properties": map[string]interface{}{
						"name":      map[string]string{"type": "string"},
						"mime_type": map[string]string{"type": "string"},
						"asset":     map[string]string{"type": "string", "description": "Session-owned asset basename for generated assistant images."},
						"preview_url": map[string]interface{}{
							"type":        "string",
							"description": "Session-scoped URL for a bounded PNG preview; present only when the backend persisted a decodable image thumbnail.",
						},
						"url": map[string]interface{}{
							"type":        "string",
							"description": "Session-scoped URL of the original bytes (GET /coddy/sessions/{id}/assets/{name}); present while the asset is still in the session's bundle.",
						},
					},
					"required": []string{"name", "mime_type"},
				},
				"ChatCompletionRequest": map[string]interface{}{
					"type": "object",
					"properties": map[string]interface{}{
						"model": map[string]interface{}{
							"type":        "string",
							"description": "Any `id` from `GET /v1/models` (agent, plan, ask, or `models[].model`).",
						},
						"messages": map[string]interface{}{
							"type":  "array",
							"items": map[string]interface{}{"$ref": "#/components/schemas/OpenAIMessage"},
						},
						"stream": map[string]string{"type": "boolean"},
						"stream_options": map[string]interface{}{
							"type":        "object",
							"nullable":    true,
							"description": "OpenAI stream options. `include_usage: true` appends a chunk with an empty `choices` array and the turn's `usage` (`prompt_tokens`, `completion_tokens`, `total_tokens`, summed over the model calls of the turn by the same rule as the JSON answer - a spawned subagent and a compaction are not counted - plus `prompt_tokens_details.cached_tokens` only when it reported cached input) after the choice finishes, only when provider counters are available. Streamed responses only.",
							"properties": map[string]interface{}{
								"include_usage": map[string]string{"type": "boolean"},
							},
						},
						"tools": map[string]interface{}{
							"type":        "array",
							"description": "The client's function tools in OpenAI shape (`type: function`, `function.name`, `function.description`, `function.parameters` JSON Schema). Offered as they are to a direct `models[].model`; rejected by agent, plan and ask, which run coddy's own tools. Any other tool type is refused with 400.",
							"items": map[string]interface{}{
								"type": "object",
								"properties": map[string]interface{}{
									"type": map[string]interface{}{"type": "string", "enum": []interface{}{"function"}},
									"function": map[string]interface{}{
										"type": "object",
										"properties": map[string]interface{}{
											"name":        map[string]string{"type": "string"},
											"description": map[string]string{"type": "string"},
											"parameters":  map[string]interface{}{"type": "object", "additionalProperties": true},
										},
										"required": []string{"name"},
									},
								},
							},
						},
						"tool_choice": map[string]interface{}{
							"description": "OpenAI tool_choice. `none` withholds the tools; `auto` leaves the choice to the model. Other values are rejected.",
							"type":        "string", "nullable": true, "enum": []interface{}{"auto", "none"},
						},
						"max_tokens": map[string]interface{}{
							"type":        "integer",
							"minimum":     1,
							"description": "Output cap of this request for a direct `models[].model` id, replacing the model's configured `max_tokens`; omitted, the configured value applies. **400** below 1 and on a `codex` model, whose backend takes no cap. The agent/plan/ask profiles reject it: their turn runs on the profile model's configured values.",
						},
						"max_completion_tokens": map[string]interface{}{
							"type":        "integer",
							"minimum":     1,
							"description": "OpenAI's newer name for `max_tokens`, with the same meaning. A request may carry both only when they agree, else **400**.",
						},
						"top_p": map[string]interface{}{"type": "number", "minimum": 0, "maximum": 1, "nullable": true, "description": "Nucleus sampling for a direct model on a supported provider; rejected for profiles."},
						"temperature": map[string]interface{}{
							"type":        "number",
							"format":      "float",
							"minimum":     0,
							"maximum":     2,
							"description": "Temperature of this request for a direct `models[].model` id, replacing the model's configured `temperature`, `0` included, and sent next to a reasoning level too; omitted, the configured value applies. **400** outside 0-2 (0-1 for an `anthropic` provider) and on a `codex` model, whose backend takes no temperature. The agent/plan/ask profiles reject it.",
						},
						"reasoning_effort": map[string]interface{}{
							"type":        "string",
							"description": "Reasoning level of this request for a direct `models[].model` id: one of the `reasoning_levels` `GET /v1/models` lists for that id, else **400**. Omitted, `null` or empty, the model's `reasoning_default` applies, and a model without one gets no reasoning level at all (a Claude model that thinks by default still thinks, at its own default effort), which is not the same request as the level `none` a `codex` model offers. The level the provider was asked for is echoed as `metadata.reasoning_effort`. Mapped to OpenAI `reasoning_effort`, Anthropic extended thinking (a `max_tokens` of this request that leaves no room above the thinking budget is **400**), Anthropic `output_config.effort` for the Claude models with adaptive thinking, or Codex `reasoning.effort`. Codex `ultra` selects the advertised multi-agent effort, then max, the last ordinary tier or medium. The agent/plan/ask profiles reject this field and take `metadata.reasoning` instead.",
						},
						"metadata": map[string]interface{}{
							"type":                 "object",
							"description":          "Optional. Boolean `image_generation: true` explicitly enables the native Responses image tool for this chat turn: a model must opt in with **`models[].image_generation`**, and only openai API-key and codex providers are allowed - a model without the flag, unsupported providers and direct models are refused. Optional. For agent/plan/ask only, `model` key selects `models[].model`; `runPlanSlug` runs the named design plan (switches the session to agent) and is answered with **409** when `model` is `ask`. `surface: \"webui\"` (what the bundled web UI sends with every turn) adds a system prompt block for that turn telling the model the web UI draws `mermaid` and `svg` fences as pictures and typesets LaTeX; other values add no formatting block. On profile turns, `surface: \"console\"` asks the server to suggest a title and tags in the background on the first prompt of a new session. `lang` (the web UI sends its locale, e.g. `\"ru\"`) is the language of the turn: Coddy's documentation that the turn's `@coddy:` mentions attach and the agent's documentation tools read is in it. For direct completion `model` values, `model` and `reasoning` keys are rejected; use the top-level `reasoning_effort` for reasoning.",
							"additionalProperties": true,
						},
					},
					"required": []string{"model", "messages"},
				},
				"ChatCompletionResponse": map[string]interface{}{
					"type": "object",
					"properties": map[string]interface{}{
						"id":      map[string]string{"type": "string"},
						"object":  map[string]string{"type": "string", "example": "chat.completion"},
						"created": map[string]string{"type": "integer", "format": "int64"},
						"model":   map[string]string{"type": "string"},
						"usage": map[string]interface{}{
							"type":        "object",
							"description": "Provider-reported counters for this request; omitted when the provider returned no counts.",
							"properties": map[string]interface{}{
								"prompt_tokens":     map[string]string{"type": "integer"},
								"completion_tokens": map[string]string{"type": "integer"},
								"total_tokens":      map[string]string{"type": "integer"},
								"prompt_tokens_details": map[string]interface{}{
									"type":       "object",
									"properties": map[string]interface{}{"cached_tokens": map[string]string{"type": "integer"}},
								},
							},
							"required": []string{"prompt_tokens", "completion_tokens", "total_tokens"},
						},
						"metadata": map[string]interface{}{
							"type":                 "object",
							"description":          "Effective YAML model selector under `model`, optional `api_model`, and for a direct completion that reasoned, the level the provider was asked for under `reasoning_effort`.",
							"additionalProperties": map[string]string{"type": "string"},
						},
						"choices": map[string]interface{}{
							"type": "array",
							"items": map[string]interface{}{
								"type": "object",
								"properties": map[string]interface{}{
									"index": map[string]string{"type": "integer"},
									"message": map[string]interface{}{
										"type": "object",
										"properties": map[string]interface{}{
											"role": map[string]string{"type": "string"},
											"content": map[string]interface{}{
												"description": "The answer text; null when the answer is made of tool calls, as OpenAI renders it.",
												"oneOf":       []interface{}{map[string]string{"type": "string"}, map[string]string{"type": "null"}},
											},
											"tool_calls": map[string]interface{}{
												"type":        "array",
												"description": "Present when a direct model called one of the client's tools: `id`, `type: function`, `function.name`, `function.arguments`.",
												"items":       map[string]interface{}{"type": "object", "additionalProperties": true},
											},
											"reasoning_content": map[string]interface{}{
												"type":        "string",
												"description": "The model's reasoning text for this answer, present only when a direct model reasoned. Send it back unchanged on the assistant message of a later request and it is replayed upstream as OpenAI `reasoning_content`, so the provider keeps its chain of thought.",
											},
										},
									},
									"finish_reason": map[string]interface{}{"type": "string", "enum": []interface{}{"stop", "length", "tool_calls", "content_filter"}},
								},
							},
						},
					},
				},
				"ResponsesCreateRequest": map[string]interface{}{
					"type": "object",
					"properties": map[string]interface{}{
						"model": map[string]interface{}{
							"type":        "string",
							"description": "Any `id` from `GET /v1/models`.",
						},
						"input": map[string]string{"type": "string"},
						"stream": map[string]interface{}{
							"type":        "boolean",
							"description": "Emit **text/event-stream** when true.",
						},
						"metadata": map[string]interface{}{
							"type":                 "object",
							"description":          "Optional. Boolean `image_generation: true` explicitly enables the native Responses image tool for this chat turn: a model must opt in with **`models[].image_generation`**, and only openai API-key and codex providers are allowed - a model without the flag, unsupported providers and direct models are refused. Optional. For agent/plan/ask only, `model` key selects `models[].model`; `runPlanSlug` runs the named design plan (switches the session to agent) and is answered with **409** when `model` is `ask`. `surface: \"webui\"` (what the bundled web UI sends with every turn) adds a system prompt block for that turn telling the model the web UI draws `mermaid` and `svg` fences as pictures and typesets LaTeX; other values add no formatting block. On profile turns, `surface: \"console\"` asks the server to suggest a title and tags in the background on the first prompt of a new session. `lang` (the web UI sends its locale, e.g. `\"ru\"`) is the language of the turn: Coddy's documentation that the turn's `@coddy:` mentions attach and the agent's documentation tools read is in it. `browser` (`{browser_id, tab_id, url, title}`, what the web UI in the side panel of Coddy for Browser sends) names the tab the turn is written from: the session's browser tool selects that browser and acts on that tab when a call names none, and the turn's system prompt says so, with the page's address and title as JSON data.",
							"additionalProperties": true,
						},
						"attachments": map[string]interface{}{
							"type":        "array",
							"description": "Allowed only when **model** is **`agent`**, **`plan`**, or **`ask`**. Hydrated text file bodies from session **cwd** **path** fields, converted to UTF-8 when the file uses another detected encoding.",
							"items":       map[string]interface{}{"$ref": "#/components/schemas/ResponsesPromptAttachment"},
						},
						"inline_files": map[string]interface{}{
							"type":        "array",
							"description": "Supported for all modes when the effective YAML model has **`multimodal: true`**. A non-empty list sent for a non-multimodal model is refused with **400** and **error.param** **inline_files** before the provider or session assets are touched. Each accepted file is saved to `~/.coddy/sessions/<id>/assets/`; decodable images also get a bounded PNG thumbnail for transcript history. For **`agent`** / **`plan`** / **`ask`**, the model receives a `<coddy_session_assets>` annotation with the on-disk paths. For direct YAML model, each entry also becomes an image content part sent inline to the provider.",
							"items":       map[string]interface{}{"$ref": "#/components/schemas/ResponsesInlineFile"},
						},
					},
					"required": []string{"model", "input"},
				},
				"ResponsesPromptAttachment": map[string]interface{}{
					"type": "object",
					"properties": map[string]interface{}{
						"path": map[string]string{
							"type":        "string",
							"description": "Relative path within session **cwd** (no traversal). Folder paths (**trailing slash**) are rejected.",
						},
						"source": map[string]interface{}{
							"type": "object",
							"description": "How the attachment body is sourced. **`literal`** supplies it directly; **`start`**/**`end`** are byte offsets into the decoded file; " +
								"**`startLine`**/**`endLine`** are a 1-based inclusive line range, which is what a ranged mention (**`@path:21-31`**) sends. " +
								"A literal wins over byte offsets, which win over the line range; only a body that really is the line slice is labelled, so the model sees **`lines=\"21-31\"`** for a sliced file and no label for a literal or byte-offset body. " +
								"A range the file cannot honour (zero, inverted, or starting past the last line) is answered with **400**; an end past the last line clamps.",
							"properties": map[string]interface{}{
								"literal":   map[string]string{"type": "string"},
								"start":     map[string]string{"type": "integer"},
								"end":       map[string]string{"type": "integer"},
								"startLine": map[string]interface{}{"type": "integer", "minimum": 1},
								"endLine":   map[string]interface{}{"type": "integer", "minimum": 1},
							},
						},
						"kind": map[string]interface{}{
							"type": "string",
							"enum": []string{"stdin"},
							"description": "What a **`source.literal`** body is when it is not a file's text. **`stdin`** is what was piped into a one-shot run under a typed prompt " +
								"(**`git diff | coddy -p \"review\" --remote ...`**): the model reads it as **`<coddy_attachment path=\"stdin\" kind=\"stdin\">`**, nothing in it is resolved as a mention or run as a command, " +
								"and a transcript shows **`[stdin]`** in its place. Any other value, or **`stdin`** without **`source.literal`**, is answered with **400**.",
						},
					},
					"required": []string{"path"},
				},
				"ResponsesInlineFile": map[string]interface{}{
					"type": "object",
					"properties": map[string]interface{}{
						"name": map[string]string{
							"type":        "string",
							"description": "Original file name (e.g. `photo.png`). Informational only.",
						},
						"data_url": map[string]string{
							"type":        "string",
							"description": "Data URI: `data:<mime>;base64,<bytes>` or an HTTPS image URL.",
						},
					},
					"required": []string{"data_url"},
				},
				"ResponsesCreateResponse": map[string]interface{}{
					"type": "object",
					"properties": map[string]interface{}{
						"id":     map[string]string{"type": "string"},
						"object": map[string]string{"type": "string", "example": "response"},
						"status": map[string]string{"type": "string", "example": "completed"},
						"model":  map[string]string{"type": "string"},
						"metadata": map[string]interface{}{
							"type":                 "object",
							"additionalProperties": map[string]string{"type": "string"},
						},
						"output": map[string]interface{}{
							"type": "array",
							"items": map[string]interface{}{
								"type": "object",
								"properties": map[string]interface{}{
									"type": map[string]string{"type": "string", "example": "text"},
									"text": map[string]string{"type": "string"},
								},
							},
						},
					},
				},
				"ResponsesGetResponse": map[string]interface{}{
					"type": "object",
					"properties": map[string]interface{}{
						"id":     map[string]string{"type": "string"},
						"object": map[string]string{"type": "string", "example": "response"},
						"status": map[string]string{"type": "string", "example": "completed"},
					},
				},
				"CoddySlashCommandRow": map[string]interface{}{
					"type": "object",
					"properties": map[string]interface{}{
						"name":        map[string]string{"type": "string", "description": "Slash command id (text after `/`)."},
						"description": map[string]string{"type": "string", "description": "Short summary for pickers."},
					},
					"required": []string{"name", "description"},
				},
				"CoddySlashCommandsPage": map[string]interface{}{
					"type": "object",
					"properties": map[string]interface{}{
						"object": map[string]string{"type": "string", "example": "coddy.slash_commands_page"},
						"items": map[string]interface{}{
							"type":  "array",
							"items": map[string]interface{}{"$ref": "#/components/schemas/CoddySlashCommandRow"},
						},
						"total":     map[string]string{"type": "integer", "description": "Row count after prefix filter."},
						"has_more":  map[string]string{"type": "boolean"},
						"page":      map[string]string{"type": "integer"},
						"page_size": map[string]string{"type": "integer"},
					},
					"required": []string{"object", "items", "total", "has_more", "page", "page_size"},
				},
				"CoddyWorkspaceFileRow": map[string]interface{}{
					"type": "object",
					"properties": map[string]interface{}{
						"name": map[string]string{"type": "string"},
						"path_rel": map[string]string{
							"type":        "string",
							"description": "POSIX-style relative segment from cwd. Directory rows end with **/** when **dirs=true**.",
						},
						"kind": map[string]interface{}{
							"type": "string",
							"enum": []interface{}{"file", "dir"},
						},
					},
					"required": []string{"name", "path_rel", "kind"},
				},
				"CoddyWorkspaceFilesPage": map[string]interface{}{
					"type": "object",
					"properties": map[string]interface{}{
						"object": map[string]string{"type": "string", "example": "coddy.workspace_files_page"},
						"items": map[string]interface{}{
							"type":  "array",
							"items": map[string]interface{}{"$ref": "#/components/schemas/CoddyWorkspaceFileRow"},
						},
						"total":     map[string]string{"type": "integer"},
						"has_more":  map[string]string{"type": "boolean"},
						"page":      map[string]string{"type": "integer"},
						"page_size": map[string]string{"type": "integer"},
					},
					"required": []string{"object", "items", "total", "has_more", "page", "page_size"},
				},
				"CoddyDocsPageRef": map[string]interface{}{
					"type": "object",
					"properties": map[string]interface{}{
						"slug":    map[string]string{"type": "string", "example": "features/mentions"},
						"title":   map[string]string{"type": "string"},
						"summary": map[string]string{"type": "string"},
					},
					"required": []string{"slug", "title"},
				},
				"CoddyDocs": map[string]interface{}{
					"type": "object",
					"properties": map[string]interface{}{
						"object":  map[string]string{"type": "string", "example": "coddy.docs"},
						"version": map[string]string{"type": "string", "description": "The version of the binary, which is the version of its documentation."},
						"lang":    map[string]string{"type": "string", "description": "The language of the contents, en or ru.", "example": "ru"},
						"groups": map[string]interface{}{
							"type": "array",
							"items": map[string]interface{}{
								"type": "object",
								"properties": map[string]interface{}{
									"id":      map[string]string{"type": "string"},
									"title":   map[string]string{"type": "string"},
									"summary": map[string]string{"type": "string"},
									"pages": map[string]interface{}{
										"type":  "array",
										"items": map[string]interface{}{"$ref": "#/components/schemas/CoddyDocsPageRef"},
									},
								},
								"required": []string{"id", "title", "summary", "pages"},
							},
						},
					},
					"required": []string{"object", "version", "lang", "groups"},
				},
				"CoddyDocsPage": map[string]interface{}{
					"type": "object",
					"properties": map[string]interface{}{
						"object":  map[string]string{"type": "string", "example": "coddy.docs_page"},
						"version": map[string]string{"type": "string"},
						"lang":    map[string]string{"type": "string", "description": "The language of the page's text: the one asked for, or en for a page its translation lacks."},
						"slug":    map[string]string{"type": "string"},
						"title":   map[string]string{"type": "string"},
						"summary": map[string]string{"type": "string"},
						"group": map[string]interface{}{
							"type": "object",
							"properties": map[string]interface{}{
								"id":    map[string]string{"type": "string"},
								"title": map[string]string{"type": "string"},
							},
						},
						"anchor":   map[string]string{"type": "string", "description": "The section the reference named, empty for the page."},
						"markdown": map[string]string{"type": "string"},
						"headings": map[string]interface{}{
							"type": "array",
							"items": map[string]interface{}{
								"type": "object",
								"properties": map[string]interface{}{
									"level":  map[string]string{"type": "integer"},
									"text":   map[string]string{"type": "string", "description": "The heading without its inline markup."},
									"anchor": map[string]string{"type": "string", "description": "The fragment GitHub generates for the English heading at this position: the section's address in every language."},
								},
								"required": []string{"level", "text", "anchor"},
							},
						},
						"prev": map[string]interface{}{"$ref": "#/components/schemas/CoddyDocsPageRef", "nullable": true},
						"next": map[string]interface{}{"$ref": "#/components/schemas/CoddyDocsPageRef", "nullable": true},
						"url":  map[string]string{"type": "string", "description": "The public address of the page in its language, https://coddy.dev/docs/<slug> or https://coddy.dev/ru/docs/<slug>."},
					},
					"required": []string{"object", "version", "lang", "slug", "title", "markdown", "headings", "url"},
				},
				"CoddyDocsSearch": map[string]interface{}{
					"type": "object",
					"properties": map[string]interface{}{
						"object":  map[string]string{"type": "string", "example": "coddy.docs_search"},
						"version": map[string]string{"type": "string"},
						"lang":    map[string]string{"type": "string", "description": "The language searched, en or ru."},
						"query":   map[string]string{"type": "string"},
						"hits": map[string]interface{}{
							"type": "array",
							"items": map[string]interface{}{
								"type": "object",
								"properties": map[string]interface{}{
									"slug":    map[string]string{"type": "string"},
									"title":   map[string]string{"type": "string"},
									"group":   map[string]string{"type": "string"},
									"anchor":  map[string]string{"type": "string"},
									"heading": map[string]string{"type": "string"},
									"snippet": map[string]interface{}{
										"type": "array",
										"items": map[string]interface{}{
											"type": "object",
											"properties": map[string]interface{}{
												"text": map[string]string{"type": "string"},
												"hit":  map[string]string{"type": "boolean"},
											},
											"required": []string{"text"},
										},
									},
								},
								"required": []string{"slug", "title", "group", "snippet"},
							},
						},
					},
					"required": []string{"object", "version", "lang", "query", "hits"},
				},
				"CoddyMentionCandidate": map[string]interface{}{
					"type": "object",
					"properties": map[string]interface{}{
						"kind": map[string]interface{}{
							"type": "string",
							"enum": []interface{}{"file", "directory", "session", "rule", "agent", "plan", "doc", "scheme"},
						},
						"insert": map[string]interface{}{
							"type":        "string",
							"description": "Text that replaces **`@`** plus the query in the draft, **`@`** included; add a space after it unless **`continue`** is set.",
						},
						"label":  map[string]string{"type": "string"},
						"detail": map[string]string{"type": "string"},
						"continue": map[string]interface{}{
							"type":        "boolean",
							"description": "Choosing the row keeps the picker open: a folder to look into, or a scheme hint.",
						},
					},
					"required": []string{"kind", "insert", "label"},
				},
				"CoddyMentions": map[string]interface{}{
					"type": "object",
					"properties": map[string]interface{}{
						"object": map[string]string{"type": "string", "example": "coddy.mentions"},
						"items": map[string]interface{}{
							"type":  "array",
							"items": map[string]interface{}{"$ref": "#/components/schemas/CoddyMentionCandidate"},
						},
						"total":           map[string]string{"type": "integer"},
						"indexing":        map[string]string{"type": "boolean"},
						"index_truncated": map[string]string{"type": "boolean"},
					},
					"required": []string{"object", "items", "total", "indexing", "index_truncated"},
				},
				"CoddyMentionCheck": map[string]interface{}{
					"type": "object",
					"properties": map[string]interface{}{
						"object": map[string]string{"type": "string", "example": "coddy.mention_check"},
						"mentions": map[string]interface{}{
							"type": "array",
							"items": map[string]interface{}{
								"type": "object",
								"properties": map[string]interface{}{
									"token": map[string]string{"type": "string", "description": "The whole token, \"@\" included."},
									"typed": map[string]string{"type": "string", "description": "The part of the token that resolves; absent when it names nothing."},
									"kind": map[string]interface{}{
										"type":        "string",
										"enum":        []interface{}{"file", "directory", "session", "rule", "agent", "plan", "doc", "url"},
										"description": "What **`typed`** names; absent when the token names nothing.",
									},
								},
								"required": []string{"token"},
							},
						},
					},
					"required": []string{"object", "mentions"},
				},
				"CoddyWorkspaceFile": map[string]interface{}{
					"type": "object",
					"properties": map[string]interface{}{
						"object":    map[string]string{"type": "string", "example": "coddy.workspace_file"},
						"path_rel":  map[string]string{"type": "string"},
						"mime_type": map[string]string{"type": "string", "example": "text/plain; charset=utf-8"},
						"lines": map[string]interface{}{
							"type":        "array",
							"items":       map[string]string{"type": "string"},
							"description": "Display lines without their terminators.",
						},
						"total_lines": map[string]string{"type": "integer"},
						"truncated":   map[string]string{"type": "boolean"},
					},
					"required": []string{"object", "path_rel", "lines", "total_lines", "truncated"},
				},
				"CoddyWorkspaceGroup": workspaceGroupSchema(),
				"CoddyWorkspaceContext": map[string]interface{}{
					"type": "object",
					"properties": map[string]interface{}{
						"workspaceTab": map[string]string{"type": "string", "description": "Extension ID/tab ID."},
						"object":       map[string]string{"type": "string", "example": "coddy.workspace_context"},
						"group":        map[string]string{"$ref": "#/components/schemas/CoddyWorkspaceGroup"},
						"path":         map[string]string{"type": "string"},
						"name":         map[string]string{"type": "string"},
						"is_git_repo":  map[string]string{"type": "boolean"},
						"is_worktree":  map[string]string{"type": "boolean"},
						"shell": map[string]string{
							"type":        "string",
							"description": "Path of the interpreter run_command executes through on the server host.",
							"example":     "/usr/bin/bash",
						},
						"repo_root":   map[string]string{"type": "string"},
						"base_branch": map[string]string{"type": "string"},
						"branch":      map[string]string{"type": "string"},
						"branches": map[string]interface{}{
							"type":        "array",
							"items":       map[string]string{"type": "string"},
							"description": "Local branches.",
						},
						"remote_branches": map[string]interface{}{
							"type":        "array",
							"items":       map[string]string{"type": "string"},
							"description": "Branches that exist on a configured remote and not locally, named as a local branch would be (feature/x, not origin/feature/x), each once however many remotes have it, sorted, as the last fetch left them. Picking one in POST /coddy/sessions/{id}/workspace creates the local branch tracking the remote one (origin's when origin has it).",
							"example":     []string{"feature/search", "fix/typo"},
						},
						"fetch": map[string]interface{}{
							"type":        "object",
							"description": "Present on POST /coddy/workspace/fetch answers only: the outcome of the refresh of the remote branches.",
							"properties": map[string]interface{}{
								"status": map[string]interface{}{"type": "string", "enum": []string{"ok", "failed", "skipped"}},
								"remotes": map[string]interface{}{
									"type":        "array",
									"items":       map[string]string{"type": "string"},
									"description": "The remotes fetched (ok), or the ones it set out to fetch (failed): after a timeout some of them may not have been tried.",
								},
								"fetched_at": map[string]interface{}{"type": "string", "format": "date-time", "description": "When the refresh finished (ok only)."},
								"error":      map[string]string{"type": "string", "description": "Why the refresh failed, credentials in URLs masked (failed only)."},
								"reason":     map[string]string{"type": "string", "description": "Why nothing was fetched: `not a git repository`, or `no remotes to fetch` (skipped only)."},
							},
							"required": []string{"status"},
						},
						"worktrees": map[string]interface{}{
							"type": "array",
							"items": map[string]interface{}{
								"type": "object",
								"properties": map[string]interface{}{
									"path":   map[string]string{"type": "string"},
									"branch": map[string]string{"type": "string"},
									"main":   map[string]string{"type": "boolean"},
								},
							},
						},
						"id": map[string]interface{}{
							"type":        "string",
							"description": "Session id (present on POST /coddy/sessions/{id}/workspace responses).",
						},
					},
					"required": []string{"object", "path", "name", "is_git_repo", "is_worktree", "shell"},
				},
			},
		},
	}
	mergeOpenAPISchedulerDoc(&doc)
	mergeOpenAPIMemoryDoc(&doc)
	mergeWorkspaceViewerOpenAPI(doc)
	mergeCanvasOpenAPI(doc)
	mergeStatusOpenAPI(doc)
	mergeStatisticsOpenAPI(doc)
	mergeOpenCodeAuthOpenAPI(doc)
	mergeCursorAuthOpenAPI(doc)
	mergeWallpaperOpenAPI(doc)
	mergeResponsesOpenAPI(doc)
	mergeExtensionsOpenAPI(doc)
	mergeSessionArchiveOpenAPI(doc)
	mergeProjectArchiveOpenAPI(doc)
	mergeProjectCopyOpenAPI(doc)
	mergeSwarmEvalOpenAPI(doc)
	return doc
}

// coddyConfigErrorResponse documents the flat {"ok":false,"error":...} body that
// writeCoddyConfigErr emits for the /coddy/config routes, as opposed to the
// OpenAI-style nested ErrorEnvelope used by the /v1 surface.
func coddyConfigErrorResponse(description string) map[string]interface{} {
	return map[string]interface{}{
		"description": description,
		"content": map[string]interface{}{
			"application/json": map[string]interface{}{
				"schema": map[string]interface{}{
					"$ref": "#/components/schemas/CoddyConfigValidateResponse",
				},
			},
		},
	}
}

func openAIErrorResponseRef() map[string]interface{} {
	return map[string]interface{}{
		"description": "OpenAI error",
		"content": map[string]interface{}{
			"application/json": map[string]interface{}{
				"schema": map[string]interface{}{"$ref": "#/components/schemas/OpenAIErrorEnvelope"},
			},
		},
	}
}

// backgroundTaskResponse describes the shared task row returned by list, get and stop.
func backgroundTaskResponse(list bool) map[string]interface{} {
	agent := map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"name":             map[string]interface{}{"type": "string", "description": "Subagent definition or run kind behind the task."},
			"session_id":       map[string]interface{}{"type": "string", "description": "Child session the run is transcribed in. Omitted until known."},
			"system":           map[string]interface{}{"type": "boolean", "description": "True for a run the process starts on its own (memory), omitted otherwise."},
			"model":            map[string]interface{}{"type": "string", "description": "Effective model the run calls."},
			"reasoning":        map[string]interface{}{"type": "string", "description": "Reasoning level the run calls the model with, when the model has levels."},
			"input_tokens":     map[string]interface{}{"type": "integer", "description": "Input tokens the run's calls spent so far."},
			"output_tokens":    map[string]interface{}{"type": "integer", "description": "Output tokens the run's calls spent so far."},
			"usage_incomplete": map[string]interface{}{"type": "boolean", "description": "True when at least one completed model call did not report usage, so input_tokens and output_tokens are incomplete. Omitted when false."},
			"worktree":         map[string]interface{}{"type": "string", "description": "Worktree the run works in, when it left the main checkout."},
			"branch":           map[string]interface{}{"type": "string", "description": "Branch the run's worktree holds."},
		},
	}
	row := map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"id":               map[string]interface{}{"type": "string", "description": "Task id inside the session."},
			"session_id":       map[string]interface{}{"type": "string", "description": "Session the task belongs to."},
			"kind":             map[string]interface{}{"type": "string", "description": "command, agent, server or automation."},
			"label":            map[string]interface{}{"type": "string", "description": "Human-readable title shown on the task card."},
			"command":          map[string]interface{}{"type": "string", "description": "Shell command for a command task or JavaScript source for an automation task; omitted for agent and server tasks."},
			"cwd":              map[string]interface{}{"type": "string", "description": "Working directory the command runs in."},
			"tool_call_id":     map[string]interface{}{"type": "string", "description": "Id of the tool call that started the task, when it came from one."},
			"status":           map[string]interface{}{"type": "string", "description": "queued, running, succeeded, failed, timed_out, stopped or orphaned."},
			"exit_code":        map[string]interface{}{"type": "integer", "description": "Process exit code; omitted for automation tasks and while running."},
			"error":            map[string]interface{}{"type": "string", "description": "Failure reason; omitted on success."},
			"started_at":       map[string]interface{}{"type": "string", "format": "date-time"},
			"finished_at":      map[string]interface{}{"type": "string", "format": "date-time", "description": "Omitted while the task runs."},
			"expected_seconds": map[string]interface{}{"type": "integer", "description": "Caller estimate; omitted when none was given."},
			"timeout_seconds":  map[string]interface{}{"type": "integer", "description": "Hard limit of the task; 0 when the caller gave none."},
			"output_bytes":     map[string]interface{}{"type": "integer", "description": "Captured output size."},
			"output_truncated": map[string]interface{}{"type": "boolean", "description": "True when the in-memory window dropped earlier output."},
			"notify_on_finish": map[string]interface{}{"type": "boolean", "description": "True when the task's end wakes the agent; omitted when false."},
			"woke_agent":       map[string]interface{}{"type": "boolean", "description": "True when a finished task's end did wake the agent; omitted when false."},
			"agent":            agent,
			"url":              map[string]interface{}{"type": "string", "description": "Address of a preview server task; omitted for other kinds."},
			"pid":              map[string]interface{}{"type": "integer", "description": "Process id of a command task; omitted otherwise."},
			"last_output_at":   map[string]interface{}{"type": "string", "format": "date-time", "description": "Last time the task produced output; omitted when it never did."},
			"elapsed_seconds":  map[string]interface{}{"type": "integer", "description": "Seconds between started_at and finished_at (or now while running)."},
			"overdue":          map[string]interface{}{"type": "boolean", "description": "True while a running task outlived its expected_seconds."},
			"running":          map[string]interface{}{"type": "boolean", "description": "True while the task has not finished."},
			"pending_permission": map[string]interface{}{
				"type":        "object",
				"description": "Permission prompt of a detached subagent behind this task (sessionId, toolCall, options, parent_session_id, task_id, agent_name, asked_at); present only while one waits.",
			},
		},
	}
	properties := map[string]interface{}{
		"object":    map[string]interface{}{"type": "string", "description": "Payload kind."},
		"sessionId": map[string]interface{}{"type": "string", "description": "Session the tasks belong to."},
	}
	description := "Task with output"
	if list {
		description = "Task list with a running count"
		properties["object"].(map[string]interface{})["enum"] = []interface{}{"coddy.background_task_list"}
		properties["running"] = map[string]interface{}{"type": "integer", "description": "Number of listed tasks that are still running."}
		properties["data"] = map[string]interface{}{"type": "array", "items": row}
	} else {
		properties["object"].(map[string]interface{})["enum"] = []interface{}{"coddy.background_task"}
		properties["task"] = row
		properties["output"] = map[string]interface{}{"type": "string", "description": "Captured output of the task, whole or the tail the request asked for."}
	}
	return map[string]interface{}{
		"description": description,
		"content": map[string]interface{}{"application/json": map[string]interface{}{
			"schema": map[string]interface{}{"type": "object", "properties": properties},
		}},
	}
}

func jsonContentRef(ref string) map[string]interface{} {
	return map[string]interface{}{
		"application/json": map[string]interface{}{
			"schema": map[string]interface{}{"$ref": ref},
		},
	}
}

func errorResponseRef() map[string]interface{} {
	return map[string]interface{}{
		"description": "Error",
		"content": map[string]interface{}{
			"application/json": map[string]interface{}{
				"schema": map[string]interface{}{
					"$ref": "#/components/schemas/ErrorEnvelope",
				},
			},
		},
	}
}

// sessionChangeFileSchema describes one file in a session change set. Patch,
// before and after are absent unless the caller asked for them via `include`.
func sessionChangeFileSchema() map[string]interface{} {
	return map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"path": map[string]string{
				"type":        "string",
				"description": "Workspace-relative path.",
			},
			"status": map[string]interface{}{
				"type":        "string",
				"enum":        []string{"added", "modified", "deleted"},
				"description": "How the working copy differs from HEAD: added (HEAD does not hold it), modified, or deleted.",
			},
			"additions": map[string]string{"type": "integer"},
			"deletions": map[string]string{"type": "integer"},
			"binary": map[string]string{
				"type":        "boolean",
				"description": "No line diff exists; additions, deletions and patch are empty.",
			},
			"truncated": map[string]string{
				"type":        "boolean",
				"description": "The patch was cut short at 256 KB; the line counts still cover the whole file.",
			},
			"digest": map[string]string{
				"type":        "string",
				"description": "SHA-256 fingerprint of the status and both raw sides, hex-encoded: identical content hashes the same on every read, and a rewrite that keeps the line counts still moves it.",
			},
			"image": map[string]string{
				"type":        "boolean",
				"description": "A side of the file is a raster image (PNG, JPEG, GIF, WebP or BMP, told by its bytes); see beforeImage / afterImage for which. Image sides can be fetched as exact bytes through GET .../changes/file with raw=1.",
			},
			"beforeImage": map[string]string{
				"type":        "boolean",
				"description": "The HEAD side is a raster image.",
			},
			"afterImage": map[string]string{
				"type":        "boolean",
				"description": "The working copy side is a raster image.",
			},
			"beforeSize": map[string]string{
				"type":        "integer",
				"description": "Exact length of the HEAD side in bytes, 0 when the file is new.",
			},
			"afterSize": map[string]string{
				"type":        "integer",
				"description": "Exact length of the working copy side in bytes, 0 when the file is gone.",
			},
			"patch": map[string]string{
				"type":        "string",
				"description": "Unified diff. Present with include=patch.",
			},
			"before": map[string]string{
				"type":        "string",
				"description": "Decoded content at HEAD. Present with include=content.",
			},
			"after": map[string]string{
				"type":        "string",
				"description": "Decoded content in the working copy. Present with include=content.",
			},
		},
	}
}

func codexProviderNameParameter() map[string]interface{} {
	return map[string]interface{}{
		"name":        "name",
		"in":          "path",
		"required":    true,
		"schema":      map[string]string{"type": "string"},
		"description": "Provider name. The sign-in routes also accept a valid unsaved name and a saved row of another type, which Settings may be switching before the save.",
	}
}

func jsonSchemaResponse(description, ref string) map[string]interface{} {
	return map[string]interface{}{
		"description": description,
		"content": map[string]interface{}{
			"application/json": map[string]interface{}{
				"schema": map[string]interface{}{"$ref": ref},
			},
		},
	}
}

func slashSearchParam() map[string]interface{} {
	return map[string]interface{}{
		"name": "q", "in": "query", "required": false,
		"schema":      map[string]string{"type": "string"},
		"description": "Case-insensitive name substring, applied together with prefix. Surrounding whitespace and one leading slash are ignored. An empty query has no effect. Exact names come first, then prefixes, then other matches, in catalog order within each group, before pagination.",
	}
}

func mcpServerNameParam() map[string]interface{} {
	return map[string]interface{}{
		"name": "name", "in": "path", "required": true,
		"schema":      map[string]string{"type": "string"},
		"description": "MCP server name (no `__`, spaces, or path separators).",
	}
}

func mcpWorkspaceSessionParam() map[string]interface{} {
	return map[string]interface{}{
		"name": "X-Coddy-Session-ID", "in": "header", "required": false,
		"schema":      map[string]string{"type": "string"},
		"description": "Optional session whose workspace selects project-local MCP declarations and switches. Without it, the server default workspace is used. A malformed ID is 400; an unknown session is 404.",
	}
}

func mcpToolNameParam() map[string]interface{} {
	return map[string]interface{}{
		"name": "tool", "in": "path", "required": true,
		"schema":      map[string]string{"type": "string"},
		"description": "Tool name as advertised by the server.",
	}
}

func coddyPagingParams() []interface{} {
	return []interface{}{
		map[string]interface{}{
			"name": "limit", "in": "query", "schema": map[string]string{"type": "string"},
			"description": "Maximum rows (default 50, capped at 100).",
		},
		map[string]interface{}{
			"name": "cursor", "in": "query", "schema": map[string]string{"type": "string"},
			"description": "Numeric offset for the next results page.",
		},
		map[string]interface{}{
			"name":        "q",
			"in":          "query",
			"schema":      map[string]string{"type": "string"},
			"description": `Every whitespace-separated term must occur as a case-insensitive substring in the same session. Terms can match different fields: id, title, working directory, tags, saved user messages and assistant replies. Excludes attachment bodies, tool output and reasoning. Applied before pagination.`,
		},
	}
}

func encodeOpenAPIYAML() ([]byte, error) {
	doc := openAPISpec()
	data, err := yaml.Marshal(doc)
	if err != nil {
		return nil, err
	}
	return append(data, '\n'), nil
}

func (s *Server) handleOpenAPIYAML(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.NotFound(w, r)
		return
	}
	data, err := encodeOpenAPIYAML()
	if err != nil {
		s.log.Error("openapi yaml", "error", err)
		http.Error(w, "failed to build OpenAPI document", http.StatusInternalServerError)
		return
	}
	// Inline + text-ish type so browsers show the document instead of forcing download (application/yaml often saves a file).
	w.Header().Set("Content-Type", "text/yaml; charset=utf-8")
	w.Header().Set("Content-Disposition", `inline; filename="openapi.yaml"`)
	_, _ = w.Write(data)
}

func (s *Server) handleOpenAPIJSON(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.NotFound(w, r)
		return
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetIndent("", "  ")
	if err := enc.Encode(openAPISpec()); err != nil {
		s.log.Error("openapi json", "error", err)
		http.Error(w, "failed to build OpenAPI document", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Content-Disposition", `inline; filename="openapi.json"`)
	_, _ = w.Write(buf.Bytes())
}

// subagentNameParam is the {name} path parameter of the subagent trust routes.
func subagentNameParam() map[string]interface{} {
	return map[string]interface{}{
		"name": "name", "in": "path", "required": true,
		"schema":      map[string]string{"type": "string"},
		"description": "Subagent definition name as listed by **GET /coddy/subagents**.",
	}
}

// subagentTrustRequestBody is the optional body of the trust routes: the
// workspace the receipt is written for.
func subagentTrustRequestBody() map[string]interface{} {
	return map[string]interface{}{
		"required": false,
		"content": map[string]interface{}{
			"application/json": map[string]interface{}{
				"schema": map[string]interface{}{
					"type": "object",
					"properties": map[string]interface{}{
						"cwd":    map[string]string{"type": "string", "description": "Absolute workspace path. Defaults to the server's default cwd; a relative path is a **400**."},
						"digest": map[string]string{"type": "string", "description": "trust only: the digest the catalog reported for the definition the operator was shown; a file rewritten since is refused with **409** and nothing is recorded."},
					},
				},
			},
		},
	}
}

// hookTrustRequestBody is the body of the hooks trust routes.
func hookTrustRequestBody() map[string]interface{} {
	return map[string]interface{}{
		"required": true,
		"content": map[string]interface{}{
			"application/json": map[string]interface{}{
				"schema": map[string]interface{}{
					"type": "object",
					"properties": map[string]interface{}{
						"cwd":  map[string]string{"type": "string", "description": "Absolute workspace path. Defaults to the server's default cwd; a relative path is a **400**."},
						"file": map[string]string{"type": "string", "description": "The file as **GET /coddy/hooks** names it (workspace-relative for project scope)."},
					},
					"required": []string{"file"},
				},
			},
		},
	}
}

// hookEntryResponse describes a 200 carrying one refreshed hooks catalog entry.
func hookEntryResponse(description string) map[string]interface{} {
	return map[string]interface{}{
		"description": description,
		"content": map[string]interface{}{
			"application/json": map[string]interface{}{
				"schema": map[string]interface{}{
					"type": "object",
					"properties": map[string]interface{}{
						"object": map[string]string{"type": "string", "example": "coddy.hook_source"},
						"item":   map[string]interface{}{"$ref": "#/components/schemas/HookCatalogEntry"},
					},
					"required": []string{"object", "item"},
				},
			},
		},
	}
}

// subagentEntryResponse describes a 200 carrying one refreshed catalog entry.
func subagentEntryResponse(description string) map[string]interface{} {
	return map[string]interface{}{
		"description": description,
		"content": map[string]interface{}{
			"application/json": map[string]interface{}{
				"schema": map[string]interface{}{
					"type": "object",
					"properties": map[string]interface{}{
						"object": map[string]string{"type": "string", "example": "coddy.subagent"},
						"item":   map[string]interface{}{"$ref": "#/components/schemas/SubagentCatalogEntry"},
					},
					"required": []string{"object", "item"},
				},
			},
		},
	}
}

// listingCWDParam is the cwd query of the read-only listings the composer asks
// for while the user types: the folder a new chat picked before its session
// exists (resolveListingCWD).
func listingCWDParam() map[string]interface{} {
	return map[string]interface{}{
		"name": "cwd", "in": "query", "required": false,
		"schema": map[string]string{"type": "string"},
		"description": "Absolute path of an existing folder that names the workspace when no session is behind the request " +
			"(X-Coddy-Session-ID absent, or naming a session the server does not have yet): the folder a new chat picked before its first message. " +
			"Ignored next to a session the server has. 400 for a relative path or a missing folder.",
	}
}

// browserSnapshotSchema is one connected browser as GET /coddy/browser/v1/browsers lists it.
func browserSnapshotSchema() map[string]interface{} {
	return map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"id":      map[string]string{"type": "string"},
			"name":    map[string]string{"type": "string"},
			"version": map[string]string{"type": "string"},
			"actions": map[string]interface{}{"type": "array", "items": map[string]string{"type": "string"}},
			"tabs": map[string]interface{}{
				"type": "array",
				"items": map[string]interface{}{
					"type": "object",
					"properties": map[string]interface{}{
						"id":        map[string]string{"type": "integer"},
						"url":       map[string]string{"type": "string"},
						"title":     map[string]string{"type": "string"},
						"sessionId": map[string]string{"type": "string", "description": "The chat whose tab group holds the tab; empty for the shared group."},
						"yours":     map[string]string{"type": "boolean"},
						"busy":      map[string]string{"type": "boolean"},
					},
				},
			},
		},
		"required": []string{"id", "name", "actions", "tabs"},
	}
}

// browserFileSchema is a file inside a browser call.
func browserFileSchema() map[string]interface{} {
	return map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"name": map[string]string{"type": "string"},
			"data": map[string]string{"type": "string", "format": "byte"},
		},
		"required": []string{"name"},
	}
}

func authOIDCStartOperation() map[string]any {
	op := authRedirectOperation("startOIDCSignIn", "Start external browser sign-in", "303 to the same start route with binding=1 and a Secure browser-session cookie when establishing the binding; otherwise 303 to the configured issuer. No transaction is admitted until the browser returns the binding.", "400", "404", "429", "503")
	get := op["get"].(map[string]any)
	get["parameters"] = []any{map[string]any{"name": "binding", "in": "query", "description": "Marker set by the same-origin redirect; returns 400 if the browser did not send the binding cookie.", "schema": map[string]any{"type": "string", "enum": []string{"1"}}}}
	return op
}

func authRedirectOperation(id, summary, description string, errors ...string) map[string]any {
	responses := map[string]any{"303": map[string]any{"description": description, "headers": map[string]any{"Location": map[string]any{"schema": map[string]string{"type": "string"}}}}}
	for _, status := range errors {
		responses[status] = errorResponseRef()
	}
	return map[string]any{"get": map[string]any{"operationId": id, "summary": summary, "security": []any{map[string]any{}}, "responses": responses}}
}

func workspaceGroupPathSpec() map[string]interface{} {
	groupContent := map[string]interface{}{
		"application/json": map[string]interface{}{
			"schema": map[string]string{"$ref": "#/components/schemas/CoddyWorkspaceGroup"},
		},
	}
	operation := func(id, summary, outcome string) map[string]interface{} {
		return map[string]interface{}{
			"operationId": id,
			"summary":     summary,
			"parameters": []interface{}{
				map[string]interface{}{
					"name": "path", "in": "query", "required": false,
					"schema":      map[string]string{"type": "string"},
					"description": "Project folder. Defaults to the session cwd, or the server default cwd without a session header.",
				},
				map[string]interface{}{
					"name": "X-Coddy-Session-ID", "in": "header", "required": false,
					"schema":      map[string]string{"type": "string"},
					"description": "Session whose cwd identifies the project (ignored when `path` is set).",
				},
			},
			"responses": map[string]interface{}{
				"200": map[string]interface{}{"description": outcome, "content": groupContent},
				"400": errorResponseRef(),
				"404": errorResponseRef(),
				"500": errorResponseRef(),
			},
		}
	}
	put := operation("coddyWorkspaceGroupPut", "Save the workspace group for a folder", "Saved group with normalized folder paths and defaults")
	put["requestBody"] = map[string]interface{}{"required": true, "content": groupContent}
	put["parameters"] = append(put["parameters"].([]interface{}),
		map[string]interface{}{
			"name": "expectedRevision", "in": "query", "required": false, "allowEmptyValue": true,
			"schema":      map[string]string{"type": "string"},
			"description": "Omit for a legacy save. When present, an empty value creates only if no record exists; otherwise it must match the current revision. A guarded save returns the stable ID and a new revision.",
		},
		map[string]interface{}{
			"name": "replace", "in": "query", "required": false,
			"schema":      map[string]interface{}{"type": "boolean", "default": false},
			"description": "With expectedRevision, replace the current project instead of preserving its ID. The revision must still match.",
		},
	)
	put["responses"].(map[string]interface{})["409"] = map[string]interface{}{
		"description": "The revision did not match; the saved project was not changed.",
		"content": map[string]interface{}{"application/json": map[string]interface{}{"schema": map[string]interface{}{
			"type": "object", "required": []string{"error", "current"}, "properties": map[string]interface{}{
				"error": map[string]interface{}{"type": "object", "required": []string{"message"}, "properties": map[string]interface{}{
					"message": map[string]string{"type": "string"},
				}},
				"current": map[string]interface{}{"type": "object", "nullable": true, "required": []string{"id", "name", "revision"}, "properties": map[string]interface{}{
					"id":       map[string]string{"type": "string"},
					"name":     map[string]string{"type": "string"},
					"revision": map[string]string{"type": "string"},
				}},
			},
		}}},
	}
	get := operation("coddyWorkspaceGroupGet", "Read the saved workspace group for a folder", "Saved group, or the confirmed project identity, primary path and group when projectId is supplied")
	get["parameters"] = append(get["parameters"].([]interface{}), map[string]interface{}{
		"name": "projectId", "in": "query", "required": false,
		"schema":      map[string]string{"type": "string"},
		"description": "When present exactly once, the saved group must have this project identity. Empty, repeated or mismatched values return 404.",
	})
	get["responses"].(map[string]interface{})["200"] = map[string]interface{}{
		"description": "Saved group with ID and revision, or the confirmed project identity, primary path and group when projectId is supplied. No saved group returns an empty group without projectId.",
		"content": map[string]interface{}{"application/json": map[string]interface{}{"schema": map[string]interface{}{
			"anyOf": []interface{}{
				map[string]string{"$ref": "#/components/schemas/CoddyWorkspaceGroup"},
				map[string]interface{}{"type": "object", "required": []string{"projectId", "path", "group"}, "properties": map[string]interface{}{
					"projectId": map[string]string{"type": "string", "description": "Confirmed project identity"},
					"path":      map[string]string{"type": "string", "description": "Primary workspace path, including the corresponding subfolder for a linked worktree"},
					"group":     map[string]string{"$ref": "#/components/schemas/CoddyWorkspaceGroup"},
				}},
			},
		}}},
	}
	return map[string]interface{}{
		"get":    get,
		"put":    put,
		"delete": operation("coddyWorkspaceGroupDelete", "Forget the saved workspace group for a folder", "Empty group (`{\"folders\":[]}`); existing sessions are unchanged"),
	}
}

func workspaceGroupSchema() map[string]interface{} {
	stringsSchema := map[string]interface{}{"type": "array", "items": map[string]string{"type": "string"}}
	return map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"id":          map[string]interface{}{"type": "string", "readOnly": true, "description": "Stable project identity. Guarded edits retain it, including on rename."},
			"revision":    map[string]interface{}{"type": "string", "readOnly": true, "description": "Current version for guarded saves. Legacy definitions receive a revision in saved-group responses without changing the saved file."},
			"name":        map[string]string{"type": "string"},
			"description": map[string]string{"type": "string"},
			"dependsOn":   stringsSchema,
			"folders": map[string]interface{}{
				"description": "Additional folders only. Omitted or empty for a project with just the primary folder.",
				"type":        "array",
				"maxItems":    64,
				"items": map[string]interface{}{
					"type":     "object",
					"required": []string{"name", "path"},
					"properties": map[string]interface{}{
						"name":         map[string]string{"type": "string"},
						"path":         map[string]string{"type": "string"},
						"description":  map[string]string{"type": "string"},
						"branch":       map[string]string{"type": "string", "description": "Branch to materialize when the group is applied. Requires workspace access."},
						"access":       map[string]interface{}{"type": "string", "enum": []string{"instructions", "read_only", "workspace"}, "default": "instructions"},
						"instructions": map[string]interface{}{"type": "string", "enum": []string{"off", "startup", "on_demand"}, "default": "on_demand"},
						"dependsOn":    stringsSchema,
						"mcpTools": map[string]interface{}{
							"type": "array", "items": map[string]string{"type": "string"},
							"description": "Fully qualified server__tool names allowed only in delegated project sessions. Requires workspace access and the normal MCP TrustGate.",
						},
					},
				},
			},
		},
	}
}
