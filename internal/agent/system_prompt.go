package agent

import (
	"context"
	"strings"
	"time"

	"github.com/EvilFreelancer/coddy-agent/internal/acp"
	"github.com/EvilFreelancer/coddy-agent/internal/bgtask"
	"github.com/EvilFreelancer/coddy-agent/internal/extensions"
	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	"github.com/EvilFreelancer/coddy-agent/internal/prompts"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
	"github.com/EvilFreelancer/coddy-agent/internal/skills"
	"github.com/EvilFreelancer/coddy-agent/internal/tools"
	"github.com/EvilFreelancer/coddy-agent/internal/tools/todo"
)

func joinNonEmptyPromptBlocks(parts ...string) string {
	var b []string
	for _, p := range parts {
		if strings.TrimSpace(p) != "" {
			b = append(b, p)
		}
	}
	return strings.Join(b, "\n\n")
}

// loadSkillToolName is the tool the hint below sends the model to.
const loadSkillToolName = "load_skill"

// loadSkillHint tells the model it may pull a catalogued skill's full instructions
// into the turn on its own via the load_skill tool (model-driven auto-discovery).
const loadSkillHint = "When the user's request matches one of the slash commands above, call the `load_skill` tool with that command's name to load its full instructions before acting."

// buildSkillsPromptMarkdown merges the slash catalog and bodies of context-matched non-command skills.
// Slash-command bodies (invoked via /name) are NOT included here — they are injected directly into
// the user message by buildMessages so the LLM sees them close to the user's request.
// When autoDiscovery is set, the catalog is followed by loadSkillHint so the model knows it can
// fetch a matching skill's body itself instead of waiting for an explicit /name.
func buildSkillsPromptMarkdown(allLoaded []*skills.Skill, active []*skills.Skill, autoDiscovery bool) string {
	activeDedup := skills.DedupeSkillsByCanonicalName(active)
	skillSums := skills.ListSkills(allLoaded)
	catalogNameSet := make(map[string]struct{}, len(skillSums))
	for _, s := range skillSums {
		catalogNameSet[s.Name] = struct{}{}
	}

	// Active section: skill bodies for context-matched skills that are NOT slash commands.
	// Slash commands are listed in the catalog only; their bodies are injected into the user
	// message on explicit invocation so the LLM sees them as close to the request as possible.
	var activeForSection []*skills.Skill
	for _, sk := range activeDedup {
		n := skills.CanonicalCommandName(sk)
		if n != "" {
			if _, inCat := catalogNameSet[n]; inCat {
				continue
			}
		}
		activeForSection = append(activeForSection, sk)
	}

	catalog := skills.BuildSlashCatalogMarkdown(skillSums)
	if autoDiscovery && len(skillSums) > 0 {
		catalog = joinNonEmptyPromptBlocks(catalog, loadSkillHint)
	}
	section := skills.BuildSystemPromptSection(activeForSection)
	return joinNonEmptyPromptBlocks(catalog, section)
}

// loadSkillBody backs the model-driven load_skill tool: it returns a loaded
// skill's body by canonical command name plus every available command name for
// the current session cwd.
func (a *Agent) loadSkillBody(name string) (string, []string, bool) {
	idx := skills.SkillBySlashName(a.state.GetSkills())
	available := make([]string, 0, len(idx))
	for n := range idx {
		available = append(available, n)
	}
	if sk, ok := idx[strings.TrimSpace(name)]; ok {
		// A skill the model loads brings its model and reasoning level for
		// the rest of the turn, as one the operator invokes does.
		a.applySkillSettings(context.Background(), strings.TrimSpace(name), sk)
		return skillBodyForModel(sk, a.managedSkillsDir()), available, true
	}
	return "", available, false
}

