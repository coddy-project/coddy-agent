//go:build http

package httpserver

// Godog harness for features/acp_provider_web.feature: the HTTP API of coddy
// serve with the real session manager, agent loop and providers, acp rows
// running the scripted ACP agent of internal/llm/acptest (this test binary
// started in its place) and a scripted OpenAI-compatible model (llmstub) for
// the chat that starts a subagent.

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/cucumber/godog"
	"github.com/tidwall/gjson"

	"github.com/EvilFreelancer/tgfake/pkg/llmstub"

	"github.com/EvilFreelancer/coddy-agent/internal/acp"
	"github.com/EvilFreelancer/coddy-agent/internal/agent"
	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	"github.com/EvilFreelancer/coddy-agent/internal/llm/acptest"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
)

// TestHelperACPAgent turns the test binary into the scripted ACP agent when
// acptest.Command started it; the ordinary run skips it.
func TestHelperACPAgent(t *testing.T) {
	if !acptest.Main(flag.Args()) {
		t.Skip("helper process")
	}
}

// acpChat is one streamed chat turn as the web UI reads it.
type acpChat struct {
	sid       string
	model     string
	question  string
	text      string
	reasoning string
	body      string
	// asked is the toolCall title of every permission event.
	asked       []string
	askedBodies []string
	// rows are the tool rows the stream drew, by id: title, status, output
	// and whether the row is marked as the agent's.
	rows map[string]*webToolRow
}

type webToolRow struct {
	title, status, output string
	agentTool             bool
}

type acpWebState struct {
	profile string
	t       *testing.T
	root    string
	cwd     string
	rows    []config.ProviderConfig
	models  []config.ModelEntry
	logs    map[string]string
	rules   []llmstub.Rule
	stub    *httptest.Server
	srv     *Server
	ts      *httptest.Server
	chat    *acpChat
	chats   []*acpChat
	// toolID is the id of the agent's tool row the stored answer names.
	toolID  string
	prevEnv *string
}

func (s *acpWebState) reset() error {
	s.close()
	root, err := os.MkdirTemp("", "coddy-acp-web-*")
	if err != nil {
		return err
	}
	*s = acpWebState{t: s.t, profile: "agent", root: root, cwd: filepath.Join(root, "work"), logs: map[string]string{}}
	if prev, had := os.LookupEnv(llm.ACPDepthEnv); had {
		s.prevEnv = &prev
	}
	_ = os.Unsetenv(llm.ACPDepthEnv)
	return os.MkdirAll(s.cwd, 0o755)
}

func (s *acpWebState) close() {
	if s.ts != nil {
		s.ts.Close()
		s.ts = nil
	}
	if s.srv != nil {
		s.srv.Drain()
		s.srv = nil
	}
	if s.stub != nil {
		s.stub.Close()
		s.stub = nil
	}
	llm.StopACPAgents()
	if s.prevEnv != nil {
		_ = os.Setenv(llm.ACPDepthEnv, *s.prevEnv)
		s.prevEnv = nil
	}
	if s.root != "" {
		_ = os.RemoveAll(s.root)
		s.root = ""
	}
}

// row adds an acp row named name running script.
func (s *acpWebState) row(name string, script acptest.Script, models ...string) {
	script.Log = filepath.Join(s.root, name+".log")
	s.logs[name] = script.Log
	cmd, args := acptest.Command(s.t, script)
	s.rows = append(s.rows, config.ProviderConfig{Name: name, Type: "acp", ACP: &config.ACPProviderConfig{
		Command: cmd, Args: args, Modes: config.ACPModes{Plan: "read", Ask: "read"},
	}})
	for _, m := range models {
		s.models = append(s.models, config.ModelEntry{Model: m, MaxContextTokens: 128000})
	}
}

// webToolOutput is what the agent's read returns: longer than the first lines
// a row shows.
var webToolOutput = func() string {
	var lines []string
	for i := 1; i <= 40; i++ {
		lines = append(lines, fmt.Sprintf("line %d", i))
	}
	return strings.Join(lines, "\n")
}()

