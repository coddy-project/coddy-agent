package agent

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/acp"
	"github.com/EvilFreelancer/coddy-agent/internal/llm/acpcursor"
	"github.com/EvilFreelancer/coddy-agent/internal/plans"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
)

func TestProviderPlanSlugCollisions(t *testing.T) {
	for _, names := range [][2]string{{"Refactor Tabs!", "Refactor Tabs?"}, {strings.Repeat("x", 64) + " A", strings.Repeat("x", 64) + " B"}, {"!!!", "???"}} {
		t.Run(names[0], func(t *testing.T) {
			dir := t.TempDir()
			st := &session.State{SessionDir: dir}
			for i, name := range names {
				a := &Agent{state: st}
				body := []string{"First plan", "Second plan"}[i]
				res, err := a.applyProviderPlan(acpcursor.PlanApplyRequest{Name: name, Plan: body})
				if err != nil || res.Outcome != "accepted" || res.PlanURI == "" {
					t.Fatalf("apply %q = %+v, %v", name, res, err)
				}
				messages := st.GetMessages()
				row := messages[len(messages)-1].PlanDocument
				if row == nil || res.PlanURI != "file://"+filepath.ToSlash(row.Path) {
					t.Fatalf("URI %q does not match transcript row %+v", res.PlanURI, row)
				}
			}
			first, err := plans.Read(dir, plans.SlugFromName(names[0], "plan"))
			if err != nil || first.Name != names[0] || first.Body != "First plan" {
				t.Fatalf("first plan was not preserved: %+v, %v", first, err)
			}
			rows := st.GetMessages()
			second, err := plans.Read(dir, rows[1].PlanDocument.Slug)
			if err != nil || second.Name != names[1] || second.Body != "Second plan" {
				t.Fatalf("second plan not stored: %+v, %v", second, err)
			}
		})
	}
}

func TestProviderPlanSlugFallsBackAfterNumericProbes(t *testing.T) {
	dir := t.TempDir()
	st := &session.State{SessionDir: dir}
	a := &Agent{state: st}
	base := strings.Repeat("x", 64)
	for i := 1; i <= 10; i++ {
		res, err := a.applyProviderPlan(acpcursor.PlanApplyRequest{Name: base})
		if err != nil || res.Outcome != "accepted" {
			t.Fatalf("apply %d = %+v, %v", i, res, err)
		}
	}
	rows := st.GetMessages()
	seen := make(map[string]bool)
	for i, row := range rows {
		slug := row.PlanDocument.Slug
		if seen[slug] || plans.ValidateSlug(slug) != nil {
			t.Fatalf("plan %d has duplicate or invalid slug %q", i+1, slug)
		}
		seen[slug] = true
		if i >= 8 {
			suffix := slug[strings.LastIndexByte(slug, '-')+1:]
			if strings.Trim(suffix, "0123456789") == "" {
				t.Errorf("plan %d kept probing numeric suffixes: %q", i+1, slug)
			}
		}
	}
}

func TestProviderTodoFallbackIDRoundTrip(t *testing.T) {
	st := &session.State{}
	st.SetPlan([]acp.PlanEntry{
		{Content: "Build", Status: "pending", Priority: "high"},
		{Content: "Tag", Status: "pending"},
	})
	apply := func(todos ...acpcursor.AgentTodo) []acpcursor.AgentTodo {
		t.Helper()
		a := &Agent{state: st}
		res, err := a.updateProviderTodos(acpcursor.TodoUpdateRequest{Merge: true, Todos: todos})
		if err != nil || res.Outcome != "accepted" || len(res.Todos) != 2 {
			t.Fatalf("update = %+v, %v; want two rows", res, err)
		}
		return res.Todos
	}
	initial := apply()
	if initial[0].ID == "" || initial[1].ID == "" || initial[0].ID == initial[1].ID {
		t.Fatalf("missing or duplicate fallback IDs: %+v", initial)
	}
	want := []acpcursor.AgentTodo{
		{ID: initial[0].ID, Content: "Build release", Status: "completed"},
		{ID: "provider-tag", Content: "Tag", Status: "in_progress"},
	}
	if got := apply(want...); !slices.Equal(got, want) {
		t.Errorf("merge = %+v, want %+v", got, want)
	}
	if got := apply(); !slices.Equal(got, want) {
		t.Errorf("empty merge = %+v, want %+v", got, want)
	}
	if got := st.GetPlan()[0].Priority; got != "high" {
		t.Errorf("renamed native row lost its priority: %q", got)
	}
}

