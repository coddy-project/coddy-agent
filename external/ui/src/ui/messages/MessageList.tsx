import { Fragment, useMemo, type ReactNode } from "react";

import { permissionPendingToolCallIds } from "../chat/permissionPendingToolCalls";
import { deriveLiveStatus, withPreparingPhase } from "../chat/liveStatus";
import { PlanDocumentSection } from "../chat/PlanDocumentSection";
import { userMsgIndices } from "./userMsgIndices";
import { PermissionPromptSection } from "../chat/PermissionPromptSection";
import { QuestionPromptSection } from "../chat/QuestionPromptSection";
import type { PermissionResolvedState } from "../chat/permissionTypes";
import type { QuestionResolvedState } from "../chat/questionTypes";
import type { TranscriptItem } from "../chat/types";
import { AssistantMessage } from "./AssistantMessage";
import { SystemNoticeMessage } from "./SystemNoticeMessage";
import { ThinkingMessage } from "./ThinkingMessage";
import { CompactionMessage } from "./CompactionMessage";
import { GoalTurnMessage } from "./GoalTurnMessage";
import { opensTurn } from "../chat/backgroundWake";
import { ToolCallMessage } from "./ToolCallMessage";
import { ExtensionMessageView } from "../extensions/ExtensionMessageView";
import type { BackgroundTask } from "../tasks/types";
import { agentTranscriptSessionId } from "../tasks/taskStatus";
import { transcriptLaunchTask } from "../tasks/transcriptTask";
import { parseToolArgs } from "../chat/structuredToolDisplay";
import type { TurnProgress } from "../chat/turnProgress";
import { TypingDotsMessage } from "./TypingDotsMessage";
import {
  TodoChecklistMessage,
  useTodoChecklistShown,
} from "./TodoChecklistMessage";
import type { TodoPlanEntry } from "../chat/todoToolPreview";
import { UserMessage } from "./UserMessage";
import {
  artifactMarkerIds,
  artifactMarkersForAssistant,
} from "../chat/inlineArtifacts";

/**
 * The turn's clock and tokens for the live line: what the server reported, and until it
 * has (an older server never does) the creation time of the turn's user message.
 */
function turnLineProps(
  progress: TurnProgress | null | undefined,
  fallbackStartedAtMs: number | undefined,
): { turnStartedAtMs?: number; turnTokens?: number; tokensPerSecond?: number } {
  if (progress) {
    return {
      turnStartedAtMs: progress.startedAtMs,
      turnTokens: progress.outputTokens,
      ...(progress.tokensPerSecond !== undefined
        ? { tokensPerSecond: progress.tokensPerSecond }
        : {}),
    };
  }
  return typeof fallbackStartedAtMs === "number"
    ? { turnStartedAtMs: fallbackStartedAtMs }
    : {};
}

export type MessageListProps = Parameters<typeof MessageList>[0];