var webEchoTurn = acptest.Turn{Thoughts: []string{"looking"}, Tools: []acptest.Tool{{ID: "t1", Title: "Read README.md", Kind: "read", Input: map[string]string{"file_path": "README.md"}, Output: webToolOutput}}, Echo: true}

func (s *acpWebState) twoRows() error {
	s.row("alpha", acptest.Script{Models: []string{"small", "large"}, Modes: []string{"default", "read"}, Close: true, Turns: []acptest.Turn{webEchoTurn}}, "alpha/default", "alpha/large")
	s.row("beta", acptest.Script{Modes: []string{"default", "read"}, Close: true, Turns: []acptest.Turn{webEchoTurn}}, "beta/default")
	return nil
}

func (s *acpWebState) twoRowsWithBarrier(n int) error {
	turn := acptest.Turn{Echo: true, Barrier: n}
	s.row("alpha", acptest.Script{Modes: []string{"default", "read"}, Close: true, Turns: []acptest.Turn{turn}}, "alpha/default")
	s.row("beta", acptest.Script{Modes: []string{"default", "read"}, Close: true, Turns: []acptest.Turn{turn}}, "beta/default")
	return nil
}

func (s *acpWebState) rowThatAsks(name, title string) error {
	s.row(name, acptest.Script{Modes: []string{"default", "read"}, Close: true, Turns: []acptest.Turn{{
		Permission: &acptest.Permission{Title: title, Kind: "edit", Content: "the change", Options: []acptest.Option{
			{ID: "ok", Name: "Allow", Kind: "allow_once"}, {ID: "no", Name: "Reject", Kind: "reject_once"},
		}},
		Echo: true,
	}}}, name+"/default")
	return nil
}

// rowThatRuns is a row whose agent asks to run command on every prompt,
// offering its own "always" beside the allow.
func (s *acpWebState) rowThatRuns(name, command string) error {
	s.row(name, acptest.Script{Modes: []string{"default", "read"}, Close: true, Turns: []acptest.Turn{{
		Permission: &acptest.Permission{Title: "`" + command + "`", Kind: "execute", Command: command, Options: []acptest.Option{
			{ID: "ok", Name: "Allow", Kind: "allow_once"}, {ID: "always", Name: "Allow always", Kind: "allow_always"}, {ID: "no", Name: "Reject", Kind: "reject_once"},
		}},
		Echo: true,
	}}}, name+"/default")
	return nil
}

func (s *acpWebState) handsToSubagent(question, model string) error {
	args, _ := json.Marshal(map[string]string{"agent": "general", "prompt": "child task", "description": "child on the agent", "model": model})
	s.rules = append(s.rules, llmstub.Rule{Match: question, Tool: &llmstub.ToolCall{Name: "spawn_agent", Arguments: args}, Answer: "The subagent reported back."})
	return nil
}

// server starts the HTTP surface on the rows, the scripted chat model first.
func (s *acpWebState) server() error {
	if s.ts != nil {
		return nil
	}
	stub := &llmstub.Server{Model: "coddy-demo", StripTags: []string{"turn_context"}, Rules: s.rules}
	s.stub = httptest.NewServer(stub.Handler())
	home := filepath.Join(s.root, "home")
	if err := os.MkdirAll(home, 0o755); err != nil {
		return err
	}
	cfg := &config.Config{
		Paths:     config.Paths{Home: home, CWD: s.cwd},
		Providers: append([]config.ProviderConfig{{Name: "stub", Type: "openai", UsageLimitsPanel: new(bool), APIBase: s.stub.URL + "/v1", APIKey: "sk-stub"}}, s.rows...),
		Models:    append([]config.ModelEntry{{Model: "stub/coddy-demo", MaxContextTokens: 131072}}, s.models...),
		Agent:     config.Agent{Model: s.models[0].Model},
	}
	cfg.Tools.PermissionMode = config.PermModeAsk
	log := slog.New(slog.DiscardHandler)
	var mgr *session.Manager
	runner := func(ctx context.Context, st *session.State, prompt []acp.ContentBlock, snd acp.UpdateSender) (string, error) {
		loop := agent.NewAgent(cfg, st, snd, log)
		loop.SetSubagentRuntime(mgr)
		return loop.Run(ctx, prompt)
	}
	mgr = session.NewManager(cfg, noopSender{}, runner, log, s.cwd, &session.FileStore{Root: filepath.Join(s.root, "sessions")})
	s.srv = New(cfg, mgr, log, s.cwd)
	s.ts = httptest.NewServer(s.srv.Handler())
	return nil
}

