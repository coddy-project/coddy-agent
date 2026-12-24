//go:build cli

package cli

import (
	"context"
	"fmt"
	"os/exec"
	"strings"
	"time"

	"github.com/EvilFreelancer/coddy-agent/external/cli/tui"
	"github.com/EvilFreelancer/coddy-agent/internal/acp"
	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/platform"
)

// footer renders the status lines under the editor (pi FooterComponent):
// line 1: dim cwd (git branch) • session title [• plan] and its notes left,
// (provider) model • reasoning [• tools <toolset>] right;
// line 2: token stats + context occupancy left and, while the active model's
// provider reports account usage, plan • window percentages • wallet right,
// under the model (usage.go);
// line 3, only while a setting is changed for a number of turns: the turn
// overrides.
type footer struct {
	theme *tui.Theme

	cwd       string
	gitBranch string
	title     string
	modeID    string

	tokensIn  int
	tokensOut int
	// tokensReported says a usage update reached this session at all; until
	// one does the counters are not a known zero and stay hidden.
	// tokensUnknown marks an explicitly unknown total, which hides the
	// counters for the session (DESIGN.md, Token usage HUD): an explicitly
	// known zero is a value and shows as zero, a subsequent known update
	// does not make an unknown total known again.
	tokensReported bool
	tokensUnknown  bool
	// runningTasks is how many background tasks of the session run right now.
	runningTasks int
	// mcpConnected of mcpTotal configured MCP servers have answered; the
	// segment shows only while mcpPending, i.e. while any is still connecting.
	mcpConnected int
	mcpTotal     int
	mcpPending   bool
	ctxPercent   float64
	ctxMax       int

	provider    string
	model       string
	reasoning   string
	serviceTier string
	// toolset is the preset the session runs with, empty with none (the
	// configuration has no preset, or the session picked default).
	toolset string
	// permission is the session's permission mode; anything but ask is
	// named on the first line, bypass in the warning colour (#292).
	permission string
	// overrides are the settings changed for a number of turns.
	overrides []acp.TurnOverride
	// goal is the session goal, nil without one; the first line names its
	// status (goal.go).
	goal *acp.SessionGoal

	// usages holds the latest usage update per provider row; the active
	// model's renders. now is the clock of the reset-time wording (tests pin
	// it).
	usages map[string]*acp.ProviderUsageUpdate
	now    func() time.Time
}

func newFooter(theme *tui.Theme, cwd string) *footer {
	return &footer{theme: theme, cwd: cwd, gitBranch: detectGitBranch(cwd)}
}

// Invalidate is a no-op; the footer recomputes every render.
func (f *footer) Invalidate() {}

// SetSession updates title and mode.
func (f *footer) SetSession(title, modeID string) { f.title, f.modeID = title, modeID }

// AddTokens accumulates per-call token usage (the update carries per-call
// input/output, so directional counters are summed client-side). A known
// update, zero included, makes the counters a value the footer shows.
func (f *footer) AddTokens(in, out int) {
	f.tokensIn += in
	f.tokensOut += out
	f.tokensReported = true
}

// ResetTokens clears accumulated counters (new/switched session).
func (f *footer) ResetTokens() {
	f.tokensIn, f.tokensOut, f.tokensReported, f.tokensUnknown = 0, 0, false, false
}

// SetRunningTasks updates how many background tasks of the session run right now.
func (f *footer) SetRunningTasks(n int) { f.runningTasks = n }

// SetMCP updates the count of connected configured MCP servers. The segment
// is shown while pending and leaves the line once every server settled: the
// header names the servers, the footer only says the console is not yet
// holding all of their tools.
func (f *footer) SetMCP(connected, total int, pending bool) {
	f.mcpConnected, f.mcpTotal, f.mcpPending = connected, total, pending
}

// SetContext updates the context-window occupancy.
func (f *footer) SetContext(percent float64, maxTokens int) {
	f.ctxPercent, f.ctxMax = percent, maxTokens
}

// SetModel updates the provider/model/reasoning segment.
func (f *footer) SetModel(modelID, reasoning string) {
	f.provider, f.model = splitModelID(modelID)
	f.reasoning = reasoning
}

// SetToolset names the preset the session runs with; "" (no preset) or
// default shows none.
func (f *footer) SetToolset(name string) {
	if name == config.ToolsetDefault {
		name = ""
	}
	f.toolset = name
}

// SetSettings adopts a settings snapshot: the permission mode and the
// overrides for the running and the next turns.
func (f *footer) SetSettings(permission string, overrides []acp.TurnOverride) {
	f.permission = permission
	f.overrides = append([]acp.TurnOverride(nil), overrides...)
}

