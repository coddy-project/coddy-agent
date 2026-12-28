package session

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/EvilFreelancer/coddy-agent/internal/acp"
	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/extensions"
	"github.com/EvilFreelancer/coddy-agent/internal/llm"
)

// SettingsChange is one change of a session's settings, whichever surface
// asked for it. A nil field is left alone.
type SettingsChange struct {
	Model *string
	// Reasoning is a level the model offers, "off" where its provider can
	// turn thinking off, or "default" (or "") for the model's default level.
	Reasoning      *string
	ServiceTier    *string
	Mode           *string
	PermissionMode *string
	// Toolset is a toolsets[] preset by name, or "default" for none.
	Toolset *string
	// Turns > 0 changes the named settings for that many operator turns
	// instead of for the session (--once is 1, --count=N is N).
	Turns int
	// Source names who asked, for the log line: console, web, acp, telegram,
	// remote, command, permission_dialog, or for a change the agent made
	// itself SettingsSourceModel or SettingsSourceSkill followed by the
	// skill's name.
	Source string
	// SessionOnly keeps a permission mode change to its session: the mode new
	// sessions start in stays the operator's last choice. Set for a turn a
	// messenger user who is not the bot's admin started, and for the
	// console's --permission-mode launch flag.
	SessionOnly bool
}

// The sources of a change the agent made itself: the model's switch_model
// call and the frontmatter of a skill ("skill:<name>").
const (
	SettingsSourceModel = "model"
	SettingsSourceSkill = "skill:"
)

// Empty reports whether the change names no setting at all.
func (c SettingsChange) Empty() bool {
	return c.Model == nil && c.Reasoning == nil && c.ServiceTier == nil && c.Toolset == nil && c.Mode == nil && c.PermissionMode == nil
}

// ByAgent reports whether the agent made the change itself rather than the
// operator. Only such a change is noted in the transcript: what the operator
// picks - a selector, a command, the permission dialog, the options a console
// or `coddy -p` starts a session with - is on the selectors and the footer of
// every surface already, and a line saying it again is noise.
func (c SettingsChange) ByAgent() bool {
	return c.Source == SettingsSourceModel || strings.HasPrefix(c.Source, SettingsSourceSkill)
}

// settingsVersionSeq numbers settings snapshots across the process, the way
// the message queue numbers its changes: a session rebuilt from disk never
// reuses a version a client has already seen.
var settingsVersionSeq atomic.Uint64

// settingsObservers is the manager's registry of settings observers.
type settingsObservers struct {
	mu  sync.Mutex
	seq int
	fns map[int]func(acp.SessionSettingsUpdate)
}

// AddSessionSettingsObserver registers fn for every change of any session's
// settings and returns the function that removes it again. The HTTP server
// puts the change on GET /coddy/events, so a browser that is not reading the
// turn's stream - a second tab, an idle one - still mirrors it.
//
// fn runs on the goroutine that made the change and MUST NOT block.
func (m *Manager) AddSessionSettingsObserver(fn func(acp.SessionSettingsUpdate)) (remove func()) {
	if fn == nil {
		return func() {}
	}
	o := &m.settingsObs
	o.mu.Lock()
	if o.fns == nil {
		o.fns = make(map[int]func(acp.SessionSettingsUpdate))
	}
	o.seq++
	id := o.seq
	o.fns[id] = fn
	o.mu.Unlock()
	var once sync.Once
	return func() {
		once.Do(func() {
			o.mu.Lock()
			delete(o.fns, id)
			o.mu.Unlock()
		})
	}
}

// SessionSettings returns the settings snapshot of a live session.
func (m *Manager) SessionSettings(sessionID string) (acp.SessionSettings, error) {
	st := m.getSession(strings.TrimSpace(sessionID))
	if st == nil {
		return acp.SessionSettings{}, fmt.Errorf("session not found: %s", sessionID)
	}
	return m.settingsSnapshot(sessionID, st), nil
}

