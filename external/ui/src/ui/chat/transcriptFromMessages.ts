import { parseBackgroundWakeTasks } from "./backgroundWake";
import { parseGoalTurn } from "./goal";
import { pickRicherQuestionToolArgs } from "./questionPromptSessionStore";
import { sessionMessageFiles } from "./sessionMessageFiles";
import { normalizeTodoPlanSnapshot } from "./todoToolPreview";
import { pickRicherToolArgs } from "./toolCallArgs";
import { parseToolArtifacts } from "./toolArtifacts";
import {
  partialTurnAssistantItemId,
  partialTurnThinkingItemId,
  stableAssistantItemId,
  stableCompactionItemId,
  stableGoalTurnItemId,
  stableInterruptedTurnItemId,
  stablePlanDocumentItemId,
  stableThinkingItemId,
  stableToolCallItemId,
  stableUserItemId,
  stableWakeItemId,
} from "./transcriptItemIds";
import type { TranscriptWindow } from "./transcriptWindow";
import type { TranscriptItem } from "./types";
import { uiLogNoticeFeed, type RawUiLogRow } from "./uiLogNotices";

/** One row of GET /coddy/sessions/{id}/messages, as the server sends it. */
export type RawSessionMessage = any;

/** One row of GET /coddy/sessions/{id}/tool-calls. */
export type ToolCallListRow = {
  toolCallId: string;
  name?: string;
  kind?: string;
  status?: string;
  startedAt?: string;
  finishedAt?: string;
  argsPreview?: string;
  resultPreview?: string;
  resultPreviewTruncated?: boolean;
  planSnapshot?: unknown;
  artifacts?: unknown;
  display?: unknown;
  data?: unknown;
};

type ToolCallItem = Extract<TranscriptItem, { type: "tool_call" }>;

/** The reasoning tokens a stored assistant step reports, when there are any. */
function readReasoningTokens(m: RawSessionMessage): number | undefined {
  const raw = (m as { reasoning_tokens?: unknown }).reasoning_tokens;
  const n = typeof raw === "number" ? raw : Number(raw);
  return Number.isFinite(n) && n > 0 ? Math.floor(n) : undefined;
}

export function readMessageCreatedAtUTC(
  m: Record<string, unknown>,
): string | undefined {
  const raw = m.created_at ?? m.createdAt;
  if (typeof raw !== "string") {
    return undefined;
  }
  const s = raw.trim();
  return s === "" ? undefined : s;
}

export function reasoningDurationCacheKey(text: string): string {
  return text.trim().replace(/\s+/g, " ");
}

function parseRFC3339ms(s: string | undefined): number | null {
  const t = (s || "").trim();
  if (!t) return null;
  const ms = Date.parse(t);
  return Number.isFinite(ms) ? ms : null;
}

const COMPACTION_PREAMBLE = "Summary of the compacted part:";

function stripCompactionPreamble(s: string): string {
  const i = s.indexOf(COMPACTION_PREAMBLE);
  return i >= 0
    ? s.slice(i + COMPACTION_PREAMBLE.length).trimStart()
    : s.trim();
}

/**
 * Maps one page of a session's history - the whole history, the newest page
 * or an older one - into transcript rows.
 *
 * The page's window says where it sits: the turn counter starts at
 * `turnsBefore`, so the ids of prompts (`u_<turn>`) and the rows of a turn
 * are what a full read gives them, and the notice feed counts user rows from
 * `userRowsBefore`. A page that opens in the middle of a turn does not know
 * how many answers and reasoning blocks that turn had before it, so the rows
 * of that partial turn are named after their message instead
 * (`as_<turn>_m<index>`): they cannot collide with the `as_<turn>_<k>` the
 * older page gives the beginning of the same turn. Rows whose content does not
 * identify them (a compaction summary, a plan snapshot) are named after their
 * message too, so a reload keeps their React key.
 *
 * `toolIndex` maps every tool call id to its row, for `applyToolCallRows`.
 */
