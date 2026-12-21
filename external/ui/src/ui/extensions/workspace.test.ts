import { afterEach, expect, test, vi } from "vitest";
import {
  attachWorkspace,
  extensionWorkspace,
  boundWorkspace,
} from "./workspace";
import {
  submissionAPI,
  prepareSubmission,
  executeEdit,
  type EditorAdapter,
  type EditorCall,
} from "./submission";

const owner = {
  id: "test",
  api: 4,
  sha256: "sha",
  permissions: ["tools.execute", "context.submit"],
};
const scope = () => new AbortController();
const json = (value: unknown) => new Response(JSON.stringify(value));
afterEach(() => {
  vi.unstubAllGlobals();
});

test("workspace resolves the selected session, paginates history, picks, opens and binds", async () => {
  const life = scope();
  const open = vi.fn();
  const detach = attachWorkspace({
    path: "/old",
    session: "s",
    open,
    pick: async () => "/picked",
  });
  const request = vi.fn(async (url: string, init: RequestInit) => {
    if (url.startsWith("/coddy/sessions"))
      return url.includes("cursor")
        ? json({
            sessions: [{ id: "s2", cwd: "/repo", updatedAt: "2026-03-01" }],
          })
        : json({
            items: [{ id: "s1", cwd: "/repo", updatedAt: "2026-02-01" }],
            nextCursor: "1",
          });
    if (url.includes("relativize")) return json({ paths: ["a"] });
    if (url.includes("?path="))
      return json({ path: decodeURIComponent(url.split("=")[1]!) });
    expect(init.headers).toEqual({ "X-Coddy-Session-ID": "s" });
    return json({ path: "/repo" });
  });
  vi.stubGlobal("fetch", request);
  const api = extensionWorkspace(life.signal);
  expect((await api.current()).path).toBe("/repo");
  expect(await api.pickFolder()).toBe("/picked");
  expect(await api.relativize(["/repo/a"])).toEqual(["a"]);
  expect((await api.lastSession())?.id).toBe("s2");
  await api.open("/picked");
  expect(open).toHaveBeenCalledWith("/picked");
  expect(Array.isArray(await api.listRecent())).toBe(true);
  await api.bind("/repo");
  expect(boundWorkspace()).toBe("/repo");
  await expect(api.open("/other")).rejects.toThrow("locked");
  life.abort();
  expect(boundWorkspace()).toBeUndefined();
  await expect(api.current()).rejects.toThrow();
  detach();
});

test("two simultaneous submissions never exchange context", async () => {
  const life = scope();
  vi.stubGlobal("fetch", async () => json({ path: "/repo" }));
  const api = submissionAPI(owner, life.signal);
  api.beforeSubmit(async ({ attachContext, text }) => {
    await Promise.resolve();
    attachContext(text);
  });
  const [a, b] = await Promise.all(
    ["a", "b"].map((text) => prepareSubmission(text, text, life.signal)),
  );
  expect(a?.contexts.map((x) => x.text)).toEqual(["a"]);
  expect(b?.contexts.map((x) => x.text)).toEqual(["b"]);
  life.abort();
  expect(await prepareSubmission("other", "", scope().signal)).toBeUndefined();
  expect(() =>
    submissionAPI({ ...owner, api: 3 }, scope().signal).beforeSubmit(() => {}),
  ).toThrow();
});

test("native review guards versions, rejects dirty buffers and groups undo", async () => {
  const life = scope();
  const call: EditorCall = {
    session_id: "s",
    workspace: "/repo",
    tool_call_id: "t",
    tool: "edit",
    arguments: {},
    deadline: Date.now() + 60000,
    preview: { path: "/repo/a", version: "hash", before: "a", after: "b" },
  };
  const doc = { version: 1, text: "a", dirty: false, exists: true };
  const applyEdit = vi.fn(async () => {});
  const undo = vi.fn(async () => {});
  const adapter: EditorAdapter = {
    workspace: "/repo",
    readDocument: async () => ({ ...doc }),
    showDiff: async () => "reject",
    applyEdit,
    undo,
  };
  const handle = submissionAPI(owner, life.signal).registerEditor(
    "native",
    adapter,
  );
  const run = () => executeEdit(adapter, call, life.signal);
  expect((await run()).status).toBe("rejected");
  adapter.showDiff = async () => {
    doc.version++;
    return "accept";
  };
  expect((await run()).status).toBe("error");
  doc.dirty = true;
  adapter.showDiff = async () => "accept";
  expect((await run()).status).toBe("error");
  expect(applyEdit).not.toHaveBeenCalled();
  doc.dirty = false;
  expect(await run()).toMatchObject({ status: "handled", version: "hash" });
  expect(applyEdit).toHaveBeenCalledWith(
    expect.objectContaining({ expectedVersion: 2, undoGroup: "s/t" }),
  );
  await handle.undo("s/t");
  expect(undo).toHaveBeenCalledWith("s/t");
  applyEdit.mockRejectedValueOnce(new Error("lost"));
  expect((await run()).status).toBe("unknown_outcome");
  life.abort();
  expect((await run()).status).toBe("error");
});
