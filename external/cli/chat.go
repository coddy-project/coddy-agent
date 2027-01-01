//go:build cli

package cli

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/EvilFreelancer/coddy-agent/external/cli/tui"
	"github.com/EvilFreelancer/coddy-agent/internal/acp"
	"github.com/EvilFreelancer/coddy-agent/internal/extensions"
	"github.com/EvilFreelancer/coddy-agent/internal/tooling"
)

// userMessage renders one submitted prompt inside a full-width background box
// (pi UserMessageComponent: Box(1,1,userMessageBg) + text).
type userMessage struct {
	tui.Container
}

func newUserMessage(theme *tui.Theme, text string) *userMessage {
	u := &userMessage{}
	// One clear separator row keeps the box from sitting flush against the
	// block above it (pi spacing).
	u.AddChild(tui.NewSpacer(1))
	box := tui.NewBox(1, 1, theme.BgFn(roleUserMsgBg))
	box.AddChild(tui.NewText(theme.Fg(roleUserMsgText, tui.SanitizeText(text)), 0, 0, nil))
	u.AddChild(box)
	return u
}

// assistantMessage renders one assistant turn: optional thinking block plus
// streamed markdown (pi AssistantMessageComponent).
type assistantMessage struct {
	tui.Container

	theme    *tui.Theme
	mdTheme  tui.MarkdownTheme
	thinking *tui.Markdown
	answer   *tui.Markdown

	thinkingText  string
	answerText    string
	hideThinking  bool
	thinkingLabel *tui.Text
	// messageID is the message a patch stream claimed this block for, empty
	// while only chunks reached it. Patch streams of two message ids never
	// share a block: their patches are computed against different bases.
	messageID string
}

func newAssistantMessage(theme *tui.Theme, mdTheme tui.MarkdownTheme, hideThinking bool) *assistantMessage {
	return &assistantMessage{theme: theme, mdTheme: mdTheme, hideThinking: hideThinking}
}

// AppendThinking adds a reasoning delta.
func (a *assistantMessage) AppendThinking(delta string) {
	a.thinkingText += tui.SanitizeText(delta)
	a.rebuild()
}

// AppendText adds an answer delta.
func (a *assistantMessage) AppendText(delta string) {
	a.answerText += tui.SanitizeText(delta)
	a.rebuild()
}

func (a *assistantMessage) ApplyPatches(patches []acp.MessagePatch) error {
	text, err := extensions.ApplyMessagePatches(a.answerText, patches)
	if err != nil {
		return err
	}
	a.answerText = tui.SanitizeText(text)
	a.rebuild()
	return nil
}

// SetHideThinking collapses or expands the thinking block.
func (a *assistantMessage) SetHideThinking(hide bool) {
	a.hideThinking = hide
	a.rebuild()
}

// HasContent reports whether anything was streamed yet.
func (a *assistantMessage) HasContent() bool { return a.thinkingText != "" || a.answerText != "" }

func (a *assistantMessage) rebuild() {
	a.Clear()
	if a.thinkingText == "" && a.answerText == "" {
		return
	}
	// Separator row before the block: assistant text follows a user box or a
	// tool box and must not glue to it (pi spacing).
	a.AddChild(tui.NewSpacer(1))
	if a.thinkingText != "" {
		if a.hideThinking {
			if a.thinkingLabel == nil {
				a.thinkingLabel = tui.NewText(a.theme.Italic(a.theme.Fg(roleThinking, "Thinking...")), 1, 0, nil)
			}
			a.AddChild(a.thinkingLabel)
			a.AddChild(tui.NewSpacer(1))
		} else {
			think := tui.NewMarkdown("", 1, 0, a.mdTheme)
			think.SetText(a.theme.Italic(a.theme.Fg(roleThinking, a.thinkingText)))
			a.AddChild(think)
			a.AddChild(tui.NewSpacer(1))
		}
	}
	if a.answerText != "" {
		md := tui.NewMarkdown(a.answerText, 1, 0, a.mdTheme)
		a.AddChild(md)
	}
	a.thinking, a.answer = nil, nil
}

