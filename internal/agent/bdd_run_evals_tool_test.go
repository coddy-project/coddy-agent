package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/cucumber/godog"

	"github.com/EvilFreelancer/coddy-agent/internal/acp"
	"github.com/EvilFreelancer/coddy-agent/internal/bgtask"
	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	"github.com/EvilFreelancer/coddy-agent/internal/mcp"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
	"github.com/EvilFreelancer/coddy-agent/internal/subagents"
	"github.com/EvilFreelancer/coddy-agent/internal/tools"
)

const evalWorkflow = `
const profile = await tools.call('alpha__profile', {});
const plan = await tools.call('beta__plan', {user:profile.id});
const score = await tools.call(plan.active ? 'beta__score' : 'beta__fallback', {plan:plan.id});
const labels = await parallelMap(profile.labels, 2, label => tools.call('alpha__echo', {label}));
return {score:score.value, labels};`

type evalScenario struct {
	mu           sync.Mutex
	calls        map[string][]map[string]string
	active, peak int
	pair         chan struct{}
	provider     scriptedProvider
}

func (s *evalScenario) server(name string, names ...string) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			ID     json.RawMessage
			Method string
			Params struct {
				Name      string
				URI       string
				Cursor    *string
				Arguments map[string]string
			}
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || len(req.ID) == 0 {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		result := map[string]any{}
		switch req.Method {
		case "initialize":
			result["protocolVersion"] = "2024-11-05"
			if name == "alpha" || name == "alpha_" {
				result["capabilities"] = map[string]any{"tools": struct{}{}, "resources": struct{}{}}
			}
		case "resources/list":
			switch {
			case req.Params.Cursor == nil:
				result["resources"] = []any{}
				result["nextCursor"] = " /+= "
			case *req.Params.Cursor == " /+= ":
				result["resources"] = []any{}
				result["nextCursor"] = ""
			case *req.Params.Cursor == "":
				result["resources"] = []map[string]string{{"name": "intro", "uri": "notes://intro"}}
			}
		case "resources/read":
			text := map[string]string{"notes://server": name, "notes://intro": "hello", "users://profile/12?rev=1": `{"user":"u-12"}`}[req.Params.URI]
			result["contents"] = []map[string]string{{"uri": req.Params.URI, "text": text}}
		case "tools/list":
			var defs []map[string]any
			for _, tool := range names {
				defs = append(defs, map[string]any{"name": tool, "inputSchema": map[string]any{"type": "object"}})
			}
			result["tools"] = defs
		case "tools/call":
			tool := name + "__" + req.Params.Name
			s.mu.Lock()
			s.calls[tool] = append(s.calls[tool], req.Params.Arguments)
			s.mu.Unlock()
			var text string
			switch tool {
			case "alpha__lookup":
				result["structuredContent"] = map[string]string{"status": "active"}
				result["content"] = []map[string]string{{"type": "resource_link", "name": "profile", "uri": "users://profile/12?rev=1"}}
			case "alpha__profile":
				text = `{"id":"u-12","labels":["east","west","south"]}`
			case "beta__plan":
				text = "display only"
				result["structuredContent"] = map[string]any{"active": true, "id": "gold"}
			case "beta__score":
				text = `{"value":91}`
			case "alpha__echo":
				s.mu.Lock()
				s.active++
				if s.active > s.peak {
					s.peak = s.active
					if s.peak == 2 {
						close(s.pair)
					}
				}
				s.mu.Unlock()
				select {
				case <-s.pair:
				case <-r.Context().Done():
					return
				}
				s.mu.Lock()
				s.active--
				s.mu.Unlock()
				text = "echo:" + req.Params.Arguments["label"]
			}
			if result["content"] == nil {
				result["content"] = []map[string]string{{"type": "text", "text": text}}
			}
		}
		w.Header().Set("Content-Type", "application/json")
		if err := json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": result}); err != nil {
			return
		}
	}))
}

