import { backgroundWakeItem } from "./backgroundWake";
import {
  applyGoalTurnToItems,
  goalTurnItem,
  sessionGoalEventOf,
  type SessionGoalUpdate,
} from "./goal";
import type { MutableRefObject } from "react";
import {
  namedErrorEventMessage,
  openAIStreamErrorCode,
  openAIStreamErrorMessage,
} from "./streamError";
import { normalizeTodoPlanSnapshot } from "./todoToolPreview";
import { todoPlanFromPlanFrame } from "./todoChecklist";
import type { TodoPlanEntry } from "./todoToolPreview";
import { parseSSEBlocks } from "./sse";
import type { IncomingFrame } from "../extensions/incomingStream";
import { queuedUserMessageItem } from "./queuedUserMessage";
import { sessionMessageFiles } from "./sessionMessageFiles";
import { parseToolArtifacts } from "./toolArtifacts";
import type { TokenUsage, TranscriptItem } from "./types";
import { turnProgressFromFrame, type TurnProgress } from "./turnProgress";
import { generationSummaryFromFrame } from "./generationSpeed";
import { applyMessagePatches, type MessagePatch } from "./messagePatches";
import type { ProviderUsage } from "./providerUsage";
import {
  sessionSettingsEventOf,
  type SessionSettingsEvent,
} from "./sessionSettings";
import { t } from "../i18n/i18n";

/** SSE event names the host turns into rows or callbacks of its own. A frame
 * of any other name (and a default-data text frame) is offered to the
 * extensions' message renderers as one `ext_frame` row. */
export const KNOWN_STREAM_EVENTS: ReadonlySet<string> = new Set([
  "",
  "desync",
  "error",
  "token_usage",
  "coddy_meta",
  "turn_progress",
  "plan",
  "usage_update",
  "provider_usage",
  "background_wake",
  "goal_turn",
  "user_message",
  "session_settings",
  "session_goal",
  "message_queue",
  "memory_run",
  "permission",
  "question",
  "message_patch",
  "tool_call",
  "tool_call_update",
]);

export type ContextUsageUpdate = {
  used: number;
  size: number;
};

type ToolCallUpdate = {
  toolCallId: string;
  title?: string;
  kind?: string;
  status?: string;
  /** `agentTool` marks a call of the agent behind an acp model. */
  _meta?: { coddy?: { agentTool?: boolean } };
};

type ToolCallStatusUpdate = {
  toolCallId: string;
  status?: string;
  content?: Array<{ type: string; content: { type: string; text?: string } }>;
  _meta?: {
    coddy?: {
      toolInputProgress?: { input_preview?: unknown };
      toolResultPreview?: { truncated?: boolean; totalLines?: number };
      todoPlan?: unknown;
      /** Pictures the call returned, in the files shape of a message. */
      images?: unknown;
      /** Downloadable files a share_file tool call deliberately shared. */
      artifacts?: unknown;
      display?: unknown;
      data?: unknown;
    };
  };
  /** ACP uses `meta`, while Responses streams use `_meta`. */
  meta?: {
    coddy?: {
      artifacts?: unknown;
      display?: unknown;
      data?: unknown;
    };
  };
};

function toolSseShowsTruncatedPreview(u: ToolCallStatusUpdate): boolean {
  const p = u._meta?.coddy?.toolResultPreview;
  return !!(p && p.truncated === true);
}

function todoPlanFromToolStatus(u: ToolCallStatusUpdate) {
  return normalizeTodoPlanSnapshot(u._meta?.coddy?.todoPlan);
}

/** The pictures a finished call showed the model (`read` on an image file). */
function imagesFromToolStatus(u: ToolCallStatusUpdate) {
  const raw = u._meta?.coddy?.images;
  if (raw === undefined) return undefined;
  const images = sessionMessageFiles(raw, "");
  return images.length > 0 ? images : undefined;
}

function structuredResultFromToolStatus(u: ToolCallStatusUpdate) {
  const display = u._meta?.coddy?.display ?? u.meta?.coddy?.display;
  const data = u._meta?.coddy?.data ?? u.meta?.coddy?.data;
  return {
    ...(display !== undefined ? { display } : {}),
    ...(data !== undefined ? { data } : {}),
  };
}

function artifactsFromToolStatus(u: ToolCallStatusUpdate) {
  const raw = u._meta?.coddy?.artifacts ?? u.meta?.coddy?.artifacts;
  if (raw === undefined) return undefined;
  const artifacts = parseToolArtifacts(raw);
  return artifacts.length > 0 ? artifacts : undefined;
}

/**
 * Shortest gap between the first reasoning frame and the end of thinking that is
 * still a measurement rather than one flush of a non-streamed response.
 */
export const minMeasurableThinkingMs = 5;

/** Longest a queued tool row waits for an animation frame before a timer lands it. */
export const toolFlushFallbackMs = 250;

function reasoningDurationCacheKey(text: string): string {
  return text.trim().replace(/\s+/g, " ");
}

/**
 * Where a reader of a turn's stream got to, kept up to date frame by frame so
 * it survives a reader that is aborted half way.
 *
 * The composer relay records the same bytes the POST stream carries, one frame
 * per write, and numbers them from 1; the primary POST stream carries no ids,
 * so its reader counts the frames instead. A tab that released its POST stream
 * (a Stop the server did not take) resumes the relay after `frames` and goes
 * on writing into the segment it was writing into, rather than being replayed
 * the whole turn on top of what it already shows.
 */
export type ComposerStreamCursor = {
  extensionStreamId?: string;
  /** Frames consumed: the relay sequence of the last one. */
  frames: number;
  /** The open assistant text segment. */
  assistantId: string;
  /** A tool call or reasoning row closed that segment: text opens a new one. */
  segmentDirty: boolean;
  segmentHasText: boolean;
  /** Lands rows the reader still holds back (the batched tool rows). */
  flush?: () => void;
};

