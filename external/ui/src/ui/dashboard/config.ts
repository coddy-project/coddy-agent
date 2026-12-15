// The dashboard section of the server's configuration (/coddy/config): whether
// the screen is offered at all and the idle window it groups finished sessions
// by. Read once per page and again on every config_reloaded the page hears, the
// way the configured remotes are (env/configuredRemotes.ts).
//
// Until the first answer - and on a server from before the key, whose answer
// carries no dashboard section - the screen is offered as it is by default. A
// failed read keeps what is on hand: the dashboard is optional, and hiding it
// because one request failed would take the screen away from a working server.

import { useEffect, useSyncExternalStore } from "react";

export type DashboardConfig = {
  /** Whether the web UI shows the Dashboard (dashboard.enable, on when unset). */
  enabled: boolean;
  /** The window a finished session stays listed in, in hours. */
  idleWindowHours: number;
};

const DEFAULTS: DashboardConfig = { enabled: true, idleWindowHours: 24 };

let current: DashboardConfig = DEFAULTS;
let started = false;
/** Reads are numbered: an answer older than the one applied is dropped. */
let issued = 0;
let applied = 0;
const listeners = new Set<() => void>();

function objectOf(value: unknown): Record<string, unknown> | null {
  return value !== null && typeof value === "object" && !Array.isArray(value)
    ? (value as Record<string, unknown>)
    : null;
}

/** Reads the dashboard section of a whole config document. */
export function parseDashboardConfig(cfg: unknown): DashboardConfig {
  const section = objectOf(objectOf(cfg)?.dashboard);
  if (!section) {
    return DEFAULTS;
  }
  const hours = section.idle_window_hours;
  return {
    enabled: section.enable !== false,
    idleWindowHours:
      typeof hours === "number" && Number.isFinite(hours) && hours > 0
        ? hours
        : DEFAULTS.idleWindowHours,
  };
}

function publish(next: DashboardConfig): void {
  if (
    next.enabled === current.enabled &&
    next.idleWindowHours === current.idleWindowHours
  ) {
    return;
  }
  current = next;
  listeners.forEach((cb) => cb());
}

/** refreshDashboardConfig reads the section again. */
export async function refreshDashboardConfig(): Promise<void> {
  started = true;
  const n = ++issued;
  let next: DashboardConfig | null = null;
  try {
    const res = await fetch("/coddy/config", {
      headers: { Accept: "application/json" },
    });
    if (res.ok) {
      next = parseDashboardConfig(await res.json());
    }
  } catch {
    next = null;
  }
  if (next === null || n < applied) {
    return;
  }
  applied = n;
  publish(next);
}

export function subscribeDashboardConfig(cb: () => void): () => void {
  listeners.add(cb);
  return () => {
    listeners.delete(cb);
  };
}

export function snapshotDashboardConfig(): DashboardConfig {
  return current;
}

/** useDashboardConfig is the section for a component, read on first use. */
export function useDashboardConfig(): DashboardConfig {
  useEffect(() => {
    if (!started) {
      void refreshDashboardConfig();
    }
  }, []);
  return useSyncExternalStore(
    subscribeDashboardConfig,
    snapshotDashboardConfig,
    snapshotDashboardConfig,
  );
}

/** resetDashboardConfigForTests forgets the section and every read on its way. */
export function resetDashboardConfigForTests(): void {
  current = DEFAULTS;
  started = false;
  issued = 0;
  applied = 0;
  listeners.forEach((cb) => cb());
}
