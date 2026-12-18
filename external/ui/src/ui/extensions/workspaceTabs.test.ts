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
  return { registry, life, host, tabs, request };
}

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
