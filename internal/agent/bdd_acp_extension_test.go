package agent

// Godog harness for features/acp_extension.feature: the real Agent.Run on an
// acp row that lists an extension, the scripted ACP agent of
// internal/llm/acptest sending the extension's requests, and a sender in the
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
	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	"github.com/EvilFreelancer/coddy-agent/internal/llm/acptest"
	"github.com/EvilFreelancer/coddy-agent/internal/plans"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
)

// acpExtensionSender is acpSender with a person who picks an option of the
// questions asked.
type acpExtensionSender struct {
	*acpSender
	pick      string
	questions []acp.QuestionRequestParams
}

func (s *acpExtensionSender) RequestQuestion(_ context.Context, p acp.QuestionRequestParams) (*acp.QuestionResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.questions = append(s.questions, p)
	if s.pick == "" {
		return &acp.QuestionResult{}, nil
	}
	return &acp.QuestionResult{Answers: [][]string{{s.pick}}}, nil
}

type acpExtensionState struct {
	t          *testing.T
	scenario   int
	extensions []string
	turn       acptest.Turn
	// optionIDs are the ids the agent gave the options of its question, by
	// label.
	optionIDs map[string]string
	st        *session.State
	sender    *acpExtensionSender
	logPath   string
}

func (s *acpExtensionState) reset() {
	llm.StopACPAgents()
	s.scenario++
	s.extensions, s.turn, s.optionIDs, s.logPath = nil, acptest.Turn{}, nil, ""
	s.st = &session.State{
		ID: fmt.Sprintf("sess_acp_ext_%d", s.scenario), CWD: s.t.TempDir(), SessionDir: s.t.TempDir(), Mode: session.ModeAgent,
	}
	s.sender = &acpExtensionSender{acpSender: &acpSender{}}
}

// request scripts the agent's one turn: a request of method to the client.
func (s *acpExtensionState) request(extension, method string, params map[string]any) error {
	raw, err := json.Marshal(params)
	if err != nil {
		return err
	}
	s.extensions = []string{extension}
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

func (s *acpExtensionState) handsOverPlan(extension, name, steps string) error {
	var todos []map[string]string
	for i, step := range splitList(steps) {
		todos = append(todos, map[string]string{"id": fmt.Sprintf("%d", i+1), "content": step})
	}
	return s.request(extension, "cursor/create_plan", map[string]any{
		"toolCallId": "plan_1", "name": name, "overview": "Why the plan exists", "plan": "## Steps\n\nIn this order.", "todos": todos,
	})
}

func (s *acpExtensionState) reportsStep(extension, step, status string) error {
	return s.request(extension, "cursor/update_todos", map[string]any{
		"toolCallId": "todos_1", "merge": true, "todos": []map[string]string{{"id": "1", "content": step, "status": status}},
	})
}

func (s *acpExtensionState) asksQuestion(extension, prompt, options string) error {
	s.optionIDs = map[string]string{}
	var choices []map[string]string
	for i, label := range splitList(options) {
		id := fmt.Sprintf("option-%d", i+1)
		s.optionIDs[label] = id
		choices = append(choices, map[string]string{"id": id, "label": label})
	}
	return s.request(extension, "cursor/ask_question", map[string]any{
		"toolCallId": "ask_1", "questions": []map[string]any{{"id": "q1", "prompt": prompt, "options": choices}},
	})
}

func (s *acpExtensionState) planListsSteps(steps string) error {
	var entries []acp.PlanEntry
	for _, step := range splitList(steps) {
		entries = append(entries, acp.PlanEntry{Content: step, Status: "pending"})
	}
	s.st.SetPlan(entries)
	return nil
}

func (s *acpExtensionState) asks(text string) error {
	cfg, logPath := acpLoopConfig(s.t, acptest.Script{Turns: []acptest.Turn{s.turn}})
	cfg.Providers[0].ACP.Extensions = s.extensions
	s.logPath = logPath
	return runACPTurn(s.t, cfg, s.st, s.sender, text)
}

func (s *acpExtensionState) asksAndPicks(text, pick string) error {
	s.sender.pick = pick
	return s.asks(text)
}

func (s *acpExtensionState) agentHeard(outcome string) error {
	if got := acpLastAnswer(s.st); got != "client: "+outcome {
		return fmt.Errorf("the agent's answer = %q, want it to hear %q", got, outcome)
	}
	return nil
}

func (s *acpExtensionState) planLists(want string) error {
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

func (s *acpExtensionState) planKept(slug, name string) error {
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

func (s *acpExtensionState) personWasAsked(prompt, options string) error {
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
func (s *acpExtensionState) agentWasTold(label string) error {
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

func TestACPExtensionFeature(t *testing.T) {
	s := &acpExtensionState{t: t}
	suite := godog.TestSuite{
		Name: "acp-extension",
		ScenarioInitializer: func(sc *godog.ScenarioContext) {
			sc.Before(func(ctx context.Context, _ *godog.Scenario) (context.Context, error) {
				s.reset()
				return ctx, nil
			})
			sc.Step(`^an acp row with the extension "([^"]*)" whose agent hands over the plan "([^"]*)" with the steps "([^"]*)"$`, s.handsOverPlan)
			sc.Step(`^an acp row with the extension "([^"]*)" whose agent reports the step "([^"]*)" as "([^"]*)"$`, s.reportsStep)
			sc.Step(`^an acp row with the extension "([^"]*)" whose agent asks "([^"]*)" with the options "([^"]*)"$`, s.asksQuestion)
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
			Paths:    []string{"../../features/acp_extension.feature"},
			TestingT: t,
			Output:   os.Stdout,
			Strict:   true,
		},
	}
	if suite.Run() != 0 {
		t.Fatal("acp extension feature failed")
	}
}
