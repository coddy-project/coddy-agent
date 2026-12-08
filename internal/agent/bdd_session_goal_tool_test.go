package agent

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/cucumber/godog"

	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
)

const goalToolObjective = "document the --model flag"

func TestSessionGoalToolFeature(t *testing.T) {
	var h *settingsHarness
	var checkers []session.GoalChecker
	suite := godog.TestSuite{
		ScenarioInitializer: func(sc *godog.ScenarioContext) {
			sc.Step(`^a session whose worker and supervisor models offer reasoning levels$`, func() {
				h = newSettingsHarnessWith(t, func(cfg *config.Config) {
					levels := []string{"low", "high"}
					for i := range cfg.Models {
						cfg.Models[i].ReasoningLevels = &levels
					}
					off := false
					cfg.Supervisor.Verify = &off
				}, "fake/a", "fake/b")
				h.mgr.SetGoalJudge(func(_ context.Context, cfg *config.Config, st *session.State, _ session.GoalCheckRequest) (session.GoalCheckResult, error) {
					checkers = append(checkers, session.GoalCheckerFor(cfg, st, st.GetGoal()))
					return session.GoalCheckResult{Verdict: session.GoalVerdictMet, Reason: "all done"}, nil
				})
			})
			sc.Step(`^the agent sets a literal goal and pauses its kickoff$`, func() {
				h.provider("a").steps = []scriptStep{
					toolStep(llm.ToolCall{ID: "goal-set", Name: "session_goal", InputJSON: fmt.Sprintf(`{"action":"set","objective":%q,"model":"fake/b","reasoning":"high"}`, goalToolObjective)}),
					answerStep("goal queued"),
					toolStep(llm.ToolCall{ID: "goal-pause", Name: "session_goal", InputJSON: `{"action":"pause"}`}),
					answerStep("goal paused"),
				}
				h.prompt(t, "set the goal, then pause it")
			})
			sc.Step(`^the paused goal keeps its objective and chosen supervisor$`, func() error {
				g := h.mgr.SessionByID(h.sessionID).GetGoal()
				if g.Objective != goalToolObjective || g.Status != session.GoalPaused || g.Model != "fake/b" || g.Reasoning != "high" {
					return fmt.Errorf("goal = %+v", g)
				}
				if len(checkers) != 0 {
					return fmt.Errorf("a paused kickoff was checked: %+v", checkers)
				}
				return nil
			})
			sc.Step(`^the supervisor model did not do the worker's requests$`, func() error {
				if got := h.provider("b").calls; got != 0 {
					return fmt.Errorf("supervisor model served %d worker requests", got)
				}
				if got := h.provider("a").calls; got != 4 {
					return fmt.Errorf("worker model served %d requests, want 4", got)
				}
				return nil
			})
			sc.Step(`^the agent resumes the goal on another checker and reads it$`, func() {
				h.provider("a").steps = append(h.provider("a").steps,
					toolStep(llm.ToolCall{ID: "goal-resume", Name: "session_goal", InputJSON: `{"action":"resume","model":"fake/a","reasoning":"low"}`}),
					answerStep("resume queued"),
					toolStep(llm.ToolCall{ID: "goal-show", Name: "session_goal", InputJSON: `{"action":"show"}`}),
					answerStep("goal read"),
				)
				h.prompt(t, "resume with another checker and show the goal")
			})
			sc.Step(`^the resumed goal shows the new checker and completes$`, func() error {
				g := h.mgr.SessionByID(h.sessionID).GetGoal()
				if g.Status != session.GoalComplete || g.Model != "fake/a" || g.Reasoning != "low" {
					return fmt.Errorf("goal = %+v", g)
				}
				if len(checkers) != 1 || checkers[0].Model != "fake/a" || checkers[0].Reasoning != "low" {
					return fmt.Errorf("checkers = %+v", checkers)
				}
				var shown string
				for _, msg := range h.mgr.SessionByID(h.sessionID).GetMessages() {
					if msg.Role == llm.RoleTool && msg.ToolCallID == "goal-show" {
						shown = msg.Content
					}
				}
				for _, want := range []string{"Goal (active): " + goalToolObjective, "Checked by: fake/a", "Reasoning: low"} {
					if !strings.Contains(shown, want) {
						return fmt.Errorf("show result %q does not contain %q", shown, want)
					}
				}
				return nil
			})
			sc.Step(`^the agent clears the goal$`, func() {
				h.provider("a").steps = append(h.provider("a").steps,
					toolStep(llm.ToolCall{ID: "goal-clear", Name: "session_goal", InputJSON: `{"action":"clear"}`}),
					answerStep("goal cleared"),
				)
				h.prompt(t, "clear the goal")
			})
			sc.Step(`^the session has no goal$`, func() error {
				if g := h.mgr.SessionByID(h.sessionID).GetGoal(); g.Set() {
					return fmt.Errorf("goal = %+v, want none", g)
				}
				return nil
			})
		},
		Options: &godog.Options{Format: "pretty", Paths: []string{"../../features/session_goal_tool.feature"}, TestingT: t, Strict: true},
	}
	if status := suite.Run(); status != 0 {
		t.Fatal("session goal tool feature failed")
	}
}
