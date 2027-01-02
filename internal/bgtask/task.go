// Package bgtask runs session-scoped work that outlives a single tool call.
//
// A task is started through the pool, reports progress through snapshots, and
// keeps its captured output available until the session goes away. The pool
// deliberately knows nothing about shells: what a task actually is comes from a
// Runner, so the command runner shipped here can be joined later by other kinds
// of work (a spawned subagent, for instance) without reopening the pool.
package bgtask

import (
	"context"
	"strings"
	"time"
)

// Status is the lifecycle state of a task.
type Status string

const (
	// StatusQueued means the task was accepted but has not started yet.
	StatusQueued Status = "queued"
	// StatusRunning means the underlying work is in flight.
	StatusRunning Status = "running"
	// StatusSucceeded means the work finished with a zero exit code.
	StatusSucceeded Status = "succeeded"
	// StatusFailed means the work finished with a non-zero exit code or errored.
	StatusFailed Status = "failed"
	// StatusTimedOut means the hard timeout elapsed and the work was terminated.
	StatusTimedOut Status = "timed_out"
	// StatusStopped means an operator or the model terminated the work.
	StatusStopped Status = "stopped"
	// StatusOrphaned means the coddy process restarted while the work was in
	// flight, so the task is known only from what was persisted before the exit.
	StatusOrphaned Status = "orphaned"
)

// Finished reports whether the status is terminal.
func (s Status) Finished() bool {
	switch s {
	case StatusQueued, StatusRunning:
		return false
	default:
		return true
	}
}

// Kind distinguishes what a task runs.
type Kind string

const (
	// KindCommand is a shell command handed to the host interpreter.
	KindCommand Kind = "command"
	// KindAutomation is a detached JavaScript tool script.
	KindAutomation Kind = "automation"
	// KindAgent is a nested agent run: a child session driven by its own
	// ReAct loop. It is started through Pool.Launch by the agent runtime; the
	// pool schedules, times out, stops and persists it like a command.
	KindAgent Kind = "agent"
	// KindServer is an in-process HTTP server (the preview_server tool): a
	// listener and its goroutines rather than an OS process. It is started
	// through Pool.Launch and runs until it is stopped, unless the caller gave
	// it a timeout.
	KindServer Kind = "server"
)

// AgentInfo identifies the subagent a KindAgent task runs. It is set on the
// Spec before the task is admitted, so every snapshot the pool publishes or
// persists carries the child session id from the first one.
type AgentInfo struct {
	// Name is the subagent definition name, or the name of a system agent.
	Name string `json:"name"`
	// SessionID is the child session that holds the run's transcript.
	SessionID string `json:"session_id,omitempty"`
	// System marks a run the runtime started on its own behalf (the goal
	// supervisor's children) rather than a delegation the model asked for. A
	// system task
	// is admitted past the per-session cap and never counted against it, is
	// hidden from the model-facing pool tools, and is told apart in the
	// Tasks drawer by this flag rather than by its name.
	System bool `json:"system,omitempty"`
	// Model is the model the child runs on, as the runtime resolved it at the
	// launch: the definition's, the job's or the parent's.
	Model string `json:"model,omitempty"`
	// Reasoning is the reasoning level the child calls its model with, as the
	// runtime resolved it at the launch (the selection the model offers, else
	// its default level); empty for a model that offers none.
	Reasoning string `json:"reasoning,omitempty"`
	// InputTokens and OutputTokens are what the child's model calls have spent so
	// far: the input every call sent, summed, and the output generated, the call in
	// flight estimated until the provider reports it. The run reports them as it
	// goes (Pool.SetAgentUsage); the record keeps the final figures.
	InputTokens  int `json:"input_tokens,omitempty"`
	OutputTokens int `json:"output_tokens,omitempty"`
	// UsageIncomplete means at least one completed call did not report usage.
	UsageIncomplete bool `json:"usage_incomplete,omitempty"`
	// Worktree is the git worktree a child with isolation worktree works
	// in, and Branch its branch; both empty for a child in the parent's
	// folder. The worktree may be gone once the run ends: a run that left
	// nothing in it removes it.
	Worktree string `json:"worktree,omitempty"`
	Branch   string `json:"branch,omitempty"`
}

// Spec describes work handed to the pool.
type Spec struct {
	// DispatchDepth is the originating delegation depth for a wake.
	DispatchDepth int `json:"-"`
	// Context bounds startup work such as reading the user's shell environment.
	// It is not persisted and does not control the task after Start returns.
	Context   context.Context
	SessionID string
	Kind      Kind
	// Label is the short human-facing name shown in the tasks drawer. The pool
	// derives one from the command when it is empty.
	Label string
	// Command is the shell command for KindCommand or the script for KindAutomation.
	Command string
	// CWD is the working directory for the work.
	CWD string
	// ToolCallID links the task back to the transcript row that started it.
	ToolCallID string
	// ExpectedSeconds is the model's own estimate of how long the work takes.
	// It is advisory: it drives the status ticker and the overdue flag, and
	// nothing else. TimeoutSeconds is what actually terminates the work.
	ExpectedSeconds int
	// TimeoutSeconds is the hard limit. Zero asks the pool to derive one.
	TimeoutSeconds int
	// NoTimeout asks for work that runs until something stops it: a server the
	// operator wants to keep open has no duration to estimate. With it set, a
	// zero TimeoutSeconds means no limit, and an explicit one is honoured
	// verbatim, past the configured ceiling - that ceiling bounds runaway
	// commands, not work whose whole point is to stay up.
	NoTimeout bool
	// URL is where a KindServer task answers. It is known before the task is
	// admitted, because the listener is opened first.
	URL string
	// NotifyOnFinish asks the pool to wake the agent when this task reaches a
	// terminal state. Model-started background work defaults to this where a
	// waker is available; an explicit false in a tool call disables it.
	NotifyOnFinish bool
	// StartedAt is when the work actually began, for work the pool is adopting
	// rather than launching. Zero means now. Without it an adopted task reports
	// an elapsed time short by however long it ran in the foreground, and its
	// overdue and silence hints are wrong by the same amount.
	StartedAt time.Time
	// Agent identifies the subagent for KindAgent tasks; nil for commands.
	Agent *AgentInfo
}