// SetPermission adopts the permission mode alone, keeping the override line.
func (f *footer) SetPermission(permission string) {
	f.permission = permission
}

// SetGoal adopts the session goal the first line names; nil takes the note
// down.
func (f *footer) SetGoal(g *acp.SessionGoal) {
	if g == nil {
		f.goal = nil
		return
	}
	copied := *g
	f.goal = &copied
}

// goalNoteMinPath is how much of the folder the goal note leaves on a narrow
// line before it gives up its longer forms.
const goalNoteMinPath = 16

// goalNote is the goal's segment of the first line in the longest form that
// fits avail cells, and the colour of its status. The forms shorten from the
// whole note with the command that opens the goal menu, through the note
// without the command, to the status alone; the longer forms are taken only
// while the folder keeps goalNoteMinPath cells, and a line that cannot hold
// even the status gets no note.
func (f *footer) goalNote(avail int) (note, role string) {
	g := f.goal
	if g == nil {
		return "", ""
	}
	status := strings.TrimSpace(g.Status)
	if status == "" {
		status = acp.GoalStatusActive
	}
	head := " • ◎ goal " + tui.SanitizeText(status)
	progress := ""
	if status == acp.GoalStatusActive && g.MaxContinuations > 0 {
		progress = " " + itoa(g.Continuations) + "/" + itoa(g.MaxContinuations)
	}
	forms := []string{head + progress + " (/goal)", head + progress, head}
	role = goalStatusRole(status)
	for _, form := range forms {
		if tui.VisibleWidth(form) <= avail-goalNoteMinPath {
			return form, role
		}
	}
	if last := forms[len(forms)-1]; tui.VisibleWidth(last) <= avail {
		return last, role
	}
	return "", ""
}

// goalNoteMinWidth is the width of the goal note's shortest form, the status
// alone, or 0 without a goal.
func (f *footer) goalNoteMinWidth() int {
	if f.goal == nil {
		return 0
	}
	status := strings.TrimSpace(f.goal.Status)
	if status == "" {
		status = acp.GoalStatusActive
	}
	return tui.VisibleWidth(" • ◎ goal " + tui.SanitizeText(status))
}

// goalStatusRole is the colour of a goal status: the accent while the
// supervisor works on it, the warning when it waits for the operator, success
// once it is met, muted while it is held.
func goalStatusRole(status string) string {
	switch status {
	case acp.GoalStatusActive:
		return roleAccent
	case acp.GoalStatusBlocked:
		return roleWarning
	case acp.GoalStatusComplete:
		return roleSuccess
	case acp.GoalStatusPaused, acp.GoalStatusLimited:
		return roleMuted
	default:
		return roleDim
	}
}

// overridesText renders the turn overrides: "next 2 turns: model x".
func (f *footer) overridesText() string {
	if len(f.overrides) == 0 {
		return ""
	}
	parts := make([]string, 0, len(f.overrides))
	for _, o := range f.overrides {
		label := o.Setting
		if label == "permission_mode" {
			label = "permissions"
		}
		scope := "this turn"
		switch {
		case o.Active && o.TurnsLeft > 0:
			scope = "this turn +" + itoa(o.TurnsLeft)
		case !o.Active && o.TurnsLeft == 1:
			scope = "next turn"
		case !o.Active:
			scope = "next " + itoa(o.TurnsLeft) + " turns"
		}
		value := o.Value
		if o.Setting == "reasoning" {
			value = config.ReasoningLabel(value)
		}
		parts = append(parts, scope+": "+label+" "+tui.SanitizeText(value))
	}
	return strings.Join(parts, " • ")
}

// SetUsage adopts a provider usage update for its provider row.
func (f *footer) SetUsage(u *acp.ProviderUsageUpdate) {
	if u == nil || u.Provider == "" {
		return
	}
	if f.usages == nil {
		f.usages = make(map[string]*acp.ProviderUsageUpdate)
	}
	f.usages[u.Provider] = u
}

// DropUsage forgets the snapshot of a provider row: the backend answered
// that the row has no usage now (its panel switched off in config, or the
// row retyped), so the line must not keep the old numbers.
func (f *footer) DropUsage(provider string) {
	if f.usages != nil {
		delete(f.usages, provider)
	}
}

// Usage returns the update of the active model's provider, or nil.
func (f *footer) Usage() *acp.ProviderUsageUpdate {
	if f.provider == "" || f.usages == nil {
		return nil
	}
	return f.usages[f.provider]
}