// settingsSnapshot reads the session's settings in one pass. The version is
// taken last, so a snapshot never carries a version newer than its values.
func (m *Manager) settingsSnapshot(sessionID string, st *State) acp.SessionSettings {
	cfg := m.activeCfg()
	out := acp.SessionSettings{
		SessionID:                sessionID,
		Model:                    st.SessionModelID(cfg),
		Mode:                     st.GetMode(),
		PermissionMode:           st.GetPermissionMode(),
		ConfiguredPermissionMode: config.PermModeAsk,
		Overrides:                st.TurnOverrides(),
	}
	if out.Mode == "" {
		out.Mode = string(ModeAgent)
	}
	// What a new session would start in: the mode chosen last (#512).
	out.ConfiguredPermissionMode = m.DefaultPermissionMode()
	if cfg != nil {
		out.ServiceTier = st.SessionServiceTier(cfg)
		out.ServiceTierChoices = llm.ModelServiceTierChoices(cfg, out.Model)
		out.Reasoning = st.SessionReasoning(cfg)
		out.ReasoningChoices = cfg.ReasoningChoicesFor(cfg.FindModelEntry(out.Model))
		// No presets, no choice: a surface then shows no toolset selector.
		if names := cfg.ToolsetNames(); len(names) > 0 {
			out.Toolset = st.SessionToolset(cfg)
			out.ToolsetChoices = append(names, config.ToolsetDefault)
		}
	}
	if out.PermissionMode == "" {
		out.PermissionMode = out.ConfiguredPermissionMode
	}
	out.Version = settingsVersionSeq.Add(1)
	return out
}

// PublishSessionSettings tells everyone watching the session what its
// settings are now: the running turn's sender (or the manager's own between
// turns), and every observer. notice says what the agent changed; empty for a
// resend and for a change the operator made.
func (m *Manager) PublishSessionSettings(sessionID string, st *State, notice, source string) acp.SessionSettings {
	snap := m.settingsSnapshot(sessionID, st)
	update := acp.SessionSettingsUpdate{
		SessionUpdate: acp.UpdateTypeSessionSettings,
		Settings:      snap,
		Notice:        notice,
		Source:        source,
	}
	st.publishedSettings.Store(snap.Version)
	m.readSettingsWindows(st, snap)
	sender := st.TurnSender()
	if sender == nil {
		sender = m.server
	}
	if sender != nil {
		// A client that renders the standard notice gets the line on its own
		// after the settings it describes, and an empty field: one line, not
		// the same line twice. Every other surface keeps the field.
		wire := update
		standard := notice != "" && sendsNotices(sender)
		if standard {
			wire.Notice = ""
		}
		_ = sender.SendSessionUpdate(sessionID, wire)
		if standard {
			sendNotice(sender, sessionID, acp.NoticeSeverityInfo, notice, "")
		}
	}
	o := &m.settingsObs
	o.mu.Lock()
	fns := make([]func(acp.SessionSettingsUpdate), 0, len(o.fns))
	for _, fn := range o.fns {
		fns = append(fns, fn)
	}
	o.mu.Unlock()
	for _, fn := range fns {
		fn(update)
	}
	return snap
}

// readSettingsWindows starts reading the context windows of the models a
// published snapshot names: the session's own, the running turn's and the ones
// armed for the next turns. Every change of a model is published, so this is
// where a switch is seen, and the window it brings is read at once instead of
// at the next turn: the running turn's next step and the next prompt compact
// against it (#362). Nothing here waits; a listing that is cached, fresh or
// not reported at all costs a map lookup.
func (m *Manager) readSettingsWindows(st *State, snap acp.SessionSettings) {
	cfg := m.activeCfg()
	if cfg == nil {
		return
	}
	models := []string{snap.Model, st.EffectiveModelID(cfg)}
	for _, o := range snap.Overrides {
		if o.Setting == SettingModel {
			models = append(models, o.Value)
		}
	}
	m.AwaitContextWindows(context.Background(), cfg, models, 0)
}

// ApplySessionSettings is the one way a session's settings change: the ACP
// config options, PATCH /coddy/sessions/{id}, the metadata of a prompt, a
// settings command, the permission dialog, the model's own switch. It
// validates the whole change before writing any of it, writes it, tells the
// ACP client (config_option_update, current_mode_update), logs it, notes a
// change the agent made itself in the transcript's log (noteSettingsChange)
// and publishes the new snapshot.
func (m *Manager) ApplySessionSettings(ctx context.Context, sessionID string, ch SettingsChange) (acp.SessionSettings, error) {
	snap, _, err := m.applySessionSettings(ctx, sessionID, ch)
	return snap, err
}

