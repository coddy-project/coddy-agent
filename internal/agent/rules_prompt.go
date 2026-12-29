package agent

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	"github.com/EvilFreelancer/coddy-agent/internal/rules"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
	"github.com/EvilFreelancer/coddy-agent/internal/skills"
)

// rulesState is implemented by session.State for rules prompt wiring.
type rulesState interface {
	GetCWD() string
	GetRulesCatalog() []*rules.Rule
	GetMessages() []llm.Message
	GetLastContextBreakdown() *session.ContextBreakdown
	SetLastContextBreakdown(*session.ContextBreakdown)
	CachedRulesPrompt(inputs string) (*session.RulesPrompt, uint64)
	StoreRulesPrompt(*session.RulesPrompt)
}

// standingParts returns the part of the system prompt that does not move
// while a rules generation lasts (issue #425): the AGENTS.md and DESIGN.md of
// the agent home, session folder and startup projects, in that order (Docs),
// the rules that always apply (Rules), the files of instructions.files after
// all of them (User), and the key of every file Docs and User carry (Keys),
// each file once. It is rendered once per generation and reused by every
// later turn, whatever template a turn runs on, so neither a rule that
// activates nor an AGENTS.md edited mid-session moves the system message the
// provider has cached; a compaction, a config reload, a workspace switch or a
// restart starts the next generation, which reads the files again. A rule
// scoped to paths and a nested AGENTS.md are never part of it: they arrive
// with the tool result or the message that brought their path into play
// (rules_activation.go, mentions.go), unless Keys already holds their file.
func (a *Agent) standingParts() *session.RulesPrompt {
	cwd, home := a.state.GetCWD(), a.cfg.Paths.Home
	group := a.workspaceGroup()
	grouped := rules.HasWorkspaceGroup(group)
	primaryName, displayGroup := rules.WorkspaceDisplayGroup(cwd, group)
	render := func() *session.RulesPrompt {
		st := rules.LoadWorkspaceStanding(home, cwd, session.ResolveInstructionFiles(a.cfg.Instructions.Files, cwd, home), group)
		// LoadStanding skips a file it cannot read without a word, which is
		// right for a workspace file this workspace does not carry and wrong
		// for one the operator named for every session: say so once per
		// generation, where the operator of the process looks.
		for _, u := range session.UnreadInstructionFiles(a.cfg.Instructions.Files, cwd, home) {
			a.log.Warn("instructions file not read",
				"entry", fmt.Sprintf("instructions.files[%d]", u.Index),
				"path", u.Path,
				"reason", u.Reason())
		}
		docs := rules.RenderDocs(st.Docs)
		if grouped {
			docs = joinNonEmptyPromptBlocks(a.renderWorkspaceGroup(cwd, group), docs)
		}
		return &session.RulesPrompt{
			Docs: docs,
			User: rules.RenderUserDocs(st.User),
			Keys: st.Keys,
		}
	}
	rs, ok := a.state.(rulesState)
	if !ok {
		return render()
	}
	// A configuration reloaded without a new generation - another agent home,
	// another instructions.files list - renders afresh; the files behind an
	// unchanged configuration are read once per generation.
	inputs := strings.Join(append([]string{home, cwd}, a.cfg.Instructions.Files...), "\x00")
	if grouped {
		groupJSON, _ := json.Marshal(group) // Group contains only strings and slices.
		inputs += fmt.Sprintf("\x00%s\x00%t\x00%t\x00%s", groupJSON, a.advertiseProjectSkills(), a.cfg.Rules.AutoDiscoverEnabled(), strings.Join(a.cfg.Rules.Systems, "\x00"))
	}
	cached, generation := rs.CachedRulesPrompt(inputs)
	if cached != nil {
		return cached
	}
	p := render()
	p.Generation, p.Inputs = generation, inputs
	always := rules.AlwaysOnRules(rs.GetRulesCatalog())
	if grouped {
		always = rules.QualifyProjectRules(primaryName, cwd, always)
		if a.cfg.Rules.AutoDiscoverEnabled() {
			systems := rules.ParseSystems(a.cfg.Rules.Systems)
			for _, folder := range displayGroup.Folders {
				for _, r := range rules.WorkspaceStartupRules(folder, systems) {
					key := rules.DocKey(r.FilePath)
					if !p.Keys[key] {
						p.Keys[key] = true
						always = append(always, r)
					}
				}
			}
		}
	}
	p.Rules = rules.RenderSection("## Active project rules", always)
	rs.StoreRulesPrompt(p)
	return p
}