// usageLine renders the account usage for the right of the second line in at
// most width cells, or "" when nothing applies.
func (f *footer) usageLine(width int) string {
	u := f.Usage()
	if u == nil {
		return ""
	}
	now := time.Now()
	if f.now != nil {
		now = f.now()
	}
	modelID := f.provider + "/" + f.model
	return renderUsageLine(f.theme, usageFooterSegments(u, modelID, now), width)
}

func splitModelID(id string) (provider, model string) {
	if idx := strings.IndexByte(id, '/'); idx > 0 {
		return id[:idx], id[idx+1:]
	}
	return "", id
}

// footerGap is the least space between the left and the right side of a
// footer line.
const footerGap = 2

// footerMinModel is the narrowest the model segment is cut to before the
// first line gives it up.
const footerMinModel = 12

// Render draws the footer: where the session works and what it runs on, then
// the context and the account's usage under the model, then the turn
// overrides while there are any. A line with a right side reaches width.
func (f *footer) Render(width int) []string {
	lines := []string{f.firstLine(width)}
	second := f.secondLine(width)
	ov := f.overridesText()
	// An empty second line keeps the footer's height until the first turn
	// fills it, but it never leaves a blank row above the overrides.
	if ov == "" || tui.VisibleWidth(second) > 0 {
		lines = append(lines, second)
	}
	if ov != "" {
		lines = append(lines, f.theme.Fg(roleAccent, tui.TruncateToWidth(ov, width, "...")))
	}
	return lines
}

// modelSegment is the right side of the first line: the model, its reasoning
// level when it has one, and the toolset preset.
func (f *footer) modelSegment() string {
	if f.model == "" {
		return ""
	}
	right := tui.SanitizeText(f.model)
	if f.provider != "" {
		right = "(" + tui.SanitizeText(f.provider) + ") " + right
	}
	if f.reasoning != "" {
		right += " • " + tui.SanitizeText(config.ReasoningLabel(f.reasoning))
	}
	if f.serviceTier != "" {
		right += " • " + tui.SanitizeText(f.serviceTier)
	}
	if f.toolset != "" {
		right += " • tools " + tui.SanitizeText(f.toolset)
	}
	return right
}

// firstNotes are the parts of the first line that are kept whole: the MCP
// count and the running tasks, and the permission mode that closes the line.
func (f *footer) firstNotes() (notes, perm string) {
	// Background tasks outlive the turn that started them, and the status line that
	// counts them goes away with the turn. The footer keeps saying what still runs,
	// and names the command that lists it. The segment closes the line and is the part
	// of it that changes what the operator does next, so when the line does not fit it
	// is the path and the title that give way - a macOS temp folder or a deep monorepo
	// path would otherwise push the count off the screen.
	// The MCP count is transient - it is there while the servers come up
	// after the first frame - and, like the tasks segment, it is what the
	// operator reads. Both notes, and the permission mode after them, are
	// kept whole together: only the path and the title give way.
	if f.mcpPending {
		notes += " • MCP " + itoa(f.mcpConnected) + "/" + itoa(f.mcpTotal)
	}
	if f.runningTasks > 0 {
		notes += " • " + itoa(f.runningTasks) + " " + plural(f.runningTasks, "task", "tasks") + " running (/tasks)"
	}
	if f.permission != "" && f.permission != "ask" {
		perm = " • " + strings.ReplaceAll(f.permission, "_", " ")
	}
	return notes, perm
}

// firstLine is the folder and its notes on the left and the model on the
// right. The notes stay whole; the path gives way first, then the model is
// cut, and a line too narrow for even a cut model gives the model up.
func (f *footer) firstLine(width int) string {
	notes, perm := f.firstNotes()
	// The goal note shortens down to its status before it goes; the model is
	// cut first, so the status keeps its room.
	kept := tui.VisibleWidth(notes) + tui.VisibleWidth(perm) + f.goalNoteMinWidth()
	right := f.modelSegment()
	if right != "" {
		maxRight := width - footerGap - kept - 8
		if maxRight < footerMinModel {
			// No room for a short path beside the model: the path goes.
			maxRight = width - footerGap - kept
		}
		switch {
		case maxRight < footerMinModel:
			right = ""
		case tui.VisibleWidth(right) > maxRight:
			right = tui.TruncateToWidth(right, maxRight, "…")
		}
	}
	if right == "" {
		return f.firstLeft(width)
	}
	left := f.firstLeft(width - footerGap - tui.VisibleWidth(right))
	gap := width - tui.VisibleWidth(left) - tui.VisibleWidth(right)
	if gap < 1 {
		gap = 1
	}
	return left + strings.Repeat(" ", gap) + f.theme.Fg(roleDim, right)
}