// ask streams one chat turn on model in a session of its own, calling
// onPermission with each permission event's payload while the stream is open.
func (s *acpWebState) ask(model, question string, onPermission func(sid string, payload string) error) (*acpChat, error) {
	return s.askIn("", model, question, onPermission)
}

// postTurn sends a turn's POST /v1/responses and returns the open response
// with the cancel of its request context, which the caller ends once the
// stream is read.
//
// [DONE] is what the previous turn's stream says, not what the server has
// finished with: the handler gives up the session's turn lock as the last of
// its defers, after [DONE] is on the wire. A second turn of the same session
// posted straight from the first stream's [DONE] can therefore reach a lock
// still held and be refused 409 - the server's correct answer and the
// harness's own race - so the post waits out a held lock and posts again
// while its deadline holds.
func (s *acpWebState) postTurn(sid, model, question string) (*http.Response, context.CancelFunc, error) {
	body, _ := json.Marshal(map[string]any{"model": s.profile, "stream": true, "input": question, "metadata": map[string]any{"model": model}})
	deadline := time.Now().Add(30 * time.Second)
	for {
		ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
		// One request and one reader per attempt: a request built once would
		// post an empty body from the second attempt on, its reader already
		// drained by the first.
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.ts.URL+"/v1/responses", bytes.NewReader(body))
		if err != nil {
			cancel()
			return nil, nil, err
		}
		req.Header.Set("Content-Type", "application/json")
		if sid != "" {
			req.Header.Set("X-Coddy-Session-ID", sid)
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			cancel()
			return nil, nil, err
		}
		if res.StatusCode == http.StatusOK {
			return res, cancel, nil
		}
		raw, _ := io.ReadAll(res.Body)
		_ = res.Body.Close()
		if res.StatusCode != http.StatusConflict || !strings.Contains(string(raw), "session busy") || time.Now().After(deadline) {
			cancel()
			return nil, nil, fmt.Errorf("POST /v1/responses: %d %s", res.StatusCode, raw)
		}
		cancel()
		time.Sleep(10 * time.Millisecond)
	}
}

// askIn is ask in the session sid, a new one when sid is empty.
func (s *acpWebState) askIn(sid, model, question string, onPermission func(sid string, payload string) error) (*acpChat, error) {
	if err := s.server(); err != nil {
		return nil, err
	}
	res, cancel, err := s.postTurn(sid, model, question)
	if err != nil {
		return nil, err
	}
	defer cancel()
	defer func() { _ = res.Body.Close() }()
	// The server returns the header only when creating the chat.
	if sid == "" {
		sid = res.Header.Get("X-Coddy-Session-ID")
	}
	chat := &acpChat{sid: sid, question: question, model: model, rows: map[string]*webToolRow{}}
	var all strings.Builder
	sc := bufio.NewScanner(res.Body)
	sc.Buffer(make([]byte, 1<<20), 16<<20)
	event := ""
	for sc.Scan() {
		line := sc.Text()
		all.WriteString(line + "\n")
		if v, ok := strings.CutPrefix(line, "event: "); ok {
			event = v
			continue
		}
		payload, ok := strings.CutPrefix(line, "data: ")
		if !ok {
			if line == "" {
				event = ""
			}
			continue
		}
		if payload == "[DONE]" {
			break
		}
		switch event {
		case "tool_call":
			id := gjson.Get(payload, "toolCallId").String()
			chat.rows[id] = &webToolRow{title: gjson.Get(payload, "title").String(), status: gjson.Get(payload, "status").String(), agentTool: gjson.Get(payload, "_meta.coddy.agentTool").Bool()}
		case "tool_call_update":
			if r := chat.rows[gjson.Get(payload, "toolCallId").String()]; r != nil {
				r.status = gjson.Get(payload, "status").String()
				if r.status != "in_progress" {
					if text := gjson.Get(payload, "content.0.content.text"); text.Exists() {
						r.output = text.String()
					}
				}
			}
		case "permission":
			chat.asked = append(chat.asked, gjson.Get(payload, "toolCall.title").String())
			chat.askedBodies = append(chat.askedBodies, gjson.Get(payload, "toolCall.content.0.content.text").String())
			if onPermission != nil {
				if err := onPermission(chat.sid, payload); err != nil {
					return nil, err
				}
			}
		case "":
			chat.text += gjson.Get(payload, "choices.0.delta.content").String()
			chat.reasoning += gjson.Get(payload, "choices.0.delta.reasoning_content").String()
		}
	}
	chat.body = all.String()
	if !strings.Contains(chat.body, "data: [DONE]") {
		return nil, fmt.Errorf("the stream did not end: %s", chat.body)
	}
	return chat, nil
}