// collapsedPreviewLines is the client-side preview cap (pi shows 10 lines
// then the expand hint; the server already truncates previews at 19 lines).
// It also caps the delegated prompt of a spawn_agent box, and
// docs/surfaces/console.md quotes the number: move both with it.
const collapsedPreviewLines = 10

// toolBox renders one tool call: Spacer + Box whose background tracks the
// call status (pi ToolExecutionComponent).
type toolBox struct {
	tui.Container

	theme  *tui.Theme
	id     string
	name   string
	kind   string
	args   string
	status string // pending | in_progress | completed | failed | cancelled

	// spawn holds the parsed delegation of a spawn_agent call, and spawned
	// says the arguments were complete enough to read one. Kept on the box
	// because rebuild runs on every status, expand and argument update, and
	// a prompt is worth several kilobytes of JSON to re-parse each time.
	spawn                                 spawnAgentDetails
	spawned                               bool
	preview                               string
	fullText                              string
	expanded                              bool
	loadFailed                            bool
	box                                   *tui.Box
	loadFull                              func(id string) (string, bool)
	omitted                               int
	totalOut                              int
	hasResult                             bool
	inputSummary, inputPath, inputPreview string
	// inputArgs is the human-readable snapshot of the arguments of a
	// non-writing tool while they still stream (input_preview of the
	// toolInputProgress meta): the partial command, query or path, for the
	// operator to read before the call executes.
	inputArgs string
}

func newToolBox(theme *tui.Theme, id, name, kind string, loadFull func(id string) (string, bool)) *toolBox {
	tb := &toolBox{theme: theme, id: id, name: tui.SanitizeText(name), kind: kind, status: "pending", loadFull: loadFull}
	tb.rebuild()
	return tb
}

// SetArgs stores the completed argument JSON for the call.
func (t *toolBox) SetArgs(argsJSON string) {
	t.args = argsJSON
	t.inputSummary, t.inputPath, t.inputPreview, t.inputArgs = "", "", "", ""
	t.spawn, t.spawned = spawnAgentDetails{}, false
	if t.name == "spawn_agent" {
		t.spawn, t.spawned = parseSpawnAgentArgs(argsJSON)
	}
	t.rebuild()
}

// SetStatus updates the call status and optional preview text.
func (t *toolBox) SetStatus(status, preview string, omitted, total int) {
	t.status = status
	if status != "pending" {
		t.inputSummary, t.inputPath, t.inputPreview = "", "", ""
		t.inputArgs = ""
	}
	if preview != "" {
		t.preview = tui.SanitizeText(preview)
		t.hasResult = true
	}
	t.omitted = omitted
	t.totalOut = total
	t.rebuild()
}

// SetExpanded toggles full output (read from disk on first expand).
func (t *toolBox) SetExpanded(expanded bool) {
	t.expanded = expanded
	if expanded && t.finished() && t.fullText == "" && t.loadFull != nil {
		if full, ok := t.loadFull(t.id); ok {
			t.fullText = tui.SanitizeText(full)
		} else {
			t.loadFailed = true
		}
	}
	t.rebuild()
}

// Expanded reports the current expand state.
func (t *toolBox) Expanded() bool { return t.expanded }

// finished reports a call the manager has closed. Only then is there a result
// in sessions/<id>/tool_calls/ for an expand to fail to read.
func (t *toolBox) finished() bool {
	switch t.status {
	case "completed", "failed", "cancelled":
		return true
	}
	return false
}

func (t *toolBox) bgRole() string {
	switch t.status {
	case "completed":
		return roleToolOKBg
	case "failed", "cancelled":
		return roleToolErrBg
	default:
		return roleToolPendBg
	}
}