// Snapshot is an immutable view of a task, safe to hand to callers and to
// serialise for the HTTP surface and the on-disk record.
type Snapshot struct {
	// DispatchDepth is process-local wake metadata, never serialized.
	DispatchDepth   int        `json:"-"`
	ID              string     `json:"id"`
	SessionID       string     `json:"session_id"`
	Kind            Kind       `json:"kind"`
	Label           string     `json:"label"`
	Command         string     `json:"command,omitempty"`
	CWD             string     `json:"cwd,omitempty"`
	ToolCallID      string     `json:"tool_call_id,omitempty"`
	Status          Status     `json:"status"`
	ExitCode        *int       `json:"exit_code,omitempty"`
	Error           string     `json:"error,omitempty"`
	StartedAt       time.Time  `json:"started_at"`
	FinishedAt      *time.Time `json:"finished_at,omitempty"`
	ExpectedSeconds int        `json:"expected_seconds,omitempty"`
	TimeoutSeconds  int        `json:"timeout_seconds"`
	OutputBytes     int64      `json:"output_bytes"`
	OutputTruncated bool       `json:"output_truncated"`
	NotifyOnFinish  bool       `json:"notify_on_finish,omitempty"`
	// WokeAgent is set once the task's outcome started a turn: notify_on_finish
	// kept its promise (Pool.MarkWokeAgent). A finished task keeps its bell in
	// the Tasks panel and in /tasks on it.
	WokeAgent bool `json:"woke_agent,omitempty"`

	// Agent identifies the subagent behind a KindAgent task, including the
	// child session that holds its transcript. Nil for commands.
	Agent *AgentInfo `json:"agent,omitempty"`

	// URL is where a KindServer task answers; empty for everything else.
	URL string `json:"url,omitempty"`

	// PID leads the process group the task runs in. It is persisted so a fresh
	// coddy can tell a record whose processes died with the previous run from
	// one whose processes are still on this machine, and reach the latter.
	PID int `json:"pid,omitempty"`

	// ProcessStartedAt is the exact OS creation time used to prove that a
	// persisted pid still belongs to this task. Persistence writes it to the
	// private meta record; the public HTTP snapshot deliberately omits it.
	ProcessStartedAt time.Time `json:"-"`

	// LastOutputAt is when the task last wrote anything. A task can be running
	// and stuck at the same time; silence is the only signal available without
	// knowing what the command is supposed to do.
	LastOutputAt *time.Time `json:"last_output_at,omitempty"`
}

// SystemTask reports whether the runtime started this task on its own behalf
// (see AgentInfo.System).
func (s Snapshot) SystemTask() bool {
	return s.Agent != nil && s.Agent.System
}

// SilentFor reports how long the task has produced nothing. It is zero for a
// task that never wrote at all, since there is no silence to measure against.
func (s Snapshot) SilentFor(now time.Time) time.Duration {
	if s.LastOutputAt == nil || s.Status.Finished() {
		return 0
	}
	if now.Before(*s.LastOutputAt) {
		return 0
	}
	return now.Sub(*s.LastOutputAt)
}

// Elapsed is how long the task has been running, or how long it ran in total
// once it finished.
func (s Snapshot) Elapsed(now time.Time) time.Duration {
	if s.StartedAt.IsZero() {
		return 0
	}
	end := now
	if s.FinishedAt != nil {
		end = *s.FinishedAt
	}
	if end.Before(s.StartedAt) {
		return 0
	}
	return end.Sub(s.StartedAt)
}

// Overdue reports whether a still-running task has outlived the model's own
// estimate. An unfinished task without an estimate is never overdue.
func (s Snapshot) Overdue(now time.Time) bool {
	if s.Status.Finished() || s.ExpectedSeconds <= 0 {
		return false
	}
	return s.Elapsed(now) > time.Duration(s.ExpectedSeconds)*time.Second
}

// deriveLabel turns a command into a short drawer label.
func deriveLabel(spec Spec) string {
	if label := strings.TrimSpace(spec.Label); label != "" {
		return label
	}
	command := strings.TrimSpace(spec.Command)
	if command == "" {
		if spec.Kind == KindAgent && spec.Agent != nil && strings.TrimSpace(spec.Agent.Name) != "" {
			return "agent " + strings.TrimSpace(spec.Agent.Name)
		}
		if url := strings.TrimSpace(spec.URL); url != "" {
			return url
		}
		return string(spec.Kind)
	}
	if idx := strings.IndexAny(command, "\r\n"); idx >= 0 {
		command = strings.TrimSpace(command[:idx])
	}
	const maxLabel = 60
	if len(command) > maxLabel {
		return command[:maxLabel-1] + "…"
	}
	return command
}
