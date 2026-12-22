import { afterEach, expect, test, vi } from "vitest";
import {
  persistWorkspaceGroup,
  savedWorkspaceGroup,
  resolveSavedProject,
} from "./workspaceGroup";

const draft = { name: "New", folders: [] };
const current = { id: "p1", name: "Product", revision: "r+1" };
const conflict = () =>
  Response.json({ error: { message: "conflict" }, current }, { status: 409 });
const endpoint = "/coddy/workspace/group?path=%2Fwork&expectedRevision=";
afterEach(() => {
  vi.unstubAllGlobals();
});

test("a confirmed replacement targets only the revision shown in the conflict", async () => {
  const saved = { ...draft, id: "p2", revision: "r2" };
  const fetch = vi
    .fn()
    .mockResolvedValueOnce(Response.json({ ...current, folders: [] }))
    .mockResolvedValueOnce(conflict())
    .mockResolvedValueOnce(Response.json(saved));
  vi.stubGlobal("fetch", fetch);
  const confirm = vi.fn(async () => true);
  await expect(persistWorkspaceGroup("/work", draft, confirm)).resolves.toEqual(
    saved,
  );
  expect(confirm).toHaveBeenCalledWith("Product");
  expect(fetch.mock.calls.map(([url]) => url)).toEqual([
    "/coddy/workspace/group?path=%2Fwork",
    endpoint,
    `${endpoint}r%2B1&replace=true`,
  ]);
});

test("a stale edit needs consent and a second conflict stops the save", async () => {
  const fetch = vi.fn(async () => conflict());
  vi.stubGlobal("fetch", fetch);
  const confirm = vi.fn(async () => true);
  await expect(
    persistWorkspaceGroup(
      "/work",
      { ...draft, id: "p1", revision: "r0" },
      confirm,
    ),
  ).rejects.toThrow();
  expect(confirm).toHaveBeenCalledTimes(1);
  expect(fetch).toHaveBeenCalledTimes(2);
  expect(fetch).toHaveBeenLastCalledWith(
    `${endpoint}r%2B1`,
    expect.objectContaining({ method: "PUT" }),
  );
});

test("a removed project cannot be recreated from a stale revision", async () => {
  const fetch = vi.fn(async () =>
    Response.json({ current: null }, { status: 409 }),
  );
  vi.stubGlobal("fetch", fetch);
  const confirm = vi.fn();
  await expect(
    persistWorkspaceGroup(
      "/work",
      { ...draft, id: "p1", revision: "r0" },
      confirm,
    ),
  ).rejects.toThrow();
  expect(confirm).not.toHaveBeenCalled();
  expect(fetch).toHaveBeenCalledOnce();
});

test("missing server revisions cannot turn saved projects into new drafts", async () => {
  const fetch = vi.fn(async () => Response.json(draft));
  vi.stubGlobal("fetch", fetch);
  await expect(savedWorkspaceGroup("/work", "GET")).rejects.toThrow();
  await expect(
    persistWorkspaceGroup("/work", { ...draft, id: "p1" }, vi.fn()),
  ).rejects.toThrow();
  await expect(
    persistWorkspaceGroup("/work", draft, vi.fn()),
  ).rejects.toThrow();
  expect(fetch).toHaveBeenCalledTimes(2);
  expect(fetch).toHaveBeenLastCalledWith(
    "/coddy/workspace/group?path=%2Fwork",
    { method: "GET" },
  );
});

test("History retains the nested identity and revision and rejects legacy results", async () => {
  const group = { ...current, folders: [] };
  const result = { projectId: current.id, path: "/work", group };
  vi.stubGlobal(
    "fetch",
    vi
      .fn()
      .mockResolvedValueOnce(Response.json(result))
      .mockResolvedValueOnce(Response.json({ ...result, group: draft })),
  );
  const resolve = () =>
    resolveSavedProject(current.id, ["/work"], new AbortController().signal);
  await expect(resolve()).resolves.toEqual({ path: "/work", group });
  await expect(resolve()).rejects.toThrow();
});