// applySessionSettings is ApplySessionSettings returning the notice too.
func (m *Manager) applySessionSettings(ctx context.Context, sessionID string, ch SettingsChange) (acp.SessionSettings, string, error) {
	st := m.getSession(strings.TrimSpace(sessionID))
	if st == nil {
		return acp.SessionSettings{}, "", acp.SessionNotFound(sessionID)
	}
	// A child's settings were fixed at spawn time and a job session runs
	// nothing of its own.
	if err := readOnlyRefusal(st, sessionID); err != nil {
		return acp.SessionSettings{}, "", err
	}
	if ch.Empty() {
		return m.settingsSnapshot(sessionID, st), "", nil
	}
	cfg := m.settingsConfig(ctx, st, ch)
	st.settingsChangeMu.Lock()
	defer st.settingsChangeMu.Unlock()
	values, err := validateSettingsChange(cfg, st, ch)
	if err != nil {
		// Every refusal here is a value the method does not accept - an
		// unknown mode, model, toolset or reasoning level - which ACP answers
		// as invalid params rather than as an agent failure.
		return acp.SessionSettings{}, "", acp.InvalidParams("%s", err)
	}
	notice := m.writeSettings(sessionID, st, ch, values)
	m.keepIfLetGo(sessionID, st)
	source := strings.TrimSpace(ch.Source)
	if source == "" {
		source = "unknown"
	}
	m.log.Info("session settings changed", "session", sessionID, "source", source, "change", notice)
	return m.PublishSessionSettings(sessionID, st, noteSettingsChange(st, ch, notice), source), notice, nil
}

// noteSettingsChange leaves the notice of a change the agent made itself in
// the transcript's log, with its source, and returns it for the published
// update. A change the operator made is noted nowhere but the agent log: its
// update carries no notice, so no surface prints a line for it. The notice
// still answers a prompt of commands only (TakeSettingsCommands), which an
// editor or a chat has no selector to show.
func noteSettingsChange(st *State, ch SettingsChange, notice string) string {
	if !ch.ByAgent() {
		return ""
	}
	st.appendSettingsNotice(CountUserTurns(st.GetMessages()), notice, ch.Source)
	return notice
}

// settingsConfig warms the target model before validation, outside the
// session lock. Retry once if the account changed during the catalog read.
func (m *Manager) settingsConfig(ctx context.Context, st *State, ch SettingsChange) *config.Config {
	cfg := m.activeCfg()
	if ch.Model == nil && ch.Reasoning == nil {
		return cfg
	}
	for attempt := 0; ; attempt++ {
		var model string
		switch {
		case ch.Model != nil:
			model = ResolveModelID(cfg, *ch.Model)
		case ch.Turns > 0:
			model = st.EffectiveModelID(cfg)
		default:
			model = st.SessionModelID(cfg)
		}
		m.AwaitCodexReasoning(ctx, cfg, model)
		next := m.activeCfg()
		if next == cfg || attempt > 0 || ctx.Err() != nil {
			return cfg
		}
		cfg = next
	}
}