// title derives the display title from the tool name and streamed args
// (read/write show the path, run_command shows `$ command`, load_skill and
// spawn_agent name the skill and the subagent they pulled in, the
// documentation tools say what they do with the query or the page).
func (t *toolBox) title() string {
	if t.inputPath != "" {
		return t.name + " " + t.inputPath
	}
	var parsed map[string]interface{}
	arg := func(keys ...string) string {
		if parsed == nil {
			if err := json.Unmarshal([]byte(toolArgsBody(t.args)), &parsed); err != nil {
				parsed = map[string]interface{}{}
			}
		}
		for _, k := range keys {
			if v, ok := parsed[k].(string); ok && strings.TrimSpace(v) != "" {
				return strings.TrimSpace(v)
			}
		}
		return ""
	}
	switch t.name {
	case "run_command":
		if description := tooling.TaskDescription(arg("description")); description != "" {
			return t.theme.Bold(t.name) + " " + t.theme.Fg(roleAccent, titleField(description))
		}
		if cmd := arg("command"); cmd != "" {
			return t.theme.Bold("$ " + tui.SanitizeText(firstLine(cmd)))
		}
	case "ssh_run_command", "preview_server", "run_evals_tool":
		if description := tooling.TaskDescription(arg("description")); description != "" {
			return t.theme.Bold(t.name) + " " + t.theme.Fg(roleAccent, titleField(description))
		}
	case "read", "write", "edit", "apply_patch":
		if p := arg("path", "file_path", "filename"); p != "" {
			return t.theme.Bold(t.name) + " " + t.theme.Fg(roleAccent, tui.SanitizeText(p))
		}
	case "load_skill":
		// The catalog spells a command with a leading slash and a model may
		// copy it; the skill is the same either way.
		if name := strings.TrimPrefix(arg("name"), "/"); name != "" {
			return t.theme.Bold(t.name) + " " + t.theme.Fg(roleAccent, titleField(name))
		}
	case "coddy_docs_search", "coddy_docs_read":
		// The status phrase, not the id: looking up Coddy's own documentation is
		// a step the operator should read at a glance.
		title := t.theme.Bold(statusVerbForTool(t.name))
		key := "query"
		if t.name == "coddy_docs_read" {
			key = "page"
		}
		if target := arg(key); target != "" {
			title += " " + t.theme.Fg(roleAccent, titleField(target))
		}
		return title
	case "spawn_agent":
		if t.spawned {
			title := t.theme.Bold(t.name) + " " + t.theme.Fg(roleAccent, t.spawn.agent)
			if tail := t.spawn.titleTail(); tail != "" {
				title += t.theme.Fg(roleDim, tail)
			}
			return title
		}
	}
	// A tool an MCP server serves is not in any of Coddy's tables, and its
	// `server__tool` registry id names neither the server nor the action. The
	// server, the tool and whatever the call is about read as one phrase, the way
	// the documentation tools read as theirs.
	if phrase := mcpToolPhrase(t.name); phrase != "" {
		title := t.theme.Bold(phrase)
		if target := statusTargetFromArgs(t.name, t.args); target != "" {
			title += " " + t.theme.Fg(roleAccent, titleField(target))
		}
		return title
	}
	return t.theme.Bold(t.name)
}

// Longest name or task label a box title carries. Both come from the model
// and are bounded by nothing on the way in: an overlong one would push the
// title over several rows before the call has even run.
const maxTitleFieldChars = 60

// titleField prepares a model-supplied name for the one row a box title gets:
// control bytes out (SanitizeText keeps newlines, which would split the row),
// whitespace folded, length capped.
func titleField(value string) string {
	return truncateRunes(collapseSpaces(tui.SanitizeText(value)), maxTitleFieldChars)
}

// toolArgsBody is the argument JSON with the "Arguments:" label the manager
// sometimes puts in front of it removed.
func toolArgsBody(argsJSON string) string {
	raw := strings.TrimSpace(argsJSON)
	if rest, ok := cutArgumentsPrefix(raw); ok {
		raw = rest
	}
	return raw
}