func (s *acpWebState) chatAsks(model, question string) error {
	chat, err := s.ask(model, question, nil)
	if err != nil {
		return err
	}
	s.chat = chat
	return nil
}

func (s *acpWebState) chatAsksAndAllows(model, question string) error {
	return s.chatAsksAndAnswers(model, question, "allow")
}

func (s *acpWebState) chatAsksAndAllowsAlways(model, question string) error {
	return s.chatAsksAndAnswers(model, question, "allow_always")
}

// sameChatAsks sends the next message of the chat the scenario holds.
func (s *acpWebState) sameChatAsks(question string) error {
	if s.chat == nil {
		return fmt.Errorf("no chat to continue")
	}
	chat, err := s.askIn(s.chat.sid, s.chat.model, question, nil)
	if err != nil {
		// A failed turn keeps the chat the scenario holds: the sid it
		// continues is still the session's, and a step after this one reads it.
		return err
	}
	s.chat = chat
	return nil
}

// chatAsksAndAnswers answers every permission prompt of the chat with option
// through the permission route.
func (s *acpWebState) chatAsksAndAnswers(model, question, option string) error {
	chat, err := s.ask(model, question, func(sid, payload string) error {
		body, _ := json.Marshal(map[string]string{"toolCallId": gjson.Get(payload, "toolCall.toolCallId").String(), "optionId": option})
		req, err := http.NewRequest(http.MethodPost, s.ts.URL+"/coddy/sessions/"+sid+"/permission", bytes.NewReader(body))
		if err != nil {
			return err
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Coddy-Session-ID", sid)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			return err
		}
		_ = res.Body.Close()
		if res.StatusCode/100 != 2 {
			return fmt.Errorf("POST permission: %d", res.StatusCode)
		}
		return nil
	})
	if err != nil {
		return err
	}
	s.chat = chat
	return nil
}

func (s *acpWebState) chatsAtOnce(n int, modelA string, m int, modelB string) error {
	if err := s.server(); err != nil {
		return err
	}
	type result struct {
		chat *acpChat
		err  error
	}
	var questions [][2]string
	for _, spec := range []struct {
		model string
		n     int
	}{{modelA, n}, {modelB, m}} {
		for i := 1; i <= spec.n; i++ {
			questions = append(questions, [2]string{spec.model, fmt.Sprintf("question %d for %s", i, spec.model)})
		}
	}
	results := make(chan result, len(questions))
	for _, q := range questions {
		go func(model, question string) {
			chat, err := s.ask(model, question, nil)
			results <- result{chat, err}
		}(q[0], q[1])
	}
	for range questions {
		r := <-results
		if r.err != nil {
			return r.err
		}
		s.chats = append(s.chats, r.chat)
	}
	return nil
}

