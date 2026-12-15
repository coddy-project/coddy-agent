import type { HeroComposerProps } from "../chat/HeroComposer";

/**
 * Wire types of the session dashboard (`GET /coddy/dashboard`). The server
 * groups and sorts the rows already: waiting, working, background, error,
 * idle, the newest first inside a column. The screen shows working, then
 * background, then the rest. Optional fields are absent when they do not apply.
 */

/** The column a session is shown in. */
export type DashboardStatus =
  | "waiting"
  | "working"
  | "background"
  | "error"
  | "idle";

/** One session row. */
export type DashboardSession = {
  id: string;
  status: DashboardStatus;
  title?: string;
  model?: string;
  cwd?: string;
  repoRoot?: string;
  updatedAt?: string;
  turnStartedAt?: string;
  /** How long the running turn has been going, in milliseconds. */
  turnElapsedMs?: number;
  /**
   * How long this session's own turns have run, in milliseconds: the clocks
   * finished turns left, plus the turn still running. Absent when there is
   * none.
   */
  workMs?: number;
  todoDone?: number;
  todoTotal?: number;
  /**
   * Background tasks as the session header counts them: this session's own,
   * system tasks left out. `tasksTotal` includes finished ones. Both are
   * absent when the session has no such tasks.
   */
  tasksRunning?: number;
  tasksTotal?: number;
  /** An answer arrived that the person has not read yet. */
  unread?: boolean;
  pinned?: boolean;
  /** The session's own turn is running (not a background task of it). */
  turnActive?: boolean;
  /** Background processes and subagents running for the session. */
  backgroundRunning?: number;
  permissionPending?: boolean;
  questionPending?: boolean;
};

/** The answer of `GET /coddy/dashboard`. */
export type DashboardAnswer = {
  object?: string;
  generatedAt?: string;
  /** Sessions with a turn or delegated work running now. */
  activeCount?: number;
  /** The window the server groups idle sessions by, from the configuration. */
  idleWindowHours?: number;
  /** Offset token for the next page, null when this answer is the last. */
  nextCursor?: string | null;
  /** Whether the server holds more rows after this answer. */
  hasMore?: boolean;
  sessions?: DashboardSession[];
};

/**
 * What the new-chat dialog mounts: the start screen's composer form itself
 * (chat/HeroComposer), which App fills from the same state it gives the home
 * hero. One form, one type - the dialog never keeps a second one.
 */
export type NewChatComposer = HeroComposerProps;

/**
 * A chat the dashboard's dialog just handed to the server. `nonce` changes on
 * every such chat, so a second one with a repeated id still refreshes.
 */
export type DashboardCreatedSession = {
  id: string;
  nonce: number;
};