// validateSettingsChange checks every named value against the configuration
// and returns them normalised, keyed by setting. The reasoning level is
// checked against the model the change leaves the session (or the turns) on.
func validateSettingsChange(cfg *config.Config, st *State, ch SettingsChange) (map[string]string, error) {
	out := make(map[string]string, 4)
	if ch.Turns < 0 || ch.Turns > MaxOverrideTurns {
		return nil, fmt.Errorf("--count must be between 1 and %d", MaxOverrideTurns)
	}
	model := ""
	if ch.Model != nil {
		v := strings.TrimSpace(*ch.Model)
		if len(cfg.ChatModels()) == 0 {
			return nil, fmt.Errorf("no models configured")
		}
		if v != "" && cfg.FindChatModel(v) == nil {
			return nil, fmt.Errorf("unknown model %q (configured: %s)", v, strings.Join(configuredModelIDs(cfg), ", "))
		}
		if v == "" && ch.Turns > 0 {
			return nil, fmt.Errorf("model cannot be cleared for a number of turns")
		}
		out[SettingModel] = v
		model = ResolveModelID(cfg, v)
	}
	if ch.Reasoning != nil {
		v := strings.ToLower(strings.TrimSpace(*ch.Reasoning))
		if v == "" {
			v = config.ReasoningDefault
		}
		if model == "" {
			if ch.Turns > 0 {
				model = st.EffectiveModelID(cfg)
			} else {
				model = st.SessionModelID(cfg)
			}
		}
		var choices []string
		var ent *config.ModelEntry
		if cfg != nil {
			ent = cfg.FindModelEntry(model)
			choices = cfg.ReasoningChoicesFor(ent)
		}
		if len(choices) == 0 {
			return nil, fmt.Errorf("model %q offers no reasoning levels", model)
		}
		if v == reasoningOn {
			v = thinkingOnLevel(cfg, ent, choices)
		}
		if v == config.ReasoningOff && !containsLevel(choices, v) {
			if cfg.ReasoningAlwaysOn(ent) {
				return nil, fmt.Errorf("thinking cannot be turned off for model %q: the model always thinks, a lower level makes it think less (levels: %s)", model, strings.Join(choices, ", "))
			}
			return nil, fmt.Errorf("thinking cannot be turned off for model %q: set allow_reasoning_off for this model after verifying its deployment supports the request (levels: %s)", model, strings.Join(choices, ", "))
		}
		if v != config.ReasoningDefault && !containsLevel(choices, v) {
			return nil, fmt.Errorf("reasoning %q is not offered by model %q (offered: %s, default)", v, model, strings.Join(choices, ", "))
		}
		out[SettingReasoning] = v
	}
	if ch.ServiceTier != nil {
		if ch.Turns > 0 {
			return nil, fmt.Errorf("service_tier is a session setting, not a turn override")
		}
		if model == "" {
			model = st.SessionModelID(cfg)
		}
		v := llm.NormalizeServiceTier(*ch.ServiceTier)
		if v != "" && !containsLevel(llm.ModelServiceTierChoices(cfg, model), v) {
			return nil, fmt.Errorf("service tier %q is not offered by model %q", v, model)
		}
		out[SettingServiceTier] = v
	}
	if ch.Toolset != nil {
		v := strings.TrimSpace(*ch.Toolset)
		if v == "" {
			v = config.ToolsetDefault
		}
		if !cfg.ValidToolsetChoice(v) {
			configured := "none"
			if names := cfg.ToolsetNames(); len(names) > 0 {
				configured = strings.Join(names, ", ")
			}
			return nil, fmt.Errorf("unknown toolset %q (configured: %s; default offers every tool)", v, configured)
		}
		out[SettingToolset] = v
	}
	if ch.Mode != nil {
		v := strings.ToLower(strings.TrimSpace(*ch.Mode))
		if !IsValidMode(v) && !IsExtensionMode(v) {
			return nil, fmt.Errorf("unknown mode %q (agent, plan, ask, or an enabled extension mode)", v)
		}
		if strings.Contains(v, "/") {
			if _, ok := extensions.FindMode(cfg.Paths.Home, v); !ok {
				return nil, fmt.Errorf("extension mode %q is not enabled", v)
			}
		}
		out[SettingMode] = v
	}
	if ch.PermissionMode != nil {
		v := strings.ToLower(strings.TrimSpace(*ch.PermissionMode))
		switch v {
		case config.PermModeAsk, config.PermModeAcceptEdits, config.PermModeBypass:
		default:
			return nil, fmt.Errorf("unknown permission mode %q (ask, accept_edits, bypass)", v)
		}
		out[SettingPermissionMode] = v
	}
	return out, nil
}

