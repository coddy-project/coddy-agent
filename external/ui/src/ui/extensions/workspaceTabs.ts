import { randomSessionHex } from "../sessions/draftSessions";
import type { ExtensionEntry } from "./runtime";
import type { ExtensionSessionsAPI, SessionSummary } from "./sessions";
import { boundWorkspace } from "./workspace";

export type WorkspaceTabSpec = Readonly<{
  id: string;
  title: string;
  workspace: string;
  /** Exact tool names. Omitting tools follows the host, [] offers no tools. */
  tools?: readonly string[];
}>;
export type WorkspaceTab = WorkspaceTabSpec &
  Readonly<{ key: string; owner: string; sha256: string }>;
type Page = {
  limit?: number;
  offset?: number;
  archive?: "exclude" | "only" | "all";
};
export type WorkspaceTabHandle = {
  key: string;
  activate(): Promise<void>;
  /** Open an empty composer. The chat is created on the first send. */
  newSession(): Promise<void>;
  /** Create a server session for sessions.send without changing the view. */
  createSession(): Promise<string>;
  openSession(id: string): Promise<void>;
  listSessions(page?: Page): Promise<readonly SessionSummary[]>;
  remove(): void;
};
export function tabBinding({ owner, id, sha256, tools }: WorkspaceTab) {
  return { owner, id, sha256, tools };
}
type Host = {
  home: (path?: string, fresh?: boolean) => void;
  open: (id: string) => void;
};
type Row = { tab: WorkspaceTab; handle: WorkspaceTabHandle; last?: string };
export type NavigationOptions = Readonly<{
  hideRail?: boolean;
  hideDefaultTab?: boolean;
}>;
type Snapshot = {
  tabs: readonly WorkspaceTab[];
  current: WorkspaceTab | null;
  hideRail: boolean;
  homeTab: WorkspaceTab | null;
};
export const noTabs: Snapshot = {
  tabs: [],
  current: null,
  hideRail: false,
  homeTab: null,
};

// Match the server's lexical path cleanup without using the browser's OS.
function cleanWorkspacePath(path: string) {
  path = path.trim();
  let volume = "";
  let separator = "/";
  if (!path.startsWith("/")) {
    if (!/^(?:[a-zA-Z]:[\\/]|\\\\)/.test(path)) return path;
    path = path.replaceAll("/", "\\");
    volume =
      path.match(
        /^(?:[a-zA-Z]:|\\\\(?:[?.]\\UNC\\)?[^\\]+\\[^\\]+)(?=\\|$)/i,
      )?.[0] ?? "";
    if (!volume || volume === path) return path;
    separator = "\\";
  }
  const parts: string[] = [];
  for (const part of path.slice(volume.length).split(separator)) {
    if (part === "..") parts.pop();
    else if (part && part !== ".") parts.push(part);
  }
  return volume + separator + parts.join(separator);
}

export class WorkspaceTabs {
  private rows = new Map<string, Row>();
  private navigation = new Map<
    string,
    NavigationOptions & { detach(): void }
  >();
  private state: Snapshot = noTabs;
  private host?: Host | undefined;
  private listeners = new Set<() => void>();
  private generation = 0;
  private defaultSession = "";
  private viewed:
    | { sid: string; key: string; path: string; freshHome: boolean }
    | undefined;

