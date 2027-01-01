import { t } from "../i18n/i18n";
import type { BackgroundTask, BackgroundTaskStatus } from "./types";

/**
 * Pure presentation helpers for background tasks. Kept out of the components so
 * the label, tone, and progress rules are testable and stay identical between
 * the tasks drawer and the transcript ticker card.
 */

/** Tone drives the status dot color and the row accent. */
export type TaskTone = "running" | "success" | "danger" | "warning" | "muted";

export function taskTone(status: BackgroundTaskStatus): TaskTone {
  switch (status) {
    case "queued":
    case "running":
      return "running";
    case "succeeded":
      return "success";
    case "failed":
    case "timed_out":
      return "danger";
    case "stopped":
      return "warning";
    default:
      return "muted";
  }
}

/** Short human label for a status, used in rows and in the ticker summary. */
export function taskStatusLabel(status: BackgroundTaskStatus): string {
  switch (status) {
    case "queued":
      return t("tasks.status.queued");
    case "running":
      return t("tasks.status.running");
    case "succeeded":
      return t("tasks.status.succeeded");
    case "failed":
      return t("tasks.status.failed");
    case "timed_out":
      return t("tasks.status.timedOut");
    case "stopped":
      return t("tasks.status.stopped");
    case "orphaned":
      return t("tasks.status.orphaned");
    default:
      return status;
  }
}

/** Compact duration in the same vocabulary the tool output uses (45s, 1m35s, 1h30m). */
export function formatDuration(seconds: number): string {
  const s = Math.max(0, Math.floor(seconds));
  if (s < 60) {
    return `${s}s`;
  }
  if (s < 3600) {
    const rem = s % 60;
    return rem ? `${Math.floor(s / 60)}m ${rem}s` : `${Math.floor(s / 60)}m`;
  }
  const rem = Math.floor((s % 3600) / 60);
  return rem ? `${Math.floor(s / 3600)}h ${rem}m` : `${Math.floor(s / 3600)}h`;
}

/**
 * Elapsed seconds for display. A running task keeps ticking between polls, so
 * the client extrapolates from `started_at`; a finished task keeps whatever the
 * server measured.
 */
export function displayElapsedSeconds(
  task: BackgroundTask,
  nowMs: number,
): number {
  if (!task.running) {
    return Math.max(0, task.elapsed_seconds);
  }
  const started = Date.parse(task.started_at);
  if (Number.isNaN(started)) {
    return Math.max(0, task.elapsed_seconds);
  }
  return Math.max(0, Math.floor((nowMs - started) / 1000));
}

/**
 * Progress toward the model's own estimate, clamped to 0..1. Returns null when
 * there is nothing honest to draw: no estimate, or the task already finished.
 */
export function estimateProgress(
  task: BackgroundTask,
  nowMs: number,
): number | null {
  if (!task.running) {
    return null;
  }
  const expected = task.expected_seconds || 0;
  if (expected <= 0) {
    return null;
  }
  const elapsed = displayElapsedSeconds(task, nowMs);
  return Math.min(1, Math.max(0, elapsed / expected));
}

/** One-line summary under a task label: elapsed, estimate, and how it ended. */
export function taskTimingLine(task: BackgroundTask, nowMs: number): string {
  const parts = [formatDuration(displayElapsedSeconds(task, nowMs))];
  if (task.expected_seconds && task.expected_seconds > 0) {
    parts.push(
      t("tasks.estimate", { value: formatDuration(task.expected_seconds) }),
    );
  }
  // Only a shell command has a real process exit code.
  if (
    !task.running &&
    !isAgentTask(task) &&
    !isServerTask(task) &&
    task.kind !== "automation" &&
    typeof task.exit_code === "number"
  ) {
    parts.push(t("tasks.exitCode", { code: task.exit_code }));
  }
  if (isOverdue(task, nowMs)) {
    parts.push(t("tasks.overdue"));
  }
  return parts.join(" · ");
}

/**
 * The word in a card's tag: what stands behind the task. An agent run is known by its
 * agent's name - a delegated memory run says `memory`, the goal supervisor's own child
 * `goal-verifier` - and a shell command by being one.
 */
