/**
 * Subagent transcripts are read-only. `GET /coddy/sessions/{id}/messages`
 * marks a child session with `subagent {parentSessionId, name, taskId}` and
 * `readOnly: true`; a run the scheduler started carries a `scheduler {jobId,
 * trigger}` block inside it, and the session of a scheduler job carries
 * `schedulerJob {jobId}` next to `readOnly`. An ordinary session carries none
 * of these fields, so their absence means "a normal chat" and the composer
 * stays in place.
 */
export type SubagentTranscriptMeta = {
  directMessage?: boolean;
  /** The chat that spawned the run; where prompts go. */
  parentSessionId: string;
  /** Definition name (`explore`, `reviewer`, ...). */
  name: string;
  /** Background task id of the run in the parent session. */
  taskId: string;
  /** Effective model of the child session, returned at the top level of messages. */
  model?: string;
  /** Effective reasoning level of that model; absent when it has no levels. */
  reasoning?: string;
  /**
   * Set when the transcript belongs to the scheduler: the job the run (or the
   * job session itself) belongs to, and how a run was triggered.
   */
  scheduler?: { jobId: string; trigger: string; workspace?: string };
  /** True for the session of a scheduler job, which holds the job's runs. */
  jobSession?: boolean;
};

/** The fields of the messages payload this module reads; the rest is ignored. */
export type SubagentTranscriptPayload = {
  subagent?: {
    directMessage?: unknown;
    parentSessionId?: unknown;
    name?: unknown;
    taskId?: unknown;
    scheduler?: {
      jobId?: unknown;
      trigger?: unknown;
      workspace?: unknown;
    } | null;
  } | null;
  schedulerJob?: { jobId?: unknown; workspace?: unknown } | null;
  readOnly?: unknown;
  model?: unknown;
  selectedReasoning?: unknown;
};

function str(v: unknown): string {
  return typeof v === "string" ? v.trim() : "";
}

/**
 * The model as the child's transcript names it: its effective reasoning level
 * follows in parentheses, capitalized as the composer's selector shows it. A
 * model that offers levels and has none chosen leaves the choice to its
 * provider, which the label says rather than naming a level; a model without
 * levels has none. Shared by the read-only notice and the message box.
 */
export function subagentModelLabel(
  meta: SubagentTranscriptMeta,
  offered: readonly string[] | undefined,
  providerDefault: string,
): string {
  const model = meta.model?.trim() ?? "";
  const level = meta.reasoning?.trim() ?? "";
  if (!model) return "";
  if (level) {
    return `${model} (${level.slice(0, 1).toUpperCase()}${level.slice(1)})`;
  }
  return offered && offered.length > 0
    ? `${model} (${providerDefault})`
    : model;
}

/**
 * Reads the child-session marker off a messages payload. Either signal is
 * enough to lock the composer: the `subagent` block, the `schedulerJob` block,
 * or a bare `readOnly` flag (then the notice has no name or parent to show,
 * but still no composer).
 */
export function parseSubagentTranscriptMeta(
  payload: SubagentTranscriptPayload | null | undefined,
): SubagentTranscriptMeta | null {
  const raw = payload?.subagent;
  const block = raw && typeof raw === "object" ? raw : null;
  const jobRaw = payload?.schedulerJob;
  const jobBlock = jobRaw && typeof jobRaw === "object" ? jobRaw : null;
  if (!block && !jobBlock && payload?.readOnly !== true) {
    return null;
  }
  const model = str(payload?.model);
  const reasoning = str(payload?.selectedReasoning);
  const meta: SubagentTranscriptMeta = {
    ...(block?.directMessage === true ? { directMessage: true } : {}),
    parentSessionId: str(block?.parentSessionId),
    name: str(block?.name),
    taskId: str(block?.taskId),
    ...(model ? { model } : {}),
    ...(reasoning ? { reasoning } : {}),
  };
  const sched = block?.scheduler;
  if (sched && typeof sched === "object" && str(sched.jobId)) {
    meta.scheduler = { jobId: str(sched.jobId), trigger: str(sched.trigger) };
    if (str(sched.workspace)) {
      meta.scheduler.workspace = str(sched.workspace);
    }
  } else if (jobBlock && str(jobBlock.jobId)) {
    meta.scheduler = { jobId: str(jobBlock.jobId), trigger: "" };
    if (str(jobBlock.workspace)) {
      meta.scheduler.workspace = str(jobBlock.workspace);
    }
    meta.jobSession = true;
  }
  return meta;
}