  snapshot = () => this.state;
  subscribe = (notify: () => void) => {
    this.listeners.add(notify);
    return () => {
      this.listeners.delete(notify);
    };
  };
  attach(host: Host) {
    this.host = host;
    return () => {
      if (this.host === host) this.host = undefined;
    };
  }
  configureNavigation(
    entry: ExtensionEntry,
    signal: AbortSignal,
    options: NavigationOptions,
  ) {
    if (![4, 5].includes(entry.api) || !entry.permissions?.includes("ui.alter"))
      throw new Error("Navigation requires API 4 and ui.alter");
    if (signal.aborted) throw new Error("Extension disposed");
    if (
      !options ||
      typeof options !== "object" ||
      Array.isArray(options) ||
      Object.entries(options).some(
        ([key, value]) =>
          (key !== "hideRail" && key !== "hideDefaultTab") ||
          typeof value !== "boolean",
      )
    )
      throw new Error("Invalid navigation options");
    const request = {
      ...options,
      detach: () => signal.removeEventListener("abort", remove),
    };
    this.navigation.get(entry.id)?.detach();
    this.navigation.set(entry.id, request);
    const remove = () => {
      request.detach();
      if (this.navigation.get(entry.id) !== request) return;
      this.navigation.delete(entry.id);
      this.publish(this.state.current);
    };
    signal.addEventListener("abort", remove, { once: true });
    this.publish(this.state.current);
    return { remove };
  }
  private publish(current: WorkspaceTab | null) {
    const tabs = Object.freeze(
      Array.from(this.rows.values(), (row) => row.tab),
    );
    this.state = {
      current,
      tabs,
      hideRail: Array.from(this.navigation.values()).some((n) => n.hideRail),
      // A replacement must belong to the extension hiding the product tab.
      homeTab:
        tabs.find((tab) => this.navigation.get(tab.owner)?.hideDefaultTab) ??
        null,
    };
    for (const fn of this.listeners) fn();
  }
  // A deep link, a history pick and a browser back action all restore the
  // server's tab and supersede any pending tab switch.
  observe(sid: string, key: string, path: string, freshHome = false) {
    path = cleanWorkspacePath(path);
    const previous = this.viewed;
    if (
      previous?.sid !== sid ||
      previous.key !== key ||
      previous.path !== path ||
      previous.freshHome !== freshHome
    ) {
      this.generation++;
      this.viewed = { sid, key, path, freshHome };
    }
    if (!sid && !key) {
      const { homeTab } = this.state;
      if (
        freshHome &&
        !this.state.current &&
        homeTab &&
        (!boundWorkspace() || boundWorkspace() === homeTab.workspace)
      ) {
        this.publish(homeTab);
      }
      const current = this.rows.get(this.state.current?.key ?? "");
      if (current) current.last = "";
      else this.defaultSession = "";
      return;
    }
    if (!key) this.defaultSession = sid;
    const row = this.rows.get(key);
    const next = row && row.tab.workspace === path ? row : undefined;
    if (next) next.last = sid;
    if (this.state.current !== (next?.tab ?? null))
      this.publish(next?.tab ?? null);
  }
  async activate(key: string | null) {
    if (!key) {
      this.generation++;
      this.viewed = undefined;
      this.publish(null);
      if (this.defaultSession) this.host?.open(this.defaultSession);
      else this.host?.home();
      return;
    }
    const row = this.rows.get(key);
    if (!row) throw new Error("Unknown workspace tab");
    await row.handle.activate();
  }