// spawnAgentDetails is what a spawn_agent call says about the run it starts:
// which subagent took the task, what the task is called, the prompt the child
// received, and how the parent launched it. The SPA reads the same fields for
// its agent card (external/ui/src/ui/chat/spawnAgentDisplay.ts).
type spawnAgentDetails struct {
	agent       string
	description string
	prompt      string
	resume      bool
	background  bool
	timeout     int
}

// parseSpawnAgentArgs reads a delegation off the streamed arguments. It
// answers false for anything that is not yet a complete object naming an
// agent - arguments arrive in chunks, so most frames of a call are half a
// JSON document - and the box shows the plain tool name until then rather
// than a half-filled card. Within a parsed object every field is read
// leniently: a wrongly typed option must not cost the operator the agent
// name.
func parseSpawnAgentArgs(argsJSON string) (spawnAgentDetails, bool) {
	var args map[string]interface{}
	if err := json.Unmarshal([]byte(toolArgsBody(argsJSON)), &args); err != nil {
		return spawnAgentDetails{}, false
	}
	agent := strings.TrimSpace(stringArg(args, "agent"))
	if agent == "" {
		return spawnAgentDetails{}, false
	}
	details := spawnAgentDetails{
		agent:       titleField(agent),
		description: titleField(tooling.TaskDescription(stringArg(args, "description"))),
		prompt:      tui.SanitizeText(strings.TrimRight(stringArg(args, "prompt"), "\n")),
		resume:      strings.TrimSpace(stringArg(args, "resume")) != "",
	}
	if background, ok := args["background"].(bool); ok {
		details.background = background
	}
	if timeout, ok := args["timeout_seconds"].(float64); ok && timeout > 0 {
		details.timeout = int(timeout)
	}
	return details, true
}

// titleTail is what follows the subagent on the title row: the requested
// resume indicator, task label, then other options, each behind the same
// separator. A foreground run on the configured timeout with no description
// sets none of them and the row ends at the agent.
func (d spawnAgentDetails) titleTail() string {
	var parts []string
	if d.resume {
		parts = append(parts, "resume")
	}
	if d.description != "" {
		parts = append(parts, d.description)
	}
	if d.background {
		parts = append(parts, "background")
	}
	if d.timeout > 0 {
		parts = append(parts, "timeout "+itoa(d.timeout)+"s")
	}
	if len(parts) == 0 {
		return ""
	}
	return " · " + strings.Join(parts, " · ")
}

// Longest delegated prompt a collapsed spawn_agent box shows. The prompt is
// one argument rather than a result preview, so the ten-line cap alone does
// not bound it: a single paragraph wraps over the whole transcript.
const collapsedPromptChars = 600

// truncatePrompt cuts a delegated prompt down to what a collapsed box shows -
// at most maxLines source lines and maxChars characters, whichever comes
// first - and reports whether anything was dropped. The line count is of the
// prompt as written, not of the rows it wraps to; the character cap is what
// bounds the height of a prompt written as one paragraph.
func truncatePrompt(prompt string, maxLines, maxChars int) (string, bool) {
	cut := false
	lines := strings.Split(prompt, "\n")
	if len(lines) > maxLines {
		lines, cut = lines[:maxLines], true
	}
	text := strings.Join(lines, "\n")
	if runes := []rune(text); len(runes) > maxChars {
		text, cut = strings.TrimRight(string(runes[:maxChars]), " \t\n"), true
	}
	return text, cut
}

func firstLine(s string) string {
	if idx := strings.IndexByte(s, '\n'); idx >= 0 {
		return s[:idx] + " ..."
	}
	return s
}

// questionPromptText is the one field of a question argument the transcript
// needs: what the operator was asked.
type questionPromptText struct {
	Question string `json:"question"`
}