export function taskTag(task: BackgroundTask): string {
  if (task.kind === "automation") return "JS";
  if (isAgentTask(task)) {
    return agentTaskName(task) || t("tasks.tag.agent");
  }
  if (isServerTask(task)) {
    return t("tasks.tag.server");
  }
  return t("tasks.tag.shell");
}

/**
 * The title of a card: the work itself. The pool labels an agent run
 * `agent <name>: <description>` and a memory run `memory: <task>`; the tag already
 * says the first half, so the title keeps the second. A run nobody described gets a
 * plain name rather than an empty title.
 */
export function taskTitle(task: BackgroundTask): string {
  const label = (task.label || "").trim();
  if (task.kind === "automation")
    return !label || label === "Automation task"
      ? t("tasks.automation")
      : label;
  if (!isAgentTask(task)) {
    return label || (task.command || "").trim();
  }
  const colon = label.indexOf(":");
  const head = colon >= 0 ? label.slice(0, colon).trim().toLowerCase() : "";
  const name = (agentTaskName(task) || "").toLowerCase();
  if (colon >= 0 && (head === "memory" || head === `agent ${name}`)) {
    return label.slice(colon + 1).trim() || t("tasks.untitledAgentRun");
  }
  if (!label || label.toLowerCase() === `agent ${name}`) {
    return t("tasks.untitledAgentRun");
  }
  return label;
}

/**
 * What the first line of a card says: the tag, or null when it would say nothing the
 * card does not, and the title, with the detail the line leaves to the hover text. A
 * scheduled run is labelled "<job> · <trigger> <when>" and its agent name is the job:
 * its line is the job alone, and how and when it started is the detail. An agent run
 * that names no agent would be tagged with the bare word "agent", which every agent
 * card is.
 */
export type TaskCardHeading = {
  tag: string | null;
  title: string;
  detail: string;
};

export function taskCardHeading(task: BackgroundTask): TaskCardHeading {
  const title = taskTitle(task);
  if (isAgentTask(task) && !task.agent?.system && !agentTaskName(task)) {
    return { tag: null, title, detail: "" };
  }
  const tag = taskTag(task);
  const name = tag.trim().toLowerCase();
  const lower = title.trim().toLowerCase();
  if (name && lower === name) {
    return { tag: null, title: title.trim(), detail: "" };
  }
  if (name && lower.startsWith(`${name} · `)) {
    const head = title.trim();
    return {
      tag: null,
      title: head.slice(0, name.length),
      detail: head.slice(name.length + 3).trim(),
    };
  }
  return { tag, title, detail: "" };
}

function parseTime(iso: string | undefined): Date | null {
  const at = iso ? new Date(iso) : null;
  return at && !Number.isNaN(at.getTime()) ? at : null;
}

function sameDay(a: Date, b: Date): boolean {
  return (
    a.getFullYear() === b.getFullYear() &&
    a.getMonth() === b.getMonth() &&
    a.getDate() === b.getDate()
  );
}

function clockOf(at: Date): string {
  return at.toLocaleTimeString(undefined, {
    hour: "2-digit",
    minute: "2-digit",
  });
}

function dayOf(at: Date): string {
  return at.toLocaleDateString(undefined, { day: "numeric", month: "short" });
}

/** HH:MM, with the date in front for a day other than today. */
function wallClock(at: Date, nowMs: number): string {
  return sameDay(at, new Date(nowMs))
    ? clockOf(at)
    : `${dayOf(at)}, ${clockOf(at)}`;
}

/**
 * The full start and end of a task for the hover text of its card: the date, the
 * time to the second, in the reader's locale; the end only once it has ended.
 */
export function taskTimesTitle(task: BackgroundTask): string[] {
  const full = (at: Date) =>
    at.toLocaleString(undefined, {
      year: "numeric",
      month: "short",
      day: "numeric",
      hour: "2-digit",
      minute: "2-digit",
      second: "2-digit",
    });
  const started = parseTime(task.started_at);
  const ended = task.running ? null : parseTime(task.finished_at);
  return [
    started ? t("tasks.startedTitle", { time: full(started) }) : "",
    ended ? t("tasks.finishedTitle", { time: full(ended) }) : "",
  ].filter(Boolean);
}