// writeSettings applies validated values and returns the notice describing
// the change.
func (m *Manager) writeSettings(sessionID string, st *State, ch SettingsChange, values map[string]string) string {
	cfg := m.activeCfg()
	names := sortedSettings(values)
	if ch.Turns > 0 {
		for _, name := range names {
			st.ArmTurnOverride(name, values[name], ch.Turns)
		}
		return settingsNotice(values, names, turnsScope(ch.Turns))
	}
	modeChanged := false
	for _, name := range names {
		v := values[name]
		switch name {
		case SettingModel:
			st.SetSelectedModelID(v)
			if _, named := values[SettingServiceTier]; !named && !containsLevel(llm.ModelServiceTierChoices(cfg, st.SessionModelID(cfg)), st.GetSelectedServiceTier()) {
				st.SetSelectedServiceTier("")
			}
			// A level the new model does not offer falls back to its default,
			// in the snapshot for everyone to see, instead of lingering unused.
			if _, named := values[SettingReasoning]; !named && cfg != nil {
				sel := strings.TrimSpace(st.GetSelectedReasoning())
				if sel != "" && !containsLevel(cfg.ReasoningChoicesFor(cfg.FindModelEntry(v)), sel) {
					st.SetSelectedReasoning("")
				}
			}
		case SettingServiceTier:
			st.SetSelectedServiceTier(v)
		case SettingReasoning:
			if v == config.ReasoningDefault {
				v = ""
			}
			st.SetSelectedReasoning(v)
		case SettingToolset:
			st.SetSelectedToolset(v)
		case SettingMode:
			modeChanged = st.GetMode() != v
			st.SetMode(v)
		case SettingPermissionMode:
			st.SetPermissionMode(v)
			// A session the operator switched is their latest choice: the
			// sessions created after it start in it (#512).
			if !ch.SessionOnly {
				m.rememberPermissionMode(v)
			}
		}
		st.ClearTurnOverride(name)
	}
	if modeChanged && m.server != nil {
		if err := m.server.SendSessionUpdate(sessionID, acp.ModeUpdate{
			SessionUpdate: acp.UpdateTypeCurrentModeUpdate,
			CurrentModeID: values[SettingMode],
		}); err != nil {
			m.log.Warn("failed to send mode update", "error", err)
		}
	}
	m.sendConfigOptionUpdate(sessionID, st)
	return settingsNotice(values, names, "for this session")
}

// turnsScope names a number of turns the way a notice says it.
func turnsScope(turns int) string {
	if turns == 1 {
		return "for the next turn"
	}
	return fmt.Sprintf("for the next %d turns", turns)
}

// settingsNotice renders a change as one line: "Model: x for this session;
// Reasoning: off for this session".
func settingsNotice(values map[string]string, names []string, scope string) string {
	parts := make([]string, 0, len(names))
	for _, name := range names {
		v := values[name]
		label := name
		switch name {
		case SettingModel:
			label = "Model"
		case SettingReasoning:
			label = "Reasoning"
		case SettingToolset:
			label = "Toolset"
		case SettingMode:
			label = "Mode"
		case SettingPermissionMode:
			label = "Permission mode"
		}
		parts = append(parts, fmt.Sprintf("%s: %s %s", label, v, scope))
	}
	return strings.Join(parts, "; ")
}

// thinkingOnLevel is the level /think without one means: the model's default
// when it has one, else medium, else its lowest level that still thinks.
func thinkingOnLevel(cfg *config.Config, ent *config.ModelEntry, choices []string) string {
	if def := cfg.DefaultReasoningLevelFor(ent); def != "" && def != config.ReasoningOff && def != config.ReasoningNone {
		return def
	}
	if containsLevel(choices, config.ReasoningMedium) {
		return config.ReasoningMedium
	}
	for _, lv := range choices {
		if lv != config.ReasoningOff && lv != config.ReasoningNone {
			return lv
		}
	}
	return choices[0]
}

// configuredModelIDs lists the models[].model ids of the configuration.
func configuredModelIDs(cfg *config.Config) []string {
	if cfg == nil {
		return nil
	}
	out := make([]string, 0, len(cfg.Models))
	for _, model := range cfg.ChatModels() {
		out = append(out, model.Model)
	}
	return out
}

// SessionModelID is the session's own model, ignoring what the running turn
// holds: what a model selector shows.
func (s *State) SessionModelID(cfg *config.Config) string {
	s.mu.RLock()
	sel := s.SelectedModelID
	s.mu.RUnlock()
	return ResolveModelID(cfg, sel)
}

// SessionReasoning is the session's own reasoning level for its own model,
// ignoring what the running turn holds; "" when the model offers none.
func (s *State) SessionReasoning(cfg *config.Config) string {
	if cfg == nil {
		return ""
	}
	ent := cfg.FindModelEntry(s.SessionModelID(cfg))
	if ent == nil {
		return ""
	}
	choices := cfg.ReasoningChoicesFor(ent)
	if len(choices) == 0 {
		return ""
	}
	s.mu.RLock()
	sel := strings.TrimSpace(s.SelectedReasoning)
	s.mu.RUnlock()
	if containsLevel(choices, sel) {
		return sel
	}
	return cfg.DefaultReasoningLevelFor(ent)
}

