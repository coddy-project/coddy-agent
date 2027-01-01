import { parseToolArgs } from "../chat/structuredToolDisplay";
import { taskDescription } from "./transcriptTask";
import type { BackgroundTask, BackgroundTaskStatus } from "./types";

type AutomationCall = {
  toolCallId: string;
  title?: string | undefined;
  kind?: string | undefined;
  agentTool?: boolean | undefined;
  status: string;
  argsText?: string | undefined;
  startedAtMs?: number;
  finishedAtMs?: number;
  durationMs?: number;
  resultText?: string | undefined;
  fullResultText?: string | undefined;
  resultWasTruncated?: boolean | undefined;
};

const outcomes = new Map<string, BackgroundTaskStatus>([
  ["in_progress", "running"],
  ["completed", "succeeded"],
  ["failed", "failed"],
  ["cancelled", "stopped"],
]);

/** A synchronous call has a task card, but no pool id, process or separate log. */
export function automationTask(
  call: AutomationCall,
  sessionId = "",
): BackgroundTask | null {
  const name = (call.title || call.kind || "").trim().toLowerCase();
  if (name !== "run_evals_tool" || call.agentTool) return null;
  const status = outcomes.get(call.status);
  if (!status) return null;
  const args = parseToolArgs(call.argsText);
  if (args?.background === true) return null;
  if (typeof args?.code !== "string" || !args.code.trim()) return null;

  const started = call.startedAtMs;
  const duration = call.durationMs ?? 0;
  const running = status === "running";
  const ended =
    call.finishedAtMs ??
    (started != null && call.durationMs != null
      ? started + duration
      : undefined);
  return {
    id: `automation:${call.toolCallId}`,
    session_id: sessionId,
    kind: "automation",
    label: taskDescription(args.description),
    status,
    running,
    started_at: started != null ? new Date(started).toISOString() : "",
    ...(!running && ended != null
      ? { finished_at: new Date(ended).toISOString() }
      : {}),
    elapsed_seconds: duration / 1000,
    timeout_seconds:
      typeof args.timeout_seconds === "number" ? args.timeout_seconds : 60,
    overdue: false,
    output_bytes: 0,
    output_truncated: !!call.resultWasTruncated && !call.fullResultText,
    automation: {
      code: args.code,
      output: call.fullResultText || call.resultText || "",
      ...(typeof args.computer_use === "boolean"
        ? { computerUse: args.computer_use }
        : {}),
      ...(typeof args.max_actions === "number"
        ? { maxActions: args.max_actions }
        : {}),
    },
  };
}