// systemPromptBuild is a rendered system message plus what the turn still needs
// from it once it is frozen: the component blocks the context estimate
// subtracts and the tool definitions it described.
type systemPromptBuild struct {
	Mode          string
	Content       string
	DynamicSystem string
	RuntimeCWD    bool
	SkillsMD      string
	ToolsMD       string
	RulesMD       string
	ToolDefs      []llm.ToolDefinition
	// Clock is the wall clock this build was stamped with: the {{.UTCNow}} a
	// template may render and the reading the turn context block carries. It is
	// taken once per turn and reused by every step, so a step the lane re-issues
	// sends byte for byte the request that failed (react.go, lane replays)
	// rather than one that ticked a second forward.
	Clock time.Time
	// Volatile marks a template under prompts.dir that prints {{.UTCNow}} or
	// {{.TodoList}}. Such a message cannot be frozen for the turn - its own
	// conditionals have to keep matching the state - so the loop re-renders it
	// before every call, as it did for every template before, and sends no turn
	// context block: the template is already carrying what the block would say.
	Volatile bool
}

func (b *systemPromptBuild) message() llm.Message {
	return llm.Message{Role: llm.RoleSystem, Content: b.Content, DynamicSystem: b.DynamicSystem}
}

// buildSystemPrompt constructs the system prompt for the current mode and skills.
func (a *Agent) buildSystemPrompt(mode string, activeSkills []*skills.Skill, toolDefs []llm.ToolDefinition) string {
	return a.buildSystemPromptParts(mode, activeSkills, toolDefs).Content
}