/** Wall clock of a finished task, HH:MM in the reader's locale; "" while it runs. */
export function taskFinishedClock(task: BackgroundTask): string {
  const ended = task.finished_at ? new Date(task.finished_at) : null;
  if (!ended || Number.isNaN(ended.getTime())) {
    return "";
  }
  return ended.toLocaleTimeString(undefined, {
    hour: "2-digit",
    minute: "2-digit",
  });
}

/**
 * The line under a card's title. A running task counts against its estimate; a finished
 * one says how it ended, how long it took and when. The exit code is left to the foot of
 * the open card, where the whole ending is read.
 */
/**
 * What an agent run's card says about its model calls: the model it runs on, by its
 * short name (the vendor prefix of `vendor/model` dropped, the full id kept for a
 * tooltip), and the tokens the calls have spent - input and output together, the way
 * a run's cost adds up. Null for a command, and for an agent row that names neither
 * (a server older than the fields).
 */
export type AgentUsage = {
  model: string;
  modelId: string;
  /** The reasoning level the run calls its model with; "" when the model offers none. */
  reasoning: string;
  tokens: number;
  inputTokens: number;
  outputTokens: number;
  incomplete?: boolean;
};

export function agentUsage(task: BackgroundTask): AgentUsage | null {
  const agent = task.agent;
  if (!agent) {
    return null;
  }
  const modelId = (agent.model || "").trim();
  const inputTokens = Math.max(0, Math.floor(Number(agent.input_tokens) || 0));
  const outputTokens = Math.max(
    0,
    Math.floor(Number(agent.output_tokens) || 0),
  );
  if (!modelId && inputTokens + outputTokens === 0) {
    return null;
  }
  const slash = modelId.lastIndexOf("/");
  return {
    model:
      slash >= 0 && slash < modelId.length - 1
        ? modelId.slice(slash + 1)
        : modelId,
    modelId,
    reasoning: (agent.reasoning || "").trim(),
    tokens: inputTokens + outputTokens,
    inputTokens,
    outputTokens,
    ...(agent.usage_incomplete ? { incomplete: true } : {}),
  };
}

/**
 * The meta line of a folded card: when the task started, then how long it has run
 * against what estimate, or how long it ran and when it ended; a day other than today
 * puts the date in front. The seconds and the full dates are the card's hover text
 * (taskTimesTitle). How it ended is not
 * written here: the dot in front of the title says it in colour, and an open card
 * names it first in its foot, next to the exit code and the duration.
 */
export function taskMetaLine(task: BackgroundTask, nowMs: number): string {
  const started = parseTime(task.started_at);
  const parts = started ? [wallClock(started, nowMs)] : [];
  if (task.automation) {
    parts.push(formatDuration(displayElapsedSeconds(task, nowMs)));
    parts.push(t("permission.meta.timeout", { seconds: task.timeout_seconds }));
    return parts.join(" · ");
  }
  if (task.running) {
    parts.push(taskTimingLine(task, nowMs));
    return parts.join(" · ");
  }
  parts.push(formatDuration(displayElapsedSeconds(task, nowMs)));
  const ended = parseTime(task.finished_at);
  if (ended) {
    // The end is dated only when it fell on another day than the start.
    parts.push(
      started && sameDay(started, ended)
        ? clockOf(ended)
        : wallClock(ended, nowMs),
    );
  }
  return parts.join(" · ");
}

/**
 * The error an open card shows above its output, or null. A command that exits
 * non-zero is recorded with the error "exit status N", which only repeats the exit code
 * the card's foot already names; any other error - a signal, a failed start, a panic of
 * a subagent - is news and is shown.
 */
export function taskErrorText(task: BackgroundTask): string | null {
  const error = (task.error || "").trim();
  if (!error) {
    return null;
  }
  const restated = /^exit status (-?\d+)$/i.exec(error);
  if (restated && Number(restated[1]) === task.exit_code) {
    return null;
  }
  return error;
}

/**
 * Overdue is recomputed client-side so the badge appears between polls rather
 * than only after the next refresh.
 */
