import { afterEach, expect, test, vi } from "vitest";
import { WorkspaceTabs } from "./workspaceTabs";
import { extensionSessions } from "./sessions";

afterEach(() => vi.unstubAllGlobals());
const code = {
  id: "code",
  title: "Code",
  workspace: "/project",
  tools: ["read", "write"],
};
const cowork = {
  id: "cowork",
  title: "Cowork",
  workspace: "/project",
  tools: ["read"],
};
function setup(
  api = 4,
  permissions = ["ui.page", "sessions.read", "workspace.switch"],
) {
  const registry = new WorkspaceTabs();
  const life = new AbortController();
  const host = { home: vi.fn(), open: vi.fn() };
  registry.attach(host);
  const entry = {
    id: "demo",
    name: "Demo",
    api,
    sha256: "hash",
    enabled: true,
    entry_sha256: "asset",
    ui: { entry: "main.js" },
    version: "1",
    permissions,
  };
  const request = vi.fn(async (url: string, init?: RequestInit) => {
    if (url.endsWith("/workspace"))
      return Response.json({
        id: url.split("/")[3],
        workspaceTab: "demo/code",
        path: "/project",
      });
    if (url === "/coddy/workspace/context" && init?.headers)
      return Response.json({ workspaceTab: "demo/code", path: "/project" });
    const u = new URL(url, "http://example.test");
    if (u.pathname === "/coddy/workspace/context")
      return Response.json({ path: u.searchParams.get("path") });
    const key = u.searchParams.get("workspace_tab");
    return Response.json({
      sessions:
        key === "demo/code"
          ? [
              { id: "s1", workspaceTab: key, cwd: "/project" },
              { id: "s2", workspaceTab: key, cwd: "/project" },
            ]
          : [],
    });
  });
  vi.stubGlobal("fetch", request);
  const tabs = registry.bind(entry, life.signal, () =>
    extensionSessions(life.signal, { request }),
  );
  return { registry, life, host, tabs, request, entry };
}

test("navigation changes are scoped to a live API 4 extension with ui.alter", () => {
  const { registry, entry, life } = setup(4, ["ui.alter"]);
  const configure = (owner = entry) =>
    registry.configureNavigation(owner, life.signal, { hideRail: true });
  expect(() => configure({ ...entry, api: 3 })).toThrow(/API 4/);
  expect(() => configure({ ...entry, permissions: [] })).toThrow(/ui.alter/);
  expect(() =>
    registry.configureNavigation(entry, life.signal, {
      hideRail: "yes" as never,
    }),
  ).toThrow(/Invalid/);
  const old = configure();
  const replacement = configure();
  old.remove();
  expect(registry.snapshot().hideRail).toBe(true);
  configure({ ...entry, id: "another" });
  replacement.remove();
  expect(registry.snapshot().hideRail).toBe(true);
  life.abort();
  expect(registry.snapshot().hideRail).toBe(false);
  expect(configure).toThrow(/disposed/);
});

test("only an owner's own tabs replace the product tab on a fresh home", () => {
  const { registry, entry, tabs, life, host } = setup(4, [
    "ui.alter",
    "ui.page",
    "workspace.switch",
    "sessions.read",
  ]);
  const foreign = registry.configureNavigation(
    { ...entry, id: "another" },
    life.signal,
    { hideDefaultTab: true },
  );
  const first = tabs.register(code);
  const second = tabs.register(cowork);
  expect(registry.snapshot().homeTab).toBeNull();
  const handle = registry.configureNavigation(entry, life.signal, {
    hideDefaultTab: true,
  });
  expect(registry.snapshot().hideRail).toBe(false);
  expect(registry.snapshot().homeTab?.key).toBe(first.key);
  registry.observe("native", "", "/project");
  expect(tabs.current()).toBeNull();
  registry.observe("", "", "/project");
  expect(tabs.current()).toBeNull();
  registry.observe("", "", "", true);
  expect(tabs.current()?.key).toBe(first.key);
  expect(host.open).not.toHaveBeenCalled();
  registry.observe("other", second.key, "/project");
  expect(tabs.current()?.key).toBe(second.key);
  first.remove();
  expect(registry.snapshot().homeTab?.key).toBe(second.key);
  second.remove();
  expect(registry.snapshot().homeTab).toBeNull();
  handle.remove();
  foreign.remove();
});