// buildSystemPromptParts renders the system message for the turn. It is built
// once per turn and then frozen: a provider caches a request by its prefix, and
// the system message sits in front of the whole conversation, so rewriting it
// between the steps of a turn throws away the cached copy of everything behind
// it. What moves while the turn runs - the wall clock, the todo checklist -
// travels in the turn context block appended after the history instead
// (turn_context.go), and a rule a tool call activates rides in that call's
// result (rules_activation.go). So does the memory subagent's report, which
// moves between turns: a recall answers one message, and a report rendered here
// would make every turn's system message a new one and cost the cached copy of
// the whole conversation each time. The rules and instructions blocks do not
// move between turns either (standingParts).
func (a *Agent) buildSystemPromptParts(mode string, activeSkills []*skills.Skill, toolDefs []llm.ToolDefinition) *systemPromptBuild {
	tpl := a.promptTemplates()
	clock := a.now().UTC()
	if a.subagent != nil && strings.TrimSpace(a.subagent.PromptTemplate) != "" {
		return a.buildTemplatedChildPrompt(mode, toolDefs, clock)
	}
	// The session notes only: the memory subagent's report is per-turn text
	// and never enters the system message (see above).
	mem := formatSessionNotes(strings.TrimSpace(a.state.GetAgentMemory()))
	planCtx := ""
	if mode == "agent" {
		// Read, never taken. The turn it belongs to renders this prompt more
		// than once - a rebuild after a compaction, the continuation after a
		// permission prompt - and releasePlanContext hands it back when that
		// turn is really over (react.go).
		planCtx = a.state.PendingPlanContext()
	}
	discardedPlans := ""
	if mode == "plan" {
		discardedPlans = discardedPlansPromptBlock(a.state.DiscardedPlanSlugs())
	}
	// The hint to call load_skill is printed only when the toolset offers the
	// tool.
	skillsMD := buildSkillsPromptMarkdown(a.state.GetSkills(), activeSkills,
		a.cfg.Skills.AutoDiscoveryEnabled() && !a.toolsetHidesTool(loadSkillToolName) &&
			(a.subagent == nil || offersTool(toolDefs, loadSkillToolName)))
	toolsMD := tools.FormatDefinitionsForPrompt(toolDefs)
	standing := a.standingParts()
	rulesMD := joinNonEmptyPromptBlocks(standing.Docs, standing.Rules)
	data := prompts.TemplateData{
		CWD:            a.state.GetCWD(),
		Skills:         skillsMD,
		Rules:          rulesMD,
		Tools:          toolsMD,
		Memory:         mem,
		PlanContext:    planCtx,
		DiscardedPlans: discardedPlans,
		Instructions:   standing.User,
		Subagents:      a.subagentCatalogBlock(),
		SubagentRole:   a.subagentRoleBlock(),
		// The templates describe switch_model only to a turn that can call
		// it: a child never can, nor a configuration with nothing to switch.
		ModelSwitch: offersTool(toolDefs, tools.ToolSwitchModel),
		TodoTools:   offersTodoTools(toolDefs),
		// The same holds for the wake a finished background task starts:
		// promised only where one can happen (shell.WakeAvailable).
		BackgroundWake: a.subagent == nil && bgtask.Default().CanWake(),
		// The built-in templates no longer render this: a wall clock in the
		// system message breaks the provider's prefix cache on every request,
		// and the turn context block carries the clock instead. It stays
		// available to an operator's own prompts.dir template, at that cost.
		UTCNow: clock.Format(time.RFC3339),
	}
	var profile *PromptProfile
	if a.catalog != nil {
		profile = a.catalog.Profile
	}
	if profile != nil && mode == "agent" && tpl.Dir == "" {
		data.ReplaceAgent = profile.Inherit != nil && !*profile.Inherit
		data.OmitToolInstructions = data.ReplaceAgent
		if profile.IncludeToolInstructions != nil {
			data.OmitToolInstructions = !*profile.IncludeToolInstructions
		}
		if profile.IncludeSkills != nil && !*profile.IncludeSkills {
			skillsMD = ""
			data.Skills = ""
		}
		if data.OmitToolInstructions {
			data.Subagents = ""
		}
	}
	customPrompt, customInherit, customMode := extensions.ModePrompt(a.extensionHome(), mode)
	// Built-in templates carry the checklist in the turn context only.
	if tpl.Dir != "" || customMode {
		data.TodoList = checklistMarkdownFromPlan(a.state.GetPlan())
	}
	runtimeCWD := tpl.Dir == "" && (!customMode || customInherit)
	legacyWorktree := a.surfaceWorktreeRequested() && a.surfaceWorktreeApplies(a.gitWorkspaceContext())
	environment, hooks, surface, client := a.environment.PromptContext(), a.hookContextBlock(), a.surfaceBlock(), a.clientSystemBlock()
	render := func(runtime bool) string {
		data.RuntimeCWD = runtime && runtimeCWD
		full := a.renderWithDocuments(mode, tpl, standing, data)
		if customMode && customInherit {
			full = joinNonEmptyPromptBlocks(full, customPrompt)
		}
		if profile != nil {
			full = joinNonEmptyPromptBlocks(full, profile.System)
		}
		worktree := ""
		if !runtime && legacyWorktree {
			worktree = webUIWorktreePrompt
		}
		// Environment and hooks also apply to custom templates. The surface
		// and the client's append-mode system instructions follow the template.
		return prompts.WithIdentity(joinNonEmptyPromptBlocks(full, environment, hooks, surface, worktree, client))
	}
	full := render(false)
	var dynamicSystem string
	if runtimeCWD || legacyWorktree {
		dynamicSystem = render(true)
	}
	// Custom templates may still opt into the Markdown catalog. Categorize it
	// only when it was rendered; native definitions are counted separately.
	if !strings.Contains(full, toolsMD) {
		toolsMD = ""
	}
	build := &systemPromptBuild{
		Mode:          mode,
		Content:       full,
		DynamicSystem: dynamicSystem,
		RuntimeCWD:    runtimeCWD,
		SkillsMD:      skillsMD,
		ToolsMD:       toolsMD,
		// The context estimate counts the files of instructions.files with
		// the rules: they are instructions the operator wrote, and a rules
		// share that leaves them out reads as rules that were not loaded.
		RulesMD:  joinNonEmptyPromptBlocks(rulesMD, standing.User),
		ToolDefs: toolDefs,
		Clock:    clock,
		Volatile: modePromptVolatile(a.extensionHome(), mode, tpl, customPrompt, customInherit, customMode),
	}
	a.setDocumentKeys(standing.Keys)
	a.refreshContextBreakdown(build, "")
	return build
}

