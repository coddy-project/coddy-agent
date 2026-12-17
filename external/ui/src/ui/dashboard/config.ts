// Read dashboard settings on first use and after config changes. The board
// waits for the first read so a disabled board never starts a poll. A failed
// read keeps the last settings, or uses the defaults on a first failure.

import { useEffect, useSyncExternalStore } from "react";

export type DashboardConfig = {
  /** Whether the web UI shows the Dashboard (dashboard.enable, on when unset). */
  enabled: boolean;
  /** The window a finished session stays listed in, in hours. */
  idleWindowHours: number;
  showProviderLimits: boolean;
  refreshIntervalMs: number;
};

export const DASHBOARD_POLL_MS = 10_000;

const DEFAULTS: DashboardConfig = {
  enabled: true,
  idleWindowHours: 24,
  showProviderLimits: true,
  refreshIntervalMs: DASHBOARD_POLL_MS,
};

let current: DashboardConfig | null = null;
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
  const seconds = section.refresh_interval_seconds;
  return {
    enabled: section.enable !== false,
    idleWindowHours:
      typeof hours === "number" && Number.isFinite(hours) && hours > 0
        ? hours
        : DEFAULTS.idleWindowHours,
    showProviderLimits: section.show_provider_limits !== false,
    refreshIntervalMs:
      typeof seconds === "number" &&
      Number.isInteger(seconds) &&
      seconds >= 5 &&
      seconds <= 3600
        ? seconds * 1000
        : DEFAULTS.refreshIntervalMs,
  };
}

function publish(next: DashboardConfig): void {
  if (
    next.enabled === current?.enabled &&
    next.idleWindowHours === current.idleWindowHours &&
    next.showProviderLimits === current.showProviderLimits &&
    next.refreshIntervalMs === current.refreshIntervalMs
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
  if (n < applied) return;
  if (next) {
    applied = n;
    publish(next);
  } else if (current === null) {
    publish(DEFAULTS);
  }
}

export function subscribeDashboardConfig(cb: () => void): () => void {
  listeners.add(cb);
  return () => {
    listeners.delete(cb);
  };
}

export function snapshotDashboardConfig(): DashboardConfig | null {
  return current;
}

/** useDashboardConfig is the section for a component, read on first use. */
export function useDashboardConfig(): DashboardConfig | null {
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
  current = null;
  started = false;
  applied = ++issued;
  listeners.forEach((cb) => cb());
}
