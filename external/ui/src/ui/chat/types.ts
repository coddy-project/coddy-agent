import type {
  CoddyPermissionPayload,
  PermissionResolvedState,
} from "./permissionTypes";
import type {
  CoddyQuestionPayload,
  QuestionResolvedState,
} from "./questionTypes";
import type { TodoPlanEntry } from "./todoToolPreview";
import type { BackgroundWakeTask } from "./backgroundWake";
import type { GoalTurn } from "./goal";
import type { ToolArtifact } from "./toolArtifacts";
import type { GenerationSummary } from "./generationSpeed";

export type TokenUsage = {
  usageKnown?: boolean;
  sessionUsageKnown?: boolean;
  inputTokens: number;
  outputTokens: number;
  totalTokens: number;
  /** The part of the input the provider served from its prompt cache. */
  cachedInputTokens?: number;
  /** The part of the call's output it spent reasoning, when the provider breaks it out. */
  reasoningTokens?: number;
  /** Cumulative session counters at this call, when supplied by the server. */
  sessionTotals?: {
    inputTokens: number;
    outputTokens: number;
    totalTokens: number;
    cachedInputTokens?: number;
  };
};

/**
 * A file the transcript names: an attachment sent with a prompt, or a picture
 * a tool call showed the model (`read` on an image file).
 */
export type TranscriptFile = {
  name: string;
  mimeType: string;
  sizeBytes?: number;
  /** Blob URL while optimistic; session asset URL after backend persistence. */
  previewUrl?: string;
  /**
   * The full-size asset the preview card opens enlarged. Server-only:
   * absent while the row is optimistic, on a message sent before the
   * route existed, and once the asset has left the session bundle.
   */
  url?: string;
};

export type TranscriptItem =
  | {
      id: string;
      type: "permission_prompt";
      payload: CoddyPermissionPayload;
      resolved?: PermissionResolvedState;
    }
  | {
      id: string;
      type: "question_prompt";
      payload: CoddyQuestionPayload;
      resolved?: QuestionResolvedState;
    }
  | {
      id: string;
      type: "plan_document";
      slug: string;
      name: string;
      overview: string;
      content: string;
      /** Markdown body only (no YAML frontmatter). */
      body?: string;
      /** Absolute path to plans/<slug>.plan.md in the session bundle. */
      path?: string;
      expanded: boolean;
      /** User discarded the plan in UI; card stays visible but inactive. */
      discarded?: boolean;
      updatedAtUtc?: string;
    }
  | {
      id: string;
      type: "user_message";
      content: string;
      /** RFC3339 UTC from server created_at or client clock when sending. */
      createdAtUtc?: string;
      /** Inline file attachments sent with this message. */
      files?: TranscriptFile[];
      /** Client-only placeholder shown until the server transcript confirms the send. */
      optimistic?: true;
    }
  | {
      /**
       * The first message of a turn nobody typed: background tasks the model
       * started with notify_on_finish ended and the server woke the agent. It
       * opens a turn like a user message and renders nothing - the turn reads
       * as the agent carrying on - built from the `background_wake` frame live
       * and from the message's `background_wake` field after a reload.
       */
      id: string;
      type: "background_wake";
      tasks: BackgroundWakeTask[];
      createdAtUtc?: string;
    }
  | {
      /**
       * The first message of a turn the session supervisor started for the
       * goal (chat/goal.ts): a kickoff, a continuation, a recovery, a resume
       * or the wrap-up. It opens a turn like a user message and renders as a
       * compact goal row, never as a user bubble - nobody typed the
       * instruction the model reads. Built from the `goal_turn` frame live and
       * from the message's `goal_turn` field after a reload.
       */
      id: string;
      type: "goal_turn";
      turn: GoalTurn;
      createdAtUtc?: string;
    }
  | {
      /**
       * A live stream frame the host has no row of its own for, kept for a
       * registered extension message renderer. Never persisted: a later
       * history read replaces it with the server's own rows.
       */
      id: string;
      type: "ext_frame";
      /** SSE event name of the frame. */
      event: string;
      /** The frame payload after the incoming processors. */
      data: string;
    }
  | {
      id: string;
      type: "thinking";
      status: "in_progress" | "completed";
      /** Empty for reasoning the provider kept to itself and only counted. */
      content: string;
      durationMs?: number;
      startedAtMs?: number;
      /** What the reasoning of this step cost, as the provider reported it. */
      reasoningTokens?: number;
    }
  | {
      /** A compaction summary row (server compaction_summary=true) rendered as a
          foldout showing what is now in the context. */
      id: string;
      type: "compaction";
      summary: string;
      createdAtUtc?: string;
    }
  | {
      id: string;
      type: "assistant_message";
      content: string;
      /** Persisted message identity used to match image events on replay. */
      messageId?: string;
      files?: TranscriptFile[];
      streaming?: boolean;
      /** RFC3339 UTC when the assistant reply was finalized (persisted). */
      createdAtUtc?: string;
    }
  | {
      id: string;
      type: "tool_call";
      toolCallId: string;
      title?: string;
      kind?: string;
      status: "pending" | "in_progress" | "completed" | "failed" | "cancelled";
      argsText?: string;
      /** Display-only input while the call is pending. */
      inputPreview?: string;
      /** Truncated preview from SSE or list endpoint (never replace with full body). */
      resultText?: string;
      /** Full saved tool output after the first More… click (GET …/tool-calls/{id}). */
      fullResultText?: string;
      /** True when SSE or list preview omitted lines (_meta or resultPreviewTruncated). */
      resultWasTruncated?: boolean;
      /** Final todo state saved with this call, so historical cards stay stable. */
      todoPlan?: TodoPlanEntry[];
      /** Structured UI-only result contributed by an extension backend. */
      display?: unknown;
      data?: unknown;
      /** Pictures the call returned (`read` on an image file, an MCP tool), from
       *  `_meta.coddy.images` live and the tool row's `files` after a reload. */
      images?: TranscriptFile[];
      /** Downloadable files a completed share_file call deliberately shared. */
      artifacts?: ToolArtifact[];
      /** A call the agent behind an acp model ran on its own side
       *  (`_meta.coddy.agentTool` live, `agent_tools` after a reload): its
       *  title names what it works on already. */
      agentTool?: boolean;
      startedAtMs?: number;
      finishedAtMs?: number;
      durationMs?: number;
    }
  | {
      id: string;
      type: "system_notice";
      generation?: GenerationSummary;
      /** error rows carry the retry control; notice rows are informational. */
      level: "error" | "notice";
      message: string;
      createdAtUtc?: string;
    };