// SessionToolset is the toolset the session's own settings put it on, ignoring
// what the running turn holds: what a toolset selector shows. A pick of a
// preset this configuration no longer has follows the model again, as
// config.ResolveToolset does; "default" stands for no preset.
func (s *State) SessionToolset(cfg *config.Config) string {
	sel := strings.TrimSpace(s.GetSelectedToolset())
	if sel == config.ToolsetDefault || (sel != "" && cfg.FindToolset(sel) != nil) {
		return sel
	}
	if ts := cfg.ResolveToolset(s.SessionModelID(cfg), ""); ts != nil {
		return ts.Name
	}
	return config.ToolsetDefault
}

// TakenSettings is what TakeSettingsCommands did with the start of a prompt.
type TakenSettings struct {
	// Prompt is the prompt without its leading settings commands.
	Prompt []acp.ContentBlock
	// TurnChanges are validated turn-scoped changes for the turn the rest of
	// the prompt starts; the caller applies them once that turn is admitted,
	// so no other turn can take them first.
	TurnChanges []SettingsChange
	// Notice says what was applied right away.
	Notice string
	// Handled says nothing is left to run: the prompt was only commands.
	Handled bool
	// Names are the commands taken, in order.
	Names []string
}

// TakeSettingsCommands takes the settings commands off the start of a prompt
// the operator typed (commands.go) and applies what applies at once: a
// session-wide change immediately, whether or not a turn is running, and a
// turn-scoped one immediately only when nothing is left to run - then it is
// armed for the next operator turns. A turn-scoped change followed by text
// comes back in TurnChanges for the turn that text starts.
//
// Only the first text block is read: it is what the operator typed. The
// attachments a mention resolved and the bodies of skills come later, so a
// file or a page that starts with /model switches nothing.
func (m *Manager) TakeSettingsCommands(ctx context.Context, sessionID string, prompt []acp.ContentBlock, source string) (TakenSettings, error) {
	return m.takeSettingsCommands(ctx, sessionID, prompt, source, false)
}

// takeSettingsCommands is TakeSettingsCommands; sessionOnly marks every change
// it takes SettingsChange.SessionOnly.
func (m *Manager) takeSettingsCommands(ctx context.Context, sessionID string, prompt []acp.ContentBlock, source string, sessionOnly bool) (TakenSettings, error) {
	return m.takeSettingsCommandsChecked(ctx, sessionID, prompt, source, sessionOnly, nil)
}

// takeSettingsCommandsChecked lets admission validate the settings a prompt
// would run with before any inline command is applied or published. Commands
// without a prompt remain settings operations, not model turns.
func (m *Manager) takeSettingsCommandsChecked(ctx context.Context, sessionID string, prompt []acp.ContentBlock, source string, sessionOnly bool, beforeApply func(*State, *CommandLine) error) (TakenSettings, error) {
	out := TakenSettings{Prompt: prompt}
	idx := -1
	for i, b := range prompt {
		if b.Type == acp.ContentTypeText {
			idx = i
			break
		}
	}
	if idx < 0 {
		return out, nil
	}
	line, err := ParseSettingsCommands(prompt[idx].Text)
	if err != nil {
		return out, err
	}
	if line.Empty() {
		return out, nil
	}
	st := m.getSession(strings.TrimSpace(sessionID))
	if st == nil {
		return out, fmt.Errorf("session not found: %s", sessionID)
	}
	if err := readOnlyRefusal(st, sessionID); err != nil {
		return out, err
	}
	out.Names = line.Names
	// Validate every part before applying any, so a typo in the second
	// command does not leave the first one half done.
	for _, ch := range line.Turns {
		if _, err := validateSettingsChange(m.settingsConfig(ctx, st, ch), st, ch); err != nil {
			return out, err
		}
	}
	rest := strings.TrimSpace(line.Rest)
	others := false
	for i, b := range prompt {
		if i != idx && (b.Type != acp.ContentTypeText || strings.TrimSpace(b.Text) != "") {
			others = true
			break
		}
	}
	if beforeApply != nil && (rest != "" || others) {
		m.settingsConfig(ctx, st, line.Session)
		if err := beforeApply(st, line); err != nil {
			return out, err
		}
	}
	var notices []string
	if !line.Session.Empty() {
		ch := line.Session
		ch.Source = source
		ch.SessionOnly = sessionOnly
		_, notice, err := m.applySessionSettings(ctx, sessionID, ch)
		if err != nil {
			return out, err
		}
		notices = append(notices, notice)
	}
	if rest == "" && !others {
		for _, ch := range line.Turns {
			ch.Source = source
			ch.SessionOnly = sessionOnly
			_, notice, err := m.applySessionSettings(ctx, sessionID, ch)
			if err != nil {
				return out, err
			}
			notices = append(notices, notice)
		}
		out.Handled = true
		out.Prompt = nil
		out.Notice = strings.Join(notices, "; ")
		return out, nil
	}
	for _, ch := range line.Turns {
		ch.Source = source
		ch.SessionOnly = sessionOnly
		out.TurnChanges = append(out.TurnChanges, ch)
	}
	rewritten := make([]acp.ContentBlock, 0, len(prompt))
	for i, b := range prompt {
		if i == idx {
			if rest == "" {
				continue
			}
			b.Text = line.Rest
		}
		rewritten = append(rewritten, b)
	}
	out.Prompt = rewritten
	out.Notice = strings.Join(notices, "; ")
	return out, nil
}

