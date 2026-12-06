package agent

// Godog harness for features/cursor_provider.feature: the real Agent.Run on an
// Cursor provider, the scripted ACP agent of internal/llm/acptest sending
// Cursor requests, and a sender in the
// place of the surface. No network, no LLM.

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/cucumber/godog"

	"github.com/EvilFreelancer/coddy-agent/internal/acp"
	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	"github.com/EvilFreelancer/coddy-agent/internal/llm/acptest"
	"github.com/EvilFreelancer/coddy-agent/internal/plans"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
)

// cursorProviderSender is acpSender with a person who picks an option of the
// questions asked.
type cursorProviderSender struct {
	*acpSender
	pick      string
	questions []acp.QuestionRequestParams
}

func (s *cursorProviderSender) RequestQuestion(_ context.Context, p acp.QuestionRequestParams) (*acp.QuestionResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.questions = append(s.questions, p)
	if s.pick == "" {
		return &acp.QuestionResult{}, nil
	}
	return &acp.QuestionResult{Answers: [][]string{{s.pick}}}, nil
}

type cursorProviderState struct {
	t        *testing.T
	scenario int
	turn     acptest.Turn
	// optionIDs are the ids the agent gave the options of its question, by
	// label.
	optionIDs map[string]string
	st        *session.State
	sender    *cursorProviderSender
	logPath   string
}

func (s *cursorProviderState) reset() {
	llm.StopACPAgents()
	s.scenario++
	s.turn, s.optionIDs, s.logPath = acptest.Turn{}, nil, ""
	s.st = &session.State{
		ID: fmt.Sprintf("sess_cursor_%d", s.scenario), CWD: s.t.TempDir(), SessionDir: s.t.TempDir(), Mode: session.ModeAgent,
	}
	s.sender = &cursorProviderSender{acpSender: &acpSender{}}
}

// request scripts the agent's one turn: a request of method to the client.
func (s *cursorProviderState) request(method string, params map[string]any) error {
	raw, err := json.Marshal(params)
	if err != nil {
		return err
	}
	s.turn = acptest.Turn{ClientRequest: method, ClientRequestParams: raw}
	return nil
}

func splitList(list string) []string {
	var out []string
	for _, item := range strings.Split(list, ",") {
		if item = strings.TrimSpace(item); item != "" {
			out = append(out, item)
		}
	}
	return out
}

func (s *cursorProviderState) handsOverPlan(name, steps string) error {
	var todos []map[string]string
	for i, step := range splitList(steps) {
		todos = append(todos, map[string]string{"id": fmt.Sprintf("%d", i+1), "content": step})
	}
	return s.request("cursor/create_plan", map[string]any{
		"toolCallId": "plan_1", "name": name, "overview": "Why the plan exists", "plan": "## Steps\n\nIn this order.", "todos": todos,
	})
}

func (s *cursorProviderState) reportsStep(step, status string) error {
	return s.request("cursor/update_todos", map[string]any{
		"toolCallId": "todos_1", "merge": true, "todos": []map[string]string{{"id": "1", "content": step, "status": status}},
	})
}

func (s *cursorProviderState) asksQuestion(prompt, options string) error {
	s.optionIDs = map[string]string{}
	var choices []map[string]string
	for i, label := range splitList(options) {
		id := fmt.Sprintf("option-%d", i+1)
		s.optionIDs[label] = id
		choices = append(choices, map[string]string{"id": id, "label": label})
	}
	return s.request("cursor/ask_question", map[string]any{
		"toolCallId": "ask_1", "questions": []map[string]any{{"id": "q1", "prompt": prompt, "options": choices}},
	})
}

func (s *cursorProviderState) planListsSteps(steps string) error {
	var entries []acp.PlanEntry
	for _, step := range splitList(steps) {
		entries = append(entries, acp.PlanEntry{Content: step, Status: "pending"})
	}
	s.st.SetPlan(entries)
	return nil
}

func (s *cursorProviderState) asks(text string) error {
	cfg, logPath := acpLoopConfig(s.t, acptest.Script{Turns: []acptest.Turn{s.turn}})
	cfg.Providers[0].Type = config.CursorProviderType
	s.logPath = logPath
	return runACPTurn(s.t, cfg, s.st, s.sender, text)
}

func (s *cursorProviderState) asksAndPicks(text, pick string) error {
	s.sender.pick = pick
	return s.asks(text)
}

func (s *cursorProviderState) agentHeard(outcome string) error {
	if got := acpLastAnswer(s.st); got != "client: "+outcome {
		return fmt.Errorf("the agent's answer = %q, want it to hear %q", got, outcome)
	}
	return nil
}

func (s *cursorProviderState) planLists(want string) error {
	var got []string
	for _, e := range s.st.GetPlan() {
		got = append(got, e.Content+": "+e.Status)
	}
	if strings.Join(got, ", ") != want {
		return fmt.Errorf("the session's plan = %q, want %q", strings.Join(got, ", "), want)
	}
	// The surface draws the plan from the update, not from the session.
	s.sender.mu.Lock()
	defer s.sender.mu.Unlock()
	for i := len(s.sender.updates) - 1; i >= 0; i-- {
		u, ok := s.sender.updates[i].(acp.PlanUpdate)
		if !ok {
			continue
		}
		var sent []string
		for _, e := range u.Entries {
			sent = append(sent, e.Content+": "+e.Status)
		}
		if strings.Join(sent, ", ") != want {
			return fmt.Errorf("the last plan update = %q, want %q", strings.Join(sent, ", "), want)
		}
		return nil
	}
	return fmt.Errorf("the surface got no plan update")
}

