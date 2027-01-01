import { ExtensionToolView } from "../extensions/ExtensionToolView";
import {
  Fragment,
  type ReactElement,
  memo,
  useCallback,
  useEffect,
  useMemo,
  useRef,
  useState,
} from "react";

import {
  parseQuestionToolAnswersFromResult,
  parseQuestionToolQuestionsFromArgs,
} from "../chat/questionToolDisplay";
import { letterForOptionIndex } from "../chat/questionTypes";
import { Chevron } from "../components/Chevron";
import { PermissionToolPreview } from "../chat/PermissionPromptPreview";
import { toolRecord, ToolRecord } from "../chat/ToolPreviewFields";
import { ToolSummary } from "../chat/toolPreviewLabels";
import {
  type WebSearchReport,
  webSearchReport,
  webSearchResultMarkdown,
} from "../chat/webToolResults";
import {
  agentTaskName,
  agentTranscriptSessionId,
  displayElapsedSeconds,
  formatDuration as formatTaskDuration,
} from "../tasks/taskStatus";
import { ReadonlyTaskCard } from "../tasks/TaskCard";
import { automationTask } from "../tasks/automationTask";
import { preparingToolKey } from "../chat/liveStatus";
import { parseToolArgs } from "../chat/structuredToolDisplay";
import { taskDescription, transcriptLaunchTask } from "../tasks/transcriptTask";
import type { BackgroundTask } from "../tasks/types";
import {
  buildToolCallPreview,
  toolCallTargetIsPath,
  toolCallTargetRange,
  toolCallTargetText,
} from "../chat/permissionToolPreview";
import type { TodoPlanEntry } from "../chat/todoToolPreview";
import type { TranscriptFile } from "../chat/types";
import type { ToolArtifact } from "../chat/toolArtifacts";
import { useT } from "../i18n/I18nProvider";
import { parseSpawnAgentArgs } from "../chat/spawnAgentDisplay";
import { SpawnAgentCard } from "./SpawnAgentCard";
import { AgentMessage, agentMessageDetails } from "./SteerCard";
import { SchedulerToolCard } from "./SchedulerToolCard";
import {
  StructuredToolCard,
  supportsStructuredToolCard,
} from "./StructuredToolCard";
import {
  isSchedulerTool,
  schedulerReadout,
} from "../chat/schedulerToolDisplay";
import { relativeToolTarget } from "../chat/toolTargetPath";
import { toolDisplayName } from "./toolDisplayName";
import { Markdown } from "../markdown/Markdown";
import { formatStepDuration } from "./formatStepDuration";
import { ToolImagePreviews } from "./ToolImagePreviews";
import { ToolArtifactCards } from "./ToolArtifactCards";

// Keep paths, commands and ambiguous input in the body. These scalar targets
// already appear verbatim beside the disclosure and have no separate action.
const summaryFields: Readonly<Record<string, string>> = {
  session_search: "query",
  worktree_open: "branch",
  preview_unpublish: "name",
};

const LEGACY_MAX_TOKENS_CUTOFF =
  "not run: the call was cut off at the model's output limit (max_tokens) before its arguments were complete";

function maxTokensToolCutoff(data: unknown, display: unknown, result: string) {
  const candidates = [data, display];
  for (const candidate of candidates) {
    if (!candidate || typeof candidate !== "object") continue;
    const value = candidate as Record<string, unknown>;
    if (value.kind !== "max_tokens_tool_cutoff") continue;
    const maxTokens = Number(value.max_tokens);
    return Number.isFinite(maxTokens) && maxTokens > 0
      ? Math.floor(maxTokens)
      : undefined;
  }
  const normalized = result.trim().toLowerCase();
  if (normalized === LEGACY_MAX_TOKENS_CUTOFF) return undefined;
  const outputLimit = normalized.match(
    /^tool not run: the model hit its max_tokens output limit \((\d+)\)/,
  );
  if (outputLimit) return Number(outputLimit[1]);
  return null;
}

/**
 * What the `question` tool put up, as it put it up: every question with the
 * options behind their own letters, the free-answer slot unless the question
 * turned it off (it is on by default, issue #257), and the letters the reader
 * took marked among them.
 *
 * The card in the transcript keeps only the question and the answer, so this row
 * is the one place the offer survives - which of the four the reader was choosing
 * between, and what the ones they did not take said.
 */