// beginOperatorTurnSettings consumes the armed overrides for the turn that
// was just admitted and, when the turn holds any, publishes the snapshot so
// every surface shows them as active. It reports whether it published.
func (m *Manager) beginOperatorTurnSettings(sessionID string, st *State) bool {
	st.settingsChangeMu.Lock()
	st.BeginOperatorTurnSettings()
	st.captureTurnServiceTier(m.activeCfg())
	st.settingsChangeMu.Unlock()
	if len(st.TurnOverrides()) == 0 {
		return false
	}
	m.PublishSessionSettings(sessionID, st, "", "turn")
	return true
}

// endTurnSettings ends the turn's settings and publishes what is left.
func (m *Manager) endTurnSettings(sessionID string, st *State) {
	st.EndTurnSettings()
	m.PublishSessionSettings(sessionID, st, "", "turn")
}

// AnnounceSettingsNotice answers a prompt that was only settings commands:
// the notice goes to the surface as the agent's reply, which every client
// renders (an editor has nothing else to show it with). It is not a message
// of the conversation: nothing is added to the history.
func AnnounceSettingsNotice(sender acp.UpdateSender, sessionID, notice string) {
	if sender == nil || strings.TrimSpace(notice) == "" {
		return
	}
	_ = sender.SendSessionUpdate(sessionID, acp.MessageChunkUpdate{
		SessionUpdate: acp.UpdateTypeAgentMessageChunk,
		Content:       acp.ContentBlock{Type: acp.ContentTypeText, Text: notice},
	})
}

// ApplyTurnSettings changes settings for the rest of the running turn only:
// a switch_model call the user limited to the turn, the frontmatter of a
// skill. It validates
// like ApplySessionSettings, against the model the turn runs on, takes effect
// from the turn's next model request, and is gone when the turn ends.
func (m *Manager) ApplyTurnSettings(ctx context.Context, sessionID string, ch SettingsChange) (acp.SessionSettings, error) {
	st := m.getSession(strings.TrimSpace(sessionID))
	if st == nil {
		return acp.SessionSettings{}, fmt.Errorf("session not found: %s", sessionID)
	}
	if ch.Empty() {
		return m.settingsSnapshot(sessionID, st), nil
	}
	check := ch
	check.Turns = 1
	cfg := m.settingsConfig(ctx, st, check)
	values, err := validateSettingsChange(cfg, st, check)
	if err != nil {
		return acp.SessionSettings{}, err
	}
	names := sortedSettings(values)
	for _, name := range names {
		st.SetTurnSetting(name, values[name])
	}
	// A level the new model does not offer is dropped, so the turn falls
	// back on the session's level or the model's default.
	if model, ok := values[SettingModel]; ok && cfg != nil {
		if _, named := values[SettingReasoning]; !named {
			if lv := st.TurnSetting(SettingReasoning); lv != "" && lv != config.ReasoningDefault &&
				!containsLevel(cfg.ReasoningChoicesFor(cfg.FindModelEntry(model)), lv) {
				st.SetTurnSetting(SettingReasoning, "")
			}
		}
	}
	notice := settingsNotice(values, names, "for the rest of this turn")
	source := strings.TrimSpace(ch.Source)
	if source == "" {
		source = "unknown"
	}
	m.log.Info("turn settings changed", "session", sessionID, "source", source, "change", notice)
	return m.PublishSessionSettings(sessionID, st, noteSettingsChange(st, ch, notice), source), nil
}
