import { t } from "../i18n/i18n";
import type { TaskLine } from "../chat/structuredToolDisplay";
import type { BackgroundTask, BackgroundTaskStatus } from "./types";

const statuses: readonly string[] = [
  "queued",
  "running",
  "succeeded",
  "failed",
  "timed_out",
  "stopped",
  "orphaned",
] satisfies BackgroundTaskStatus[];

export function transcriptTask(
  line: TaskLine,
  task?: BackgroundTask,
): BackgroundTask | null {
  if (!statuses.includes(line.status)) return null;
  const current = task?.id === line.id ? task : undefined;
  const status = line.status as BackgroundTaskStatus;
  return {
    session_id: "",
    kind: line.url ? "server" : "",
    label: line.label,
    ...(line.url ? { url: line.url } : {}),
    timeout_seconds: 0,
    output_bytes: 0,
    output_truncated: false,
    ...current,
    id: line.id,
    status,
    running: status === "running" || status === "queued",
    started_at: "",
    elapsed_seconds: 0,
    overdue: false,
  };
}

/** Only recognize the tool's first response line, never ids mentioned in output. */
export function transcriptLaunchTask(
  name: string,
  result: string,
  args: Record<string, unknown> | null,
  description?: string,
): BackgroundTask | null {
  const firstLine = result.split(/\r?\n/, 1)[0] ?? "";
  const command =
    name === "run_command" && args?.background === true
      ? /^Started background task (bg_[\w-]+): (.+)$/.exec(firstLine)
      : null;
  const agent =
    name === "spawn_agent"
      ? /^(?:Started|Resumed) subagent (.+) as background task (bg_[\w-]+) \(child session ([^\s)]+)\)\.$/.exec(
          firstLine,
        )
      : null;
  const adopted =
    name === "run_command" &&
    typeof args?.command === "string" &&
    result.includes("\nOutput captured so far:")
      ? /^Command still running after [0-9smh]+\. It was NOT cancelled: it now runs as background task (bg_[\w-]+) \(hard timeout [0-9smh]+\)\.$/.exec(
          firstLine,
        )
      : null;
  const id = command?.[1] ?? agent?.[2] ?? adopted?.[1];
  const label =
    (adopted || command) && typeof args?.command === "string"
      ? args.command
      : (command?.[2] ?? agent?.[1]);
  if (!id || !label) return null;
  const task = transcriptTask({
    id,
    label: description || label,
    status: "running",
    url: "",
    detail: "",
    note: "",
  });
  return task
    ? {
        ...task,
        kind: agent ? "agent" : "shell",
        ...(agent
          ? { agent: { name: label, session_id: agent[3] ?? "" } }
          : { command: label }),
      }
    : null;
}

// Only the pool's metadata follows this grammar. Never translate the label or output.
export function taskLineDetail(detail: string): string {
  const match =
    /^elapsed ([0-9smh]+)(?:, estimated ([0-9smh]+))?(?:, exit (-?\d+))?$/.exec(
      detail,
    );
  if (!match) return detail;
  return [
    t("toolPreview.elapsed", { value: match[1] ?? "" }),
    match[2] && t("toolPreview.estimated", { value: match[2] }),
    match[3] && t("tasks.exitCode", { code: match[3] }),
  ]
    .filter(Boolean)
    .join(", ");
}

export function taskLineNote(note: string): string {
  const match =
    /^(overdue )?(wakes you when it ends )?(?:silent for ([0-9smh]+) )?(error: .*)? *$/.exec(
      note + " ",
    );
  if (!match) return note;
  return [
    match[1] && t("tasks.overdue"),
    match[2] && t("toolPreview.wakes"),
    match[3] && t("toolPreview.silent", { value: match[3] }),
    match[4]?.trim(),
  ]
    .filter(Boolean)
    .join(" · ");
}
