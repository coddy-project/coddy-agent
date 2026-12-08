package tools

import (
	"context"
	"strings"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/tooling"
)

func TestSessionGoalToolMapsActionsToTheSessionRuntime(t *testing.T) {
	var got []tooling.GoalControl
	env := &tooling.Env{ControlGoal: func(_ context.Context, req tooling.GoalControl) (string, error) {
		got = append(got, req)
		return "ok", nil
	}}
	tool := SessionGoalTool(nil)
	for _, args := range []string{"", `{}`, `{"action":"show"}`} {
		if _, err := tool.Execute(context.Background(), args, env); err != nil {
			t.Fatalf("show %q: %v", args, err)
		}
	}
	_, err := tool.Execute(context.Background(), `{"action":"set","objective":"  ship it  ","model":" fake/b ","reasoning":" HIGH ","then_file":" next.md "}`, env)
	if err != nil {
		t.Fatal(err)
	}
	_, err = tool.Execute(context.Background(), `{"action":"resume","model":"fake/a"}`, env)
	if err != nil {
		t.Fatal(err)
	}
	for _, action := range []string{"pause", "clear"} {
		if _, err := tool.Execute(context.Background(), `{"action":"`+action+`"}`, env); err != nil {
			t.Fatalf("%s: %v", action, err)
		}
	}
	if len(got) != 7 {
		t.Fatalf("calls = %+v", got)
	}
	for i := 0; i < 3; i++ {
		if got[i].Action != "show" {
			t.Errorf("call %d action = %q", i, got[i].Action)
		}
	}
	set := got[3]
	if set.Action != "set" || set.Objective != "ship it" || set.Model != "fake/b" || set.Reasoning != "high" || set.ThenFile != "next.md" {
		t.Fatalf("set = %+v", set)
	}
	if got[4].Action != "resume" || got[4].Model != "fake/a" || got[5].Action != "pause" || got[6].Action != "clear" {
		t.Fatalf("calls = %+v", got)
	}
}

func TestSessionGoalToolRefusesBadInputOrAnUnavailableRuntime(t *testing.T) {
	tool := SessionGoalTool(nil)
	if _, err := tool.Execute(context.Background(), `{}`, &tooling.Env{}); err == nil {
		t.Error("show was accepted without a runtime")
	}
	calls := 0
	env := &tooling.Env{ControlGoal: func(context.Context, tooling.GoalControl) (string, error) {
		calls++
		return "", nil
	}}
	for _, args := range []string{`{"action":`, `{"action":"replace"}`, `{"action":"set","objective":`} {
		if _, err := tool.Execute(context.Background(), args, env); err == nil {
			t.Errorf("%q was accepted", args)
		}
	}
	if calls != 0 {
		t.Fatalf("malformed input reached the runtime %d times", calls)
	}
}

func TestSessionGoalToolRefusesArgumentsOutsideTheirAction(t *testing.T) {
	calls := 0
	env := &tooling.Env{ControlGoal: func(context.Context, tooling.GoalControl) (string, error) {
		calls++
		return "", nil
	}}
	tool := SessionGoalTool(nil)
	for _, args := range []string{
		`{"action":"resume","objective":"another"}`,
		`{"action":"resume","then_file":"next.md"}`,
		`{"action":"pause","model":"fake/b"}`,
		`{"action":"clear","reasoning":"high"}`,
		`{"action":"show","objective":"another"}`,
	} {
		if _, err := tool.Execute(context.Background(), args, env); err == nil {
			t.Errorf("%q was accepted", args)
		}
	}
	if calls != 0 {
		t.Fatalf("refused calls reached the runtime %d times", calls)
	}
}

func TestSessionGoalToolDescribesSupervisorChoiceAndUserControl(t *testing.T) {
	levels := []string{"low", "high"}
	cfg := &config.Config{Models: []config.ModelEntry{{Model: "fake/a", ReasoningLevels: &levels}}}
	tool := SessionGoalTool(cfg)
	for _, want := range []string{"only when the user asks", "supervisor", "fake/a", "low, high", "after the current turn"} {
		if !strings.Contains(tool.Definition.Description, want) {
			t.Errorf("description %q does not contain %q", tool.Definition.Description, want)
		}
	}
	if tool.RequiresPermission {
		t.Fatal("managing the session's own goal must not add a permission prompt")
	}
	if _, ok := NewRegistryFor(cfg).Get(ToolSessionGoal); !ok {
		t.Fatal("session_goal is not registered")
	}
}