function QuestionToolTimelineReadout(props: {
  argsText?: string | undefined;
  resultText: string;
  status: string;
}) {
  const { t } = useT();
  const qs = parseQuestionToolQuestionsFromArgs(props.argsText);
  const terminal = ["completed", "failed", "cancelled"].includes(
    (props.status || "").toLowerCase(),
  );
  const answers = parseQuestionToolAnswersFromResult(props.resultText);

  if (qs.length === 0) {
    return (
      <p
        className="muted"
        style={{ margin: 0, fontSize: 13, lineHeight: 1.45 }}
      >
        {t("messages.toolQuestionMirrorHint")}
      </p>
    );
  }

  return (
    <div
      className="question-prompt-resolved-body"
      aria-label={t("messages.toolQuestionTimelineAriaLabel")}
    >
      {qs.map((item, qi) => {
        const picked = (answers[qi] ?? []).filter((a) => a.length > 0);
        // Answers and option labels come out of the same parser, which collapses
        // the whitespace in both, so an answer only has to be matched case
        // -insensitively. Each answer claims one option: a model that offers the
        // same label twice lights one letter per answer rather than both.
        const claimed = new Set<number>();
        const takenOptions = new Set<number>();
        item.options.forEach((option, oi) => {
          const label = option.label.toLowerCase();
          const at = picked.findIndex(
            (a, ai) => !claimed.has(ai) && a.toLowerCase() === label,
          );
          if (at < 0) return;
          claimed.add(at);
          takenOptions.add(oi);
        });
        // Whatever matched no option is what the reader wrote themselves, and the
        // free slot is where they wrote it: it carries their words rather than the
        // name of the slot, so the answer is read where it was given.
        const ownAnswers = picked.filter((_, ai) => !claimed.has(ai));
        const offered = item.options.length > 0 || item.custom;
        // Every answer the offer accounts for is already marked among the letters.
        // The line below carries only what the letters cannot say: that nothing has
        // been answered yet, or an answer with no slot of its own to sit in.
        const strayAnswers = item.custom ? [] : ownAnswers;
        const answerLine =
          !offered || picked.length === 0 || strayAnswers.length > 0;
        return (
          <div
            key={`${qi}-${item.question}`}
            className={qi === 0 ? undefined : "question-prompt-resolved-block"}
          >
            <div className="question-prompt-resolved-q">
              {qs.length > 1 ? `${qi + 1}. ` : ""}
              {item.question}
            </div>
            {item.options.length > 0 || item.custom ? (
              <ul className="question-tool-offer">
                {item.options.map((option, oi) => (
                  <li
                    key={`${oi}-${option.label}`}
                    className={
                      "question-tool-offer-row" +
                      (takenOptions.has(oi)
                        ? " question-tool-offer-row--taken"
                        : "")
                    }
                  >
                    <span className="question-prompt-bubble" aria-hidden>
                      {letterForOptionIndex(oi)}
                    </span>
                    <span className="question-tool-offer-text">
                      {option.label}
                      {option.description ? (
                        <span className="muted"> - {option.description}</span>
                      ) : null}
                    </span>
                  </li>
                ))}
                {item.custom ? (
                  <li
                    className={
                      "question-tool-offer-row" +
                      (ownAnswers.length > 0
                        ? " question-tool-offer-row--taken"
                        : "")
                    }
                  >
                    <span className="question-prompt-bubble" aria-hidden>
                      {letterForOptionIndex(item.options.length)}
                    </span>
                    <span
                      className={
                        "question-tool-offer-text" +
                        (ownAnswers.length > 0 ? "" : " muted")
                      }
                    >
                      {ownAnswers.length > 0
                        ? ownAnswers.join(", ")
                        : t("messages.toolQuestionOwnAnswer")}
                    </span>
                  </li>
                ) : null}
              </ul>
            ) : null}
            {answerLine ? (
              terminal && picked.length > 0 ? (
                <div className="question-prompt-resolved-a">
                  {(strayAnswers.length > 0 ? strayAnswers : picked).join(", ")}
                </div>
              ) : (
                <div className="question-prompt-resolved-a muted">
                  {terminal
                    ? t("prompts.noAnswer")
                    : t("messages.toolAwaitingAnswer")}
                </div>
              )
            ) : null}
          </div>
        );
      })}
    </div>
  );
}

/**
 * How each engine answered a search, above its hits: a count for an engine that
 * answered, the outcome and its reason for one that did not. Without it an empty
 * list cannot tell "the web has nothing" from "the engines turned us away".
 */
function WebSearchEngines(props: { report: WebSearchReport }) {
  const { t } = useT();
  return (
    <div className="web-search-engines" data-testid="web-search-engines">
      {props.report.engines.map((e) => {
        let text: string;
        if (e.status === "ok" || e.status === "empty") {
          text = `${e.engine}: ${e.results}`;
        } else {
          const word =
            e.status === "blocked"
              ? t("messages.webSearchEngineBlocked")
              : e.status === "error"
                ? t("messages.webSearchEngineError")
                : e.status;
          text = `${e.engine}: ${word}${e.reason ? ` (${e.reason})` : ""}`;
        }
        return (
          <span
            key={e.engine}
            className={`web-search-engine web-search-engine--${e.status || "unknown"}`}
          >
            {text}
          </span>
        );
      })}
    </div>
  );
}

export const ToolCallMessage = memo(function ToolCallMessage(
  props: Parameters<typeof BuiltinToolCallMessage>[0],
) {
  return (
    <ExtensionToolView
      {...props}
      fallback={<BuiltinToolCallMessage {...props} />}
      original={<BuiltinToolCallMessage {...props} rowId={undefined} />}
    />
  );
});

