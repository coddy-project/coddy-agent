//go:build http

package httpserver

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"

	"github.com/cucumber/godog"

	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
)

func TestSessionPromptHistoryFeature(t *testing.T) {
	suite := godog.TestSuite{
		Name: "session_prompt_history",
		ScenarioInitializer: func(sc *godog.ScenarioContext) {
			var srv *Server
			var sid string
			var rec *httptest.ResponseRecorder
			sc.Step(`^a session with two prompts separated by a tool result, a compaction, a wake, and a goal turn$`, func() {
				srv, sid = pagedSessionOf(t, 1, func(st *session.State, _ int) bool {
					for _, msg := range []llm.Message{
						{Role: llm.RoleUser, Content: "## Review the **API**"},
						{Role: llm.RoleAssistant, Content: "Looking up the API"},
						{Role: llm.RoleTool, Content: "Tool output"},
						{Role: llm.RoleUser, Content: "Generated summary", CompactionSummary: true},
						{Role: llm.RoleUser, Content: "Generated wake", BackgroundWake: &llm.BackgroundWake{Tasks: []llm.BackgroundWakeTask{{ID: "bg_1", Status: "succeeded"}}}},
						{Role: llm.RoleUser, Content: "Generated goal turn", GoalTurn: &llm.GoalTurn{Kind: "kickoff", Objective: "Review the API"}},
						{Role: llm.RoleUser, Content: "Check the\nedge cases"},
					} {
						st.AddMessage(msg)
					}
					return true
				})
			})
			sc.Step(`^I request the session's prompt history$`, func() {
				rec = httptest.NewRecorder()
				srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/coddy/sessions/"+sid+"/messages?prompts=1&limit=1", nil))
			})
			sc.Step(`^the response contains only these prompt previews in order:$`, func(table *godog.Table) error {
				if rec.Code != http.StatusOK {
					return fmt.Errorf("GET prompt history: status %d: %s", rec.Code, rec.Body)
				}
				var body map[string]json.RawMessage
				if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
					return err
				}
				if len(body) != 1 || body["prompts"] == nil {
					return fmt.Errorf("want only the prompts field; got %s", rec.Body)
				}
				var prompts []struct {
					Turn int    `json:"turn"`
					Text string `json:"text"`
				}
				if err := json.Unmarshal(body["prompts"], &prompts); err != nil {
					return err
				}
				if len(prompts) != len(table.Rows)-1 {
					return fmt.Errorf("got %d previews, want %d", len(prompts), len(table.Rows)-1)
				}
				for i, row := range table.Rows[1:] {
					if got := prompts[i]; strconv.Itoa(got.Turn) != row.Cells[0].Value || got.Text != row.Cells[1].Value {
						return fmt.Errorf("preview %d: got %+v, want turn %s text %q", i, got, row.Cells[0].Value, row.Cells[1].Value)
					}
				}
				return nil
			})
		},
		Options: &godog.Options{Format: "pretty", Paths: []string{"../../features/session_prompt_history.feature"}, TestingT: t, Strict: true},
	}
	if suite.Run() != 0 {
		t.Fatal("session prompt history feature failed")
	}
}
