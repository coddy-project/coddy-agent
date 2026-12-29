import { useExtensionSlots } from "../extensions/ExtensionSlots";
import { contextLimitForSessionModel } from "./contextUsage";
import { attachmentOrigin } from "./attachmentCopy";
import { type ServiceTierControl } from "./serviceTier";
import { motionIsReduced } from "../theme/uiSimple";
import type { CSSProperties, Dispatch, ReactNode, SetStateAction } from "react";
import { HeroFooter } from "./HeroFooter";
import { ExtensionAnchor } from "../extensions/ExtensionAnchor";
import {
  useCallback,
  useEffect,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
  useSyncExternalStore,
} from "react";
import type { HeroAccentVerb } from "./heroTitleWords";
import { useT } from "../i18n/I18nProvider";
import type { PermissionResolvedState } from "./permissionTypes";
import type { ToolsetControl, TurnOverride } from "./sessionSettings";
import type { SessionGoal } from "./goal";
import type { GoalActions } from "./GoalPopover";
import type { QuestionResolvedState } from "./questionTypes";
import type { TokenUsage, TranscriptItem } from "./types";
import { UsageBanner } from "./UsageBanner";
import type { ProviderUsage } from "./providerUsage";
import { PromptHistory } from "./PromptHistory";
import { usePromptRecall } from "./usePromptRecall";
import { ChatHeader } from "./ChatHeader";
import { Composer } from "./Composer";
import type { QueuedMessage, QueueMode } from "./Composer";
import type { MessageListProps } from "../messages/MessageList";
import type { BackgroundTask } from "../tasks/types";
import { countRunningTasks, isAwaitingPermission } from "../tasks/taskStatus";
import { finishedToolCalls } from "../changes/toolActivity";
import { useWorkingCopy } from "../changes/workingCopy";
import { WorkspaceBar } from "./WorkspaceBar";
import type { TurnProgress } from "./turnProgress";
import type { TodoPlanEntry } from "./todoToolPreview";
import { blockEdgePaddingTop, composerReserveFor } from "./composerReserve";
import { SubagentPermissionCards } from "./SubagentPermissionCard";
import { SubagentReadOnlyNotice } from "./SubagentReadOnlyNotice";
import { SubagentMessageBox } from "./SubagentMessageBox";
import { SubagentParentButton } from "./SubagentParentButton";
import type { ContextModelRow } from "./contextUsage";
import { ArchivedSessionNotice } from "./ArchivedSessionNotice";
import type { SubagentTranscriptMeta } from "./subagentTranscript";
import {
  subscribeShellStack,
  snapshotShellStack,
  serverSnapshotShellStack,
  subscribePhone,
  snapshotPhone,
  serverSnapshotPhone,
  subscribeTouchOnly,
  snapshotTouchOnly,
  serverSnapshotTouchOnly,
} from "../shellBreakpoint";
import { ComposerExpandButton } from "./ComposerExpandButton";
import { appendQuoteToDraft, quoteMarkdown } from "./quoteDraft";
import { TranscriptQuoteButton } from "./TranscriptQuoteButton";
import { transcriptItemsAffectAutoScroll } from "./transcriptAutoScroll";
import {
  documentScrollBottom,
  keyboardInset,
  documentTranscriptMetrics,
  easeTranscriptJump,
  elementScrollBottom,
  elementTranscriptMetrics,
  isTranscriptAtBottom,
  isTranscriptAtTop,
  transcriptJumpDurationMs,
} from "./transcriptScrollPosition";
import { TranscriptScrollButton } from "./ScrollToBottomButton";
import { openWorkspaceFile } from "../files/fileBus";
import { WorkspaceFilesContext } from "../files/workspaceEntries";
import { TranscriptList, type TranscriptListHandle } from "./TranscriptList";

/** The composer's expand control: the scroll-to-bottom circle's size. */
const COMPOSER_EXPAND_BUTTON_PX = 34;

/** How long after the reader's own click or key a resize of the transcript
 *  counts as theirs (a row they opened), not as the transcript growing. */
const READER_RESIZE_WINDOW_MS = 500;