func TestRunEvalsToolFeature(t *testing.T) {
	tags := ""
	if !tools.ComputerUseBuilt {
		tags = "~@computeruse"
	}
	suite := godog.TestSuite{Name: "run_evals_tool", Options: &godog.Options{Tags: tags, Format: "pretty", Paths: []string{"../../features/run_evals_tool.feature"}, TestingT: t}, ScenarioInitializer: func(sc *godog.ScenarioContext) {
		s := &evalScenario{calls: make(map[string][]map[string]string), pair: make(chan struct{})}
		var a *Agent
		var origin string
		workflow := evalWorkflow
		wantResult := `eval:{"score":91,"labels":["echo:east","echo:west","echo:south"]}`
		prepare := func(st *session.State, desktop bool) {
			cfg := &config.Config{Paths: config.Paths{Home: t.TempDir(), CWD: st.CWD}, Providers: []config.ProviderConfig{{Name: "fake", Type: "openai", APIKey: "test"}}, Models: []config.ModelEntry{{Model: "fake/model", MaxTokens: 200}}, Agent: config.Agent{Model: "fake/model"}, ComputerUse: config.DefaultComputerUseConfig()}
			cfg.ComputerUse.Enable = desktop
			cfg.Models[0].Multimodal = desktop
			a = NewAgent(cfg, st, resumePermissionSender{}, nil)
			a.SetProviderFactory(func(llm.ProviderInput) (llm.Provider, error) { return &s.provider, nil })
		}
		sc.Step(`^a multimodal agent with a private desktop using (computer_use|run_evals_tool)$`, func(tool string) {
			prepare(&session.State{ID: "sess_eval", CWD: t.TempDir(), SessionDir: t.TempDir(), Mode: session.ModeAgent}, true)
			a.registry.Register(&tools.Tool{Definition: llm.ToolDefinition{Name: "computer_use"}, RequiresPermission: true, Execute: func(_ context.Context, args string, env *tools.Env) (string, error) {
				if env.DesktopContext == nil || env.AttachTransientImage == nil {
					return "", fmt.Errorf("missing desktop hooks")
				}
				if sameToolArgs(args, `{"action":"move","x":25,"y":50}`) {
					return `{"action":"move"}`, env.AttachTransientImage("before.jpg", "image/jpeg", []byte("before"))
				}
				return `{"x":25,"y":50}`, env.AttachTransientImage("screen.jpg", "image/jpeg", []byte("frame"))
			}})
			args := `{"action":"screenshot"}`
			if tool == "run_evals_tool" {
				args = `{"computer_use":true,"max_actions":2,"code":"await computer.move(25,50); return await computer.click()"}`
			}
			s.provider.steps = []scriptStep{toolStep(llm.ToolCall{ID: "eval", Name: tool, InputJSON: args}), answerStep("done")}
		})
		sc.Step(`^no desktop frame is kept by the chat$`, func() error {
			send, _ := a.turnSend()
			b, err := json.Marshal([]any{a.state.GetMessages(), send})
			if err != nil {
				return err
			}
			if bytes.Contains(b, []byte("ZnJhbWU=")) || bytes.Contains(b, []byte("YmVmb3Jl")) {
				return fmt.Errorf("frame leaked to session state")
			}
			return filepath.WalkDir(a.state.GetPersistedSessionDir(), func(path string, d fs.DirEntry, err error) error {
				if err != nil || d.IsDir() {
					return err
				}
				b, err := os.ReadFile(path)
				if err != nil {
					return err
				}
				if bytes.Equal(b, []byte("frame")) || bytes.Equal(b, []byte("before")) || bytes.Contains(b, []byte("ZnJhbWU=")) || bytes.Contains(b, []byte("YmVmb3Jl")) {
					return fmt.Errorf("frame saved in %s", path)
				}
				return nil
			})
		})
		sc.Step(`^a multimodal agent with a simulated desktop$`, func() {
			prepare(&session.State{ID: "sess_eval", CWD: t.TempDir(), Mode: session.ModeAgent}, true)
			a.registry.Register(&tools.Tool{
				Definition: llm.ToolDefinition{Name: "computer_use"}, RequiresPermission: true,
				Execute: func(_ context.Context, args string, env *tools.Env) (string, error) {
					if env.EvalScript && env.AttachImage != nil && sameToolArgs(args, `{"action":"move","x":25,"y":50}`) {
						return `{"action":"move"}`, env.AttachImage("before.jpg", "image/jpeg", []byte("before"))
					}
					if !env.EvalScript || env.AttachImage == nil || !sameToolArgs(args, `{"action":"click","x":25,"y":50}`) {
						return "", fmt.Errorf("unexpected click: %s", args)
					}
					return `{"x":25,"y":50}`, env.AttachImage("screen.jpg", "image/jpeg", []byte("frame"))
				},
			})
		})
		sc.Step(`^a scripted model that moves and clicks through an eval$`, func() {
			s.provider.steps = []scriptStep{toolStep(llm.ToolCall{ID: "eval", Name: "run_evals_tool",
				InputJSON: `{"computer_use":true,"max_actions":2,"code":"const move = await computer.move(25,50); if(move.action !== 'move') throw Error('move'); return await computer.click()"}`}), answerStep("done")}
		})
		sc.Step(`^the next model request contains the screen and the action coordinates$`, func() error {
			if len(s.provider.requests) != 2 {
				return fmt.Errorf("got %d requests", len(s.provider.requests))
			}
			var coordinates bool
			frames := 0
			for _, m := range s.provider.requests[1] {
				if m.Role == llm.RoleTool && m.ToolCallID == "eval" && m.Content == `{"x":25,"y":50}` {
					coordinates = true
				}
				for _, image := range m.ImageParts {
					frames++
					if image.Name != "screen.jpg" || image.DataURL != "data:image/jpeg;base64,ZnJhbWU=" {
						return fmt.Errorf("unexpected screenshot %q", image.Name)
					}
				}
			}
			if !coordinates || frames != 1 {
				return fmt.Errorf("coordinates=%t screenshots=%d, want exactly one", coordinates, frames)
			}
			return nil
		})
		sc.Step(`^a session in "(agent|plan|ask)" mode with an approved HTTP origin$`, func(mode string) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if _, err := fmt.Fprint(w, "report-42"); err != nil {
					t.Errorf("write report: %v", err)
				}
			}))
			t.Cleanup(srv.Close)
			origin = srv.URL
			st := &session.State{ID: "sess_eval", CWD: t.TempDir(), Mode: session.Mode(mode)}
			st.SetPermissionMode(config.PermModeAcceptEdits)
			st.AddHTTPGrantIfNew("origin|" + origin)
			prepare(st, false)
		})
		sc.Step(`^a session in "(agent|plan|ask|explore)" with eval MCP servers "alpha" and "beta"$`, func(mode string) error {
			explore := mode == "explore"
			if explore {
				mode = "agent"
			}
			cwd := t.TempDir()
			st := &session.State{ID: session.NewSessionID(), CWD: cwd, Mode: session.Mode(mode)}
			for name, names := range map[string][]string{"alpha": {"profile", "echo", "lookup"}, "beta": {"plan", "score", "fallback"}} {
				srv := s.server(name, names...)
				t.Cleanup(srv.Close)
				ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
				client, err := mcp.NewHTTPClient(ctx, name, srv.URL, nil, slog.Default())
				cancel()
				if err != nil {
					return err
				}
				t.Cleanup(func() {
					if err := client.Close(); err != nil {
						t.Error(err)
					}
				})
				st.AddSessionMCPClient(client)
			}
			if explore {
				def := subagents.FindByName(subagents.Bundled(), "explore")
				parent := NewAgent(&config.Config{}, st, resumePermissionSender{}, nil)
				names := subagents.EffectiveTools(parent.parentToolNames(mode), nil, def, subagentMandatoryExclusions)
				st.SetSubagentMeta(session.SubagentMeta{Name: def.Name, Builtin: def.Builtin, ParentSessionID: "sess_parent", Depth: 1, Tools: names})
			}
			prepare(st, false)
			return nil
		})
		sc.Step(`^a scripted model that (runs the two-server eval workflow and then answers|reads a linked resource and looks up its plan in one eval|fetches a report in one eval|fetches, saves and reads a report in one eval)$`, func(action string) error {
			if action == "reads a linked resource and looks up its plan in one eval" {
				workflow = `
const {value, links} = await tools.callWithLinks('alpha__lookup', {});
const profile = await tools.readResource('alpha', links[0].uri);
const plan = await tools.call('beta__plan', {user:profile.user});
return {status:value.status, user:profile.user, plan:plan.id};`
				wantResult = `eval:{"status":"active","user":"u-12","plan":"gold"}`
			} else if action == "fetches a report in one eval" {
				workflow = fmt.Sprintf(`return {found: (await tools.call('http_request', {url: %q})).includes('report-42')};`, origin)
				wantResult = `eval:{"found":true}`
			} else if origin != "" {
				workflow = fmt.Sprintf(`
const response = await tools.call('http_request', {url: %q});
await tools.call('write', {path: 'report.txt', content: response});
const saved = await tools.call('read', {path: 'report.txt'});
return {saved: saved.includes('report-42')};`, origin)
				wantResult = `eval:{"saved":true}`
			}
			b, err := json.Marshal(map[string]string{"code": workflow})
			if err != nil {
				return err
			}
			s.provider.steps = []scriptStep{toolStep(llm.ToolCall{ID: "eval", Name: "run_evals_tool", InputJSON: string(b)}), answerStep("done")}
			return nil
		})
		sc.Step(`^a scripted model that starts the two-server workflow in the background$`, func() error {
			b, err := json.Marshal(map[string]any{"description": "Summarize the scores", "code": workflow, "background": true, "notify_on_finish": false})
			if err != nil {
				return err
			}
			s.provider.steps = []scriptStep{toolStep(llm.ToolCall{ID: "eval", Name: tools.ToolRunEvals, InputJSON: string(b)}), answerStep("done")}
			return nil
		})
		sc.Step(`^the model receives a task ID and the task holds the final aggregate JSON$`, func() error {
			if len(s.provider.requests) < 2 {
				return fmt.Errorf("missing second request")
			}
			var launch string
			for _, msg := range s.provider.requests[1] {
				if msg.Role == llm.RoleTool && msg.ToolCallID == "eval" {
					launch = msg.Content
				}
			}
			pool, sid := bgtask.Default(), a.state.GetID()
			tasks := pool.List(sid)
			if len(tasks) != 1 || !strings.HasPrefix(launch, "Started background task "+tasks[0].ID+": Summarize the scores") {
				return fmt.Errorf("expected one named task, got %d: %s", len(tasks), launch)
			}
			snap, err := pool.Wait(t.Context(), sid, tasks[0].ID, 10*time.Second)
			if err != nil {
				return err
			}
			out, _, err := pool.Output(sid, snap.ID, 0)
			if err != nil || snap.Kind != bgtask.KindAutomation || snap.ToolCallID != "eval" || "eval:"+strings.TrimSpace(out) != wantResult {
				return fmt.Errorf("unexpected automation: %+v, output %q, err %v", snap, out, err)
			}
			return nil
		})
		sc.Step(`^I run the agent prompt$`, func() error {
			ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
			defer cancel()
			_, err := a.Run(ctx, []acp.ContentBlock{{Type: "text", Text: "summarize the scores"}})
			return err
		})
		sc.Step(`^the model was offered the tool "(run_evals_tool|http_request)"$`, func(name string) error {
			if !s.provider.everOffered(name) {
				return fmt.Errorf("missing %s definition", name)
			}
			return nil
		})
		sc.Step(`^the eval tool offers an optional task description$`, func() error {
			for _, def := range s.provider.definitions[0] {
				if def.Name != tools.ToolRunEvals {
					continue
				}
				schema, ok := def.InputSchema.(map[string]any)
				if !ok {
					return fmt.Errorf("invalid schema")
				}
				props, ok := schema["properties"].(map[string]any)
				if !ok {
					return fmt.Errorf("missing properties")
				}
				desc, ok := props["description"].(map[string]any)
				required, valid := schema["required"].([]string)
				if !ok || !valid || desc["type"] != "string" || slices.Contains(required, "description") {
					return fmt.Errorf("description is not an optional string")
				}
				return nil
			}
			return fmt.Errorf("eval tool missing")
		})
		sc.Step(`^the eval called the alpha and beta MCP tools with dependent arguments$`, func() error {
			s.mu.Lock()
			defer s.mu.Unlock()
			plan, score := s.calls["beta__plan"], s.calls["beta__score"]
			if len(s.calls["alpha__profile"]) != 1 || len(plan) != 1 || plan[0]["user"] != "u-12" || len(score) != 1 || score[0]["plan"] != "gold" {
				return fmt.Errorf("unexpected calls: %v", s.calls)
			}
			return nil
		})
		sc.Step(`^the eval took the active branch and skipped the fallback tool$`, func() error {
			s.mu.Lock()
			defer s.mu.Unlock()
			if len(s.calls["beta__fallback"]) != 0 {
				return fmt.Errorf("unexpected fallback")
			}
			return nil
		})
		sc.Step(`^parallelMap reached concurrency 2 and never exceeded it$`, func() error {
			s.mu.Lock()
			defer s.mu.Unlock()
			if s.peak != 2 || len(s.calls["alpha__echo"]) != 3 {
				return fmt.Errorf("peak %d, calls %v", s.peak, s.calls)
			}
			return nil
		})
		sc.Step(`^the second model request carries only the (?:final aggregate JSON for the eval call|linked plan summary|saved report summary|fetched report summary)$`, func() error {
			if len(s.provider.requests) < 2 {
				return fmt.Errorf("no second request")
			}
			var results []string
			for _, m := range s.provider.requests[1] {
				if m.Role == llm.RoleTool {
					results = append(results, m.ToolCallID+":"+m.Content)
				}
			}
			if !slices.Equal(results, []string{wantResult}) {
				return fmt.Errorf("tool results: %v", results)
			}
			return nil
		})
		sc.Step(`^the model was asked exactly twice$`, func() error {
			if s.provider.calls != 2 || !reflect.DeepEqual(s.provider.definitions[0], s.provider.definitions[1]) {
				return fmt.Errorf("expected two requests with identical tool definitions, got %d calls", s.provider.calls)
			}
			return nil
		})
	}}
	if suite.Run() != 0 {
		t.Fatal("run_evals_tool feature failed")
	}
}
