import {
  useCallback,
  useEffect,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
} from "react";
import { useConfirm } from "../components/useConfirm";
import { ExtensionAnchor } from "../extensions/ExtensionAnchor";
import { useT } from "../i18n/I18nProvider";
import { CoddyWorkIndicator } from "../messages/CoddyWorkIndicator";
import { useRailEscapeStep } from "../nav/railEscape";
import { ATTENTION_EVENT } from "../pwa/notifications";
import { PanelHelp } from "../PanelHelp";
import { fetchDashboard } from "./api";
import { DASHBOARD_POLL_MS } from "./config";
import { ProviderStrip } from "./ProviderStrip";
import { knownStatus, SessionCard } from "./SessionCard";
import type { DashboardAnswer, DashboardSession } from "./types";

/** Give a stopped turn time to settle before the follow-up read. */
const DASHBOARD_STOP_RETRY_MS = 500;

/**
 * A board read that has not answered in this long is given up on: its request is
 * aborted, so the next poll - or an explicit refresh - can take its place. Without
 * this, one hung request is joined by every poll forever and the board stops
 * changing at all.
 */
export const DASHBOARD_READ_TIMEOUT_MS = 30_000;
/** How long to wait before asking again after a read whose answer was dropped. */
export const DASHBOARD_STALE_RETRY_MS = 500;

const COLUMNS = ["working", "waiting", "error", "idle"] as const;
type DashboardColumn = (typeof COLUMNS)[number];

function updatedTime(session: DashboardSession): number {
  const time = Date.parse(session.updatedAt ?? "");
  return Number.isNaN(time) ? -Infinity : time;
}

