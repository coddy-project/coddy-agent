package agent

import (
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/llm"
)

func TestOptionIDForAnswerToleratesMismatchedLabels(t *testing.T) {
	opts := []llm.QuestionChoice{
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
