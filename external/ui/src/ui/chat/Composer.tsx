import { type ServiceTierControl, serviceTierLabelKey } from "./serviceTier";
import { composerAutoFocusAllowed } from "./composerFocus";
import { choiceProps, useChoicePopup } from "./useChoicePopup";
import { ExtensionAnchor } from "../extensions/ExtensionAnchor";
import { useExtensions } from "../extensions/ExtensionsProvider";
import type {
  ComposerControlDescriptor,
  ComposerHostControlDescriptor,
} from "../extensions/composerControls";
import { composerBridge } from "../extensions/composerBridge";
import {
  Fragment,
  lazy,
  Suspense,
  useCallback,
  useEffect,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
  useSyncExternalStore,
} from "react";
import type { Dispatch, ReactNode, SetStateAction } from "react";
import { createPortal } from "react-dom";
import type { TokenUsage } from "./types";
import { WorkspaceBar } from "./WorkspaceBar";
import { useComposerFieldHeight } from "./useComposerFieldHeight";
import { useT } from "../i18n/I18nProvider";
import { ImageLightbox } from "../components/ImageLightbox";
import { markupSupported } from "../markup/markupSupport";
import { inMemoryCopy } from "./attachmentCopy";
import {
  childAttachmentIsPicture,
  childAttachmentIssue,
} from "./childAttachments";
import { MarkupEditIcon } from "../markup/markupIcons";

/**
 * The picture markup editor, loaded the first time a picture opens in it:
 * the canvas code stays out of app.js, which features/web_ui_diagrams.feature
 * holds to a budget. The chunk is fetched before the editor is shown
 * (openMarkup), so a chunk the server no longer has - a tab left open across
 * an update - falls back to attaching the picture instead of failing a
 * render.
 */
const loadImageMarkup = () => import("../markup/ImageMarkupDialog");
const ImageMarkupDialog = lazy(() =>
  loadImageMarkup().then((m) => ({ default: m.ImageMarkupDialog })),
);
import { PaperclipIcon } from "../components/PaperclipIcon";
import { useEscapeCloses } from "../components/useEscapeCloses";
import type {
  WorkspaceBranchFetch,
  WorkspaceContext,
} from "./workspaceContext";
import {
  ContextBreakdownPopover,
  type ContextBreakdown,
} from "./ContextBreakdownPopover";
import { ContextUsageRing } from "./ContextUsageRing";
import type { ProviderUsage } from "./providerUsage";
import {
  draftExtendsFailedAtPrefix,
  atMenuDraftAtCaret,
} from "../skills/draftAt";
import {
  atRangeDraftAtCaret,
  highlightedRange,
  replaceAtRangeSuffix,
  type AtRangeDraft,
} from "../skills/draftAtRange";
import {
  draftExtendsFailedSlashPrefix,
  inMarkdownFenceBeforeCaret,
  slashMenuDraftAtCaret,
} from "../skills/draftSlash";
import { filterCommandRows } from "../skills/commandRows";
import {
  COMMAND_FLAGS,
  applyCommandArg,
  commandArgDraftAtCaret,
  commandReasoningChoices,
  type CommandArgDraft,
} from "../skills/draftCommandArg";
import type { ToolsetControl, TurnOverride } from "./sessionSettings";
import { GoalPopover, type GoalActions } from "./GoalPopover";
import {
  goalStatusKey,
  goalTone,
  isBareGoalCommand,
  goalDraftObjective,
  objectiveLength,
  GOAL_OBJECTIVE_MAX,
  type SessionGoal,
} from "./goal";
import { TargetIcon } from "../components/TargetIcon";
import {
  segmentComposerMirrorSpans,
  type MentionMark,
  type MentionMarks,
} from "../skills/composerMirrorSegments";
import {
  readWorkspaceAtRecents,
  recordWorkspaceAtRecent,
  WORKSPACE_AT_RECENTS_NO_SESSION_KEY,
} from "../skills/workspaceAtRecents";
import {
  applyMentionRow,
  mentionRowFromRecent,
  mergeMentionRows,
  recentKindOf,
  type MentionRow,
  type MentionSearchBody,
} from "../skills/mentionRows";
import {
  shellStackMaxWidthMediaQuery,
  subscribeShellStack,
  snapshotShellStack,
  serverSnapshotShellStack,
  subscribeTouchOnly,
  snapshotTouchOnly,
  serverSnapshotTouchOnly,
} from "../shellBreakpoint";
import { formatTurnTokens } from "./turnProgress";
import { composerEnterAction, insertNewline } from "./composerEnter";
import { contextUsagePercent, contextUsedTokens } from "./contextUsage";
import { useCurrentCanvas } from "../canvas/useCurrentCanvas";
import { parseDocsCommand } from "../docs/docsCommand";
import {
  filterLlmModels,
  groupLlmModelsByVendor,
  orderLlmModels,
  shouldGroupLlmModels,
  shouldShowLlmFilter,
} from "./llmModelMenu";
import { fileTypeIcon } from "../messages/fileTypeIcon";
import { applyWorkspaceQuery, workspaceScope } from "./workspaceScope";
import { useActiveCanvasComposerHost } from "./CanvasComposer";
import { CanvasTokenChip } from "../canvas/CanvasToken";
import {
  removeToken,
  splitCanvasSegments,
  tokenAtDeletion,
  type CanvasToken,
} from "../canvas/canvasTokens";
import { isUnclaimedEscape } from "../nav/railEscape";
import type { usePromptRecall } from "./usePromptRecall";

function fmtBytes(
  n: number,
  t: (key: string, params?: Record<string, string | number>) => string,
): string {
  if (n < 1024) return t("composer.bytesB", { n });
  if (n < 1024 * 1024) {
    return t("composer.bytesKB", { n: (n / 1024).toFixed(1) });
  }
  return t("composer.bytesMB", { n: (n / (1024 * 1024)).toFixed(1) });
}

function clamp01(x: number): number {
  if (!Number.isFinite(x)) return 0;
  if (x < 0) return 0;
  if (x > 1) return 1;
  return x;
}

function expandCodeFenceAtCaret(
  value: string,
  start: number,
  end: number,
): { text: string; caret: number } | null {
  if (start !== end) return null;
  const lineStart = value.lastIndexOf("\n", start - 1) + 1;
  const lineEndAt = value.indexOf("\n", start);
  const lineEnd = lineEndAt < 0 ? value.length : lineEndAt;
  const line = value.slice(lineStart, lineEnd);
  if (line.trim() !== "```") return null;
  const indent = line.match(/^[ \t]*/)?.[0] ?? "";
  return {
    text: `${value.slice(0, lineEnd)}\n\n${indent}\`\`\`${value.slice(lineEnd)}`,
    caret: lineEnd + 1,
  };
}

function fmtInt(n: number | undefined): string {
  if (typeof n !== "number" || !Number.isFinite(n)) return "0";
  return Math.max(0, Math.trunc(n)).toString();
}

/** Short label for **`models[].model`** ids (Coddy profile IDs use displayMode elsewhere). */
function displayLlmId(id: string, fallback: string = "Model"): string {
  const m = id || "";
  const i = m.lastIndexOf("/");
  if (i >= 0 && i < m.length - 1) {
    return m.slice(i + 1);
  }
  return m || fallback;
}

/** File extension for an image MIME type ("image/svg+xml" -> "svg"). */
function imageExtFromMime(mime: string): string {
  const wellKnown: Record<string, string> = {
    png: "png",
    jpeg: "jpg",
    gif: "gif",
    webp: "webp",
    "svg+xml": "svg",
    bmp: "bmp",
  };
  const sub = (mime.split("/")[1] || "").toLowerCase();
  return wellKnown[sub] || sub.replace(/[^a-z0-9]/g, "") || "png";
}

/** Image files carried by a clipboard **`DataTransfer`** (`kind === "file"` + `image/*` MIME). */
function clipboardImageFiles(data: DataTransfer | null | undefined): File[] {
  if (!data || !data.items) return [];
  const out: File[] = [];
  for (const item of Array.from(data.items)) {
    if (item.kind !== "file" || !item.type.startsWith("image/")) continue;
    const f = item.getAsFile();
    if (f) out.push(f);
  }
  return out;
}

function clipboardFiles(data: DataTransfer | null | undefined): File[] {
  const files = Array.from(data?.files ?? []);
  if (files.length) return files;
  return Array.from(data?.items ?? []).flatMap((item) => {
    const file = item.kind === "file" ? item.getAsFile() : null;
    return file ? [file] : [];
  });
}

/**
 * Browsers name every clipboard image "image.png"; give pasted files
 * deterministic per-composer names so chips and session history stay unambiguous.
 */
function renamePastedImages(
  files: File[],
  seqRef: { current: number },
): File[] {
  return files.map((f) => {
    seqRef.current += 1;
    const name = `pasted-${seqRef.current}.${imageExtFromMime(f.type)}`;
    return new File([f], name, {
      type: f.type || "image/png",
      lastModified: f.lastModified,
    });
  });
}

/** Local preview URL for an attached image; revoked when the file changes or the chip unmounts. */
function useImageObjectUrl(file: File, preview: boolean): string | null {
  const url = useMemo(() => {
    if (!preview || !file.type.startsWith("image/")) return null;
    if (
      typeof URL === "undefined" ||
      typeof URL.createObjectURL !== "function"
    ) {
      return null;
    }
    return URL.createObjectURL(file);
  }, [file, preview]);
  useEffect(() => {
    if (!url) return;
    return () => {
      if (
        typeof URL !== "undefined" &&
        typeof URL.revokeObjectURL === "function"
      ) {
        URL.revokeObjectURL(url);
      }
    };
  }, [url]);
  return url;
}

/**
 * Live attachment. An image is a preview card - the picture fills it and a
 * click opens the original enlarged, in the viewer the documentation reader
 * uses - with the remove control in its corner; anything else keeps the icon
 * chip with the file name.
 */
function AttachedFileChip({
  file,
  disabled,
  onRemove,
  onMarkup,
  preview = true,
}: {
  file: File;
  preview?: boolean;
  disabled: boolean;
  onRemove: () => void;
  /** Opens the picture in the markup editor; absent where it cannot draw. */
  onMarkup?: (() => void) | undefined;
}) {
  const { t } = useT();
  const { svg, label } = fileTypeIcon(file.type, file.name);
  const thumbUrl = useImageObjectUrl(file, preview);
  const [zoomed, setZoomed] = useState(false);
  const tip = t("composer.attachmentTooltip", {
    fileName: file.name,
    label,
    size: fmtBytes(file.size, t),
  });
  const remove = (
    <button
      type="button"
      className="composer-attachment-chip-remove"
      aria-label={t("composer.removeAttachment", { fileName: file.name })}
      onClick={onRemove}
    >
      ×
    </button>
  );
  if (thumbUrl) {
    return (
      <span
        className={[
          "composer-attachment-chip",
          "composer-attachment-chip--image",
          "composer-attachment-card",
          disabled ? "composer-attachment-chip--disabled" : "",
        ]
          .filter(Boolean)
          .join(" ")}
        title={tip}
        aria-disabled={disabled ? "true" : undefined}
        data-testid="composer-attachment-chip"
      >
        <button
          type="button"
          className="composer-attachment-card-open"
          aria-label={t("composer.openAttachmentImage", {
            fileName: file.name,
          })}
          data-testid="composer-attachment-open"
          onClick={() => setZoomed(true)}
        >
          <img
            className="composer-attachment-thumb"
            src={thumbUrl}
            alt=""
            data-testid="composer-attachment-thumb"
          />
        </button>
        {onMarkup ? (
          <button
            type="button"
            className="composer-attachment-card-markup"
            aria-label={t("composer.markupAttachment", { fileName: file.name })}
            title={t("composer.markupAttachment", { fileName: file.name })}
            data-testid="composer-attachment-markup"
            onClick={onMarkup}
          >
            <MarkupEditIcon />
          </button>
        ) : null}
        {remove}
        {zoomed ? (
          <ImageLightbox
            src={thumbUrl}
            alt={file.name}
            onClose={() => setZoomed(false)}
          />
        ) : null}
      </span>
    );
  }
  return (
    <span
      className={[
        "composer-attachment-chip",
        disabled ? "composer-attachment-chip--disabled" : "",
      ]
        .filter(Boolean)
        .join(" ")}
      title={tip}
      aria-disabled={disabled ? "true" : undefined}
      data-testid="composer-attachment-chip"
    >
      <span className="composer-attachment-chip-icon" aria-hidden="true">
        {svg}
      </span>
      <span className="composer-attachment-chip-name">{file.name}</span>
      {remove}
    </span>
  );
}

/** One follow-up waiting for the running turn to read it. */
export type QueueMode = "steer" | "after_turn";
/**
 * An image waiting with a queued message, described and never carried: the
 * list is published to every client on every change of the queue. The bytes
 * come back only to the client that takes the message back.
 */
export type QueuedImage = {
  name?: string;
  mimeType?: string;
  sizeBytes?: number;
};
export type QueuedMessage = {
  id: string;
  text: string;
  mode?: QueueMode;
  imageParts?: QueuedImage[];
};

/** The mode a queued message goes in when Tab sends it instead of Enter. */
export function oppositeQueueMode(mode: QueueMode): QueueMode {
  return mode === "after_turn" ? "steer" : "after_turn";
}

type SlashRow = {
  name: string;
  description: string;
  /** Argument hint of a built-in settings command ("<model id> [--once|--count=N]"). */
  hint?: string;
};

/** How many "@" candidates one query asks for; the total is shown when cut. */
const MENTION_PICKER_LIMIT = 50;
/** Pause in typing before the draft's mentions are checked with the server. */
const MENTION_CHECK_DELAY_MS = 150;

/** Floating slash menu anchored to **`composer-field-wrap`** (viewport-relative). */
type PickerFloatRect = {
  left: number;
  width: number;
  bottom: number;
  maxH: number;
};

// Outline treatment per session mode (styles/composer/_field.scss .composer-tab.mode-*); anything
// unknown falls back to the agent look.
const MODE_TAB_CLASS: Record<string, string> = {
  agent: "mode-agent",
  plan: "mode-plan",
  ask: "mode-ask",
};

/** Merge browser commands with the server catalog, once per name. */
function commandGroup(rows: SlashRow[], local: SlashRow[]): SlashRow[] {
  const extra = local.filter((row) => !rows.some((r) => r.name === row.name));
  return [...rows, ...extra].sort((a, b) => a.name.localeCompare(b.name));
}

/**
 * How long after compositionend a keyCode 229 keydown still counts as the key
 * that ended the composition (Safari's order). The keydown follows within a
 * few milliseconds, a render in between included; a person's next key does
 * not.
 */
const COMPOSITION_END_KEY_WINDOW_MS = 100;

const noComposerControlSubscribe = () => () => {};
const noComposerControlVersion = () => 0;

