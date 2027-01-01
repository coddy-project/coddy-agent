import { useCallback, useMemo, useState } from "react";
import { opensTurn } from "../chat/backgroundWake";
import type { TranscriptItem } from "../chat/types";
import { automationTask } from "./automationTask";
import type { BackgroundTask } from "./types";

const NO_TASKS: BackgroundTask[] = [];
type ToolRow = Extract<TranscriptItem, { type: "tool_call" }>;

function projectTasks(
  sid: string,
  rows: readonly TranscriptItem[],
  inLatestTurn: boolean,
  converted: WeakMap<ToolRow, BackgroundTask | null>,
): BackgroundTask[] {
  const tasks = new Map<string, BackgroundTask>();
  for (let i = rows.length - 1; i >= 0; i--) {
    const row = rows[i]!;
    if (opensTurn(row)) inLatestTurn = false;
    if (
      row.type !== "tool_call" ||
      (row.status === "in_progress" && !inLatestTurn)
    )
      continue;
    if (!converted.has(row)) converted.set(row, automationTask(row, sid));
    const task = converted.get(row);
    if (task && !tasks.has(task.id)) tasks.set(task.id, task);
  }
  return Array.from(tasks.values());
}

function readCleared(key: string): Set<string> {
  try {
    const stored: unknown = JSON.parse(sessionStorage.getItem(key) ?? "[]");
    return new Set(
      Array.isArray(stored)
        ? stored.filter((id) => typeof id === "string")
        : [],
    );
  } catch {
    return new Set();
  }
}

export function useSessionTasks(
  sid: string,
  scope: string,
  rows: readonly TranscriptItem[] | null,
  olderRows: readonly TranscriptItem[] | undefined,
  allowRunning: boolean,
  pool: BackgroundTask[],
) {
  const key = `coddy.tasks.cleared.${JSON.stringify([scope, sid])}`;
  const [cleared, setCleared] = useState<{ key: string; ids: Set<string> }>();
  const storedIds = useMemo(() => readCleared(key), [key]);
  const hidden = cleared?.key === key ? cleared.ids : storedIds;
  // Transcript rows are immutable. Token updates can change the live array,
  // but don't make us project the same tools (or parse their arguments) again.
  const converted = useMemo(
    () => new WeakMap<ToolRow, BackgroundTask | null>(),
    [key],
  );
  const live = useMemo(
    () => (sid && rows ? projectTasks(sid, rows, true, converted) : NO_TASKS),
    [sid, rows, converted],
  );
  const older = useMemo(
    () =>
      olderRows ? projectTasks(sid, olderRows, false, converted) : NO_TASKS,
    [olderRows, sid, converted],
  );
  const hasRows = rows !== null;
  const automation = useMemo(() => {
    if (!hasRows) return NO_TASKS;
    const liveIds = new Set(live.map(({ id }) => id));
    return [...live, ...older.filter(({ id }) => !liveIds.has(id))].filter(
      (task) => (task.running ? allowRunning : !hidden.has(task.id)),
    );
  }, [hasRows, live, older, allowRunning, hidden]);
  const tasks = useMemo(
    () => (automation.length ? [...pool, ...automation] : pool),
    [pool, automation],
  );
  const clearFinishedAutomation = useCallback(() => {
    const finished = automation.filter((task) => !task.running);
    if (!finished.length) return;
    const ids = new Set(hidden);
    for (const task of finished) ids.add(task.id);
    setCleared({ key, ids });
    try {
      sessionStorage.setItem(key, JSON.stringify([...ids]));
    } catch {
      // Storage may be disabled or full; this view still respects Clear.
    }
  }, [automation, hidden, key]);

  return {
    tasks,
    automationRunning: automation.some((task) => task.running),
    clearFinishedAutomation,
  };
}
