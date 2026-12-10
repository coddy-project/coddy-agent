package session

import (
	"context"
	"fmt"
	"strings"
)

// ControlGoal backs the session_goal tool. Reading, pausing and clearing take
// effect immediately. Set and resume enter the same after-turn queue as an
// operator's /goal command, so their kickoff never runs beside the current turn.
// A later pause or clear reconciles mutations still waiting in that queue.
func (m *Manager) ControlGoal(_ context.Context, sessionID string, cmd GoalCommand) (string, error) {
	st := m.getSession(strings.TrimSpace(sessionID))
	if st == nil {
		return "", fmt.Errorf("session not found: %s", sessionID)
	}
	opts := &PromptRunOpts{Restriction: st.GetTurnRestriction()}
	switch cmd.Kind {
	case GoalCommandShow:
		_, _, notice, err := m.applyGoalCommand(st, cmd, nil, opts)
		return notice, err
	case GoalCommandClear:
		if err := validateGoalCommandAccess(cmd, opts); err != nil {
			return "", err
		}
		if _, err := st.takeQueuedGoalCommands(nil); err != nil {
			return "", err
		}
		_, _, notice, err := m.applyGoalCommand(st, cmd, nil, opts)
		return notice, err
	case GoalCommandPause:
		if err := validateGoalCommandAccess(cmd, opts); err != nil {
			return "", err
		}
		var prepared preparedGoalCommand
		pending, err := st.takeQueuedGoalCommands(func(cmd GoalCommand) error {
			var err error
			prepared, err = m.prepareGoalCommand(st, cmd, opts)
			return err
		})
		if err != nil {
			return "", err
		}
		var latestSet *GoalCommand
		for i := range pending {
			if pending[i].Kind == GoalCommandSet {
				latestSet = &pending[i]
			}
		}
		if latestSet != nil {
			goal := prepared.goal
			goal.Start = goalStartFor(st.GetCWD())
			goal.Status = GoalPaused
			goal.StatusReason = "paused by the operator"
			st.SetGoalWithNotice(goal, "Goal paused: "+goal.Objective)
			return "Goal paused: " + goal.Objective, nil
		}
		_, _, notice, err := m.applyGoalCommand(st, cmd, nil, opts)
		return notice, err
	case GoalCommandSet, GoalCommandResume:
		if _, err := m.prepareGoalCommand(st, cmd, opts); err != nil {
			return "", err
		}
		if _, err := st.enqueueGoalCommand(cmd, goalCommandText(cmd)); err != nil {
			return "", err
		}
		if cmd.Kind == GoalCommandSet {
			return fmt.Sprintf("Goal set queued: %s. It starts after the current turn.", cmd.Objective), nil
		}
		return fmt.Sprintf("Goal resume queued: %s. It starts after the current turn.", st.GetGoal().Objective), nil
	default:
		return "", fmt.Errorf("unsupported goal command")
	}
}

// goalCommandText is the queue and transcript representation of a structured
// command. The Goal pointer remains authoritative when the supervisor reads it.
func goalCommandText(cmd GoalCommand) string {
	var b strings.Builder
	b.WriteString("/goal")
	if cmd.Kind == GoalCommandResume {
		b.WriteString(" resume")
	}
	if cmd.Model != "" {
		b.WriteString(" --model ")
		b.WriteString(cmd.Model)
	}
	if cmd.Reasoning != "" {
		b.WriteString(" --reasoning ")
		b.WriteString(cmd.Reasoning)
	}
	if cmd.ThenFile != "" {
		b.WriteString(" --then-file ")
		b.WriteString(cmd.ThenFile)
	}
	if cmd.Kind == GoalCommandSet {
		b.WriteString(" ")
		b.WriteString(cmd.Objective)
	}
	return b.String()
}