export function Composer(chatProps: {
  value: string;
  isEmpty: boolean;
  /** Restrict this composer to literal text messages. */
  textOnly?: boolean;
  /** Allow the child message composer to inspect its context. */
  childContextRing?: boolean;
  /** Enable attachments on the literal child-message composer. */
  childAttachments?: boolean;
  /** Empty-state composer refocuses when this increments (e.g. each New Chat). */
  focusEpoch?: number;
  /**
   * The docked composer can be expanded over the chat (issue #342): with the
   * field at its floor, the room between the top of the docked block and the
   * chat header above it. Absent on the start screen.
   */
  expandRoomPx?: () => number;
  /** The docked field is expanded over the chat (the chat screen's control). */
  expanded?: boolean;
  /** Folds the field (false) after a send, a queued message or Escape. */
  onExpandedChange?: (next: boolean) => void;
  /**
   * The caret goes to the end of the draft (and the field takes the focus
   * where the app may focus it) whenever this increments: a quote was added.
   */
  caretToEndEpoch?: number;
  /** When set, slash command requests send X-Coddy-Session-ID for cwd-scoped skills. */
  sessionId?: string;
  mode: string;
  modes: string[];
  /** Configured backends (every GET /v1/models row but the agent / plan / ask profiles). Omitted when empty. */
  llmModels?: string[];
  /** Reasoning levels of every configured model, for `/goal --reasoning`. */
  llmReasoningLevelsByModel?: Readonly<Record<string, readonly string[]>>;
  /** Selected **`models[].model`** id (`metadata.model` on profile requests). */
  llmModel?: string;
  onLlmModelChange?: (modelId: string) => void;
  /** Whether the currently selected model accepts image/file inputs. */
  llmModelMultimodal?: boolean;
  /** Image generation: the chip after toolset and its toggle. */
  llmModelImageGen?: boolean;
  imageGenOn?: boolean;
  onImageGenToggle?: () => void;
  /** Optional shared attachment state for composer layout transitions. */
  attachedFiles?: File[];
  onAttachedFilesChange?: Dispatch<SetStateAction<File[]>>;
  /** Reasoning levels offered by the current model; empty/omitted hides the selector. */
  llmReasoningLevels?: string[];
  /** Selected reasoning level (`metadata.reasoning`). */
  llmReasoning?: string;
  onLlmReasoningChange?: (level: string) => void;
  /** Files carried over from the message being edited — shown as read-only chips. */
  editingFiles?: { name: string; mimeType: string }[];
  /**
   * A sent message is loaded into the field for an edit: a banner above the
   * card names it, the send button says it sends the edit, and Escape or the
   * banner's cross calls onCancel (which puts back the draft it replaced).
   */
  editingMessage?: { snippet: string; onCancel: () => void };
  /**
   * The last edit can still be taken back: the banner slot offers Undo. An
   * edit in progress wins the slot.
   */
  rewindUndo?: { onUndo: () => void; onDismiss: () => void; busy?: boolean };
  /** Pristine home (no session). Ring stays empty; tooltip does not imply usage. */
  contextIdle?: boolean;
  tokenUsage?: TokenUsage | null;
  /** Account usage behind the selected model's provider (the usage section of the context popover). */
  providerUsage?: ProviderUsage | null;
  contextPct?: number;
  maxContextTokens?: number;
  contextBreakdown?: ContextBreakdown | null;
  compactionSettings?:
    | { enabled: boolean; autoEnabled: boolean; threshold: number }
    | undefined;
  onContextCompacted?: (() => void) | undefined;
  /** Fired when the user opens the context breakdown popover (refresh stats). */
  onContextRingOpen?: () => void;
  /** Known skill names from the catalog — chips confirmed `/name` tokens in the mirror overlay. */
  knownSkillNames?: Set<string>;
  onModeChange: (mode: string) => void;
  /**
   * The opened session is still loading, its settings included: the selectors
   * above name another session's, and a prompt carries the mode, the model and
   * the level from them while the server keeps what it is given. Send and
   * Enter wait (the app also refuses any other sender); a message for a
   * running turn still joins the queue, which carries none of them.
   */
  sessionLoading?: boolean | undefined;
  /** The session's permission mode (ask, accept_edits, bypass) and the one a
   *  restart would give back; the chip is hidden without a handler. */
  permissionMode?: string;
  configuredPermissionMode?: string;
  onPermissionModeChange?: (mode: string) => void;
  /** The session's toolset: the chip after the permission chip and its menu.
   *  Absent while the configuration has no toolsets[] preset, and so is the
   *  chip. */
  serviceTierControl?: ServiceTierControl | undefined;
  toolsetControl?: ToolsetControl | undefined;
  /** Settings changed for the running and the next turns (--once, --count=N). */
  settingsOverrides?: TurnOverride[];
  /**
   * The session's goal (chat/goal.ts): the chip in the toolbar while there is
   * one, and the goal popover it opens. A bare `/goal` opens the popover too,
   * with the form that sets a goal when there is none. Both need goalActions;
   * without them the chip is hidden and `/goal` goes to the server as typed.
   */
  goal?: SessionGoal | null;
  goalActions?: GoalActions;
  onChange: (v: string) => void;
  /** files is non-empty only when the user attached files via the file picker. */
  onSend: (text: string, files?: File[]) => void;
  generating?: boolean;
  /**
   * The follow-up prompt suggestion of the finished turn: shown dim in the
   * empty field, taken with Tab (or ArrowRight) into the draft. Cleared by
   * the app when a turn starts or the session changes.
   */
  promptSuggestion?: string | null;
  /** Fires when Tab or ArrowRight took the suggestion into the draft. */
  onPromptSuggestionAccepted?: () => void;
  /** Up/Down recall over the active chat's sent user messages. */
  promptRecall?: ReturnType<typeof usePromptRecall> | undefined;
  onStop?: () => void;
  /**
   * `/docs [page or words]` opens the documentation reader here instead of
   * going to the agent; absent where there is no reader to open. The argument
   * is what follows the command, "" for the command alone.
   */
  onDocsCommand?: (arg: string) => void;
  onMCPCommand?: () => void;
  /** Follow-ups waiting for the running turn to read them (the message queue). */
  queuedMessages?: QueuedMessage[];
  /** Add the draft to that queue instead of starting a turn. Only while generating. */
  onQueue?: (text: string, mode: QueueMode, files?: File[]) => void;
  queueMode?: QueueMode;
  onQueueModeChange?: (mode: QueueMode) => void;
  onSetQueuedMode?: (id: string, mode: QueueMode) => void;
  /** Take one queued follow-up back before the agent reads it. */
  onCancelQueued?: (id: string) => void;
  /** Workspace context chips (folder / branch / worktree) above the field. */
  workspaceCtx?: WorkspaceContext | null;
  workspaceGroupControl?: ReactNode;
  /**
   * The folder the chat runs in: the session's workspace, or before the first
   * message the folder picked on the start screen. Sent as cwd with every
   * cwd-scoped request (slash commands, mentions, the file a mention names),
   * next to the session header, so a new chat lists what its folder holds.
   */
  workspacePath?: string;
  worktreePref?: boolean;
  /** The workspace is chosen once: locked as soon as the conversation starts. */
  workspaceLocked?: boolean;
  onWorkspacePickFolder?: (path: string) => void;
  onWorkspacePickBranch?: (branch: string, worktree: boolean) => void;
  onWorkspaceCreateBranch?: ((name: string) => Promise<void>) | undefined;
  onWorktreeToggle?: () => void;
  /** Fetches the remotes while the branch list shows; resolves with the outcome. */
  onWorkspaceRefreshBranches?:
    | (() => Promise<WorkspaceBranchFetch | null>)
    | undefined;
  /** A plate joined to the top edge of the card (the plate of a running chat,
   *  naming where it works): under the queue and the banners, flush with the
   *  card. Without one, a chat that has not started gets the plate of picks.
   *  Given as a function, it is handed the goal mark to carry (null without
   *  a goal): the mark stands on the plate, left of git's count. */
  cardTop?: ReactNode | ((goalMark: ReactNode) => ReactNode);
}) {
  const host = useActiveCanvasComposerHost(
    chatProps.textOnly ? undefined : chatProps.sessionId,
  );
  const canvasTarget = host?.target ?? null;
  const hasCanvasTokens = Boolean(host?.tokens.length);
  const props = host
    ? {
        ...chatProps,
        value: host.value,
        onChange: host.onChange,
        attachedFiles: host.files,
        onAttachedFilesChange: host.setFiles,
        onSend: () => host.onSend(),
        onQueue: (_text: string, mode: QueueMode) => host.onSend(mode),
        promptSuggestion: null,
        editingMessage: undefined,
        editingFiles: undefined,
        rewindUndo: undefined,
        promptRecall: undefined,
      }
    : chatProps;
  const hostSending = host?.sending === true;
  const { t, tp, locale } = useT();
  const extensionHost = useExtensions()?.runtime.composerHost;
  const composerControlHost = props.textOnly ? undefined : extensionHost;
  const composerControlsOwner = useRef({});
  useSyncExternalStore(
    composerControlHost?.subscribe ?? noComposerControlSubscribe,
    composerControlHost?.getSnapshot ?? noComposerControlVersion,
    noComposerControlVersion,
  );
  const isMobileShell = useSyncExternalStore(
    subscribeShellStack,
    snapshotShellStack,
    serverSnapshotShellStack,
  );
  // What Enter does follows the input device, not the width (composerEnter.ts).
  const touchOnly = useSyncExternalStore(
    subscribeTouchOnly,
    snapshotTouchOnly,
    serverSnapshotTouchOnly,
  );
  // Resolve selector chips for slash commands and after an extension moves one.
  const modeChipRef = useRef<HTMLButtonElement | null>(null);
  const llmChipRef = useRef<HTMLButtonElement | null>(null);
  const reasoningChipRef = useRef<HTMLButtonElement | null>(null);
  const permissionChipRef = useRef<HTMLButtonElement | null>(null);
  const toolsetChipRef = useRef<HTMLButtonElement | null>(null);
  const tierChipRef = useRef<HTMLButtonElement | null>(null);
  const taRef = useRef<HTMLTextAreaElement | null>(null);
  const tokenCaretRef = useRef<number | null>(null);
  const onCurrentTextareaFrame = useCallback(
    (run: (el: HTMLTextAreaElement) => void) => {
      const el = taRef.current;
      requestAnimationFrame(() => {
        if (el && taRef.current === el) run(el);
      });
    },
    [],
  );
  const suggestionTouch = useRef<{
    start: {
      x: number;
      y: number;
      id: number;
      time: number;
      moved: boolean;
    } | null;
    last: { x: number; y: number; time: number } | null;
    suppressMouseUntil: number;
  }>({ start: null, last: null, suppressMouseUntil: 0 });
  useEffect(() => {
    suggestionTouch.current.start = null;
    suggestionTouch.current.last = null;
  }, [props.value, props.generating, props.promptSuggestion]);
  useEffect(() => {
    const resetOutsideTouch = (event: TouchEvent) => {
      if (event.target !== taRef.current) {
        suggestionTouch.current.start = null;
        suggestionTouch.current.last = null;
      }
    };
    const reset = (event: Event) => {
      const gesture = suggestionTouch.current;
      const target = event.target;
      if (
        gesture.start?.moved &&
        (target === document ||
          target === window ||
          (target instanceof Node && target.contains(taRef.current)))
      ) {
        gesture.start = null;
        gesture.last = null;
      }
    };
    window.addEventListener("touchstart", resetOutsideTouch, true);
    window.addEventListener("scroll", reset, true);
    return () => {
      window.removeEventListener("touchstart", resetOutsideTouch, true);
      window.removeEventListener("scroll", reset, true);
    };
  }, []);
  const acceptSuggestion = () => {
    if (props.generating || props.value || !props.promptSuggestion) return;
    props.onChange(props.promptSuggestion);
    props.onPromptSuggestionAccepted?.();
  };
  const [llmQuery, setLlmQuery] = useState("");
  const menu = useChoicePopup<
    "mode" | "llm" | "reasoning" | "permission" | "toolset" | "service_tier"
  >({
    onClose: () => setLlmQuery(""),
    fallbackFocus: () => taRef.current,
    findTrigger: (kind) =>
      ({
        mode: modeChipRef,
        llm: llmChipRef,
        reasoning: reasoningChipRef,
        permission: permissionChipRef,
        toolset: toolsetChipRef,
        service_tier: tierChipRef,
      })[kind].current,
  });
  const menuOpen = props.textOnly ? undefined : menu.opening?.kind;
  const menuAnchorRect = menu.opening?.rect;
  const closeMenu = menu.close;
  const [contextPopoverOpen, setContextPopoverOpen] = useState(false);
  /** The goal popover, opened by the goal mark or a bare `/goal`. */
  const [goalPopoverOpen, setGoalPopoverOpen] = useState(false);
  const goalChipRef = useRef<HTMLButtonElement | null>(null);
  /** After closing the breakdown, hide hover tooltip until pointer leaves the ring. */
  const [contextTipSuppressed, setContextTipSuppressed] = useState(false);

  // The docked field expanded over the chat for a long prompt (issue #342).
  // The chat screen owns the state and the control, which stands over the
  // jump to the newest message; the composer folds it when the prompt goes.
  const canExpand =
    !host &&
    !props.isEmpty &&
    props.expandRoomPx !== undefined &&
    props.onExpandedChange !== undefined;
  const fieldExpanded = canExpand && props.expanded === true;
  const foldRef = useRef(props.onExpandedChange);
  foldRef.current = props.onExpandedChange;
  const fold = useCallback(() => {
    if (fieldExpanded) foldRef.current?.(false);
  }, [fieldExpanded]);
  const expandRoomRef = useRef(props.expandRoomPx);
  expandRoomRef.current = props.expandRoomPx;
  // Sized before the mirror reads the field's height (its effects run later).
  useComposerFieldHeight({
    taRef,
    value: props.value,
    layoutKey: canvasTarget ?? props.isEmpty,
    expanded: fieldExpanded,
    roomAbove: () =>
      host || props.isEmpty
        ? Infinity
        : (expandRoomRef.current?.() ?? Infinity),
  });
  const fileInputRef = useRef<HTMLInputElement | null>(null);
  const composerFieldWrapRef = useRef<HTMLDivElement | null>(null);
  const composerCardRef = useRef<HTMLDivElement | null>(null);
  const contextHostRef = useRef<HTMLDivElement | null>(null);
  const mirrorRef = useRef<HTMLDivElement | null>(null);
  const mirrorInnerRef = useRef<HTMLDivElement | null>(null);
  const [localAttachedFiles, setLocalAttachedFiles] = useState<File[]>([]);
  const attachedFiles = props.attachedFiles ?? localAttachedFiles;
  const setAttachedFiles = props.onAttachedFilesChange ?? setLocalAttachedFiles;
  // The extension surface of the composer: the draft and the picks, reported
  // fresh every render and withdrawn when the composer goes away.
  useEffect(() => {
    if (props.textOnly) return;
    composerBridge.report({
      getText: () => props.value,
      setText: (text) => props.onChange(text),
      insertText: (text) => {
        const el = taRef.current;
        if (!el) {
          props.onChange(props.value + text);
          return;
        }
        const start = el.selectionStart ?? props.value.length;
        const end = el.selectionEnd ?? start;
        const next =
          props.value.slice(0, start) + text + props.value.slice(end);
        props.onChange(next);
        const caret = start + text.length;
        setCaretPos(caret);
        el.setSelectionRange(caret, caret);
      },
      attachFiles: (files) => {
        setAttachedFiles((prev) => [...prev, ...files]);
      },
      getMode: () => props.mode,
      setMode: (mode) => props.onModeChange(mode),
      getModel: () => props.llmModel ?? "",
      setModel: (modelId) => props.onLlmModelChange?.(modelId),
      getReasoning: () => props.llmReasoning ?? "",
      setReasoning: (level) => props.onLlmReasoningChange?.(level),
      getPermissionMode: () => props.permissionMode ?? "",
      textarea: taRef.current,
    });
    return () => composerBridge.report(null);
  });
  /** Transient reason a paste/drop was rejected (non-multimodal model); auto-clears. */
  const [attachHint, setAttachHint] = useState<string | null>(null);
  /** Files are being dragged over the composer card (drop-target affordance). */
  const [dragOverCard, setDragOverCard] = useState(false);
  const attachHintTimerRef = useRef<number | null>(null);
  /** Names pasted images deterministically ("pasted-1.png"); clipboard files are all "image.png". */
  const pastedSeqRef = useRef(0);
  /**
   * The picture open in the markup editor: a pasted one (not attached yet:
   * Done attaches it, Cancel drops it) or an attached one (Done replaces it,
   * Cancel leaves it as it was).
   */
  const [markup, setMarkup] = useState<{
    file: File;
    attached: boolean;
  } | null>(null);
  // One picture is marked up at a time: the editor's chunk may still be on
  // its way when another is pasted, and the composer may be gone when it
  // arrives (the start screen hands over to the docked composer).
  const markupPendingRef = useRef(false);
  const mountedRef = useRef(true);
  useEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
    };
  }, []);
  /**
   * Attaches files at once, in the order they came, and trades each for a copy
   * in memory as soon as it is read (attachmentCopy.ts): the original may be a
   * temporary file its tool is about to delete. A file removed or sent by then
   * is left alone, and one that cannot be read leaves the others where they are.
   */
  const childFilesAllowed = (files: File[]) => {
    if (!props.childAttachments) return true;
    const issue = childAttachmentIssue(files, props.llmModelMultimodal);
    if (!issue) return true;
    showAttachHint(t(issue.key, { name: issue.name ?? "" }));
    return false;
  };
  const attachFiles = (files: File[]) => {
    if (!childFilesAllowed([...attachedFiles, ...files])) return;
    setAttachedFiles((prev) => [...prev, ...files]);
    const field = taRef.current;
    for (const file of files) {
      inMemoryCopy(file).then(
        (copy) => {
          if (copy === file) return;
          setAttachedFiles((prev) => prev.map((f) => (f === file ? copy : f)));
          if (taRef.current === field) {
            setMarkup((open) =>
              open?.file === file ? { ...open, file: copy } : open,
            );
          }
        },
        () => {
          setAttachedFiles((prev) => prev.filter((f) => f !== file));
          if (taRef.current === field) {
            setMarkup((open) => (open?.file === file ? null : open));
            showAttachHint(t("composer.attachCopyFailed", { name: file.name }));
          }
        },
      );
    }
  };
  const openMarkup = (file: File, attached: boolean) => {
    // Without the editor a pasted picture is attached as it is, as in a
    // browser that cannot draw; an attached one stays as it was.
    const attachAsIs = () => {
      if (!attached) attachFiles([file]);
    };
    if (markupPendingRef.current || markup) {
      attachAsIs();
      return;
    }
    markupPendingRef.current = true;
    const field = taRef.current;
    // A pasted picture is copied before the editor arrives; an attached one
    // already is, and Done finds it among the attachments by this very file.
    Promise.all([
      attached ? Promise.resolve(file) : inMemoryCopy(file),
      loadImageMarkup(),
    ]).then(
      ([held]) => {
        if (mountedRef.current && taRef.current === field) {
          markupPendingRef.current = false;
          setMarkup({ file: held, attached });
        } else if (!attached) {
          setAttachedFiles((prev) => [...prev, held]);
        }
      },
      () => {
        if (taRef.current === field) markupPendingRef.current = false;
        attachAsIs();
      },
    );
  };
  const attachmentSendingEnabled =
    (props.childAttachments === true || !props.textOnly) &&
    (props.childAttachments === true || props.llmModelMultimodal === true);
  const sendableAttachedFiles = attachmentSendingEnabled ? attachedFiles : [];
  // The host reads its own files on send and cannot receive a filtered list.
  const hostSendBlocked =
    hostSending || !!(host && !attachmentSendingEnabled && host.files.length);
  const queuedMessages = props.queuedMessages ?? [];
  const draftHasPayload =
    props.value.trim().length > 0 ||
    sendableAttachedFiles.length > 0 ||
    host?.hasSketch === true;
  /**
   * The first message written during a turn asks what Enter should do. The
   * key it was sent with is remembered: a message sent with Tab still goes in
   * the other mode once the answer is in, as it does in the console.
   */
  const [queueChoice, setQueueChoice] = useState<{ alternate: boolean } | null>(
    null,
  );
  /**
   * While a turn runs, a draft with text in it is a follow-up, not a Stop: the
   * primary action queues it for the turn to read at its next step. An empty
   * draft leaves the button as Stop, which is how the turn is still cancelled.
   * Attachments follow the text into the same queued message.
   */
  const queueArmed =
    props.generating === true &&
    typeof props.onQueue === "function" &&
    draftHasPayload;
  // A typed /goal is held to the server's limit whether or not files go with
  // it: the server sets the goal and the files ride with its first turn.
  const goalObjective =
    props.textOnly || host ? null : goalDraftObjective(props.value);
  const goalLength =
    goalObjective === null ? null : objectiveLength(goalObjective);
  const goalTooLong = goalLength !== null && goalLength > GOAL_OBJECTIVE_MAX;
  const currentCanvas = useCurrentCanvas(props.sessionId);
  /**
   * Runs a draft that is a command of this composer - `/docs [words]` opens
   * the reader, `/canvas` reopens the board, `/mcp` opens MCP settings, `/goal` opens
   * the goal popover - in the browser; false when the draft is anything else.
   * Like the console, `/mcp` ignores what follows it rather than send it to
   * the model; `/goal` with anything after it (an objective, pause, resume,
   * clear) is the server's and goes as typed. A draft with files attached is
   * always a message, so a command never swallows the attachments. A /goal
   * whose objective is over the limit goes nowhere: it stays in the field,
   * files and all, for the operator to shorten.
   */
  const runLocalCommandFromDraft = (): boolean => {
    // Browser commands can consume a board payload or mutate the hidden chat draft.
    if (props.textOnly || host) return false;
    if (goalTooLong) return true;
    if (
      attachedFiles.length === 0 &&
      !props.editingFiles?.length &&
      props.value.trim() === "/canvas"
    ) {
      setAttachHint(null);
      props.onChange("");
      void currentCanvas.show();
      return true;
    }
    if (
      props.goalActions &&
      sendableAttachedFiles.length === 0 &&
      isBareGoalCommand(props.value)
    ) {
      props.onChange("");
      setGoalPopoverOpen(true);
      return true;
    }
    if (
      props.onMCPCommand &&
      sendableAttachedFiles.length === 0 &&
      /^\/mcp(?:\s|$)/.test(props.value.trim())
    ) {
      props.onMCPCommand();
      return true;
    }
    if (!props.onDocsCommand || sendableAttachedFiles.length > 0) {
      return false;
    }
    const arg = parseDocsCommand(props.value);
    if (arg === null) {
      return false;
    }
    props.onDocsCommand(arg);
    return true;
  };
  const queueDraft = (mode?: QueueMode, alternate = false) => {
    if (hostSendBlocked || runLocalCommandFromDraft()) {
      return;
    }
    const txt = props.value.trim();
    if (!draftHasPayload || !props.onQueue) {
      return;
    }
    const chosen = mode ?? props.queueMode;
    if (!chosen) {
      setQueueChoice({ alternate });
      return;
    }
    setQueueChoice(null);
    props.promptRecall?.reset();
    fold();
    const files = [...sendableAttachedFiles];
    if (!host && files.length > 0) setAttachedFiles([]);
    props.onQueue(txt, chosen, files);
  };
  /** The answer to the first-use question: it is Enter's mode from now on. */
  const chooseQueueMode = (mode: QueueMode) => {
    const alternate = queueChoice?.alternate === true;
    props.onQueueModeChange?.(mode);
    queueDraft(alternate ? oppositeQueueMode(mode) : mode);
  };
  /** Attachment-only send is valid only while the selected model accepts it. */
  const idleSendDisabled = goalTooLong || !draftHasPayload;
  const showAttachHint = useCallback(
    (message?: string) => {
      setAttachHint(message ?? t("composer.attachUnsupportedModel"));
      if (attachHintTimerRef.current !== null) {
        window.clearTimeout(attachHintTimerRef.current);
      }
      attachHintTimerRef.current = window.setTimeout(() => {
        setAttachHint(null);
        attachHintTimerRef.current = null;
      }, 4000);
    },
    [t],
  );
  useEffect(
    () => () => {
      if (attachHintTimerRef.current !== null) {
        window.clearTimeout(attachHintTimerRef.current);
      }
    },
    [],
  );
  /** True while the prompt-improvement request is in flight. */
  const [enhancing, setEnhancing] = useState(false);
  /** Request failure shown without changing the user's draft. */
  const [enhanceErr, setEnhanceErr] = useState<string | null>(null);
  /** Draft saved just before improving it so Ctrl+Z can restore it once. */
  const preEnhanceRef = useRef<string | null>(null);
  /** Bump when the slash draft changes or is dismissed so stale list responses are ignored. */
  const slashFetchGenRef = useRef(0);
  const [slashItems, setSlashItems] = useState<SlashRow[]>([]);
  /** Index of the keyboard-highlighted row across the flat skills+commands list. */
  const [slashActive, setSlashActive] = useState(0);
  const slashScrollRef = useRef<HTMLDivElement>(null);
  /** Built-in deterministic commands (/compact, /plugin) shown as a separate group. */
  const [commandItems, setCommandItems] = useState<
    SlashRow[] | "failed" | null
  >(null);
  const docsLabel = props.onDocsCommand ? t("composer.docsCommand") : null;
  const mcpLabel = props.onMCPCommand ? t("composer.mcpCommand") : null;
  const canvasLabel =
    props.sessionId && !props.textOnly && !host
      ? t("canvas.openCurrent")
      : null;
  const localCommands = useMemo(() => {
    const rows: SlashRow[] = [];
    if (docsLabel) rows.push({ name: "docs", description: docsLabel });
    if (mcpLabel) rows.push({ name: "mcp", description: mcpLabel });
    if (canvasLabel) rows.push({ name: "canvas", description: canvasLabel });
    return rows;
  }, [docsLabel, mcpLabel, canvasLabel]);
  const allCommandItems = useMemo(
    () =>
      commandGroup(
        Array.isArray(commandItems) ? commandItems : [],
        localCommands,
      ),
    [commandItems, localCommands],
  );
  const [slashOpen, setSlashOpen] = useState(false);
  const [slashPrefix, setSlashPrefix] = useState("");
  const [slashLoading, setSlashLoading] = useState(false);
  const [slashErr, setSlashErr] = useState<string | null>(null);
  const [slashPage, setSlashPage] = useState(1);
  const [slashHasMore, setSlashHasMore] = useState(false);
  const [slashReplace, setSlashReplace] = useState<{
    from: number;
    to: number;
  } | null>(null);
  const [pickerFloatRect, setPickerFloatRect] =
    useState<PickerFloatRect | null>(null);
  /** Server returned zero rows for failed `prefix`; hide picker/chip while the user extends that prefix at the same `/`. */
  const [slashNoMatch, setSlashNoMatch] = useState<{
    slashIdx: number;
    prefix: string;
  } | null>(null);
  const atFetchGenRef = useRef(0);
  /**
   * After a workspace row is chosen, `setSelectionRange` + textarea `select` fires
   * `updatePickerMenus` while the line still matches `atMenuDraftAtCaret`
   * (file picks append a trailing space, which MENU_PATH treats as inside the `@` token).
   * Skip reopening `@` on the next picker sync ticks (handles duplicate selection events).
   */
  const deferAtDraftPickerTicksRef = useRef(0);
  /**
   * When the last composition ended (performance.now()), or null. Safari ends
   * a composition before the keydown that ended it arrives, so a keyCode 229
   * shortly after is that key; the next keydown, a new composition or the
   * window running out forgets it, since a composition can also end with no
   * key (a tapped candidate, a blur).
   */
  const compositionEndedAtRef = useRef<number | null>(null);
  const [argDraft, setArgDraft] = useState<CommandArgDraft>({ open: false });
  const [argActive, setArgActive] = useState(0);
  const argListRef = useRef<HTMLUListElement>(null);
  const [atItems, setAtItems] = useState<MentionRow[]>([]);
  const [atOpen, setAtOpen] = useState(false);
  const [atPrefix, setAtPrefix] = useState("");
  const [atLoading, setAtLoading] = useState(false);
  const [atErr, setAtErr] = useState<string | null>(null);
  /** Matches the server counted before cutting the list to MENTION_PICKER_LIMIT. */
  const [atTotal, setAtTotal] = useState(0);
  /** Keyboard-highlighted row of the "@" picker. */
  const [atActive, setAtActive] = useState(0);
  /**
   * The draft the listed rows answer ("@" position and query) and the row the
   * arrows are on: a second answer for the same draft - the server's after the
   * recent picks, a retry while the index builds - keeps that row highlighted.
   */
  const atItemsDraftRef = useRef<string | null>(null);
  const atActiveInsertRef = useRef<string | null>(null);
  /** The first query after the picker opens rebuilds the server's workspace index. */
  const atRefreshNextRef = useRef(true);
  const atListRef = useRef<HTMLUListElement>(null);
  const [atReplace, setAtReplace] = useState<{
    from: number;
    to: number;
  } | null>(null);
  const [atNoMatch, setAtNoMatch] = useState<{
    atIdx: number;
    prefix: string;
  } | null>(null);
  /**
   * Line-range picker for `@path:N-M`. The colon closes the file picker on its own,
   * and this panel takes its place: it previews the file so the typed digits show
   * what they select, and on desktop the rows are clickable. The composer text
   * stays the only input - the panel writes the suffix back into it.
   */
  const [atRangeDraft, setAtRangeDraft] = useState<AtRangeDraft>({
    open: false,
  });
  const [atRangeFile, setAtRangeFile] = useState<{
    pathRel: string;
    lines: string[];
    totalLines: number;
    truncated: boolean;
  } | null>(null);
  /** Path whose fetch already settled (loaded or failed), so typing digits refetches nothing. */
  const atRangeLoadedPathRef = useRef<string | null>(null);
  const atRangeFetchGenRef = useRef(0);
  /** Row the pointer went down on, while a drag selection is in flight. */
  const atRangeDragAnchorRef = useRef<number | null>(null);
  /** Mention the user dismissed with Escape; suppressed until the draft moves on. */
  const [atRangeSuppressed, setAtRangeSuppressed] = useState<{
    atIdx: number;
    path: string;
  } | null>(null);
  const atRangeListRef = useRef<HTMLDivElement>(null);
  const [caretPos, setCaretPos] = useState(0);
  /** Stacked-shell viewports (`max-width`) use a bottom sheet so the picker is not clipped off-screen. */
  const [pickerUseSheet, setPickerUseSheet] = useState(() => {
    if (typeof window === "undefined") {
      return false;
    }
    return window.matchMedia(shellStackMaxWidthMediaQuery).matches;
  });
  const [sheetBottomPx, setSheetBottomPx] = useState<number | null>(null);
  /** Expanded, the picker keeps inside the field: the height it has there. */
  const [sheetRoomPx, setSheetRoomPx] = useState<number | null>(null);

  const focusEpoch = props.focusEpoch ?? 0;
  /** Tracks session id for docked composer so switching chats in History refocuses input. */
  const sessionFocusRef = useRef<string | null>(null);

  useLayoutEffect(() => {
    if (!props.isEmpty) {
      return;
    }
    const el = taRef.current;
    if (!el || !composerAutoFocusAllowed()) {
      return;
    }
    el.focus();
  }, [props.isEmpty, focusEpoch, props.sessionId]);

  useLayoutEffect(() => {
    if (props.isEmpty) {
      sessionFocusRef.current = null;
      return;
    }
    const sid = (props.sessionId || "").trim();
    if (!sid) {
      return;
    }
    const prev = sessionFocusRef.current;
    if (prev === sid) {
      return;
    }
    sessionFocusRef.current = sid;
    const el = taRef.current;
    if (!el || !composerAutoFocusAllowed()) {
      return;
    }
    el.focus();
  }, [props.isEmpty, props.sessionId]);

  function syncDraftCaret(el: HTMLTextAreaElement) {
    if (
      el.selectionStart !== el.value.length ||
      el.selectionEnd !== el.value.length
    ) {
      props.promptRecall?.reset();
    }
    setCaretPos(el.selectionStart);
  }

  function syncDraftSelection(ev: React.SyntheticEvent<HTMLTextAreaElement>) {
    const el = taRef.current;
    if (!el) return;
    syncDraftCaret(el);
    if (ev.type !== "select" || !props.promptRecall?.isRecalling()) {
      updatePickerMenus(props.value, el.selectionStart);
    }
    syncComposerScroll();
  }

  const [recallCaretEpoch, setRecallCaretEpoch] = useState(0);
  const caretToEndEpoch = props.caretToEndEpoch ?? 0;
  useLayoutEffect(() => {
    const el = taRef.current;
    if (!el || canvasTarget || (!caretToEndEpoch && !recallCaretEpoch)) return;
    const end = el.value.length;
    if (composerAutoFocusAllowed()) el.focus();
    el.setSelectionRange(end, end);
    el.scrollTop = el.scrollHeight;
    setCaretPos(end);
    // Do not replay a chat quote when leaving the board.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [caretToEndEpoch, recallCaretEpoch]);

  // The range panel only counts as open once its file loaded, so a colon typed in
  // prose ("см. 10:30-11:00") never flashes an empty panel.
  const atRangeOpen =
    atRangeDraft.open &&
    atRangeFile != null &&
    atRangeFile.pathRel === atRangeDraft.path;
  const atRangeHighlight = highlightedRange(atRangeDraft);
  // Option completion of a typed command (`/compact --model ...`): no fetch,
  // the rows are the option names or the configured models, filtered as typed.
  const argItems = useMemo<string[]>(() => {
    if (!argDraft.open) {
      return [];
    }
    if (argDraft.kind === "flag") {
      return (COMMAND_FLAGS[argDraft.command] ?? []).filter((f) =>
        f.startsWith(argDraft.prefix),
      );
    }
    if (argDraft.kind === "reasoning") {
      const want = argDraft.prefix.toLowerCase();
      return commandReasoningChoices(
        argDraft.model,
        props.llmReasoningLevelsByModel ?? {},
        props.llmReasoningLevels ?? [],
      ).filter((level) => level.toLowerCase().startsWith(want));
    }
    return filterLlmModels(
      orderLlmModels(props.llmModels ?? []),
      argDraft.prefix,
    );
  }, [
    argDraft,
    props.llmModels,
    props.llmReasoningLevelsByModel,
    props.llmReasoningLevels,
  ]);
  const argOpen =
    argDraft.open &&
    (argDraft.kind === "model"
      ? (props.llmModels ?? []).length > 0
      : argItems.length > 0);
  const argActiveIdx = argItems.length
    ? Math.min(Math.max(argActive, 0), argItems.length - 1)
    : 0;
  const pickerOpen =
    !props.textOnly && (slashOpen || atOpen || atRangeOpen || argOpen);
  const sheetOverlayOpen = pickerOpen || contextPopoverOpen;

  // WebKit can fire mousemove as keyboard scrolling moves a row under a
  // stationary pointer. Only a change of position should take selection back.
  const pickerPointer = useRef<{ x: number; y: number } | null>(null);
  function pickerPointerMoved({ clientX: x, clientY: y }: React.MouseEvent) {
    const last = pickerPointer.current;
    if (last && last.x === x && last.y === y) return false;
    pickerPointer.current = { x, y };
    return true;
  }

  const measureSheetBottom = useCallback(() => {
    if (typeof window === "undefined") {
      return;
    }
    const useSheet = window.matchMedia(shellStackMaxWidthMediaQuery).matches;
    if (!useSheet) {
      setSheetBottomPx(null);
      return;
    }
    if (props.isEmpty) {
      setSheetBottomPx(0);
      return;
    }
    const el =
      composerCardRef.current ??
      document.querySelector<HTMLElement>(
        ".composer-wrap-docked .composer-card",
      );
    if (!el) {
      setSheetBottomPx(null);
      return;
    }
    // Expanded over the chat, the card reaches the header and a sheet above
    // it would ride over the top bar: the picker opens inside the field
    // instead, down at its foot over the composer's bar.
    const bar = fieldExpanded
      ? el.querySelector<HTMLElement>(".composer-bar")
      : null;
    const r = (bar ?? el).getBoundingClientRect();
    setSheetBottomPx(Math.max(0, Math.round(window.innerHeight - r.top + 8)));
    setSheetRoomPx(
      bar
        ? Math.max(0, Math.round(r.top - el.getBoundingClientRect().top - 16))
        : null,
    );
  }, [props.isEmpty, fieldExpanded]);

  useEffect(() => {
    if (typeof window === "undefined") {
      return;
    }
    const mq = window.matchMedia(shellStackMaxWidthMediaQuery);
    const sync = () => setPickerUseSheet(mq.matches);
    sync();
    mq.addEventListener("change", sync);
    return () => mq.removeEventListener("change", sync);
  }, []);

  useLayoutEffect(() => {
    if (!sheetOverlayOpen) {
      setSheetBottomPx(null);
      return;
    }
    if (typeof window !== "undefined") {
      setPickerUseSheet(
        window.matchMedia(shellStackMaxWidthMediaQuery).matches,
      );
    }
    measureSheetBottom();
    window.addEventListener("resize", measureSheetBottom);
    window.addEventListener("scroll", measureSheetBottom, { passive: true });
    const card =
      composerCardRef.current ??
      document.querySelector<HTMLElement>(
        ".composer-wrap-docked .composer-card",
      );
    const ro =
      typeof ResizeObserver !== "undefined" && card
        ? new ResizeObserver(() => measureSheetBottom())
        : null;
    if (card) {
      ro?.observe(card);
    }
    return () => {
      window.removeEventListener("resize", measureSheetBottom);
      window.removeEventListener("scroll", measureSheetBottom);
      ro?.disconnect();
    };
  }, [sheetOverlayOpen, measureSheetBottom]);

  const closeContextPopover = useCallback(() => {
    setContextPopoverOpen(false);
    setContextTipSuppressed(true);
    contextHostRef.current?.blur();
  }, []);

  useEffect(() => {
    if (pickerOpen && contextPopoverOpen) {
      closeContextPopover();
    }
  }, [pickerOpen, contextPopoverOpen, closeContextPopover]);

  // The goal popover belongs to the chat it was opened in.
  useEffect(() => {
    setGoalPopoverOpen(false);
  }, [props.sessionId]);
  const closeGoalPopover = useCallback(() => setGoalPopoverOpen(false), []);
  const measurePickerFloat = useCallback(() => {
    if (!pickerOpen) {
      setPickerFloatRect(null);
      return;
    }
    if (pickerUseSheet) {
      setPickerFloatRect(null);
      return;
    }
    const el = composerFieldWrapRef.current;
    if (!el) {
      setPickerFloatRect(null);
      return;
    }
    const r = el.getBoundingClientRect();
    if (r.width < 8) {
      setPickerFloatRect(null);
      return;
    }
    const maxH = Math.min(
      260,
      Math.round(window.innerHeight * 0.42),
      // Expanded, the picker keeps inside the field it opens in.
      fieldExpanded ? Math.max(0, Math.round(r.height - 24)) : Infinity,
    );
    setPickerFloatRect({
      left: r.left,
      width: r.width,
      // Expanded, the field reaches the header: the picker opens at its foot.
      bottom: window.innerHeight - (fieldExpanded ? r.bottom : r.top) + 8,
      maxH,
    });
  }, [pickerOpen, pickerUseSheet, fieldExpanded]);

  useLayoutEffect(() => {
    if (!pickerOpen) {
      setPickerFloatRect(null);
      return;
    }
    if (pickerUseSheet) {
      setPickerFloatRect(null);
      return;
    }
    measurePickerFloat();
    const el = composerFieldWrapRef.current;
    let ro: ResizeObserver | null = null;
    if (typeof ResizeObserver !== "undefined" && el) {
      ro = new ResizeObserver(() => measurePickerFloat());
      ro.observe(el);
    }
    window.addEventListener("resize", measurePickerFloat);
    const onMsgs = () => measurePickerFloat();
    const shellMobile =
      typeof document !== "undefined" &&
      window.matchMedia(shellStackMaxWidthMediaQuery).matches;
    if (shellMobile) {
      window.addEventListener("scroll", onMsgs, { passive: true });
    } else {
      const msgEl =
        typeof document !== "undefined"
          ? document.getElementById("messages")
          : null;
      msgEl?.addEventListener("scroll", onMsgs, { passive: true });
    }
    return () => {
      ro?.disconnect();
      window.removeEventListener("resize", measurePickerFloat);
      if (shellMobile) {
        window.removeEventListener("scroll", onMsgs);
      } else {
        const msgEl =
          typeof document !== "undefined"
            ? document.getElementById("messages")
            : null;
        msgEl?.removeEventListener("scroll", onMsgs);
      }
    };
  }, [pickerOpen, pickerUseSheet, measurePickerFloat, props.isEmpty]);

  useEffect(() => {
    if (typeof window === "undefined") {
      return;
    }
    const mq = window.matchMedia(shellStackMaxWidthMediaQuery);
    const sync = () => setPickerUseSheet(mq.matches);
    mq.addEventListener("change", sync);
    return () => mq.removeEventListener("change", sync);
  }, []);

  const bumpSlashFetchGen = () => {
    slashFetchGenRef.current++;
  };

  const bumpAtFetchGen = () => {
    atFetchGenRef.current++;
  };

  /** Close floating slash/workspace pickers without mutating textarea text (Escape or sheet backdrop). */
  function dismissSlashAtPickers() {
    setSlashOpen(false);
    setSlashReplace(null);
    setSlashNoMatch(null);
    bumpSlashFetchGen();
    setSlashLoading(false);
    setSlashErr(null);

    setAtOpen(false);
    setAtReplace(null);
    setAtNoMatch(null);
    bumpAtFetchGen();
    setAtLoading(false);
    setAtErr(null);

    setArgDraft({ open: false });

    // Remember the dismissed mention so the next digit does not reopen the panel.
    if (atRangeDraft.open) {
      setAtRangeSuppressed({
        atIdx: atRangeDraft.atIdx,
        path: atRangeDraft.path,
      });
    }
    closeAtRangePicker();
  }

  useEffect(() => {
    if (!props.textOnly) return;
    setSlashOpen(false);
    setAtOpen(false);
    setArgDraft({ open: false });
    closeAtRangePicker();
    setContextPopoverOpen(false);
    menu.close();
  }, [props.textOnly]);

  const fetchSlashPage = useCallback(
    async (query: string, page: number) => {
      const sp = new URLSearchParams({
        page: String(page),
        page_size: "30",
      });
      if (query) {
        sp.set("q", query);
      }
      const scope = workspaceScope(props.sessionId, props.workspacePath);
      applyWorkspaceQuery(sp, scope);
      const res = await fetch(`/coddy/slash-commands?${sp.toString()}`, {
        headers: scope.headers,
      });
      if (!res.ok) {
        throw new Error(`HTTP ${res.status}`);
      }
      return (await res.json()) as {
        items: SlashRow[];
        has_more: boolean;
        page: number;
      };
    },
    [props.sessionId, props.workspacePath],
  );

  // Reload the catalog if /toolset becomes available or disappears.
  const hasToolsets = props.toolsetControl !== undefined;
  useEffect(() => {
    setCommandItems(null);
    setSlashNoMatch(null);
  }, [hasToolsets]);

  useEffect(() => {
    if (props.textOnly || commandItems !== null) return;
    let current = true;
    void (async () => {
      let rows: SlashRow[] | "failed" = "failed";
      try {
        const res = await fetch("/coddy/commands");
        if (res.ok) {
          const body = (await res.json()) as { items?: SlashRow[] };
          rows = body.items ?? [];
        }
      } catch {
        // A server without a command catalog can still offer skills.
      }
      if (current) setCommandItems(rows);
    })();
    return () => {
      current = false;
    };
  }, [commandItems, props.textOnly]);

  const fetchMentions = useCallback(
    async (query: string, refresh: boolean) => {
      const sp = new URLSearchParams({
        q: query,
        limit: String(MENTION_PICKER_LIMIT),
      });
      if (refresh) {
        sp.set("refresh", "1");
      }
      const scope = workspaceScope(props.sessionId, props.workspacePath);
      applyWorkspaceQuery(sp, scope);
      sp.set("lang", locale);
      const res = await fetch(`/coddy/mentions?${sp.toString()}`, {
        headers: scope.headers,
      });
      if (!res.ok) {
        throw new Error(`HTTP ${res.status}`);
      }
      return (await res.json()) as MentionSearchBody;
    },
    [props.sessionId, props.workspacePath, locale],
  );

  /** Clears the range panel; the composer text is left exactly as typed. */
  const closeAtRangePicker = useCallback(() => {
    atRangeFetchGenRef.current++;
    atRangeDragAnchorRef.current = null;
    atRangeLoadedPathRef.current = null;
    setAtRangeDraft({ open: false });
    setAtRangeFile(null);
  }, []);

  // A session switch, or another folder picked before the session exists,
  // changes the workspace behind every path and every skill: drop the loaded
  // preview, the open pickers and any answer still in flight, so nothing of the
  // previous workspace is shown. A prefix that matched nothing there may match
  // here, so the remembered no-match is forgotten too. The next keystroke
  // fetches afresh.
  useEffect(() => {
    closeAtRangePicker();
    setAtRangeSuppressed(null);
    slashFetchGenRef.current++;
    atFetchGenRef.current++;
    setSlashOpen(false);
    setSlashReplace(null);
    setSlashNoMatch(null);
    setSlashLoading(false);
    setAtOpen(false);
    setAtReplace(null);
    setAtNoMatch(null);
    setAtLoading(false);
  }, [props.sessionId, props.workspacePath, closeAtRangePicker]);

  /**
   * Loads the mentioned file once per path. A path that does not resolve simply
   * leaves the panel closed - `@user:1-2` in prose must not pop an empty panel -
   * and is remembered so the next digit does not refetch it.
   */
  const loadAtRangeFile = useCallback(
    async (pathRel: string) => {
      if (atRangeLoadedPathRef.current === pathRel) {
        return;
      }
      atRangeLoadedPathRef.current = pathRel;
      const gen = ++atRangeFetchGenRef.current;
      try {
        const sp = new URLSearchParams({ path_rel: pathRel });
        const scope = workspaceScope(props.sessionId, props.workspacePath);
        applyWorkspaceQuery(sp, scope);
        const res = await fetch(`/coddy/workspace/file?${sp.toString()}`, {
          headers: scope.headers,
        });
        if (!res.ok) {
          throw new Error(`HTTP ${res.status}`);
        }
        const body = (await res.json()) as {
          lines?: string[];
          total_lines?: number;
          truncated?: boolean;
        };
        if (gen !== atRangeFetchGenRef.current) {
          return;
        }
        setAtRangeFile({
          pathRel,
          lines: body.lines || [],
          totalLines: body.total_lines ?? (body.lines || []).length,
          truncated: body.truncated === true,
        });
      } catch {
        if (gen === atRangeFetchGenRef.current) {
          setAtRangeFile(null);
        }
      }
    },
    [props.sessionId, props.workspacePath],
  );

  const previousCanvasTarget = useRef<HTMLElement | null>(null);
  useLayoutEffect(() => {
    if (previousCanvasTarget.current !== canvasTarget) {
      previousCanvasTarget.current = canvasTarget;
      menu.close(false);
      dismissSlashAtPickers();
      setAtRangeSuppressed(null);
      setAtItems([]);
      setSlashItems([]);
      atItemsDraftRef.current = null;
      atRefreshNextRef.current = true;
      deferAtDraftPickerTicksRef.current = 0;
      compositionEndedAtRef.current = null;
      setContextPopoverOpen(false);
      setContextTipSuppressed(false);
      setGoalPopoverOpen(false);
      setQueueChoice(null);
      setMarkup(null);
      markupPendingRef.current = false;
      setDragOverCard(false);
      setAttachHint(null);
      if (attachHintTimerRef.current !== null) {
        window.clearTimeout(attachHintTimerRef.current);
        attachHintTimerRef.current = null;
      }
      setEnhancing(false);
      setEnhanceErr(null);
      preEnhanceRef.current = null;
      tokenCaretRef.current = null;
      pastedSeqRef.current = 0;
      suggestionTouch.current = {
        start: null,
        last: null,
        suppressMouseUntil: 0,
      };
    }
    const field = taRef.current;
    if (canvasTarget && field) {
      if (composerAutoFocusAllowed()) field.focus({ preventScroll: true });
      const end = field.value.length;
      field.setSelectionRange(end, end);
      field.scrollTop = field.scrollHeight;
      setCaretPos(end);
    }
    // The target, not a new snapshot of the same host, moves the footer.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [canvasTarget]);

  const enhancePrompt = useCallback(async () => {
    // Prompt improvement can rewrite a pick's literal, and undo only knows text.
    if (hasCanvasTokens || enhancing || props.generating) {
      return;
    }
    const field = taRef.current;
    const draft = props.value.trim();
    if (!draft) {
      return;
    }
    preEnhanceRef.current = props.value;
    setEnhancing(true);
    setEnhanceErr(null);
    try {
      const headers: Record<string, string> = {
        "Content-Type": "application/json",
      };
      const sessionID = (props.sessionId || "").trim();
      if (sessionID) {
        headers["X-Coddy-Session-ID"] = sessionID;
      }
      const response = await fetch("/coddy/enhance-prompt", {
        method: "POST",
        headers,
        body: JSON.stringify({ text: draft }),
      });
      if (taRef.current !== field) return;
      if (!response.ok) {
        setEnhanceErr(
          response.status === 503
            ? t("composer.enhanceNoModel")
            : t("composer.enhanceFailed"),
        );
        preEnhanceRef.current = null;
        return;
      }
      const body = (await response.json()) as { text?: string };
      if (taRef.current !== field) return;
      const enhanced = (body.text || "").trim();
      if (enhanced) {
        props.onChange(enhanced);
      } else {
        preEnhanceRef.current = null;
      }
    } catch {
      if (taRef.current === field) {
        preEnhanceRef.current = null;
        setEnhanceErr(t("composer.enhanceFailed"));
      }
    } finally {
      if (taRef.current === field) {
        setEnhancing(false);
        requestAnimationFrame(() => {
          if (taRef.current === field) field?.focus();
        });
      }
    }
  }, [
    hasCanvasTokens,
    enhancing,
    props.generating,
    props.value,
    props.sessionId,
    props.onChange,
    t,
  ]);

  const updateSlashMenu = useCallback(
    (value: string, caret: number) => {
      const draft = slashMenuDraftAtCaret(value, caret);
      if (!draft.open) {
        bumpSlashFetchGen();
        setSlashOpen(false);
        setSlashReplace(null);
        setSlashNoMatch(null);
        setSlashLoading(false);
        return;
      }
      if (slashNoMatch && draftExtendsFailedSlashPrefix(draft, slashNoMatch)) {
        bumpSlashFetchGen();
        setSlashOpen(false);
        setSlashReplace(null);
        setSlashLoading(false);
        return;
      }
      if (!slashOpen && commandItems === "failed") setCommandItems(null);
      if (!slashOpen || draft.prefix !== slashPrefix) {
        setSlashItems([]);
        setSlashHasMore(false);
      }
      setSlashOpen(true);
      setSlashReplace({ from: draft.slashIdx, to: draft.caret });
      setSlashPrefix(draft.prefix);
      slashFetchGenRef.current += 1;
      const gen = slashFetchGenRef.current;
      void (async () => {
        const el = taRef.current;
        const now = el
          ? slashMenuDraftAtCaret(
              el.value,
              el.selectionStart ?? el.value.length,
            )
          : null;
        if (
          gen !== slashFetchGenRef.current ||
          !now ||
          !now.open ||
          now.slashIdx !== draft.slashIdx ||
          now.prefix !== draft.prefix
        ) {
          return;
        }
        setSlashLoading(true);
        setSlashErr(null);
        try {
          const body = await fetchSlashPage(now.prefix, 1);
          if (gen !== slashFetchGenRef.current) {
            return;
          }
          const el2 = taRef.current;
          const after = el2
            ? slashMenuDraftAtCaret(
                el2.value,
                el2.selectionStart ?? el2.value.length,
              )
            : null;
          if (
            !after ||
            !after.open ||
            after.slashIdx !== now.slashIdx ||
            after.prefix !== now.prefix
          ) {
            return;
          }
          const rows = body.items || [];
          setSlashItems(rows);
          setSlashPage(1);
          setSlashHasMore(!!body.has_more);
          setSlashNoMatch(null);
        } catch (e) {
          if (gen !== slashFetchGenRef.current) {
            return;
          }
          setSlashErr(
            e instanceof Error ? e.message : t("composer.requestFailed"),
          );
          setSlashItems([]);
          setSlashHasMore(false);
          setSlashNoMatch(null);
        } finally {
          if (gen === slashFetchGenRef.current) {
            setSlashLoading(false);
          }
        }
      })();
    },
    [commandItems, fetchSlashPage, slashNoMatch, slashOpen, slashPrefix, t],
  );

  const updateAtMenu = useCallback(
    (value: string, caret: number) => {
      const draft = atMenuDraftAtCaret(value, caret);
      if (!draft.open) {
        bumpAtFetchGen();
        setAtOpen(false);
        setAtReplace(null);
        setAtNoMatch(null);
        setAtLoading(false);
        atRefreshNextRef.current = true;
        return;
      }
      if (atNoMatch && draftExtendsFailedAtPrefix(draft, atNoMatch)) {
        bumpAtFetchGen();
        setAtOpen(false);
        setAtReplace(null);
        setAtLoading(false);
        return;
      }
      setAtOpen(true);
      setAtReplace({ from: draft.atIdx, to: draft.caret });
      setAtPrefix(draft.prefix);

      // Recent picks lead an empty query, ahead of the scheme hints and the
      // top of the workspace the server offers for it.
      const recent =
        draft.prefix.trim() === ""
          ? readWorkspaceAtRecents(
              (props.sessionId || "").trim() ||
                WORKSPACE_AT_RECENTS_NO_SESSION_KEY,
            ).map(mentionRowFromRecent)
          : [];
      const draftKey = `${draft.atIdx}\u0000${draft.prefix}`;
      if (recent.length > 0) {
        setAtItems(recent);
        setAtTotal(recent.length);
        setAtActive(0);
        atItemsDraftRef.current = draftKey;
        atActiveInsertRef.current = recent[0]?.insert ?? null;
      }

      atFetchGenRef.current += 1;
      const gen = atFetchGenRef.current;
      const refresh = atRefreshNextRef.current;
      atRefreshNextRef.current = false;
      const run = async (attempt: number) => {
        const el = taRef.current;
        const now = el
          ? atMenuDraftAtCaret(el.value, el.selectionStart ?? el.value.length)
          : null;
        if (
          gen !== atFetchGenRef.current ||
          !now ||
          !now.open ||
          now.atIdx !== draft.atIdx ||
          now.prefix !== draft.prefix
        ) {
          return;
        }
        setAtLoading(true);
        setAtErr(null);
        try {
          const body = await fetchMentions(
            now.prefix.trimEnd(),
            refresh && attempt === 0,
          );
          if (gen !== atFetchGenRef.current) {
            return;
          }
          const el2 = taRef.current;
          const after = el2
            ? atMenuDraftAtCaret(
                el2.value,
                el2.selectionStart ?? el2.value.length,
              )
            : null;
          if (
            !after ||
            !after.open ||
            after.atIdx !== now.atIdx ||
            after.prefix !== now.prefix
          ) {
            return;
          }
          const rows = mergeMentionRows(recent, body.items || []);
          const kept =
            atItemsDraftRef.current === draftKey && atActiveInsertRef.current
              ? rows.findIndex((r) => r.insert === atActiveInsertRef.current)
              : -1;
          setAtItems(rows);
          setAtTotal(Math.max(body.total ?? rows.length, rows.length));
          setAtActive(kept >= 0 ? kept : 0);
          atItemsDraftRef.current = draftKey;
          if (rows.length === 0 && !body.indexing) {
            setAtNoMatch({ atIdx: after.atIdx, prefix: after.prefix });
          } else {
            setAtNoMatch(null);
          }
          // The workspace is still being indexed: ask again shortly rather
          // than leave the list empty until the next keystroke.
          if (body.indexing && attempt < 5) {
            window.setTimeout(() => void run(attempt + 1), 400);
          }
        } catch (e) {
          if (gen !== atFetchGenRef.current) {
            return;
          }
          setAtErr(
            e instanceof Error ? e.message : t("composer.requestFailed"),
          );
          setAtItems([]);
          setAtTotal(0);
          setAtNoMatch(null);
        } finally {
          if (gen === atFetchGenRef.current) {
            setAtLoading(false);
          }
        }
      };
      void run(0);
    },
    [fetchMentions, atNoMatch, props.sessionId, t],
  );

  const updatePickerMenus = useCallback(
    (value: string, caret: number) => {
      if (props.textOnly) return;
      let deferAtDraft = false;
      if (deferAtDraftPickerTicksRef.current > 0) {
        deferAtDraftPickerTicksRef.current -= 1;
        deferAtDraft = true;
      }
      // An option of a typed command is completed before anything else reads
      // the draft: a model id may hold characters the other pickers claim.
      const cd = commandArgDraftAtCaret(value, caret);
      if (cd.open) {
        bumpSlashFetchGen();
        setSlashOpen(false);
        setSlashReplace(null);
        setSlashNoMatch(null);
        setSlashLoading(false);
        bumpAtFetchGen();
        setAtOpen(false);
        setAtReplace(null);
        setAtNoMatch(null);
        setAtLoading(false);
        if (atRangeDraft.open) {
          closeAtRangePicker();
          setAtRangeSuppressed(null);
        }
        // The caret listeners call this on every key, arrows included: only a
        // draft that moved resets the highlight.
        setArgDraft((prev) => {
          if (
            prev.open &&
            prev.kind === cd.kind &&
            prev.from === cd.from &&
            prev.to === cd.to &&
            prev.prefix === cd.prefix
          ) {
            return prev;
          }
          return cd;
        });
        return;
      }
      setArgDraft((prev) => (prev.open ? { open: false } : prev));
      // A ":" after a mention closes the file picker (":" is no MENU_PATH_CHAR);
      // the range panel takes over from there.
      const rd = atRangeDraftAtCaret(value, caret);
      if (rd.open) {
        setAtRangeDraft(rd);
        if (
          atRangeSuppressed == null ||
          atRangeSuppressed.atIdx !== rd.atIdx ||
          atRangeSuppressed.path !== rd.path
        ) {
          void loadAtRangeFile(rd.path);
        }
        bumpSlashFetchGen();
        setSlashOpen(false);
        setSlashReplace(null);
        setSlashNoMatch(null);
        setSlashLoading(false);
        bumpAtFetchGen();
        setAtOpen(false);
        setAtReplace(null);
        setAtNoMatch(null);
        setAtLoading(false);
        return;
      }
      if (atRangeDraft.open) {
        closeAtRangePicker();
        setAtRangeSuppressed(null);
      }

      const ad = atMenuDraftAtCaret(value, caret);
      if (ad.open && !deferAtDraft) {
        bumpSlashFetchGen();
        setSlashOpen(false);
        setSlashReplace(null);
        setSlashNoMatch(null);
        setSlashLoading(false);
        updateAtMenu(value, caret);
        return;
      }
      bumpAtFetchGen();
      setAtOpen(false);
      setAtReplace(null);
      setAtNoMatch(null);
      setAtLoading(false);
      updateSlashMenu(value, caret);
    },
    [
      props.textOnly,
      updateAtMenu,
      updateSlashMenu,
      loadAtRangeFile,
      closeAtRangePicker,
      atRangeDraft.open,
      atRangeSuppressed,
    ],
  );

  /**
   * What the server said about the "@" tokens of the draft
   * (**`POST /coddy/mentions/check`**), keyed by the whole token: the mirror
   * chips a mention only when sending would attach it, over the part that
   * resolves, so a package in "npm install @google/genai" stays text.
   */
  const [mentionMarks, setMentionMarks] = useState<MentionMarks>(
    () => new Map(),
  );
  const mentionCheckGenRef = useRef(0);
  useEffect(() => {
    mentionCheckGenRef.current++;
    setMentionMarks(new Map());
  }, [props.sessionId, props.workspacePath, canvasTarget]);
  useEffect(() => {
    const text = props.value;
    const gen = ++mentionCheckGenRef.current;
    if (props.textOnly || !text.includes("@")) {
      return;
    }
    const timer = window.setTimeout(() => {
      const scope = workspaceScope(props.sessionId, props.workspacePath);
      const query = applyWorkspaceQuery(
        new URLSearchParams(),
        scope,
      ).toString();
      void fetch(`/coddy/mentions/check${query ? `?${query}` : ""}`, {
        method: "POST",
        headers: { "Content-Type": "application/json", ...scope.headers },
        body: JSON.stringify({ text }),
      })
        .then(async (res) => {
          if (!res.ok) {
            return;
          }
          const body = (await res.json()) as {
            mentions?: { token: string; typed?: string; kind?: string }[];
          };
          if (gen !== mentionCheckGenRef.current) {
            return;
          }
          const next = new Map<string, MentionMark>();
          for (const m of body.mentions || []) {
            next.set(m.token, { typed: m.typed ?? "", kind: m.kind ?? "" });
          }
          setMentionMarks(next);
        })
        .catch(() => {
          // The marks of the last check stay: a chip does not blink out
          // because one request failed.
        });
    }, MENTION_CHECK_DELAY_MS);
    return () => window.clearTimeout(timer);
  }, [
    props.value,
    props.sessionId,
    props.workspacePath,
    props.textOnly,
    canvasTarget,
  ]);

  const maskComposerText = !props.textOnly && props.value.length > 0;
  const codeFenceEditing = inMarkdownFenceBeforeCaret(props.value, caretPos);
  const composerSegments = useMemo(
    () =>
      segmentComposerMirrorSpans(
        props.value,
        caretPos,
        slashNoMatch,
        atNoMatch,
        props.knownSkillNames,
        mentionMarks,
      ),
    [
      props.value,
      caretPos,
      slashNoMatch,
      atNoMatch,
      props.knownSkillNames,
      mentionMarks,
    ],
  );

  const canvasTokens = host?.tokens;
  const mirrorSegments = useMemo(
    () =>
      canvasTokens?.length
        ? splitCanvasSegments(composerSegments, canvasTokens)
        : composerSegments,
    [composerSegments, canvasTokens],
  );

  const removeCanvasToken = (token: CanvasToken) => {
    if (!host) return;
    const next = removeToken(host.value, token);
    if (next.text === host.value) return;
    tokenCaretRef.current = next.caret;
    host.onHover(null);
    host.onChange(next.text, next.caret);
    composerBridge.draftChanged();
  };

  useLayoutEffect(() => {
    const el = taRef.current;
    if (!el) return;
    const caret = tokenCaretRef.current;
    if (caret !== null) {
      tokenCaretRef.current = null;
      el.focus({ preventScroll: true });
      el.setSelectionRange(caret, caret);
    }
    setCaretPos(el.selectionStart ?? el.value.length);
  }, [props.value, canvasTarget]);

  // The mirror scrolls itself rather than being moved by a transform: two
  // scroll containers snap a fractional offset (a zoomed page's scrollTop,
  // 214 CSS px at 125% is 267.5 device px) to the same device pixel, a
  // translated layer does not, and the lines then stand half a pixel apart.
  const syncMirrorScroll = useCallback(() => {
    const ta = taRef.current;
    const mirror = mirrorRef.current;
    if (ta && mirror) {
      mirror.scrollTop = ta.scrollTop;
    }
  }, []);

  const adjustMirrorToTextarea = useCallback(() => {
    const ta = taRef.current;
    const mirror = mirrorRef.current;
    const inner = mirrorInnerRef.current;
    if (!ta || !mirror || !inner) {
      return;
    }
    // The inline-block textarea leaves the stack a few pixels taller than
    // itself, and a mirror filling the stack showed the next line there
    // while the field had already clipped it. Its own height, to the
    // fraction (131.5px for five rows), keeps the two clipped alike.
    mirror.style.height = getComputedStyle(ta).height;
    // Room below the text so the mirror can always scroll as far as the
    // field does.
    inner.style.minHeight = `${ta.scrollHeight + mirror.clientHeight}px`;
    syncMirrorScroll();
  }, [syncMirrorScroll]);

  useLayoutEffect(() => {
    if (!maskComposerText) {
      return;
    }
    adjustMirrorToTextarea();
  }, [
    props.value,
    maskComposerText,
    props.isEmpty,
    canvasTarget,
    adjustMirrorToTextarea,
  ]);

  useEffect(() => {
    if (!maskComposerText) {
      return;
    }
    const ta = taRef.current;
    if (!ta) {
      return;
    }
    const ro = new ResizeObserver(() => adjustMirrorToTextarea());
    ro.observe(ta);
    // A page zoom or a window moved to a screen of another density lays the
    // text out again - a classic scrollbar keeps its device pixels, glyphs
    // are hinted for the new scale - without the field changing its size in
    // CSS pixels, which is all the observer reports. The textarea then
    // wraps and scrolls anew and the mirror has to follow it.
    window.addEventListener("resize", adjustMirrorToTextarea);
    let density: MediaQueryList | null = null;
    const onDensity = () => {
      adjustMirrorToTextarea();
      watchDensity();
    };
    const watchDensity = () => {
      density?.removeEventListener("change", onDensity);
      density =
        typeof window.matchMedia === "function"
          ? window.matchMedia(`(resolution: ${window.devicePixelRatio}dppx)`)
          : null;
      density?.addEventListener("change", onDensity);
    };
    watchDensity();
    return () => {
      ro.disconnect();
      window.removeEventListener("resize", adjustMirrorToTextarea);
      density?.removeEventListener("change", onDensity);
    };
  }, [maskComposerText, canvasTarget, adjustMirrorToTextarea]);

  function syncComposerScroll() {
    if (maskComposerText) {
      syncMirrorScroll();
    }
  }

  // A settings command whose value the composer already has a control for
  // goes to that control when the command is the whole draft: /model opens the
  // model menu, /reasoning (/effort) the level menu, /permissions the
  // permission menu, /agent, /plan and /ask switch the mode. The control
  // applies the value the way a click would (PATCH, mirrored by every tab).
  // Anything else - /think, a command in front of a message, --once - is
  // typed and sent, and the server takes it off the text.
  function settingsControlFor(name: string): (() => void) | null {
    const fromDraft = (
      kind: "llm" | "reasoning" | "permission" | "toolset",
      trigger: HTMLButtonElement | null,
    ) =>
      trigger
        ? () => menu.toggle(kind, trigger, taRef.current ?? trigger)
        : null;
    switch (name) {
      case "model":
        return fromDraft("llm", llmChipRef.current);
      case "reasoning":
      case "effort":
        return fromDraft("reasoning", reasoningChipRef.current);
      case "permissions":
        return fromDraft("permission", permissionChipRef.current);
      case "toolset":
        return fromDraft("toolset", toolsetChipRef.current);
      case "agent":
      case "plan":
      case "ask":
        return props.modes.includes(name)
          ? () => props.onModeChange(name)
          : null;
    }
    return null;
  }

  const applySlashChoice = (name: string) => {
    if (!slashReplace) {
      return;
    }
    const { from, to } = slashReplace;
    const around = (props.value.slice(0, from) + props.value.slice(to)).trim();
    const control = around === "" ? settingsControlFor(name) : null;
    if (control) {
      props.onChange("");
      setSlashOpen(false);
      setSlashReplace(null);
      setSlashNoMatch(null);
      bumpSlashFetchGen();
      setSlashLoading(false);
      control();
      return;
    }
    const after = props.value.slice(to);
    // Exactly one separator between the chosen name and what follows the
    // caret: when the draft already carries whitespace there, the inserted
    // name takes no trailing space of its own and the caret lands before
    // that whitespace.
    const trailingSpace = /^\s/.test(after) ? "" : " ";
    const insert = `/${name}${trailingSpace}`;
    const next = props.value.slice(0, from) + insert + after;
    props.onChange(next);
    setSlashOpen(false);
    setSlashReplace(null);
    setSlashNoMatch(null);
    bumpSlashFetchGen();
    setSlashLoading(false);
    setAtOpen(false);
    setAtReplace(null);
    setAtNoMatch(null);
    bumpAtFetchGen();
    onCurrentTextareaFrame((el) => {
      const pos = from + insert.length;
      el.focus();
      el.setSelectionRange(pos, pos);
    });
  };

  const applyAtChoice = (row: MentionRow) => {
    if (!atReplace) {
      return;
    }
    const { from, to } = atReplace;
    // A folder or a scheme hint is a step, not a finished mention: no space,
    // and the picker stays open on what it now holds.
    const { text: next, caret: pos } = applyMentionRow(
      props.value,
      from,
      to,
      row,
    );
    props.onChange(next);
    if (!row.continue && row.kind !== "scheme") {
      // A row the server offered names something: chip it now rather than
      // after the next check.
      setMentionMarks((prev) =>
        new Map(prev).set(row.insert, { typed: row.insert, kind: row.kind }),
      );
    }
    const recentKind = recentKindOf(row);
    if (recentKind) {
      recordWorkspaceAtRecent(
        (props.sessionId || "").trim() || WORKSPACE_AT_RECENTS_NO_SESSION_KEY,
        { path_rel: row.label, kind: recentKind },
      );
    }
    if (row.continue) {
      deferAtDraftPickerTicksRef.current = 0;
      bumpAtFetchGen();
      onCurrentTextareaFrame((el) => {
        el.focus();
        el.setSelectionRange(pos, pos);
        updatePickerMenus(next, pos);
      });
      return;
    }
    deferAtDraftPickerTicksRef.current = 2;
    setAtOpen(false);
    setAtReplace(null);
    setAtNoMatch(null);
    bumpAtFetchGen();
    atRefreshNextRef.current = true;
    setSlashOpen(false);
    setSlashReplace(null);
    setSlashNoMatch(null);
    bumpSlashFetchGen();
    setSlashLoading(false);
    onCurrentTextareaFrame((el) => {
      el.focus();
      el.setSelectionRange(pos, pos);
    });
  };

  /**
   * Writes a line range picked in the panel back into the composer text, then
   * re-derives the draft so the next drag step measures against the new suffix.
   */
  const applyAtRangeSelection = useCallback(
    (startLine: number, endLine: number) => {
      if (!atRangeDraft.open) {
        return;
      }
      const next = replaceAtRangeSuffix(
        props.value,
        atRangeDraft,
        startLine,
        endLine,
      );
      props.onChange(next.text);
      setAtRangeDraft(atRangeDraftAtCaret(next.text, next.caret));
      onCurrentTextareaFrame((el) => {
        el.focus();
        el.setSelectionRange(next.caret, next.caret);
      });
    },
    [atRangeDraft, props.value, props.onChange, onCurrentTextareaFrame],
  );

  // A drag may end anywhere, so the anchor is cleared from the window, not the row.
  useEffect(() => {
    if (!atRangeOpen) {
      return;
    }
    const onUp = () => {
      atRangeDragAnchorRef.current = null;
    };
    window.addEventListener("mouseup", onUp);
    return () => window.removeEventListener("mouseup", onUp);
  }, [atRangeOpen]);

  const atRangeHighlightStart = atRangeHighlight?.start ?? 0;
  const atRangeHighlightEnd = atRangeHighlight?.end ?? 0;
  // Keep the typed range in view: digits can point far outside the shown window.
  // Start first, then end, so a range that fits shows from its top while a longer
  // one settles on the edge the user is still typing.
  useEffect(() => {
    if (!atRangeOpen || atRangeHighlightStart < 1) {
      return;
    }
    const host = atRangeListRef.current;
    if (!host) {
      return;
    }
    for (const line of [atRangeHighlightStart, atRangeHighlightEnd]) {
      const row = host.querySelector(`[data-line="${line}"]`);
      if (
        row instanceof HTMLElement &&
        typeof row.scrollIntoView === "function"
      ) {
        row.scrollIntoView({ block: "nearest" });
      }
    }
  }, [atRangeOpen, atRangeHighlightStart, atRangeHighlightEnd]);

  const loadMoreSlash = () => {
    if (!slashOpen || slashLoading || !slashHasMore) {
      return;
    }
    const gen = slashFetchGenRef.current;
    void (async () => {
      setSlashLoading(true);
      setSlashErr(null);
      try {
        const nextPage = slashPage + 1;
        const body = await fetchSlashPage(slashPrefix, nextPage);
        if (gen !== slashFetchGenRef.current) return;
        const more = body.items || [];
        setSlashItems((prev) => [...prev, ...more]);
        if (more.length > 0) {
          setSlashNoMatch(null);
        }
        setSlashPage(nextPage);
        setSlashHasMore(!!body.has_more);
      } catch (e) {
        if (gen !== slashFetchGenRef.current) return;
        setSlashErr(
          e instanceof Error ? e.message : t("composer.requestFailed"),
        );
      } finally {
        if (gen === slashFetchGenRef.current) setSlashLoading(false);
      }
    })();
  };

  // One order for everything the menu does with the list - the rows, the
  // groups and the row Enter picks - so what is picked is what is seen first.
  const llmList = useMemo(
    () => orderLlmModels(props.llmModels ?? []),
    [props.llmModels],
  );
  const showLlm = llmList.length > 0;
  const llmVal = (props.llmModel || "").trim();
  // Filter input appears once the backend list is long; vendor grouping kicks
  // in whenever more than one vendor is configured. See llmModelMenu.ts.
  const llmShowFilter = shouldShowLlmFilter(llmList.length);
  const llmFiltered = useMemo(
    () => filterLlmModels(llmList, llmQuery),
    [llmList, llmQuery],
  );
  const llmGrouped = shouldGroupLlmModels(llmList);
  const llmGroups = useMemo(
    () => groupLlmModelsByVendor(llmFiltered),
    [llmFiltered],
  );
  const modelName = (id: string) => displayLlmId(id, t("composer.model"));
  function distinctModelName(id: string) {
    const name = modelName(id);
    return llmList.some((other) => other !== id && modelName(other) === name) &&
      id !== name
      ? `${name} (${id})`
      : name;
  }
  function renderLlmItem(mid: string) {
    return (
      <button
        key={mid}
        type="button"
        {...choiceProps(mid === llmVal, llmShowFilter)}
        aria-label={distinctModelName(mid)}
        title={mid}
        onClick={() => {
          props.onLlmModelChange?.(mid);
          closeMenu();
        }}
      >
        {modelName(mid)}
      </button>
    );
  }

  const reasoningLevels = props.llmReasoningLevels ?? [];
  const showReasoning =
    reasoningLevels.length > 0 &&
    (!!props.onLlmReasoningChange || !!props.textOnly);
  const reasoningVal = (props.llmReasoning || "").trim();
  function displayReasoning(
    level: string,
    context: "choice" | "override" = "choice",
  ): string {
    if (level === "persistent") return "∞ Persistent";
    if (context === "override") return level;
    return level.slice(0, 1).toUpperCase() + level.slice(1);
  }
  const reasoningLabel = reasoningVal
    ? displayReasoning(reasoningVal)
    : t("composer.reasoning");

  function displayMode(id: string): string {
    const m = id || "agent";
    if (m === "plan") {
      return t("composer.modePlan");
    }
    if (m === "agent") {
      return t("composer.modeAgent");
    }
    if (m === "ask") {
      return t("composer.modeAsk");
    }
    const i = m.lastIndexOf("/");
    if (i >= 0 && i < m.length - 1) {
      return m.slice(i + 1);
    }
    return m;
  }
  const modeLabel = displayMode(props.mode || "agent");
  const permissionVal = (props.permissionMode || "ask").trim();
  function displayPermission(id: string): string {
    if (id === "bypass") {
      return t("composer.permissionBypass");
    }
    if (id === "accept_edits") {
      return t("composer.permissionAcceptEdits");
    }
    return t("composer.permissionAsk");
  }
  function permissionHint(id: string): string {
    if (id === "bypass") {
      return t("composer.permissionBypassHint");
    }
    if (id === "accept_edits") {
      return t("composer.permissionAcceptEditsHint");
    }
    return t("composer.permissionAskHint");
  }
  // One line per override: the value and the turns it lasts.
  // "default" is no preset: every tool the mode offers.
  function displayToolset(name: string): string {
    return name === "default" ? t("composer.toolsetDefault") : name;
  }
  const overrideLines = (props.settingsOverrides ?? []).map((o) => {
    const value =
      o.setting === "reasoning"
        ? displayReasoning(o.value, "override")
        : o.value;
    if (o.active) {
      return o.turnsLeft > 0
        ? t("composer.overrideThisTurnMore", { value, count: o.turnsLeft })
        : t("composer.overrideThisTurn", { value });
    }
    return tp("composer.overrideNextTurns", o.turnsLeft, { value });
  });
  const llmLabel = llmVal
    ? displayLlmId(llmVal, t("composer.model"))
    : t("composer.model");
  // The goal mark: the target in the status's tone, on the plate over the
  // card left of git's count, only while the session has a goal. The status
  // and the objective are in its tip and its menu, so it carries no words.
  const goal = props.goalActions ? (props.goal ?? null) : null;
  const goalStatusWord = goal ? t(goalStatusKey(goal.status)) : "";
  const goalMark = goal ? (
    // The tone class on the host too: the tip is the button's sibling and
    // reads the same --goal-tone.
    <div
      className={`composer-goal-tip-host goal-tone-${goalTone(goal.status)}`}
    >
      <button
        type="button"
        ref={goalChipRef}
        className={`composer-goal goal-tone-${goalTone(goal.status)}`}
        data-testid="composer-goal"
        data-goal-status={goal.status}
        aria-haspopup="dialog"
        aria-expanded={goalPopoverOpen}
        aria-label={t("goal.chipLabel", { status: goalStatusWord })}
        onClick={() => setGoalPopoverOpen((open) => !open)}
      >
        <TargetIcon className="composer-goal-icon" size={15} />
      </button>
      {!goalPopoverOpen ? (
        <span
          className="rail-tip composer-goal-tip"
          role="tooltip"
          data-testid="composer-goal-tip"
        >
          <span className="composer-goal-tip-status">
            {t("goal.chipLabel", { status: goalStatusWord })}
          </span>
          <span className="composer-goal-tip-objective">
            {goal.objective.length > 200
              ? `${goal.objective.slice(0, 200)}…`
              : goal.objective}
          </span>
        </span>
      ) : null}
    </div>
  ) : null;
  const contextIdle = props.contextIdle === true;
  const maxCtx =
    typeof props.maxContextTokens === "number" && props.maxContextTokens > 0
      ? props.maxContextTokens
      : 128000;
  const pctRaw =
    props.contextBreakdown != null
      ? contextUsagePercent(maxCtx, props.contextBreakdown)
      : typeof props.contextPct === "number"
        ? props.contextPct
        : null;
  const pct = contextIdle ? null : pctRaw;
  const pct01 = contextIdle
    ? 0
    : clamp01(typeof pct === "number" ? pct / 100 : 0);
  // On narrow/mobile shells the mode/model/reasoning menus render as a
  // full-width bottom sheet (same family as the slash/at picker sheet) instead
  // of a cramped anchored dropdown.
  const menuUseSheet = isMobileShell;

  // Catalog lists can extend past the bottom of the new-chat screen. Measure
  // the actual rows before paint and scroll if neither side can fit them.
  const reasoningAnchor =
    !menuUseSheet && menuOpen === "reasoning" ? menuAnchorRect : undefined;
  const [reasoningHeight, setReasoningHeight] = useState(0);
  useLayoutEffect(() => {
    const panel = menu.panel.current;
    if (reasoningAnchor && panel) {
      setReasoningHeight(
        panel.scrollHeight + panel.offsetHeight - panel.clientHeight,
      );
    }
  }, [menu.panel, reasoningAnchor, reasoningLevels.length]);
  // Leave 8px by the trigger and another 8px at the viewport edge.
  const above = reasoningAnchor ? reasoningAnchor.top - 16 : 0;
  const below = reasoningAnchor
    ? window.innerHeight - reasoningAnchor.bottom - 16
    : 0;
  const opensUp = !props.isEmpty || (above > below && reasoningHeight > below);
  const modeMenuDirClass = opensUp ? "opens-up" : "opens-down";

  // Escape closes the slash, @, range and argument pickers wherever the focus
  // is: a tap on the sheet's title, or Telegram Web's Back, leaves it on body.
  useEscapeCloses(pickerOpen, dismissSlashAtPickers);

  const closeCanvasComposer = host?.onClose;
  useEffect(() => {
    if (!closeCanvasComposer) return;
    const onKey = (event: KeyboardEvent) => {
      if (!isUnclaimedEscape(event)) return;
      event.preventDefault();
      closeCanvasComposer();
    };
    // Menus claim Escape in document capture. Run after the focused element
    // but before Files hears the same key in document bubble.
    const root = document.documentElement;
    root.addEventListener("keydown", onKey);
    return () => root.removeEventListener("keydown", onKey);
  }, [closeCanvasComposer]);

  const selectorName = (setting: string, value: string) =>
    setting === value
      ? setting
      : t("composer.selectorName", { setting, value });
  const menuLabel = {
    mode: t("composer.mode"),
    llm: t("composer.model"),
    reasoning: t("composer.reasoningLevel"),
    permission: t("composer.permission"),
    toolset: t("composer.toolset"),
    service_tier: t("composer.serviceTier"),
  };
  const tierLabel = props.serviceTierControl
    ? t(serviceTierLabelKey(props.serviceTierControl.value))
    : "";
  // One line, because the ring opens a popover with everything: how much of
  // the window is used and the two numbers that say it, "20.1% · 201k / 1M".
  // The five lines it used to be repeated the popover badly - input, output
  // and total of a window nobody reads at a glance. `used` is the count the
  // ring fills by, not the cumulative token usage of the whole session.
  const usedCtxTokens =
    props.contextBreakdown != null
      ? contextUsedTokens(props.contextBreakdown)
      : typeof pct === "number"
        ? Math.round((pct / 100) * maxCtx)
        : null;
  const tip = contextIdle
    ? t("composer.contextTipIdle")
    : usedCtxTokens === null
      ? t("composer.contextTipUnknown", { max: formatTurnTokens(maxCtx) })
      : t("composer.contextTipShort", {
          percent: typeof pct === "number" ? pct.toFixed(1) : "0.0",
          used: formatTurnTokens(usedCtxTokens),
          max: formatTurnTokens(maxCtx),
        });

  const commandMatches = useMemo(
    () => (slashOpen ? filterCommandRows(allCommandItems, slashPrefix) : []),
    [slashOpen, allCommandItems, slashPrefix],
  );
  // Flat, render-ordered list of selectable rows (skills first, then commands),
  // used for arrow-key navigation. The highlighted index is clamped to it.
  const slashRows = useMemo(
    () => [...slashItems, ...commandMatches],
    [slashItems, commandMatches],
  );
  // Only remember a miss once both catalogs have answered for this draft.
  useEffect(() => {
    if (
      !slashOpen ||
      !slashReplace ||
      slashLoading ||
      slashErr ||
      commandItems === null ||
      slashRows.length
    )
      return;
    if (commandItems !== "failed") {
      setSlashNoMatch({ slashIdx: slashReplace.from, prefix: slashPrefix });
    }
    setSlashOpen(false);
    setSlashReplace(null);
  }, [
    slashOpen,
    slashReplace,
    slashLoading,
    slashErr,
    commandItems,
    slashRows.length,
    slashPrefix,
  ]);
  const slashActiveIdx = slashRows.length
    ? Math.min(Math.max(slashActive, 0), slashRows.length - 1)
    : 0;
  // Reset the highlight to the first row whenever the query changes or the menu
  // (re)opens, so "first row selected by default" always holds.
  useEffect(() => {
    setSlashActive(0);
  }, [slashPrefix, slashOpen]);
  useEffect(() => {
    if (!slashOpen) return;
    const scroll = slashScrollRef.current;
    const row = scroll?.querySelector<HTMLElement>(
      '[role="option"][aria-selected="true"]',
    );
    if (!scroll || !row) return;
    const bounds = scroll.getBoundingClientRect();
    const rowBounds = row.getBoundingClientRect();
    if (rowBounds.top < bounds.top) {
      scroll.scrollTop += rowBounds.top - bounds.top;
    } else if (rowBounds.bottom > bounds.bottom) {
      scroll.scrollTop += rowBounds.bottom - bounds.bottom;
    }
  }, [slashActiveIdx, slashOpen, slashRows.length]);
  // A draft emptied from outside - sent, queued, or run as a browser command -
  // fires no change event on the textarea, so the pickers would keep the menu
  // opened on the old draft over the empty composer. Nothing is left to
  // complete, so they close.
  useEffect(() => {
    if (props.value === "" && pickerOpen) {
      dismissSlashAtPickers();
    }
    // Only the draft moving matters: the pickers opening on a non-empty draft
    // must not re-run this.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [props.value]);
  // Hide the Skills group when only built-in commands match, so a lone command
  // does not sit under an empty "Skills" header.
  const showSkillsSection =
    slashLoading ||
    !!slashErr ||
    slashItems.length > 0 ||
    commandMatches.length === 0;

  const slashMenuChrome = (
    <>
      <div className="slash-menu-surface" aria-hidden />
      <div
        className="slash-menu-scroll"
        ref={slashScrollRef}
        style={{ maxHeight: pickerFloatRect?.maxH }}
      >
        {showSkillsSection ? (
          <>
            <div className="slash-menu-title">{t("composer.skillsTitle")}</div>
            {slashLoading && slashItems.length === 0 ? (
              <div className="slash-muted">{t("composer.loading")}</div>
            ) : null}
            {slashErr ? <div className="slash-err">{slashErr}</div> : null}
            {!slashLoading && slashItems.length === 0 && !slashErr ? (
              <div className="slash-muted">
                {t("composer.noMatchingSkills")}
              </div>
            ) : null}
            <ul className="slash-rows">
              {slashItems.map((row, idx) => (
                <li key={row.name}>
                  <button
                    type="button"
                    role="option"
                    aria-selected={idx === slashActiveIdx}
                    className={`slash-row-btn${idx === slashActiveIdx ? " is-active" : ""}`}
                    data-testid={`slash-command-row-${row.name}`}
                    onMouseMove={(e) => {
                      if (pickerPointerMoved(e)) setSlashActive(idx);
                    }}
                    onMouseDown={(e) => {
                      e.preventDefault();
                      applySlashChoice(row.name);
                    }}
                  >
                    <span className="slash-row-line">
                      <span className="slash-row-name">/{row.name}</span>
                      {row.description ? (
                        <>
                          {" "}
                          <span className="slash-row-desc">
                            {row.description}
                          </span>
                        </>
                      ) : null}
                    </span>
                  </button>
                </li>
              ))}
            </ul>
            {slashHasMore ? (
              <button
                type="button"
                className="slash-load-more"
                disabled={slashLoading}
                data-testid="slash-command-more"
                onMouseDown={(e) => e.preventDefault()}
                onClick={() => loadMoreSlash()}
              >
                {slashLoading ? t("composer.loading") : t("composer.more")}
              </button>
            ) : null}
          </>
        ) : null}
        {commandMatches.length > 0 ? (
          <>
            <div className="slash-menu-title">
              {t("composer.commandsTitle")}
            </div>
            <ul className="slash-rows">
              {commandMatches.map((row, idx) => {
                const gidx = slashItems.length + idx;
                return (
                  <li key={`cmd-${row.name}`}>
                    <button
                      type="button"
                      role="option"
                      aria-selected={gidx === slashActiveIdx}
                      className={`slash-row-btn${gidx === slashActiveIdx ? " is-active" : ""}`}
                      data-testid={`command-row-${row.name}`}
                      onMouseMove={(e) => {
                        if (pickerPointerMoved(e)) setSlashActive(gidx);
                      }}
                      onMouseDown={(e) => {
                        e.preventDefault();
                        applySlashChoice(row.name);
                      }}
                    >
                      <span className="slash-row-line">
                        <span className="slash-row-name">/{row.name}</span>
                        {row.hint ? (
                          <>
                            {" "}
                            <span className="slash-row-hint">{row.hint}</span>
                          </>
                        ) : null}
                        {row.description ? (
                          <>
                            {" "}
                            <span className="slash-row-desc">
                              {row.description}
                            </span>
                          </>
                        ) : null}
                      </span>
                    </button>
                  </li>
                );
              })}
            </ul>
          </>
        ) : null}
      </div>
    </>
  );

  const atActiveIdx = atItems.length
    ? Math.min(Math.max(atActive, 0), atItems.length - 1)
    : 0;
  atActiveInsertRef.current = atItems[atActiveIdx]?.insert ?? null;
  // Arrow keys move the highlight; keep it in view inside the scrolling list.
  useEffect(() => {
    const row = atListRef.current?.querySelector<HTMLElement>(
      `[data-at-idx="${atActiveIdx}"]`,
    );
    if (row && typeof row.scrollIntoView === "function") {
      row.scrollIntoView({ block: "nearest" });
    }
  }, [atActiveIdx, atOpen]);

  // A draft that moved starts from the first row again.
  useEffect(() => {
    setArgActive(0);
  }, [argDraft]);
  useEffect(() => {
    const row = argListRef.current?.querySelector<HTMLElement>(
      `[data-arg-idx="${argActiveIdx}"]`,
    );
    if (row && typeof row.scrollIntoView === "function") {
      row.scrollIntoView({ block: "nearest" });
    }
  }, [argActiveIdx, argOpen]);

  /** Put the picked option name or model id into the draft. */
  function applyArgChoice(value: string) {
    if (!argDraft.open) {
      return;
    }
    const { next, pos } = applyCommandArg(
      props.value,
      argDraft.from,
      argDraft.to,
      value,
    );
    props.onChange(next);
    setArgDraft({ open: false });
    onCurrentTextareaFrame((el) => {
      el.focus();
      el.setSelectionRange(pos, pos);
      // After `--model ` the list of models opens at once; after a model the
      // caret is in the instructions and nothing does.
      updatePickerMenus(next, pos);
    });
  }

  const mentionKindLabel = (kind: string): string => {
    switch (kind) {
      case "directory":
        return t("composer.mentionKindDirectory");
      case "session":
        return t("composer.mentionKindSession");
      case "rule":
        return t("composer.mentionKindRule");
      case "agent":
        return t("composer.mentionKindAgent");
      case "plan":
        return t("composer.mentionKindPlan");
      case "scheme":
        return t("composer.mentionKindScheme");
      case "doc":
        return t("composer.mentionKindDoc");
      default:
        return t("composer.mentionKindFile");
    }
  };
  /**
   * The dimmer second part of a row. A path's label already is the whole path,
   * so it has none; a scheme hint's is ours to word; the rest (a session's id
   * and date, a rule's description) comes from the server.
   */
  const mentionRowDetail = (row: MentionRow): string => {
    if (row.kind === "file" || row.kind === "directory") {
      return "";
    }
    if (row.kind === "scheme") {
      switch (row.label) {
        case "session:":
          return t("composer.mentionSchemeSession");
        case "rule:":
          return t("composer.mentionSchemeRule");
        case "agent:":
          return t("composer.mentionSchemeAgent");
        case "coddy:":
          return t("composer.mentionSchemeCoddy");
      }
    }
    return row.detail ?? "";
  };

  const atMenuChrome = (
    <>
      <div className="slash-menu-surface" aria-hidden />
      <div
        className="slash-menu-scroll"
        style={{ maxHeight: pickerFloatRect?.maxH }}
      >
        <div className="slash-menu-title mention-title">
          {t("composer.workspaceFilesTitle")}
          {atTotal > atItems.length ? (
            // In the title, not under the rows: the list scrolls, and a cut
            // it only admits at its end is one the reader never sees.
            <span className="mention-more" data-testid="mention-more">
              {t("composer.mentionMore", {
                shown: atItems.length,
                total: atTotal,
              })}
            </span>
          ) : null}
        </div>
        {atLoading && atItems.length === 0 ? (
          <div className="slash-muted">{t("composer.loading")}</div>
        ) : null}
        {atErr ? <div className="slash-err">{atErr}</div> : null}
        {!atLoading && atItems.length === 0 && !atErr ? (
          <div className="slash-muted">
            {atPrefix.trim() === ""
              ? t("composer.typeAfterAt")
              : t("composer.noFiles")}
          </div>
        ) : null}
        <ul className="slash-rows" ref={atListRef}>
          {atItems.map((row, idx) => {
            const detail = mentionRowDetail(row);
            return (
              <li key={`${row.kind}:${row.insert}`}>
                <button
                  type="button"
                  role="option"
                  aria-selected={idx === atActiveIdx}
                  className={`slash-row-btn mention-row${idx === atActiveIdx ? " is-active" : ""}`}
                  data-at-idx={idx}
                  data-testid={`mention-row-${row.kind}-${row.label.replace(/[^a-zA-Z0-9_-]+/g, "_")}`}
                  onMouseMove={(e) => {
                    if (pickerPointerMoved(e)) setAtActive(idx);
                  }}
                  onMouseDown={(e) => {
                    e.preventDefault();
                    applyAtChoice(row);
                  }}
                >
                  <span className="slash-row-line">
                    <span className={`mention-kind mention-kind--${row.kind}`}>
                      {mentionKindLabel(row.kind)}
                    </span>
                    <span className="slash-row-name">
                      {row.kind === "scheme" ? `@${row.label}` : row.label}
                    </span>
                    {detail ? (
                      <>
                        {" "}
                        <span className="slash-row-desc">{detail}</span>
                      </>
                    ) : null}
                  </span>
                </button>
              </li>
            );
          })}
        </ul>
        {atItems.some((row) => row.kind === "file") ? (
          <div className="slash-muted at-range-menu-hint">
            {t("composer.atRangeMenuHint")}
          </div>
        ) : null}
      </div>
    </>
  );

  const argIsFlag = argDraft.open && argDraft.kind === "flag";
  const argMenuChrome = (
    <>
      <div className="slash-menu-surface" aria-hidden />
      <div
        className="slash-menu-scroll"
        style={{ maxHeight: pickerFloatRect?.maxH }}
      >
        <div className="slash-menu-title">
          {argIsFlag
            ? t("composer.commandArgOptionsTitle")
            : argDraft.open && argDraft.kind === "reasoning"
              ? argDraft.command === "/goal"
                ? t("composer.commandArgReasoningTitle")
                : t("composer.commandArgSummaryReasoningTitle")
              : argDraft.open && argDraft.command === "/goal"
                ? t("composer.commandArgGoalModelsTitle")
                : t("composer.commandArgModelsTitle")}
        </div>
        {argItems.length === 0 ? (
          <div className="slash-muted">
            {t("composer.noModelsMatch", {
              query: argDraft.open ? argDraft.prefix : "",
            })}
          </div>
        ) : null}
        <ul className="slash-rows" ref={argListRef}>
          {argItems.map((value, idx) => {
            // A model row is its full id, which already names the vendor.
            const detail = !argIsFlag
              ? ""
              : value === "--reasoning"
                ? argDraft.open && argDraft.command === "/goal"
                  ? t("composer.commandArgReasoningFlagDesc")
                  : t("composer.commandArgSummaryReasoningFlagDesc")
                : argDraft.open && argDraft.command === "/goal"
                  ? t("composer.commandArgGoalModelFlagDesc")
                  : t("composer.commandArgModelFlagDesc");
            return (
              <li key={value}>
                <button
                  type="button"
                  role="option"
                  aria-selected={idx === argActiveIdx}
                  className={`slash-row-btn${idx === argActiveIdx ? " is-active" : ""}`}
                  data-arg-idx={idx}
                  data-testid={`command-arg-row-${value.replace(/[^a-zA-Z0-9_-]+/g, "_")}`}
                  onMouseMove={(e) => {
                    if (pickerPointerMoved(e)) setArgActive(idx);
                  }}
                  onMouseDown={(e) => {
                    e.preventDefault();
                    applyArgChoice(value);
                  }}
                >
                  <span className="slash-row-line">
                    <span className="slash-row-name">{value}</span>
                    {detail ? (
                      <>
                        {" "}
                        <span className="slash-row-desc">{detail}</span>
                      </>
                    ) : null}
                  </span>
                </button>
              </li>
            );
          })}
        </ul>
      </div>
    </>
  );

  const atRangeChrome = (
    <>
      <div className="slash-menu-surface" aria-hidden />
      <div
        className="slash-menu-scroll"
        style={{ maxHeight: pickerFloatRect?.maxH }}
      >
        <div className="slash-menu-title">
          {t("composer.atRangeTitle")}
          <span className="at-range-title-path">{atRangeFile?.pathRel}</span>
          {atRangeHighlight ? (
            <span
              className="at-range-title-range"
              data-testid="at-range-current"
            >
              {atRangeHighlight.start}-{atRangeHighlight.end}
            </span>
          ) : null}
        </div>
        <div className="slash-muted at-range-hint">
          {isMobileShell
            ? t("composer.atRangeHintMobile")
            : t("composer.atRangeHint")}
        </div>
        <div
          className="at-range-lines"
          data-testid="at-range-lines"
          ref={atRangeListRef}
        >
          {(atRangeFile?.lines ?? []).map((line, idx) => {
            const no = idx + 1;
            const selected =
              atRangeHighlight != null &&
              no >= atRangeHighlight.start &&
              no <= atRangeHighlight.end;
            const cls = `at-range-line${selected ? " at-range-line--sel" : ""}`;
            const body = (
              <>
                <span className="at-range-line-no">{no}</span>
                <span className="at-range-line-code">
                  {line === "" ? " " : line}
                </span>
              </>
            );
            // Mobile shells have no mouse to select with: rows are display only
            // and the range is typed as digits.
            return isMobileShell ? (
              <div key={no} className={cls} data-line={no}>
                {body}
              </div>
            ) : (
              <button
                key={no}
                type="button"
                className={cls}
                data-line={no}
                data-testid={`at-range-line-${no}`}
                aria-pressed={selected}
                onMouseDown={(e) => {
                  // Never take focus from the textarea - it holds the draft.
                  e.preventDefault();
                  atRangeDragAnchorRef.current = no;
                  applyAtRangeSelection(no, no);
                }}
                onMouseEnter={() => {
                  const anchor = atRangeDragAnchorRef.current;
                  if (anchor != null) {
                    applyAtRangeSelection(anchor, no);
                  }
                }}
              >
                {body}
              </button>
            );
          })}
        </div>
        {atRangeFile?.truncated ? (
          <div className="slash-muted">
            {t("composer.atRangeTruncated", {
              shown: atRangeFile.lines.length,
              total: atRangeFile.totalLines,
            })}
          </div>
        ) : null}
      </div>
    </>
  );

  const pickerChrome = argOpen
    ? argMenuChrome
    : atRangeOpen
      ? atRangeChrome
      : atOpen
        ? atMenuChrome
        : slashMenuChrome;
  const pickerTestId = argOpen
    ? "command-arg-menu"
    : atRangeOpen
      ? "at-range-picker"
      : atOpen
        ? "workspace-files-menu"
        : "slash-command-menu";
  const pickerAriaLabel = argOpen
    ? t("composer.commandArgAriaLabel")
    : atRangeOpen
      ? t("composer.atRangeAriaLabel")
      : atOpen
        ? t("composer.workspaceFilesAriaLabel")
        : t("composer.slashCommandsAriaLabel");
  const pickerRole = atRangeOpen ? "group" : "listbox";

  // The plate over the card: the one a running chat hands in (cardTop), with
  // the goal mark on it, or, before the chat starts, the folder, branch and
  // worktree as picks on it.
  const plate: ReactNode =
    typeof props.cardTop === "function"
      ? props.cardTop(goalMark)
      : (props.cardTop ??
        (props.workspaceCtx &&
        props.onWorkspacePickFolder &&
        !props.workspaceLocked ? (
          <WorkspaceBar
            context={props.workspaceCtx}
            groupControl={props.workspaceGroupControl}
            pick={{
              worktreePref: props.worktreePref ?? false,
              onPickFolder: props.onWorkspacePickFolder,
              onPickBranch: props.onWorkspacePickBranch ?? (() => {}),
              onCreateBranch: props.onWorkspaceCreateBranch,
              onWorktreeToggle: props.onWorktreeToggle ?? (() => {}),
              onRefreshBranches: props.onWorkspaceRefreshBranches,
              opensUp: !props.isEmpty,
            }}
          />
        ) : null));

  const sendControlTitle = queueArmed
    ? t("composer.queueSend")
    : props.generating
      ? t("composer.stopGeneration")
      : props.editingMessage
        ? t("composer.sendEdit")
        : t("composer.send");
  const declaredComposerControls: ComposerHostControlDescriptor[] = [
    ...(props.llmModelMultimodal || props.childAttachments
      ? [
          {
            id: "attach",
            key: "host/attach",
            placement: "tabs" as const,
            title: t("composer.attachFile"),
          },
        ]
      : []),
    {
      id: "mode",
      key: "host/mode",
      placement: "tabs",
      title: t("composer.mode"),
    },
    ...(showLlm && (props.onLlmModelChange || props.textOnly)
      ? [
          {
            id: "model",
            key: "host/model",
            placement: "tabs" as const,
            title: t("composer.modelTitle"),
          },
        ]
      : []),
    ...(showReasoning
      ? [
          {
            id: "reasoning",
            key: "host/reasoning",
            placement: "tabs" as const,
            title: t("composer.reasoningLevelTitle"),
          },
        ]
      : []),
    ...(props.serviceTierControl
      ? [
          {
            id: "service-tier",
            key: "host/service-tier",
            placement: "tabs" as const,
            title: t("composer.serviceTier"),
          },
        ]
      : []),
    ...(props.onPermissionModeChange || (props.textOnly && props.permissionMode)
      ? [
          {
            id: "permission",
            key: "host/permission",
            placement: "tabs" as const,
            title: t("composer.permissionTitle", {
              configured: displayPermission(
                props.configuredPermissionMode || "ask",
              ),
            }),
          },
        ]
      : []),
    ...(props.toolsetControl
      ? [
          {
            id: "toolset",
            key: "host/toolset",
            placement: "tabs" as const,
            title: t("composer.toolsetTitle"),
          },
        ]
      : []),
    ...(props.llmModelImageGen && props.onImageGenToggle
      ? [
          {
            id: "image-generation",
            key: "host/image-generation",
            placement: "tabs" as const,
            title: t("composer.imageGenerationTitle"),
          },
        ]
      : []),
    ...(overrideLines.length > 0
      ? [
          {
            id: "overrides",
            key: "host/overrides",
            placement: "tabs" as const,
            title: t("composer.overridesTitle", {
              list: overrideLines.join("\n"),
            }),
          },
        ]
      : []),
    {
      id: "context",
      key: "host/context",
      placement: "actions",
      title: t("composer.contextUsage"),
    },
    {
      id: "send",
      key: "host/send",
      placement: "actions",
      title: sendControlTitle,
    },
  ];
  useLayoutEffect(() => {
    composerControlHost?.declareHostControls(
      declaredComposerControls,
      composerControlsOwner.current,
    );
  }, [composerControlHost, declaredComposerControls]);
  useLayoutEffect(
    () => () =>
      composerControlHost?.clearHostControls(composerControlsOwner.current),
    [composerControlHost],
  );

  function renderHostControl(descriptor: ComposerControlDescriptor) {
    switch (descriptor.key) {
      case "host/attach":
        return (
          <>
            <input
              ref={fileInputRef}
              type="file"
              multiple
              className="sr-only"
              aria-hidden="true"
              tabIndex={-1}
              data-testid="composer-file-input"
              disabled={props.textOnly && !props.childAttachments}
              onChange={(ev) => {
                if (props.textOnly && !props.childAttachments) return;
                // Copied now: the input's FileList is live, and clearing
                // the input below empties it before React runs the update.
                const files = Array.from(ev.target.files ?? []);
                if (files.length === 0) return;
                attachFiles(files);
                ev.target.value = "";
              }}
            />
            <button
              type="button"
              className="composer-tab composer-attach-btn"
              aria-label={descriptor.title}
              title={descriptor.title}
              data-testid="composer-attach-btn"
              disabled={props.textOnly && !props.childAttachments}
              onClick={() => fileInputRef.current?.click()}
            >
              <PaperclipIcon size={14} />
            </button>
          </>
        );
      case "host/mode":
        return (
          <div className="mode">
            <button
              type="button"
              ref={modeChipRef}
              className={`composer-tab mode-btn ${MODE_TAB_CLASS[props.mode || "agent"] ?? "mode-agent"}`}
              aria-label={selectorName(
                descriptor.title ?? menuLabel.mode,
                modeLabel,
              )}
              title={descriptor.title}
              disabled={props.textOnly}
              {...menu.triggerProps("mode")}
            >
              {modeLabel}
            </button>
          </div>
        );
      case "host/model":
        return (
          <div className="mode">
            <button
              type="button"
              ref={llmChipRef}
              className="composer-tab mode-btn mode-llm"
              aria-label={selectorName(
                menuLabel.llm,
                distinctModelName(llmVal),
              )}
              title={descriptor.title}
              disabled={props.textOnly}
              {...menu.triggerProps("llm", llmShowFilter ? "dialog" : "menu")}
            >
              {llmLabel}
            </button>
            {!props.textOnly && <ExtensionAnchor name="composer.model" />}
          </div>
        );
      case "host/reasoning":
        return (
          <div className="mode">
            <button
              type="button"
              ref={reasoningChipRef}
              className="composer-tab mode-btn mode-reasoning"
              aria-label={selectorName(menuLabel.reasoning, reasoningLabel)}
              title={descriptor.title}
              disabled={props.textOnly}
              {...menu.triggerProps("reasoning")}
            >
              {reasoningLabel}
            </button>
          </div>
        );
      case "host/service-tier":
        return (
          <div className="mode">
            <button
              type="button"
              ref={tierChipRef}
              className="composer-tab mode-btn"
              aria-label={selectorName(
                descriptor.title ?? menuLabel.service_tier,
                tierLabel,
              )}
              title={descriptor.title}
              disabled={props.textOnly}
              {...menu.triggerProps("service_tier")}
            >
              {tierLabel}
            </button>
          </div>
        );
      case "host/permission":
        return (
          <div className="mode">
            <button
              type="button"
              ref={permissionChipRef}
              className={`composer-tab mode-btn mode-permission perm-${permissionVal}`}
              aria-label={selectorName(
                menuLabel.permission,
                displayPermission(permissionVal),
              )}
              title={descriptor.title}
              data-testid="composer-permission"
              disabled={props.textOnly}
              {...menu.triggerProps("permission")}
            >
              {displayPermission(permissionVal)}
            </button>
          </div>
        );
      case "host/toolset":
        return (
          <div className="mode">
            <button
              type="button"
              ref={toolsetChipRef}
              className="composer-tab mode-btn mode-toolset"
              aria-label={selectorName(
                menuLabel.toolset,
                displayToolset(props.toolsetControl?.value ?? ""),
              )}
              title={descriptor.title}
              data-testid="composer-toolset"
              disabled={props.textOnly}
              {...menu.triggerProps("toolset")}
            >
              {props.toolsetControl
                ? displayToolset(props.toolsetControl.value)
                : ""}
            </button>
          </div>
        );
      case "host/image-generation":
        return (
          <div className="mode">
            <button
              type="button"
              className={`composer-tab mode-btn mode-imagegen${props.imageGenOn ? " is-on" : ""}`}
              aria-label={t("composer.imageGeneration")}
              title={descriptor.title}
              aria-pressed={props.imageGenOn === true}
              data-testid="composer-imagegen"
              disabled={props.textOnly}
              onClick={props.onImageGenToggle}
            >
              {t("composer.imageGeneration")}
            </button>
          </div>
        );
      case "host/overrides":
        return (
          <span
            className="composer-overrides"
            data-testid="composer-overrides"
            title={descriptor.title}
          >
            {overrideLines[0]}
            {overrideLines.length > 1 ? ` +${overrideLines.length - 1}` : ""}
          </span>
        );
      case "host/context":
        return (
          <div
            className={[
              "composer-context-tip-host",
              contextTipSuppressed ? "composer-context-tip-suppressed" : "",
            ]
              .filter(Boolean)
              .join(" ")}
            ref={contextHostRef}
            role={
              props.textOnly && !props.childContextRing ? undefined : "button"
            }
            tabIndex={props.textOnly && !props.childContextRing ? -1 : 0}
            aria-disabled={
              (props.textOnly && !props.childContextRing) || undefined
            }
            aria-label={
              props.childContextRing
                ? `${t("composer.contextUsage")}: ${descriptor.title}`
                : descriptor.title
            }
            aria-expanded={contextPopoverOpen}
            data-testid="composer-context-ring-host"
            onMouseLeave={() => setContextTipSuppressed(false)}
            onClick={() => {
              if (props.textOnly && !props.childContextRing) return;
              if (contextPopoverOpen) {
                closeContextPopover();
              } else {
                props.onContextRingOpen?.();
                setContextPopoverOpen(true);
              }
            }}
            onKeyDown={(ev) => {
              if (props.textOnly && !props.childContextRing) return;
              if (ev.key === "Enter" || ev.key === " ") {
                ev.preventDefault();
                if (contextPopoverOpen) {
                  closeContextPopover();
                } else {
                  props.onContextRingOpen?.();
                  setContextPopoverOpen(true);
                }
              }
            }}
          >
            <ContextUsageRing fill01={pct01} />
            {!contextPopoverOpen && !contextTipSuppressed ? (
              <span className="rail-tip composer-context-tip" role="tooltip">
                {tip}
              </span>
            ) : null}
          </div>
        );
      case "host/send":
        return (
          <>
            <button
              type="button"
              className={[
                "composer-icon composer-run-icon",
                props.generating && !queueArmed
                  ? "composer-send-stop composer-run-icon--stop"
                  : "composer-send-play composer-run-icon--play",
                queueArmed ? "composer-run-icon--queue" : "",
              ]
                .filter(Boolean)
                .join(" ")}
              id="btn-send"
              data-queue={queueArmed ? "true" : undefined}
              aria-label={descriptor.title}
              disabled={
                hostSending ||
                (queueArmed && hostSendBlocked) ||
                (!props.generating &&
                  (hostSendBlocked || idleSendDisabled || props.sessionLoading))
              }
              onClick={() => {
                if (queueArmed) {
                  queueDraft();
                  return;
                }
                if (props.generating) {
                  props.onStop?.();
                  return;
                }
                if (hostSendBlocked || runLocalCommandFromDraft()) {
                  return;
                }
                const txt = props.value.trim();
                if (!draftHasPayload) {
                  return;
                }
                props.promptRecall?.reset();
                fold();
                if (sendableAttachedFiles.length > 0) {
                  const files = [...sendableAttachedFiles];
                  if (!host && !props.childAttachments) setAttachedFiles([]);
                  props.onSend(txt, files);
                } else {
                  props.onSend(txt);
                }
              }}
            >
              {props.generating && !queueArmed ? (
                <span className="composer-send-glyph" aria-hidden="true">
                  <span className="composer-stop-square" />
                </span>
              ) : (
                <span className="composer-send-glyph" aria-hidden="true">
                  <svg
                    viewBox="0 0 12 12"
                    fill="currentColor"
                    width="17"
                    height="17"
                  >
                    <path d="M2 0L11 6L2 12Z" />
                  </svg>
                </span>
              )}
            </button>
            {!props.textOnly && <ExtensionAnchor name="composer.send" />}
          </>
        );
      default:
        return null;
    }
  }

  function renderComposerControls(placement: "actions" | "tabs") {
    const descriptors = composerControlHost
      ? composerControlHost.descriptors(placement, declaredComposerControls)
      : declaredComposerControls.filter(
          (descriptor) => descriptor.placement === placement,
        );
    const rendered = new Set<string>();
    return descriptors
      .filter(
        (descriptor) =>
          descriptor.placement === placement && descriptor.visible !== false,
      )
      .map((descriptor) => {
        if (!descriptor.key || rendered.has(descriptor.key)) return null;
        rendered.add(descriptor.key);
        if (descriptor.key.startsWith("host/")) {
          return (
            <Fragment key={descriptor.key}>
              {renderHostControl(descriptor)}
            </Fragment>
          );
        }
        if (!composerControlHost) return null;
        return (
          <ExtensionAnchor
            key={descriptor.key}
            name={
              placement === "actions" ? "composer.actions" : "composer.tabs"
            }
            controlKey={descriptor.key}
            registerAnchor={false}
          />
        );
      });
  }

  const footer = (
    <>
      <footer
        className={[
          "composer-wrap",
          host ? "composer-wrap-canvas" : "",
          props.isEmpty ? "" : "composer-wrap-docked",
          fieldExpanded ? "composer-wrap--expanded" : "",
          contextPopoverOpen && pickerUseSheet
            ? "composer-wrap-context-sheet"
            : "",
        ]
          .filter(Boolean)
          .join(" ")}
      >
        <label className="sr-only" htmlFor="composer">
          {t("composer.messageLabel")}
        </label>
        {queuedMessages.length > 0 ? (
          <ul
            className="composer-queue"
            data-testid="composer-queue"
            aria-label={t("composer.queueLabel")}
          >
            {queuedMessages.map((q) => (
              <li
                key={q.id}
                className="composer-queue-item"
                data-testid="composer-queue-item"
              >
                <span className="composer-queue-text">{q.text}</span>
                {q.imageParts?.length ? (
                  <span
                    className="composer-queue-files"
                    title={tp("composer.queueImages", q.imageParts.length)}
                    aria-label={tp("composer.queueImages", q.imageParts.length)}
                    data-testid={`composer-queue-files-${q.id}`}
                  >
                    <PaperclipIcon size={12} />
                    {q.imageParts.length}
                  </span>
                ) : null}
                <button
                  type="button"
                  className="composer-queue-mode"
                  data-testid={`composer-queue-mode-${q.id}`}
                  title={
                    q.mode === "after_turn"
                      ? t("composer.queueModeAfterTurnTitle")
                      : t("composer.queueModeSteerTitle")
                  }
                  onClick={() =>
                    props.onSetQueuedMode?.(
                      q.id,
                      oppositeQueueMode(q.mode ?? "steer"),
                    )
                  }
                >
                  {q.mode === "after_turn"
                    ? t("composer.queueModeAfterTurn")
                    : t("composer.queueModeSteer")}
                </button>
                <button
                  type="button"
                  className="sessions-close composer-queue-remove"
                  data-testid={`composer-queue-remove-${q.id}`}
                  aria-label={t("composer.queueRemove")}
                  title={t("composer.queueRemove")}
                  onClick={() => props.onCancelQueued?.(q.id)}
                >
                  ×
                </button>
              </li>
            ))}
          </ul>
        ) : null}
        {queueChoice ? (
          <div
            className="composer-queue-choice"
            role="group"
            aria-label={t("composer.queueChoiceLabel")}
            data-testid="composer-queue-choice"
          >
            <span>{t("composer.queueChoiceQuestion")}</span>
            <button type="button" onClick={() => chooseQueueMode("steer")}>
              {t("composer.queueChoiceSteer")}
            </button>
            <button type="button" onClick={() => chooseQueueMode("after_turn")}>
              {t("composer.queueChoiceAfterTurn")}
            </button>
          </div>
        ) : null}
        {props.editingMessage ? (
          <div
            className="composer-edit-banner"
            role="status"
            data-testid="composer-edit-banner"
          >
            <span className="composer-edit-banner-icon" aria-hidden="true">
              <svg
                width="14"
                height="14"
                viewBox="0 0 24 24"
                fill="none"
                stroke="currentColor"
                strokeWidth="2"
                strokeLinecap="round"
                strokeLinejoin="round"
              >
                <path d="M17 3a2.828 2.828 0 1 1 4 4L7.5 20.5 2 22l1.5-5.5L17 3z" />
              </svg>
            </span>
            <span className="composer-edit-banner-body">
              <span className="composer-edit-banner-title">
                {t("composer.editingMessage")}
              </span>
              <span
                className="composer-edit-banner-snippet"
                title={props.editingMessage.snippet}
              >
                {props.editingMessage.snippet}
              </span>
              <span className="composer-edit-banner-hint">
                {t("composer.editingHint")}
              </span>
            </span>
            <button
              type="button"
              className="sessions-close composer-queue-remove composer-edit-cancel"
              data-testid="composer-edit-cancel"
              aria-label={t("composer.cancelEdit")}
              title={t("composer.cancelEdit")}
              onClick={() => props.editingMessage?.onCancel()}
            >
              ×
            </button>
          </div>
        ) : props.rewindUndo ? (
          <div
            className="composer-edit-banner composer-edit-banner--done"
            role="status"
            data-testid="composer-undo-banner"
          >
            <span className="composer-edit-banner-body">
              <span className="composer-edit-banner-title">
                {t("composer.messageEdited")}
              </span>
              <span className="composer-edit-banner-hint">
                {t("composer.undoEditHint")}
              </span>
            </span>
            <button
              type="button"
              className="composer-queue-mode composer-undo-edit"
              data-testid="composer-undo-edit"
              disabled={props.rewindUndo.busy === true}
              onClick={() => props.rewindUndo?.onUndo()}
            >
              {t("composer.undoEdit")}
            </button>
            <button
              type="button"
              className="sessions-close composer-queue-remove"
              data-testid="composer-undo-dismiss"
              aria-label={t("composer.undoDismiss")}
              title={t("composer.undoDismiss")}
              onClick={() => props.rewindUndo?.onDismiss()}
            >
              ×
            </button>
          </div>
        ) : null}
        <div className="composer-panel" data-testid="composer-panel">
          {plate}
          <div
            className={[
              "composer-card",
              dragOverCard ? "composer-card--dragover" : "",
              plate ? "composer-card--joined" : "",
            ]
              .filter(Boolean)
              .join(" ")}
            ref={composerCardRef}
            onDragOver={(ev) => {
              if (props.textOnly && !props.childAttachments) {
                ev.preventDefault();
                return;
              }
              const dt = ev.dataTransfer;
              if (!dt || !Array.from(dt.types || []).includes("Files")) {
                return;
              }
              ev.preventDefault();
              setDragOverCard(true);
            }}
            onDragLeave={(ev) => {
              const to = ev.relatedTarget;
              if (to instanceof Node && ev.currentTarget.contains(to)) {
                return;
              }
              setDragOverCard(false);
            }}
            onDrop={(ev) => {
              if (props.textOnly && !props.childAttachments) {
                ev.preventDefault();
                return;
              }
              if (!props.textOnly && composerBridge.claimDrop(ev)) {
                ev.preventDefault();
                setDragOverCard(false);
                return;
              }
              const files = ev.dataTransfer
                ? Array.from(ev.dataTransfer.files || [])
                : [];
              if (files.length === 0) {
                return;
              }
              ev.preventDefault();
              setDragOverCard(false);
              if (!props.childAttachments && !props.llmModelMultimodal) {
                showAttachHint();
                return;
              }
              attachFiles(files);
            }}
          >
            {(props.editingFiles && props.editingFiles.length > 0) ||
            attachedFiles.length > 0 ? (
              <div
                className="composer-attachments"
                aria-label={t("composer.attachedFilesAriaLabel")}
              >
                {(props.editingFiles || []).map((f, idx) => {
                  const { svg } = fileTypeIcon(f.mimeType, f.name);
                  return (
                    <span
                      key={`ef-${idx}`}
                      className="composer-attachment-chip composer-attachment-chip--locked"
                      title={f.name}
                    >
                      <span
                        className="composer-attachment-chip-icon"
                        aria-hidden="true"
                      >
                        {svg}
                      </span>
                      <span className="composer-attachment-chip-name">
                        {f.name}
                      </span>
                    </span>
                  );
                })}
                {attachedFiles.map((f, idx) => (
                  <AttachedFileChip
                    key={idx}
                    file={f}
                    preview={
                      !props.childAttachments || childAttachmentIsPicture(f)
                    }
                    disabled={!attachmentSendingEnabled}
                    onRemove={() =>
                      setAttachedFiles((prev) =>
                        prev.filter((_, i) => i !== idx),
                      )
                    }
                    onMarkup={
                      attachmentSendingEnabled &&
                      (!props.childAttachments ||
                        childAttachmentIsPicture(f)) &&
                      markupSupported()
                        ? () => openMarkup(f, true)
                        : undefined
                    }
                  />
                ))}
              </div>
            ) : null}
            {markup ? (
              <Suspense fallback={null}>
                <ImageMarkupDialog
                  file={markup.file}
                  onCancel={() => setMarkup(null)}
                  onDone={(edited) => {
                    const { file: source, attached } = markup;
                    setMarkup(null);
                    if (
                      childFilesAllowed(
                        attached
                          ? attachedFiles.map((f) =>
                              f === source ? edited : f,
                            )
                          : [...attachedFiles, edited],
                      )
                    ) {
                      setAttachedFiles((prev) =>
                        attached
                          ? prev.map((f) => (f === source ? edited : f))
                          : [...prev, edited],
                      );
                    }
                  }}
                />
              </Suspense>
            ) : null}
            {attachHint || (!host && currentCanvas.notice) ? (
              <div
                className="composer-attach-hint"
                role="status"
                data-testid="composer-attach-hint"
              >
                {attachHint || (!host && currentCanvas.notice)}
              </div>
            ) : null}
            <div className="composer-field-wrap" ref={composerFieldWrapRef}>
              {/* The wand stands in the field's top right corner, so the field
                starts at the top of the card; the text keeps clear of it. */}
              <button
                type="button"
                className="composer-enhance-btn"
                aria-label={t("composer.enhance")}
                title={t("composer.enhance")}
                data-testid="composer-enhance-btn"
                disabled={
                  props.textOnly ||
                  hostSending ||
                  hasCanvasTokens ||
                  enhancing ||
                  props.generating ||
                  idleSendDisabled
                }
                onClick={() => void enhancePrompt()}
              >
                <svg
                  className={
                    enhancing
                      ? "composer-enhance-icon is-spinning"
                      : "composer-enhance-icon"
                  }
                  viewBox="0 0 16 16"
                  fill="currentColor"
                  width="12"
                  height="12"
                  aria-hidden="true"
                >
                  <path d="M9.5 1l.7 1.8L12 3.5l-1.8.7L9.5 6l-.7-1.8L7 3.5l1.8-.7L9.5 1zM3.2 5.6l.5 1.2 1.2.5-1.2.5-.5 1.2-.5-1.2L1.5 7.3l1.2-.5.5-1.2zM8.9 6.6a1 1 0 011.5 0l.9.9a1 1 0 010 1.5l-5.3 5.3a1 1 0 01-1.5 0l-.9-.9a1 1 0 010-1.5l5.3-5.3zm.8 1.5l-4.6 4.6.5.5 4.6-4.6-.5-.5z" />
                </svg>
              </button>
              <div
                className={`composer-stack${codeFenceEditing ? " composer-code-editing" : ""}`}
              >
                {maskComposerText ? (
                  <div
                    ref={mirrorRef}
                    className="composer-mirror"
                    aria-hidden={host ? undefined : true}
                  >
                    <div ref={mirrorInnerRef} className="composer-mirror-inner">
                      {mirrorSegments.map((seg, idx) =>
                        seg.type === "canvas" && host ? (
                          <CanvasTokenChip
                            key={seg.token.id}
                            token={seg.token}
                            onHover={host.onHover}
                            onRemove={removeCanvasToken}
                            removeLabel={t("canvas.pickRemove")}
                          />
                        ) : seg.type === "text" ? (
                          <span key={idx} aria-hidden={host ? true : undefined}>
                            {seg.value}
                          </span>
                        ) : seg.type === "slash" ? (
                          <span
                            key={idx}
                            className="composer-skill-chip-inline"
                            aria-hidden={host ? true : undefined}
                            data-testid="composer-skill-chip"
                            data-skill-name={seg.name}
                          >
                            {seg.literal}
                          </span>
                        ) : seg.type === "at" ? (
                          <span
                            key={idx}
                            className="composer-at-chip-inline"
                            aria-hidden={host ? true : undefined}
                            data-testid="composer-at-chip"
                            data-path-rel={seg.pathRel}
                          >
                            {seg.literal}
                          </span>
                        ) : null,
                      )}
                    </div>
                  </div>
                ) : null}
                <textarea
                  ref={taRef}
                  id="composer"
                  className={
                    maskComposerText ? "composer-ta-masked" : undefined
                  }
                  rows={props.isEmpty ? 5 : 2}
                  enterKeyHint={touchOnly ? "enter" : "send"}
                  placeholder={
                    props.generating
                      ? t("composer.placeholderQueue")
                      : (props.promptSuggestion ??
                        t(
                          props.isEmpty
                            ? "composer.placeholderEmpty"
                            : "composer.placeholderFollowUp",
                        ))
                  }
                  autoComplete="off"
                  value={props.value}
                  onChange={(ev) => {
                    const v = ev.target.value;
                    const caret = ev.target.selectionStart ?? v.length;
                    props.promptRecall?.reset();
                    setCaretPos(caret);
                    preEnhanceRef.current = null;
                    setEnhanceErr(null);
                    props.onChange(v);
                    if (!props.textOnly) composerBridge.draftChanged();
                    updatePickerMenus(v, caret);
                  }}
                  onScroll={() => syncComposerScroll()}
                  onDoubleClick={(e) => {
                    if (
                      e.button === 0 &&
                      Date.now() >= suggestionTouch.current.suppressMouseUntil
                    ) {
                      suggestionTouch.current.last = null;
                      acceptSuggestion();
                    }
                  }}
                  onTouchStart={(e) => {
                    const gesture = suggestionTouch.current;
                    if (
                      e.touches.length !== 1 ||
                      props.value ||
                      props.generating ||
                      !props.promptSuggestion
                    ) {
                      gesture.start = null;
                      gesture.last = null;
                      return;
                    }
                    const touch = e.touches[0];
                    if (!touch) return;
                    gesture.start = {
                      x: touch.clientX,
                      y: touch.clientY,
                      id: touch.identifier,
                      time: Date.now(),
                      moved: false,
                    };
                  }}
                  onTouchMove={(e) => {
                    const gesture = suggestionTouch.current;
                    const touch = e.touches[0];
                    if (
                      gesture.start &&
                      touch &&
                      Math.hypot(
                        touch.clientX - gesture.start.x,
                        touch.clientY - gesture.start.y,
                      ) > 3
                    ) {
                      gesture.start.moved = true;
                    }
                    if (
                      !gesture.start ||
                      e.touches.length !== 1 ||
                      !touch ||
                      Math.hypot(
                        touch.clientX - gesture.start.x,
                        touch.clientY - gesture.start.y,
                      ) > 10
                    ) {
                      gesture.start = null;
                      gesture.last = null;
                    }
                  }}
                  onTouchCancel={() => {
                    suggestionTouch.current.start = null;
                    suggestionTouch.current.last = null;
                  }}
                  onTouchEnd={(e) => {
                    const gesture = suggestionTouch.current;
                    const start = gesture.start;
                    gesture.start = null;
                    const touch = Array.from(e.changedTouches).find(
                      (item) => item.identifier === start?.id,
                    );
                    if (
                      !start ||
                      !touch ||
                      Date.now() - start.time > 350 ||
                      e.touches.length !== 0 ||
                      Math.hypot(
                        touch.clientX - start.x,
                        touch.clientY - start.y,
                      ) > 10
                    ) {
                      gesture.last = null;
                      return;
                    }
                    const now = Date.now();
                    const rect = e.currentTarget.getBoundingClientRect();
                    const x = touch.clientX - rect.left;
                    const y = touch.clientY - rect.top;
                    if (
                      gesture.last &&
                      now - gesture.last.time <= 350 &&
                      Math.hypot(x - gesture.last.x, y - gesture.last.y) <= 25
                    ) {
                      gesture.last = null;
                      gesture.suppressMouseUntil = now + 800;
                      acceptSuggestion();
                    } else {
                      gesture.last = {
                        x,
                        y,
                        time: now,
                      };
                    }
                  }}
                  onKeyUp={(ev) => {
                    const el = taRef.current;
                    if (!el) {
                      return;
                    }
                    syncDraftCaret(el);
                    if (
                      ev.key === "ArrowLeft" ||
                      ev.key === "ArrowRight" ||
                      ev.key === "Home" ||
                      ev.key === "End"
                    ) {
                      updatePickerMenus(props.value, el.selectionStart);
                    }
                  }}
                  onSelect={syncDraftSelection}
                  onClick={syncDraftSelection}
                  onPaste={(ev) => {
                    if (props.textOnly && !props.childAttachments) {
                      if (clipboardImageFiles(ev.clipboardData).length > 0)
                        ev.preventDefault();
                      return;
                    }
                    if (!props.textOnly && composerBridge.claimPaste(ev)) {
                      ev.preventDefault();
                      return;
                    }
                    const files = props.childAttachments
                      ? clipboardFiles(ev.clipboardData)
                      : clipboardImageFiles(ev.clipboardData);
                    if (files.length === 0) return; // keep plain-text paste
                    ev.preventDefault();
                    if (!props.childAttachments && !props.llmModelMultimodal) {
                      showAttachHint();
                      return;
                    }
                    const pasted = props.childAttachments
                      ? files.map((file) =>
                          file.name === "image.png" &&
                          childAttachmentIsPicture(file)
                            ? renamePastedImages([file], pastedSeqRef)[0]!
                            : file,
                        )
                      : renamePastedImages(files, pastedSeqRef);
                    if (!childFilesAllowed([...attachedFiles, ...pasted]))
                      return;
                    const [only] = pasted;
                    if (
                      only &&
                      pasted.length === 1 &&
                      (!props.childAttachments ||
                        childAttachmentIsPicture(only)) &&
                      markupSupported()
                    ) {
                      openMarkup(only, false);
                      return;
                    }
                    attachFiles(pasted);
                  }}
                  onCompositionStart={() => {
                    compositionEndedAtRef.current = null;
                  }}
                  onCompositionEnd={() => {
                    compositionEndedAtRef.current = performance.now();
                  }}
                  onKeyDown={(ev) => {
                    // A key an input method is composing with is its own: no
                    // picker takes a row on it, no list closes, Ctrl+Z restores
                    // nothing, and it never sends. Browsers mark it with
                    // isComposing; Safari ends the composition first and marks
                    // the key that ended it only with keyCode 229, which alone
                    // proves nothing, since Android keyboards send 229 with no
                    // composition behind it.
                    const endedAt = compositionEndedAtRef.current;
                    compositionEndedAtRef.current = null;
                    const endsComposition =
                      ev.keyCode === 229 &&
                      endedAt !== null &&
                      performance.now() - endedAt <
                        COMPOSITION_END_KEY_WINDOW_MS;
                    if (ev.nativeEvent.isComposing || endsComposition) {
                      return;
                    }
                    if (
                      canvasTokens?.length &&
                      (ev.key === "Backspace" || ev.key === "Delete")
                    ) {
                      const { selectionStart, selectionEnd } = ev.currentTarget;
                      const token = tokenAtDeletion(
                        props.value,
                        canvasTokens,
                        ev.key,
                        selectionStart,
                        selectionEnd,
                      );
                      if (token) {
                        ev.preventDefault();
                        removeCanvasToken(token);
                        return;
                      }
                    }
                    if (
                      ev.key === "z" &&
                      (ev.metaKey || ev.ctrlKey) &&
                      !ev.shiftKey &&
                      preEnhanceRef.current !== null
                    ) {
                      ev.preventDefault();
                      const restored = preEnhanceRef.current;
                      preEnhanceRef.current = null;
                      props.onChange(restored);
                      return;
                    }
                    if (ev.key === "Escape" && contextPopoverOpen) {
                      ev.preventDefault();
                      closeContextPopover();
                      return;
                    }
                    if (
                      ev.key === "Escape" &&
                      (slashOpen || atOpen || atRangeOpen || argOpen)
                    ) {
                      ev.preventDefault();
                      dismissSlashAtPickers();
                      return;
                    }
                    // Escape folds an expanded field before it leaves an edit:
                    // folding loses nothing.
                    if (
                      ev.key === "Escape" &&
                      fieldExpanded &&
                      // One Escape, one step: a picker or a popover that took
                      // the key first has had its step.
                      !ev.defaultPrevented &&
                      !ev.repeat &&
                      !ev.shiftKey &&
                      !ev.altKey &&
                      !ev.ctrlKey &&
                      !ev.metaKey
                    ) {
                      ev.preventDefault();
                      fold();
                      return;
                    }
                    // Escape leaves an edit the way the banner's cross does,
                    // once no picker or popover above claimed it.
                    if (
                      ev.key === "Escape" &&
                      props.editingMessage &&
                      !ev.repeat &&
                      !ev.shiftKey &&
                      !ev.altKey &&
                      !ev.ctrlKey &&
                      !ev.metaKey
                    ) {
                      ev.preventDefault();
                      props.editingMessage.onCancel();
                      return;
                    }
                    if (argOpen && argItems.length > 0) {
                      if (ev.key === "ArrowDown" || ev.key === "ArrowUp") {
                        ev.preventDefault();
                        const len = argItems.length;
                        setArgActive((i) => {
                          const cur = Math.min(Math.max(i, 0), len - 1);
                          return ev.key === "ArrowDown"
                            ? (cur + 1) % len
                            : (cur - 1 + len) % len;
                        });
                        return;
                      }
                      if (
                        ev.key === "Tab" ||
                        (ev.key === "Enter" && !ev.shiftKey)
                      ) {
                        ev.preventDefault();
                        const pick = argItems[argActiveIdx];
                        if (pick) {
                          applyArgChoice(pick);
                        }
                        return;
                      }
                    }
                    if (
                      (ev.key === "ArrowDown" || ev.key === "ArrowUp") &&
                      atOpen &&
                      atItems.length > 0
                    ) {
                      ev.preventDefault();
                      const len = atItems.length;
                      setAtActive((i) => {
                        const cur = Math.min(Math.max(i, 0), len - 1);
                        return ev.key === "ArrowDown"
                          ? (cur + 1) % len
                          : (cur - 1 + len) % len;
                      });
                      return;
                    }
                    // The skills picker answers its keys while a turn runs, as
                    // the mention picker above does: it is open and its rows
                    // take a click, so a key that did nothing left Tab to the
                    // browser, which moved the focus to the attach control.
                    if (
                      (ev.key === "ArrowDown" || ev.key === "ArrowUp") &&
                      slashOpen &&
                      !atOpen &&
                      slashRows.length > 0
                    ) {
                      ev.preventDefault();
                      const len = slashRows.length;
                      setSlashActive((i) => {
                        const cur = Math.min(Math.max(i, 0), len - 1);
                        return ev.key === "ArrowDown"
                          ? (cur + 1) % len
                          : (cur - 1 + len) % len;
                      });
                      return;
                    }
                    if (
                      (ev.key === "ArrowUp" || ev.key === "ArrowDown") &&
                      !ev.defaultPrevented &&
                      !ev.shiftKey &&
                      !ev.ctrlKey &&
                      !ev.altKey &&
                      !ev.metaKey &&
                      !pickerOpen &&
                      !props.editingMessage &&
                      !props.textOnly &&
                      props.promptRecall
                    ) {
                      const el = ev.currentTarget;
                      if (
                        el.selectionStart !== el.value.length ||
                        el.selectionEnd !== el.value.length
                      ) {
                        props.promptRecall.reset();
                      } else {
                        const next = props.promptRecall.step(
                          ev.key === "ArrowUp" ? -1 : 1,
                          ev.repeat,
                        );
                        if (next !== null) {
                          ev.preventDefault();
                          if (next !== props.value) {
                            preEnhanceRef.current = null;
                            setEnhanceErr(null);
                            props.onChange(next);
                            setRecallCaretEpoch((n) => n + 1);
                          }
                          return;
                        }
                      }
                    }
                    if (ev.key === "Tab" && atOpen && atItems.length > 0) {
                      ev.preventDefault();
                      const row = atItems[atActiveIdx];
                      if (row) {
                        applyAtChoice(row);
                      }
                      return;
                    }
                    if (
                      ev.key === "Tab" &&
                      slashOpen &&
                      (slashItems.length > 0 || commandMatches.length > 0)
                    ) {
                      ev.preventDefault();
                      const pick = slashRows[slashActiveIdx]?.name;
                      if (pick) {
                        applySlashChoice(pick);
                      }
                      return;
                    }
                    if (
                      ev.key === "Enter" &&
                      !ev.shiftKey &&
                      atOpen &&
                      atItems.length > 0
                    ) {
                      ev.preventDefault();
                      const row = atItems[atActiveIdx];
                      if (row) {
                        applyAtChoice(row);
                      }
                      return;
                    }
                    if (
                      ev.key === "Enter" &&
                      !ev.shiftKey &&
                      slashOpen &&
                      (slashItems.length > 0 || commandMatches.length > 0)
                    ) {
                      ev.preventDefault();
                      const pick = slashRows[slashActiveIdx]?.name;
                      if (pick) {
                        applySlashChoice(pick);
                      }
                      return;
                    }
                    // The follow-up prompt suggestion of the finished turn:
                    // Tab (and ArrowRight on the empty field) takes it into
                    // the draft, the way the console's editor does. Open
                    // pickers keep Tab for their own rows above.
                    if (
                      (ev.key === "Tab" || ev.key === "ArrowRight") &&
                      !ev.shiftKey &&
                      !ev.ctrlKey &&
                      !ev.altKey &&
                      !ev.metaKey &&
                      !props.generating &&
                      !props.value.trim() &&
                      !(slashOpen || atOpen || atRangeOpen || argOpen) &&
                      props.promptSuggestion
                    ) {
                      ev.preventDefault();
                      props.onChange(props.promptSuggestion);
                      props.onPromptSuggestionAccepted?.();
                      return;
                    }
                    // Tab belongs to an open picker even when it lists nothing:
                    // the draft there is a mention or a command being written.
                    if (
                      ev.key === "Tab" &&
                      props.generating &&
                      queueArmed &&
                      !(slashOpen || atOpen || atRangeOpen || argOpen) &&
                      !ev.shiftKey &&
                      !ev.ctrlKey &&
                      !ev.altKey &&
                      !ev.metaKey
                    ) {
                      ev.preventDefault();
                      queueDraft(
                        props.queueMode
                          ? oppositeQueueMode(props.queueMode)
                          : undefined,
                        true,
                      );
                      return;
                    }
                    const enterAction = composerEnterAction(
                      {
                        key: ev.key,
                        shiftKey: ev.shiftKey,
                        ctrlKey: ev.ctrlKey,
                        altKey: ev.altKey,
                        metaKey: ev.metaKey,
                        isComposing: ev.nativeEvent.isComposing,
                        keyCode: ev.keyCode,
                        repeat: ev.repeat,
                      },
                      touchOnly,
                    );
                    if (enterAction === "newline-insert") {
                      ev.preventDefault();
                      const el = ev.currentTarget;
                      const start = el.selectionStart ?? props.value.length;
                      const end = el.selectionEnd ?? start;
                      const next =
                        expandCodeFenceAtCaret(props.value, start, end) ??
                        insertNewline(props.value, start, end);
                      setCaretPos(next.caret);
                      preEnhanceRef.current = null;
                      setEnhanceErr(null);
                      props.onChange(next.text);
                      updatePickerMenus(next.text, next.caret);
                      onCurrentTextareaFrame((ta) => {
                        ta.setSelectionRange(next.caret, next.caret);
                        syncComposerScroll();
                      });
                      return;
                    }
                    if (enterAction === "send") {
                      ev.preventDefault();
                      if (hostSendBlocked || runLocalCommandFromDraft()) {
                        return;
                      }
                      if (props.generating) {
                        // A turn is running: the draft joins the queue the turn
                        // reads at its next step instead of being refused.
                        queueDraft();
                        return;
                      }
                      if (props.sessionLoading) {
                        // The opened session's settings are still on the way:
                        // the draft waits in the field, as Send does.
                        return;
                      }
                      const txt = props.value.trim();
                      if (!draftHasPayload) {
                        return;
                      }
                      props.promptRecall?.reset();
                      fold();
                      if (sendableAttachedFiles.length > 0) {
                        const files = [...sendableAttachedFiles];
                        if (!host && !props.childAttachments)
                          setAttachedFiles([]);
                        props.onSend(txt, files);
                      } else {
                        props.onSend(txt);
                      }
                    }
                  }}
                />
              </div>
            </div>

            {goalLength !== null ? (
              <div className="composer-goal-validation">
                <span
                  className={`goal-form-count${goalTooLong ? " goal-form-count--over" : ""}`}
                  data-testid="composer-goal-count"
                >
                  {goalLength} / {GOAL_OBJECTIVE_MAX}
                </span>
                {goalTooLong ? (
                  <p className="goal-error" role="alert">
                    {t("goal.objectiveTooLong", { max: GOAL_OBJECTIVE_MAX })}
                  </p>
                ) : null}
              </div>
            ) : null}
            {enhanceErr ? (
              <div
                className="composer-enhance-err"
                role="status"
                data-testid="composer-enhance-err"
              >
                {enhanceErr}
              </div>
            ) : null}

            <div className="composer-bar">
              <div
                className="composer-tabs"
                aria-label={t("composer.composerOptions")}
              >
                {!props.textOnly && (
                  <ExtensionAnchor
                    name="composer.tabs"
                    mountComposerControls={false}
                  />
                )}
                {renderComposerControls("tabs")}
              </div>

              <div className="composer-bar-actions">
                {!props.textOnly && (
                  <ExtensionAnchor
                    name="composer.actions"
                    mountComposerControls={false}
                  />
                )}
                {renderComposerControls("actions")}
              </div>
            </div>
            {!props.textOnly && <ExtensionAnchor name="composer" />}
          </div>
        </div>
      </footer>
    </>
  );
  return (
    <>
      {canvasTarget ? createPortal(footer, canvasTarget) : footer}
      {(!props.textOnly || props.childContextRing) && contextPopoverOpen ? (
        <ContextBreakdownPopover
          open={contextPopoverOpen}
          onClose={closeContextPopover}
          useSheet={pickerUseSheet}
          composerDocked={!props.isEmpty}
          sheetBottomPx={pickerUseSheet ? sheetBottomPx : null}
          anchorRef={contextHostRef}
          contextIdle={contextIdle}
          contextPct={pct}
          maxContextTokens={maxCtx}
          breakdown={props.contextBreakdown}
          tokenUsage={props.tokenUsage}
          sessionId={props.childContextRing ? undefined : props.sessionId}
          compactAvailable={props.compactionSettings?.enabled}
          compactAutoEnabled={props.compactionSettings?.autoEnabled}
          compactThreshold={props.compactionSettings?.threshold}
          onCompacted={props.onContextCompacted}
          usage={props.providerUsage ?? null}
          modelId={llmVal || ""}
        />
      ) : null}
      {goalPopoverOpen && props.goalActions ? (
        <GoalPopover
          open={goalPopoverOpen}
          onClose={closeGoalPopover}
          goal={props.goal ?? null}
          useSheet={menuUseSheet}
          anchorRef={goal ? goalChipRef : composerCardRef}
          alignRef={composerCardRef}
          toggleRef={goalChipRef}
          generating={props.generating === true}
          actions={props.goalActions}
        />
      ) : null}
      {menuOpen && (menuUseSheet || menuAnchorRect)
        ? createPortal(
            <>
              <button
                type="button"
                className={`mode-menu-backdrop ${menuUseSheet ? "mode-menu-backdrop--scrim" : ""}`}
                aria-hidden="true"
                tabIndex={-1}
                onMouseDown={(e) => {
                  e.preventDefault();
                  closeMenu();
                }}
              />
              <div
                className={`mode-menu ${menuUseSheet ? "mode-menu--sheet" : `mode-menu--portal ${modeMenuDirClass}`} ${menuOpen === "llm" ? "mode-menu--llm" : ""}`}
                {...menu.popupProps(
                  menuOpen === "llm" && llmShowFilter ? "dialog" : "menu",
                  menuLabel[menuOpen],
                  menuOpen === "llm" && llmShowFilter,
                )}
                style={
                  menuUseSheet || !menuAnchorRect
                    ? undefined
                    : {
                        left: menuAnchorRect.left,
                        ...(opensUp
                          ? {
                              bottom:
                                window.innerHeight - menuAnchorRect.top + 8,
                            }
                          : { top: menuAnchorRect.bottom + 8 }),
                        ...(reasoningAnchor && {
                          maxHeight: Math.max(0, opensUp ? above : below),
                          overflowY: "auto",
                        }),
                      }
                }
              >
                {menuOpen === "mode"
                  ? props.modes.map((m) => (
                      <button
                        key={m}
                        type="button"
                        {...choiceProps(m === (props.mode || "agent"))}
                        onClick={() => {
                          props.onModeChange(m);
                          closeMenu();
                        }}
                      >
                        {displayMode(m)}
                      </button>
                    ))
                  : null}
                {menuOpen === "toolset" && props.toolsetControl
                  ? props.toolsetControl.choices.map((name) => (
                      <button
                        key={name}
                        type="button"
                        title={
                          name === "default"
                            ? t("composer.toolsetDefaultHint")
                            : undefined
                        }
                        {...choiceProps(name === props.toolsetControl?.value)}
                        onClick={() => {
                          props.toolsetControl?.onChange(name);
                          closeMenu();
                        }}
                      >
                        {displayToolset(name)}
                      </button>
                    ))
                  : null}
                {menuOpen === "permission"
                  ? ["ask", "accept_edits", "bypass"].map((pm) => (
                      <button
                        key={pm}
                        type="button"
                        title={permissionHint(pm)}
                        {...choiceProps(
                          pm === permissionVal,
                          false,
                          `mode-item perm-item perm-${pm}`,
                        )}
                        onClick={() => {
                          props.onPermissionModeChange?.(pm);
                          closeMenu();
                        }}
                      >
                        {displayPermission(pm)}
                      </button>
                    ))
                  : null}
                {menuOpen === "llm" ? (
                  <>
                    {llmShowFilter ? (
                      <input
                        {...menu.filterProps(llmFiltered.length)}
                        type="text"
                        className="mode-menu-filter"
                        data-testid="model-menu-filter"
                        aria-label={t("composer.filterModels")}
                        placeholder={t("composer.filterModelsPlaceholder")}
                        value={llmQuery}
                        onChange={(e) => setLlmQuery(e.target.value)}
                      />
                    ) : null}
                    <div
                      className="mode-menu-scroll"
                      {...(llmShowFilter
                        ? menu.listProps(menuLabel.llm, llmFiltered.length)
                        : {})}
                    >
                      {llmFiltered.length === 0 ? (
                        <div
                          className="mode-menu-empty"
                          data-testid="model-menu-empty"
                          role="status"
                        >
                          {t("composer.noModelsMatch", {
                            query: llmQuery.trim(),
                          })}
                        </div>
                      ) : llmGrouped ? (
                        llmGroups.map((g) => (
                          <div
                            key={g.vendor || "_"}
                            className="mode-menu-group"
                            role="group"
                            aria-label={g.vendor || t("composer.vendorOther")}
                          >
                            <div
                              className="mode-menu-group-label"
                              aria-hidden="true"
                            >
                              {g.vendor || t("composer.vendorOther")}
                            </div>
                            {g.models.map((mid) => renderLlmItem(mid))}
                          </div>
                        ))
                      ) : (
                        llmFiltered.map((mid) => renderLlmItem(mid))
                      )}
                    </div>
                  </>
                ) : null}
                {menuOpen === "service_tier" && props.serviceTierControl
                  ? props.serviceTierControl.choices.map((value) => (
                      <button
                        key={value}
                        type="button"
                        {...choiceProps(
                          value === props.serviceTierControl?.value,
                        )}
                        onClick={() => {
                          props.serviceTierControl?.onChange(value);
                          closeMenu();
                        }}
                      >
                        {t(serviceTierLabelKey(value))}
                      </button>
                    ))
                  : null}
                {menuOpen === "reasoning"
                  ? reasoningLevels.map((lv) => (
                      <button
                        key={lv}
                        type="button"
                        title={lv}
                        {...choiceProps(lv === reasoningVal)}
                        onClick={() => {
                          props.onLlmReasoningChange?.(lv);
                          closeMenu();
                        }}
                      >
                        {displayReasoning(lv)}
                      </button>
                    ))
                  : null}
              </div>
            </>,
            document.body,
          )
        : null}
      {pickerOpen
        ? createPortal(
            pickerUseSheet ? (
              <>
                <button
                  type="button"
                  className="slash-sheet-backdrop slash-sheet-backdrop--clear"
                  aria-label={t("composer.closePicker")}
                  tabIndex={-1}
                  onMouseDown={(e) => {
                    e.preventDefault();
                    dismissSlashAtPickers();
                  }}
                />
                <div
                  className={[
                    "slash-menu slash-menu--sheet",
                    !props.isEmpty ? "slash-menu--above-composer" : "",
                  ]
                    .filter(Boolean)
                    .join(" ")}
                  data-testid={pickerTestId}
                  role={pickerRole}
                  aria-label={pickerAriaLabel}
                  style={
                    !props.isEmpty && sheetBottomPx != null
                      ? {
                          bottom: sheetBottomPx,
                          ["--context-sheet-bottom" as string]: `${sheetBottomPx}px`,
                          ...(sheetRoomPx != null
                            ? {
                                ["--slash-sheet-room" as string]: `${sheetRoomPx}px`,
                              }
                            : {}),
                        }
                      : undefined
                  }
                >
                  {pickerChrome}
                </div>
              </>
            ) : pickerFloatRect ? (
              <div
                className="slash-menu slash-menu--portal"
                data-testid={pickerTestId}
                role={pickerRole}
                aria-label={pickerAriaLabel}
                style={{
                  left: pickerFloatRect.left,
                  width: pickerFloatRect.width,
                  bottom: pickerFloatRect.bottom,
                }}
              >
                {pickerChrome}
              </div>
            ) : null,
            document.body,
          )
        : null}
    </>
  );
}
