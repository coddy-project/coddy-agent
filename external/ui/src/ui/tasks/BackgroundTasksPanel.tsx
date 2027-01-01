import { useCallback, useEffect, useRef, useState } from "react";
import { PanelHelp } from "../PanelHelp";
import { Chevron } from "../components/Chevron";
import { useT } from "../i18n/I18nProvider";
import { TaskCard } from "./TaskCard";
import { groupTasks } from "./taskStatus";
import type { BackgroundTask } from "./types";

/** How many finished cards render before the rest stay behind the scroll. */
const FINISHED_RENDER_CAP = 40;

/** How often the output of an open card is read again while its task runs. */
const OPEN_CARD_POLL_MS = 2500;

/**
 * A card the shell asks the panel to open from a task-targeted link. `seq` tells a
 * repeated request for the same task from the
 * request the panel has already honoured.
 */
export type TaskFocus = { taskId: string; seq: number };

/**
 * Background tasks of the session that owns this chat. The panel is docked
 * inside the session on purpose: a task belongs to the conversation that
 * started it, so there is never a question of which session a process came
 * from.
 *
 * Which cards are open is the panel's own business: the reader opens as many as they
 * like, and the address says only that the panel is showing. The panel polls open pool tasks
 * via `loadOutput` and reads their final output. Synchronous scripts take their
 * output from the transcript.
 */