func (s *cursorProviderState) planKept(slug, name string) error {
	doc, err := plans.Read(s.st.GetPersistedSessionDir(), slug)
	if err != nil {
		return fmt.Errorf("the plan file %q: %w", slug, err)
	}
	if doc.Name != name || !strings.Contains(doc.Body, "In this order.") || len(doc.Todos) != len(s.st.GetPlan()) {
		return fmt.Errorf("the plan file = name %q, body %q, todos %+v", doc.Name, doc.Body, doc.Todos)
	}
	s.sender.mu.Lock()
	defer s.sender.mu.Unlock()
	for _, u := range s.sender.updates {
		if p, ok := u.(acp.PlanUpdate); ok && p.Meta[plans.MetaPlanSlug] == slug {
			return nil
		}
	}
	return fmt.Errorf("no plan update names the plan %q", slug)
}

func (s *cursorProviderState) personWasAsked(prompt, options string) error {
	s.sender.mu.Lock()
	defer s.sender.mu.Unlock()
	if len(s.sender.questions) != 1 || len(s.sender.questions[0].Questions) != 1 {
		return fmt.Errorf("questions asked = %+v, want one", s.sender.questions)
	}
	q := s.sender.questions[0].Questions[0]
	var labels []string
	for _, o := range q.Options {
		labels = append(labels, o.Label)
	}
	if q.Question != prompt || strings.Join(labels, ", ") != options {
		return fmt.Errorf("the question = %q with %q, want %q with %q", q.Question, strings.Join(labels, ", "), prompt, options)
	}
	return nil
}

// agentWasTold reads the client's answer to the agent's request from the
// agent's own log: the option the person picked, by the id the agent gave it.
func (s *cursorProviderState) agentWasTold(label string) error {
	id, ok := s.optionIDs[label]
	if !ok {
		return fmt.Errorf("the agent offered no option %q", label)
	}
	for _, r := range acptest.ReadLog(s.t, s.logPath) {
		if r.Method != "" || !strings.Contains(string(r.Result), `"answered"`) {
			continue
		}
		var res struct {
			Outcome struct {
				Answers []struct {
					QuestionID        string   `json:"questionId"`
					SelectedOptionIDs []string `json:"selectedOptionIds"`
				} `json:"answers"`
			} `json:"outcome"`
		}
		if err := json.Unmarshal(r.Result, &res); err != nil {
			return err
		}
		a := res.Outcome.Answers
		if len(a) != 1 || a[0].QuestionID != "q1" || len(a[0].SelectedOptionIDs) != 1 || a[0].SelectedOptionIDs[0] != id {
			return fmt.Errorf("the agent was told %s, want the option %q of q1", r.Result, id)
		}
		return nil
	}
	return fmt.Errorf("the agent got no answer to its question")
}

func TestCursorProviderFeature(t *testing.T) {
	s := &cursorProviderState{t: t}
	suite := godog.TestSuite{
		Name: "cursor-provider",
		ScenarioInitializer: func(sc *godog.ScenarioContext) {
			sc.Before(func(ctx context.Context, _ *godog.Scenario) (context.Context, error) {
				s.reset()
				return ctx, nil
			})
			sc.Step(`^a Cursor provider whose agent hands over the plan "([^"]*)" with the steps "([^"]*)"$`, s.handsOverPlan)
			sc.Step(`^a Cursor provider whose agent reports the step "([^"]*)" as "([^"]*)"$`, s.reportsStep)
			sc.Step(`^a Cursor provider whose agent asks "([^"]*)" with the options "([^"]*)"$`, s.asksQuestion)
			sc.Step(`^the session's plan lists the steps "([^"]*)"$`, s.planListsSteps)
			sc.Step(`^a session asks "([^"]*)"$`, s.asks)
			sc.Step(`^a session asks "([^"]*)" and the person picks "([^"]*)"$`, s.asksAndPicks)
			sc.Step(`^the agent heard "([^"]*)"$`, s.agentHeard)
			sc.Step(`^the session's plan lists "([^"]*)"$`, s.planLists)
			sc.Step(`^the plan "([^"]*)" named "([^"]*)" is kept with the session$`, s.planKept)
			sc.Step(`^the person was asked "([^"]*)" with the options "([^"]*)"$`, s.personWasAsked)
			sc.Step(`^the agent was told the option "([^"]*)"$`, s.agentWasTold)
		},
		Options: &godog.Options{
			Format:   "pretty",
			Paths:    []string{"../../features/cursor_provider.feature"},
			TestingT: t,
			Output:   os.Stdout,
			Strict:   true,
		},
	}
	if suite.Run() != 0 {
		t.Fatal("Cursor provider feature failed")
	}
}