export function ChatScreen(props: {
  workspaceTabs?: ReactNode;
  slotCommands?: {
    newChat: () => void;
    history: () => void;
    settings: () => void;
  };
  title: string;
  headerTitle?: string;
  /** The chat's name is being worked out: the header shows a placeholder. */
  titlePending?: boolean;
  /**
   * Why the first message of a new chat was not sent: the start screen it came
   * back to says so under the composer (issue #357).
   */
  startNotice?: string;
  sessionId: string;
  /** Accent verb for "What do you want to …?" on the empty hero (session-stable or home rotation). */
  heroAccentVerb: HeroAccentVerb;
  /** Bumps when the user starts a fresh home chat so the composer can refocus. */
  heroComposerFocusEpoch: number;
  onTitleSave: (title: string) => void;
  items: TranscriptItem[];
  /** Prompts before `items[0]` in the history (the server's index of the
   *  first prompt here), when the client holds only the end of a long one. */
  userMsgIndexBase?: number;
  transcriptGeneration?: number;
  /** The server holds history above `items[0]` (issue #338). */
  transcriptHasOlder?: boolean;
  transcriptOffset?: number;
  /** The read of the page above `items[0]`. */
  olderTranscriptLoad?: "idle" | "loading" | "error";
  onLoadOlderTranscript?: () => void;
  /** Whether the reader sits at the newest message, with the newest rows on
   *  screen: the moment what was read of older history can be let go. */
  onReaderAtTailChange?: (atTail: boolean) => void;
  draft: string;
  tokenUsage: TokenUsage | null;
  /** Account usage behind the selected model's provider: the pill and the banner. */
  providerUsage?: ProviderUsage | null;
  usageBannerDismissedKey?: string;
  onUsageBannerDismiss?: (key: string) => void;
  contextPct?: number;
  maxContextTokens?: number;
  contextBreakdown?:
    | import("./ContextBreakdownPopover").ContextBreakdown
    | null;
  /** Backends from GET /v1/models, for the child-session ring. */
  contextModels?: readonly ContextModelRow[];
  /** This session's stats contextWindow, already scoped to the live config. */
  sessionContextWindow?: { model: string; tokens: number } | null;
  compactionSettings?:
    | { enabled: boolean; autoEnabled: boolean; threshold: number }
    | undefined;
  onContextCompacted?: (() => void) | undefined;
  mode: string;
  modes: string[];
  llmModels?: string[];
  llmModel?: string;
  onLlmModelChange?: (modelId: string) => void;
  /** Whether the currently selected model accepts image/file inputs. */
  llmModelMultimodal?: boolean;
  /** Reasoning levels offered by the current model (empty hides the selector). */
  llmReasoningLevels?: string[];
  llmReasoningLevelsByModel?: Readonly<Record<string, readonly string[]>>;
  llmReasoning?: string;
  onLlmReasoningChange?: (level: string) => void;
  onModeChange: (mode: string) => void;
  /** The session's permission mode chip and the settings armed for the next
   *  turns (chat/sessionSettings.ts); passed through to the composer. */
  permissionMode?: string;
  configuredPermissionMode?: string;
  onPermissionModeChange?: ((mode: string) => void) | undefined;
  /** The toolset chip; absent while the configuration has no preset. */
  serviceTierControl?: ServiceTierControl | undefined;
  toolsetControl?: ToolsetControl | undefined;
  settingsOverrides?: TurnOverride[];
  /** The session goal and what the composer's goal mark and popover can do
   *  with it (chat/goal.ts); passed through to the composer. */
  goal?: SessionGoal | null;
  goalActions?: GoalActions;
  onDraftChange: (v: string) => void;
  onMentionArtifact?: (path: string) => void;
  onSend: (text: string, files?: File[]) => void;
  /** The files attached in the composer, when the caller owns them: a send the
   *  server never took puts them back (App.tsx, streamResponses). */
  attachedFiles?: File[];
  onAttachedFilesChange?: Dispatch<SetStateAction<File[]>>;
  /** `/docs [page or words]` typed in the composer opens the documentation reader. */
  onDocsCommand?: (arg: string) => void;
  onMCPCommand?: () => void;
  onContextRingOpen?: () => void;
  generating?: boolean;
  onStop?: () => void;
  /**
   * The follow-up prompt suggestion of the finished turn, passed through to
   * the composer: shown dim in the empty field, taken with Tab.
   */
  promptSuggestion?: string | null;
  /** Fires when the composer took the suggestion into the draft. */
  onPromptSuggestionAccepted?: () => void;
  /** Follow-ups waiting for the running turn to read them (the message queue). */
  queuedMessages?: QueuedMessage[];
  /** Add the draft to that queue instead of starting a turn. */
  onQueue?: (text: string, mode: QueueMode, files?: File[]) => void;
  queueMode?: QueueMode;
  onQueueModeChange?: (mode: QueueMode) => void;
  onSetQueuedMode?: (id: string, mode: QueueMode) => void;
  /** Take one queued follow-up back before the agent reads it. */
  onCancelQueued?: (id: string) => void;
  /** Re-run the last turn; surfaces as a refresh button on the last error notice. */
  onRetryLast?: () => void;
  /** Fetch persisted full tool output; UI keeps preview in resultText. */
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
  onPlanDocumentExpanded?: (itemId: string, expanded: boolean) => void;
  onPlanDocumentRun?: (slug: string) => void;
  onPlanDocumentDiscard?: (itemId: string, slug: string) => void;
  onEdit?: (content: string, userMsgIdx: number) => void;
  editingFiles?: { name: string; mimeType: string }[];
  /** The server index of the prompt loaded into the composer for an edit. */
  editingUserMsgIdx?: number | null;
  /** What the edit banner names: the text of that prompt. */
  editingSnippet?: string;
  /** Leaves the edit and puts back the draft it replaced. */
  onCancelEdit?: () => void;
  /** The prompt of the last edit while the server can still take it back. */
  rewindUndoUserMsgIdx?: number | null;
  /** The composer's banner offers that Undo too, until dismissed. */
  rewindUndoBanner?: boolean;
  rewindUndoBusy?: boolean;
  onUndoEdit?: () => void;
  onDismissRewindUndo?: () => void;
  sessionLoading?: boolean;
  sessionFadingOut?: boolean;
  knownSkillNames?: Set<string>;
  /** Background tasks of this session keyed by the tool call that started them. */
  backgroundTasksByToolCallId?: Map<string, BackgroundTask>;
  backgroundNowMs?: number;
  /** Every background task of this chat, for the header control and the live line. */
  backgroundTasks?: BackgroundTask[];
  onOpenBackgroundTasks?: () => void;
  /** The Tasks panel is showing, for the header control's expanded state. */
  backgroundTasksOpen?: boolean;
  onCloseBackgroundTasks?: () => void;
  /** Opens the edits window: what git reports for the chat's folder. */
  onOpenEdits?: () => void;
  /** Opens (or puts away) the Files window from the header. */
  onOpenFiles?: () => void;
  /** The Files window is open. */
  filesOpen?: boolean;
  /** Opens the terminal window of the chat. */
  onOpenTerminal?: () => void;
  terminalOpen?: boolean;
  /** Re-read the task rows: a background subagent's prompt was answered here. */
  onBackgroundTasksChanged?: () => void;
  /** Roots this session works in - its own directory, then its worktrees -
   *  which tool rows spell paths against. */
  pathRoots?: readonly string[];
  /** The running turn's clock and generated tokens as the server reports them. */
  turnProgress?: TurnProgress | null;
  /** The session's todo checklist, shown under the newest message. */
  todoPlan?: readonly TodoPlanEntry[];
  /** Workspace context chips (folder / branch / worktree) above the composer field. */
  workspaceCtx?: import("./workspaceContext").WorkspaceContext | null;
  /** The folder the chat runs in (the picked one before a session exists). */
  chatWorkspacePath?: string;
  worktreePref?: boolean;
  /** The workspace is chosen once: locked as soon as the conversation starts. */
  workspaceLocked?: boolean;
  workspaceGroupControl?: ReactNode;
  onWorkspacePickFolder?: (path: string) => void;
  onWorkspacePickBranch?: (branch: string, worktree: boolean) => void;
  onWorkspaceCreateBranch?: ((name: string) => Promise<void>) | undefined;
  onWorktreeToggle?: () => void;
  /** Fetches the remotes while the branch list shows; resolves with the outcome. */
  onWorkspaceRefreshBranches?: () => Promise<
    import("./workspaceContext").WorkspaceBranchFetch | null
  >;
  /** Set when this session is a subagent's transcript: the composer gives way to a read-only notice or, for a delegated child, to the message box. */
  subagentTranscript?: SubagentTranscriptMeta | null;
  /** Catalog capabilities of the displayed child's effective model. */
  subagentModelCapabilities?:
    | { multimodal?: boolean; imageGeneration?: boolean }
    | undefined;
  /**
   * Sends operator text to a delegated child through
   * POST /coddy/sessions/{id}/subagent-message: the box holds the composer
   * slot only while a handler exists, else the read-only notice does.
   * Resolves once the server accepted the text, rejects with its message.
   */
  onSubagentMessage?: (text: string, files?: File[]) => Promise<void>;
  /** True when the conversation on screen is archived: the composer gives way to the notice that offers to take it back out. */
  sessionArchived?: boolean;
  onUnarchiveSession?: () => void;
  /** True while that request is in flight. */
  unarchiving?: boolean;
  /** Opens another session in this tab (the parent chat from the notice). */
  onOpenSession?: (sessionId: string) => void;
}) {
  const { t } = useT();
  const messagesRef = useRef<HTMLDivElement | null>(null);
  // The transcript window (issue #338) lives in TranscriptList; the screen
  // asks it whether the newest rows are rendered and to put them back.
  const transcriptRef = useRef<TranscriptListHandle | null>(null);
  const transcriptAttached = () => transcriptRef.current?.attached ?? true;
  const transcriptAtHead = () => transcriptRef.current?.atHead ?? true;
  const transcriptControlsBlocked =
    props.sessionLoading === true || props.sessionFadingOut === true;
  const transcriptControlsBlockedRef = useRef(transcriptControlsBlocked);
  transcriptControlsBlockedRef.current = transcriptControlsBlocked;
  const sessionFadingOutRef = useRef(props.sessionFadingOut === true);
  sessionFadingOutRef.current = props.sessionFadingOut === true;
  const hasOlder =
    !transcriptControlsBlocked && props.transcriptHasOlder === true;
  const olderLoad = props.olderTranscriptLoad ?? "idle";
  const olderCursor: number | string | null =
    props.transcriptOffset !== undefined
      ? props.transcriptOffset
      : (props.items[0]?.id ?? null);
  const olderPagingRef = useRef({
    hasOlder,
    olderLoad,
    olderCursor,
    onLoadOlder: props.onLoadOlderTranscript,
  });
  olderPagingRef.current = {
    hasOlder,
    olderLoad,
    olderCursor,
    onLoadOlder: props.onLoadOlderTranscript,
  };
  const composerHostRef = useRef<HTMLDivElement | null>(null);
  const childChat =
    props.subagentTranscript &&
    !props.subagentTranscript.scheduler &&
    !props.subagentTranscript.jobSession
      ? props.subagentTranscript
      : null;
  // A delegated child that takes text gets the message box in the composer
  // slot; a scheduled run or a job session (and a child without a sender)
  // keeps the read-only notice. directMessage is the server's own marker for
  // a child the route accepts text for - it is false on the runtime's own
  // children (memory, the goal verifier) and on unavailable runs.
  const subagentMessaging =
    childChat !== null &&
    childChat.directMessage === true &&
    props.onSubagentMessage !== undefined;
  const isEmpty = props.items.length === 0 && !childChat;
  // One count for the live line and the header control.
  const runningTasks = useMemo(
    () => countRunningTasks(props.backgroundTasks ?? []),
    [props.backgroundTasks],
  );
  const showSkeleton = isEmpty && !!props.sessionLoading;
  const stickToBottomRef = useRef(true);
  // Another conversation is opening: until its rows land on their end, no
  // scroll event - the old rows fading out, the old window still anchoring -
  // may decide the reader left the newest message.
  const openingRef = useRef(false);
  const prevItemsForScrollRef = useRef<TranscriptItem[]>([]);
  const prevPermissionsForScrollRef = useRef(new Set<string>());
  const jumpFrameRef = useRef<number | null>(null);
  const jumpTokenRef = useRef(0);
  const firstJumpRef = useRef<{
    active: boolean;
    awaitingRetry: boolean;
    sawLoading: boolean;
    requestedBeforeCursor: number | string | null;
  }>({
    active: false,
    awaitingRetry: false,
    sawLoading: false,
    requestedBeforeCursor: null,
  });
  // Explicit landing on the first message: preserve across layout-only changes
  // (such as viewport height/surface resizes) until real reader movement or
  // explicit navigation, so returning to a fitting height does not re-enable
  // tail follow and release the loaded first page.
  const heldAtFirstRef = useRef(false);
  const [firstJumpFailed, setFirstJumpFailedState] = useState(false);
  const firstJumpFailedRef = useRef(false);
  firstJumpFailedRef.current = firstJumpFailed;
  const [navigationRevision, setNavigationRevision] = useState(0);
  const [composerReserve, setComposerReserve] = useState(200);
  const [showScrollToBottom, setShowScrollToBottom] = useState(false);
  const [showScrollToTop, setShowScrollToTop] = useState(false);
  // The docked composer expanded over the chat (issue #342): its control
  // stands under the jump to the newest message, which an expanded composer
  // hides.
  const [composerExpanded, setComposerExpanded] = useState(false);
  // Shared by hero and docked composers so disabled files survive the first text turn.
  const [localAttachedFiles, setLocalAttachedFiles] = useState<File[]>([]);
  const attachedFiles = props.attachedFiles ?? localAttachedFiles;
  const setAttachedFiles = props.onAttachedFilesChange ?? setLocalAttachedFiles;
  const promptRecall = usePromptRecall(props);
  const stackedShell = useSyncExternalStore(
    subscribeShellStack,
    snapshotShellStack,
    serverSnapshotShellStack,
  );
  const phoneTier = useSyncExternalStore(
    subscribePhone,
    snapshotPhone,
    serverSnapshotPhone,
  );
  // Telegram sets its launch marker before React mounts and keeps its own dock.
  const phoneChatInner =
    phoneTier &&
    !isEmpty &&
    document.documentElement.dataset.telegramMiniApp !== "true";
  const mobileDocScroll = stackedShell && !phoneChatInner;
  const touchOnly = useSyncExternalStore(
    subscribeTouchOnly,
    snapshotTouchOnly,
    serverSnapshotTouchOnly,
  );
  const titleColumnRef = useRef<HTMLDivElement | null>(null);
  // A quote taken from the transcript goes after the draft, and the caret
  // after the quote (issue #342).
  const draftRef = useRef(props.draft);
  draftRef.current = props.draft;
  const onDraftChangeRef = useRef(props.onDraftChange);
  onDraftChangeRef.current = props.onDraftChange;
  const [quoteEpoch, setQuoteEpoch] = useState(0);
  // The message box's draft, keyed to the session on screen so opening
  // another chat never inherits it; a quote from the transcript appends to
  // it instead of the composer's draft while a delegated child is on screen.
  const [subagentDrafts, setSubagentDrafts] = useState<
    Record<string, { text: string; revision: number }>
  >({});
  const [subagentFiles, setSubagentFiles] = useState<Record<string, File[]>>(
    {},
  );
  const subagentDraft = subagentDrafts[props.sessionId] ?? {
    text: "",
    revision: 0,
  };
  const childChatRef = useRef(childChat);
  childChatRef.current = childChat;
  const childSessionRef = useRef(props.sessionId);
  childSessionRef.current = props.sessionId;
  const quoteSelection = useCallback((text: string) => {
    const quote = quoteMarkdown(text);
    if (!quote) return;
    if (childChatRef.current) {
      const sid = childSessionRef.current;
      setSubagentDrafts((prev) => ({
        ...prev,
        [sid]: {
          text: appendQuoteToDraft(prev[sid]?.text ?? "", quote),
          revision: (prev[sid]?.revision ?? 0) + 1,
        },
      }));
    } else {
      onDraftChangeRef.current(appendQuoteToDraft(draftRef.current, quote));
    }
    setQuoteEpoch((n) => n + 1);
  }, []);
  // The band between the chat header and the docked block: the quote button
  // keeps in it, and the expanded composer grows up to its top.
  const headerBottom = useCallback(
    () => titleColumnRef.current?.getBoundingClientRect().bottom ?? 0,
    [],
  );
  const dockTop = useCallback(
    () =>
      composerHostRef.current?.getBoundingClientRect().top ??
      window.innerHeight,
    [],
  );
  // An expanded composer reaches one step of the top rhythm under the header,
  // its control in that strip with a step on either side: the same distance
  // as from the window's edge to the top bar and from the bar to the header.
  // With an on-screen keyboard that overlays the page (iOS Safari), the
  // visible area may start below the header: the composer keeps to it.
  const expandRoomPx = useCallback(() => {
    const rhythm =
      parseFloat(
        getComputedStyle(document.documentElement).getPropertyValue(
          "--coddy-top-rhythm",
        ),
      ) || 10;
    const visibleTop = window.visualViewport?.offsetTop ?? 0;
    const top = Math.max(headerBottom(), visibleTop);
    return dockTop() - top - rhythm - COMPOSER_EXPAND_BUTTON_PX - rhythm;
  }, [dockTop, headerBottom]);
  const readerAtTailRef = useRef<boolean | null>(null);
  const onReaderAtTailChangeRef = useRef(props.onReaderAtTailChange);
  onReaderAtTailChangeRef.current = props.onReaderAtTailChange;
  const reportReaderAtTail = useCallback((atBottom: boolean) => {
    const atTail = atBottom && (transcriptRef.current?.attached ?? true);
    if (readerAtTailRef.current === atTail) return;
    readerAtTailRef.current = atTail;
    onReaderAtTailChangeRef.current?.(atTail);
  }, []);

  useLayoutEffect(() => {
    if (!phoneChatInner) return;
    const root = document.documentElement;
    const vv = window.visualViewport;
    root.dataset.phoneChatScroll = "inner";
    const apply = () => {
      const bottom = vv ? vv.height + vv.offsetTop : window.innerHeight;
      const valid =
        Number.isFinite(bottom) &&
        Math.round(bottom) > 0 &&
        (!vv || (vv.height > 0 && Math.abs(vv.scale - 1) <= 0.01));
      // Ignore transient invalid measurements and pinch zoom; keep the last
      // usable height (or the CSS fallback if no measurement was usable).
      if (valid) {
        root.style.setProperty(
          "--coddy-phone-chat-height",
          `${Math.round(bottom)}px`,
        );
      }
      // The dock is in flow. Portalled sheets still need the keyboard inset.
      root.style.setProperty(
        "--coddy-keyboard-inset",
        `${valid ? keyboardInset(window) : 0}px`,
      );
    };
    apply();
    window.addEventListener("resize", apply);
    vv?.addEventListener("resize", apply);
    vv?.addEventListener("scroll", apply);
    return () => {
      window.removeEventListener("resize", apply);
      vv?.removeEventListener("resize", apply);
      vv?.removeEventListener("scroll", apply);
      delete root.dataset.phoneChatScroll;
      root.style.removeProperty("--coddy-phone-chat-height");
      root.style.removeProperty("--coddy-keyboard-inset");
    };
  }, [phoneChatInner]);

  useLayoutEffect(() => {
    if (isEmpty || phoneChatInner) return;
    const host = composerHostRef.current;
    if (!host) return;
    const px = (el: Element | null | undefined, prop: string): number => {
      if (!el) return 0;
      const v = parseFloat(getComputedStyle(el).getPropertyValue(prop));
      return Number.isFinite(v) ? v : 0;
    };
    const apply = () => {
      const scroller = messagesRef.current;
      // What stands under the transcript's spacer down to where the scroll
      // content ends: the scroller's own padding, and on the stacked shell,
      // where the document scrolls, every block around it.
      let underContent = px(scroller, "padding-bottom");
      if (mobileDocScroll) {
        for (
          let el = scroller?.parentElement;
          el && el !== document.documentElement;
          el = el.parentElement
        ) {
          underContent += px(el, "padding-bottom");
        }
      }
      const column = scroller?.querySelector(".messages-inner");
      setComposerReserve(
        composerReserveFor({
          blockHeight: host.getBoundingClientRect().height,
          blockPaddingTop: blockEdgePaddingTop(host),
          rowGap: px(column, "row-gap") || 10,
          contentEndAboveBlockEnd:
            underContent - px(host.parentElement, "padding-bottom"),
          // On desktop the tail sat one small step too far above the docked
          // composer. The stacked shell keeps its established spacing.
          endGapReductionPx: mobileDocScroll ? 0 : 5,
        }),
      );
    };
    apply();
    const ro =
      typeof ResizeObserver !== "undefined" ? new ResizeObserver(apply) : null;
    ro?.observe(host);
    return () => ro?.disconnect();
  }, [isEmpty, mobileDocScroll, phoneChatInner, props.tokenUsage]);

  // Whichever surface scrolls, it is read and written through these three, so
  // the follow, the button and the jump never disagree about where the end is.
  const transcriptScrollBottom = useCallback((): number => {
    if (mobileDocScroll) return documentScrollBottom(window);
    const el = messagesRef.current;
    return el ? elementScrollBottom(el) : 0;
  }, [mobileDocScroll]);

  const readTranscriptScrollTop = useCallback((): number => {
    if (mobileDocScroll) return window.scrollY;
    return messagesRef.current?.scrollTop ?? 0;
  }, [mobileDocScroll]);

  const writeTranscriptScrollTop = useCallback(
    (top: number) => {
      if (mobileDocScroll) {
        window.scrollTo({ top, left: 0, behavior: "auto" });
        return;
      }
      const el = messagesRef.current;
      if (el) el.scrollTop = top;
    },
    [mobileDocScroll],
  );

  // Where the last follow put the transcript: its end. The follow's own
  // scroll event is read a frame later, and the transcript may have grown
  // again by then; a position still here is content growing under a parked
  // reader, not the reader leaving the end (syncTranscriptPosition). A jump's
  // frames in between are not a follow.
  const followedTopRef = useRef<number | null>(null);
  const followTranscriptEnd = useCallback(() => {
    writeTranscriptScrollTop(transcriptScrollBottom());
    followedTopRef.current = readTranscriptScrollTop();
  }, [
    readTranscriptScrollTop,
    transcriptScrollBottom,
    writeTranscriptScrollTop,
  ]);

  const setFirstJumpFailed = useCallback((failed: boolean) => {
    if (firstJumpFailedRef.current === failed) return;
    firstJumpFailedRef.current = failed;
    setFirstJumpFailedState(failed);
  }, []);

  const cancelTranscriptJump = useCallback((): boolean => {
    const hadFrame = jumpFrameRef.current !== null;
    if (hadFrame) {
      cancelAnimationFrame(jumpFrameRef.current!);
      jumpFrameRef.current = null;
    }
    const hadPending = firstJumpRef.current.active;
    firstJumpRef.current = {
      active: false,
      awaitingRetry: false,
      sawLoading: false,
      requestedBeforeCursor: null,
    };
    setFirstJumpFailed(false);
    jumpTokenRef.current += 1;
    return hadFrame || hadPending;
  }, [setFirstJumpFailed]);

  const readTranscriptMetrics = useCallback(() => {
    const el = messagesRef.current;
    return mobileDocScroll
      ? documentTranscriptMetrics(window)
      : el
        ? elementTranscriptMetrics(el)
        : null;
  }, [mobileDocScroll]);

  // Reachable top distance uses the actual scroll offset (window.scrollY on
  // the stacked shell), not visualViewport.offsetTop, so panning the visual
  // viewport when layout scrollY is 0 does not show a useless up arrow.
  const isAtFirstMessage = useCallback(
    () =>
      isTranscriptAtTop({ scrollTop: readTranscriptScrollTop() }) &&
      transcriptAtHead() &&
      !olderPagingRef.current.hasOlder,
    [readTranscriptScrollTop],
  );

  // Changing whether older server pages exist can only affect the top jump
  // affordance; running full position sync before initial follow would mark
  // an unfollowed desktop open as scrolled away.
  const syncScrollToTop = useCallback(() => {
    if (
      jumpFrameRef.current !== null ||
      openingRef.current ||
      firstJumpRef.current.active
    ) {
      return;
    }
    if (!mobileDocScroll && !messagesRef.current) return;
    setShowScrollToTop(!isAtFirstMessage());
  }, [isAtFirstMessage, mobileDocScroll]);

  // One reading of the scrollport drives stick-to-bottom and both jump buttons:
  // the bottom button appears when the transcript stops following newest output,
  // and the top button mirrors that 80px band with withheld rows/pages overriding
  // proximity.
  const syncTranscriptPosition = useCallback(
    (updateFollow = true) => {
      // A jump or pending older-page load owns the position while in flight.
      // Reading it mid-flight would flash the buttons or report at-tail and
      // release loaded older pages before the jump lands.
      if (
        jumpFrameRef.current !== null ||
        openingRef.current ||
        firstJumpRef.current.active
      ) {
        return;
      }
      const metrics = readTranscriptMetrics();
      if (!metrics) return;
      const atBottom = isTranscriptAtBottom(metrics);
      const scrollTop = readTranscriptScrollTop();
      // Still where the last follow put it: the end moved away from the reader,
      // the reader did not move, and the next follow (the items, the size of
      // the column) takes it there.
      const followed = followedTopRef.current;
      const unmoved = followed !== null && Math.abs(scrollTop - followed) <= 1;
      // Once the position is somewhere else, the reader moved it: the follow's
      // mark says nothing more until the next follow.
      if (!unmoved) followedTopRef.current = null;
      // A window cut short of the newest rows is not at the newest message,
      // wherever its own end is; a truncated top slice or unloaded server page
      // is likewise not at the first message.
      const atNewest =
        (atBottom || (stickToBottomRef.current && unmoved)) &&
        transcriptAttached();
      const atFirst = isAtFirstMessage();
      if (updateFollow) {
        const holdingFirst =
          heldAtFirstRef.current && atFirst && scrollTop <= 2;
        if (!holdingFirst) {
          heldAtFirstRef.current = false;
        }
        if (!firstJumpFailedRef.current && !holdingFirst) {
          stickToBottomRef.current = atNewest;
          reportReaderAtTail(atBottom);
        }
      }
      setShowScrollToBottom(!atNewest);
      setShowScrollToTop(!atFirst);
    },
    [
      isAtFirstMessage,
      readTranscriptMetrics,
      readTranscriptScrollTop,
      reportReaderAtTail,
    ],
  );

  const animateTranscriptJump = useCallback(
    (direction: "top" | "bottom", token: number) => {
      const from = readTranscriptScrollTop();
      const to = direction === "bottom" ? transcriptScrollBottom() : 0;
      if (direction === "bottom" ? to <= from : from <= 0) {
        // Already at the requested end, or past where this measure puts it:
        // never travel in the opposite direction.
        if (direction === "top") heldAtFirstRef.current = true;
        syncTranscriptPosition();
        return;
      }
      if (motionIsReduced()) {
        writeTranscriptScrollTop(to);
        if (direction === "top") heldAtFirstRef.current = true;
        syncTranscriptPosition();
        return;
      }
      const duration = transcriptJumpDurationMs(to - from);
      const started = performance.now();
      const step = (now: number) => {
        if (jumpTokenRef.current !== token) return;
        const progress = (now - started) / duration;
        // Re-read the end every frame when jumping down so a streaming turn
        // keeps moving the target down without turning back up past `from`.
        const end =
          direction === "bottom" ? Math.max(transcriptScrollBottom(), from) : 0;
        writeTranscriptScrollTop(
          from + (end - from) * easeTranscriptJump(progress),
        );
        if (progress < 1) {
          jumpFrameRef.current = requestAnimationFrame(step);
          return;
        }
        jumpFrameRef.current = null;
        if (direction === "top") heldAtFirstRef.current = true;
        syncTranscriptPosition();
      };
      jumpFrameRef.current = requestAnimationFrame(step);
    },
    [
      readTranscriptScrollTop,
      syncTranscriptPosition,
      transcriptScrollBottom,
      writeTranscriptScrollTop,
    ],
  );

  const jumpToNewestMessage = useCallback(() => {
    if (transcriptControlsBlockedRef.current) return;
    cancelTranscriptJump();
    heldAtFirstRef.current = false;
    setNavigationRevision((n) => n + 1);
    openingRef.current = false;
    const token = jumpTokenRef.current;
    // Reading far up, the newest rows are not rendered: put them back and land
    // on them at once rather than travel through history that is not there.
    const transcript = transcriptRef.current;
    if (transcript && !transcript.attached) {
      stickToBottomRef.current = true;
      setShowScrollToBottom(false);
      transcript.attachToTail(() => {
        if (jumpTokenRef.current !== token) return;
        writeTranscriptScrollTop(transcriptScrollBottom());
        syncTranscriptPosition();
      });
      return;
    }
    stickToBottomRef.current = true;
    setShowScrollToBottom(false);
    animateTranscriptJump("bottom", token);
  }, [
    animateTranscriptJump,
    cancelTranscriptJump,
    syncTranscriptPosition,
    transcriptScrollBottom,
    writeTranscriptScrollTop,
  ]);

  const landOnFirstMessage = useCallback(
    (token: number) => {
      stickToBottomRef.current = false;
      followedTopRef.current = null;
      reportReaderAtTail(false);
      setShowScrollToTop(false);
      const transcript = transcriptRef.current;
      // Earlier rows are unmounted: keep position reports paused until the
      // bounded head slice commits, then write top and sync once.
      if (transcript && !transcript.atHead) {
        firstJumpRef.current.active = true;
        transcript.attachToHead(() => {
          if (jumpTokenRef.current !== token) return;
          firstJumpRef.current.active = false;
          heldAtFirstRef.current = true;
          writeTranscriptScrollTop(0);
          syncTranscriptPosition();
        });
        return;
      }
      firstJumpRef.current.active = false;
      animateTranscriptJump("top", token);
    },
    [
      animateTranscriptJump,
      reportReaderAtTail,
      syncTranscriptPosition,
      writeTranscriptScrollTop,
    ],
  );

  const jumpToFirstMessage = useCallback(() => {
    if (transcriptControlsBlockedRef.current) return;
    const paging = olderPagingRef.current;
    if (
      firstJumpRef.current.active &&
      (!paging.hasOlder || paging.olderLoad === "loading")
    ) {
      return;
    }
    cancelTranscriptJump();
    heldAtFirstRef.current = false;
    setNavigationRevision((n) => n + 1);
    openingRef.current = false;
    stickToBottomRef.current = false;
    followedTopRef.current = null;
    // Tell App we left the tail before loading older pages so loaded history
    // is not released back to the tail.
    reportReaderAtTail(false);
    const token = jumpTokenRef.current;
    if (paging.hasOlder && paging.onLoadOlder) {
      const trigger = paging.olderLoad !== "loading";
      firstJumpRef.current = {
        active: true,
        awaitingRetry: paging.olderLoad === "error",
        sawLoading: paging.olderLoad === "loading",
        requestedBeforeCursor: trigger ? paging.olderCursor : null,
      };
      if (trigger) paging.onLoadOlder();
      return;
    }
    landOnFirstMessage(token);
  }, [cancelTranscriptJump, landOnFirstMessage, reportReaderAtTail]);

  const lastHasOlderRef = useRef(hasOlder);
  useEffect(() => {
    const hasOlderChanged = lastHasOlderRef.current !== hasOlder;
    lastHasOlderRef.current = hasOlder;
    if (olderLoad !== "error") {
      firstJumpRef.current.awaitingRetry = false;
      setFirstJumpFailed(false);
    }
    if (firstJumpRef.current.active) {
      if (!hasOlder) {
        // The old tail is still mounted until attachToHead commits. Keep
        // position reports paused until the jump owns the new scrollport.
        firstJumpRef.current.awaitingRetry = false;
        firstJumpRef.current.sawLoading = false;
        firstJumpRef.current.requestedBeforeCursor = null;
        landOnFirstMessage(jumpTokenRef.current);
        return;
      }
      if (olderLoad === "loading") {
        firstJumpRef.current.sawLoading = true;
        return;
      }
      if (olderLoad === "error") {
        if (firstJumpRef.current.awaitingRetry) return;
        firstJumpRef.current.active = false;
        firstJumpRef.current.sawLoading = false;
        firstJumpRef.current.requestedBeforeCursor = null;
        setFirstJumpFailed(true);
        if (!isEmpty) syncTranscriptPosition();
        return;
      }
      const requested = firstJumpRef.current.requestedBeforeCursor;
      const advanced =
        requested === null
          ? true
          : typeof requested === "number" && typeof olderCursor === "number"
            ? olderCursor < requested
            : requested !== olderCursor;
      if (olderLoad === "idle" && advanced) {
        firstJumpRef.current.sawLoading = false;
        firstJumpRef.current.requestedBeforeCursor = olderCursor;
        olderPagingRef.current.onLoadOlder?.();
        return;
      }
      if (olderLoad === "idle" && firstJumpRef.current.sawLoading) {
        firstJumpRef.current.active = false;
        firstJumpRef.current.sawLoading = false;
        firstJumpRef.current.requestedBeforeCursor = null;
        if (!isEmpty) syncTranscriptPosition();
      }
      return;
    }
    if (hasOlderChanged && !isEmpty) syncScrollToTop();
  }, [
    isEmpty,
    hasOlder,
    olderLoad,
    olderCursor,
    landOnFirstMessage,
    setFirstJumpFailed,
    syncScrollToTop,
    syncTranscriptPosition,
  ]);

  // The reader reaching for the wheel, a finger, the scrollbar or scroll keys
  // always wins over a jump still in the air or waiting on older pages.
  useEffect(() => {
    const ignoredTarget = (target: EventTarget | null) =>
      target instanceof Element &&
      target.closest(
        '[data-testid="chat-scroll-top"], [data-testid="chat-scroll-bottom"], [data-testid="chat-scroll-top-error"]',
      ) !== null;
    const takeOver = (e: Event) => {
      if (
        e.type !== "wheel" &&
        e.type !== "touchmove" &&
        ignoredTarget(e.target)
      ) {
        return;
      }
      if (cancelTranscriptJump()) syncTranscriptPosition();
    };
    const onKeyDown = (e: KeyboardEvent) => {
      if (
        ![
          "ArrowUp",
          "ArrowDown",
          "PageUp",
          "PageDown",
          "Home",
          "End",
          " ",
        ].includes(e.key)
      ) {
        return;
      }
      if (e.target instanceof Element) {
        if (
          e.target.closest(
            'input, textarea, select, [contenteditable="true"], [contenteditable=""]',
          )
        ) {
          return;
        }
        if (e.key === " " && e.target.closest('button, [role="button"]')) {
          return;
        }
      }
      if (cancelTranscriptJump()) syncTranscriptPosition();
    };
    const passive = { passive: true } as const;
    window.addEventListener("wheel", takeOver, passive);
    window.addEventListener("touchstart", takeOver, passive);
    window.addEventListener("touchmove", takeOver, passive);
    window.addEventListener("pointerdown", takeOver, passive);
    window.addEventListener("mousedown", takeOver, passive);
    window.addEventListener("keydown", onKeyDown);
    return () => {
      window.removeEventListener("wheel", takeOver);
      window.removeEventListener("touchstart", takeOver);
      window.removeEventListener("touchmove", takeOver);
      window.removeEventListener("pointerdown", takeOver);
      window.removeEventListener("mousedown", takeOver);
      window.removeEventListener("keydown", onKeyDown);
    };
  }, [cancelTranscriptJump, syncTranscriptPosition]);

  const followIfParked = useCallback(() => {
    if (
      jumpFrameRef.current !== null ||
      firstJumpRef.current.active ||
      (!openingRef.current && !stickToBottomRef.current)
    ) {
      return;
    }
    openingRef.current = false;
    stickToBottomRef.current = true;
    followTranscriptEnd();
    syncTranscriptPosition();
  }, [followTranscriptEnd, syncTranscriptPosition]);

  const documentFollowFrameRef = useRef<number | null>(null);
  const scheduleDocumentFollow = useCallback(() => {
    if (documentFollowFrameRef.current !== null) return;
    // The document takes its new height after layout, not on this tick.
    documentFollowFrameRef.current = requestAnimationFrame(() => {
      documentFollowFrameRef.current = requestAnimationFrame(() => {
        documentFollowFrameRef.current = null;
        followIfParked();
      });
    });
  }, [followIfParked]);

  const scrollSurface = isEmpty
    ? "none"
    : phoneChatInner
      ? "phone"
      : mobileDocScroll
        ? "document"
        : "element";
  const lastScrollSurfaceRef = useRef<typeof scrollSurface | null>(null);
  useLayoutEffect(() => {
    return () => {
      // No animation or deferred write may measure or scroll the old surface
      // after the tier, the conversation or the empty state has changed.
      cancelTranscriptJump();
      if (documentFollowFrameRef.current !== null) {
        cancelAnimationFrame(documentFollowFrameRef.current);
        documentFollowFrameRef.current = null;
      }
      followedTopRef.current = null;
      lastScrollSurfaceRef.current = null;
    };
  }, [cancelTranscriptJump, props.sessionId, scrollSurface]);

  // Another conversation opens on its newest message, wherever the reader left
  // the last one: the follow below then lands on the end of the new rows
  // instead of keeping the offset the previous transcript was read at. It runs
  // before that follow (a layout effect), in the render the id changes. A
  // generation reset on the same session (reload, rewind, compaction) also
  // invalidates any in-flight jump or pending older-page request.
  const openedSessionIdRef = useRef(props.sessionId);
  const transcriptGenRef = useRef(props.transcriptGeneration ?? 0);
  useLayoutEffect(() => {
    const nextGen = props.transcriptGeneration ?? 0;
    const sessionChanged = openedSessionIdRef.current !== props.sessionId;
    const genChanged = transcriptGenRef.current !== nextGen;
    if (!sessionChanged && !genChanged) return;
    openedSessionIdRef.current = props.sessionId;
    transcriptGenRef.current = nextGen;
    cancelTranscriptJump();
    heldAtFirstRef.current = false;
    if (sessionChanged) {
      stickToBottomRef.current = true;
      openingRef.current = true;
      setShowScrollToBottom(false);
      setShowScrollToTop(false);
      setComposerExpanded(false);
    }
  }, [props.sessionId, props.transcriptGeneration, cancelTranscriptJump]);

  useEffect(() => {
    if (props.sessionFadingOut) return;
    const oldSurface = lastScrollSurfaceRef.current;
    lastScrollSurfaceRef.current = scrollSurface;
    if (isEmpty) {
      stickToBottomRef.current = true;
      heldAtFirstRef.current = false;
      setShowScrollToBottom(false);
      setShowScrollToTop(false);
      setFirstJumpFailed(false);
      return;
    }
    const prev = prevItemsForScrollRef.current;
    prevItemsForScrollRef.current = props.items;
    // Polling replaces task rows even when nothing changed. Only a newly
    // waiting call should follow the reader, never an elapsed-time update.
    const permissions = new Set(
      (props.backgroundTasks ?? [])
        .filter(isAwaitingPermission)
        .map((task) =>
          JSON.stringify([
            task.id,
            task.pending_permission?.sessionId,
            task.pending_permission?.toolCall.toolCallId,
          ]),
        ),
    );
    const newPermission = [...permissions].some(
      (key) => !prevPermissionsForScrollRef.current.has(key),
    );
    prevPermissionsForScrollRef.current = permissions;
    const opening = openingRef.current;
    if (
      !opening &&
      !newPermission &&
      oldSurface === scrollSurface &&
      !transcriptItemsAffectAutoScroll(prev, props.items)
    ) {
      return;
    }
    // A jump already chases its target; a hard scroll here would fight it.
    if (jumpFrameRef.current !== null || firstJumpRef.current.active) return;
    // Content grew under a reader who scrolled away: leave them where they are
    // and re-read the position, which is what reveals the button mid-stream.
    if (!opening && !stickToBottomRef.current) {
      syncTranscriptPosition();
      return;
    }
    if (mobileDocScroll) {
      scheduleDocumentFollow();
      return;
    }
    followIfParked();
  }, [
    props.items,
    props.backgroundTasks,
    props.sessionId,
    props.sessionFadingOut,
    isEmpty,
    mobileDocScroll,
    scheduleDocumentFollow,
    scrollSurface,
    setFirstJumpFailed,
    syncTranscriptPosition,
    followIfParked,
  ]);

  // The reserve under the transcript is the height of the block over it, and a
  // usage banner rises into that block after the transcript is on screen (the
  // usage read answers later). A transcript parked at its newest message stays
  // there as the tail grows, or the last lines of the answer end up under the
  // banner; a reader who scrolled away keeps their place.
  const lastReserveRef = useRef(composerReserve);
  useLayoutEffect(() => {
    if (composerReserve === lastReserveRef.current) return;
    lastReserveRef.current = composerReserve;
    if (
      isEmpty ||
      phoneChatInner ||
      !stickToBottomRef.current ||
      jumpFrameRef.current !== null ||
      firstJumpRef.current.active
    ) {
      return;
    }
    if (mobileDocScroll) {
      scheduleDocumentFollow();
      return;
    }
    followTranscriptEnd();
  }, [
    composerReserve,
    isEmpty,
    mobileDocScroll,
    phoneChatInner,
    scheduleDocumentFollow,
    followTranscriptEnd,
  ]);

  // The transcript also changes its height with no new item - the todo
  // checklist comes in, folds and leaves by its height, the live line comes
  // and goes - while the follow above runs on new items only. A transcript parked at its newest
  // message stays there through every such change, or its last lines slide
  // under the composer and the next reading of the position decides the
  // reader left the end; a reader who scrolled away keeps their place.
  useLayoutEffect(() => {
    if (isEmpty || typeof ResizeObserver === "undefined") return;
    const column = messagesRef.current?.querySelector(".messages-inner");
    if (!column) return;
    // A row the reader opens or folds grows the column too, and that is the
    // reader's doing: following it would take the row's head off the screen.
    // The checklist's head is the exception, since its list belongs at the end.
    let readerActedAt = -Infinity;
    const noteReader = (e: Event) => {
      const target = e.target as Element | null;
      if (target?.closest?.("[data-testid=todo-checklist]")) return;
      readerActedAt = performance.now();
    };
    // A click comes without a pointerdown from assistive technology and from
    // code; it still lands before the row it opens grows.
    const readerEvents = ["pointerdown", "keydown", "click"] as const;
    for (const type of readerEvents) {
      column.addEventListener(type, noteReader, true);
    }
    const ro = new ResizeObserver(() => {
      if (
        jumpFrameRef.current !== null ||
        firstJumpRef.current.active ||
        openingRef.current ||
        sessionFadingOutRef.current
      ) {
        return;
      }
      if (!stickToBottomRef.current) {
        syncTranscriptPosition(false);
        return;
      }
      if (performance.now() - readerActedAt < READER_RESIZE_WINDOW_MS) {
        // Not a follow: the end moved away because the reader opened
        // something, and the position says so.
        followedTopRef.current = null;
        syncTranscriptPosition();
        return;
      }
      followTranscriptEnd();
      syncTranscriptPosition();
    });
    ro.observe(column);
    return () => {
      ro.disconnect();
      for (const type of readerEvents) {
        column.removeEventListener(type, noteReader, true);
      }
    };
  }, [isEmpty, followTranscriptEnd, syncTranscriptPosition]);

  // Keep following through viewport, keyboard, and dock resizes on any element
  // scrollport (desktop and phone inner scroll), without moving someone who
  // has scrolled away, and keep both jump controls in sync with the position.
  useLayoutEffect(() => {
    const port = messagesRef.current;
    if (
      isEmpty ||
      mobileDocScroll ||
      !port ||
      typeof ResizeObserver === "undefined"
    ) {
      return;
    }
    const observer = new ResizeObserver(() => {
      if (
        openingRef.current ||
        jumpFrameRef.current !== null ||
        firstJumpRef.current.active ||
        sessionFadingOutRef.current
      ) {
        return;
      }
      if (stickToBottomRef.current) followTranscriptEnd();
      syncTranscriptPosition();
    });
    observer.observe(port);
    return () => observer.disconnect();
  }, [isEmpty, mobileDocScroll, followTranscriptEnd, syncTranscriptPosition]);

  useEffect(() => {
    if (isEmpty) return;
    const onScroll = () => {
      // Prepending older rows can adjust scrollTop without reader input.
      syncTranscriptPosition();
    };
    if (mobileDocScroll) {
      window.addEventListener("scroll", onScroll, { passive: true });
      return () => window.removeEventListener("scroll", onScroll);
    }
    const el = messagesRef.current;
    el?.addEventListener("scroll", onScroll, { passive: true });
    return () => el?.removeEventListener("scroll", onScroll);
  }, [isEmpty, mobileDocScroll, syncTranscriptPosition]);

  // On the stacked shell the composer block is fixed to the bottom of the
  // layout viewport, which an overlaying on-screen keyboard covers (iOS Safari
  // ignores interactive-widget=resizes-content): the block rode under the
  // keyboard, scroll-to-bottom button included. --coddy-keyboard-inset lifts it
  // by what the keyboard hides (styles/shell/_stacked.scss), and the reader's position is read
  // again, since the keyboard changes how much of the transcript is in view.
  useLayoutEffect(() => {
    if (!mobileDocScroll) return undefined;
    const vv = window.visualViewport;
    if (!vv) return undefined;
    const root = document.documentElement;
    const apply = () => {
      root.style.setProperty(
        "--coddy-keyboard-inset",
        `${keyboardInset(window)}px`,
      );
      if (!isEmpty) syncTranscriptPosition();
    };
    apply();
    vv.addEventListener("resize", apply);
    vv.addEventListener("scroll", apply);
    return () => {
      vv.removeEventListener("resize", apply);
      vv.removeEventListener("scroll", apply);
      root.style.removeProperty("--coddy-keyboard-inset");
    };
  }, [isEmpty, mobileDocScroll, syncTranscriptPosition]);

  // A child session takes prompts only on the dedicated subagent-message
  // route: a delegated child gets the message box in the composer's slot, and
  // a scheduled run, a job session or a child without a sender gets the
  // read-only notice, in both the hero and the docked layout. The notice
  // carries the context ring. An archived conversation takes the same slot
  // for a different reason: the server would accept the prompt, and accepting
  // it would quietly undo the operator's own "not now".
  const readOnlyNotice =
    props.subagentTranscript && !subagentMessaging ? (
      <SubagentReadOnlyNotice
        meta={props.subagentTranscript}
        reasoningLevels={
          props.llmReasoningLevelsByModel?.[
            props.subagentTranscript.model ?? ""
          ]
        }
        {...(props.contextModels !== undefined
          ? { contextModels: props.contextModels }
          : {})}
        {...(props.sessionContextWindow != null
          ? { sessionContextWindow: props.sessionContextWindow }
          : {})}
        {...(props.contextBreakdown !== undefined
          ? { contextBreakdown: props.contextBreakdown }
          : {})}
        {...(props.tokenUsage !== undefined
          ? { tokenUsage: props.tokenUsage }
          : {})}
        {...(props.compactionSettings !== undefined
          ? { compactionSettings: props.compactionSettings }
          : {})}
        docked={!isEmpty}
        {...(props.onContextRingOpen
          ? { onContextRingOpen: props.onContextRingOpen }
          : {})}
        {...(props.onOpenSession ? { onOpenSession: props.onOpenSession } : {})}
      />
    ) : props.sessionArchived ? (
      <ArchivedSessionNotice
        onUnarchive={() => props.onUnarchiveSession?.()}
        {...(props.unarchiving ? { busy: true } : {})}
      />
    ) : null;

  const childContextLimit = contextLimitForSessionModel({
    model: childChat?.model,
    models: props.contextModels ?? [],
    sessionWindow: props.sessionContextWindow ?? null,
  });

  const subagentBox =
    subagentMessaging && childChat ? (
      <SubagentMessageBox
        key={props.sessionId}
        meta={childChat}
        sessionId={props.sessionId}
        sessionLoading={props.sessionLoading}
        modes={props.modes}
        {...(props.llmModels ? { llmModels: props.llmModels } : {})}
        llmModelMultimodal={
          props.subagentModelCapabilities?.multimodal === true
        }
        llmModelImageGen={
          props.subagentModelCapabilities?.imageGeneration === true
        }
        tokenUsage={props.tokenUsage}
        {...(childContextLimit !== null
          ? { maxContextTokens: childContextLimit }
          : {})}
        {...(props.contextBreakdown !== undefined
          ? { contextBreakdown: props.contextBreakdown }
          : {})}
        {...(props.onContextRingOpen
          ? { onContextRingOpen: props.onContextRingOpen }
          : {})}
        draft={subagentDraft.text}
        onDraftChange={(v) => {
          const sid = props.sessionId;
          setSubagentDrafts((prev) => ({
            ...prev,
            [sid]: { text: v, revision: (prev[sid]?.revision ?? 0) + 1 },
          }));
        }}
        attachedFiles={subagentFiles[props.sessionId] ?? []}
        onAttachedFilesChange={(action) => {
          const sid = props.sessionId;
          setSubagentFiles((prev) => ({
            ...prev,
            [sid]:
              typeof action === "function" ? action(prev[sid] ?? []) : action,
          }));
        }}
        onSend={async (text, files) => {
          const sid = props.sessionId;
          const revision = subagentDraft.revision;
          await props.onSubagentMessage!(text, files);
          if (files?.length)
            setSubagentFiles((prev) => ({
              ...prev,
              [sid]: (prev[sid] ?? []).filter(
                (file) =>
                  !files.some(
                    (sent) => attachmentOrigin(sent) === attachmentOrigin(file),
                  ),
              ),
            }));
          setSubagentDrafts((prev) =>
            prev[sid]?.revision === revision
              ? { ...prev, [sid]: { text: "", revision: revision + 1 } }
              : prev,
          );
        }}
        reasoningLevels={
          props.llmReasoningLevelsByModel?.[childChat.model ?? ""]
        }
        caretToEndEpoch={quoteEpoch}
        expanded={composerExpanded}
        expandRoomPx={expandRoomPx}
        onExpandedChange={setComposerExpanded}
      />
    ) : null;

  // What git reports for the chat's folder, counted by the bar over the
  // composer, whose count opens the edits window. Every finished tool call may
  // have written a file.
  const workingCopy = useWorkingCopy(props.sessionId ?? "", {
    // Outside a git repository there is no count to show, and no plate.
    enabled: !!props.onOpenEdits && props.workspaceCtx?.is_git_repo !== false,
    toolActivity: finishedToolCalls(props.items),
  });
  // Once the chat runs, where it works is a fact rather than a choice: a plate
  // joined to the top of the composer card names it.
  // The plate of a running chat is git's - the repository, the branch, the
  // count - so a folder outside any repository has none, unless the session
  // has a goal: the plate carries the goal mark (left of the count), and then
  // names the folder alone.
  const hasGoal = !!props.goalActions && !!props.goal;
  const workspaceCtx = props.workspaceCtx;
  const workspaceBar =
    !readOnlyNotice &&
    props.sessionId &&
    props.workspaceLocked &&
    workspaceCtx &&
    (workspaceCtx.is_git_repo ||
      hasGoal ||
      !!workspaceCtx.group?.folders?.length)
      ? (goalMark: ReactNode) => (
          <WorkspaceBar
            context={workspaceCtx}
            workingCopy={workingCopy}
            onOpenEdits={props.onOpenEdits}
            goal={goalMark}
          />
        )
      : undefined;
  // The Files window belongs to a chat, so it opens only once one exists.
  // The chat whose workspace the paths of its transcript are looked up in:
  // a path an answer names, and the source of a shared file, open in the
  // Files window once the server says they are files there.
  const filesScope = useMemo(
    () =>
      props.sessionId && props.chatWorkspacePath
        ? { sessionId: props.sessionId, workspacePath: props.chatWorkspacePath }
        : null,
    [props.sessionId, props.chatWorkspacePath],
  );
  const openFiles = props.sessionId
    ? (props.onOpenFiles ?? (() => openWorkspaceFile()))
    : undefined;

  const messageListProps: Omit<
    MessageListProps,
    "items" | "renderStart" | "renderEnd"
  > = {
    ...(props.userMsgIndexBase
      ? { userMsgIndexBase: props.userMsgIndexBase }
      : {}),
    sessionId: props.sessionId,
    generating: props.generating === true,
    ...(props.pathRoots !== undefined ? { pathRoots: props.pathRoots } : {}),
    ...(props.turnProgress ? { turnProgress: props.turnProgress } : {}),
    ...(props.todoPlan ? { todoPlan: props.todoPlan } : {}),
    ...(runningTasks > 0 ? { runningTasks } : {}),
    ...(props.onOpenBackgroundTasks
      ? { onOpenTasks: props.onOpenBackgroundTasks }
      : {}),
    ...(props.onRetryLast ? { onRetryLast: props.onRetryLast } : {}),
    ...(props.onFetchToolCallFull
      ? { onFetchToolCallFull: props.onFetchToolCallFull }
      : {}),
    ...(props.onQuestionPromptResolved
      ? { onQuestionPromptResolved: props.onQuestionPromptResolved }
      : {}),
    ...(props.onPermissionPromptResolved
      ? {
          onPermissionPromptResolved: props.onPermissionPromptResolved,
        }
      : {}),
    ...(props.onPlanDocumentExpanded
      ? { onPlanDocumentExpanded: props.onPlanDocumentExpanded }
      : {}),
    ...(props.onPlanDocumentRun
      ? { onPlanDocumentRun: props.onPlanDocumentRun }
      : {}),
    ...(props.onPlanDocumentDiscard
      ? { onPlanDocumentDiscard: props.onPlanDocumentDiscard }
      : {}),
    ...(props.onEdit ? { onEdit: props.onEdit } : {}),
    ...(props.editingUserMsgIdx !== undefined
      ? { editingUserMsgIdx: props.editingUserMsgIdx }
      : {}),
    ...(props.rewindUndoUserMsgIdx !== undefined && props.onUndoEdit
      ? {
          rewindUndoUserMsgIdx: props.rewindUndoUserMsgIdx,
          onUndoEdit: props.onUndoEdit,
          ...(props.rewindUndoBusy ? { undoEditBusy: true } : {}),
        }
      : {}),
    ...(props.knownSkillNames
      ? { knownSkillNames: props.knownSkillNames }
      : {}),
    ...(props.backgroundTasksByToolCallId
      ? {
          backgroundTasksByToolCallId: props.backgroundTasksByToolCallId,
        }
      : {}),
    ...(props.backgroundTasks
      ? { backgroundTasks: props.backgroundTasks }
      : {}),
    ...(props.backgroundNowMs !== undefined
      ? { backgroundNowMs: props.backgroundNowMs }
      : {}),
    ...(props.onMentionArtifact
      ? { onMentionArtifact: props.onMentionArtifact }
      : {}),
  };

  const slots = useExtensionSlots(
    {
      sessionId: props.sessionId || null,
      title: props.title,
      workspace: props.workspaceCtx?.path ?? "",
      branch: props.workspaceCtx?.branch ?? "",
      generating: !!props.generating,
      runningTasks,
      changes: workingCopy.changes.files,
    },
    {
      ...props.slotCommands,
      session: props.onOpenSession,
      ...(props.sessionId
        ? {
            ...(openFiles ? { files: openFiles } : {}),
            ...(props.onOpenTerminal ? { terminal: props.onOpenTerminal } : {}),
            ...(props.onOpenBackgroundTasks
              ? { tasks: props.onOpenBackgroundTasks }
              : {}),
            ...(props.onOpenEdits ? { edits: props.onOpenEdits } : {}),
          }
        : {}),
    },
    finishedToolCalls(props.items),
    (message) =>
      props.onDraftChange([props.draft, message].filter(Boolean).join("\n")),
  );
  const mainClassName = [
    "main",
    isEmpty && !showSkeleton ? "is-empty" : "",
    props.sessionFadingOut ? "session-fading-out" : "",
  ]
    .filter(Boolean)
    .join(" ");

  const main = (
    <main className={mainClassName}>
      {props.workspaceTabs}
      {slots.region("workspace.header")}
      {showSkeleton ? (
        <div className="chat-skeleton" aria-hidden="true">
          <div className="chat-skeleton-header">
            <div
              className="chat-skeleton-bar"
              style={{ width: "180px", height: "18px", borderRadius: "6px" }}
            />
          </div>
          <div className="chat-skeleton-messages">
            <div className="chat-skeleton-row chat-skeleton-row--user">
              <div
                className="chat-skeleton-bar"
                style={{
                  width: "220px",
                  height: "38px",
                  borderRadius: "12px",
                }}
              />
            </div>
            <div className="chat-skeleton-row">
              <div
                className="chat-skeleton-bar"
                style={{ width: "78%", height: "14px", borderRadius: "6px" }}
              />
              <div
                className="chat-skeleton-bar"
                style={{ width: "62%", height: "14px", borderRadius: "6px" }}
              />
              <div
                className="chat-skeleton-bar"
                style={{ width: "70%", height: "14px", borderRadius: "6px" }}
              />
            </div>
            <div className="chat-skeleton-row chat-skeleton-row--user">
              <div
                className="chat-skeleton-bar"
                style={{
                  width: "160px",
                  height: "38px",
                  borderRadius: "12px",
                }}
              />
            </div>
            <div className="chat-skeleton-row">
              <div
                className="chat-skeleton-bar"
                style={{ width: "72%", height: "14px", borderRadius: "6px" }}
              />
              <div
                className="chat-skeleton-bar"
                style={{ width: "50%", height: "14px", borderRadius: "6px" }}
              />
            </div>
          </div>
          <div className="chat-skeleton-bar chat-skeleton-composer" />
        </div>
      ) : isEmpty ? (
        <div className="hero" id="hero">
          {slots.region(
            "home.welcome",
            <h1 className="hero-title">
              {(() => {
                const verb = t(`chat.heroVerb.${props.heroAccentVerb}`);
                // A sentinel that cannot occur in translated copy, so the split finds the
                // {verb} slot itself rather than the first space of the sentence.
                const marker = "\u0000";
                const full = t("chat.heroTitle", { verb: marker });
                const i = full.indexOf(marker);
                const before = i >= 0 ? full.slice(0, i) : full;
                const after = i >= 0 ? full.slice(i + marker.length) : "";
                return (
                  <span className="hero-title-muted">
                    {before}
                    <span
                      className="hero-title-accent"
                      data-testid="hero-title-accent"
                    >
                      {verb}
                    </span>
                    {after}
                  </span>
                );
              })()}
            </h1>,
          )}
          <div className="hero-composer">
            {slots.region("composer.before")}
            {readOnlyNotice || subagentBox ? null : (
              <UsageBanner
                usage={props.providerUsage}
                modelId={props.llmModel ?? ""}
                {...(props.usageBannerDismissedKey
                  ? { dismissedKey: props.usageBannerDismissedKey }
                  : {})}
                {...(props.onUsageBannerDismiss
                  ? { onDismiss: props.onUsageBannerDismiss }
                  : {})}
              />
            )}
            {subagentBox ?? readOnlyNotice ?? (
              <Composer
                value={props.draft}
                isEmpty={true}
                providerUsage={props.providerUsage ?? null}
                attachedFiles={attachedFiles}
                onAttachedFilesChange={setAttachedFiles}
                focusEpoch={props.heroComposerFocusEpoch}
                sessionId={props.sessionId}
                workspacePath={props.chatWorkspacePath ?? ""}
                contextIdle={!props.sessionId}
                mode={props.mode}
                modes={props.modes}
                tokenUsage={props.tokenUsage}
                {...(props.contextPct !== undefined
                  ? { contextPct: props.contextPct }
                  : {})}
                {...(props.maxContextTokens !== undefined
                  ? { maxContextTokens: props.maxContextTokens }
                  : {})}
                {...(props.contextBreakdown !== undefined
                  ? { contextBreakdown: props.contextBreakdown }
                  : {})}
                compactionSettings={props.compactionSettings}
                onContextCompacted={props.onContextCompacted}
                {...(props.llmModels !== undefined &&
                props.llmModels.length > 0 &&
                props.onLlmModelChange !== undefined
                  ? {
                      llmModels: props.llmModels,
                      llmModel: props.llmModel,
                      onLlmModelChange: props.onLlmModelChange,
                      llmModelMultimodal: props.llmModelMultimodal,
                      ...(props.llmReasoningLevelsByModel !== undefined
                        ? {
                            llmReasoningLevelsByModel:
                              props.llmReasoningLevelsByModel,
                          }
                        : {}),
                      ...(props.llmReasoningLevels !== undefined &&
                      props.llmReasoningLevels.length > 0 &&
                      props.onLlmReasoningChange !== undefined
                        ? {
                            llmReasoningLevels: props.llmReasoningLevels,
                            llmReasoning: props.llmReasoning,
                            onLlmReasoningChange: props.onLlmReasoningChange,
                          }
                        : {}),
                    }
                  : {})}
                onModeChange={props.onModeChange}
                {...(props.permissionMode !== undefined
                  ? { permissionMode: props.permissionMode }
                  : {})}
                {...(props.configuredPermissionMode !== undefined
                  ? {
                      configuredPermissionMode: props.configuredPermissionMode,
                    }
                  : {})}
                {...(props.onPermissionModeChange
                  ? { onPermissionModeChange: props.onPermissionModeChange }
                  : {})}
                serviceTierControl={props.serviceTierControl}
                {...(props.toolsetControl
                  ? { toolsetControl: props.toolsetControl }
                  : {})}
                {...(props.settingsOverrides
                  ? { settingsOverrides: props.settingsOverrides }
                  : {})}
                {...(props.goalActions
                  ? {
                      goal: props.goal ?? null,
                      goalActions: props.goalActions,
                    }
                  : {})}
                onChange={props.onDraftChange}
                onSend={props.onSend}
                {...(props.onDocsCommand
                  ? { onDocsCommand: props.onDocsCommand }
                  : {})}
                {...(props.onMCPCommand
                  ? { onMCPCommand: props.onMCPCommand }
                  : {})}
                {...(props.onContextRingOpen
                  ? { onContextRingOpen: props.onContextRingOpen }
                  : {})}
                {...(props.generating === true && props.onStop !== undefined
                  ? { generating: true, onStop: props.onStop }
                  : {})}
                {...(props.onQueue
                  ? {
                      queuedMessages: props.queuedMessages ?? [],
                      onQueue: props.onQueue,
                      ...(props.queueMode
                        ? { queueMode: props.queueMode }
                        : {}),
                      ...(props.onQueueModeChange
                        ? { onQueueModeChange: props.onQueueModeChange }
                        : {}),
                      ...(props.onSetQueuedMode
                        ? { onSetQueuedMode: props.onSetQueuedMode }
                        : {}),
                      ...(props.onCancelQueued
                        ? { onCancelQueued: props.onCancelQueued }
                        : {}),
                    }
                  : {})}
                {...(props.knownSkillNames
                  ? { knownSkillNames: props.knownSkillNames }
                  : {})}
                {...(props.onWorkspacePickFolder
                  ? {
                      workspaceCtx: props.workspaceCtx ?? null,
                      worktreePref: props.worktreePref ?? false,
                      workspaceLocked: props.workspaceLocked ?? false,
                      workspaceGroupControl: props.workspaceGroupControl,
                      onWorkspacePickFolder: props.onWorkspacePickFolder,
                      onWorkspacePickBranch: props.onWorkspacePickBranch,
                      onWorkspaceCreateBranch: props.onWorkspaceCreateBranch,
                      onWorkspaceRefreshBranches:
                        props.onWorkspaceRefreshBranches,
                      onWorktreeToggle: props.onWorktreeToggle,
                    }
                  : {})}
              />
            )}
            {props.startNotice ? (
              <p
                className="hero-start-notice"
                role="alert"
                data-testid="hero-start-notice"
              >
                {props.startNotice}
              </p>
            ) : null}
          </div>
          <HeroFooter />
        </div>
      ) : (
        <div
          className="chat-stack"
          style={
            {
              "--chat-composer-reserve": `${phoneChatInner ? 0 : composerReserve}px`,
            } as CSSProperties
          }
        >
          <div
            id="messages"
            className="chat-scroll"
            aria-live="polite"
            ref={messagesRef}
          >
            <div className="chat-scroll-sticky-head">
              <div className="chat-title-column" ref={titleColumnRef}>
                <ChatHeader
                  {...(childChat ? { subagentName: childChat.name } : {})}
                  title={props.title}
                  {...(props.headerTitle !== undefined
                    ? { displayTitle: props.headerTitle }
                    : {})}
                  titlePending={props.titlePending === true}
                  editable={true}
                  onTitleSave={props.onTitleSave}
                  {...(props.onOpenBackgroundTasks
                    ? {
                        tasks: props.backgroundTasks ?? [],
                        // The header menu is where a view was opened from, so
                        // picking it again puts it away.
                        onOpenTasks:
                          props.backgroundTasksOpen === true &&
                          props.onCloseBackgroundTasks
                            ? props.onCloseBackgroundTasks
                            : props.onOpenBackgroundTasks,
                        tasksOpen: props.backgroundTasksOpen === true,

                        ...(openFiles
                          ? {
                              onOpenFiles: openFiles,
                              filesOpen: props.filesOpen === true,
                              ...(props.onOpenTerminal
                                ? {
                                    onOpenTerminal: props.onOpenTerminal,
                                    terminalOpen: props.terminalOpen === true,
                                  }
                                : {}),
                            }
                          : {}),
                      }
                    : {})}
                />
                {props.sessionId && !childChat ? (
                  <PromptHistory
                    key={`${props.sessionId}:${props.transcriptGeneration ?? 0}`}
                    scroller={messagesRef}
                    sessionId={props.sessionId}
                    items={props.items}
                    base={props.userMsgIndexBase ?? 0}
                    olderLoad={props.olderTranscriptLoad ?? "idle"}
                    navigationRevision={navigationRevision}
                    onSelect={() => {
                      if (transcriptControlsBlockedRef.current) return;
                      cancelTranscriptJump();
                      heldAtFirstRef.current = false;
                    }}
                    loadOlder={() => {
                      if (!transcriptControlsBlockedRef.current) {
                        props.onLoadOlderTranscript?.();
                      }
                    }}
                    jump={(id, smooth) => {
                      if (transcriptControlsBlockedRef.current) return false;
                      cancelTranscriptJump();
                      heldAtFirstRef.current = false;
                      return (
                        transcriptRef.current?.jumpToRow(id, smooth) ?? false
                      );
                    }}
                  />
                ) : null}
                {slots.region("chat.header")}
              </div>
            </div>
            <WorkspaceFilesContext.Provider value={filesScope}>
              <TranscriptList
                items={props.items}
                sessionId={props.sessionId}
                transcriptGeneration={props.transcriptGeneration ?? 0}
                scrollerRef={messagesRef}
                docScroll={mobileDocScroll}
                stickToBottomRef={stickToBottomRef}
                hasOlder={hasOlder}
                olderLoad={props.olderTranscriptLoad ?? "idle"}
                onLoadOlder={() => {
                  if (!transcriptControlsBlockedRef.current) {
                    props.onLoadOlderTranscript?.();
                  }
                }}
                handleRef={transcriptRef}
                // The window reaching or leaving the newest rows changes what
                // "at the newest message" means for the same scroll position.
                onAttachedChange={() => {
                  if (!isEmpty) syncTranscriptPosition();
                }}
                onAtHeadChange={() => {
                  if (!isEmpty) syncTranscriptPosition();
                }}
                messageList={messageListProps}
                tailWaits={(props.backgroundTasks ?? []).some(
                  isAwaitingPermission,
                )}
                tail={
                  <>
                    {props.backgroundTasks ? (
                      <SubagentPermissionCards
                        tasks={props.backgroundTasks}
                        onAnswered={() => props.onBackgroundTasksChanged?.()}
                      />
                    ) : null}
                  </>
                }
              />
            </WorkspaceFilesContext.Provider>
            {slots.region("chat.after")}
            <div className="chat-scroll-tail" aria-hidden />
          </div>
          {readOnlyNotice ? null : (
            <TranscriptQuoteButton
              root={() =>
                messagesRef.current?.querySelector<HTMLElement>(
                  ".messages-inner",
                ) ?? null
              }
              topLimit={headerBottom}
              bottomLimit={dockTop}
              touch={touchOnly}
              onQuote={quoteSelection}
              watch={() => [
                messagesRef.current?.querySelector(".messages-inner") ?? null,
                composerHostRef.current,
              ]}
            />
          )}

          <div className="chat-bottom">
            <div className="chat-bottom-inner" ref={composerHostRef}>
              {slots.region("composer.before")}
              <ExtensionAnchor name="statusline" />
              {firstJumpFailed &&
              showScrollToTop &&
              !composerExpanded &&
              !transcriptControlsBlocked ? (
                <div
                  className="chat-scroll-top-error"
                  data-testid="chat-scroll-top-error"
                  role="status"
                  aria-live="polite"
                >
                  <span>{t("chat.transcriptEarlier.failed")}</span>
                  <button
                    type="button"
                    className="transcript-earlier-button"
                    onClick={jumpToFirstMessage}
                  >
                    {t("chat.transcriptEarlier.retry")}
                  </button>
                </div>
              ) : null}
              <TranscriptScrollButton
                direction="top"
                visible={
                  showScrollToTop &&
                  !composerExpanded &&
                  !transcriptControlsBlocked
                }
                onClick={jumpToFirstMessage}
              />
              <TranscriptScrollButton
                direction="bottom"
                visible={
                  showScrollToBottom &&
                  !composerExpanded &&
                  !transcriptControlsBlocked
                }
                onClick={jumpToNewestMessage}
              />
              {subagentBox && childChat?.parentSessionId ? (
                <SubagentParentButton
                  parentId={childChat.parentSessionId}
                  expanded={composerExpanded}
                  {...(props.onOpenSession
                    ? { onOpenSession: props.onOpenSession }
                    : {})}
                />
              ) : null}
              {readOnlyNotice ? null : (
                <ComposerExpandButton
                  expanded={composerExpanded}
                  onToggle={() => setComposerExpanded((v) => !v)}
                />
              )}
              {readOnlyNotice || subagentBox ? null : (
                <UsageBanner
                  usage={props.providerUsage}
                  modelId={props.llmModel ?? ""}
                  {...(props.usageBannerDismissedKey
                    ? { dismissedKey: props.usageBannerDismissedKey }
                    : {})}
                  {...(props.onUsageBannerDismiss
                    ? { onDismiss: props.onUsageBannerDismiss }
                    : {})}
                />
              )}
              {subagentBox ?? readOnlyNotice ?? (
                <Composer
                  cardTop={workspaceBar}
                  value={props.draft}
                  isEmpty={false}
                  promptRecall={promptRecall}
                  promptSuggestion={props.promptSuggestion ?? null}
                  {...(props.onPromptSuggestionAccepted
                    ? {
                        onPromptSuggestionAccepted:
                          props.onPromptSuggestionAccepted,
                      }
                    : {})}
                  providerUsage={props.providerUsage ?? null}
                  attachedFiles={attachedFiles}
                  onAttachedFilesChange={setAttachedFiles}
                  sessionId={props.sessionId}
                  workspacePath={props.chatWorkspacePath ?? ""}
                  contextIdle={false}
                  mode={props.mode}
                  modes={props.modes}
                  tokenUsage={props.tokenUsage}
                  {...(props.contextPct !== undefined
                    ? { contextPct: props.contextPct }
                    : {})}
                  {...(props.maxContextTokens !== undefined
                    ? { maxContextTokens: props.maxContextTokens }
                    : {})}
                  {...(props.contextBreakdown !== undefined
                    ? { contextBreakdown: props.contextBreakdown }
                    : {})}
                  compactionSettings={props.compactionSettings}
                  onContextCompacted={props.onContextCompacted}
                  {...(props.llmModels !== undefined &&
                  props.llmModels.length > 0 &&
                  props.onLlmModelChange !== undefined
                    ? {
                        llmModels: props.llmModels,
                        llmModel: props.llmModel,
                        onLlmModelChange: props.onLlmModelChange,
                        llmModelMultimodal: props.llmModelMultimodal,
                        ...(props.llmReasoningLevelsByModel !== undefined
                          ? {
                              llmReasoningLevelsByModel:
                                props.llmReasoningLevelsByModel,
                            }
                          : {}),
                        ...(props.llmReasoningLevels !== undefined &&
                        props.llmReasoningLevels.length > 0 &&
                        props.onLlmReasoningChange !== undefined
                          ? {
                              llmReasoningLevels: props.llmReasoningLevels,
                              llmReasoning: props.llmReasoning,
                              onLlmReasoningChange: props.onLlmReasoningChange,
                            }
                          : {}),
                      }
                    : {})}
                  onModeChange={props.onModeChange}
                  sessionLoading={props.sessionLoading}
                  {...(props.permissionMode !== undefined
                    ? { permissionMode: props.permissionMode }
                    : {})}
                  {...(props.configuredPermissionMode !== undefined
                    ? {
                        configuredPermissionMode:
                          props.configuredPermissionMode,
                      }
                    : {})}
                  {...(props.onPermissionModeChange
                    ? { onPermissionModeChange: props.onPermissionModeChange }
                    : {})}
                  serviceTierControl={props.serviceTierControl}
                  {...(props.toolsetControl
                    ? { toolsetControl: props.toolsetControl }
                    : {})}
                  {...(props.settingsOverrides
                    ? { settingsOverrides: props.settingsOverrides }
                    : {})}
                  {...(props.goalActions
                    ? {
                        goal: props.goal ?? null,
                        goalActions: props.goalActions,
                      }
                    : {})}
                  onChange={props.onDraftChange}
                  onSend={props.onSend}
                  expandRoomPx={expandRoomPx}
                  expanded={composerExpanded}
                  onExpandedChange={setComposerExpanded}
                  caretToEndEpoch={quoteEpoch}
                  {...(props.onDocsCommand
                    ? { onDocsCommand: props.onDocsCommand }
                    : {})}
                  {...(props.onMCPCommand
                    ? { onMCPCommand: props.onMCPCommand }
                    : {})}
                  {...(props.onContextRingOpen
                    ? { onContextRingOpen: props.onContextRingOpen }
                    : {})}
                  {...(props.generating === true && props.onStop !== undefined
                    ? { generating: true, onStop: props.onStop }
                    : {})}
                  {...(props.onQueue
                    ? {
                        queuedMessages: props.queuedMessages ?? [],
                        onQueue: props.onQueue,
                        ...(props.queueMode
                          ? { queueMode: props.queueMode }
                          : {}),
                        ...(props.onQueueModeChange
                          ? { onQueueModeChange: props.onQueueModeChange }
                          : {}),
                        ...(props.onSetQueuedMode
                          ? { onSetQueuedMode: props.onSetQueuedMode }
                          : {}),
                        ...(props.onCancelQueued
                          ? { onCancelQueued: props.onCancelQueued }
                          : {}),
                      }
                    : {})}
                  {...(props.knownSkillNames
                    ? { knownSkillNames: props.knownSkillNames }
                    : {})}
                  {...(props.editingFiles && props.editingFiles.length > 0
                    ? { editingFiles: props.editingFiles }
                    : {})}
                  {...(props.editingUserMsgIdx != null && props.onCancelEdit
                    ? {
                        editingMessage: {
                          snippet: props.editingSnippet ?? "",
                          onCancel: props.onCancelEdit,
                        },
                      }
                    : {})}
                  {...(props.rewindUndoBanner === true &&
                  props.onUndoEdit &&
                  props.onDismissRewindUndo
                    ? {
                        rewindUndo: {
                          onUndo: props.onUndoEdit,
                          onDismiss: props.onDismissRewindUndo,
                          ...(props.rewindUndoBusy ? { busy: true } : {}),
                        },
                      }
                    : {})}
                  {...(props.onWorkspacePickFolder
                    ? {
                        workspaceCtx: props.workspaceCtx ?? null,
                        worktreePref: props.worktreePref ?? false,
                        workspaceLocked: props.workspaceLocked ?? false,
                        workspaceGroupControl: props.workspaceGroupControl,
                        onWorkspacePickFolder: props.onWorkspacePickFolder,
                        onWorkspacePickBranch: props.onWorkspacePickBranch,
                        onWorkspaceCreateBranch: props.onWorkspaceCreateBranch,
                        onWorkspaceRefreshBranches:
                          props.onWorkspaceRefreshBranches,
                        onWorktreeToggle: props.onWorktreeToggle,
                      }
                    : {})}
                />
              )}
            </div>
          </div>
        </div>
      )}
      {slots.region("workspace.footer")}
    </main>
  );
  return (
    <>
      {slots.region("workspace.left")}
      {slots.region("workspace.right")}
      {main}
    </>
  );
}