func (s *acpWebState) modelListOffers(list string) error {
	if err := s.server(); err != nil {
		return err
	}
	res, err := http.Get(s.ts.URL + "/v1/models")
	if err != nil {
		return err
	}
	raw, _ := io.ReadAll(res.Body)
	_ = res.Body.Close()
	for _, want := range strings.Split(list, ",") {
		want = strings.TrimSpace(want)
		if !gjson.GetBytes(raw, `data.#(id=="`+want+`")`).Exists() {
			return fmt.Errorf("GET /v1/models lacks %q: %s", want, raw)
		}
	}
	return nil
}

func (s *acpWebState) modelsRouteLists(list, row string) error {
	res, err := http.Post(s.ts.URL+"/coddy/providers/models", "application/json", strings.NewReader(`{"name":"`+row+`"}`))
	if err != nil {
		return err
	}
	raw, _ := io.ReadAll(res.Body)
	_ = res.Body.Close()
	var ids []string
	for _, m := range gjson.GetBytes(raw, "models.#.id").Array() {
		ids = append(ids, m.String())
	}
	var want []string
	for _, v := range strings.Split(list, ",") {
		want = append(want, strings.TrimSpace(v))
	}
	if strings.Join(ids, ", ") != strings.Join(want, ", ") {
		return fmt.Errorf("models of %s = %v, want %v (%s)", row, ids, want, raw)
	}
	return nil
}

func (s *acpWebState) streamCarries(want string) error {
	if !strings.HasPrefix(s.chat.text, want) {
		return fmt.Errorf("answer = %q, want it to open with %q", s.chat.text, want)
	}
	return nil
}

func (s *acpWebState) streamDrawsTool(title, firstLine string) error {
	if strings.Contains(s.chat.reasoning, title) {
		return fmt.Errorf("the agent's tool went into the reasoning: %q", s.chat.reasoning)
	}
	for _, r := range s.chat.rows {
		if r.title == title {
			if !r.agentTool || r.status != "completed" || !strings.HasPrefix(r.output, firstLine+"\n") || strings.Contains(r.output, "line 40") {
				return fmt.Errorf("row %q = %+v, want the agent's, completed, its first lines from %q", title, r, firstLine)
			}
			return nil
		}
	}
	return fmt.Errorf("the stream drew no row %q: %+v", title, s.chat.rows)
}

// get reads a route of the chat's session.
func (s *acpWebState) get(path string) ([]byte, error) {
	req, err := http.NewRequest(http.MethodGet, s.ts.URL+path, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("X-Coddy-Session-ID", s.chat.sid)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = res.Body.Close() }()
	raw, _ := io.ReadAll(res.Body)
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GET %s: %d %s", path, res.StatusCode, raw)
	}
	return raw, nil
}

func (s *acpWebState) reloadedDrawsTool(title, firstLine string) error {
	raw, err := s.get("/coddy/sessions/" + s.chat.sid + "/messages")
	if err != nil {
		return err
	}
	last := gjson.GetBytes(raw, "messages.#(role==\"assistant\")#|@reverse|0")
	if strings.Contains(last.Get("reasoning").String(), title) {
		return fmt.Errorf("the stored reasoning names the tool: %s", last.Raw)
	}
	tool := last.Get(`agent_tools.#(title=="` + title + `")`)
	if !tool.Exists() || tool.Get("status").String() != "completed" || !strings.HasPrefix(tool.Get("output").String(), firstLine+"\n") ||
		tool.Get("output_lines").Int() != 40 || tool.Get("kind").String() != "read" || tool.Get("input").String() != `{"file_path":"README.md"}` {
		return fmt.Errorf("stored answer = %s", last.Raw)
	}
	s.toolID = tool.Get("id").String()
	return nil
}

