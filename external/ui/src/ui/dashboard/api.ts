import type { ProviderUsage } from "../chat/providerUsage";
import type { DashboardAnswer } from "./types";

/** How many sessions one read of the dashboard asks for. */
export const DASHBOARD_LIMIT = 60;

/** One read of a route, with the abort signal only when the caller has one. */
function getJSON(path: string, signal?: AbortSignal): Promise<Response> {
  const init: RequestInit = { headers: { Accept: "application/json" } };
  if (signal) {
    init.signal = signal;
  }
  return fetch(path, init);
}

/**
 * Reads the whole dashboard in one snapshot. The paginated route remains for
 * API clients, while the board asks for every eligible row at once so offset
 * pages cannot shift under a live board. `signal` cancels a poll whose screen
 * went away, so a slow answer never lands on a closed one.
 */
export async function fetchDashboard(
  _limit: number = DASHBOARD_LIMIT,
  signal?: AbortSignal,
): Promise<DashboardAnswer> {
  const res = await getJSON("/coddy/dashboard?all=true", signal);
  if (!res.ok) {
    throw new Error(`${res.status}`);
  }
  return {
    ...((await res.json()) as DashboardAnswer),
    nextCursor: null,
    hasMore: false,
  };
}

/**
 * Reads every provider row's usage. `refresh` asks the server to re-read the
 * upstream quotas instead of answering from what it holds.
 */
export async function fetchProviderUsageList(
  refresh = false,
  signal?: AbortSignal,
): Promise<ProviderUsage[]> {
  const res = await getJSON(
    `/coddy/providers/usage${refresh ? "?refresh=1" : ""}`,
    signal,
  );
  if (!res.ok) {
    throw new Error(`${res.status}`);
  }
  const body = (await res.json()) as { providers?: ProviderUsage[] };
  return Array.isArray(body.providers) ? body.providers : [];
}