/** The session board polls while visible; provider limits refresh on demand. */
export default function DashboardView({
  onClose,
  onOpenSession,
  onOpenSettings,
  enabled,
  showProviderLimits = true,
  refreshIntervalMs = DASHBOARD_POLL_MS,
  onRenameSession,
  onDeleteSession,
  onArchiveSession,
  onStopSession,
  onPinSession,
}: {
  onClose: () => void;
  onOpenSession: (id: string) => void;
  onOpenSettings: () => void;
  /** Null until the first read of dashboard.enable settles. */
  enabled: boolean | null;
  showProviderLimits?: boolean;
  refreshIntervalMs?: number;
  onRenameSession?: (id: string, title: string) => void;
  onDeleteSession?: (id: string) => void | Promise<void>;
  onArchiveSession?: (id: string) => boolean | Promise<boolean>;
  /** Ends that session's turn, the same way the composer's Stop does. */
  onStopSession?: (id: string) => void | Promise<void>;
  /** Pins that session to the top of its column, or unpins it. */
  onPinSession?: (id: string, pinned: boolean) => void | Promise<void>;
}) {
  const { t, tp, locale } = useT();
  const confirm = useConfirm();
  const [answer, setAnswer] = useState<DashboardAnswer | null>(null);
  const [error, setError] = useState("");
  const [actionError, setActionError] = useState("");
  // A refused archive, said on the board: App restores the History row itself
  // and does not throw, so the board is the only place this failure can show.
  const [archiveError, setArchiveError] = useState("");
  const [loading, setLoading] = useState(true);
  const [now, setNow] = useState(() => Date.now());
  /** The cards picked for a batch action, by session id. */
  const [selectedIds, setSelectedIds] = useState<ReadonlySet<string>>(
    () => new Set(),
  );
  /** The card a shift-click extends the range from. */
  const selectAnchor = useRef<string | null>(null);
  /** The board itself, where focus lands when a selection goes away. */
  const boardRef = useRef<HTMLDivElement | null>(null);
  const request = useRef<{
    controller: AbortController;
    promise: Promise<DashboardAnswer | undefined>;
    /** The mutation generation this read was taken against. */
    generation: number;
  } | null>(null);
  // Every local mutation bumps this. A read that started before the mutation
  // must not put the pre-mutation snapshot back over the patched board.
  const mutationGeneration = useRef(0);

  const patchSessions = useCallback(
    (change: (rows: DashboardSession[]) => DashboardSession[]) => {
      mutationGeneration.current += 1;
      setAnswer((prev) => {
        if (!prev) return prev;
        return { ...prev, sessions: change(prev.sessions ?? []) };
      });
    },
    [],
  );

  const renameSession = useCallback(
    (id: string, title: string) => {
      patchSessions((rows) =>
        rows.map((row) => (row.id === id ? { ...row, title } : row)),
      );
      onRenameSession?.(id, title);
    },
    [onRenameSession, patchSessions],
  );

  const deleteSession = useCallback(
    async (id: string) => {
      const ok = await confirm({
        title: t("confirm.session.deleteChat.title"),
        message: t("confirm.session.deleteChat.message"),
        confirmLabel: t("common.delete"),
        variant: "danger",
        initialFocus: "confirm",
      });
      if (!ok) return;
      try {
        await onDeleteSession?.(id);
      } catch (e) {
        setActionError(e instanceof Error ? e.message : String(e));
        return;
      }
      setActionError("");
      patchSessions((rows) => rows.filter((row) => row.id !== id));
    },
    [confirm, onDeleteSession, patchSessions, t],
  );

  const archiveSession = useCallback(
    async (id: string) => {
      const ok = await confirm({
        title: t("confirm.session.archiveChat.title"),
        message: t("confirm.session.archiveChat.message"),
        confirmLabel: t("sessions.archive"),
        initialFocus: "confirm",
      });
      if (!ok) return;
      // The card leaves the board only once the server has agreed. App's
      // archive does not throw when the PATCH is refused - it puts the History
      // row back and says so on it - so removing the card here would hide the
      // failure and show a board the server does not have. Saying it on the
      // board is this screen's own job.
      const settled = await onArchiveSession?.(id);
      if (settled === false) {
        setArchiveError(t("dashboard.archiveError"));
        return;
      }
      setArchiveError("");
      patchSessions((rows) => rows.filter((row) => row.id !== id));
    },
    [confirm, onArchiveSession, patchSessions, t],
  );

  const stopRetry = useRef<ReturnType<typeof setTimeout> | null>(null);
  // A dropped answer must not be the board's last word: when a read came back
  // stale (a local move landed while it was out) or was given up on by the
  // watchdog, one more read follows shortly.
  const staleTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null);

  useEffect(
    () => () => {
      if (stopRetry.current !== null) clearTimeout(stopRetry.current);
      if (staleTimerRef.current !== null) clearTimeout(staleTimerRef.current);
    },
    [],
  );

  const readRef = useRef<
    | ((opts?: { force?: boolean }) => Promise<DashboardAnswer | undefined>)
    | null
  >(null);
  const queueStaleRead = useCallback(() => {
    if (staleTimerRef.current !== null) return;
    staleTimerRef.current = setTimeout(() => {
      staleTimerRef.current = null;
      void readRef.current?.({ force: true });
    }, DASHBOARD_STALE_RETRY_MS);
  }, []);

  const read = useCallback(
    async (opts?: {
      force?: boolean;
    }): Promise<DashboardAnswer | undefined> => {
      // A slow answer keeps its request: the periodic poll joins it instead of
      // aborting it every ten seconds and starving the board forever. Explicit
      // refreshes replace it. A request that started
      // before a local move joined instead of replaced would answer with the
      // board of the past, so only a current one is joined.
      if (request.current && !opts?.force) {
        if (request.current.generation === mutationGeneration.current) {
          return request.current.promise;
        }
      }
      request.current?.controller.abort();
      const controller = new AbortController();
      const generation = mutationGeneration.current;
      // A fetch that never answers would hold the slot for every poll after it.
      let watchdogFired = false;
      const watchdog = setTimeout(() => {
        watchdogFired = true;
        controller.abort();
        setLoading(false);
        request.current = null;
        queueStaleRead();
      }, DASHBOARD_READ_TIMEOUT_MS);
      const run = (async () => {
        try {
          const next = await fetchDashboard(undefined, controller.signal);
          if (controller.signal.aborted) return undefined;
          if (generation !== mutationGeneration.current) {
            queueStaleRead();
            return undefined;
          }
          setAnswer(next);
          setError("");
          setNow(Date.now());
          return next;
        } catch (e) {
          if (controller.signal.aborted) {
            if (watchdogFired) queueStaleRead();
            return undefined;
          }
          if (generation !== mutationGeneration.current) {
            queueStaleRead();
            return undefined;
          }
          setError(e instanceof Error ? e.message : String(e));
          return undefined;
        } finally {
          clearTimeout(watchdog);
          if (request.current?.controller === controller) {
            request.current = null;
          }
          if (!controller.signal.aborted) setLoading(false);
        }
      })();
      request.current = { controller, promise: run, generation };
      return run;
    },
    [queueStaleRead],
  );
  readRef.current = read;

  // Off, the screen reads nothing at all: there is nothing to show until the
  // person turns it on in Settings.
  useEffect(() => {
    if (!enabled) {
      return undefined;
    }
    void read();
    return () => {
      request.current?.controller.abort();
      request.current = null;
    };
  }, [enabled, read]);

  useEffect(() => {
    if (!enabled) return;
    const timer = setInterval(() => {
      if (!document.hidden) void read();
    }, refreshIntervalMs);
    return () => clearInterval(timer);
  }, [enabled, read, refreshIntervalMs]);

  // A notification means a session changed state while this tab was out of
  // sight, and coming back changes what the poll does: read at once instead of
  // waiting for the next scheduled poll.
  useEffect(() => {
    if (!enabled) return undefined;
    let disposed = false;
    let followUp = false;
    let watched: Promise<DashboardAnswer | undefined> | null = null;
    let refresh: () => void = () => {};
    const watch = (promise: Promise<DashboardAnswer | undefined>) => {
      if (watched === promise) return;
      watched = promise;
      void promise.then(() => {
        if (watched === promise) watched = null;
        if (disposed || !followUp) return;
        followUp = false;
        refresh();
      });
    };
    refresh = () => {
      if (disposed) return;
      if (request.current) {
        // Join the read already running and take one more after it settles:
        // repeated attention notices must not abort a slow board read.
        followUp = true;
        watch(request.current.promise);
        return;
      }
      watch(read());
    };
    const onVisible = () => {
      if (!document.hidden) refresh();
    };
    const onAttention = () => refresh();
    document.addEventListener("visibilitychange", onVisible);
    window.addEventListener(ATTENTION_EVENT, onAttention);
    return () => {
      disposed = true;
      followUp = false;
      watched = null;
      document.removeEventListener("visibilitychange", onVisible);
      window.removeEventListener(ATTENTION_EVENT, onAttention);
    };
  }, [enabled, read]);

  const stopSession = useCallback(
    (id: string) => {
      void (async () => {
        await onStopSession?.(id);
        const next = await read({ force: true });
        if (stopRetry.current !== null) clearTimeout(stopRetry.current);
        const still = (next?.sessions ?? []).some(
          (row) => row.id === id && row.turnActive,
        );
        if (!still) return;
        stopRetry.current = setTimeout(() => {
          stopRetry.current = null;
          void read({ force: true });
        }, DASHBOARD_STOP_RETRY_MS);
      })();
    },
    [onStopSession, read],
  );

  // A pin changes the order of a column, and the server owns that order: the
  // board reads again once the write is through rather than moving the card
  // itself.
  const pinSession = useCallback(
    (id: string, pinned: boolean) => {
      void (async () => {
        await onPinSession?.(id, pinned);
        await read({ force: true });
      })();
    },
    [onPinSession, read],
  );

  const byStatus = useMemo(() => {
    const groups: Record<DashboardColumn, DashboardSession[]> = {
      waiting: [],
      working: [],
      error: [],
      idle: [],
    };
    for (const session of answer?.sessions ?? []) {
      const status = knownStatus(session.status);
      groups[status === "background" ? "working" : status].push(session);
    }
    // The server sorts each status separately. Restore the same order across
    // both statuses now that they share a column.
    groups.working.sort(
      (a, b) =>
        Number(!!b.pinned) - Number(!!a.pinned) ||
        updatedTime(b) - updatedTime(a),
    );
    return groups;
  }, [answer]);

  // --- The board's selection: a ctrl/cmd click toggles a card, a shift click
  // extends a range from the anchor, and the checkbox adds one card without a
  // modifier. Ranges follow the order the board draws, column after column.
  const boardOrder = useMemo(
    () => COLUMNS.flatMap((status) => byStatus[status].map((row) => row.id)),
    [byStatus],
  );
  const boardOrderRef = useRef(boardOrder);
  useLayoutEffect(() => {
    boardOrderRef.current = boardOrder;
  }, [boardOrder]);

  const clearSelection = useCallback(() => {
    selectAnchor.current = null;
    setSelectedIds((prev) => (prev.size ? new Set<string>() : prev));
    // The focused control is one of the cards or a button of the bar, and
    // both stop being what the reader is acting on (the bar goes away with
    // the selection): keep the focus on the board rather than on a card that
    // no longer reads as picked, or on nothing at all.
    const active = document.activeElement as HTMLElement | null;
    if (
      active &&
      (active.closest(".dashboard-selection") ||
        active.closest(".dashboard-card.is-selected"))
    ) {
      boardRef.current?.focus({ preventScroll: true });
    }
  }, []);

  const toggleSelected = useCallback((id: string) => {
    setSelectedIds((prev) => {
      const next = new Set(prev);
      if (next.has(id)) {
        next.delete(id);
        if (selectAnchor.current === id) {
          // The anchor must name a selected card: with nothing left picked the
          // next shift-click selects that card alone, never a stale range.
          selectAnchor.current = null;
          const order = boardOrderRef.current;
          for (let i = order.length - 1; i >= 0; i--) {
            const rowId = order[i];
            if (rowId && next.has(rowId)) {
              selectAnchor.current = rowId;
              break;
            }
          }
        }
      } else {
        next.add(id);
        selectAnchor.current = id;
      }
      return next;
    });
  }, []);

  const extendSelection = useCallback((id: string) => {
    const order = boardOrderRef.current;
    const to = order.indexOf(id);
    if (to < 0) return;
    const anchor = selectAnchor.current;
    const from = anchor ? order.indexOf(anchor) : -1;
    setSelectedIds((prev) => {
      const next = new Set(prev);
      if (from < 0) {
        selectAnchor.current = id;
        next.add(id);
        return next;
      }
      const [lo, hi] = from <= to ? [from, to] : [to, from];
      for (let i = lo; i <= hi; i++) {
        const rowId = order[i];
        if (rowId) next.add(rowId);
      }
      return next;
    });
  }, []);

  // A card that left the board (archived, deleted, or read away) leaves the
  // selection too, so the bar never counts a chat that is no longer there.
  useEffect(() => {
    const present = new Set(boardOrder);
    if (selectAnchor.current && !present.has(selectAnchor.current)) {
      selectAnchor.current = null;
    }
    setSelectedIds((prev) => {
      if (prev.size === 0) return prev;
      let dropped = false;
      const next = new Set<string>();
      for (const id of prev) {
        if (present.has(id)) next.add(id);
        else dropped = true;
      }
      return dropped ? next : prev;
    });
  }, [boardOrder]);

  const selectedRows = useMemo(
    () => boardOrder.filter((id) => selectedIds.has(id)),
    [boardOrder, selectedIds],
  );

  const archiveSelected = useCallback(async () => {
    if (selectedRows.length === 0) return;
    const ok = await confirm({
      title: t("dashboard.selection.archive.title"),
      message: tp("dashboard.selection.archive.message", selectedRows.length),
      confirmLabel: t("sessions.archive"),
      initialFocus: "confirm",
    });
    if (!ok) return;
    // Same rule as the single card: only the conversations the server agreed
    // to put away leave the board. The refused ones stay selected, so the
    // operator can see what did not move and try again.
    const settled: string[] = [];
    const refused: string[] = [];
    for (const id of selectedRows) {
      // Only a plain "no" from the handler keeps a card: a handler that says
      // nothing has refused nothing.
      if ((await onArchiveSession?.(id)) === false) refused.push(id);
      else settled.push(id);
    }
    const gone = new Set(settled);
    patchSessions((rows) => rows.filter((row) => !gone.has(row.id)));
    if (refused.length === 0) setArchiveError("");
    else
      setArchiveError(
        refused.length === 1
          ? t("dashboard.archiveError")
          : t("dashboard.archiveErrorSome"),
      );
    if (refused.length > 0) {
      setSelectedIds(new Set(refused));
      return;
    }
    clearSelection();
  }, [
    clearSelection,
    confirm,
    onArchiveSession,
    patchSessions,
    selectedRows,
    t,
    tp,
  ]);

  const deleteSelected = useCallback(async () => {
    if (selectedRows.length === 0) return;
    const ok = await confirm({
      title: t("dashboard.selection.delete.title"),
      message: tp("dashboard.selection.delete.message", selectedRows.length),
      confirmLabel: t("sessions.delete"),
      variant: "danger",
      initialFocus: "confirm",
    });
    if (!ok) return;
    const deleted = new Set<string>();
    let failure = "";
    for (const id of selectedRows) {
      try {
        await onDeleteSession?.(id);
        deleted.add(id);
      } catch (e) {
        if (!failure) failure = e instanceof Error ? e.message : String(e);
      }
    }
    if (deleted.size > 0) {
      patchSessions((rows) => rows.filter((row) => !deleted.has(row.id)));
    }
    if (failure) {
      // Keep the failed cards (and their selection) on the board.
      setActionError(failure);
      return;
    }
    setActionError("");
    clearSelection();
  }, [
    clearSelection,
    confirm,
    onDeleteSession,
    patchSessions,
    selectedRows,
    t,
    tp,
  ]);

  // Escape takes the selection first: the board stays, the next Escape closes
  // it. A dialog over it claims the key before this step is reached.
  useRailEscapeStep("dashboard", selectedIds.size > 0 ? clearSelection : null);

  /** Card counts of the columns, in the order the board shows them. */
  const columnCounts = COLUMNS.map((status) => byStatus[status].length);
  const columnCountsLabel = columnCounts.join("/");

  // The tab names the board by what is on it: one count per column, in the
  // board's order, following every card that moves as the board is read again.
  // Leaving the board restores the chat title.
  useLayoutEffect(() => {
    document.title =
      enabled && answer ? columnCountsLabel : t("dashboard.title");
  }, [enabled, answer, columnCountsLabel, t]);

  return (
    <div
      className="dashboard-view"
      ref={boardRef}
      tabIndex={-1}
      role="dialog"
      aria-modal="true"
      aria-label={t("dashboard.title")}
      data-testid="dashboard-view"
    >
      <header className="sessions-head dashboard-head">
        <div className="panel-title-row">
          <h2 className="dashboard-title">{t("dashboard.title")}</h2>
          <PanelHelp
            page="surfaces/dashboard"
            label={t("dashboard.help.open")}
            testId="dashboard-help"
          />
        </div>
        <div className="dashboard-actions">
          <button
            type="button"
            className="sessions-close"
            aria-label={t("dashboard.close")}
            onClick={onClose}
            data-testid="dashboard-close"
          >
            ×
          </button>
        </div>
      </header>

      {enabled === null ? null : !enabled ? (
        <div className="dashboard-body">
          <div className="dashboard-disabled" data-testid="dashboard-disabled">
            <h3>{t("dashboard.disabled.title")}</h3>
            <p>{t("dashboard.disabled.text")}</p>
            <button
              type="button"
              className="settings-btn"
              onClick={onOpenSettings}
              data-testid="dashboard-open-settings"
            >
              {t("dashboard.disabled.action")}
            </button>
          </div>
        </div>
      ) : (
        <div className="dashboard-body">
          <ExtensionAnchor name="dashboard.toolbar" />
          {showProviderLimits ? <ProviderStrip /> : null}
          {error ? (
            <div className="dashboard-error" role="alert">
              <span>{t("dashboard.error.title")}</span>
              {answer ? (
                <span className="dashboard-error-note">
                  {t("dashboard.error.note")}
                </span>
              ) : (
                <button
                  type="button"
                  className="settings-btn"
                  onClick={() => void read({ force: true })}
                  data-testid="dashboard-retry"
                >
                  {t("dashboard.retry")}
                </button>
              )}
            </div>
          ) : null}
          {actionError ? (
            <div
              className="dashboard-error"
              role="alert"
              data-testid="dashboard-delete-error"
            >
              <span>{t("dashboard.deleteError", { error: actionError })}</span>
            </div>
          ) : null}
          {archiveError ? (
            <div
              className="dashboard-error"
              role="alert"
              data-testid="dashboard-archive-error"
            >
              <span>{archiveError}</span>
            </div>
          ) : null}
          {!answer && loading ? (
            <div className="dashboard-loading" role="status">
              <CoddyWorkIndicator />
              <span>{t("dashboard.loading")}</span>
            </div>
          ) : null}
          {answer ? (
            <div className="dashboard-columns" data-testid="dashboard-columns">
              {COLUMNS.map((status) => {
                const rows = byStatus[status];
                const label = t(`dashboard.column.${status}`);
                return (
                  <section
                    className={`dashboard-column is-${status}`}
                    key={status}
                    aria-label={t("dashboard.column.aria", {
                      column: label,
                      count: rows.length,
                    })}
                    data-testid={`dashboard-column-${status}`}
                  >
                    <h3 className="dashboard-column-head">
                      <span className={`dashboard-status is-${status}`}>
                        {label}
                      </span>
                      {status === "idle" && answer.idleWindowHours ? (
                        <span
                          className="dashboard-column-note"
                          title={t("dashboard.column.idleWindow", {
                            hours: answer.idleWindowHours,
                          })}
                        >
                          {new Intl.NumberFormat(locale, {
                            style: "unit",
                            unit: "hour",
                            unitDisplay: "narrow",
                          }).format(answer.idleWindowHours)}
                        </span>
                      ) : null}
                      <span
                        className="dashboard-column-count"
                        aria-hidden
                        data-testid={`dashboard-column-${status}-count`}
                      >
                        {rows.length}
                      </span>
                    </h3>
                    <div className="dashboard-column-list">
                      {rows.map((session) => (
                        <SessionCard
                          key={session.id}
                          session={session}
                          now={now}
                          onOpen={onOpenSession}
                          onRename={renameSession}
                          onDelete={(id) => void deleteSession(id)}
                          onArchive={(id) => void archiveSession(id)}
                          selected={selectedIds.has(session.id)}
                          selecting={selectedIds.size > 0}
                          onSelectToggle={toggleSelected}
                          onSelectRange={extendSelection}
                          {...(onStopSession ? { onStop: stopSession } : {})}
                          {...(onPinSession ? { onPin: pinSession } : {})}
                        />
                      ))}
                      {rows.length === 0 ? (
                        <p className="dashboard-column-empty">
                          {t("dashboard.column.empty")}
                        </p>
                      ) : null}
                    </div>
                  </section>
                );
              })}
            </div>
          ) : null}
        </div>
      )}

      {selectedIds.size > 0 ? (
        <div
          className="dashboard-selection"
          role="toolbar"
          aria-label={t("dashboard.selection.aria")}
          data-testid="dashboard-selection"
        >
          <span className="dashboard-selection-count" role="status">
            {tp("dashboard.selection.count", selectedIds.size)}
          </span>
          <div className="dashboard-selection-actions">
            <button
              type="button"
              className="dashboard-selection-btn"
              data-testid="dashboard-selection-archive"
              onClick={() => void archiveSelected()}
            >
              {t("sessions.archive")}
            </button>
            <button
              type="button"
              className="dashboard-selection-btn is-danger"
              data-testid="dashboard-selection-delete"
              onClick={() => void deleteSelected()}
            >
              {t("sessions.delete")}
            </button>
            <button
              type="button"
              className="dashboard-selection-btn"
              data-testid="dashboard-selection-cancel"
              onClick={clearSelection}
            >
              {t("dashboard.selection.cancel")}
            </button>
          </div>
        </div>
      ) : null}
    </div>
  );
}