export function transcriptItemsFromMessages(p: {
  messages: readonly RawSessionMessage[];
  window: TranscriptWindow;
  uiLog: RawUiLogRow[] | undefined;
  newId: (prefix: string) => string;
  /** Reasoning durations seen live, keyed by `reasoningDurationCacheKey`. */
  reasoningDurations: Map<string, number>;
}): { items: TranscriptItem[]; toolIndex: Map<string, number> } {
  const next: TranscriptItem[] = [];
  // Notices are stamped with the server's count of user-role messages, so
  // every user-role row below - a compaction summary and a wake too - asks
  // the feed for the notices that end the turn before it.
  const notices = uiLogNoticeFeed(p.uiLog, p.newId, p.window.userRowsBefore);
  const toolIdx = new Map<string, number>();
  let userTurnIdx = p.window.turnsBefore;
  let thinkingInTurn = 0;
  let assistantInTurn = 0;
  // Until the page reaches a prompt, its rows continue a turn that started
  // on an older page.
  let partialTurn = p.window.offset > 0;
  const thinkingId = (abs: number) =>
    partialTurn
      ? partialTurnThinkingItemId(userTurnIdx, abs)
      : stableThinkingItemId(userTurnIdx, thinkingInTurn++);
  const assistantId = (abs: number) =>
    partialTurn
      ? partialTurnAssistantItemId(userTurnIdx, abs)
      : stableAssistantItemId(userTurnIdx, assistantInTurn++);
  // The row of the last message when that message stops partway (`truncated`
  // on the server's row: the model's output limit cut it off)
  // and nothing was drawn after it; the assistant message right behind it goes
  // on from its last character, which is how the stream drew it, into the same
  // bubble. -1 when there is none.
  let continuableRow = -1;
  p.messages.forEach((m: RawSessionMessage, i: number) => {
    const abs = p.window.offset + i;
    const role = (m?.role || "").trim();
    const joinAt = continuableRow;
    continuableRow = -1;
    if (
      role === "user" &&
      (m as Record<string, unknown>).interrupted_turn === true
    ) {
      next.push(...notices.beforeUserRow());
      userTurnIdx++;
      const cat = readMessageCreatedAtUTC(m as Record<string, unknown>);
      next.push({
        id: stableInterruptedTurnItemId(abs),
        type: "system_notice",
        level: "notice",
        message: m.content || "",
        ...(cat ? { createdAtUtc: cat } : {}),
      });
      return;
    }
    if (role === "user") {
      next.push(...notices.beforeUserRow());
      // A compaction summary row is a user-role message flagged by the server;
      // render it as its own "context compacted" foldout, not a user bubble,
      // and do not count it as a real user turn.
      if ((m as Record<string, unknown>).compaction_summary === true) {
        const ccat = readMessageCreatedAtUTC(m as Record<string, unknown>);
        next.push({
          id: stableCompactionItemId(abs),
          type: "compaction",
          summary: stripCompactionPreamble(m.content || ""),
          ...(ccat ? { createdAtUtc: ccat } : {}),
        });
        return;
      }
      userTurnIdx++;
      thinkingInTurn = 0;
      assistantInTurn = 0;
      partialTurn = false;
      const cat = readMessageCreatedAtUTC(m as Record<string, unknown>);
      // Nobody typed the first message of a turn a finished background
      // task started, and nothing shows in its place: the turn reads as the
      // agent carrying on. It still opens a turn, so the ids of the turn
      // line up with the server's count of user messages for a rewind.
      const wakeTasks = parseBackgroundWakeTasks(
        (m as Record<string, unknown>).background_wake,
      );
      if (wakeTasks.length > 0) {
        next.push({
          id: stableWakeItemId(userTurnIdx),
          type: "background_wake",
          tasks: wakeTasks,
          ...(cat ? { createdAtUtc: cat } : {}),
        });
        return;
      }
      // Nobody typed the first message of a turn the session supervisor
      // started for the goal either: its content is the instruction the model
      // read, and a goal row stands in its place. It opens a turn of its own,
      // as the server counts it.
      const goalTurn = parseGoalTurn((m as Record<string, unknown>).goal_turn);
      if (goalTurn) {
        next.push({
          id: stableGoalTurnItemId(userTurnIdx),
          type: "goal_turn",
          turn: goalTurn,
          ...(cat ? { createdAtUtc: cat } : {}),
        });
        return;
      }
      const rawContent = m.content || "";
      const parsedAssets = sessionMessageFiles(
        (m as Record<string, unknown>).files,
        rawContent,
      );
      next.push({
        id: stableUserItemId(userTurnIdx),
        type: "user_message",
        content: rawContent,
        ...(cat ? { createdAtUtc: cat } : {}),
        ...(parsedAssets.length > 0 ? { files: parsedAssets } : {}),
      });
      return;
    }
    if (role === "assistant") {
      // A notice the turn went on after belongs before the first message
      // stored later than it.
      next.push(
        ...notices.beforeMessageAt(
          readMessageCreatedAtUTC(m as Record<string, unknown>),
        ),
      );
      // It joins the bubble only when nothing was drawn since (a notice the turn
      // went on after is drawn between them, and says why they are two) and it
      // starts with no thinking of its own, which the stream draws as a row of
      // its own and a new bubble after it.
      const pdRaw = (m as Record<string, unknown>).plan_document;
      const reasoningTokens = readReasoningTokens(m);
      const joinsRow =
        joinAt >= 0 &&
        joinAt === next.length - 1 &&
        next[joinAt]?.type === "assistant_message" &&
        !pdRaw &&
        !(m.reasoning || "").trim() &&
        reasoningTokens === undefined;
      if (pdRaw && typeof pdRaw === "object" && !Array.isArray(pdRaw)) {
        const pd = pdRaw as Record<string, unknown>;
        const slug = String(pd.slug ?? "").trim();
        if (slug) {
          next.push({
            id: stablePlanDocumentItemId(abs),
            type: "plan_document",
            slug,
            name: String(pd.name ?? ""),
            overview: String(pd.overview ?? ""),
            content: String(pd.content ?? ""),
            body: String(pd.body ?? ""),
            expanded: false,
            ...(pd.path ? { path: String(pd.path) } : {}),
            ...(pd.discarded === true ? { discarded: true } : {}),
            ...(pd.updatedAt ? { updatedAtUtc: String(pd.updatedAt) } : {}),
          });
        }
      }
      const reasoning = (m.reasoning || "").trim();
      if (!reasoning && reasoningTokens !== undefined) {
        // Reasoning the provider kept to itself and only counted: a row with
        // its cost and no text, where the text would stand.
        next.push({
          id: thinkingId(abs),
          type: "thinking",
          status: "completed",
          content: "",
          reasoningTokens,
        });
      }
      if (reasoning) {
        const dk = reasoningDurationCacheKey(reasoning);
        const cachedMs = dk ? p.reasoningDurations.get(dk) : undefined;
        const durRaw = (m as { reasoning_duration_ms?: unknown })
          .reasoning_duration_ms;
        let fromApi: number | undefined;
        if (
          typeof durRaw === "number" &&
          Number.isFinite(durRaw) &&
          durRaw >= 0
        ) {
          fromApi = Math.round(durRaw);
        } else if (typeof durRaw === "string" && durRaw.trim() !== "") {
          const n = Number(durRaw);
          if (Number.isFinite(n) && n >= 0) {
            fromApi = Math.round(n);
          }
        }
        const durationMs = fromApi !== undefined ? fromApi : cachedMs;
        if (fromApi !== undefined && dk.length > 0) {
          p.reasoningDurations.set(dk, fromApi);
        }
        next.push({
          id: thinkingId(abs),
          type: "thinking",
          status: "completed",
          content: reasoning,
          ...(durationMs !== undefined ? { durationMs } : {}),
          ...(reasoningTokens !== undefined ? { reasoningTokens } : {}),
        });
      }
      const content = m.content || "";
      const acat = readMessageCreatedAtUTC(m as Record<string, unknown>);
      let textRow = -1;
      // One run of the answer, in the place the stream drew it: the first one
      // may go on in the bubble of a step the output limit cut off, every
      // later one opens a bubble of its own under the call before it.
      let joinedRun = false;
      const pushText = (text: string) => {
        if (text.trim() === "") return;
        if (!joinedRun && joinsRow) {
          joinedRun = true;
          const row = next[joinAt] as Extract<
            TranscriptItem,
            { type: "assistant_message" }
          >;
          next[joinAt] = { ...row, content: row.content + text };
          textRow = joinAt;
          return;
        }
        next.push({
          id: assistantId(abs),
          type: "assistant_message",
          content: text,
          ...(acat ? { createdAtUtc: acat } : {}),
        });
        textRow = next.length - 1;
      };
      // The tools the agent behind an acp model ran while it wrote this
      // answer. It writes a line, runs a tool, writes the next line, and all
      // of it is one assistant message, so the answer is split at the offsets
      // the calls recorded (llm.AgentToolCall.TextOffset) and each call goes
      // between the lines it stood between - where the stream drew it. A
      // message stored before those offsets were kept has them all at zero
      // and keeps the old order: every call, then the whole answer.
      // The offsets count characters, as the server counts them, so the
      // cursor walks code points rather than UTF-16 units: one astral
      // character in the answer would otherwise move every later cut. They
      // only grow, so the walk crosses the answer once for the whole message.
      let cut = 0;
      let cutChars = 0;
      const advanceTo = (chars: number) => {
        while (cutChars < chars && cut < content.length) {
          const cp = content.codePointAt(cut);
          cut += cp !== undefined && cp > 0xffff ? 2 : 1;
          cutChars += 1;
        }
      };
      for (const { item, textOffset } of agentToolItems(m)) {
        const from = cut;
        advanceTo(textOffset);
        pushText(content.slice(from, cut));
        if (toolIdx.has(item.toolCallId)) continue;
        toolIdx.set(item.toolCallId, next.length);
        next.push(item);
      }
      pushText(content.slice(cut));
      const images = sessionMessageFiles(m.images ?? m.files, "").filter(
        (file) =>
          file.mimeType.toLowerCase().startsWith("image/") &&
          (file.url || file.previewUrl),
      );
      if (images.length > 0) {
        if (textRow >= 0 && textRow === next.length - 1) {
          const row = next[textRow] as Extract<
            TranscriptItem,
            { type: "assistant_message" }
          >;
          next[textRow] = {
            ...row,
            messageId: `msg_${abs}`,
            files: [...(row.files || []), ...images],
          };
        } else {
          next.push({
            id: assistantId(abs),
            type: "assistant_message",
            content: "",
            files: images,
            messageId: `msg_${abs}`,
            ...(acat ? { createdAtUtc: acat } : {}),
          });
          textRow = next.length - 1;
        }
      }
      const tcs = Array.isArray(m.tool_calls) ? m.tool_calls : [];
      for (const tc of tcs) {
        const id = tc?.id || "";
        const fn = tc?.function || {};
        const name = (fn?.name || "").trim();
        const args = fn?.arguments || "";
        if (!id) continue;
        if (toolIdx.has(id)) continue;
        const it: ToolCallItem = {
          id: stableToolCallItemId(id),
          type: "tool_call",
          toolCallId: id,
          status: "pending",
        };
        if (name) it.title = name;
        if (args) it.argsText = args;
        toolIdx.set(id, next.length);
        next.push(it);
      }
      if (m.truncated === true && textRow >= 0 && textRow === next.length - 1) {
        continuableRow = textRow;
      } else if (!content.trim() && images.length === 0 && tcs.length === 0) {
        // A step that came back with no text and no tool call is not in the
        // way, as on the server (session.FollowsTruncated): the answer after
        // it still goes on from the cut text. Thinking it drew stands between
        // them and keeps them apart, as the stream did.
        continuableRow = joinAt;
      }
      return;
    }
    if (role === "tool") {
      const id = (m.tool_call_id || "").trim();
      if (!id) return;
      // The pictures the call showed the model stay on its result; a tool
      // row's text is never read for attachment notes.
      const images = sessionMessageFiles(m.files, "");
      const artifacts = parseToolArtifacts(m.artifacts);
      const status = m.tool_cancelled === true ? "cancelled" : "completed";
      const idx = toolIdx.get(id);
      if (idx === undefined) {
        const it: ToolCallItem = {
          id: stableToolCallItemId(id),
          type: "tool_call",
          toolCallId: id,
          status,
          resultText: m.content || "",
          ...(images.length > 0 ? { images } : {}),
          ...(artifacts.length > 0 ? { artifacts } : {}),
        };
        toolIdx.set(id, next.length);
        next.push(it);
      } else {
        const cur = next[idx] as ToolCallItem;
        next[idx] = {
          ...cur,
          status,
          resultText: m.content || "",
          ...(images.length > 0 ? { images } : {}),
          ...(artifacts.length > 0 ? { artifacts } : {}),
        };
      }
      // Only a delivered update gets a bubble. A blocked or cancelled
      // question still has arguments in the tool row.
      if (typeof m.agent_update === "string" && m.agent_update.trim()) {
        next.push({
          id: assistantId(abs),
          type: "assistant_message",
          content: m.agent_update,
        });
      }
    }
  });
  // Notices of the last turn, and any the history no longer reaches.
  next.push(...notices.end());
  return { items: next, toolIndex: toolIdx };
}