test("workspace tabs remember the last selected chat and isolate sessions in the same folder", async () => {
  const { registry, life, host, tabs, request } = setup();
  const a = tabs.register(code),
    b = tabs.register(cowork);
  expect(() => tabs.register(code)).toThrow(/Duplicate/);
  const notified = vi.fn();
  tabs.onDidChange(notified);
  await a.activate();
  expect(host.open).toHaveBeenLastCalledWith("s1");
  expect(tabs.current()?.tools).toEqual(["read", "write"]);
  registry.observe("s2", "demo/code", "/project");
  await b.activate();
  expect(host.home).toHaveBeenLastCalledWith("/project", false);
  expect(await b.listSessions()).toHaveLength(0);
  expect(request.mock.calls.at(-1)?.[0]).toContain(
    "workspace_tab=demo%2Fcowork",
  );
  await expect(b.openSession("s2")).rejects.toThrow(/outside/);
  await tabs.activate(a.key);
  expect(host.open).toHaveBeenLastCalledWith("s2");
  expect(notified).toHaveBeenCalledTimes(3);
  await a.newSession();
  expect(host.home).toHaveBeenCalledTimes(2);
  a.remove();
  expect(tabs.current()).toBeNull();
  await expect(a.activate()).rejects.toThrow(/removed/);
  life.abort();
  expect(registry.snapshot().tabs).toHaveLength(0);
  expect(() => tabs.list()).toThrow(/disposed/);
});
test("restores a deep link even when the owner starts late", async () => {
  const { registry, tabs, host } = setup();
  registry.observe("s1", "demo/code", "/project");
  tabs.register(code);
  expect(tabs.current()?.id).toBe("code");
  registry.observe("s3", "", "/project");
  expect(tabs.current()).toBeNull();
  await tabs.activate("demo/code");
  await tabs.activate(null);
  expect(host.open).toHaveBeenLastCalledWith("s3");
});
test("an older folder probe cannot win a tab switch", async () => {
  const { request, tabs, host } = setup();
  const a = tabs.register(code),
    b = tabs.register(cowork);
  let resume!: (r: Response) => void;
  request.mockImplementationOnce(
    () =>
      new Promise<Response>((resolve) => {
        resume = resolve;
      }),
  );
  const pending = a.activate();
  await b.activate();
  resume(Response.json({ path: "/project" }));
  await pending;
  expect(tabs.current()?.key).toBe(b.key);
  expect(host.open).not.toHaveBeenCalled();
});

test.each([
  { action: "a History pick in the same tab", next: "s2", opens: [] },
  { action: "a return home", next: "", opens: [] },
  { action: "an identical observation", next: "s1", opens: [["s1"]] },
])("a pending activation respects $action", async ({ next, opens }) => {
  const { registry, request, tabs, host } = setup();
  const tab = tabs.register(code);
  registry.observe("s1", tab.key, code.workspace);
  let resume!: (r: Response) => void;
  request.mockImplementationOnce(
    () => new Promise<Response>((resolve) => (resume = resolve)),
  );
  const pending = tab.openSession("s1");
  registry.observe(next, next ? tab.key : "", next ? code.workspace : "");
  resume(Response.json({ path: code.workspace }));
  await pending;
  expect(host.open.mock.calls).toEqual(opens);
  expect(host.home).not.toHaveBeenCalled();
});

test.each([
  [" /project//child/.././ ", "/project"],
  ["///", "/"],
  ["/project\\name/", "/project\\name"],
  ["C:/work//child/../", "C:\\work"],
  ["C:/", "C:\\"],
  ["\\\\server\\share/work/../src/", "\\\\server\\share\\src"],
  ["\\\\server\\share\\", "\\\\server\\share\\"],
])("uses the server path for workspace %j", async (input, path) => {
  const { registry, request, tabs, host } = setup();
  const key = "demo/code";
  request.mockImplementation(async (url, init) => {
    if (url.endsWith("/workspace"))
      return Response.json({ id: url.split("/")[3], workspaceTab: key, path });
    if (url === "/coddy/workspace/context" && init?.headers)
      return Response.json({ workspaceTab: key, path });
    return Response.json({ path, sessions: [] });
  });
  registry.observe("s1", key, path);
  const tab = tabs.register({ ...code, workspace: input });
  expect(tabs.current()?.key).toBe(key);
  expect(tabs.list()[0]?.workspace).toBe(path);
  await tab.activate();
  expect(request.mock.calls[0]?.[0]).toBe(
    "/coddy/workspace/context?path=" + encodeURIComponent(path),
  );
  expect(host.open).toHaveBeenCalledWith("s1");
  await tab.createSession();
  expect(JSON.parse(String(request.mock.calls.at(-1)?.[1]?.body)).path).toBe(
    path,
  );
  await tab.listSessions();
  const url = new URL(request.mock.calls.at(-1)![0], "https://example.test");
  expect(url.searchParams.get("cwd")).toBe(path);
  await tab.newSession();
  expect(host.home).toHaveBeenCalledWith(path, true);
  registry.observe("native", "", path);
  registry.observe("s1", key, input.trim());
  expect(tabs.current()?.key).toBe(key);
});

test("requires scopes, valid local names, exact tools and absolute folders", () => {
  expect(() => setup(3).tabs.register(code)).toThrow(/API 4/);
  expect(() => setup(4, ["ui.page"]).tabs.register(code)).toThrow(
    /workspace.switch/,
  );
  const { tabs } = setup();
  for (const bad of [
    { id: "other/key" },
    { tools: ["*"] },
    { tools: ["read", "read"] },
    { workspace: "relative" },
  ])
    expect(() => tabs.register({ ...code, ...bad })).toThrow();
  tabs.register({ ...code, tools: [] });
  expect(tabs.list()[0]?.tools).toEqual([]);
});

test("creates a chat with the tab grants without navigating", async () => {
  const { tabs, host, request } = setup();
  const handle = tabs.register(code);
  const id = await handle.createSession();
  expect(id).toMatch(/^sess_[a-f0-9]{36}$/);
  expect(JSON.parse(String(request.mock.calls[0]?.[1]?.body))).toEqual({
    path: "/project",
    workspaceTab: {
      id: "code",
      owner: "demo",
      sha256: "hash",
      tools: code.tools,
    },
  });
  expect(host.open).not.toHaveBeenCalled();
  await handle.openSession(id);
  expect(host.open).toHaveBeenCalledWith(id);
});