const BuiltinToolCallMessage = memo(function BuiltinToolCallMessage(props: {
  sessionId?: string | undefined;
  toolCallId: string;
  /** The transcript row id, stamped on the row so the transcript window can
   *  find it on screen. */
  rowId?: string | undefined;
  title?: string | undefined;
  kind?: string | undefined;
  status: string;
  argsText?: string | undefined;
  inputPreview?: string | undefined;
  resultText?: string | undefined;
  fullResultText?: string | undefined;
  resultWasTruncated?: boolean | undefined;
  display?: unknown;
  data?: unknown;
  /** Final todo state saved with this call, used by structured todo previews. */
  todoPlan?: TodoPlanEntry[] | undefined;
  /** Pictures the call returned (`read` on an image file, an MCP tool), previewed
   *  under the row. */
  images?: readonly TranscriptFile[] | undefined;
  /** Files deliberately shared by a completed share_file tool call. */
  artifacts?: readonly ToolArtifact[] | undefined;
  /** A call the agent behind an acp model ran: its title names what it
   *  works on already, so no target is read out of its input. */
  agentTool?: boolean | undefined;
  durationMs?: number;
  /** Wall-clock start for live elapsed while pending/in_progress. */
  startedAtMs?: number;
  /** When true, wall-clock label stops (e.g. awaiting permission). */
  permissionWaiting?: boolean;
  onFetchToolCallFull?: (toolCallId: string) => Promise<void>;
  /** Set when this call started a background task, so the row can keep ticking
   *  after the tool itself returned. */
  backgroundTask?: BackgroundTask | undefined;
  referencedTask?: BackgroundTask | undefined;
  steerRecipient?: BackgroundTask | undefined;
  scopedBackgroundTasks?: BackgroundTask[] | undefined;
  /** Shared clock from the shell so every ticker advances together. */
  backgroundNowMs?: number | undefined;
  /** Roots this session works in - its own directory, then its worktrees -
   *  deepest match first when the row spells a path. */
  pathRoots?: readonly string[] | undefined;
}) {
  const { t } = useT();
  const preview = useMemo(
    () => (props.resultText ? props.resultText : ""),
    [props.resultText],
  );
  const full = props.fullResultText || "";
  const rawName = (
    props.title ||
    props.kind ||
    t("messages.toolDefaultName")
  ).trim();
  const toolPreview = useMemo(
    () =>
      buildToolCallPreview(
        {
          title: props.title,
          kind: props.kind,
          argsText: props.argsText,
          todoPlan: props.todoPlan,
        },
        props.argsText || "",
      ),
    [props.argsText, props.kind, props.title, props.todoPlan, t],
  );
  const status = (props.status || "").toLowerCase();
  const cutoffMaxTokens =
    status === "failed"
      ? maxTokensToolCutoff(props.data, props.display, props.resultText || "")
      : null;
  const toolCutoff = cutoffMaxTokens !== null;
  const pendingLike = status === "pending" || status === "in_progress";
  const terminalStatus =
    status === "completed" || status === "failed" || status === "cancelled";

  const isQuestionTool =
    rawName.toLowerCase() === "question" ||
    (props.kind || "").toLowerCase() === "question";

  const rawNameLower = rawName.toLowerCase();
  const isAutomation = rawNameLower === "run_evals_tool" && !props.agentTool;
  const automation = useMemo(() => automationTask(props), [props]);
  const peerMessage = rawNameLower === "subagent_message";
  const agentMessage =
    peerMessage || rawNameLower === "subagent_steer"
      ? agentMessageDetails(toolPreview)
      : null;
  const recipient =
    !peerMessage &&
    agentMessage &&
    props.steerRecipient &&
    agentTranscriptSessionId(props.steerRecipient) === agentMessage.sessionId
      ? props.steerRecipient
      : undefined;
  const kindLower = (props.kind || "").trim().toLowerCase();
  const isSpawnAgentTool =
    rawNameLower === "spawn_agent" || kindLower === "spawn_agent";
  const spawnAgent = useMemo(
    () => (isSpawnAgentTool ? parseSpawnAgentArgs(props.argsText) : null),
    [isSpawnAgentTool, props.argsText],
  );
  const isTaskTool =
    !props.agentTool &&
    (isAutomation ||
      isSpawnAgentTool ||
      rawNameLower === "run_command" ||
      rawNameLower === "ssh_run_command" ||
      rawNameLower === "preview_server");
  const taskArgs = useMemo(
    () => (isTaskTool ? parseToolArgs(props.argsText) : null),
    [isTaskTool, props.argsText],
  );
  const description = taskDescription(taskArgs?.description);
  const taskSummary =
    description && spawnAgent && spawnAgent.agent !== description
      ? `${spawnAgent.agent} · ${description}`
      : description;
  const isLoadSkillTool = rawNameLower === "load_skill";
  const isShareFileTool =
    rawNameLower === "share_file" || kindLower === "share_file";
  const isWebSearchTool = rawNameLower === "websearch";
  const isWebFetchTool = rawNameLower === "webfetch";
  const isSchedulerToolCall = isSchedulerTool(rawNameLower);
  // The scheduler tools that read - a job, the job list, a job's runs - answer with
  // a document their card is built from, so like a search they need the whole of it.
  const isSchedulerReadTool =
    rawNameLower === "coddy_scheduler_job_get" ||
    rawNameLower === "coddy_scheduler_jobs_list" ||
    rawNameLower === "coddy_scheduler_job_runs";
  // The one thing this call acts on - the path it reads, the command it runs, the skill
  // it pulls in - next to the label, so a collapsed row still says what it touched.
  const targetContext = useMemo(
    () => ({
      ...(props.title !== undefined ? { title: props.title } : {}),
      ...(props.kind !== undefined ? { kind: props.kind } : {}),
      ...(props.argsText !== undefined ? { argsText: props.argsText } : {}),
    }),
    [props.argsText, props.kind, props.title],
  );
  const summaryTargetFull = useMemo(
    () =>
      isQuestionTool || props.agentTool
        ? ""
        : (
            taskSummary ||
            toolCallTargetText(targetContext) ||
            (status === "pending" ? props.inputPreview : "") ||
            ""
          ).trim(),
    [
      taskSummary,
      isQuestionTool,
      props.agentTool,
      props.inputPreview,
      status,
      targetContext,
      t,
    ],
  );
  // The row is one line and clips its end, which is where a path carries the file
  // name. Against the session's own directory the same file is a few segments, so
  // that is what the row shows; the tooltip and the expanded card keep the path
  // the call was actually given.
  const summaryTarget = useMemo(
    () =>
      recipient && agentTaskName(recipient)
        ? agentTaskName(recipient)
        : summaryTargetFull &&
            !taskSummary &&
            toolCallTargetIsPath(targetContext)
          ? relativeToolTarget(summaryTargetFull, props.pathRoots || [])
          : summaryTargetFull,
    [props.pathRoots, summaryTargetFull, targetContext, recipient, taskSummary],
  );
  // The lines a read takes, in a mention's spelling (":120-180"), so a collapsed
  // row tells two pages of one file apart. Empty for a whole file and for every
  // tool but read.
  const summaryTargetRange = useMemo(
    () => (summaryTargetFull ? toolCallTargetRange(targetContext) : ""),
    [summaryTargetFull, targetContext],
  );
  const isPatchTool = rawNameLower === "apply_patch";
  const isWriteTool =
    !isPatchTool &&
    (rawNameLower === "write" ||
      rawNameLower === "write_file" ||
      (!props.title && kindLower === "write"));
  const isEditTool = !isPatchTool && rawNameLower === "edit";
  /** Tools whose argument preview can be arbitrarily large and needs a capped viewport. */
  const isLargePreviewTool =
    isPatchTool || isWriteTool || isEditTool || toolPreview.kind === "fields";
  const argsTextIsCompleteJSON = useMemo(() => {
    if (!props.argsText) return false;
    if (isTaskTool) return taskArgs !== null;
    try {
      JSON.parse(props.argsText);
      return true;
    } catch {
      return false;
    }
  }, [isTaskTool, taskArgs, props.argsText]);

  const patchContent = useMemo(() => {
    if (!isPatchTool || !props.argsText) return null;
    try {
      const parsed = JSON.parse(props.argsText) as Record<string, unknown>;
      return typeof parsed.patch === "string"
        ? parsed.patch
        : typeof parsed.diff === "string"
          ? parsed.diff
          : null;
    } catch {
      return null;
    }
  }, [isPatchTool, props.argsText]);

  const displayLabel = useMemo(() => {
    if (isQuestionTool) {
      return t("messages.toolQuestionLabel");
    }
    if (status === "pending" && !props.agentTool) {
      return `${t(preparingToolKey(rawNameLower))}${t("messages.toolPendingSuffix")}`;
    }
    const label = spawnAgent?.resume
      ? t("tool.name.spawn_agent_resume")
      : toolDisplayName(rawName, props.argsText);
    return pendingLike ? `${label}${t("messages.toolPendingSuffix")}` : label;
  }, [
    isQuestionTool,
    pendingLike,
    props.agentTool,
    props.argsText,
    rawName,
    rawNameLower,
    spawnAgent,
    status,
    t,
  ]);

  // Keep the full target in the panel when the one-line summary may shorten it.
  const summaryLabels = useMemo(
    () =>
      [
        displayLabel,
        status === "in_progress"
          ? toolDisplayName(rawName, props.argsText)
          : "",
        summaryTarget.length <= 48 ? summaryTarget : "",
      ].filter(Boolean),
    [displayLabel, status, rawName, props.argsText, summaryTarget],
  );
  const permissionWaiting = props.permissionWaiting === true;

  const [nowMs, setNowMs] = useState(() => Date.now());
  const [frozenElapsedMs, setFrozenElapsedMs] = useState<number | null>(null);

  useEffect(() => {
    if (!permissionWaiting) {
      setFrozenElapsedMs(null);
      return;
    }
    if (typeof props.startedAtMs !== "number") {
      return;
    }
    setFrozenElapsedMs(Math.max(0, Date.now() - props.startedAtMs));
  }, [permissionWaiting, props.startedAtMs, props.toolCallId]);

  useEffect(() => {
    if (isQuestionTool || permissionWaiting) return;
    if (!pendingLike || typeof props.startedAtMs !== "number") return;
    const h = window.setInterval(() => setNowMs(Date.now()), 160);
    return () => window.clearInterval(h);
  }, [isQuestionTool, permissionWaiting, pendingLike, props.startedAtMs]);

  const durationLabel = useMemo(() => {
    if (isQuestionTool) {
      return "";
    }
    const terminal =
      status === "completed" || status === "failed" || status === "cancelled";
    if (terminal) {
      if (
        typeof props.durationMs === "number" &&
        Number.isFinite(props.durationMs) &&
        props.durationMs >= 0
      ) {
        return formatStepDuration(props.durationMs);
      }
      return "";
    }
    if (permissionWaiting && frozenElapsedMs !== null) {
      return formatStepDuration(frozenElapsedMs);
    }
    if (
      typeof props.startedAtMs === "number" &&
      Number.isFinite(props.startedAtMs)
    ) {
      return formatStepDuration(Math.max(0, nowMs - props.startedAtMs));
    }
    if (
      typeof props.durationMs === "number" &&
      Number.isFinite(props.durationMs)
    ) {
      return formatStepDuration(props.durationMs);
    }
    return "";
  }, [
    frozenElapsedMs,
    isQuestionTool,
    permissionWaiting,
    props.durationMs,
    props.startedAtMs,
    props.status,
    nowMs,
  ]);

  const [showExpanded, setShowExpanded] = useState(false);
  const [loadingFull, setLoadingFull] = useState(false);
  const [detailsOpen, setDetailsOpen] = useState(false);
  const [fullFetchFailed, setFullFetchFailed] = useState(false);

  useEffect(() => {
    setShowExpanded(false);
    setLoadingFull(false);
    setFullFetchFailed(false);
  }, [props.toolCallId]);

  // The sessions list caps argsPreview at 200 chars. Fetch the saved full args when that
  // leaves a patch, write, edit or task payload unparseable, so restored cards match live SSE
  // instead of rendering an empty preview. Any status qualifies: a session restored while
  // its tool was still in_progress carries the same truncated preview.
  const fetchFn = props.onFetchToolCallFull;
  const fetchAttemptedRef = useRef(false);
  useEffect(() => {
    fetchAttemptedRef.current = false;
  }, [props.toolCallId]);
  // Complete args re-arm the fetch: a later transcript reconcile can replace them
  // with the truncated list preview again, and the card must recover once more.
  useEffect(() => {
    if (argsTextIsCompleteJSON) fetchAttemptedRef.current = false;
  }, [argsTextIsCompleteJSON]);
  useEffect(() => {
    const needsFullArgs =
      (isPatchTool && !patchContent) ||
      ((isWriteTool || isEditTool || (isTaskTool && status !== "pending")) &&
        !!props.argsText &&
        !argsTextIsCompleteJSON);
    if (!needsFullArgs || !fetchFn || fetchAttemptedRef.current) return;
    fetchAttemptedRef.current = true;
    void fetchFn(props.toolCallId).catch(() => {
      // Preserve the readable preview if the saved arguments cannot be loaded.
    });
  }, [
    argsTextIsCompleteJSON,
    fetchFn,
    isTaskTool,
    status,
    isEditTool,
    isPatchTool,
    isWriteTool,
    patchContent,
    props.argsText,
    props.toolCallId,
  ]);

  const fetchFull = props.onFetchToolCallFull;
  const isTaskLog =
    !!automation ||
    rawNameLower === "background_output" ||
    rawNameLower === "background_wait" ||
    (rawNameLower === "run_command" &&
      preview.startsWith("Command still running after "));
  // A search is read as its list of hits, and the row's preview is cut inside the
  // engine report that leads the answer - often before the first hit. Opening the
  // row requests the results. Task logs need the last line too, so fetch once
  // and shown without a More control; a closed row costs nothing. Only a failed
  // fetch hands the reader the ordinary control to try again.
  const loadsWholeResult =
    (isWebSearchTool || isSchedulerReadTool || (isTaskLog && !!fetchFull)) &&
    status === "completed" &&
    props.resultWasTruncated === true &&
    !fullFetchFailed;
  const fullFetchAttemptedRef = useRef(false);
  useEffect(() => {
    fullFetchAttemptedRef.current = false;
  }, [props.toolCallId]);
  useEffect(() => {
    if (!loadsWholeResult || !detailsOpen || full || !fetchFull) return;
    if (fullFetchAttemptedRef.current) return;
    fullFetchAttemptedRef.current = true;
    setLoadingFull(true);
    fetchFull(props.toolCallId)
      .catch(() => setFullFetchFailed(true))
      .finally(() => setLoadingFull(false));
  }, [detailsOpen, fetchFull, full, loadsWholeResult, props.toolCallId]);

  const canExpand =
    !isQuestionTool &&
    !loadsWholeResult &&
    props.resultWasTruncated === true &&
    terminalStatus;

  const onLoadMore = useCallback(async () => {
    if (!fetchFull) return;
    if (full) {
      setShowExpanded(true);
      return;
    }
    setLoadingFull(true);
    try {
      await fetchFull(props.toolCallId);
      setShowExpanded(true);
    } finally {
      setLoadingFull(false);
    }
  }, [fetchFull, full, props.toolCallId]);

  // Collapsing swaps the result body from a scrollable box back to a clipped one,
  // and a box that kept its offset reopens in the middle of the output with its
  // first line cut in half. The argument preview resets the same way.
  const resultViewportRef = useRef<HTMLDivElement | null>(null);
  const onHide = useCallback(() => {
    if (resultViewportRef.current) {
      resultViewportRef.current.scrollTop = 0;
    }
    setShowExpanded(false);
  }, []);

  const resultBody =
    (showExpanded || loadsWholeResult) && full ? full : preview;
  const record = useMemo(
    () =>
      status === "completed" && !props.agentTool && resultBody
        ? toolRecord(rawNameLower, resultBody)
        : undefined,
    [status, props.agentTool, rawNameLower, resultBody],
  );
  const repeatsBranch =
    rawNameLower === "git_branch_create" &&
    record?.kind === "object" &&
    record.entries.length === 1 &&
    record.entries[0]?.key === "branch" &&
    record.entries[0].value.kind === "string" &&
    record.entries[0].value.value === summaryTargetFull;
  const useTallViewport =
    !loadsWholeResult &&
    (props.resultWasTruncated === true || (showExpanded && full.trim() !== ""));

  const showToggleRow = canExpand && !!fetchFull && !!(preview || full);
  let toggleButton: ReactElement | null = null;
  if (showToggleRow) {
    if (showExpanded && full) {
      toggleButton = (
        <button
          type="button"
          className="tool-overflow-toggle"
          data-testid="tool-result-less"
          onClick={(e) => {
            e.preventDefault();
            onHide();
          }}
        >
          {t("messages.toolLess")}
        </button>
      );
    } else {
      toggleButton = (
        <button
          type="button"
          className="tool-overflow-toggle"
          data-testid="tool-result-more"
          disabled={loadingFull}
          onClick={(e) => {
            e.preventDefault();
            void onLoadMore();
          }}
        >
          {loadingFull ? t("messages.toolLoading") : t("messages.toolMore")}
        </button>
      );
    }
  }

  const viewportMode = showExpanded && full ? "scroll" : "clip";

  const toolPreviewHasContent =
    toolPreview.header.trim() !== "" ||
    toolPreview.meta.length > 0 ||
    toolPreview.copyText.trim() !== "" ||
    (toolPreview.kind === "diff" && toolPreview.lines.length > 0) ||
    (toolPreview.kind === "todo" && toolPreview.entries.length > 0) ||
    toolPreview.kind === "plan_exit" ||
    toolPreview.kind === "http" ||
    toolPreview.kind === "action" ||
    (toolPreview.kind === "move" &&
      (toolPreview.sourcePath.trim() !== "" ||
        toolPreview.destinationPath.trim() !== ""));
  const backgroundTask = props.backgroundTask;
  const backgroundNowMs = props.backgroundNowMs ?? nowMs;
  // A backgrounded call returned the instant the task started, so the call's own
  // 0ms is not the duration of anything. The task's clock takes that slot; how it
  // ended - the status, the estimate, the exit code - belongs to the task, and is
  // read in the Tasks panel rather than on a transcript row.
  const backgroundElapsed = backgroundTask
    ? formatTaskDuration(displayElapsedSeconds(backgroundTask, backgroundNowMs))
    : "";
  // A completed load_skill returned a skill's markdown; a failed one returned an error,
  // which stays raw monospace text. A fetched page is markdown too, and a search
  // answers with a JSON object of hits that reads as a list of links - both are
  // documents, so both render as the prose they are rather than as their source.
  const searchResultMarkdown = useMemo(
    () =>
      isWebSearchTool && status === "completed"
        ? webSearchResultMarkdown(resultBody)
        : null,
    [isWebSearchTool, resultBody, status],
  );
  const searchReport: WebSearchReport | null = useMemo(
    () =>
      isWebSearchTool && status === "completed"
        ? webSearchReport(resultBody)
        : null,
    [isWebSearchTool, resultBody, status],
  );
  // The whole answer is on its way and the preview holds no hit to show meanwhile:
  // a loading line reads better than the raw JSON it would otherwise fall back to.
  // A scheduler call reads as its card - the job and what happened to it - rather
  // than as its arguments over a line of JSON; null keeps the raw panels.
  const schedulerCard = useMemo(
    () =>
      isSchedulerToolCall
        ? schedulerReadout(rawNameLower, props.argsText, resultBody, status)
        : null,
    [isSchedulerToolCall, props.argsText, rawNameLower, resultBody, status],
  );
  // The raw name, not its lower-case form: an MCP server's tool keeps the
  // spelling its server gave it in the card's header.
  const structuredCard = useMemo(
    () => supportsStructuredToolCard(rawName, props.argsText, status),
    [rawName, props.argsText, status],
  );
  const showInputDraft =
    status === "pending" && !!props.inputPreview && !argsTextIsCompleteJSON;
  const searchLoading =
    !isTaskLog &&
    loadsWholeResult &&
    !full &&
    (isWebSearchTool ? searchResultMarkdown === null : schedulerCard === null);
  const markdownResultBody =
    searchResultMarkdown ??
    (isWebFetchTool && status === "completed" ? resultBody : null);
  const showSkillBody =
    (isLoadSkillTool && status === "completed") || markdownResultBody !== null;
  const isTaskLaunch =
    rawNameLower === "run_command" ||
    isSpawnAgentTool ||
    (isAutomation && taskArgs?.background === true);
  const launchSnapshot =
    isTaskLaunch && status === "completed"
      ? transcriptLaunchTask(
          isSpawnAgentTool ? "spawn_agent" : rawNameLower,
          resultBody || "",
          taskArgs,
        )
      : null;
  const launchTask = isTaskLaunch
    ? backgroundTask &&
      (!launchSnapshot || launchSnapshot.id === backgroundTask.id)
      ? backgroundTask
      : launchSnapshot
    : undefined;
  // The task replaces both launch panels. Foreground results, failed calls
  // and agents with no transcript still need their original details.
  const compactLaunch =
    status === "completed" &&
    !!launchTask &&
    (isSpawnAgentTool
      ? !!agentTranscriptSessionId(launchTask)
      : !!launchTask.command);
  // A foreground timeout can hand off a command along with real output.
  const captured =
    launchSnapshot &&
    rawNameLower === "run_command" &&
    resultBody.startsWith("Command still running after ")
      ? resultBody.match(
          /\nOutput captured so far:\r?\n(?:\r?\n)?([\s\S]*)$/,
        )?.[1]
      : undefined;
  const launchNotice = compactLaunch && !!launchSnapshot;
  const messageQueued =
    !!agentMessage &&
    status === "completed" &&
    resultBody.trim() ===
      (peerMessage
        ? "Queued for peer polling; not necessarily read."
        : "Queued steering in the child's current run.");
  const visiblePreview = useMemo(() => {
    const key = summaryFields[rawNameLower];
    if (
      !key ||
      status !== "completed" ||
      !resultBody.trim() ||
      toolPreview.kind !== "fields" ||
      !summaryTarget ||
      !summaryLabels.includes(summaryTarget)
    )
      return toolPreview;
    const fields = toolPreview.entries.filter((entry) => entry.key === key);
    const target = fields[0]?.value;
    if (
      fields.length !== 1 ||
      target?.kind !== "string" ||
      target.value !== summaryTarget
    )
      return toolPreview;
    const entries = toolPreview.entries.filter((entry) => entry.key !== key);
    return entries.length ? { ...toolPreview, entries } : null;
  }, [
    rawNameLower,
    status,
    resultBody,
    toolPreview,
    summaryTarget,
    summaryLabels,
  ]);
  const showToolPreview =
    !!visiblePreview &&
    !automation &&
    !agentMessage &&
    !(
      toolPreview.kind === "action" &&
      status === "completed" &&
      resultBody.trim()
    ) &&
    !compactLaunch &&
    !isQuestionTool &&
    !spawnAgent &&
    !isLoadSkillTool &&
    !schedulerCard &&
    !structuredCard &&
    !(
      toolPreview.kind === "path" &&
      !toolPreview.meta.length &&
      summaryLabels.includes(toolPreview.header) &&
      !toolCallTargetIsPath(targetContext)
    ) &&
    toolPreviewHasContent;
  const showPatchResult =
    isPatchTool &&
    !!resultBody &&
    !resultBody.trim().toLowerCase().startsWith("patch applied successfully");
  const showResult =
    !isQuestionTool &&
    !automation &&
    !repeatsBranch &&
    !isPatchTool &&
    !structuredCard &&
    (!schedulerCard || searchLoading) &&
    !(
      status === "completed" &&
      (toolPreview.kind === "todo" || toolPreview.kind === "plan_exit")
    ) &&
    !launchNotice &&
    !messageQueued &&
    !!resultBody;
  const hasConnectedResult =
    (showToolPreview || !!spawnAgent || !!agentMessage) &&
    (showPatchResult || showResult);
  const hasBody =
    showInputDraft ||
    toolCutoff ||
    !!schedulerCard ||
    structuredCard ||
    !!automation ||
    !!launchTask ||
    !!agentMessage ||
    !!spawnAgent ||
    isQuestionTool ||
    showToolPreview ||
    showPatchResult ||
    showResult ||
    !!toggleButton;

  // What trails the label on the summary row: the target, the failure marker and
  // the duration. They travel together (.thinking-trail), so a label that leaves no
  // room on its line moves all three under it rather than the duration alone.
  const trailElements: ReactElement[] = [];
  if (summaryTarget && summaryTargetRange) {
    // The path gives way to the ellipsis and the range never does: a long path
    // clipped at its end would take the range with it.
    trailElements.push(
      <span
        key="target"
        className="tool-summary-target tool-summary-target--ranged"
        data-testid="tool-summary-target"
        title={summaryTargetFull + summaryTargetRange}
      >
        <span className="tool-summary-target-path">{summaryTarget}</span>
        <span className="tool-summary-target-range">{summaryTargetRange}</span>
      </span>,
    );
  } else if (summaryTarget) {
    trailElements.push(
      <span
        key="target"
        className="tool-summary-target"
        data-testid="tool-summary-target"
        title={summaryTargetFull}
      >
        {summaryTarget}
      </span>,
    );
  }
  if (status === "failed" && !toolCutoff) {
    trailElements.push(
      <span
        key="failed"
        className="tool-failed-marker"
        data-testid="tool-failed-marker"
      >
        {t("messages.toolFailedMarker")}
      </span>,
    );
  }
  if (backgroundTask) {
    if (backgroundElapsed) {
      trailElements.push(
        <span
          key="dur"
          className="thinking-dur"
          data-testid={`tool-bgtask-elapsed-${backgroundTask.id}`}
        >
          {backgroundElapsed}
        </span>,
      );
    }
  } else if (durationLabel.trim() !== "") {
    trailElements.push(
      <span key="dur" className="thinking-dur" aria-hidden="true">
        {durationLabel}
      </span>,
    );
  }

  return (
    <div
      className="thinking-row coddy-tool-call-row"
      data-kind={props.kind || ""}
      data-status={props.status}
      data-row-id={props.rowId}
    >
      {toolCutoff ? (
        <div className="tool-cutoff-row" data-testid="tool-cutoff-row">
          <span className="thinking-label">{displayLabel}</span>
          <div
            className="tool-cutoff-info"
            role="status"
            data-testid="tool-cutoff-info"
          >
            <p>
              {cutoffMaxTokens
                ? t("messages.toolCutoff.limit", {
                    maxTokens: String(cutoffMaxTokens),
                  })
                : t("messages.toolCutoff.unknownLimit")}
            </p>
            <p>{t("messages.toolCutoff.unchanged")}</p>
            <p>{t("messages.toolCutoff.guidance")}</p>
          </div>
        </div>
      ) : null}
      {!toolCutoff ? (
        <details
          className="thinking-details coddy-tool-details"
          data-testid={`tool-details-${props.toolCallId}`}
          onToggle={(e) => setDetailsOpen(e.currentTarget.open)}
        >
          <summary
            className="thinking-summary"
            aria-label={t("messages.toolSummaryAriaLabel")}
          >
            <span className="thinking-left">
              <Chevron className="thinking-chevron" />
              <span
                className={
                  summaryTarget
                    ? "thinking-head"
                    : "thinking-head thinking-head--targetless"
                }
              >
                <span className="thinking-label">{displayLabel}</span>
                {!summaryTarget ? (
                  trailElements.map((element, index) => (
                    <Fragment key={index}> {element}</Fragment>
                  ))
                ) : trailElements.length > 0 ? (
                  <span
                    className={
                      status === "failed"
                        ? "thinking-trail thinking-trail--failed"
                        : "thinking-trail"
                    }
                  >
                    {trailElements}
                  </span>
                ) : null}
              </span>
            </span>
          </summary>
          {hasBody ? (
            <div
              className={[
                "thinking-body coddy-tool-call-body",
                isQuestionTool && "coddy-tool-call-body--question",
                hasConnectedResult && "coddy-tool-call-body--connected-result",
              ]
                .filter(Boolean)
                .join(" ")}
              aria-label={t("messages.toolDetailsAriaLabel")}
            >
              {showInputDraft ? (
                <pre
                  className="structured-tool-output"
                  data-testid="tool-input-draft"
                >
                  {props.inputPreview}
                </pre>
              ) : null}
              {!showInputDraft && isQuestionTool ? (
                <QuestionToolTimelineReadout
                  argsText={props.argsText}
                  resultText={resultBody}
                  status={props.status}
                />
              ) : null}
              <ToolSummary.Provider value={summaryLabels}>
                {!showInputDraft && agentMessage ? (
                  <AgentMessage
                    peer={peerMessage}
                    details={agentMessage}
                    task={recipient}
                    queued={messageQueued}
                  />
                ) : null}
                {automation ? (
                  <ReadonlyTaskCard task={automation} nowMs={nowMs} />
                ) : null}
                {!showInputDraft && launchTask ? (
                  <ReadonlyTaskCard
                    task={launchTask}
                    nowMs={backgroundNowMs}
                    startCollapsed
                    output={captured || undefined}
                    commandMeta={
                      toolPreview.kind === "shell"
                        ? toolPreview.meta.join(" · ")
                        : undefined
                    }
                    detail={
                      launchTask === launchSnapshot
                        ? t("structuredTool.atTimeOfResponse")
                        : undefined
                    }
                    showId
                  />
                ) : null}
                {!showInputDraft && showToolPreview && visiblePreview ? (
                  <PermissionToolPreview
                    preview={visiblePreview}
                    interactive={false}
                    overflowControls={isLargePreviewTool}
                    toolStatus={status}
                  />
                ) : null}
                {!showInputDraft && !compactLaunch && spawnAgent ? (
                  <SpawnAgentCard
                    details={spawnAgent}
                    taskHeading={
                      !!launchTask &&
                      (!spawnAgent.description ||
                        spawnAgent.description === launchTask.label)
                    }
                  />
                ) : null}
                {!showInputDraft && schedulerCard ? (
                  <SchedulerToolCard readout={schedulerCard} status={status} />
                ) : null}
                {!showInputDraft && structuredCard ? (
                  <StructuredToolCard
                    name={rawName}
                    task={props.referencedTask}
                    nowMs={props.backgroundNowMs}
                    tasks={props.scopedBackgroundTasks}
                    argsText={props.argsText}
                    resultText={resultBody}
                    status={status}
                    // A truncated answer caps the card's body, not the card: the bar
                    // naming the call stays in view while the body scrolls.
                    bodyRef={resultViewportRef}
                    bodyClassName={
                      useTallViewport
                        ? `tool-result-viewport tool-result-viewport--tall tool-result-viewport--${viewportMode}`
                        : undefined
                    }
                  />
                ) : null}
              </ToolSummary.Provider>
              {showPatchResult || showResult ? (
                <div
                  className={[
                    "tool-call-result-card",
                    status === "failed" && "tool-call-result-card--failed",
                  ]
                    .filter(Boolean)
                    .join(" ")}
                  aria-label={t("messages.toolResultAriaLabel")}
                >
                  <div
                    ref={resultViewportRef}
                    data-testid="tool-result-viewport"
                    className={[
                      "tool-call-result-content",
                      showSkillBody && "tool-call-result-content--markdown",
                      useTallViewport &&
                        `tool-result-viewport tool-result-viewport--tall tool-result-viewport--${viewportMode}`,
                    ]
                      .filter(Boolean)
                      .join(" ")}
                  >
                    {searchReport && searchReport.engines.length > 0 ? (
                      <WebSearchEngines report={searchReport} />
                    ) : null}
                    {searchLoading ? (
                      <div
                        className="tool-result-loading"
                        data-testid="tool-result-loading"
                      >
                        {t("messages.toolLoading")}
                      </div>
                    ) : record ? (
                      <ToolRecord name={rawNameLower} node={record} />
                    ) : showSkillBody ? (
                      <Markdown text={markdownResultBody ?? resultBody} />
                    ) : (
                      <pre className="tool-result-pre">{resultBody}</pre>
                    )}
                  </div>
                </div>
              ) : null}
              {toggleButton && (!launchNotice || fullFetchFailed) ? (
                <div className="tool-result-toggle-row">{toggleButton}</div>
              ) : null}
            </div>
          ) : null}
        </details>
      ) : null}
      {status === "completed" && props.images && props.images.length > 0 ? (
        <ToolImagePreviews images={props.images} />
      ) : null}
      {status === "completed" &&
      isShareFileTool &&
      props.artifacts &&
      props.artifacts.length > 0 ? (
        <ToolArtifactCards artifacts={props.artifacts} />
      ) : null}
    </div>
  );
});