export type ConsumeComposerSseParams = {
  /** Browser extension middleware, shared by fresh and resumed turn readers. */
  incoming?:
    | {
        sessionId: string;
        transport: "post" | "relay";
        process: (frame: IncomingFrame) => string;
        observe?: (
          frame: IncomingFrame & { sequence: string; streamId?: string },
        ) => void;
        /** A frame of an event the host has no row for: the host keeps it as
         * one `ext_frame` transcript item when a message renderer draws it. */
        onExtFrame?: (frame: {
          event: string;
          data: string;
          id: string;
        }) => void;
        ready?: Promise<void>;
      }
    | undefined;
  reader: ReadableStreamDefaultReader<Uint8Array>;
  dec: TextDecoder;
  carry: { buf: string };
  assistantId: string;
  /** The session this stream reads: a queued picture's row opens from its assets. */
  sessionId?: string;
  /** Kept up to date while the stream is read. With `frames` above zero the
   *  reader resumes in that cursor's segment instead of `assistantId`. */
  cursor?: ComposerStreamCursor;
  applyStreamItems: (fn: (prev: TranscriptItem[]) => TranscriptItem[]) => void;
  setTokenUsage: (u: TokenUsage | null) => void;
  setContextUsage: (u: ContextUsageUpdate) => void;
  tokenBaselineRef: MutableRefObject<{
    input: number;
    output: number;
    total: number;
    cached?: number;
    known?: boolean;
  }>;
  reasoningDurationMsByContentRef: MutableRefObject<Map<string, number>>;
  newId: (prefix: string) => string;
  /** Coddy extension. Fired when the `question` tool blocks for answers (matches session/request_question payload shape). */
  onQuestion?: (payload: Record<string, unknown>) => void;
  /** Coddy extension. Fired when a guarded tool blocks for permission (matches session/request_permission payload shape). */
  onPermission?: (payload: Record<string, unknown>) => void;
  /** Coddy extension. The provider account snapshot when the turn stream carries one (`event: provider_usage`). */
  onProviderUsage?: (usage: ProviderUsage) => void;
  /** Coddy extension. What the session message queue holds now (`event: message_queue`). */
  onMessageQueue?: (queue: QueuedMessageSnapshot) => void;
  /** Coddy extension. The session's settings changed during this turn - a
   *  command, the permission dialog, the model's own switch
   *  (`event: session_settings`). */
  onSessionSettings?: (event: SessionSettingsEvent) => void;
  /** Coddy extension. The session's goal changed during this turn - set,
   *  checked, continued, paused, cleared (`event: session_goal`). */
  onSessionGoal?: (update: SessionGoalUpdate) => void;
  /** Coddy extension. The running turn's clock and generated tokens (`event: turn_progress`). */
  onTurnProgress?: (progress: TurnProgress) => void;
  /** The session's todo checklist after a change the turn made (`event: plan`);
   *  an empty list once it is archived. A design plan's frame is not passed on. */
  onTodoPlan?: (entries: TodoPlanEntry[]) => void;
  /** Coddy extension. The input was only settings commands: no turn ran and
   *  nothing of the exchange is in the history (`coddy_meta` carries
   *  `settings_only`); the selectors show the change. */
  onSettingsOnly?: () => void;
};

/** One follow-up still waiting for the running turn to read it. */
export type QueuedMessageEvt = { id: string; text: string; createdAt?: string };

/** A whole queue plus the version that orders it against other deliveries. */
export type QueuedMessageSnapshot = {
  messages: QueuedMessageEvt[];
  version: number;
};

export type ConsumeComposerSseResult = {
  streamErrorMessage: string | null;
  /** Machine-readable `error.code` of the frame that ended the stream, when it carried one. */
  streamErrorCode: string | null;
  /** Sequence of the last relay frame consumed, for resuming after a dropped connection. */
  lastEventId: string;
  /** True when the relay reported it had already dropped frames this client never saw. */
  desynced: boolean;
  flushToolQueue: () => void;
  finishThinking: () => void;
  ensureAssistant: (
    patch?: Partial<Extract<TranscriptItem, { type: "assistant_message" }>>,
  ) => void;
  /** Id of the last (currently open) assistant text segment, for finalize/fill. */
  lastAssistantId: string;
  /** Every row the stream wrote its answer into, in order (see assistantIds). */
  assistantIds: string[];
};