func modePromptVolatile(home, mode string, tpl prompts.Templates, source string, inherit, custom bool) bool {
	if custom && !inherit {
		return strings.Contains(source, ".UTCNow") || strings.Contains(source, ".TodoList")
	}
	if custom {
		mode = extensions.BaseMode(home, mode)
	}
	return prompts.RendersVolatile(mode, tpl)
}

// promptTemplates says where the session's mode templates are read from:
// prompts.dir resolved against the session's workspace (empty for the
// built-in templates) and the files prompts.agent_prompt, plan_prompt and
// ask_prompt name in it.
func (a *Agent) promptTemplates() prompts.Templates {
	p := &a.cfg.Prompts
	return prompts.Templates{
		Dir:   p.ResolvedDir(a.state.GetCWD()),
		Agent: p.AgentFile(),
		Plan:  p.PlanFile(),
		Ask:   p.AskFile(),
	}
}

// renderWithDocuments renders the template of mode and makes sure the
// AGENTS.md and DESIGN.md layers and the files of instructions.files reach the
// prompt whatever the template prints (issue #425). It looks at what was
// rendered rather than at the template's source, so a {{.Rules}} named in a
// comment or printed under a condition that is false does not count. Documents
// a template did not print where it was handed them go to its instructions
// slot, ahead of the user's files, and what neither slot printed is appended
// as one "## Project instructions" block right after the template, so the
// documents stay together and the user's files are always the last of them.
// A template that could not be rendered is replaced by the fallback prompt,
// and the documents, the always-on rules and the user's files all follow it.
// Every decision depends on the template and the generation's files only, so
// the system message is the same on every turn of a generation.
func (a *Agent) renderWithDocuments(mode string, tpl prompts.Templates, standing *session.RulesPrompt, data prompts.TemplateData) string {
	customPrompt, inherit, custom := extensions.ModePrompt(a.extensionHome(), mode)
	base := mode
	if custom || strings.Contains(mode, "/") {
		base = extensions.BaseMode(a.extensionHome(), mode)
	}
	render := func(d prompts.TemplateData) (string, bool) {
		if custom && !inherit {
			text, err := prompts.RenderSource(mode, customPrompt, d)
			return text, err == nil
		}
		return prompts.RenderChecked(base, tpl, d)
	}
	full, ok := render(data)
	if !ok {
		return joinNonEmptyPromptBlocks(full, standing.Docs, standing.Rules, instructionsBlock(standing.User))
	}
	if standing.Docs != "" && !strings.Contains(full, standing.Docs) {
		retry := data
		retry.Instructions = joinNonEmptyPromptBlocks(standing.Docs, standing.User)
		// Kept only when the documents now appear exactly once: a template
		// that prints {{.Rules}} behind {{if .Instructions}} would otherwise
		// print them through both slots, and the appended block below is the
		// better place for them.
		if again, ok := render(retry); ok && strings.Count(again, standing.Docs) == 1 {
			full = again
		}
	}
	var missing []string
	if standing.Docs != "" && !strings.Contains(full, standing.Docs) {
		missing = append(missing, standing.Docs)
	}
	if standing.User != "" && !strings.Contains(full, standing.User) {
		missing = append(missing, standing.User)
	}
	return joinNonEmptyPromptBlocks(full, instructionsBlock(strings.Join(missing, "\n\n")))
}

// instructionsBlock is body under the heading the built-in templates give the
// instructions, or nothing for an empty body.
func instructionsBlock(body string) string {
	if strings.TrimSpace(body) == "" {
		return ""
	}
	return "## Project instructions\n\n" + body
}

func offersTodoTools(defs []llm.ToolDefinition) bool {
	for _, name := range todo.AllCoddyTodoToolNames {
		if !offersTool(defs, name) {
			return false
		}
	}
	return true
}

// offersTool reports whether the turn's tool definitions include name.
func offersTool(defs []llm.ToolDefinition, name string) bool {
	for _, d := range defs {
		if d.Name == name {
			return true
		}
	}
	return false
}