// questionReadout turns the question tool's JSON answer into the question and
// answer pairs the operator saw, so the transcript carries the decision rather
// than `{"answers":[["..."]]}`. The SPA timeline reads the same result the same
// way (external/ui/src/ui/chat/questionToolDisplay.ts). Returns "" when the
// text is not a question result, leaving every other body untouched.
func questionReadout(argsJSON, resultJSON string) string {
	// A raw message tells an absent key (not a question result) from the null
	// list a dismissed question answers with.
	var result struct {
		Answers json.RawMessage `json:"answers"`
	}
	if err := json.Unmarshal([]byte(strings.TrimSpace(resultJSON)), &result); err != nil || len(result.Answers) == 0 {
		return ""
	}
	var answers [][]string
	if err := json.Unmarshal(result.Answers, &answers); err != nil {
		return ""
	}
	questions := questionTexts(argsJSON)
	rows := max(len(questions), len(answers))
	if rows == 0 {
		return "→ (no answer)"
	}
	var b strings.Builder
	for i := 0; i < rows; i++ {
		if b.Len() > 0 {
			b.WriteString("\n\n")
		}
		if i < len(questions) && questions[i] != "" {
			b.WriteString(questions[i] + "\n")
		}
		answer := ""
		if i < len(answers) {
			var picked []string
			for _, one := range answers[i] {
				if collapsed := collapseSpaces(one); collapsed != "" {
					picked = append(picked, collapsed)
				}
			}
			answer = strings.Join(picked, ", ")
		}
		if answer == "" {
			answer = "(no answer)"
		}
		b.WriteString("→ " + answer)
	}
	return b.String()
}

// questionTexts reads the question prompts out of the call arguments. It
// tolerates the shapes the tool itself accepts (the array, a single object,
// and either of them encoded inside a JSON string), and answers nil when the
// arguments never arrived or say something else.
func questionTexts(argsJSON string) []string {
	raw := strings.TrimSpace(argsJSON)
	if rest, ok := cutArgumentsPrefix(raw); ok {
		raw = rest
	}
	var args struct {
		Questions json.RawMessage `json:"questions"`
	}
	if err := json.Unmarshal([]byte(raw), &args); err != nil {
		return nil
	}
	raw = strings.TrimSpace(string(args.Questions))
	if strings.HasPrefix(raw, `"`) {
		var inner string
		if err := json.Unmarshal([]byte(raw), &inner); err != nil {
			return nil
		}
		raw = strings.TrimSpace(inner)
	}
	var prompts []questionPromptText
	if err := json.Unmarshal([]byte(raw), &prompts); err != nil {
		var one questionPromptText
		if err := json.Unmarshal([]byte(raw), &one); err != nil {
			return nil
		}
		prompts = []questionPromptText{one}
	}
	texts := make([]string, 0, len(prompts))
	for _, p := range prompts {
		texts = append(texts, collapseSpaces(p.Question))
	}
	return texts
}

// collapseSpaces folds every whitespace run into one space.
func collapseSpaces(s string) string { return strings.Join(strings.Fields(s), " ") }