export function MessageList(props: {
  items: TranscriptItem[];
  /** The slice of `items` on screen, `[renderStart, renderEnd)`; the whole
   *  list when absent. Every derivation below still reads the whole list, so a
   *  row's index, its turn and its answer's action row do not depend on how
   *  much of the transcript is rendered (issue #338). */
  renderStart?: number;
  renderEnd?: number;
  /** Rows outside the slice that must keep their existing keyed instances. */
  renderPinnedIndices?: readonly number[];
  renderWindowEdge?: ReactNode;
  /** Prompts before `items[0]` in the history, compaction summaries excluded:
   *  the server's index of the first prompt here, which an edit rewinds by. */
  userMsgIndexBase?: number;
  generating?: boolean;
  onFetchToolCallFull?: (toolCallId: string) => Promise<void>;
  onQuestionPromptResolved?: (
    sessionId: string,
    itemId: string,
    resolved: QuestionResolvedState,
  ) => void;
  onPermissionPromptResolved?: (
    sessionId: string,
    itemId: string,
    resolved: PermissionResolvedState,
  ) => void;
  sessionId?: string;
  knownSkillNames?: Set<string>;
  onPlanDocumentExpanded?: (itemId: string, expanded: boolean) => void;
  onPlanDocumentRun?: (slug: string) => void;
  onPlanDocumentDiscard?: (itemId: string, slug: string) => void;
  onEdit?: (content: string, userMsgIdx: number) => void;
  /** The server index of the prompt loaded into the composer for an edit. */
  editingUserMsgIdx?: number | null;
  /** The server index of the prompt the last rewind edited, while it can
   *  still be taken back; that prompt carries Undo. */
  rewindUndoUserMsgIdx?: number | null;
  onUndoEdit?: () => void;
  undoEditBusy?: boolean;
  /** Re-run the last turn; shown as a refresh button on the last system_notice. */
  onRetryLast?: () => void;
  /** Background tasks of this session keyed by the tool call that started them. */
  backgroundTasksByToolCallId?: Map<string, BackgroundTask>;
  backgroundTasks?: BackgroundTask[];
  backgroundNowMs?: number;
  /** Roots this session works in - its own directory, then its worktrees -
   *  which tool rows spell paths against. */
  pathRoots?: readonly string[];
  /** The running turn's clock and generated tokens as the server reports them. */
  turnProgress?: TurnProgress | null;
  /** Background tasks running right now, system runs left out. */
  runningTasks?: number;
  /** Opens the Tasks panel from the live line's running-tasks segment. */
  onOpenTasks?: () => void;
  /** Inserts an artifact source mention into the active composer. */
  onMentionArtifact?: (path: string) => void;
  /** The session's todo checklist, shown at the tail while it has work left
   *  or the turn that closed it runs. */
  todoPlan?: readonly TodoPlanEntry[];
}) {
  // Tasks the tail has to speak for itself: while the turn runs, its own line counts them.
  const tailTasks =
    props.generating === true ? 0 : Math.max(0, props.runningTasks ?? 0);
  // The finished turn's line, standing last, is the live line stopped in place: it
  // says the tasks itself, and nothing else stands at the tail to move the page.
  let lastVisibleIndex = props.items.length - 1;
  while (lastVisibleIndex >= 0) {
    const item = props.items[lastVisibleIndex]!;
    if (
      item.type !== "background_wake" &&
      (item.type !== "assistant_message" ||
        item.content.trim() !== "" ||
        (item.files?.length ?? 0) > 0)
    )
      break;
    lastVisibleIndex--;
  }
  const lastItem = props.items[lastVisibleIndex];
  const endsOnFinishedLine =
    lastItem?.type === "system_notice" && lastItem.generation !== undefined;
  const permissionWaitingToolCallIds = useMemo(
    () => permissionPendingToolCallIds(props.items),
    [props.items],
  );
  const { toolCallsById, hasSteering } = useMemo(() => {
    const byId = new Map<
      string,
      Extract<TranscriptItem, { type: "tool_call" }>
    >();
    let hasSteering = false;
    for (const item of props.items) {
      if (item.type !== "tool_call") continue;
      byId.set(item.toolCallId, item);
      if (item.title === "subagent_steer") hasSteering = true;
    }
    return { toolCallsById: byId, hasSteering };
  }, [props.items]);

  // Match a steer to the preceding launch, not a later resume of the same child.
  // The launch can be outside the rendered window or gone from the tasks panel.
  const steerRecipients = useMemo(() => {
    if (!hasSteering) return null;
    const launches = new Map<string, BackgroundTask>();
    const recipients = new Map<string, BackgroundTask>();
    for (const call of toolCallsById.values()) {
      if (call.title === "spawn_agent" && call.status === "completed") {
        const args = parseToolArgs(call.argsText);
        const launch = transcriptLaunchTask(
          "spawn_agent",
          call.fullResultText || call.resultText || "",
          args,
          typeof args?.description === "string"
            ? args.description.trim()
            : undefined,
        );
        const child = launch && agentTranscriptSessionId(launch);
        if (child) launches.set(child, launch);
      } else if (call.title === "subagent_steer") {
        const id = parseToolArgs(call.argsText)?.session_id;
        if (typeof id !== "string" || !id.trim()) continue;
        const child = id.trim();
        const launch = launches.get(child);
        const live = props.sessionId
          ? props.backgroundTasks?.find(
              (task) =>
                task.session_id === props.sessionId &&
                agentTranscriptSessionId(task) === child &&
                (!launch || task.id === launch.id),
            )
          : undefined;
        const recipient = live ?? launch;
        if (recipient) recipients.set(call.toolCallId, recipient);
      }
    }
    return recipients;
  }, [hasSteering, toolCallsById, props.sessionId, props.backgroundTasks]);

  // The server numbers every user-role message of the transcript, the first
  // message of a woken turn and of a goal turn included, so those count here
  // too: an edit of a later message must name the message the server knows by
  // that index.
  const userMsgIndexById = useMemo(
    () => userMsgIndices(props.items, props.userMsgIndexBase ?? 0),
    [props.items, props.userMsgIndexBase],
  );

  // Which turn the newest prompt opened: the server's count of prompts before
  // the window plus the ones in it, so a page loaded above changes nothing and
  // a queued follow-up the same admitted turn runs is a new turn here.
  const turnKey = useMemo(
    () => (props.userMsgIndexBase ?? 0) + props.items.filter(opensTurn).length,
    [props.items, props.userMsgIndexBase],
  );
  const todoChecklistOnScreen = useTodoChecklistShown(
    props.todoPlan,
    props.generating === true,
    (props.sessionId ?? "").trim(),
    turnKey,
  );

  // What the running turn is doing right now, for the label next to the typing dots.
  const liveStatus = useMemo(
    () =>
      props.generating === true
        ? withPreparingPhase(deriveLiveStatus(props.items), props.turnProgress)
        : null,
    [props.generating, props.items, props.turnProgress],
  );

  const renderStart = Math.max(0, props.renderStart ?? 0);
  const renderEnd = Math.min(
    props.items.length,
    props.renderEnd ?? props.items.length,
  );
  const rendered: (number | null)[] = [];
  const pinned = props.renderPinnedIndices ?? [];
  for (const idx of pinned) {
    if (idx < renderStart) rendered.push(idx);
  }
  for (let idx = renderStart; idx < renderEnd; idx++) rendered.push(idx);
  if (props.renderWindowEdge) rendered.push(null);
  for (const idx of pinned) {
    if (idx >= renderEnd) rendered.push(idx);
  }
  const inlineArtifactIds = useMemo(() => {
    const ids = new Set<string>();
    props.items.forEach((item, index) => {
      if (item.type === "assistant_message") {
        for (const id of artifactMarkerIds(
          item.content,
          artifactMarkersForAssistant(props.items, index),
        ))
          ids.add(id);
      }
    });
    return ids;
  }, [props.items]);

  return (
    <>
      {rendered.map((idx) => {
        if (idx === null) {
          return (
            <Fragment key="transcript-window-edge">
              {props.renderWindowEdge}
            </Fragment>
          );
        }
        const it = props.items[idx]!;
        if (it.type === "user_message") {
          const myIdx = userMsgIndexById.get(it.id);
          // A missing index must not fall back to 0: a rewind names the first
          // user message by it, so without one the edit control stays off.
          return (
            <UserMessage
              key={it.id}
              rowId={it.id}
              content={it.content}
              {...(it.createdAtUtc ? { createdAtUtc: it.createdAtUtc } : {})}
              {...(props.knownSkillNames
                ? { knownSkillNames: props.knownSkillNames }
                : {})}
              {...(myIdx !== undefined ? { userMsgIndex: myIdx } : {})}
              {...(props.onEdit && myIdx !== undefined
                ? { onEdit: props.onEdit }
                : {})}
              {...(it.files && it.files.length > 0 ? { files: it.files } : {})}
              {...(myIdx !== undefined && props.editingUserMsgIdx === myIdx
                ? { editing: true }
                : {})}
              {...(props.onUndoEdit &&
              myIdx !== undefined &&
              props.rewindUndoUserMsgIdx === myIdx
                ? {
                    onUndoEdit: props.onUndoEdit,
                    ...(props.undoEditBusy ? { undoEditBusy: true } : {}),
                  }
                : {})}
            />
          );
        }
        if (it.type === "thinking") {
          return (
            <ThinkingMessage
              key={it.id}
              rowId={it.id}
              status={it.status}
              content={it.content}
              {...(typeof it.durationMs === "number"
                ? { durationMs: it.durationMs }
                : {})}
              {...(typeof it.startedAtMs === "number"
                ? { startedAtMs: it.startedAtMs }
                : {})}
              {...(typeof it.reasoningTokens === "number"
                ? { reasoningTokens: it.reasoningTokens }
                : {})}
            />
          );
        }
        if (it.type === "compaction") {
          return (
            <CompactionMessage key={it.id} rowId={it.id} summary={it.summary} />
          );
        }
        if (it.type === "background_wake") {
          // Nobody typed the first message of a turn a finished background
          // task started, and nothing stands in its place: the agent's answer
          // reads as the work carrying on, and the task's card in the Tasks
          // panel keeps a bell for what woke it.
          return null;
        }
        if (it.type === "goal_turn") {
          // A turn the session supervisor started for the goal: a compact
          // row, never a user bubble, since nobody typed the instruction the
          // model read. It opens a turn and has no edit or copy controls.
          return <GoalTurnMessage key={it.id} rowId={it.id} turn={it.turn} />;
        }
        if (it.type === "assistant_message") {
          // Whitespace alone is a zero-height row that still takes the column's
          // gap, a hole between the rows around it; there is nothing in it to copy.
          if (!it.content.trim() && !it.files?.length) {
            return null;
          }
          return (
            <AssistantMessage
              key={it.id}
              rowId={it.id}
              content={it.content}
              {...(it.files ? { files: it.files } : {})}
              artifacts={artifactMarkersForAssistant(props.items, idx)}
              {...(props.onMentionArtifact
                ? { onMentionArtifact: props.onMentionArtifact }
                : {})}
              {...(typeof it.streaming === "boolean"
                ? { streaming: it.streaming }
                : {})}
              {...(it.createdAtUtc ? { createdAtUtc: it.createdAtUtc } : {})}
            />
          );
        }
        if (it.type === "system_notice") {
          const isLast = idx === props.items.length - 1;
          // The completed frame comes a moment before the turn lets go: until
          // then the live line stands here, and the two never show together.
          const summaryStart = it.id.startsWith("generation_")
            ? Date.parse(it.id.slice("generation_".length))
            : NaN;
          const sameTurn =
            Number.isFinite(summaryStart) &&
            summaryStart === props.turnProgress?.serverStartedAtMs;
          if (
            it.generation &&
            props.generating === true &&
            (idx === lastVisibleIndex || sameTurn)
          ) {
            return null;
          }
          return (
            <SystemNoticeMessage
              key={it.id}
              rowId={it.id}
              level={it.level}
              message={it.message}
              {...(it.generation ? { generation: it.generation } : {})}
              {...(it.createdAtUtc ? { createdAtUtc: it.createdAtUtc } : {})}
              {...(isLast && it.level === "error" && props.onRetryLast
                ? { onRetry: props.onRetryLast }
                : {})}
              {...(idx === lastVisibleIndex &&
              endsOnFinishedLine &&
              tailTasks > 0
                ? {
                    runningTasks: tailTasks,
                    ...(props.onOpenTasks
                      ? { onOpenTasks: props.onOpenTasks }
                      : {}),
                  }
                : {})}
            />
          );
        }
        if (it.type === "plan_document") {
          const sid = (props.sessionId || "").trim();
          // A read-only transcript (a subagent child session) passes neither
          // handler; the card then renders without Run plan / Discard and its
          // editor is read-only, instead of showing controls that do nothing.
          const onPlanRun = props.onPlanDocumentRun;
          const onPlanDiscard = props.onPlanDocumentDiscard;
          return (
            <div key={it.id} className="message-row-plan" data-row-id={it.id}>
              <PlanDocumentSection
                sessionId={sid}
                slug={it.slug}
                name={it.name}
                overview={it.overview}
                content={it.content}
                {...(it.body !== undefined ? { body: it.body } : {})}
                {...(it.path ? { path: it.path } : {})}
                discarded={it.discarded === true}
                generating={props.generating === true}
                expanded={it.expanded}
                onExpandedChange={(ex) =>
                  props.onPlanDocumentExpanded?.(it.id, ex)
                }
                {...(onPlanRun ? { onRunPlan: () => onPlanRun(it.slug) } : {})}
                {...(onPlanDiscard
                  ? { onDiscard: () => onPlanDiscard(it.id, it.slug) }
                  : {})}
              />
            </div>
          );
        }
        if (it.type === "permission_prompt") {
          return (
            <div
              key={it.id}
              className="message-row message-row-permission"
              data-row-id={it.id}
            >
              <PermissionPromptSection
                itemId={it.id}
                payload={it.payload}
                toolCall={toolCallsById.get(it.payload.toolCall.toolCallId)}
                resolved={it.resolved}
                onResolved={(state) =>
                  props.onPermissionPromptResolved?.(
                    it.payload.sessionId,
                    it.id,
                    state,
                  )
                }
              />
            </div>
          );
        }
        if (it.type === "question_prompt") {
          return (
            <div
              key={it.id}
              className="message-row message-row-question"
              data-row-id={it.id}
            >
              <QuestionPromptSection
                itemId={it.id}
                payload={it.payload}
                resolved={it.resolved}
                onResolved={(state) =>
                  props.onQuestionPromptResolved?.(
                    it.payload.sessionId,
                    it.id,
                    state,
                  )
                }
              />
            </div>
          );
        }
        if (it.type === "ext_frame") {
          // A frame only extensions know: drawn by a registered message
          // renderer, dropped from the transcript when none matches.
          return (
            <ExtensionMessageView
              key={it.id}
              item={{
                sessionId: props.sessionId || "",
                itemId: it.id,
                type: "ext_frame",
                event: it.event,
                data: it.data,
              }}
            />
          );
        }
        const rowBackgroundTask = props.backgroundTasksByToolCallId?.get(
          it.toolCallId,
        );
        const byId = [
          "background_wait",
          "background_output",
          "background_stop",
        ].includes((it.title || "").toLowerCase());
        const taskId = byId ? parseToolArgs(it.argsText)?.task_id : undefined;
        const referencedTask =
          typeof taskId === "string" && props.sessionId
            ? props.backgroundTasks?.find(
                (task) =>
                  task.id === taskId && task.session_id === props.sessionId,
              )
            : undefined;
        const scopedBackgroundTasks =
          ["background_list", "preview_server"].includes(
            (it.title || "").toLowerCase(),
          ) && props.sessionId
            ? props.backgroundTasks?.filter(
                (task) => task.session_id === props.sessionId,
              )
            : undefined;
        return (
          <ToolCallMessage
            sessionId={props.sessionId}
            key={it.id}
            rowId={it.id}
            toolCallId={it.toolCallId}
            status={it.status}
            steerRecipient={steerRecipients?.get(it.toolCallId)}
            referencedTask={referencedTask}
            scopedBackgroundTasks={scopedBackgroundTasks}
            {...(props.pathRoots !== undefined
              ? { pathRoots: props.pathRoots }
              : {})}
            {...(rowBackgroundTask
              ? { backgroundTask: rowBackgroundTask }
              : {})}
            {...((rowBackgroundTask || referencedTask?.running) &&
            props.backgroundNowMs !== undefined
              ? { backgroundNowMs: props.backgroundNowMs }
              : {})}
            {...(it.title !== undefined ? { title: it.title } : {})}
            {...(it.kind !== undefined ? { kind: it.kind } : {})}
            {...(it.argsText !== undefined ? { argsText: it.argsText } : {})}
            {...(it.inputPreview !== undefined
              ? { inputPreview: it.inputPreview }
              : {})}
            {...(it.resultText !== undefined
              ? { resultText: it.resultText }
              : {})}
            {...(it.fullResultText !== undefined
              ? { fullResultText: it.fullResultText }
              : {})}
            {...(it.resultWasTruncated === true
              ? { resultWasTruncated: true }
              : {})}
            {...(it.todoPlan !== undefined ? { todoPlan: it.todoPlan } : {})}
            {...(it.agentTool === true ? { agentTool: true } : {})}
            {...(it.images !== undefined ? { images: it.images } : {})}
            {...(it.artifacts !== undefined
              ? {
                  artifacts: it.artifacts.filter(
                    (artifact) => !inlineArtifactIds.has(artifact.id),
                  ),
                }
              : {})}
            {...(typeof it.durationMs === "number"
              ? { durationMs: it.durationMs }
              : {})}
            {...(typeof it.startedAtMs === "number"
              ? { startedAtMs: it.startedAtMs }
              : {})}
            {...(permissionWaitingToolCallIds.has(it.toolCallId)
              ? { permissionWaiting: true }
              : {})}
            {...(props.onFetchToolCallFull
              ? { onFetchToolCallFull: props.onFetchToolCallFull }
              : {})}
          />
        );
      })}
      {/* The tail rows below belong under the newest message: a window cut short
          of it (the reader deep in history) leaves them out. */}
      {/* The live line stands under the transcript for the whole turn and always
          says what is happening, in general words at least. It used to vanish once
          the turn had written any text and to fall silent under a reasoning row,
          which read as a turn that had stopped. */}
      {props.generating === true && renderEnd === props.items.length ? (
        <TypingDotsMessage
          {...(liveStatus
            ? {
                statusKind: liveStatus.kind,
                statusKey: liveStatus.key,
                ...(liveStatus.keyParams
                  ? { statusKeyParams: liveStatus.keyParams }
                  : {}),
                ...(liveStatus.step ? { statusStep: liveStatus.step } : {}),
              }
            : {})}
          {...(typeof liveStatus?.startedAtMs === "number"
            ? { startedAtMs: liveStatus.startedAtMs }
            : {})}
          {...turnLineProps(props.turnProgress, liveStatus?.turnStartedAtMs)}
          {...(props.runningTasks ? { runningTasks: props.runningTasks } : {})}
          {...(props.onOpenTasks ? { onOpenTasks: props.onOpenTasks } : {})}
        />
      ) : null}
      {/* The turn is over, the work it started is not. The same dots stay at the tail
          with the count beside them, so a chat with tasks in flight does not read as
          finished; the running turn's line above already carries that count. */}
      {tailTasks > 0 &&
      !endsOnFinishedLine &&
      renderEnd === props.items.length ? (
        <TypingDotsMessage
          tasksOnly={true}
          runningTasks={tailTasks}
          {...(props.onOpenTasks ? { onOpenTasks: props.onOpenTasks } : {})}
        />
      ) : null}
      {/* Between turns keep an empty slot with the base line's padding, unless the
          finished turn's line already stands where the live line stood. */}
      {props.generating !== true &&
      tailTasks === 0 &&
      !endsOnFinishedLine &&
      renderEnd === props.items.length ? (
        <TypingDotsMessage idle={true} />
      ) : null}
      {/* The checklist closes the transcript while the turn runs. */}
      {renderEnd === props.items.length ? (
        <TodoChecklistMessage
          sessionId={(props.sessionId ?? "").trim()}
          entries={props.todoPlan}
          shown={todoChecklistOnScreen}
        />
      ) : null}
    </>
  );
}
