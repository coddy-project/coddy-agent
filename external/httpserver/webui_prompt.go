//go:build http

package httpserver

import (
	"encoding/json"
	"strings"

	"github.com/EvilFreelancer/coddy-agent/internal/gitws"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
)

// What the bundled web UI tells the model about answering into it. The SPA
// names itself in the request (`metadata.surface: "webui"`), and the turn then
// carries this block as its surface system prompt
// (session.PromptRunOpts.SurfaceSystemPrompt), the way a messenger gateway
// describes the syntax its chat renders. An API client, the remote console and
// anything else that calls /v1/responses without naming the web UI gets
// nothing: they show the answer as text, where a diagram is only its source.
//
// The web UI draws a `mermaid` or `svg` fence as a picture and typesets LaTeX
// (docs/surfaces/web-ui.md, "Diagrams and formulas"). Without being told, a
// model reaches for an ASCII drawing or a table where a diagram would do.
//
// An HTTP wake rebuilds this block from the last HTTP agent turn's profile.
// A turn from another surface on the same session carries a different prompt
// prefix and cannot reuse this one's cached prefix: the deliberate cost of
// letting each surface speak for itself.

// webUISurface is the value of `metadata.surface` the SPA sends with a turn.
const webUISurface = "webui"

const webUISurfacePrompt = "## Answering in the Coddy web UI\n\n" +
	"This conversation is read in Coddy's web UI, which draws some Markdown as pictures. When a diagram, a chart or a formula says something better than prose, a list or a table would, use one; for everything else plain Markdown stays the right answer.\n\n" +
	"- A fenced block labelled `mermaid` is drawn as a diagram: flowcharts, sequence, class, state and ER diagrams, Gantt charts, pie charts, mindmaps, timelines and the other types Mermaid draws. It suits architecture, flows, dependencies, plans and proportions. Keep node labels short and put a label holding punctuation in double quotes; a diagram that does not parse is shown as its source with the error.\n" +
	"- A fenced block labelled `svg` holding a whole `<svg>` document with a `viewBox` is drawn as an image, for a small illustration Mermaid cannot express. Scripts, event handlers and external resources in it do nothing.\n" +
	"- LaTeX is typeset: `$...$` inline, `$$...$$` on lines of their own for a display formula; `\\(...\\)`, `\\[...\\]` and a fenced block labelled `math` work too. A dollar sign with a space inside it or a letter or digit right outside it stays a literal dollar, so prices and shell variables are safe, but put code that holds dollars in backticks anyway.\n" +
	"- Diagrams take their colours from the reader's theme, light or dark: leave colours out unless they carry meaning.\n" +
	"- The reader can switch every picture back to its source, copy it and download it, so the source does not need repeating in prose.\n\n" +
	"None of this is visible to the person, and nothing about it belongs in the answer itself."

const webUIWorktreePrompt = "## Working in a git worktree\n\n" +
	"The web UI's Worktree option is active. Do all implementation work in a dedicated git worktree on a separate feature branch. If the session is not already in that worktree, call `worktree_open` with the feature branch before editing. Do not create or switch branches in the main checkout. Creating and switching branches there is allowed only when the checkbox is off."

// httpWakeProfileFromMetadata accepts only the bundled UI's rendering profile.
// An absent, unknown or malformed surface selects the neutral API profile.
func httpWakeProfileFromMetadata(raw json.RawMessage) session.HTTPWakeProfile {
	var m struct {
		Surface  string `json:"surface"`
		Worktree bool   `json:"worktree"`
	}
	if json.Unmarshal(raw, &m) == nil && strings.EqualFold(strings.TrimSpace(m.Surface), webUISurface) {
		return session.HTTPWakeProfile{WebUI: true, Worktree: m.Worktree}
	}
	return session.HTTPWakeProfile{}
}

func httpSurfacePrompt(profile session.HTTPWakeProfile, cwd string) string {
	if !profile.WebUI {
		return ""
	}
	// The workspace can move after the user turn, and the built-in Git
	// backend cannot open a worktree. The preference grants no capability.
	if profile.Worktree && cwd != "" {
		canUseWorktree := false
		if gitws.GitAvailable() {
			canUseWorktree = gitws.IsRepo(cwd)
		} else {
			info := gitws.Describe(cwd)
			canUseWorktree = info.IsGitRepo && info.IsWorktree
		}
		if canUseWorktree {
			return webUISurfacePrompt + "\n\n" + webUIWorktreePrompt
		}
	}
	return webUISurfacePrompt
}

func httpPromptRunOpts(raw json.RawMessage, cwd string) *session.PromptRunOpts {
	profile := httpWakeProfileFromMetadata(raw)
	return &session.PromptRunOpts{
		SkipTurnLock:        true,
		StatisticsSource:    statisticsSourceFromHTTP(raw),
		SurfaceSystemPrompt: httpSurfacePrompt(profile, cwd),
		HTTPWakeProfile:     &profile,
		Lang:                langFromHTTP(raw),
		ImageGeneration:     imageGenerationFromHTTP(raw),
	}
}

// langFromHTTP is the language a request's metadata names for the turn
// (`metadata.lang`, the web UI's locale), "" when it names none. The turn's
// @coddy: mentions and the agent's documentation tools follow it
// (session.PromptRunOpts.Lang).
func langFromHTTP(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var m struct {
		Lang string `json:"lang"`
	}
	if err := json.Unmarshal(raw, &m); err != nil {
		return ""
	}
	return strings.TrimSpace(m.Lang)
}

func statisticsSourceFromHTTP(raw json.RawMessage) string {
	var m struct {
		Surface string `json:"surface"`
	}
	if json.Unmarshal(raw, &m) == nil && strings.EqualFold(strings.TrimSpace(m.Surface), webUISurface) {
		return "webui"
	}
	return "api"
}