func (s *acpWebState) wholeOutputServed(title string) error {
	raw, err := s.get("/coddy/sessions/" + s.chat.sid + "/tool-calls/" + s.toolID)
	if err != nil {
		return err
	}
	if got := strings.TrimRight(gjson.GetBytes(raw, "result").String(), "\n"); got != webToolOutput {
		return fmt.Errorf("the whole output of %q = %q", title, got)
	}
	list, err := s.get("/coddy/sessions/" + s.chat.sid + "/tool-calls")
	if err != nil {
		return err
	}
	row := gjson.GetBytes(list, `toolCalls.#(toolCallId=="`+s.toolID+`")`)
	if row.Get("name").String() != title || row.Get("startedAt").String() == "" || row.Get("finishedAt").String() == "" {
		return fmt.Errorf("the tool-calls list row = %s", row.Raw)
	}
	return nil
}

func (s *acpWebState) streamAsked(title string) error {
	if len(s.chat.asked) != 1 || s.chat.asked[0] != title {
		return fmt.Errorf("permission events = %q, want one about %q", s.chat.asked, title)
	}
	return nil
}

func (s *acpWebState) streamShowsCommandScope() error {
	if len(s.chat.askedBodies) != 1 {
		return fmt.Errorf("permission bodies = %q", s.chat.askedBodies)
	}
	body := s.chat.askedBodies[0]
	for _, part := range []string{`ACP row "beta"`, "session directory ", "process directory ", `exact command "make build"`} {
		if !strings.Contains(body, part) {
			return fmt.Errorf("permission body %q lacks %q", body, part)
		}
	}
	return nil
}

func (s *acpWebState) streamAskedNothing() error {
	if len(s.chat.asked) != 0 {
		return fmt.Errorf("permission events = %q, want none", s.chat.asked)
	}
	return nil
}

func (s *acpWebState) answerHeardAllow() error {
	return s.answerHeard("ok")
}

func (s *acpWebState) answerHeardAlways() error {
	return s.answerHeard("always")
}

// answerHeard checks the option id the scripted agent says it was answered
// with: the line ends there, so "ok" is not found in another id.
func (s *acpWebState) answerHeard(option string) error {
	for _, line := range strings.Split(s.chat.text, "\n") {
		if strings.TrimSpace(line) == "permission: "+option {
			return nil
		}
	}
	return fmt.Errorf("answer = %q, want the agent to hear %q", s.chat.text, option)
}

func (s *acpWebState) everyChatOwnAnswer() error {
	if len(s.chats) == 0 {
		return fmt.Errorf("no chats")
	}
	for _, c := range s.chats {
		if !strings.HasPrefix(c.text, "echo: "+c.question) {
			return fmt.Errorf("chat asked %q answered %q", c.question, c.text)
		}
		if !strings.Contains(c.text, "barrier: ") || strings.Contains(c.text, "barrier: timeout") {
			return fmt.Errorf("chat asked %q did not meet the others: %q", c.question, c.text)
		}
	}
	return nil
}

func (s *acpWebState) subagentReportHolds(want string) error {
	if !strings.Contains(s.chat.body, want) {
		return fmt.Errorf("the stream holds no report with %q: %s", want, s.chat.body)
	}
	if !strings.Contains(s.chat.text, "The subagent reported back.") {
		return fmt.Errorf("the chat's own answer = %q", s.chat.text)
	}
	return nil
}

func (s *acpWebState) compactAgent(used int) error {
	s.row("alpha", acptest.Script{Turns: []acptest.Turn{
		{Echo: true, Updates: []map[string]any{
			{"sessionUpdate": "available_commands_update", "availableCommands": []any{map[string]string{"name": "compact", "description": "Summarize earlier turns"}}},
			{"sessionUpdate": "usage_update", "used": used, "size": 1000},
		}},
		{Text: []string{"agent compacted"}, Updates: []map[string]any{{"sessionUpdate": "usage_update", "used": 25, "size": 1000}}},
		{Echo: true},
	}}, "alpha/default")
	return nil
}