func (t *toolBox) rebuild() {
	t.Clear()
	t.AddChild(tui.NewSpacer(1))
	box := tui.NewBox(1, 1, t.theme.BgFn(t.bgRole()))
	box.AddChild(tui.NewText(t.theme.Fg(roleToolTitle, t.title()), 0, 0, nil))
	if t.status == "cancelled" {
		box.AddChild(tui.NewText(t.theme.Fg(roleError, "cancelled"), 0, 0, nil))
	}
	t.addDelegation(box)
	t.addDescribedToolInput(box)
	if t.inputSummary != "" {
		box.AddChild(tui.NewText(t.theme.Fg(roleDim, t.inputSummary), 0, 0, nil))
	}
	if t.inputArgs != "" {
		box.AddChild(tui.NewText(t.theme.Fg(roleDim, t.inputArgs), 0, 0, nil))
	}
	body := t.preview
	if t.expanded && t.inputSummary != "" {
		body = t.inputPreview
	}
	if t.expanded && t.fullText != "" {
		body = t.fullText
	}
	if t.name == "question" {
		if readout := questionReadout(t.args, body); readout != "" {
			body = tui.SanitizeText(readout)
		}
	}
	// Only a finished call has a persisted result; a running one has nothing
	// to fail to load, and expanding it asks for the arguments anyway.
	if t.expanded && t.loadFailed && t.finished() {
		box.AddChild(tui.NewText(t.theme.Fg(roleDim, "full output unavailable (tool_calls result missing)"), 0, 0, nil))
	}
	if body != "" {
		lines := strings.Split(body, "\n")
		shown := lines
		hiddenCount := t.omitted
		if !t.expanded && len(lines) > collapsedPreviewLines {
			shown = lines[:collapsedPreviewLines]
			hiddenCount += len(lines) - collapsedPreviewLines
		}
		box.AddChild(tui.NewSpacer(1))
		box.AddChild(tui.NewText(t.theme.Fg(roleToolOutput, strings.Join(shown, "\n")), 0, 0, nil))
		if !t.expanded && (hiddenCount > 0 || len(lines) > collapsedPreviewLines) {
			hint := "... (ctrl+o to expand)"
			if hiddenCount > 0 {
				hint = "... (" + itoa(hiddenCount) + " more lines, ctrl+o to expand)"
			}
			box.AddChild(tui.NewText(t.theme.Fg(roleDim, hint), 0, 0, nil))
		}
	}
	t.box = box
	t.AddChild(box)
}

func (t *toolBox) addDescribedToolInput(box *tui.Box) {
	var keys []string
	switch t.name {
	case "run_command":
		keys = []string{"command"}
	case "ssh_run_command":
		keys = []string{"host", "command"}
	case "preview_server":
		keys = []string{"path"}
	case "run_evals_tool":
		keys = []string{"code"}
	default:
		return
	}
	var args map[string]interface{}
	if json.Unmarshal([]byte(toolArgsBody(t.args)), &args) != nil || tooling.TaskDescription(stringArg(args, "description")) == "" {
		return
	}
	for _, key := range keys {
		if value := stringArg(args, key); strings.TrimSpace(value) != "" {
			value = tui.SanitizeText(value)
			cut := false
			if !t.expanded {
				value, cut = truncatePrompt(value, collapsedPreviewLines, collapsedPromptChars)
			}
			box.AddChild(tui.NewText(t.theme.Fg(roleDim, key+": "+value), 0, 0, nil))
			if cut {
				box.AddChild(tui.NewText(t.theme.Fg(roleDim, "... (ctrl+o for the whole prompt)"), 0, 0, nil))
			}
		}
	}
}

// addDelegation writes what a spawn_agent call handed to its child: the prompt
// itself, under a title row that already names the subagent, the task and the
// options the run was launched with. A delegated turn happens out of sight, so
// without this the operator watches a box that says only that some subagent is
// busy. The child's report arrives later as the box body, which puts the task
// and the answer in one block. Collapsed, a long prompt is cut and ctrl+o
// shows the whole of it.
func (t *toolBox) addDelegation(box *tui.Box) {
	if !t.spawned || t.spawn.prompt == "" {
		return
	}
	prompt, cut := t.spawn.prompt, false
	if !t.expanded {
		prompt, cut = truncatePrompt(prompt, collapsedPreviewLines, collapsedPromptChars)
	}
	box.AddChild(tui.NewSpacer(1))
	// Italic dim is what the transcript already uses for text that is not the
	// answer, so the prompt does not read as the child's report.
	box.AddChild(tui.NewText(t.theme.Italic(t.theme.Fg(roleDim, prompt)), 0, 0, nil))
	if cut {
		box.AddChild(tui.NewText(t.theme.Fg(roleDim, "... (ctrl+o for the whole prompt)"), 0, 0, nil))
	}
}

// droppedAmount renders a byte count the way the block reports it: whole
// kibibytes once there are any, plain bytes below that, never a rounded "0".
func droppedAmount(n int64) string {
	if n < 1024 {
		return itoa(int(n)) + " bytes"
	}
	return itoa(int(n/1024)) + " KiB"
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var b [20]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		b[i] = '-'
	}
	return string(b[i:])
}

