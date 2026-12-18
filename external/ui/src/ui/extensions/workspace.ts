import type { WorkspaceContext } from "../chat/workspaceContext";
import {
  readWorkspaceRecents,
  pushWorkspaceRecent,
} from "../chat/workspaceRecents";
import { pathBasename } from "../chat/workspaceContext";
import type { SessionSummary } from "./sessions";
import { normalizeSummaries } from "./sessionSummaries";

type Host = {
  path: string;
  session: string;
  open(path: string): void;
  pick(path: string, signal: AbortSignal): Promise<string | null>;
};
let host: Host | undefined;
let binding: { path: string; signal: AbortSignal } | undefined;
const listeners = new Set<() => void>();
export function subscribeWorkspaceBinding(listener: () => void) {
  listeners.add(listener);
  return () => {
    listeners.delete(listener);
  };
}
function changed() {
  for (const notify of listeners) notify();
}
export function boundWorkspace() {
  return binding?.path;
}
export function attachWorkspace(next: Host) {
  host = next;
  return () => {
    if (host === next) host = undefined;
  };
}

export function extensionWorkspace(signal: AbortSignal) {
  const surface = () => {
    signal.throwIfAborted();
    if (!host) throw new Error("Workspace surface unavailable");
    return host;
  };
  async function lookup(path?: string, session?: string) {
    const res = await fetch(
      "/coddy/workspace/context" +
        (path ? "?path=" + encodeURIComponent(path) : ""),
      { signal, headers: session ? { "X-Coddy-Session-ID": session } : {} },
    );
    if (!res.ok) throw new Error("Workspace unavailable");
    return Object.freeze((await res.json()) as WorkspaceContext);
  }
  async function current() {
    const { session, path } = surface();
    return lookup(session ? undefined : boundWorkspace() || path, session);
  }
  async function open(path: string, lock = false) {
    surface();
    if (!path.trim()) throw new Error("Expected workspace path");
    const ctx = await lookup(path);
    signal.throwIfAborted();
    if (
      binding &&
      (binding.signal !== signal || !lock) &&
      binding.path !== ctx.path
    )
      throw new Error("Workspace locked");
    if (lock) {
      if (binding && binding.signal !== signal)
        throw new Error("Workspace already bound");
      binding = { path: ctx.path, signal };
      changed();
      signal.addEventListener(
        "abort",
        () => {
          if (binding?.signal === signal) {
            binding = undefined;
            changed();
          }
        },
        { once: true },
      );
    }
    if (!binding)
      pushWorkspaceRecent({
        path: ctx.path,
        name: pathBasename(ctx.path) || ctx.path,
      });
    if (!lock || !surface().session) surface().open(ctx.path);
    return ctx;
  }
  return {
    current,
    async listRecent() {
      signal.throwIfAborted();
      return readWorkspaceRecents();
    },
    async pickFolder() {
      const ctx = await current();
      return surface().pick(ctx.path, signal);
    },
    async relativize(paths: readonly string[]) {
      const ctx = await current();
      const res = await fetch(
        "/coddy/workspace/relativize?path=" + encodeURIComponent(ctx.path),
        {
          method: "POST",
          signal,
          headers: { "Content-Type": "application/json" },
          body: JSON.stringify({ paths }),
        },
      );
      if (!res.ok) throw new Error("Invalid workspace paths");
      return ((await res.json()) as { paths: string[] }).paths;
    },
    async lastSession(): Promise<SessionSummary | null> {
      const { path } = await current();
      let cursor = "";
      let latest: SessionSummary | null = null;
      do {
        const res = await fetch(
          "/coddy/sessions?limit=100" +
            (cursor ? "&cursor=" + encodeURIComponent(cursor) : ""),
          { signal },
        );
        if (!res.ok) throw new Error("Session list unavailable");
        const page = (await res.json()) as {
          sessions?: unknown[];
          items?: unknown[];
          nextCursor?: string;
        };
        for (const row of normalizeSummaries(
          page.sessions ?? page.items ?? [],
        )) {
          if (
            row.cwd === path &&
            !row.archived &&
            (!latest ||
              (Date.parse(row.updatedAt) || 0) >
                (Date.parse(latest.updatedAt) || 0))
          )
            latest = row;
        }
        if (!page.nextCursor || page.nextCursor === cursor) break;
        cursor = page.nextCursor;
      } while (true);
      return latest;
    },
    open: (path: string) => open(path),
    bind: (path: string) => open(path, true),
  };
}