// firstLeft renders the left side of the first line in at most avail cells:
// the folder, its branch, the title and the mode, then the notes, the goal
// and the permission mode.
func (f *footer) firstLeft(avail int) string {
	th := f.theme
	if avail < 0 {
		avail = 0
	}
	line1 := tui.SanitizeText(f.cwd)
	if f.gitBranch != "" {
		line1 += " (" + tui.SanitizeText(f.gitBranch) + ")"
	}
	if f.title != "" {
		line1 += " • " + tui.SanitizeText(f.title)
	}
	if f.modeID == "plan" || f.modeID == "ask" {
		line1 += " • " + f.modeID
	}
	notes, perm := f.firstNotes()
	// The session goal sits between the notes and the permission mode, in the
	// colour of its status. It is what the supervisor does with the next turn
	// end, so it stays with the notes, shortened before the path is cut to
	// nothing and dropped only where not even its status fits.
	goal, goalRole := f.goalNote(avail - tui.VisibleWidth(notes) - tui.VisibleWidth(perm))
	tail := tui.VisibleWidth(notes) + tui.VisibleWidth(goal) + tui.VisibleWidth(perm)
	if room := avail - tail; tui.VisibleWidth(line1) > room {
		// On a line too narrow for even a shortened path, the path goes and
		// the notes stay.
		if room >= 8 {
			line1 = tui.TruncateToWidth(line1, room, "...")
		} else if tail <= avail {
			line1 = ""
		}
	}
	line1 += notes

	// The permission mode closes the side when it is not the asking one:
	// bypass in the warning colour, so a session that approves everything
	// never looks like one that asks. The goal note comes before it,
	// coloured by its status.
	first := th.Fg(roleDim, tui.TruncateToWidth(line1, avail, "..."))
	if suffix := tui.VisibleWidth(goal) + tui.VisibleWidth(perm); suffix > 0 {
		if room := avail - suffix; room >= 8 || (room >= 0 && tui.VisibleWidth(line1) <= room) {
			colored := ""
			if goal != "" {
				colored += th.Fg(goalRole, goal)
			}
			if perm != "" {
				role := roleDim
				if f.permission == "bypass" {
					role = roleWarning
				}
				colored += th.Fg(role, perm)
			}
			first = th.Fg(roleDim, tui.TruncateToWidth(line1, room, "...")) + colored
		}
	}
	return first
}

// secondLine is the token counters and the context the window holds on the
// left and, while the active model's provider reports usage, the account's
// plan and quota on the right, under the model; on a narrow line the usage
// drops its segments first (renderUsageLine).
func (f *footer) secondLine(width int) string {
	th := f.theme
	left := ""
	if f.tokensReported && !f.tokensUnknown {
		left = "↑" + tui.FormatTokenCount(f.tokensIn) + " ↓" + tui.FormatTokenCount(f.tokensOut) + " "
	}
	if f.ctxMax > 0 {
		left += fmt.Sprintf("%.1f%%/%s", f.ctxPercent, tui.FormatTokenCount(f.ctxMax))
	}
	left = strings.TrimRight(left, " ")
	avail := width
	if left != "" {
		avail = width - tui.VisibleWidth(left) - footerGap
	}
	usage := f.usageLine(avail)
	if usage == "" {
		return th.Fg(roleDim, tui.TruncateToWidth(left, width, ""))
	}
	gap := width - tui.VisibleWidth(left) - tui.VisibleWidth(usage)
	if gap < 1 && left != "" {
		gap = 1
	}
	if gap < 0 {
		gap = 0
	}
	return th.Fg(roleDim, left) + strings.Repeat(" ", gap) + usage
}

// gitBranchTimeout bounds the git call behind the footer's branch label. The
// footer is built before the first frame, and the label is decoration: a git
// that does not answer (a credential helper waiting on a prompt, the macOS
// developer-tools stub behind its install dialog) must not hold the console.
var gitBranchTimeout = 3 * time.Second

func detectGitBranch(cwd string) string {
	ctx, cancel := context.WithTimeout(context.Background(), gitBranchTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", "-C", cwd, "rev-parse", "--abbrev-ref", "HEAD")
	cmd.Stderr = nil // never inherit the tty; raw mode must stay clean
	// A helper git left behind (a credential prompt) still holds the output
	// pipe after the timeout killed git itself; do not wait for it either.
	cmd.WaitDelay = time.Second
	platform.AdaptCommand(cmd)
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	branch := strings.TrimSpace(string(out))
	if branch == "HEAD" {
		return ""
	}
	return branch
}