// shellBox renders one command the operator started with the `!!` prefix: the
// command line in the bash-mode color, its output, and the exit status. It is
// deliberately not a tool box - nothing here is persisted, so the full capture
// lives in memory instead of in `sessions/<id>/tool_calls/`.
type shellBox struct {
	tui.Container

	theme    *tui.Theme
	command  string
	output   string
	dropped  int64
	expanded bool
	done     bool
	// stopAsked records that the operator asked for this run to end. It is
	// pinned on the block, not read off console state when the command
	// finishes: by then the console may have moved on.
	stopAsked bool
	// released records that the console gave up waiting for a command that
	// would not die, so the block stops advertising a key that no longer acts.
	released bool
	exitCode int
	err      error
}

func newShellBox(theme *tui.Theme, command string) *shellBox {
	b := &shellBox{theme: theme, command: tui.SanitizeText(command), exitCode: -1}
	b.rebuild()
	return b
}

// SetOutput replaces the captured output; dropped counts the bytes that fell
// off the front of the capture because the command printed more than the
// runner keeps.
func (b *shellBox) SetOutput(text string, dropped int64) {
	b.output = tui.SanitizeText(text)
	b.dropped = dropped
	b.rebuild()
}

// Finish closes the block with an exit code; err is set when the command could
// not be started at all.
func (b *shellBox) Finish(exitCode int, err error) {
	b.done, b.exitCode, b.err = true, exitCode, err
	b.rebuild()
}

// RequestStop records that the operator asked this command to end, so the
// finished block can tell a kill it asked for from a signal it did not.
func (b *shellBox) RequestStop() {
	b.stopAsked = true
	b.rebuild()
}

// Release marks a run the console stopped waiting for. The command may still
// be alive; if it ever exits, the block completes as usual.
func (b *shellBox) Release() {
	b.released = true
	b.rebuild()
}

// SetExpanded switches between the output tail and the full capture.
func (b *shellBox) SetExpanded(expanded bool) {
	b.expanded = expanded
	b.rebuild()
}

func (b *shellBox) bgRole() string {
	switch {
	case !b.done:
		return roleToolPendBg
	case b.err == nil && !b.stoppedByOperator() && b.exitCode == 0:
		return roleToolOKBg
	default:
		return roleToolErrBg
	}
}

// body returns the visible output plus how many leading lines it hides. The
// collapsed view keeps the tail, because that is where a command's verdict
// sits (a tool box shows the head: the model reads the whole result anyway).
func (b *shellBox) body() (text string, hidden int) {
	trimmed := strings.TrimRight(b.output, "\n")
	if trimmed == "" {
		return "", 0
	}
	lines := strings.Split(trimmed, "\n")
	if b.expanded || len(lines) <= collapsedPreviewLines {
		return trimmed, 0
	}
	cut := len(lines) - collapsedPreviewLines
	return strings.Join(lines[cut:], "\n"), cut
}

// status is the closing row: progress while the command runs, the failure
// otherwise. A clean exit says nothing - the green background already does.
func (b *shellBox) status() (text, role string) {
	switch {
	case !b.done && b.released:
		return "left running (the console stopped waiting for it)", roleWarning
	case !b.done && b.stopAsked:
		return "stopping (escape again to leave it)", roleWarning
	case !b.done:
		return "running (escape to stop)", roleDim
	case b.err != nil:
		return "command failed: " + tui.SanitizeText(b.err.Error()), roleError
	case b.stoppedByOperator():
		return "stopped", roleError
	case b.exitCode < 0:
		// Killed by a signal nobody here asked for (a command that kills
		// itself, the OOM killer, an outside kill).
		return "terminated", roleError
	case b.exitCode > 0:
		return "exit " + itoa(b.exitCode), roleError
	default:
		return "", roleDim
	}
}

