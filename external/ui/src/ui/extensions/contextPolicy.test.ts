import { afterEach, expect, test, vi } from "vitest";
import { contextPolicyAPI } from "./contextPolicy";
import { prepareSubmission, submissionAPI } from "./submission";

const owner = {
  id: "test",
  api: 4,
  sha256: "sha",
  permissions: ["context.manage", "context.submit", "sessions.read"],
};
let life = new AbortController();
const api = () => contextPolicyAPI(owner, life.signal, () => "s");
afterEach(() => {
  life.abort();
  life = new AbortController();
  vi.unstubAllGlobals();
});

test("a standalone catalog is pinned to each submission and removed on abort", async () => {
  vi.stubGlobal("fetch", async () => Response.json({ path: "/repo" }));
  const { tools } = api();
  const names = ["read"];
  const old = tools.configureCatalog({ strategy: "eager" });
  tools.configureCatalog({ strategy: "lazy", alwaysInclude: names });
  names.push("write");
  old.remove();
  tools.describe("read", { description: "Read", compactSchema: true });
  const turn = await prepareSubmission("a", "test", life.signal);
  expect(turn?.policies).toEqual([
    {
      id: "test",
      sha256: "sha",
      catalog: { strategy: "lazy", alwaysInclude: ["read"] },
      descriptions: { read: { description: "Read", compactSchema: true } },
    },
  ]);
  life.abort();
  expect(
    await prepareSubmission("b", "test", new AbortController().signal),
  ).toBeUndefined();
  expect(() => tools.configureCatalog({ strategy: "eager" })).toThrow();
});

test("concurrent sends snapshot different profiles and only narrow tools", async () => {
  vi.stubGlobal("fetch", async () =>
    Response.json({ path: "/repo", workspaceTab: "desk/chat" }),
  );
  api().prompts.registerProfile({
    id: "light",
    system: "Short.",
    inherit: false,
  });
  submissionAPI(owner, life.signal).beforeSubmit(async (ctx) => {
    expect(ctx.workspaceTab).toBe("desk/chat");
    await Promise.resolve();
    if (ctx.text === "chat") {
      ctx.setPromptProfile("light");
      ctx.tools.disableAll();
    } else ctx.tools.allowOnly(["read", "grep"]);
    ctx.tools.allowOnly(["read", "write"]);
  });
  const [a, b] = await Promise.all(
    ["chat", "read"].map((t) => prepareSubmission(t, t, life.signal)),
  );
  expect(a?.policies?.[0]).toMatchObject({
    profile: { id: "light" },
    allowOnly: [],
  });
  expect(b?.policies?.[0]).toEqual({
    id: "test",
    sha256: "sha",
    allowOnly: ["read"],
  });
});

test("management needs its own permission and cannot select another owner's profile", async () => {
  vi.stubGlobal("fetch", async () => Response.json({ path: "/repo" }));
  for (const other of [
    { ...owner, api: 3 },
    { ...owner, permissions: ["context.submit"] },
  ]) {
    expect(() =>
      contextPolicyAPI(other, life.signal, () => null).tools.describe(
        "read",
        {},
      ),
    ).toThrow();
  }
  api().prompts.registerProfile({ id: "x", system: "private" });
  submissionAPI({ ...owner, id: "foreign" }, life.signal).beforeSubmit((ctx) =>
    ctx.setPromptProfile("x"),
  );
  await expect(prepareSubmission("s", "x", life.signal)).rejects.toThrow(
    /Unknown prompt profile/,
  );
});

test("estimates distinguish context size, provider usage and unknown cache counts", async () => {
  const fetch = vi.fn(async () =>
    Response.json({
      stats: {
        contextBreakdown: { windowUsage: 120, toolDefinitions: 20, mcp: 2 },
        tokenUsageTotal: { inputTokens: 300 },
      },
      contextWindow: { model: "demo", tokens: 900 },
    }),
  );
  vi.stubGlobal("fetch", fetch);
  const { tools, context } = api();
  expect(await context.estimate("abө😄cd")).toBe(4);
  expect(await context.breakdown()).toMatchObject({
    windowUsage: 120,
    contextWindow: { tokens: 900 },
  });
  expect(await tools.estimateTokens()).toBe(22);
  expect(await context.cacheStats()).toEqual({ inputTokens: 300 });
  expect(fetch).toHaveBeenCalledWith("/coddy/sessions/s/stats", {
    signal: life.signal,
  });
  await expect(
    contextPolicyAPI(
      { ...owner, permissions: [] },
      life.signal,
      () => "s",
    ).context.breakdown(),
  ).rejects.toThrow(/sessions.read/);
});

test("context management and estimates support API 5 without bypassing permissions", async () => {
  const v5 = { ...owner, api: 5 };
  const { tools, context } = contextPolicyAPI(v5, life.signal, () => null);
  expect(tools.describe("read", {})).toHaveProperty("remove");
  expect(await context.estimate("hello")).toBe(2);
  expect(await context.breakdown()).toBeNull();

  const restricted = contextPolicyAPI(
    { ...v5, permissions: [] },
    life.signal,
    () => null,
  );
  expect(() => restricted.tools.describe("read", {})).toThrow(
    "Requires API 4 or 5 and context.manage",
  );
  await expect(restricted.context.breakdown()).rejects.toThrow(
    "Requires API 4 or 5 and sessions.read",
  );
  await expect(
    contextPolicyAPI(
      { ...owner, api: 3 },
      life.signal,
      () => null,
    ).context.estimate("hello"),
  ).rejects.toThrow("Requires API 4 or 5");
});