/**
 * Enriches the tool rows of a mapped page with the persisted previews of
 * GET /coddy/sessions/{id}/tool-calls: the name and kind the server recorded,
 * the status, bounded argument and result previews, the todo plan a mutation
 * produced and the duration. `items` is updated in place.
 */
export function applyToolCallRows(
  items: TranscriptItem[],
  toolIndex: Map<string, number>,
  rows: readonly ToolCallListRow[],
): void {
  for (const row of rows) {
    const id = (row.toolCallId || "").trim();
    if (!id) continue;
    const idx = toolIndex.get(id);
    if (idx === undefined) continue;
    const cur = items[idx] as ToolCallItem;
    const title = (row.name || cur.title || "").trim() || undefined;
    const kind = (row.kind || cur.kind || "").trim() || undefined;
    const status = (row.status as ToolCallItem["status"]) || cur.status;
    const merged: ToolCallItem = {
      ...cur,
      status,
    };
    if (title) merged.title = title;
    if (kind) merged.kind = kind;
    if (row.argsPreview) {
      const titleLower = (title || "").trim().toLowerCase();
      const pickedArgs =
        titleLower === "question"
          ? pickRicherQuestionToolArgs(cur.argsText, row.argsPreview)
          : pickRicherToolArgs(cur.argsText, row.argsPreview);
      if (pickedArgs) merged.argsText = pickedArgs;
    }
    if (row.resultPreview) merged.resultText = row.resultPreview;
    if (row.resultPreviewTruncated === true) merged.resultWasTruncated = true;
    const todoPlan = normalizeTodoPlanSnapshot(row.planSnapshot);
    if (todoPlan !== undefined) merged.todoPlan = todoPlan;
    const artifacts = parseToolArtifacts(row.artifacts);
    if (artifacts.length > 0) merged.artifacts = artifacts;
    if (row.display !== undefined) merged.display = row.display;
    if (row.data !== undefined) merged.data = row.data;
    const st = parseRFC3339ms(row.startedAt);
    const fin = parseRFC3339ms(row.finishedAt);
    if ((title || kind || "").toLowerCase() === "run_evals_tool") {
      if (st != null) merged.startedAtMs = st;
      if (fin != null) merged.finishedAtMs = fin;
    }
    if (st != null && fin != null && fin >= st) {
      merged.durationMs = fin - st;
    }
    items[idx] = merged;
  }
}