func TestProviderTodoMergePreservesIDs(t *testing.T) {
	st := &session.State{}
	apply := func(merge bool, todos ...acpcursor.AgentTodo) []acpcursor.AgentTodo {
		t.Helper()
		// The agent is recreated every turn; the session plan is not.
		a := &Agent{state: st}
		res, err := a.updateProviderTodos(acpcursor.TodoUpdateRequest{Merge: merge, Todos: todos})
		if err != nil || res.Outcome != "accepted" {
			t.Fatalf("update = %+v, %v", res, err)
		}
		return res.Todos
	}
	apply(false,
		acpcursor.AgentTodo{ID: "provider-a", Content: "Same text"},
		acpcursor.AgentTodo{ID: "provider-b", Content: "Same text"},
	)
	want := []acpcursor.AgentTodo{
		{ID: "provider-a", Content: "Renamed", Status: "completed"},
		{ID: "provider-b", Content: "Same text", Status: "pending"},
		{ID: "provider-c", Content: "Same text", Status: "pending"},
	}
	if got := apply(true, want[0], want[2]); !slices.Equal(got, want) {
		t.Errorf("merge = %+v, want %+v", got, want)
	}
	if got := apply(true); !slices.Equal(got, want) {
		t.Errorf("empty merge = %+v, want %+v", got, want)
	}
	if got := st.GetPlan(); len(got) != 3 || got[0].Content != "Renamed" || got[0].Status != "completed" || got[1].Status != "pending" {
		t.Errorf("session plan = %+v", got)
	}
}

func TestProviderTodoMergeWithLegacyPlan(t *testing.T) {
	st := &session.State{}
	st.SetPlan([]acp.PlanEntry{
		{Content: "Build", Status: "pending", Priority: "high"},
		{Content: "Tag", Status: "pending"},
	})
	a := &Agent{state: st}
	res, err := a.updateProviderTodos(acpcursor.TodoUpdateRequest{Merge: true, Todos: []acpcursor.AgentTodo{
		{ID: "2", Content: "Build", Status: "done"},
	}})
	if err != nil || len(res.Todos) != 2 || res.Todos[0].ID != "2" || res.Todos[1].ID == "2" {
		t.Fatalf("merge = %+v, %v; want two distinct IDs with explicit ID 2 preserved", res, err)
	}
	if got := st.GetPlan()[0]; got.Status != "completed" || got.Priority != "high" {
		t.Errorf("legacy entry = %+v", got)
	}
	res, err = a.updateProviderTodos(acpcursor.TodoUpdateRequest{Merge: true, Todos: []acpcursor.AgentTodo{
		{Content: " Build ", Status: "doing"},
	}})
	if err != nil || res.Todos[0] != (acpcursor.AgentTodo{ID: "2", Content: "Build", Status: "in_progress"}) {
		t.Errorf("ID-less merge = %+v, %v", res, err)
	}
}

func TestOptionIDForAnswerToleratesMismatchedLabels(t *testing.T) {
	opts := []acpcursor.QuestionChoice{
		{ID: "a", Label: "Alpha"},
		{ID: "b", Label: "Beta"},
	}
	if got := optionIDForAnswer(opts, "alpha"); got != "a" {
		t.Fatalf("label match → %q", got)
	}
	if got := optionIDForAnswer(opts, "B"); got != "b" {
		t.Fatalf("id match → %q", got)
	}
	if got := optionIDForAnswer(opts, "something else"); got != "something else" {
		t.Fatalf("passthrough → %q", got)
	}
	if got := optionIDForAnswer(nil, "free"); got != "free" {
		t.Fatalf("no options → %q", got)
	}
}

func TestNormalizeTodoStatusAliases(t *testing.T) {
	cases := map[string]string{
		"DONE":        "completed",
		"in-progress": "in_progress",
		"canceled":    "cancelled",
		"todo":        "pending",
		"weird":       "pending",
		"":            "pending",
		"completed":   "completed",
	}
	for in, want := range cases {
		if got := normalizeTodoStatus(in); got != want {
			t.Fatalf("%q → %q, want %q", in, got, want)
		}
	}
}