export function BackgroundTasksPanel(props: {
  open: boolean;
  tasks: BackgroundTask[];
  listError: string | null;
  loading: boolean;
  /** Milliseconds clock from the shell so every ticker advances together. */
  nowMs: number;
  /**
   * Extra class for a docked placement: the scheduler shows a job's runs with
   * this same panel inside its own cluster instead of beside the transcript.
   */
  className?: string;
  /** Panel heading; "Background tasks" unless the caller names it. */
  title?: string;
  /** Copy for an empty list; the chat's wording unless the caller names it. */
  emptyText?: string;
  /** A card to open on the shell's behalf. */
  focus?: TaskFocus | null;
  /**
   * The card `focus` named is open. A pointer is good for one use: the shell drops it
   * here, or the next mount of the panel - which forgets what it has honoured - would
   * open the card again, in whichever chat is on screen by then.
   */
  onFocusHonoured?: (seq: number) => void;
  /** Reads the captured output of one task; null when it cannot be read right now. */
  loadOutput: (taskId: string) => Promise<string | null>;
  onClose: () => void;
  /**
   * Stops a running task. Absent when the tasks are stopped elsewhere (the runs
   * of a scheduler job, from the job's row): the cards then carry no Stop.
   */
  onStopTask?: ((taskId: string) => void | Promise<void>) | undefined;
  onClearFinished: () => void;
  /** Routes to another session: the child transcript behind an agent task. */
  onOpenSession: (sessionId: string) => void;
}) {
  const { t } = useT();
  const [finishedOpen, setFinishedOpen] = useState(false);
  const [openIds, setOpenIds] = useState<readonly string[]>([]);
  const [outputs, setOutputs] = useState<Record<string, string>>({});
  const loadOutputRef = useRef(props.loadOutput);
  loadOutputRef.current = props.loadOutput;
  const mountedRef = useRef(true);
  useEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
    };
  }, []);

  // Reads of one card overlap - the poll, the final read, the read after Stop - and the
  // network may answer them out of order. Every read takes a number, and an answer
  // older than the one the card already shows is dropped: nothing reads a finished
  // card again, so a stale answer would otherwise stay for good.
  const readSeqRef = useRef(0);
  const appliedSeqRef = useRef<Record<string, number>>({});
  const readOutput = useCallback(async (taskId: string) => {
    const seq = ++readSeqRef.current;
    const text = await loadOutputRef.current(taskId);
    // An unreadable answer keeps what the card already shows.
    if (text === null || !mountedRef.current) {
      return;
    }
    if ((appliedSeqRef.current[taskId] ?? 0) > seq) {
      return;
    }
    appliedSeqRef.current[taskId] = seq;
    setOutputs((prev) =>
      prev[taskId] === text ? prev : { ...prev, [taskId]: text },
    );
  }, []);

  const openCard = useCallback(
    (taskId: string) => {
      setOpenIds((prev) => (prev.includes(taskId) ? prev : [...prev, taskId]));
      if (!props.tasks.some((task) => task.id === taskId && task.automation)) {
        void readOutput(taskId);
      }
    },
    [props.tasks, readOutput],
  );

  const toggleCard = (taskId: string) => {
    if (openIds.includes(taskId)) {
      setOpenIds((prev) => prev.filter((id) => id !== taskId));
      return;
    }
    openCard(taskId);
  };

  // The shell points at a card: open it, its section with it, and bring it into view.
  const focusSeq = props.focus?.seq;
  const focusTaskId = props.focus?.taskId;
  const honouredFocusRef = useRef<number | undefined>(undefined);
  const onFocusHonouredRef = useRef(props.onFocusHonoured);
  onFocusHonouredRef.current = props.onFocusHonoured;
  useEffect(() => {
    if (
      !props.open ||
      !focusTaskId ||
      focusSeq === undefined ||
      honouredFocusRef.current === focusSeq ||
      !props.tasks.some((task) => task.id === focusTaskId)
    ) {
      return;
    }
    honouredFocusRef.current = focusSeq;
    const task = props.tasks.find((row) => row.id === focusTaskId);
    if (task && !task.running) {
      setFinishedOpen(true);
    }
    openCard(focusTaskId);
    onFocusHonouredRef.current?.(focusSeq);
    const handle = window.requestAnimationFrame(() => {
      for (const el of document.querySelectorAll("[data-task-card]")) {
        if (el.getAttribute("data-task-card") === focusTaskId) {
          el.scrollIntoView?.({ block: "nearest" });
        }
      }
    });
    return () => window.cancelAnimationFrame(handle);
  }, [props.open, props.tasks, focusTaskId, focusSeq, openCard]);

  // While an open card's task runs its output is read again; when the task ends between
  // two reads the card reads what it printed last.
  const running = new Set(
    props.tasks.filter((task) => task.running).map((task) => task.id),
  );
  const openRunningKey = props.tasks
    .filter(
      (task) => task.running && !task.automation && openIds.includes(task.id),
    )
    .map((task) => task.id)
    .sort()
    .join("\n");
  useEffect(() => {
    if (!props.open || !openRunningKey) {
      return;
    }
    const ids = openRunningKey.split("\n");
    const handle = window.setInterval(() => {
      for (const id of ids) {
        void readOutput(id);
      }
    }, OPEN_CARD_POLL_MS);
    return () => {
      window.clearInterval(handle);
      // These cards were running a moment ago: whichever of them has ended since
      // reads its final output.
      for (const id of ids) {
        void readOutput(id);
      }
    };
  }, [props.open, openRunningKey, readOutput]);

  // An open card whose task has just ended moves under the Finished counter; the
  // section opens with it, or the card the reader was watching would vanish.
  const runningKey = [...running].sort().join("\n");
  const wasRunningRef = useRef<ReadonlySet<string>>(new Set());
  useEffect(() => {
    const now = new Set(runningKey ? runningKey.split("\n") : []);
    const ended = [...wasRunningRef.current].filter((id) => !now.has(id));
    wasRunningRef.current = now;
    if (ended.some((id) => openIds.includes(id))) {
      setFinishedOpen(true);
    }
    // openIds is read, not watched: only a task ending is the trigger.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [runningKey]);

  // A task that left the list (Clear, retention) takes its card state with it.
  const knownKey = props.tasks
    .map((task) => task.id)
    .sort()
    .join("\n");
  useEffect(() => {
    const known = new Set(knownKey ? knownKey.split("\n") : []);
    for (const id of Object.keys(appliedSeqRef.current)) {
      if (!known.has(id)) {
        delete appliedSeqRef.current[id];
      }
    }
    setOpenIds((prev) =>
      prev.every((id) => known.has(id))
        ? prev
        : prev.filter((id) => known.has(id)),
    );
    setOutputs((prev) => {
      const stale = Object.keys(prev).filter((id) => !known.has(id));
      if (stale.length === 0) {
        return prev;
      }
      const next = { ...prev };
      for (const id of stale) {
        delete next[id];
      }
      return next;
    });
  }, [knownKey]);

  if (!props.open) {
    return null;
  }

  const { running: live, finished } = groupTasks(props.tasks);
  // The cap keeps a long history cheap; a card that is open is shown wherever it
  // stands, or a task-targeted link to an early row would open a card nobody can see.
  const shown = finished.filter(
    (task, i) => i < FINISHED_RENDER_CAP || openIds.includes(task.id),
  );
  const onStopTask = props.onStopTask;
  const stop = onStopTask
    ? (taskId: string) => {
        void Promise.resolve(onStopTask(taskId)).then(() => {
          if (openIds.includes(taskId)) {
            void readOutput(taskId);
          }
        });
      }
    : undefined;
  const card = (task: BackgroundTask) => (
    <TaskCard
      key={task.id}
      task={task}
      nowMs={props.nowMs}
      open={openIds.includes(task.id)}
      output={outputs[task.id] ?? ""}
      onToggle={toggleCard}
      onStop={task.automation ? undefined : stop}
      onOpenSession={props.onOpenSession}
    />
  );

  return (
    <aside
      className={["bgtasks-panel", props.className || ""]
        .filter(Boolean)
        .join(" ")}
      aria-label={props.title || t("tasks.panelTitle")}
      data-testid="bgtasks-panel"
    >
      <div className="sessions-head bgtasks-panel-head">
        <div className="panel-title-row">
          <span>{props.title || t("tasks.panelTitle")}</span>
          <PanelHelp page="surfaces/web-ui#background-tasks-panel" />
        </div>
        <button
          type="button"
          className="sessions-close"
          aria-label={t("tasks.closePanel")}
          data-testid="bgtasks-panel-close"
          onClick={props.onClose}
        >
          ×
        </button>
      </div>

      <div className="bgtask-list">
        {props.listError ? (
          <div className="sessions-empty" data-testid="bgtasks-list-error">
            {props.listError}
          </div>
        ) : null}

        {!props.listError && props.loading && props.tasks.length === 0 ? (
          <div className="sessions-empty" data-testid="bgtasks-list-loading">
            {t("tasks.loading")}
          </div>
        ) : null}

        {!props.listError && !props.loading && props.tasks.length === 0 ? (
          <div className="sessions-empty" data-testid="bgtasks-list-empty">
            {props.emptyText || t("tasks.empty")}
          </div>
        ) : null}

        {/* No heading over the live cards: a card that is not under the
            finished counter below is running, and saying so twice only
            costs a line of the panel. */}
        {live.map(card)}

        {finished.length > 0 ? (
          <>
            <div className="bgtask-section-row">
              <button
                type="button"
                className="bgtask-section-toggle"
                data-testid="bgtask-finished-toggle"
                aria-expanded={finishedOpen}
                onClick={() => setFinishedOpen((v) => !v)}
              >
                <Chevron open={finishedOpen} />
                {t("tasks.sectionFinished", { count: finished.length })}
              </button>
              <button
                type="button"
                className="bgtask-section-action"
                data-testid="bgtask-clear-finished"
                onClick={props.onClearFinished}
              >
                {t("tasks.clearFinished")}
              </button>
            </div>

            {finishedOpen ? (
              <div
                className="bgtask-finished-list"
                data-testid="bgtask-finished-list"
              >
                {shown.map(card)}
                {finished.length > shown.length ? (
                  <div
                    className="bgtask-finished-more"
                    data-testid="bgtask-finished-more"
                  >
                    {t("tasks.olderOnDisk", {
                      count: finished.length - shown.length,
                    })}
                  </div>
                ) : null}
              </div>
            ) : null}
          </>
        ) : null}
      </div>
    </aside>
  );
}

export default BackgroundTasksPanel;