export function isOverdue(task: BackgroundTask, nowMs: number): boolean {
  if (!task.running) {
    return false;
  }
  const expected = task.expected_seconds || 0;
  if (expected <= 0) {
    return false;
  }
  return displayElapsedSeconds(task, nowMs) > expected;
}

/**
 * Poll cadence: fast while something is in flight so the ticker feels live,
 * slow otherwise so an idle drawer is not a busy loop.
 */
export const TASKS_POLL_ACTIVE_MS = 2500;
export const TASKS_POLL_IDLE_MS = 15000;

export function tasksPollIntervalMs(runningCount: number): number {
  return runningCount > 0 ? TASKS_POLL_ACTIVE_MS : TASKS_POLL_IDLE_MS;
}

/**
 * A background subagent is blocked on a permission prompt its parent chat can
 * answer. The task keeps reporting itself as running while it waits - it is,
 * and its timeout still applies - so "waiting" is a state on top of running,
 * not instead of it. A prompt missing either id cannot be answered, so it is
 * not one.
 */
export function isAwaitingPermission(task: BackgroundTask): boolean {
  const pending = task.pending_permission;
  return (
    task.running &&
    !!pending &&
    !!(pending.sessionId || "").trim() &&
    !!(pending.toolCall?.toolCallId || "").trim()
  );
}

/**
 * Ordered purely by when the task was started, newest first. Running tasks are
 * not floated to the top: they already live in their own section, and mixing
 * two orderings makes a list that never sits still to read.
 */
export function sortTasksByStart(tasks: BackgroundTask[]): BackgroundTask[] {
  return [...tasks].sort(
    (a, b) => (Date.parse(b.started_at) || 0) - (Date.parse(a.started_at) || 0),
  );
}

/**
 * Splits a session's tasks the way the panel shows them: what is happening now,
 * and the history behind it. Both halves keep start-time order.
 */
export function groupTasks(tasks: BackgroundTask[]): {
  running: BackgroundTask[];
  finished: BackgroundTask[];
} {
  const ordered = sortTasksByStart(tasks);
  return {
    running: ordered.filter((t) => t.running),
    finished: ordered.filter((t) => !t.running),
  };
}

/** A preview server (`preview_server`): goroutines of coddy, not a process. */
export function isServerTask(task: BackgroundTask): boolean {
  return task.kind === "server";
}

/**
 * The address of a preview server, for a link. Only an http(s) address comes back:
 * the value travels through the session bundle, and a link is no place to trust it.
 */
export function serverTaskUrl(task: BackgroundTask): string {
  const raw = (task.url || "").trim();
  if (!isServerTask(task) || !/^https?:\/\//i.test(raw)) {
    return "";
  }
  return raw;
}

/** A subagent run in the pool, as opposed to a shell command. */
export function isAgentTask(task: BackgroundTask): boolean {
  return task.kind === "agent";
}

/** Definition name of an agent task; empty for commands. */
export function agentTaskName(task: BackgroundTask): string {
  return isAgentTask(task) ? (task.agent?.name || "").trim() : "";
}

/**
 * Child session an agent task can be opened on, or null when there is nothing
 * to open: a command task, or an agent row whose child session is not known.
 */
export function agentTranscriptSessionId(task: BackgroundTask): string | null {
  if (!isAgentTask(task)) {
    return null;
  }
  const sid = (task.agent?.session_id || "").trim();
  return sid ? sid : null;
}

/**
 * How many tasks a chat has and how many of them run right now, as its surfaces count
 * them: the live status line and the control in the chat header. A system task - the
 * goal supervisor's own children - is left out of both numbers, like
 * `Pool.RunningCount` leaves it out on the server: it is not work the model or the
 * operator started, and counting it would make every turn read as one running task.
 */
export function countTasks(tasks: readonly BackgroundTask[]): {
  running: number;
  total: number;
} {
  let running = 0;
  let total = 0;
  for (const task of tasks) {
    if (task.agent?.system) {
      continue;
    }
    total++;
    if (task.running) {
      running++;
    }
  }
  return { running, total };
}

/** The running half of `countTasks`. */
export function countRunningTasks(tasks: readonly BackgroundTask[]): number {
  return countTasks(tasks).running;
}