/** The kinds of an agent's tools (ACP) as Coddy's rows know them: the
 *  mapping of `session.AgentToolKind`, which the live rows are sent with. */
function agentToolKind(kind: unknown): string {
  switch (typeof kind === "string" ? kind.trim() : "") {
    case "read":
    case "search":
    case "fetch":
      return "read";
    case "edit":
    case "delete":
    case "move":
      return "write";
    case "execute":
      return "run_command";
    default:
      return "other";
  }
}

/** The tool rows of an assistant message's `agent_tools`: the calls the agent
 *  behind an acp model ran, with their input, the first lines of their output
 *  (the rest is GET …/tool-calls/{id}) and how much of the answer stood
 *  written when each was announced (`text_offset`), which is where the row
 *  belongs among the runs of that answer. */
export function agentToolItems(
  m: RawSessionMessage,
): Array<{ item: ToolCallItem; textOffset: number }> {
  const raw: unknown[] = Array.isArray(m?.agent_tools) ? m.agent_tools : [];
  const out: Array<{ item: ToolCallItem; textOffset: number }> = [];
  for (const t of raw) {
    if (!t || typeof t !== "object") continue;
    const rec = t as Record<string, unknown>;
    const id = typeof rec.id === "string" ? rec.id.trim() : "";
    if (!id) continue;
    const status =
      rec.status === "failed" || rec.status === "cancelled"
        ? rec.status
        : "completed";
    const it: ToolCallItem = {
      id: stableToolCallItemId(id),
      type: "tool_call",
      toolCallId: id,
      status,
      kind: agentToolKind(rec.kind),
      agentTool: true,
    };
    if (typeof rec.title === "string" && rec.title.trim())
      it.title = rec.title.trim();
    if (typeof rec.input === "string" && rec.input) it.argsText = rec.input;
    if (typeof rec.output === "string" && rec.output)
      it.resultText = rec.output;
    if (typeof rec.output_lines === "number" && rec.output_lines > 0)
      it.resultWasTruncated = true;
    const offset = rec.text_offset;
    out.push({
      item: it,
      textOffset:
        typeof offset === "number" && Number.isFinite(offset) && offset > 0
          ? Math.floor(offset)
          : 0,
    });
  }
  return out;
}
