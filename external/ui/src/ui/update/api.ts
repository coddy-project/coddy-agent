import { localFetch } from "../env/remoteEnv";
import type { RelayTarget } from "../swarm/api";

export type UpdateRequest = (
  path: string,
  init?: RequestInit,
) => Promise<Response>;

export const environmentRequest: UpdateRequest = (path, init) =>
  fetch(path, init);

export function mountedUpdateRequest(
  relay: RelayTarget,
  route: string[],
): UpdateRequest {
  const prefix =
    relay.baseUrl.replace(/\/+$/, "") +
    route.map((name) => `/swarm/nodes/${encodeURIComponent(name)}`).join("");
  return (path, init) => {
    const headers = new Headers(init?.headers);
    if (relay.token) headers.set("Authorization", "Bearer " + relay.token);
    return localFetch(prefix + path, { ...init, headers });
  };
}

type Phase = "idle" | "checking" | "installing" | "installed" | "failed";
export type UpdateStatus = {
  current: string;
  latest: string;
  available: boolean;
  notes: string;
  phase: Phase;
  error: string;
  percent: number;
  install: {
    route: string;
    can_install: boolean;
    reason: string;
    command: string;
  };
  restart: { route: string };
  active_sessions: number;
  background_tasks: number;
};

export function updateNeedsManualRestart(status: UpdateStatus): boolean {
  return (
    status.restart.route === "manual" ||
    status.install.route === "windows" ||
    status.install.route === "windows-helper"
  );
}

const record = (value: unknown): Record<string, unknown> =>
  value && typeof value === "object" ? (value as Record<string, unknown>) : {};
const text = (value: unknown) => (typeof value === "string" ? value : "");
const count = (value: unknown) =>
  typeof value === "number" && Number.isFinite(value)
    ? Math.max(0, Math.floor(value))
    : 0;

export class UpdateError extends Error {
  constructor(
    readonly status: number,
    message = "",
  ) {
    super(message);
  }
}

function options(signal: AbortSignal): RequestInit {
  return {
    signal:
      typeof AbortSignal.any === "function"
        ? AbortSignal.any([signal, AbortSignal.timeout(8000)])
        : signal,
    cache: "no-store",
    redirect: "error",
  };
}

async function json(response: Response): Promise<Record<string, unknown>> {
  try {
    return record(await response.json());
  } catch (error) {
    if (error instanceof SyntaxError) return {};
    throw error;
  }
}

async function responseError(response: Response): Promise<UpdateError> {
  const body = (await response.text()).trim();
  if (response.headers.get("Content-Type")?.includes("application/json")) {
    try {
      const data = record(JSON.parse(body) as unknown);
      return new UpdateError(
        response.status,
        text(record(data.error).message) || text(data.error),
      );
    } catch (error) {
      if (!(error instanceof SyntaxError)) throw error;
    }
  }
  return new UpdateError(response.status, body.slice(0, 1000));
}

export async function readUpdate(
  request: UpdateRequest,
  signal: AbortSignal,
): Promise<UpdateStatus | null> {
  const response = await request("/coddy/update", options(signal));
  if ([401, 403, 404, 405, 501].includes(response.status)) return null;
  if (!response.ok) throw await responseError(response);
  const data = await json(response);
  const { phase } = data;
  if (
    phase !== "idle" &&
    phase !== "checking" &&
    phase !== "installing" &&
    phase !== "installed" &&
    phase !== "failed"
  )
    return null;
  const install = record(data.install);
  return {
    current: text(data.current),
    latest: text(data.latest),
    available: data.available === true,
    notes: text(data.notes),
    phase,
    error: text(data.error),
    percent: Math.min(100, count(data.percent)),
    install: {
      route: text(install.route),
      can_install: install.can_install === true,
      reason: text(install.reason),
      command: text(install.command),
    },
    restart: { route: text(record(data.restart).route) },
    active_sessions: count(data.active_sessions),
    background_tasks: count(data.background_tasks),
  };
}

export async function updateAction(
  request: UpdateRequest,
  signal: AbortSignal,
  action: "install" | "check" | "restart",
  version: string,
): Promise<void> {
  const path = `/coddy/update${action === "install" ? "" : `/${action}`}`;
  const response = await request(path, {
    ...options(signal),
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(action === "check" ? {} : { version }),
  });
  if (action === "check" ? !response.ok : response.status !== 202) {
    throw await responseError(response);
  }
}

export function updateDelay(ms: number, signal: AbortSignal): Promise<void> {
  return new Promise((resolve, reject) => {
    if (signal.aborted) {
      reject(signal.reason);
      return;
    }
    const timer = window.setTimeout(() => {
      signal.removeEventListener("abort", cancel);
      resolve();
    }, ms);
    function cancel() {
      window.clearTimeout(timer);
      reject(signal.reason);
    }
    signal.addEventListener("abort", cancel, { once: true });
  });
}

export async function waitForVersion(
  request: UpdateRequest,
  expected: string,
  signal: AbortSignal,
): Promise<{ version: string; verified: boolean }> {
  let version = "";
  const end = Date.now() + 90_000;
  do {
    await updateDelay(1000, signal);
    try {
      const response = await request("/coddy/info", options(signal));
      if (response.ok) {
        version = text((await json(response)).version);
      } else if (response.status === 404) {
        // A relay-only installation can report its identity on /swarm/info.
        const relay = await request("/swarm/info", options(signal));
        if (relay.ok) {
          const info = await json(relay);
          if (info.swarm === true) version = text(info.version);
        }
      }
      if (version && version.replace(/^v/, "") === expected.replace(/^v/, ""))
        return { version, verified: true };
    } catch (error) {
      if (signal.aborted) throw error;
    }
  } while (Date.now() < end);
  return { version, verified: false };
}