export async function consumeComposerSseReader(
  p: ConsumeComposerSseParams,
): Promise<ConsumeComposerSseResult> {
  const incomingReady = p.incoming?.ready;
  if (incomingReady) {
    // Initial module loading must finish before a fast POST or replay is read.
    // A broken server or an uncooperative activation cannot hold a reader forever.
    await new Promise<void>((resolve) => {
      const timer = window.setTimeout(resolve, 11000);
      const finish = () => {
        window.clearTimeout(timer);
        resolve();
      };
      void incomingReady.then(finish, finish);
    });
  }
  const {
    reader,
    dec,
    carry,
    assistantId,
    sessionId,
    applyStreamItems,
    setTokenUsage,
    setContextUsage,
    tokenBaselineRef,
    reasoningDurationMsByContentRef,
    newId,
    onQuestion,
    onPermission,
    onProviderUsage,
    onMessageQueue,
    onSessionSettings,
    onSessionGoal,
    onTurnProgress,
    onTodoPlan,
    onSettingsOnly,
    cursor,
  } = p;
  // A stats snapshot may already include a frame that has not arrived here.
  // Sum frames independently, then merge with the snapshot instead of adding
  // each frame to whichever snapshot happened to arrive last.
  const start = { ...tokenBaselineRef.current };
  let liveInput = start.input;
  let liveOutput = start.output;
  let liveCached = start.cached ?? 0;
  const transformIncoming = (raw: ReturnType<typeof parseSSEBlocks>[number]) =>
    p.incoming
      ? {
          ...raw,
          data: p.incoming.process({
            ...raw,
            sessionId: p.incoming.sessionId,
            transport: p.incoming.transport,
          }),
        }
      : raw;

  // Streaming assistant segmentation. Text before any tool/thinking stays in
  // one bubble; when text resumes AFTER a tool call or thinking row we open a
  // NEW assistant bubble, so the live transcript interleaves in arrival order
  // (matching the chronological order loadMessages later applies from the
  // server). `currentAssistantId` points at the open text segment;
  // `assistantSegmentDirty` means the next text delta must start a fresh one.
  const resuming = !!cursor && cursor.frames > 0;
  let currentAssistantId = resuming ? cursor.assistantId : assistantId;
  // Every row this stream wrote its answer into: an answer whose text and
  // reasoning interleave (an ACP agent thinking between two parts of one
  // answer) is a row per part. Once the persisted message replaces them it
  // carries the id of one of them, which the end of the turn looks for.
  const assistantIds = new Set<string>();

  // The checklist a plan frame carries; a design plan's frame, or one that
  // does not read as a checklist, is dropped.
  const deliverTodoPlan = (data: string) => {
    let parsed: unknown;
    try {
      parsed = JSON.parse(data);
    } catch {
      return;
    }
    const entries = todoPlanFromPlanFrame(parsed);
    if (entries) onTodoPlan?.(entries);
  };
  let assistantSegmentDirty = resuming ? cursor.segmentDirty : false;

  const toolQueue: Array<
    Partial<Extract<TranscriptItem, { type: "tool_call" }>> & {
      toolCallId: string;
    }
  > = [];
  let raf = 0;
  let flushTimer = 0;
  const flushToolQueue = () => {
    raf = 0;
    if (flushTimer) {
      window.clearTimeout(flushTimer);
      flushTimer = 0;
    }
    if (toolQueue.length === 0) return;
    const pending = toolQueue.splice(0, toolQueue.length);
    applyStreamItems((prev) => {
      let next = prev;
      for (const upd of pending) {
        const idx = next.findIndex(
          (x) => x.type === "tool_call" && x.toolCallId === upd.toolCallId,
        );
        if (idx < 0) {
          const itBase: Extract<TranscriptItem, { type: "tool_call" }> = {
            id: newId("t"),
            type: "tool_call",
            toolCallId: upd.toolCallId,
            status: (upd.status as any) || "pending",
          };
          const it: Extract<TranscriptItem, { type: "tool_call" }> = {
            ...itBase,
          };
          if (upd.title !== undefined) it.title = upd.title;
          if (upd.kind !== undefined) it.kind = upd.kind;
          if (upd.argsText !== undefined) it.argsText = upd.argsText;
          if (upd.inputPreview !== undefined)
            it.inputPreview = upd.inputPreview;
          if (upd.resultText !== undefined) it.resultText = upd.resultText;
          if (upd.resultWasTruncated !== undefined)
            it.resultWasTruncated = upd.resultWasTruncated;
          if (upd.fullResultText !== undefined)
            it.fullResultText = upd.fullResultText;
          if (upd.todoPlan !== undefined) it.todoPlan = upd.todoPlan;
          if (upd.images !== undefined) it.images = upd.images;
          if (upd.artifacts !== undefined) it.artifacts = upd.artifacts;
          if (upd.agentTool) it.agentTool = true;
          if (upd.startedAtMs !== undefined) it.startedAtMs = upd.startedAtMs;
          if (upd.finishedAtMs !== undefined)
            it.finishedAtMs = upd.finishedAtMs;
          if (upd.durationMs !== undefined) it.durationMs = upd.durationMs;
          // Append at the end in arrival order and mark the assistant segment
          // dirty so text after this tool call opens a new bubble below it.
          const arr = next === prev ? [...next] : next;
          arr.push(it);
          next = arr;
          assistantSegmentDirty = true;
          continue;
        }
        const arr = next === prev ? [...next] : next;
        const cur = arr[idx] as Extract<TranscriptItem, { type: "tool_call" }>;
        const nextStarted =
          upd.startedAtMs !== undefined ? upd.startedAtMs : cur.startedAtMs;
        const nextFinished =
          upd.finishedAtMs !== undefined ? upd.finishedAtMs : cur.finishedAtMs;
        const nextDuration =
          upd.durationMs !== undefined
            ? upd.durationMs
            : nextStarted && nextFinished
              ? Math.max(0, nextFinished - nextStarted)
              : cur.durationMs;
        const merged: Extract<TranscriptItem, { type: "tool_call" }> = {
          ...cur,
          status: (upd.status as any) || cur.status,
        };
        if (nextStarted !== undefined) merged.startedAtMs = nextStarted;
        if (nextFinished !== undefined) merged.finishedAtMs = nextFinished;
        if (nextDuration !== undefined) merged.durationMs = nextDuration;
        if (upd.title !== undefined) merged.title = upd.title;
        if (upd.kind !== undefined) merged.kind = upd.kind;
        if (upd.argsText !== undefined) merged.argsText = upd.argsText;
        if (upd.inputPreview !== undefined)
          merged.inputPreview = upd.inputPreview;
        if (upd.resultText !== undefined) merged.resultText = upd.resultText;
        if (upd.resultWasTruncated !== undefined)
          merged.resultWasTruncated = upd.resultWasTruncated;
        if (upd.fullResultText !== undefined)
          merged.fullResultText = upd.fullResultText;
        if (upd.todoPlan !== undefined) merged.todoPlan = upd.todoPlan;
        if (upd.images !== undefined) merged.images = upd.images;
        if (upd.artifacts !== undefined) merged.artifacts = upd.artifacts;
        if (upd.agentTool) merged.agentTool = true;
        arr[idx] = merged;
        next = arr;
      }
      return next;
    });
  };
  // A frame batches a burst of tool updates into one render. A tab that gets no
  // frames - hidden, or a window the browser treats as occluded - would hold the
  // rows back indefinitely, so a timer lands them regardless.
  const scheduleToolFlush = () => {
    if (raf || flushTimer) return;
    raf = window.requestAnimationFrame(flushToolQueue);
    flushTimer = window.setTimeout(flushToolQueue, toolFlushFallbackMs);
  };

  const ensureAssistant = (
    patch?: Partial<Extract<TranscriptItem, { type: "assistant_message" }>>,
  ) => {
    assistantIds.add(currentAssistantId);
    applyStreamItems((prev) => {
      const idx = prev.findIndex(
        (x) => x.type === "assistant_message" && x.id === currentAssistantId,
      );
      if (idx < 0) {
        const base: Extract<TranscriptItem, { type: "assistant_message" }> = {
          id: currentAssistantId,
          type: "assistant_message",
          content: "",
          streaming: true,
        };
        return [...prev, { ...base, ...(patch || {}) }];
      }
      if (!patch) return prev;
      const next = [...prev];
      const cur = next[idx] as Extract<
        TranscriptItem,
        { type: "assistant_message" }
      >;
      next[idx] = { ...cur, ...patch };
      return next;
    });
  };

  // When the frame being handled happened. A frame the relay replays after a
  // reload carries its age, and dating it on arrival restarted a reasoning
  // block's clock at the reload and read 0ms for a tool call whose start and end
  // were replayed in the same burst. Outside a frame it is simply now.
  let frameAt: number | null = null;
  const eventNow = () => frameAt ?? Date.now();

  let activeThinkingId: string | null = null;
  let activeThinkingStarted = 0;
  // The reasoning row the model call in flight wrote, if any: the call's
  // token_usage, which follows it, puts what its reasoning cost there.
  let callThinkingId: string | null = null;
  // Rows inserted above text already on screen are not the start of a new
  // reasoning part. A later independent row still parts an ACP agent's answer.
  const thinkingAttachedLate = new Set<string>();
  const appendThinking = (delta: string) => {
    const freezeAt = eventNow();
    if (!activeThinkingId) {
      activeThinkingId = newId("r");
      activeThinkingStarted = freezeAt;
      callThinkingId = activeThinkingId;
    }
    const id = activeThinkingId;
    // Queued tool rows came first in the stream; they land before a new
    // reasoning row does, not after it.
    flushToolQueue();
    applyStreamItems((prev) => {
      const known = prev.some((it) => it.type === "thinking" && it.id === id);
      const newRow: Extract<TranscriptItem, { type: "thinking" }> = {
        id,
        type: "thinking",
        status: "in_progress",
        content: "",
        startedAtMs: freezeAt,
      };
      let next: TranscriptItem[];
      if (known) {
        next = prev;
      } else if (!assistantSegmentDirty) {
        // Reasoning that arrives after answer text belongs to that answer. Put
        // its disclosure above the existing bubble and keep subsequent deltas
        // in the same Markdown document instead of rotating the bubble.
        const answerIdx = prev.findIndex(
          (it) =>
            it.type === "assistant_message" && it.id === currentAssistantId,
        );
        next = [...prev];
        const hasIndependentThinking = prev
          .slice(0, Math.max(0, answerIdx))
          .some(
            (it) => it.type === "thinking" && !thinkingAttachedLate.has(it.id),
          );
        if (answerIdx >= 0 && !hasIndependentThinking) {
          next.splice(answerIdx, 0, newRow);
          thinkingAttachedLate.add(id);
        } else {
          next.push(newRow);
          assistantSegmentDirty = true;
        }
      } else {
        // A tool call or another chronological row already closed the answer:
        // reasoning lands below it and the next text still opens a new bubble.
        next = [...prev, newRow];
      }
      next = next.map((it) =>
        it.type === "thinking" && it.id === id
          ? { ...it, content: it.content + delta }
          : it,
      );
      return next;
    });
  };
  const finishThinking = () => {
    if (!activeThinkingId) return;
    const id = activeThinkingId;
    const dur = Math.max(0, eventNow() - activeThinkingStarted);
    // A model configured with stream: false delivers its reasoning and its answer
    // in the same flush, so this clock measures the gap between two frames rather
    // than how long the model thought. Below the floor there is nothing to report:
    // the row shows "-" instead of a fabricated millisecond.
    const measured = dur >= minMeasurableThinkingMs;
    applyStreamItems((prev) =>
      prev.map((it) => {
        if (it.type !== "thinking" || it.id !== id) {
          return it;
        }
        const nextIt = {
          ...it,
          status: "completed" as const,
          ...(measured ? { durationMs: dur } : {}),
        };
        const dk = reasoningDurationCacheKey(nextIt.content);
        if (measured && dk.length > 0) {
          reasoningDurationMsByContentRef.current.set(dk, dur);
        }
        return nextIt;
      }),
    );
    activeThinkingId = null;
  };

  // Whitespace that would be the first thing in a segment is held back until
  // text follows it. A model calling several tools in one answer puts "\n\n"
  // between the calls, and opening a segment for that alone left an empty,
  // zero-height row between the tool rows that still took the column's gap.
  let pendingWhitespace = "";
  let currentSegmentHasText = resuming ? cursor.segmentHasText : false;
  // A relay frame names its sequence; a POST frame is counted.
  let currentFrames = cursor?.frames ?? 0;
  const extensionStreamId =
    cursor?.extensionStreamId ??
    (p.incoming?.observe ? newId("extension_stream") : "");
  if (cursor) cursor.extensionStreamId = extensionStreamId;
  const countFrame = (id: string) => {
    const seq = id ? Number(id) : NaN;
    currentFrames = Number.isInteger(seq) && seq > 0 ? seq : currentFrames + 1;
    if (cursor) cursor.frames = currentFrames;
  };
  // Run after every batch of frames, before the next read: an abort lands only
  // on a read, so the cursor then holds the state after the last counted frame.
  const syncCursor = () => {
    if (!cursor) return;
    cursor.assistantId = currentAssistantId;
    cursor.segmentDirty = assistantSegmentDirty;
    cursor.segmentHasText = currentSegmentHasText;
  };
  const appendText = (c: string) => {
    // Land any queued tool rows first, then open a new assistant
    // segment if a tool/thinking closed the previous one, so text
    // interleaves with tools in arrival order.
    flushToolQueue();
    const blank = !/\S/.test(c);
    if (blank && (assistantSegmentDirty || !currentSegmentHasText)) {
      pendingWhitespace += c;
      return;
    }
    if (!blank) {
      finishThinking();
    }
    const text = pendingWhitespace + c;
    pendingWhitespace = "";
    if (assistantSegmentDirty) {
      currentAssistantId = newId("a");
      assistantSegmentDirty = false;
      currentSegmentHasText = false;
    }
    ensureAssistant();
    currentSegmentHasText = true;
    applyStreamItems((prev) =>
      prev.map((it) =>
        it.type === "assistant_message" && it.id === currentAssistantId
          ? { ...it, content: it.content + text }
          : it,
      ),
    );
  };
  const patchRevisions = new Map<string, number>();
  const applyMessagePatchFrame = (data: string) => {
    let raw: {
      messageId?: unknown;
      revision?: unknown;
      patches?: MessagePatch[];
    };
    try {
      raw = JSON.parse(data);
    } catch {
      return;
    }
    if (!raw || typeof raw !== "object") return;
    const messageId = String(raw.messageId ?? "");
    const revision = Number(raw.revision);
    if (
      !messageId ||
      !Number.isInteger(revision) ||
      revision <= 0 ||
      revision <= (patchRevisions.get(messageId) ?? 0) ||
      !Array.isArray(raw.patches)
    )
      return;
    flushToolQueue();
    if (assistantSegmentDirty) {
      currentAssistantId = newId("a");
      assistantSegmentDirty = false;
      currentSegmentHasText = false;
    }
    applyStreamItems((prev) => {
      try {
        let id = currentAssistantId;
        const existing = prev.findIndex(
          (item) =>
            item.type === "assistant_message" && item.messageId === messageId,
        );
        if (existing >= 0) {
          id = prev[existing]!.id;
        }
        let current = prev.findIndex(
          (item) => item.type === "assistant_message" && item.id === id,
        );
        if (
          existing < 0 &&
          current >= 0 &&
          (
            prev[current] as Extract<
              TranscriptItem,
              { type: "assistant_message" }
            >
          ).messageId
        ) {
          id = newId("a");
          current = -1;
        }
        assistantIds.add(id);
        if (current < 0) {
          const content = applyMessagePatches("", raw.patches!);
          patchRevisions.set(messageId, revision);
          if (id === currentAssistantId) {
            currentSegmentHasText = /\S/.test(content);
          }
          return [
            ...prev,
            {
              id,
              type: "assistant_message",
              content,
              streaming: true,
              messageId,
            },
          ];
        }
        const row = prev[current] as Extract<
          TranscriptItem,
          { type: "assistant_message" }
        >;
        const content = applyMessagePatches(row.content, raw.patches!);
        const next = [...prev];
        next[current] = { ...row, content, messageId };
        patchRevisions.set(messageId, revision);
        if (id === currentAssistantId) {
          currentSegmentHasText = /\S/.test(content);
        }
        return next;
      } catch {
        return prev;
      }
    });
  };
  const applyAssistantImages = (data: string) => {
    let raw: { messageId?: unknown; images?: unknown };
    try {
      raw = JSON.parse(data);
    } catch {
      return;
    }
    if (
      !raw ||
      typeof raw.messageId !== "string" ||
      !/^msg_\d+$/.test(raw.messageId)
    )
      return;
    const images = sessionMessageFiles(raw.images, "").filter(
      (f) =>
        f.mimeType.toLowerCase().startsWith("image/") &&
        (f.url || f.previewUrl),
    );
    if (!images.length) return;
    flushToolQueue();
    finishThinking();
    if (assistantSegmentDirty) {
      currentAssistantId = newId("a");
      assistantSegmentDirty = false;
      currentSegmentHasText = false;
    }
    const id = currentAssistantId;
    const messageId = raw.messageId;
    assistantIds.add(id);
    applyStreamItems((prev) => {
      const existing = prev.findIndex(
        (it) => it.type === "assistant_message" && it.messageId === messageId,
      );
      const current = prev.findIndex(
        (it) => it.type === "assistant_message" && it.id === id,
      );
      const idx = existing >= 0 ? existing : current;
      if (idx < 0)
        return [
          ...prev,
          {
            id,
            type: "assistant_message",
            content: "",
            streaming: true,
            messageId,
            files: images,
          },
        ];
      const row = prev[idx] as Extract<
        TranscriptItem,
        { type: "assistant_message" }
      >;
      const next = [...prev];
      next[idx] = { ...row, messageId, files: images };
      return next;
    });
  };
  const applyChoiceDelta = (
    delta: { content?: unknown; reasoning_content?: unknown } | undefined,
  ) => {
    const c = typeof delta?.content === "string" ? delta.content : "";
    const r =
      typeof delta?.reasoning_content === "string"
        ? delta.reasoning_content
        : "";
    if (r) {
      appendThinking(r);
    }
    if (c) {
      appendText(c);
    }
  };

  let sawDone = false;
  let streamErrorMessage: string | null = null;
  let streamErrorCode: string | null = null;
  let lastEventId = "";
  let desynced = false;
  let streamHalted = false;
  if (cursor)
    cursor.flush = () => {
      flushToolQueue();
      syncCursor();
    };
  // The two frame loops below share this preamble: run the extension
  // processors, count the frame and publish it for observation. Keeping it in
  // one place is what stops the tail loop from drifting off the main one.
  const dispatch = (raw: ReturnType<typeof parseSSEBlocks>[number]) => {
    const ev = transformIncoming(raw);
    countFrame(ev.id);
    p.incoming?.observe?.({
      ...raw,
      sessionId: p.incoming.sessionId,
      transport: p.incoming.transport,
      sequence: ev.id || String(currentFrames),
      streamId: extensionStreamId,
    });
    // A frame the host has no row for is offered to the extensions' message
    // renderers; the host keeps the ones a renderer draws (see `ext_frame`).
    if (
      p.incoming?.onExtFrame &&
      ev.data &&
      ev.data !== "[DONE]" &&
      !KNOWN_STREAM_EVENTS.has(ev.event)
    )
      p.incoming.onExtFrame({
        event: ev.event,
        data: ev.data,
        id: ev.id || String(currentFrames),
      });
    frameAt = typeof ev.ageMs === "number" ? Date.now() - ev.ageMs : null;
    if (ev.id) {
      lastEventId = ev.id;
    }
    return ev;
  };
  while (true) {
    const step = await reader.read();
    if (step.done) {
      break;
    }
    const events = parseSSEBlocks(
      dec.decode(step.value, { stream: true }),
      carry,
    );
    for (const raw of events) {
      const ev = dispatch(raw);
      if (ev.data === "[DONE]") {
        sawDone = true;
        break;
      }

      // The relay trimmed frames this client never received, so what follows would
      // render with a hole in it. Reporting it lets the caller reload the transcript.
      if (ev.event === "desync") {
        desynced = true;
        continue;
      }

      // A failed turn - and the relay's "there is nothing to watch" answer -
      // arrives as a NAMED error event, so it never reaches the unnamed-data
      // branch below. Left unhandled, the reader just keeps looping.
      if (ev.event === "error") {
        let parsed: unknown;
        try {
          parsed = JSON.parse(ev.data);
        } catch {
          continue;
        }
        streamErrorMessage =
          namedErrorEventMessage(parsed) ?? t("messages.streamEnded");
        streamErrorCode = openAIStreamErrorCode(parsed);
        streamHalted = true;
        try {
          await reader.cancel();
        } catch {
          // ignore
        }
        break;
      }

      if (!ev.event) {
        let delta: unknown;
        try {
          delta = JSON.parse(ev.data);
        } catch {
          continue;
        }
        const sseErr = openAIStreamErrorMessage(delta);
        if (sseErr) {
          streamErrorMessage = sseErr;
          streamErrorCode = openAIStreamErrorCode(delta);
          streamHalted = true;
          try {
            await reader.cancel();
          } catch {
            // ignore
          }
          break;
        }
        const d = delta as {
          choices?: Array<{
            delta?: { content?: unknown; reasoning_content?: unknown };
          }>;
        };
        try {
          applyChoiceDelta(d.choices?.[0]?.delta);
        } catch {
          // ignore
        }
        continue;
      }

      if (ev.event === "token_usage") {
        // Sent once a model call is over: what its reasoning cost belongs to
        // the reasoning row that call wrote, and the next call starts afresh.
        const thinkingId = callThinkingId;
        callThinkingId = null;
        try {
          const u = JSON.parse(ev.data) as TokenUsage;
          if (u.usageKnown === false || u.sessionUsageKnown === false)
            tokenBaselineRef.current.known = false;
          if (
            tokenBaselineRef.current.known === false ||
            (u.sessionUsageKnown === true && !u.sessionTotals)
          ) {
            setTokenUsage(null);
          } else {
            if (u.sessionTotals) {
              liveCached = u.sessionTotals.cachedInputTokens || 0;
              liveInput = u.sessionTotals.inputTokens;
              liveOutput = u.sessionTotals.outputTokens;
            } else {
              liveCached += u.cachedInputTokens || 0;
              liveInput += u.inputTokens || 0;
              liveOutput += u.outputTokens || 0;
            }
            const cachedInputTokens = Math.max(
              tokenBaselineRef.current.cached || 0,
              liveCached,
            );
            const merged: TokenUsage = {
              inputTokens: Math.max(tokenBaselineRef.current.input, liveInput),
              outputTokens: Math.max(
                tokenBaselineRef.current.output,
                liveOutput,
              ),
              totalTokens: Math.max(
                tokenBaselineRef.current.total,
                u.sessionTotals?.totalTokens ??
                  start.total + (u.totalTokens || 0),
              ),
              ...(cachedInputTokens > 0 ? { cachedInputTokens } : {}),
            };
            tokenBaselineRef.current = {
              ...tokenBaselineRef.current,
              input: merged.inputTokens,
              output: merged.outputTokens,
              total: merged.totalTokens,
              cached: cachedInputTokens,
            };
            setTokenUsage(merged);
          }
          const reasoningTokens = Number(u.reasoningTokens);
          if (
            thinkingId &&
            Number.isFinite(reasoningTokens) &&
            reasoningTokens > 0
          ) {
            applyStreamItems((prev) =>
              prev.map((it) =>
                it.type === "thinking" && it.id === thinkingId
                  ? { ...it, reasoningTokens: Math.floor(reasoningTokens) }
                  : it,
              ),
            );
          }
        } catch {
          // ignore
        }
        continue;
      }

      if (ev.event === "coddy_meta") {
        try {
          const raw = JSON.parse(ev.data) as {
            metadata?: { settings_only?: unknown };
          };
          if (String(raw.metadata?.settings_only) === "true") {
            onSettingsOnly?.();
          }
        } catch {
          // ignore
        }
        continue;
      }

      if (ev.event === "turn_progress") {
        try {
          const raw = JSON.parse(ev.data);
          const summary = generationSummaryFromFrame(raw);
          if (summary && typeof raw.startedAt === "string") {
            const id = "generation_" + raw.startedAt;
            // A continuation shares the admitted turn's id and publishes a
            // new cumulative average. Replace its earlier caption at the tail.
            applyStreamItems((prev) => [
              ...prev.filter((it) => it.id !== id),
              {
                id,
                type: "system_notice",
                level: "notice",
                message: "Generation complete",
                generation: summary,
                createdAtUtc: new Date(eventNow()).toISOString(),
              },
            ]);
          }
          const progress = turnProgressFromFrame(raw, ev.ageMs, Date.now());
          if (progress) {
            onTurnProgress?.(progress);
          }
        } catch {
          // ignore
        }
        continue;
      }

      if (ev.event === "message_patch") {
        applyMessagePatchFrame(ev.data);
        continue;
      }

      if (ev.event === "assistant_images") {
        applyAssistantImages(ev.data);
        continue;
      }

      if (ev.event === "plan") {
        deliverTodoPlan(ev.data);
        continue;
      }

      if (ev.event === "usage_update") {
        try {
          const raw = JSON.parse(ev.data) as ContextUsageUpdate;
          const used = Number(raw.used);
          const size = Number(raw.size);
          if (
            Number.isFinite(used) &&
            used >= 0 &&
            Number.isFinite(size) &&
            size > 0
          ) {
            setContextUsage({ used, size });
          }
        } catch {
          // ignore
        }
        continue;
      }

      if (ev.event === "provider_usage") {
        // Reserved on this stream today (the events stream carries the
        // snapshot between turns); a frame that does arrive is applied.
        try {
          const raw = JSON.parse(ev.data) as ProviderUsage;
          if (raw && typeof raw.provider === "string") {
            onProviderUsage?.(raw);
          }
        } catch {
          // ignore
        }
        continue;
      }

      // A turn nobody typed opens with the wake: an item that shows
      // nothing but opens the turn where the user's message would stand,
      // before anything the turn says.
      if (ev.event === "background_wake") {
        const wake = backgroundWakeItem(ev.data, newId("wake"));
        if (wake) {
          applyStreamItems((prev) => [...prev, wake]);
          assistantSegmentDirty = true;
        }
        continue;
      }

      // A turn the session supervisor started for the goal opens with its
      // row: where the turn begins, before anything the turn says, and in
      // place of the `/goal` prompt this tab sent for a kickoff or a resume.
      if (ev.event === "goal_turn") {
        const goalRow = goalTurnItem(ev.data, newId("goal"));
        if (goalRow) {
          flushToolQueue();
          finishThinking();
          applyStreamItems((prev) => applyGoalTurnToItems(prev, goalRow));
          assistantSegmentDirty = true;
        }
        continue;
      }

      // A queued follow-up the agent has just read enters the conversation
      // here, where it was read - not at the end, where a transcript reload
      // would otherwise be the first place it appears.
      if (ev.event === "user_message") {
        const item = queuedUserMessageItem(
          ev.data,
          newId("u"),
          new Date().toISOString(),
          sessionId,
        );
        if (item) {
          applyStreamItems((prev) => [...prev, item]);
          assistantSegmentDirty = true;
        }
        continue;
      }

      if (ev.event === "session_settings") {
        const parsed = sessionSettingsEventOf(ev.data);
        if (parsed) {
          onSessionSettings?.(parsed);
        }
        continue;
      }

      if (ev.event === "session_goal") {
        const parsed = sessionGoalEventOf(ev.data);
        if (parsed) {
          onSessionGoal?.(parsed);
        }
        continue;
      }

      if (ev.event === "message_queue") {
        try {
          const raw = JSON.parse(ev.data) as {
            messages?: unknown;
            version?: unknown;
          };
          const rows = Array.isArray(raw.messages) ? raw.messages : [];
          onMessageQueue?.({
            messages: rows
              .map((r) => r as QueuedMessageEvt)
              .filter(
                (r) =>
                  r && typeof r.id === "string" && typeof r.text === "string",
              ),
            version: typeof raw.version === "number" ? raw.version : 0,
          });
        } catch {
          // ignore
        }
        continue;
      }

      if (ev.event === "permission") {
        try {
          // The gate row is applied straight away, outside the rAF-batched
          // tool queue, so the row that raised it has to land first or the
          // card renders above its own tool call.
          flushToolQueue();
          const raw = JSON.parse(ev.data) as Record<string, unknown>;
          onPermission?.(raw);
        } catch {
          // ignore
        }
        continue;
      }

      if (ev.event === "question") {
        try {
          // Same ordering rule as the permission gate above.
          flushToolQueue();
          const raw = JSON.parse(ev.data) as Record<string, unknown>;
          onQuestion?.(raw);
        } catch {
          // ignore
        }
        continue;
      }

      if (ev.event === "tool_call") {
        try {
          finishThinking();
          const t = JSON.parse(ev.data) as ToolCallUpdate;
          const now = eventNow();
          const patch: Partial<
            Extract<TranscriptItem, { type: "tool_call" }>
          > & { toolCallId: string } = {
            toolCallId: t.toolCallId,
            status: (t.status as any) || "pending",
            startedAtMs: now,
          };
          if (t.title !== undefined) patch.title = t.title;
          if (t.kind !== undefined) patch.kind = t.kind;
          if (t._meta?.coddy?.agentTool === true) patch.agentTool = true;
          toolQueue.push(patch);
          scheduleToolFlush();
        } catch {
          // ignore
        }
        continue;
      }

      if (ev.event === "tool_call_update") {
        try {
          const u = JSON.parse(ev.data) as ToolCallStatusUpdate;
          const status = (u.status as any) || "in_progress";
          const text0 = u.content?.[0]?.content?.text || "";
          const now = eventNow();
          if (status === "in_progress" && text0) {
            toolQueue.push({
              toolCallId: u.toolCallId,
              status,
              argsText: text0,
              startedAtMs: now,
            });
            scheduleToolFlush();
          } else if (
            (status === "completed" ||
              status === "failed" ||
              status === "cancelled") &&
            text0
          ) {
            const trunc = toolSseShowsTruncatedPreview(u);
            const todoPlan = todoPlanFromToolStatus(u);
            const images = imagesFromToolStatus(u);
            const artifacts = artifactsFromToolStatus(u);
            toolQueue.push({
              toolCallId: u.toolCallId,
              status,
              resultText: text0,
              finishedAtMs: now,
              ...(trunc ? { resultWasTruncated: true as const } : {}),
              ...(todoPlan !== undefined ? { todoPlan } : {}),
              ...(images !== undefined ? { images } : {}),
              ...(artifacts !== undefined ? { artifacts } : {}),
              ...structuredResultFromToolStatus(u),
            });
            scheduleToolFlush();
          } else {
            if (
              status === "completed" ||
              status === "failed" ||
              status === "cancelled"
            ) {
              const images = imagesFromToolStatus(u);
              const artifacts = artifactsFromToolStatus(u);
              toolQueue.push({
                toolCallId: u.toolCallId,
                status,
                finishedAtMs: now,
                ...(images !== undefined ? { images } : {}),
                ...(artifacts !== undefined ? { artifacts } : {}),
                ...structuredResultFromToolStatus(u),
              });
            } else if (status === "pending") {
              // A pending update is a progress ping (streamed file
              // arguments carry _meta.coddy.toolInputProgress), not a
              // state change: throttled to 5Hz, it must not reset the
              // row's startedAtMs on every frame.
              toolQueue.push({
                toolCallId: u.toolCallId,
                status,
                ...(typeof u._meta?.coddy?.toolInputProgress?.input_preview ===
                "string"
                  ? {
                      inputPreview:
                        u._meta.coddy.toolInputProgress.input_preview,
                    }
                  : {}),
              });
            } else {
              toolQueue.push({
                toolCallId: u.toolCallId,
                status,
                startedAtMs: now,
              });
            }
            scheduleToolFlush();
          }
        } catch {
          // ignore
        }
        continue;
      }
    }
    syncCursor();
    if (streamHalted) {
      break;
    }
    if (sawDone) {
      break;
    }
  }
  frameAt = null;
  if (sawDone) {
    try {
      await reader.cancel();
    } catch {
      // ignore
    }
  }

  if (carry.buf.trim()) {
    const tailEvents = parseSSEBlocks("\n\n", carry);
    for (const raw of tailEvents) {
      const ev = dispatch(raw);
      if (ev.data === "[DONE]") continue;
      if (ev.event === "desync") {
        desynced = true;
        continue;
      }
      if (ev.event === "error") {
        let parsed: unknown;
        try {
          parsed = JSON.parse(ev.data);
        } catch {
          continue;
        }
        streamErrorMessage =
          namedErrorEventMessage(parsed) ?? t("messages.streamEnded");
        streamErrorCode = openAIStreamErrorCode(parsed);
        break;
      }
      if (!ev.event) {
        let delta: unknown;
        try {
          delta = JSON.parse(ev.data);
        } catch {
          continue;
        }
        const sseErr = openAIStreamErrorMessage(delta);
        if (sseErr) {
          streamErrorMessage = sseErr;
          streamErrorCode = openAIStreamErrorCode(delta);
          break;
        }
        const d = delta as {
          choices?: Array<{
            delta?: { content?: unknown; reasoning_content?: unknown };
          }>;
        };
        try {
          applyChoiceDelta(d.choices?.[0]?.delta);
        } catch {
          // ignore
        }
        continue;
      }
      if (ev.event === "message_patch") {
        applyMessagePatchFrame(ev.data);
        continue;
      }

      if (ev.event === "assistant_images") {
        applyAssistantImages(ev.data);
        continue;
      }

      if (ev.event === "plan") {
        deliverTodoPlan(ev.data);
        continue;
      }
      // A turn nobody typed opens with the wake: an item that shows
      // nothing but opens the turn where the user's message would stand,
      // before anything the turn says.
      if (ev.event === "background_wake") {
        const wake = backgroundWakeItem(ev.data, newId("wake"));
        if (wake) {
          applyStreamItems((prev) => [...prev, wake]);
          assistantSegmentDirty = true;
        }
        continue;
      }

      // A turn the session supervisor started for the goal opens with its
      // row: where the turn begins, before anything the turn says, and in
      // place of the `/goal` prompt this tab sent for a kickoff or a resume.
      if (ev.event === "goal_turn") {
        const goalRow = goalTurnItem(ev.data, newId("goal"));
        if (goalRow) {
          flushToolQueue();
          finishThinking();
          applyStreamItems((prev) => applyGoalTurnToItems(prev, goalRow));
          assistantSegmentDirty = true;
        }
        continue;
      }

      // A queued follow-up the agent has just read enters the conversation
      // here, where it was read - not at the end, where a transcript reload
      // would otherwise be the first place it appears.
      if (ev.event === "user_message") {
        const item = queuedUserMessageItem(
          ev.data,
          newId("u"),
          new Date().toISOString(),
          sessionId,
        );
        if (item) {
          applyStreamItems((prev) => [...prev, item]);
          assistantSegmentDirty = true;
        }
        continue;
      }

      if (ev.event === "session_settings") {
        const parsed = sessionSettingsEventOf(ev.data);
        if (parsed) {
          onSessionSettings?.(parsed);
        }
        continue;
      }

      if (ev.event === "session_goal") {
        const parsed = sessionGoalEventOf(ev.data);
        if (parsed) {
          onSessionGoal?.(parsed);
        }
        continue;
      }

      if (ev.event === "message_queue") {
        try {
          const raw = JSON.parse(ev.data) as {
            messages?: unknown;
            version?: unknown;
          };
          const rows = Array.isArray(raw.messages) ? raw.messages : [];
          onMessageQueue?.({
            messages: rows
              .map((r) => r as QueuedMessageEvt)
              .filter(
                (r) =>
                  r && typeof r.id === "string" && typeof r.text === "string",
              ),
            version: typeof raw.version === "number" ? raw.version : 0,
          });
        } catch {
          // ignore
        }
        continue;
      }

      if (ev.event === "permission") {
        try {
          // The gate row is applied straight away, outside the rAF-batched
          // tool queue, so the row that raised it has to land first or the
          // card renders above its own tool call.
          flushToolQueue();
          const raw = JSON.parse(ev.data) as Record<string, unknown>;
          onPermission?.(raw);
        } catch {
          // ignore
        }
        continue;
      }
      if (ev.event === "question") {
        try {
          // Same ordering rule as the permission gate above.
          flushToolQueue();
          const raw = JSON.parse(ev.data) as Record<string, unknown>;
          onQuestion?.(raw);
        } catch {
          // ignore
        }
        continue;
      }
      if (ev.event === "tool_call") {
        try {
          finishThinking();
          const t = JSON.parse(ev.data) as ToolCallUpdate;
          const now = eventNow();
          const patch: Partial<
            Extract<TranscriptItem, { type: "tool_call" }>
          > & { toolCallId: string } = {
            toolCallId: t.toolCallId,
            status: (t.status as any) || "pending",
            startedAtMs: now,
          };
          if (t.title !== undefined) patch.title = t.title;
          if (t.kind !== undefined) patch.kind = t.kind;
          if (t._meta?.coddy?.agentTool === true) patch.agentTool = true;
          toolQueue.push(patch);
          scheduleToolFlush();
        } catch {
          // ignore
        }
        continue;
      }
      if (ev.event === "tool_call_update") {
        try {
          const u = JSON.parse(ev.data) as ToolCallStatusUpdate;
          const status = (u.status as any) || "in_progress";
          const text0 = u.content?.[0]?.content?.text || "";
          const now = eventNow();
          if (status === "in_progress" && text0) {
            toolQueue.push({
              toolCallId: u.toolCallId,
              status,
              argsText: text0,
              startedAtMs: now,
            });
            scheduleToolFlush();
          } else if (
            (status === "completed" ||
              status === "failed" ||
              status === "cancelled") &&
            text0
          ) {
            const trunc = toolSseShowsTruncatedPreview(u);
            const todoPlan = todoPlanFromToolStatus(u);
            const images = imagesFromToolStatus(u);
            const artifacts = artifactsFromToolStatus(u);
            toolQueue.push({
              toolCallId: u.toolCallId,
              status,
              resultText: text0,
              finishedAtMs: now,
              ...(trunc ? { resultWasTruncated: true as const } : {}),
              ...(todoPlan !== undefined ? { todoPlan } : {}),
              ...(images !== undefined ? { images } : {}),
              ...(artifacts !== undefined ? { artifacts } : {}),
              ...structuredResultFromToolStatus(u),
            });
            scheduleToolFlush();
          } else {
            if (
              status === "completed" ||
              status === "failed" ||
              status === "cancelled"
            ) {
              const images = imagesFromToolStatus(u);
              const artifacts = artifactsFromToolStatus(u);
              toolQueue.push({
                toolCallId: u.toolCallId,
                status,
                finishedAtMs: now,
                ...(images !== undefined ? { images } : {}),
                ...(artifacts !== undefined ? { artifacts } : {}),
                ...structuredResultFromToolStatus(u),
              });
            } else if (status === "pending") {
              // A pending update replayed from the tail is a progress ping,
              // not a new start: keep the start time of the existing row.
              toolQueue.push({
                toolCallId: u.toolCallId,
                status,
                ...(typeof u._meta?.coddy?.toolInputProgress?.input_preview ===
                "string"
                  ? {
                      inputPreview:
                        u._meta.coddy.toolInputProgress.input_preview,
                    }
                  : {}),
              });
            } else {
              toolQueue.push({
                toolCallId: u.toolCallId,
                status,
                startedAtMs: now,
              });
            }
            scheduleToolFlush();
          }
        } catch {
          // ignore
        }
        continue;
      }
    }
  }

  frameAt = null;
  return {
    streamErrorMessage,
    streamErrorCode,
    lastEventId,
    desynced,
    flushToolQueue,
    finishThinking,
    ensureAssistant,
    get lastAssistantId() {
      return currentAssistantId;
    },
    get assistantIds() {
      return [...assistantIds];
    },
  };
}