  bind(
    entry: ExtensionEntry,
    signal: AbortSignal,
    sessions: () => ExtensionSessionsAPI,
  ) {
    const alive = () => {
      if (![4, 5].includes(entry.api))
        throw new Error("Workspace tabs require API 4");
      if (signal.aborted) throw new Error("Extension disposed");
    };
    const register = (spec: WorkspaceTabSpec): WorkspaceTabHandle => {
      alive();
      for (const scope of ["ui.page", "workspace.switch", "sessions.read"]) {
        if (!entry.permissions?.includes(scope))
          throw new Error("Workspace tabs require " + scope);
      }
      const { id, title, workspace, tools } = spec;
      if (
        typeof id !== "string" ||
        !/^[a-z][a-z0-9_-]{0,63}$/.test(id) ||
        !title.trim() ||
        title.length > 80 ||
        !/^(?:\/|[a-zA-Z]:[\\/]|\\\\)/.test(workspace.trim())
      )
        throw new Error("Invalid workspace tab");
      if (
        tools !== undefined &&
        (!Array.isArray(tools) ||
          tools.length > 256 ||
          new Set(tools).size !== tools.length ||
          tools.some(
            (n) => typeof n !== "string" || !/^[a-zA-Z0-9_.:-]{1,256}$/.test(n),
          ))
      )
        throw new Error("Invalid tab tools");
      const key = entry.id + "/" + id;
      if (this.rows.has(key))
        throw new Error("Duplicate workspace tab: " + key);
      const tab: WorkspaceTab = Object.freeze({
        key,
        id,
        title: title.trim(),
        workspace: cleanWorkspacePath(workspace),
        owner: entry.id,
        sha256: entry.sha256,
        ...(tools ? { tools: Object.freeze([...tools]) } : {}),
      });
      const check = () => {
        alive();
        if (this.rows.get(key) !== row)
          throw new Error("Workspace tab removed");
      };
      const listSessions = async (page: Page = {}) => {
        check();
        const items = await sessions().list({
          ...page,
          cwd: tab.workspace,
          workspaceTab: key,
        });
        check();
        return items.filter((s) => s.workspaceTab === key);
      };
      const select = async (target?: "new" | { id: string }) => {
        check();
        const seq = ++this.generation;
        const res = await fetch(
          "/coddy/workspace/context?path=" + encodeURIComponent(tab.workspace),
          { signal },
        );
        if (!res.ok || (await res.json()).path !== tab.workspace)
          throw new Error("Workspace unavailable: " + tab.workspace);
        let sid = target === "new" ? "" : (target?.id ?? row.last);
        if (target && target !== "new" && !target.id.trim())
          throw new Error("Missing session ID");
        if (sid) {
          const response = await fetch("/coddy/workspace/context", {
            signal,
            headers: { "X-Coddy-Session-ID": sid },
          });
          if (!response.ok && response.status !== 404)
            throw new Error("Session workspace unavailable");
          const ctx = response.ok ? await response.json() : null;
          if (ctx?.workspaceTab !== key || ctx.path !== tab.workspace) {
            if (target) throw new Error("Session outside workspace tab");
            sid = undefined;
          }
        }
        if (sid === undefined) {
          const [first] = await listSessions({ limit: 1 });
          sid = first?.id ?? "";
        }
        check();
        if (seq !== this.generation) return;
        if (!this.host) throw new Error("Workspace surface unavailable");
        if (boundWorkspace() && boundWorkspace() !== tab.workspace)
          throw new Error("Workspace locked");
        this.viewed = undefined;
        row.last = sid ?? "";
        this.publish(tab);
        if (sid) this.host.open(sid);
        else this.host.home(tab.workspace, target === "new");
      };
      const remove = () => {
        if (this.rows.get(key) !== row) return;
        this.rows.delete(key);
        signal.removeEventListener("abort", remove);
        this.publish(this.state.current === tab ? null : this.state.current);
      };
      const handle = {
        key,
        activate: () => select(),
        newSession: () => select("new"),
        createSession: async () => {
          check();
          if (boundWorkspace() && boundWorkspace() !== tab.workspace)
            throw new Error("Workspace locked");
          const sid = "sess_" + randomSessionHex(18);
          const response = await fetch(
            "/coddy/sessions/" + sid + "/workspace",
            {
              method: "POST",
              headers: {
                "Content-Type": "application/json",
                "X-Coddy-Session-ID": sid,
              },
              body: JSON.stringify({
                path: tab.workspace,
                workspaceTab: tabBinding(tab),
              }),
              signal,
            },
          );
          if (!response.ok)
            throw new Error("Workspace tab: HTTP " + response.status);
          const ctx = await response.json();
          check();
          if (
            ctx.workspaceTab !== key ||
            ctx.path !== tab.workspace ||
            ctx.id !== sid
          )
            throw new Error("Workspace tab mismatch");
          return sid;
        },
        openSession: (id: string) => select({ id }),
        listSessions,
        remove,
      };
      const row: Row = { tab, handle };
      this.rows.set(key, row);
      signal.addEventListener("abort", remove, { once: true });
      this.publish(this.state.current);
      if (this.viewed?.key === key)
        this.observe(
          this.viewed.sid,
          key,
          this.viewed.path,
          this.viewed.freshHome,
        );
      return handle;
    };
    return {
      register,
      current: () => {
        alive();
        return this.state.current;
      },
      list: () => {
        alive();
        return this.state.tabs;
      },
      activate: (key: string | null) => {
        alive();
        if (!entry.permissions?.includes("workspace.switch"))
          throw new Error("Requires workspace.switch");
        return this.activate(key);
      },
      onDidChange: (fn: (tab: WorkspaceTab | null) => void) => {
        alive();
        let previous = this.state.current;
        const unsubscribe = this.subscribe(() => {
          if (previous === this.state.current) return;
          previous = this.state.current;
          try {
            fn(previous);
          } catch (error) {
            console.warn("Workspace tab listener failed", error);
          }
        });
        const remove = () => {
          unsubscribe();
          signal.removeEventListener("abort", remove);
        };
        signal.addEventListener("abort", remove, { once: true });
        return { remove };
      },
    };
  }
}