func (s *acpWebState) compactOrder() error {
	calls := acptest.Methods(acptest.ReadLog(s.t, s.logs["alpha"]), "session/prompt")
	if len(calls) != 3 {
		return fmt.Errorf("got %d prompts, want first, /compact, second", len(calls))
	}
	id := gjson.GetBytes(calls[0].Params, "sessionId").String()
	for i, want := range []string{"first", "/compact", "second"} {
		p := gjson.ParseBytes(calls[i].Params)
		if id == "" || p.Get("sessionId").String() != id || p.Get("prompt.0.text").String() != want || (i == 1 && p.Get("prompt.#").Int() != 1) {
			return fmt.Errorf("expected %q in session %q, got %s", want, id, calls[i].Params)
		}
	}
	return nil
}

func (s *acpWebState) planExit(plan string) error {
	s.profile = "plan"
	s.row("alpha", acptest.Script{Modes: []string{"default", "read"}, Turns: []acptest.Turn{{
		Permission: &acptest.Permission{Title: "ExitPlanMode", Kind: "switch_mode", Content: plan, Options: []acptest.Option{
			{ID: "yes", Kind: "allow_once"}, {ID: "no", Kind: "reject_once"},
		}}, Quiet: true, StopReason: "cancelled",
	}, {Echo: true}}}, "alpha/default")
	return nil
}