// documentKeys are the keys of the documents the system prompt the model is
// reading carries: those of the build this turn froze, else those of the
// current generation, which the next build will carry. A tool call reads
// them, so a reload from another surface in the middle of the turn cannot
// make a nested document the frozen prompt already holds look new.
func (a *Agent) documentKeys() map[string]bool {
	a.docKeysMu.Lock()
	keys := a.docKeys
	a.docKeysMu.Unlock()
	if keys != nil {
		return keys
	}
	return a.standingParts().Keys
}

func (a *Agent) setDocumentKeys(keys map[string]bool) {
	if keys == nil {
		keys = map[string]bool{}
	}
	a.docKeysMu.Lock()
	a.docKeys = keys
	a.docKeysMu.Unlock()
}

// computeContextBreakdown estimates category sizes for the context UI.
// fullSystem is the rendered system message; tools/skills/rules are subtracted for SystemPrompt.
// readsImages says whether the pictures of the messages go out with them.
func computeContextBreakdown(
	fullSystem string,
	skillsMD, toolsMD, rulesMD string,
	messages []llm.Message,
	readsImages bool,
	toolDefs []llm.ToolDefinition,
) *session.ContextBreakdown {
	toolsMDTok := session.EstimateContextTokens(toolsMD)
	toolsTok := toolsMDTok
	rulesTok := session.EstimateContextTokens(rulesMD)
	skillsTok := session.EstimateContextTokens(skillsMD)
	var mcpTok int
	// Native definitions include names, descriptions and schemas independently
	// of the system message. A custom rendered catalog is additional context.
	for _, def := range toolDefs {
		encoded, err := json.Marshal(def)
		if err != nil {
			continue
		}
		if strings.Contains(def.Name, "__") {
			mcpTok += session.EstimateContextTokens(string(encoded))
		} else {
			toolsTok += session.EstimateContextTokens(string(encoded))
		}
	}
	convTok := conversationTokens(messages, readsImages)
	fullTok := session.EstimateContextTokens(fullSystem)
	sysTok := fullTok - toolsMDTok - rulesTok - skillsTok
	if sysTok < 0 {
		sysTok = 0
	}
	b := &session.ContextBreakdown{
		SystemPrompt:    sysTok,
		ToolDefinitions: toolsTok,
		Rules:           rulesTok,
		Skills:          skillsTok,
		MCP:             mcpTok,
		Subagents:       0,
		Conversation:    convTok,
	}
	b.Sum()
	return b
}

// conversationCounts counts the runes of the conversation as the provider
// reads it - each message's role and content, the rules a tool call brought
// in joined to its result - for the token estimates. It counts piece by
// piece instead of joining the text: the estimates run several times per
// model call over the whole history, and the joined copy was most of their
// cost. The counts are those of the joined text exactly.
func conversationCounts(msgs []llm.Message) (ascii, other int) {
	add := func(s string) {
		a, o := session.TextCounts(s)
		ascii += a
		other += o
	}
	for _, m := range msgs {
		if strings.TrimSpace(m.Content) == "" && m.Rules == "" {
			continue
		}
		add(string(m.Role))
		ascii += 2 // ":\n"
		if m.Rules != "" {
			add(joinToolRules(m.Content, m.Rules))
		} else {
			add(m.Content)
		}
		ascii += 2 // "\n\n"
	}
	return ascii, other
}

// FilterSkillsForContext wraps skills filter (unchanged semantics for skills only).
func FilterSkillsForContext(all []*skills.Skill, contextFiles []string) []*skills.Skill {
	return skills.FilterForContext(all, contextFiles)
}