// stoppedByOperator reports a run the operator ended. A clean exit still reads
// as one: the command finished in the window between the key and the kill, and
// calling that a cancellation would be a lie (unix reports -1 for a signal,
// Windows usually 1 after taskkill, so the code alone cannot say).
func (b *shellBox) stoppedByOperator() bool {
	return b.stopAsked && b.exitCode != 0
}

func (b *shellBox) rebuild() {
	b.Clear()
	b.AddChild(tui.NewSpacer(1))
	box := tui.NewBox(1, 1, b.theme.BgFn(b.bgRole()))
	box.AddChild(tui.NewText(b.theme.Bold(b.theme.Fg(roleBashMode, "$ "+b.command)), 0, 0, nil))
	if b.dropped > 0 {
		box.AddChild(tui.NewText(b.theme.Fg(roleDim, "... ("+droppedAmount(b.dropped)+" of earlier output dropped)"), 0, 0, nil))
	}
	if body, hidden := b.body(); body != "" {
		box.AddChild(tui.NewSpacer(1))
		box.AddChild(tui.NewText(b.theme.Fg(roleToolOutput, body), 0, 0, nil))
		if hidden > 0 {
			box.AddChild(tui.NewText(b.theme.Fg(roleDim, "... ("+itoa(hidden)+" earlier lines, ctrl+o to expand)"), 0, 0, nil))
		}
	}
	if text, role := b.status(); text != "" {
		box.AddChild(tui.NewText(b.theme.Fg(role, text), 0, 0, nil))
	}
	b.AddChild(box)
}

// statusLine is one dim status row appended to the transcript (pi showStatus).
type statusLine struct{ *tui.Text }

func newStatusLine(theme *tui.Theme, role, msg string) *statusLine {
	return &statusLine{tui.NewText(theme.Fg(role, tui.SanitizeText(msg)), 1, 0, nil)}
}

// planWidget renders the current plan/todo entries above the editor
// (pi plan-mode widget style).
type planWidget struct {
	tui.Container
	theme   *tui.Theme
	entries []planEntry
}

type planEntry struct {
	content string
	status  string
}

func newPlanWidget(theme *tui.Theme) *planWidget { return &planWidget{theme: theme} }

// SetEntries replaces the plan entries.
func (p *planWidget) SetEntries(entries []planEntry) {
	p.entries = entries
	p.Clear()
	if len(entries) == 0 {
		return
	}
	var lines []string
	for _, e := range entries {
		content := tui.SanitizeText(e.content)
		switch e.status {
		case "completed":
			lines = append(lines, p.theme.Fg(roleSuccess, "✓ ")+p.theme.Fg(roleMuted, content))
		case "in_progress":
			lines = append(lines, p.theme.Fg(roleAccent, "◐ ")+content)
		case "failed":
			lines = append(lines, p.theme.Fg(roleError, "✗ ")+content)
		default:
			lines = append(lines, p.theme.Fg(roleDim, "○ ")+content)
		}
	}
	p.AddChild(tui.NewText(strings.Join(lines, "\n"), 1, 0, nil))
}

// SetInputProgress shows a draft without treating it as executable arguments or output.
func (t *toolBox) SetInputProgress(path, preview string, bytes, lines, arguments int) {
	t.inputPath = tui.SanitizeText(path)
	t.inputPreview = tui.SanitizeText(preview)
	t.inputSummary = fmt.Sprintf("Generating · %d bytes · %d lines · %d argument bytes · ctrl+o draft", bytes, lines, arguments)
	t.rebuild()
}

// SetInputArgsPreview shows the human-readable snapshot of a non-writing
// tool's arguments as they stream - the partial command, query or path -
// replacing whatever frame of it the box already shows. Display-only: the
// completed argument JSON still arrives with the in_progress update.
func (t *toolBox) SetInputArgsPreview(preview string) {
	t.inputArgs = tui.SanitizeText(preview)
	t.rebuild()
}

func isWritingTool(name string) bool {
	return name == "write" || name == "edit" || name == "apply_patch"
}