func (s *acpWebState) runSavedPlan(want string) error {
	before := acptest.ReadLog(s.t, s.logs["alpha"])
	firstModes := acptest.Methods(before, "session/set_config_option")
	if len(firstModes) != 1 || gjson.GetBytes(firstModes[0].Params, "configId").String() != "mode" || gjson.GetBytes(firstModes[0].Params, "value").String() != "read" {
		return fmt.Errorf("expected read mode before Run plan: %v", before)
	}
	var rejected bool
	for _, entry := range before {
		if gjson.GetBytes(entry.Result, "outcome.outcome").String() == "selected" && gjson.GetBytes(entry.Result, "outcome.optionId").String() == "no" {
			rejected = true
		}
	}
	if !rejected {
		return fmt.Errorf("plan exit was not rejected before Run plan: %v", before)
	}
	path := "/coddy/sessions/" + s.chat.sid + "/plans/plan"
	raw, err := s.get(path)
	if err != nil {
		return err
	}
	if !strings.Contains(string(raw), want) {
		return fmt.Errorf("missing plan in %s", raw)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	deadline := time.Now().Add(30 * time.Second)
	for {
		req, err := http.NewRequestWithContext(ctx, http.MethodPatch, s.ts.URL+path, strings.NewReader(`{"runPlan":true}`))
		if err != nil {
			return err
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Coddy-Session-ID", s.chat.sid)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			return err
		}
		body, readErr := io.ReadAll(res.Body)
		_ = res.Body.Close()
		if readErr != nil {
			return readErr
		}
		if res.StatusCode == http.StatusOK {
			break
		}
		if res.StatusCode != http.StatusConflict || !strings.Contains(string(body), "session busy") || time.Now().After(deadline) {
			return fmt.Errorf("run plan: %s %s", res.Status, body)
		}
		time.Sleep(10 * time.Millisecond)
	}
	log := acptest.ReadLog(s.t, s.logs["alpha"])
	calls := acptest.Methods(log, "session/prompt")
	modes := acptest.Methods(log, "session/set_config_option")
	if len(calls) != 2 || len(acptest.Methods(log, "session/new")) != 1 || len(modes) != 2 || gjson.GetBytes(modes[1].Params, "configId").String() != "mode" || gjson.GetBytes(modes[1].Params, "value").String() != "default" {
		return fmt.Errorf("expected one session and two prompts in read then default mode: %v", log)
	}
	var order []string
	for _, entry := range log {
		if entry.Method == "session/prompt" {
			order = append(order, "prompt")
		} else if entry.Method == "session/set_config_option" && gjson.GetBytes(entry.Params, "configId").String() == "mode" {
			order = append(order, gjson.GetBytes(entry.Params, "value").String())
		}
	}
	if strings.Join(order, ",") != "read,prompt,default,prompt" {
		return fmt.Errorf("mode and prompt order = %v", order)
	}
	if !strings.Contains(gjson.GetBytes(calls[1].Params, "prompt.#.text").String(), want) {
		return fmt.Errorf("Run plan did not send the saved document: %s", calls[1].Params)
	}
	return nil
}

func TestACPProviderWebFeature(t *testing.T) {
	suite := godog.TestSuite{
		Name: "acp_provider_web",
		ScenarioInitializer: func(sc *godog.ScenarioContext) {
			s := &acpWebState{t: t}
			sc.Before(func(ctx context.Context, _ *godog.Scenario) (context.Context, error) {
				return ctx, s.reset()
			})
			sc.After(func(ctx context.Context, _ *godog.Scenario, _ error) (context.Context, error) {
				s.close()
				return ctx, nil
			})
			sc.Step(`^a server whose acp rows "alpha" and "beta" run scripted agents$`, s.twoRows)
			sc.Step(`^a server whose acp rows "alpha" and "beta" run agents that answer only (\d+) prompts at once$`, s.twoRowsWithBarrier)
			sc.Step(`^a server whose acp row "([^"]*)" runs an agent that asks to "([^"]*)"$`, s.rowThatAsks)
			sc.Step(`^a server whose acp row "([^"]*)" runs an agent that asks to run "([^"]*)"$`, s.rowThatRuns)
			sc.Step(`^the chat's own model hands "([^"]*)" to a subagent on "([^"]*)"$`, s.handsToSubagent)
			sc.Step(`^a chat on "([^"]*)" asks "([^"]*)"$`, s.chatAsks)
			sc.Step(`^a chat on "([^"]*)" asks "([^"]*)" and the person allows the request$`, s.chatAsksAndAllows)
			sc.Step(`^a chat on "([^"]*)" asks "([^"]*)" and the person allows the request always$`, s.chatAsksAndAllowsAlways)
			sc.Step(`^the same chat asks "([^"]*)"$`, s.sameChatAsks)
			sc.Step(`^(\d+) chats on "([^"]*)" and (\d+) on "([^"]*)" ask at once$`, s.chatsAtOnce)
			sc.Step(`^the model list offers "([^"]*)"$`, s.modelListOffers)
			sc.Step(`^the models route lists "([^"]*)" for the row "([^"]*)"$`, s.modelsRouteLists)
			sc.Step(`^an ACP agent offering compact with (\d+) of 1000 tokens in use$`, s.compactAgent)
			sc.Step(`^the agent received a standalone compact between questions in one session$`, s.compactOrder)
			sc.Step(`^an ACP agent that asks to leave plan mode with "([^"]*)"$`, s.planExit)
			sc.Step(`^the chat runs the saved plan "([^"]*)" in the same ACP session$`, s.runSavedPlan)
			sc.Step(`^the stream carries the answer "([^"]*)"$`, s.streamCarries)
			sc.Step(`^the stream draws the agent's tool "([^"]*)" as a row with the output "([^"]*)"$`, s.streamDrawsTool)
			sc.Step(`^the reloaded chat draws the agent's tool "([^"]*)" with the output "([^"]*)" cut short$`, s.reloadedDrawsTool)
			sc.Step(`^the whole output of the agent's tool "([^"]*)" is served$`, s.wholeOutputServed)
			sc.Step(`^the stream asked about "([^"]*)"$`, s.streamAsked)
			sc.Step(`^the stream asked about nothing$`, s.streamAskedNothing)
			sc.Step(`^the permission shows its local command scope$`, s.streamShowsCommandScope)
			sc.Step(`^the chat's answer says the agent heard its allow option$`, s.answerHeardAllow)
			sc.Step(`^the chat's answer says the agent heard its always option$`, s.answerHeardAlways)
			sc.Step(`^every chat streams the answer to its own question$`, s.everyChatOwnAnswer)
			sc.Step(`^the subagent's report holds "([^"]*)"$`, s.subagentReportHolds)
		},
		Options: &godog.Options{Format: "pretty", Paths: []string{"../../features/acp_provider_web.feature"}, TestingT: t, Strict: true},
	}
	if suite.Run() != 0 {
		t.Fatal("acp_provider_web feature failed")
	}
}