// buildTemplatedChildPrompt renders the system prompt of a system child that
// carries a template of its own: the template with the working directory and
// an optional custom tool list, then the environment block, the hook
// context and the identity line as for every prompt. Skills, rules, project
// instructions, the subagent catalog and the session memory are not
// rendered: the child's task is not the workspace's, and a template that
// does not print them must not be handed them through the back door.
func (a *Agent) buildTemplatedChildPrompt(mode string, toolDefs []llm.ToolDefinition, clock time.Time) *systemPromptBuild {
	toolsMD := tools.FormatDefinitionsForPrompt(toolDefs)
	// The template frames the child itself, so the role slot carries the
	// role text alone: for the memory child, the operator's additional_prompt.
	full, err := prompts.RenderSource(a.subagent.Kind, a.subagent.PromptTemplate, prompts.TemplateData{
		CWD:          a.state.GetCWD(),
		Tools:        toolsMD,
		SubagentRole: strings.TrimSpace(a.subagent.Role),
		UTCNow:       clock.Format(time.RFC3339),
	})
	if err != nil {
		a.log.Warn("child prompt template failed to render; using the role alone", "kind", a.subagent.Kind, "error", err)
		full = a.subagentRoleBlock()
	}
	full = joinNonEmptyPromptBlocks(full, a.environment.PromptContext())
	full = joinNonEmptyPromptBlocks(full, a.hookContextBlock())
	full = prompts.WithIdentity(full)
	// Custom templates may still opt into the Markdown catalog. Categorize it
	// only when it was rendered; native definitions are counted separately.
	if !strings.Contains(full, toolsMD) {
		toolsMD = ""
	}
	build := &systemPromptBuild{
		Mode:     mode,
		Content:  full,
		ToolsMD:  toolsMD,
		ToolDefs: toolDefs,
		Clock:    clock,
	}
	a.refreshContextBreakdown(build, "")
	return build
}

// refreshContextBreakdown re-estimates the context UI from a frozen system
// prompt. The loop calls it every step, because the estimate is what
// auto-compaction reads and tool results grow between calls while the system
// message no longer moves. turnCtx is the block that will trail the history, so
// what the request actually costs is counted.
func (a *Agent) refreshContextBreakdown(build *systemPromptBuild, turnCtx string) {
	if build == nil {
		return
	}
	if _, ok := a.state.(rulesState); !ok {
		return
	}
	// The Conversation estimate mirrors what buildMessages sends: only the
	// LLM-visible window after the last compaction summary.
	sys := joinNonEmptyPromptBlocks(build.Content, turnCtx)
	msgs := a.prunedForLLM(session.MessagesForLLM(a.state.GetMessages()))
	a.setContextBreakdown(computeContextBreakdown(sys, build.SkillsMD, build.ToolsMD, build.RulesMD, msgs, a.modelReadsImages(), build.ToolDefs), false)
}

func discardedPlansPromptBlock(slugs []string) string {
	if len(slugs) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("### Discarded design plans\n\n")
	b.WriteString("The user discarded these plan files in the UI. Do **not** reuse their slugs or recycle their plan titles. ")
	b.WriteString("When you write a new design plan, pick a **fresh slug** and a **new name** until the user leaves plan mode.\n\n")
	for _, slug := range slugs {
		b.WriteString("- `")
		b.WriteString(slug)
		b.WriteString("`\n")
	}
	return strings.TrimSpace(b.String())
}

// checklistMarkdownFromPlan renders the session plan for embedding in prompts (trimmed checklist text).
func checklistMarkdownFromPlan(entries []acp.PlanEntry) string {
	return strings.TrimSpace(todo.FormatPlanMarkdown(entries))
}

// formatSessionNotes is the {{.Memory}} slot: the notes of this session, which
// move rarely. The memory subagent's report is not part of it.
func formatSessionNotes(sessionNotes string) string {
	if sessionNotes == "" {
		return ""
	}
	return "Session notes:\n" + sessionNotes
}
