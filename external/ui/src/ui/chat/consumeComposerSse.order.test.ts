import { afterEach, expect, test, vi } from "vitest";
import {
  consumeComposerSseReader,
  minMeasurableThinkingMs,
  type ConsumeComposerSseParams,
} from "./consumeComposerSse";
import type { TranscriptItem } from "./types";

afterEach(() => vi.unstubAllGlobals());

function mockReader(text: string): ReadableStreamDefaultReader<Uint8Array> {
  const chunks = [new TextEncoder().encode(text)];
  let i = 0;
  return {
    read: async () =>
      i < chunks.length
        ? { done: false, value: chunks[i++]! }
        : { done: true, value: undefined },
    cancel: async () => {},
    releaseLock: () => {},
    closed: Promise.resolve(undefined),
  } as unknown as ReadableStreamDefaultReader<Uint8Array>;
}

function textEvent(content: string): string {
  return `data: ${JSON.stringify({ choices: [{ delta: { content } }] })}\n\n`;
}

async function drive(
  sse: string,
  resume?: string,
  durations = new Map<string, number>(),
): Promise<TranscriptItem[]> {
  // rAF-batched tool flushes are drained synchronously by the text handler; make
  // requestAnimationFrame a no-op so the test does not depend on frame timing.
  vi.stubGlobal("requestAnimationFrame", () => 0);
  const items: TranscriptItem[] = [];
  let idc = 0;
  const params: ConsumeComposerSseParams = {
    reader: mockReader(sse),
    dec: new TextDecoder(),
    carry: { buf: "" },
    assistantId: "a-init",
    applyStreamItems: (fn) => {
      const next = fn(items.slice());
      items.length = 0;
      items.push(...next);
    },
    setTokenUsage: () => {},
    setContextUsage: () => {},
    tokenBaselineRef: { current: { input: 0, output: 0, total: 0 } },
    reasoningDurationMsByContentRef: { current: durations },
    newId: (p) => `${p}-${idc++}`,
  };
  if (resume !== undefined) {
    params.cursor = {
      frames: 0,
      assistantId: params.assistantId,
      segmentDirty: false,
      segmentHasText: false,
    };
    await consumeComposerSseReader(params);
    params.cursor.flush?.();
    expect(params.cursor.frames).toBe(sse.split("\n\n").length - 1);
    params.reader = mockReader(resume);
  }
  const res = await consumeComposerSseReader(params);
  res.flushToolQueue();
  if (resume !== undefined) {
    expect(res.assistantIds).toEqual(
      items.filter((it) => it.type === "assistant_message").map((it) => it.id),
    );
  }
  return items;
}

test.each([
  [false, null],
  [true, { inputTokens: 0, outputTokens: 0, totalTokens: 0 }],
  [undefined, { inputTokens: 0, outputTokens: 0, totalTokens: 0 }],
])("token usage presence %s is respected", async (known, expected) => {
  const updates: unknown[] = [];
  const params: ConsumeComposerSseParams = {
    reader: mockReader(
      `event: token_usage\ndata: ${JSON.stringify({ inputTokens: 0, outputTokens: 0, totalTokens: 0, usageKnown: known })}\n\ndata: [DONE]\n\n`,
    ),
    dec: new TextDecoder(),
    carry: { buf: "" },
    assistantId: "a",
    applyStreamItems: () => {},
    setTokenUsage: (u) => updates.push(u),
    setContextUsage: () => {},
    tokenBaselineRef: { current: { input: 0, output: 0, total: 0 } },
    reasoningDurationMsByContentRef: { current: new Map() },
    newId: (p) => p,
  };
  await consumeComposerSseReader(params);
  expect(updates).toEqual([expected]);
});

test("unknown usage remains unknown after a later known call", async () => {
  const updates: unknown[] = [];
  const event = (known: boolean) =>
    `event: token_usage\ndata: ${JSON.stringify({ inputTokens: 3, outputTokens: 2, totalTokens: 5, usageKnown: known })}\n\n`;
  await consumeComposerSseReader({
    reader: mockReader(event(false) + event(true) + "data: [DONE]\n\n"),
    dec: new TextDecoder(),
    carry: { buf: "" },
    assistantId: "a",
    applyStreamItems: () => {},
    setTokenUsage: (u) => updates.push(u),
    setContextUsage: () => {},
    tokenBaselineRef: { current: { input: 0, output: 0, total: 0 } },
    reasoningDurationMsByContentRef: { current: new Map() },
    newId: (p) => p,
  });
  expect(updates).toEqual([null, null]);
});

test("cached input accumulates across call frames in the session baseline", async () => {
  const updates: unknown[] = [];
  const baseline = {
    current: { input: 100, output: 20, total: 120, cached: 30 },
  };
  const event = (cachedInputTokens: number, totalTokens: number) =>
    `event: token_usage\ndata: ${JSON.stringify({ inputTokens: 10, outputTokens: 2, totalTokens, cachedInputTokens })}\n\n`;
  await consumeComposerSseReader({
    reader: mockReader(event(5, 12) + event(7, 24) + "data: [DONE]\n\n"),
    dec: new TextDecoder(),
    carry: { buf: "" },
    assistantId: "a",
    applyStreamItems: () => {},
    setTokenUsage: (u) => updates.push(u),
    setContextUsage: () => {},
    tokenBaselineRef: baseline,
    reasoningDurationMsByContentRef: { current: new Map() },
    newId: (p) => p,
  });
  expect(updates).toMatchObject([
    {
      inputTokens: 110,
      outputTokens: 22,
      totalTokens: 132,
      cachedInputTokens: 35,
    },
    {
      inputTokens: 120,
      outputTokens: 24,
      totalTokens: 144,
      cachedInputTokens: 42,
    },
  ]);
  expect(baseline.current.cached).toBe(42);
});

test("session totals do not double count a replay already included in the snapshot", async () => {
  const updates: unknown[] = [];
  const baseline = {
    current: { input: 110, output: 22, total: 132, cached: 35 },
  };
  const event = (
    inputTokens: number,
    outputTokens: number,
    cachedInputTokens: number,
    sessionTotals: Record<string, number>,
  ) =>
    `event: token_usage\ndata: ${JSON.stringify({ inputTokens, outputTokens, cachedInputTokens, totalTokens: inputTokens + outputTokens, sessionTotals })}\n\n`;
  await consumeComposerSseReader({
    reader: mockReader(
      event(10, 2, 5, {
        inputTokens: 110,
        outputTokens: 22,
        totalTokens: 132,
        cachedInputTokens: 35,
      }) +
        event(20, 3, 7, {
          inputTokens: 130,
          outputTokens: 25,
          totalTokens: 155,
          cachedInputTokens: 42,
        }) +
        "data: [DONE]\n\n",
    ),
    dec: new TextDecoder(),
    carry: { buf: "" },
    assistantId: "a",
    applyStreamItems: () => {},
    setTokenUsage: (u) => updates.push(u),
    setContextUsage: () => {},
    tokenBaselineRef: baseline,
    reasoningDurationMsByContentRef: { current: new Map() },
    newId: (p) => p,
  });
  expect(updates).toEqual([
    {
      inputTokens: 110,
      outputTokens: 22,
      totalTokens: 132,
      cachedInputTokens: 35,
    },
    {
      inputTokens: 130,
      outputTokens: 25,
      totalTokens: 155,
      cachedInputTokens: 42,
    },
  ]);
});

test("a legacy session usage frame without cumulative totals is not added to a snapshot", async () => {
  const updates: unknown[] = [];
  await consumeComposerSseReader({
    reader: mockReader(
      `event: token_usage\ndata: ${JSON.stringify({ inputTokens: 10, outputTokens: 2, totalTokens: 12, cachedInputTokens: 5, sessionUsageKnown: true })}\n\ndata: [DONE]\n\n`,
    ),
    dec: new TextDecoder(),
    carry: { buf: "" },
    assistantId: "a",
    applyStreamItems: () => {},
    setTokenUsage: (u) => updates.push(u),
    setContextUsage: () => {},
    tokenBaselineRef: {
      current: { input: 110, output: 22, total: 132, cached: 35 },
    },
    reasoningDurationMsByContentRef: { current: new Map() },
    newId: (p) => p,
  });
  expect(updates).toEqual([null]);
});

test("usage_update replaces the displayed current context after compaction", async () => {
  vi.stubGlobal("requestAnimationFrame", () => 0);
  const updates: Array<{ used: number; size: number }> = [];
  const params: ConsumeComposerSseParams = {
    reader: mockReader(
      `event: usage_update\ndata: ${JSON.stringify({ sessionUpdate: "usage_update", used: 42000, size: 128000 })}\n\n` +
        `data: [DONE]\n\n`,
    ),
    dec: new TextDecoder(),
    carry: { buf: "" },
    assistantId: "a-init",
    applyStreamItems: () => {},
    setTokenUsage: () => {},
    setContextUsage: (u) => updates.push(u),
    tokenBaselineRef: { current: { input: 0, output: 0, total: 0 } },
    reasoningDurationMsByContentRef: { current: new Map() },
    newId: (p) => p,
  };

  await consumeComposerSseReader(params);

  expect(updates).toEqual([{ used: 42000, size: 128000 }]);
});

// Regression for the streaming-order bug: while a turn streams, text emitted
// AFTER a tool call must render BELOW that tool (interleaved in arrival order),
// not collapse into a single bubble pinned above all tools.
test("streaming interleaves text and tool calls in arrival order", async () => {
  const sse =
    textEvent("Reading files. ") +
    `event: tool_call\ndata: ${JSON.stringify({ toolCallId: "tc1", title: "read", kind: "read", status: "pending" })}\n\n` +
    `event: tool_call_update\ndata: ${JSON.stringify({ toolCallId: "tc1", status: "completed", content: [{ content: { text: "ok" } }] })}\n\n` +
    textEvent("All good.") +
    `data: [DONE]\n\n`;

  const items = await drive(sse);

  const shape = items.map((it) =>
    it.type === "assistant_message"
      ? `text:${it.content}`
      : it.type === "tool_call"
        ? `tool:${it.toolCallId}`
        : it.type,
  );
  expect(shape).toEqual(["text:Reading files. ", "tool:tc1", "text:All good."]);
});

test("completed share_file metadata attaches its artifacts to the live tool row", async () => {
  const artifact = {
    id: "file-1",
    name: "report.pdf",
    sha256: "a".repeat(64),
    size: 1024,
    url: "/coddy/sessions/s1/artifacts/file-1",
  };
  const items = await drive(
    `event: tool_call\ndata: ${JSON.stringify({ toolCallId: "share-1", title: "share_file", status: "pending" })}\n\n` +
      `event: tool_call_update\ndata: ${JSON.stringify({ toolCallId: "share-1", status: "completed", content: [{ content: { text: "shared" } }], meta: { coddy: { artifacts: [artifact] } } })}\n\n`,
  );

  const tool = items.find(
    (item): item is Extract<TranscriptItem, { type: "tool_call" }> =>
      item.type === "tool_call",
  );
  expect(tool?.artifacts).toEqual([artifact]);
});

test("completed todo calls keep the plan snapshot sent with their status update", async () => {
  const todoPlan = [
    { content: "Inspect existing cards", status: "completed" },
    { content: "Render the preview", status: "in_progress" },
  ];
  const sse =
    `event: tool_call\ndata: ${JSON.stringify({ toolCallId: "todo-1", title: "coddy_todo_item_update", kind: "todo", status: "pending" })}\n\n` +
    `event: tool_call_update\ndata: ${JSON.stringify({ toolCallId: "todo-1", status: "completed", content: [{ content: { text: "updated item 1" } }], _meta: { coddy: { todoPlan } } })}\n\n` +
    `data: [DONE]\n\n`;

  const items = await drive(sse);
  const call = items.find(
    (item): item is Extract<TranscriptItem, { type: "tool_call" }> =>
      item.type === "tool_call" && item.toolCallId === "todo-1",
  );

  expect(call?.todoPlan).toEqual(todoPlan);
});

test("failed tool calls retain max_tokens cutoff metadata from live SSE", async () => {
  const data = { kind: "max_tokens_tool_cutoff", max_tokens: 4096 };
  const sse =
    `event: tool_call\ndata: ${JSON.stringify({ toolCallId: "cutoff-live", title: "run_command", kind: "execute", status: "pending", arguments: "{}" })}\n\n` +
    `event: tool_call_update\ndata: ${JSON.stringify({ toolCallId: "cutoff-live", status: "failed", content: [{ content: { text: "Tool not run: the model hit its max_tokens output limit (4096)" } }], _meta: { coddy: { data } } })}\n\n` +
    `data: [DONE]\n\n`;

  const items = await drive(sse);
  const call = items.find(
    (item): item is Extract<TranscriptItem, { type: "tool_call" }> =>
      item.type === "tool_call" && item.toolCallId === "cutoff-live",
  );
  expect(call?.status).toBe("failed");
  expect(call?.data).toEqual(data);
});

test("a completed read keeps the pictures its call showed the model", async () => {
  const images = [
    {
      name: "shot.png",
      mime_type: "image/png",
      asset: "shot-1a2b.png",
      url: "/coddy/sessions/s1/assets/shot-1a2b.png",
      preview_url: "/coddy/sessions/s1/assets/shot-1a2b.png/thumbnail",
    },
  ];
  const sse =
    `event: tool_call\ndata: ${JSON.stringify({ toolCallId: "r1", title: "read", kind: "read", status: "pending" })}\n\n` +
    `event: tool_call_update\ndata: ${JSON.stringify({ toolCallId: "r1", status: "completed", content: [{ content: { text: "shot.png: PNG image" } }], _meta: { coddy: { images } } })}\n\n` +
    `data: [DONE]\n\n`;

  const items = await drive(sse);
  const call = items.find(
    (item): item is Extract<TranscriptItem, { type: "tool_call" }> =>
      item.type === "tool_call" && item.toolCallId === "r1",
  );

  expect(call?.images).toEqual([
    {
      name: "shot.png",
      mimeType: "image/png",
      url: "/coddy/sessions/s1/assets/shot-1a2b.png",
      previewUrl: "/coddy/sessions/s1/assets/shot-1a2b.png/thumbnail",
    },
  ]);
  expect(items.some((item) => item.type === "user_message")).toBe(false);
});

test("a completed MCP call keeps the screenshot its tool returned", async () => {
  const images = [
    {
      name: "browser-take_screenshot-1.png",
      mime_type: "image/png",
      asset: "browser-take_screenshot-1-1a2b.png",
      url: "/coddy/sessions/s1/assets/browser-take_screenshot-1-1a2b.png",
      preview_url:
        "/coddy/sessions/s1/assets/browser-take_screenshot-1-1a2b.png/thumbnail",
    },
  ];
  const sse =
    `event: tool_call\ndata: ${JSON.stringify({ toolCallId: "m1", title: "browser__take_screenshot", kind: "other", status: "pending" })}\n\n` +
    `event: tool_call_update\ndata: ${JSON.stringify({ toolCallId: "m1", status: "completed", content: [], _meta: { coddy: { images } } })}\n\n` +
    `data: [DONE]\n\n`;

  const items = await drive(sse);
  const call = items.find(
    (item): item is Extract<TranscriptItem, { type: "tool_call" }> =>
      item.type === "tool_call" && item.toolCallId === "m1",
  );

  expect(call?.images).toEqual([
    {
      name: "browser-take_screenshot-1.png",
      mimeType: "image/png",
      url: "/coddy/sessions/s1/assets/browser-take_screenshot-1-1a2b.png",
      previewUrl:
        "/coddy/sessions/s1/assets/browser-take_screenshot-1-1a2b.png/thumbnail",
    },
  ]);
  expect(items.some((item) => item.type === "user_message")).toBe(false);
});

// Two tool calls with text before, between, and after must all interleave.
test("streaming interleaves across multiple tool calls", async () => {
  const tool = (id: string) =>
    `event: tool_call\ndata: ${JSON.stringify({ toolCallId: id, title: "run", kind: "run", status: "pending" })}\n\n`;
  const sse =
    textEvent("first ") +
    tool("t1") +
    textEvent("second ") +
    tool("t2") +
    textEvent("third") +
    `data: [DONE]\n\n`;

  const items = await drive(sse);
  const shape = items.map((it) =>
    it.type === "assistant_message"
      ? `text:${it.content}`
      : it.type === "tool_call"
        ? `tool:${it.toolCallId}`
        : it.type,
  );
  expect(shape).toEqual([
    "text:first ",
    "tool:t1",
    "text:second ",
    "tool:t2",
    "text:third",
  ]);
});

// A model that calls several tools in one answer puts whitespace between the calls
// (the hermes parser behind vLLM passes "\n\n" through as content). Each run used
// to open an assistant segment of its own: an empty, zero-height row that still
// took the column's gap, so the live transcript spread its tool rows apart until a
// reload rebuilt it from the persisted messages, where the whitespace is one tail.
test("whitespace between tool calls opens no empty assistant segment", async () => {
  const tool = (id: string) =>
    `event: tool_call\ndata: ${JSON.stringify({ toolCallId: id, title: "webfetch", kind: "fetch", status: "pending" })}\n\n`;
  const sse =
    textEvent("Checking the shops.") +
    tool("t1") +
    textEvent("\n\n") +
    tool("t2") +
    textEvent("\n\n") +
    tool("t3") +
    textEvent("Found it.") +
    `data: [DONE]\n\n`;

  const items = await drive(sse);
  const shape = items.map((it) =>
    it.type === "assistant_message"
      ? `text:${it.content.trim()}`
      : it.type === "tool_call"
        ? `tool:${it.toolCallId}`
        : it.type,
  );
  expect(shape).toEqual([
    "text:Checking the shops.",
    "tool:t1",
    "tool:t2",
    "tool:t3",
    "text:Found it.",
  ]);
});

test("whitespace inside a paragraph still reaches the segment it belongs to", async () => {
  const items = await drive(
    textEvent("one") +
      textEvent("\n\n") +
      textEvent("two") +
      `data: [DONE]\n\n`,
  );
  expect(
    items
      .filter((it) => it.type === "assistant_message")
      .map((it) => (it.type === "assistant_message" ? it.content : "")),
  ).toEqual(["one\n\ntwo"]);
});

// A tab reloaded mid-turn is replayed the step still streaming in one burst. Dated on
// arrival, the reasoning restarted its clock at the reload and a tool call whose start
// and end came in the same burst read 0ms; each frame now carries its age.
test("replayed frames are dated when they happened, not when they arrived", async () => {
  const now = Date.now();
  vi.spyOn(Date, "now").mockReturnValue(now);
  const aged = (age: number, frame: string) =>
    frame.replace(/^/, `age: ${age}\n`);
  const sse =
    aged(
      30000,
      `data: ${JSON.stringify({ choices: [{ delta: { reasoning_content: "Weighing." } }] })}\n\n`,
    ) +
    aged(
      20000,
      `data: ${JSON.stringify({ choices: [{ delta: { reasoning_content: " More." } }] })}\n\n`,
    ) +
    aged(
      12000,
      `event: tool_call\ndata: ${JSON.stringify({ toolCallId: "tc1", title: "webfetch", status: "pending" })}\n\n`,
    ) +
    aged(
      9000,
      `event: tool_call_update\ndata: ${JSON.stringify({ toolCallId: "tc1", status: "in_progress", content: [{ content: { text: '{"url":"https://coddy.dev/"}' } }] })}\n\n`,
    ) +
    aged(
      4000,
      `event: tool_call_update\ndata: ${JSON.stringify({ toolCallId: "tc1", status: "completed", content: [{ content: { text: "page" } }] })}\n\n`,
    ) +
    `data: [DONE]\n\n`;

  const items = await drive(sse);
  vi.restoreAllMocks();
  const thinking = items.find((it) => it.type === "thinking");
  const call = items.find((it) => it.type === "tool_call");
  expect(thinking?.type === "thinking" && thinking.startedAtMs).toBe(
    now - 30000,
  );
  expect(thinking?.type === "thinking" && thinking.durationMs).toBe(18000);
  expect(call?.type === "tool_call" && call.durationMs).toBe(5000);
});

// Tool rows wait for an animation frame so a burst of updates costs one render.
// Reasoning is applied at once, so a reasoning block that followed queued tool rows
// used to land above them, and a tab that gets no animation frames - hidden, or a
// window the browser treats as occluded - never landed the tool rows at all.
test("a reasoning block that follows queued tool rows lands below them", async () => {
  const sse =
    `event: tool_call\ndata: ${JSON.stringify({ toolCallId: "t1", title: "webfetch", status: "pending" })}\n\n` +
    `data: ${JSON.stringify({ choices: [{ delta: { reasoning_content: "Next." } }] })}\n\n` +
    `data: [DONE]\n\n`;
  const items = await drive(sse);
  expect(items.map((it) => it.type)).toEqual(["tool_call", "thinking"]);
});

test("queued tool rows land even when no animation frame ever comes", async () => {
  vi.useFakeTimers();
  try {
    vi.stubGlobal("requestAnimationFrame", () => 1);
    const items: TranscriptItem[] = [];
    const params: ConsumeComposerSseParams = {
      reader: mockReader(
        `event: tool_call\ndata: ${JSON.stringify({ toolCallId: "t1", title: "webfetch", status: "pending" })}\n\n`,
      ),
      dec: new TextDecoder(),
      carry: { buf: "" },
      assistantId: "a-init",
      applyStreamItems: (fn) => {
        const next = fn(items.slice());
        items.length = 0;
        items.push(...next);
      },
      setTokenUsage: () => {},
      setContextUsage: () => {},
      tokenBaselineRef: { current: { input: 0, output: 0, total: 0 } },
      reasoningDurationMsByContentRef: { current: new Map() },
      newId: (p) => p,
    };
    await consumeComposerSseReader(params);
    expect(items).toHaveLength(0);
    await vi.advanceTimersByTimeAsync(300);
    expect(items.map((it) => it.type)).toEqual(["tool_call"]);
  } finally {
    vi.useRealTimers();
  }
});

// A model configured with stream: false delivers reasoning and answer in the same
// flush, so the client-side clock measures the gap between two frames, not how long
// the model thought. The row must report nothing rather than a fabricated duration.
test("thinking row from a non-streamed response carries no duration", async () => {
  const sse =
    `data: ${JSON.stringify({ choices: [{ delta: { reasoning_content: "Deliberating." } }] })}\n\n` +
    textEvent("Answer after thinking.") +
    `data: [DONE]\n\n`;

  const items = await drive(sse);
  const thinking = items.find((it) => it.type === "thinking");

  expect(thinking).toBeDefined();
  expect(thinking && "status" in thinking ? thinking.status : "").toBe(
    "completed",
  );
  expect(
    thinking && "durationMs" in thinking ? thinking.durationMs : undefined,
  ).toBeUndefined();
});

// A genuinely streamed turn still reports how long the thinking took.
test("thinking row from a streamed response keeps its measured duration", async () => {
  vi.useFakeTimers();
  try {
    const sse =
      `data: ${JSON.stringify({ choices: [{ delta: { reasoning_content: "Deliberating." } }] })}\n\n` +
      textEvent("Answer after thinking.") +
      `data: [DONE]\n\n`;

    let now = 1_000_000;
    vi.spyOn(Date, "now").mockImplementation(() => {
      const v = now;
      now += 400; // every reading advances, so the gap clears the floor
      return v;
    });

    const items = await drive(sse);
    const thinking = items.find((it) => it.type === "thinking");
    const dur =
      thinking && "durationMs" in thinking ? thinking.durationMs : undefined;

    expect(typeof dur).toBe("number");
    expect(dur as number).toBeGreaterThanOrEqual(minMeasurableThinkingMs);
  } finally {
    vi.restoreAllMocks();
    vi.useRealTimers();
  }
});

// A gate prompt is answered outside the rAF-batched tool queue, so a question or
// permission event landing in the same frame as the tool row that raised it used
// to render above that row: the card appeared, and the "asking a question" row
// followed it. Both prompt events must drain the queue before the card is added.
async function driveWithPrompts(sse: string): Promise<string[]> {
  vi.stubGlobal("requestAnimationFrame", () => 0);
  const items: TranscriptItem[] = [];
  let idc = 0;
  const applyStreamItems = (
    fn: (prev: TranscriptItem[]) => TranscriptItem[],
  ) => {
    const next = fn(items.slice());
    items.length = 0;
    items.push(...next);
  };
  const params: ConsumeComposerSseParams = {
    reader: mockReader(sse),
    dec: new TextDecoder(),
    carry: { buf: "" },
    assistantId: "a-init",
    applyStreamItems,
    setTokenUsage: () => {},
    setContextUsage: () => {},
    tokenBaselineRef: { current: { input: 0, output: 0, total: 0 } },
    reasoningDurationMsByContentRef: { current: new Map() },
    newId: (p) => `${p}-${idc++}`,
    // Mirrors App.tsx: both handlers apply their row straight away, outside the queue.
    onQuestion: (raw) =>
      applyStreamItems((prev) => [
        ...prev,
        {
          id: `qp_${String(raw.requestId)}`,
          type: "question_prompt",
          payload: {
            sessionId: "s1",
            requestId: String(raw.requestId),
            toolCallId: String(raw.toolCallId || ""),
            questions: [{ question: "Which one?", options: [{ label: "A" }] }],
          },
        },
      ]),
    onPermission: (raw) =>
      applyStreamItems((prev) => [
        ...prev,
        {
          id: `pp_${String(raw.toolCallId)}`,
          type: "permission_prompt",
          payload: {
            sessionId: "s1",
            toolCall: {
              toolCallId: String(raw.toolCallId),
              title: "run_command",
            },
            options: [],
          },
        } as TranscriptItem,
      ]),
  };
  const res = await consumeComposerSseReader(params);
  res.flushToolQueue();
  return items.map((it) =>
    it.type === "tool_call" ? `tool:${it.toolCallId}` : it.type,
  );
}

test("a question card renders below the tool row that raised it", async () => {
  const sse =
    `event: tool_call\ndata: ${JSON.stringify({ toolCallId: "tc-q", title: "question", kind: "other", status: "pending" })}\n\n` +
    `event: question\ndata: ${JSON.stringify({ sessionId: "s1", requestId: "q_1", toolCallId: "tc-q", questions: [] })}\n\n` +
    `data: [DONE]\n\n`;

  expect(await driveWithPrompts(sse)).toEqual(["tool:tc-q", "question_prompt"]);
});

test("a permission card renders below the tool row that raised it", async () => {
  const sse =
    `event: tool_call\ndata: ${JSON.stringify({ toolCallId: "tc-p", title: "run_command", kind: "execute", status: "pending" })}\n\n` +
    `event: permission\ndata: ${JSON.stringify({ sessionId: "s1", toolCallId: "tc-p" })}\n\n` +
    `data: [DONE]\n\n`;

  expect(await driveWithPrompts(sse)).toEqual([
    "tool:tc-p",
    "permission_prompt",
  ]);
});

test("turn_progress reaches the caller on this machine's clock, replayed frames aged", async () => {
  vi.stubGlobal("requestAnimationFrame", () => 0);
  vi.useFakeTimers();
  vi.setSystemTime(new Date("2026-09-18T10:00:45Z"));
  const now = Date.now();
  const seen: Array<{
    startedAtMs: number;
    outputTokens: number;
    estimated: boolean;
  }> = [];
  const frame = (payload: object, age?: number) =>
    `event: turn_progress\n${age === undefined ? "" : `age: ${age}\n`}data: ${JSON.stringify(payload)}\n\n`;
  const params: ConsumeComposerSseParams = {
    reader: mockReader(
      frame(
        {
          sessionUpdate: "turn_progress",
          startedAt: "2026-09-18T12:00:00Z",
          elapsedMs: 40_000,
          outputTokens: 0,
          estimated: false,
        },
        5_000,
      ) +
        frame({
          sessionUpdate: "turn_progress",
          startedAt: "2026-09-18T12:00:00Z",
          elapsedMs: 45_000,
          outputTokens: 433,
          estimated: true,
        }) +
        `data: [DONE]\n\n`,
    ),
    dec: new TextDecoder(),
    carry: { buf: "" },
    assistantId: "a-init",
    applyStreamItems: () => {},
    setTokenUsage: () => {},
    setContextUsage: () => {},
    tokenBaselineRef: { current: { input: 0, output: 0, total: 0 } },
    reasoningDurationMsByContentRef: { current: new Map() },
    newId: (p) => p,
    onTurnProgress: (p) => seen.push(p),
  };
  try {
    await consumeComposerSseReader(params);
  } finally {
    vi.useRealTimers();
  }
  // The frame also names its turn and dates itself on the server's clock, which is
  // what lets the shell order it against an activity read.
  const turn = Date.parse("2026-09-18T12:00:00Z");
  expect(seen).toEqual([
    {
      startedAtMs: now - 45_000,
      outputTokens: 0,
      estimated: false,
      serverStartedAtMs: turn,
      serverElapsedMs: 40_000,
    },
    {
      startedAtMs: now - 45_000,
      outputTokens: 433,
      estimated: true,
      serverStartedAtMs: turn,
      serverElapsedMs: 45_000,
    },
  ]);
});

test("a completed generation caption follows the answer and is not duplicated by replay", async () => {
  const final = `event: turn_progress\ndata: ${JSON.stringify({ startedAt: "2026-10-24T10:00:00Z", elapsedMs: 10000, outputTokens: 500, tokensPerSecond: 9.8, completed: true })}\n\n`;
  let items: TranscriptItem[] = [];
  await consumeComposerSseReader({
    reader: mockReader(final + final + "data: [DONE]\n\n"),
    dec: new TextDecoder(),
    carry: { buf: "" },
    assistantId: "answer",
    applyStreamItems: (update) => {
      items = update(items);
    },
    setTokenUsage: () => {},
    setContextUsage: () => {},
    tokenBaselineRef: { current: { input: 0, output: 0, total: 0 } },
    reasoningDurationMsByContentRef: { current: new Map() },
    newId: (p) => p,
  });
  expect(items).toHaveLength(1);
  expect(items[0]).toMatchObject({
    id: "generation_2026-10-24T10:00:00Z",
    type: "system_notice",
    generation: { outputTokens: 500, tokensPerSecond: 9.8 },
  });
});

test("a continued turn replaces its generation caption after the latest answer", async () => {
  const completed = (
    startedAt: string,
    outputTokens: number,
    tokensPerSecond: number,
  ) =>
    `event: turn_progress\ndata: ${JSON.stringify({ startedAt, outputTokens, tokensPerSecond, completed: true })}\n\n`;
  const first = "2026-10-24T10:00:00Z";
  const next = "2026-10-24T10:01:00Z";
  const final = completed(first, 300, 75);
  const items = await drive(
    textEvent("First answer.") +
      completed(first, 100, 50) +
      `event: user_message\ndata: ${JSON.stringify({ content: { text: "Follow up" } })}\n\n` +
      textEvent("Follow-up answer.") +
      final +
      final +
      completed(next, 200, 20) +
      "data: [DONE]\n\n",
  );
  const captions = items.filter((item) => item.type === "system_notice");
  expect(captions).toHaveLength(2);
  expect(captions[0]).toMatchObject({
    id: "generation_" + first,
    generation: { outputTokens: 300, tokensPerSecond: 75 },
  });
  expect(captions[1]).toMatchObject({
    id: "generation_" + next,
    generation: { outputTokens: 200, tokensPerSecond: 20 },
  });
  expect(items.slice(-2)).toEqual(captions);
});

test("a woken turn opens with the wake, before anything it says", async () => {
  const wake = {
    sessionUpdate: "background_wake",
    tasks: [
      {
        id: "bg_3",
        kind: "command",
        label: "make test",
        status: "failed",
        exitCode: 2,
        durationMs: 90000,
      },
    ],
  };
  const items = await drive(
    `event: message_queue\ndata: ${JSON.stringify({ sessionUpdate: "message_queue", messages: [], version: 1 })}\n\n` +
      `event: background_wake\ndata: ${JSON.stringify(wake)}\n\n` +
      textEvent("The tests failed.") +
      `data: [DONE]\n\n`,
  );
  expect(items.map((it) => it.type)).toEqual([
    "background_wake",
    "assistant_message",
  ]);
  const wakeItem = items[0] as Extract<
    TranscriptItem,
    { type: "background_wake" }
  >;
  expect(wakeItem.tasks).toEqual([
    {
      id: "bg_3",
      kind: "command",
      label: "make test",
      status: "failed",
      exitCode: 2,
      durationMs: 90000,
    },
  ]);
  expect(
    (items[1] as Extract<TranscriptItem, { type: "assistant_message" }>)
      .content,
  ).toBe("The tests failed.");
});

test("a wake frame naming no task adds nothing", async () => {
  const items = await drive(
    `event: background_wake\ndata: ${JSON.stringify({ sessionUpdate: "background_wake", tasks: [{ status: "failed" }] })}\n\n` +
      `data: [DONE]\n\n`,
  );
  expect(items).toEqual([]);
});

// Regression for the streamed-argument progress ping: a tool_call_update with
// status "pending" carries _meta.coddy.toolInputProgress, not a state change,
// so it must not reset the row's startedAtMs on every throttled frame.
test("a pending tool_call_update keeps the row's start time", async () => {
  const now = Date.now();
  vi.spyOn(Date, "now").mockReturnValue(now);
  const aged = (age: number, frame: string) =>
    frame.replace(/^/, `age: ${age}\n`);
  const sse =
    aged(
      12000,
      `event: tool_call\ndata: ${JSON.stringify({ toolCallId: "w1", title: "write", kind: "edit", status: "pending" })}\n\n`,
    ) +
    aged(
      5000,
      `event: tool_call_update\ndata: ${JSON.stringify({ toolCallId: "w1", status: "pending", _meta: { coddy: { toolInputProgress: { path: "a.html", bytes: 42, lines: 3, argumentBytes: 80, preview: "<html>" } } } })}\n\n`,
    ) +
    `data: [DONE]\n\n`;

  const items = await drive(sse);
  vi.restoreAllMocks();

  const call = items.find((it) => it.type === "tool_call");
  expect(call?.type === "tool_call" && call.status).toBe("pending");
  expect(call?.type === "tool_call" && call.startedAtMs).toBe(now - 12000);
});

// Issue #258: token_usage follows each model call and says what its reasoning
// cost; the count lands on the reasoning row that call wrote, and on no other.
function reasoningEvent(text: string): string {
  return `data: ${JSON.stringify({ choices: [{ delta: { reasoning_content: text } }] })}\n\n`;
}

function tokenUsageEvent(output: number, reasoning?: number): string {
  return `event: token_usage\ndata: ${JSON.stringify({
    sessionUpdate: "token_usage",
    inputTokens: 100,
    outputTokens: output,
    totalTokens: 100 + output,
    ...(reasoning !== undefined ? { reasoningTokens: reasoning } : {}),
  })}\n\n`;
}

test("token_usage puts the reasoning tokens of a call on the row that call wrote", async () => {
  const sse =
    reasoningEvent("First look.") +
    textEvent("Reading it.") +
    `event: tool_call\ndata: ${JSON.stringify({ toolCallId: "t1", title: "read", status: "pending" })}\n\n` +
    tokenUsageEvent(30, 25) +
    reasoningEvent("Second look.") +
    textEvent("Done.") +
    tokenUsageEvent(12, 7) +
    `data: [DONE]\n\n`;
  const items = await drive(sse);
  const rows = items.filter(
    (it): it is Extract<TranscriptItem, { type: "thinking" }> =>
      it.type === "thinking",
  );
  expect(rows.map((r) => [r.content, r.reasoningTokens])).toEqual([
    ["First look.", 25],
    ["Second look.", 7],
  ]);
});

test("a call without reasoning text or a count touches no earlier row", async () => {
  const sse =
    reasoningEvent("First look.") +
    textEvent("Reading it.") +
    tokenUsageEvent(30) +
    textEvent(" More.") +
    tokenUsageEvent(12, 9) +
    `data: [DONE]\n\n`;
  const items = await drive(sse);
  const rows = items.filter(
    (it): it is Extract<TranscriptItem, { type: "thinking" }> =>
      it.type === "thinking",
  );
  expect(rows).toHaveLength(1);
  expect(rows[0]!.reasoningTokens).toBeUndefined();
});

test("reasoning that resumes mid-word keeps one answer and one token count", async () => {
  const items = await drive(
    reasoningEvent("First.") +
      textEvent("созда") +
      reasoningEvent(" More.") +
      textEvent("ю") +
      tokenUsageEvent(2400, 2300),
  );
  expect(items).toMatchObject([
    {
      type: "thinking",
      content: "First. More.",
      status: "completed",
      reasoningTokens: 2300,
    },
    { type: "assistant_message", content: "создаю" },
  ]);
});

test("a resumed reader continues reasoning below the tool without a third bubble", async () => {
  const items = await drive(
    reasoningEvent("Plan.") +
      textEvent("Before") +
      `event: tool_call\ndata: {"toolCallId":"t1"}\n\n` +
      reasoningEvent("Check") +
      textEvent("Af"),
    reasoningEvent(" again.") + textEvent("ter") + tokenUsageEvent(20, 10),
  );
  expect(items).toMatchObject([
    { type: "thinking", content: "Plan." },
    { type: "assistant_message", content: "Before" },
    { type: "tool_call" },
    { type: "thinking", content: "Check again.", reasoningTokens: 10 },
    { type: "assistant_message", content: "After" },
  ]);
});

test("token usage separates reasoning even when the first call only thought", async () => {
  expect(
    await drive(
      reasoningEvent("A") +
        tokenUsageEvent(1, 1) +
        reasoningEvent("B") +
        textEvent("Answer") +
        tokenUsageEvent(2, 2),
    ),
  ).toMatchObject([
    { type: "thinking", content: "A", reasoningTokens: 1 },
    { type: "thinking", content: "B", reasoningTokens: 2 },
    { type: "assistant_message", content: "Answer" },
  ]);
});

test("late fragments keep the first timing and cache only the complete reasoning", async () => {
  vi.spyOn(Date, "now").mockReturnValue(50000);
  const durations = new Map<string, number>();
  try {
    const items = await drive(
      `age: 32000\n` + reasoningEvent("A") + `age: 31000\n` + textEvent("x"),
      `age: 1000\n` +
        reasoningEvent("B") +
        textEvent("y") +
        tokenUsageEvent(4, 2),
      durations,
    );
    expect([...durations]).toEqual([["AB", 1000]]);
    expect(items[0]).toMatchObject({
      startedAtMs: 18000,
      durationMs: 1000,
      content: "AB",
    });
  } finally {
    vi.restoreAllMocks();
  }
});

test.each(["", "\n", "Be"])(
  "late reasoning stays with the next call after %j",
  async (prefix) => {
    const items = await drive(
      textEvent("First") + tokenUsageEvent(1),
      textEvent(prefix) +
        reasoningEvent("Next") +
        textEvent("fore") +
        tokenUsageEvent(5, 2),
    );
    expect(items).toMatchObject([
      { type: "assistant_message", content: "First" },
      { type: "thinking", content: "Next", reasoningTokens: 2 },
      { type: "assistant_message", content: prefix + "fore" },
    ]);
  },
);

test("plain text across calls stays in one bubble", async () => {
  expect(
    await drive(
      textEvent("First") +
        tokenUsageEvent(1) +
        textEvent("\n") +
        textEvent("Next"),
    ),
  ).toMatchObject([{ type: "assistant_message", content: "First\nNext" }]);
});

test("usage in the final unterminated frame reaches the reasoning row", async () => {
  const items = await drive(
    reasoningEvent("A") + textEvent("x") + tokenUsageEvent(3, 2).trimEnd(),
  );
  expect(items[0]).toMatchObject({ reasoningTokens: 2 });
});

test.each([
  tokenUsageEvent(1),
  `event: tool_call\ndata: {"toolCallId":"t1"}\n\n`,
])(
  "whitespace from a finished segment cannot indent the next answer (%#)",
  async (boundary) => {
    const items = await drive(
      textEvent("First") +
        tokenUsageEvent(1) +
        textEvent("    ") +
        boundary +
        reasoningEvent("Next") +
        textEvent("Answer"),
    );
    expect(items.at(-1)).toMatchObject({ content: "Answer" });
  },
);

test.each([
  [
    `event: assistant_images\ndata: {"messageId":"msg_2","images":[{"name":"new.png","mime_type":"image/png","url":"/coddy/sessions/s/assets/new.png"}]}\n\n`,
    "Before",
  ],
  [
    `event: message_patch\ndata: {"messageId":"msg_2","revision":1,"patches":[{"op":"append","text":"!"}]}\n\n`,
    "Be!fore",
  ],
])(
  "a continuation keeps its own message metadata when reasoning arrives late (%#)",
  async (frame, content) => {
    const items = await drive(
      textEvent("First") +
        tokenUsageEvent(1) +
        textEvent("Be") +
        frame +
        reasoningEvent("Next") +
        textEvent("fore"),
    );
    expect(items).toMatchObject([
      { type: "assistant_message", content: "First" },
      { type: "thinking", content: "Next" },
      { type: "assistant_message", messageId: "msg_2", content },
    ]);
    expect(items[0]).not.toHaveProperty("messageId");
    if (frame.includes("assistant_images"))
      expect(items[2]).toMatchObject({ files: [{ name: "new.png" }] });
  },
);

test("a tool between answer parts preserves both segment ids", async () => {
  vi.stubGlobal("requestAnimationFrame", () => 0);
  const items: TranscriptItem[] = [];
  let idc = 0;
  const res = await consumeComposerSseReader({
    reader: mockReader(
      reasoningEvent("The user wants a helper.") +
        textEvent("I'll create the file.") +
        `event: tool_call\ndata: {"toolCallId":"t1","title":"write"}\n\n` +
        reasoningEvent("Verify the file.") +
        textEvent("Created src/hello.ts.") +
        "data: [DONE]\n\n",
    ),
    dec: new TextDecoder(),
    carry: { buf: "" },
    assistantId: "a-init",
    applyStreamItems: (fn) => {
      const next = fn(items.slice());
      items.length = 0;
      items.push(...next);
    },
    setTokenUsage: () => {},
    setContextUsage: () => {},
    tokenBaselineRef: { current: { input: 0, output: 0, total: 0 } },
    reasoningDurationMsByContentRef: { current: new Map() },
    newId: (p) => `${p}-${idc++}`,
  });
  const answers = items.filter((it) => it.type === "assistant_message");
  expect(answers.map((a) => a.content)).toEqual([
    "I'll create the file.",
    "Created src/hello.ts.",
  ]);
  expect(res.assistantIds).toEqual(answers.map((a) => a.id));
  expect(res.lastAssistantId).toBe(answers[1]!.id);
});

test("a tool call of an acp agent keeps its mark", async () => {
  const sse =
    `event: tool_call\ndata: ${JSON.stringify({ sessionUpdate: "tool_call", toolCallId: "acp_t1", title: "read notes.txt", kind: "read", status: "pending", _meta: { coddy: { agentTool: true } } })}\n\n` +
    `event: tool_call_update\ndata: ${JSON.stringify({ sessionUpdate: "tool_call_update", toolCallId: "acp_t1", status: "completed", content: [{ type: "content", content: { type: "text", text: "banana split" } }] })}\n\n` +
    `event: tool_call\ndata: ${JSON.stringify({ sessionUpdate: "tool_call", toolCallId: "call_1", title: "read", kind: "read", status: "pending" })}\n\n` +
    "data: [DONE]\n\n";
  const items = await drive(sse);
  const agent = items.find(
    (it) => it.type === "tool_call" && it.toolCallId === "acp_t1",
  );
  const own = items.find(
    (it) => it.type === "tool_call" && it.toolCallId === "call_1",
  );
  expect(agent).toMatchObject({
    title: "read notes.txt",
    status: "completed",
    resultText: "banana split",
    agentTool: true,
  });
  expect(own).not.toHaveProperty("agentTool");
});

test("unknown session usage stays hidden when the current call is known", async () => {
  const updates: unknown[] = [];
  await consumeComposerSseReader({
    reader: mockReader(
      `event: token_usage\ndata: ${JSON.stringify({ inputTokens: 3, outputTokens: 2, totalTokens: 5, usageKnown: true, sessionUsageKnown: false })}\n\ndata: [DONE]\n\n`,
    ),
    dec: new TextDecoder(),
    carry: { buf: "" },
    assistantId: "a",
    applyStreamItems: () => {},
    setTokenUsage: (u) => updates.push(u),
    setContextUsage: () => {},
    tokenBaselineRef: { current: { input: 0, output: 0, total: 0 } },
    reasoningDurationMsByContentRef: { current: new Map() },
    newId: (p) => p,
  });
  expect(updates).toEqual([null]);
});

test("assistant image frames keep order and deduplicate repeated deliveries", async () => {
  const image = {
    name: "new.png",
    mime_type: "image/png",
    asset: "new.png",
    url: "/coddy/sessions/s/assets/new.png",
  };
  const frame = `event: assistant_images\ndata: ${JSON.stringify({ sessionUpdate: "assistant_images", messageId: "msg_1", images: [image] })}\n\n`;
  const items = await drive(
    textEvent("Before") +
      frame +
      frame +
      `event: tool_call\ndata: ${JSON.stringify({ toolCallId: "t1", title: "read" })}\n\n` +
      textEvent("After") +
      "data: [DONE]\n\n",
  );
  expect(items.map((item) => item.type)).toEqual([
    "assistant_message",
    "tool_call",
    "assistant_message",
  ]);
  expect(items[0]).toMatchObject({
    content: "Before",
    messageId: "msg_1",
    files: [{ name: "new.png" }],
  });
});

test("an image-only frame creates a visible assistant row", async () => {
  const items = await drive(
    `event: assistant_images\ndata: ${JSON.stringify({ sessionUpdate: "assistant_images", messageId: "msg_2", images: [{ name: "new.png", mime_type: "image/png", url: "/coddy/sessions/s/assets/new.png" }] })}\n\n`,
  );
  expect(items).toEqual([
    expect.objectContaining({
      type: "assistant_message",
      content: "",
      messageId: "msg_2",
      files: [expect.objectContaining({ name: "new.png" })],
    }),
  ]);
});

test("rejoin replay updates the persisted image row without duplicating it", async () => {
  const items: TranscriptItem[] = [
    {
      id: "persisted",
      type: "assistant_message",
      content: "",
      messageId: "msg_2",
      files: [
        {
          name: "new.png",
          mimeType: "image/png",
          url: "/coddy/sessions/s/assets/new.png",
        },
      ],
    },
  ];
  const image = {
    name: "new.png",
    mime_type: "image/png",
    url: "/coddy/sessions/s/assets/new.png",
  };
  const event = `event: assistant_images\ndata: ${JSON.stringify({ sessionUpdate: "assistant_images", messageId: "msg_2", images: [image] })}`;
  const result = await consumeComposerSseReader({
    reader: mockReader(event),
    dec: new TextDecoder(),
    carry: { buf: "" },
    assistantId: "rejoin",
    applyStreamItems: (fn) => {
      const next = fn(items.slice());
      items.splice(0, items.length, ...next);
    },
    setTokenUsage: () => {},
    setContextUsage: () => {},
    tokenBaselineRef: { current: { input: 0, output: 0, total: 0 } },
    reasoningDurationMsByContentRef: { current: new Map() },
    newId: (p) => p,
  });
  result.flushToolQueue();
  expect(items).toHaveLength(1);
  expect(items[0]).toMatchObject({
    id: "persisted",
    messageId: "msg_2",
    files: [{ name: "new.png" }],
  });
});

test("late reasoning moves above the answer without splitting its text", async () => {
  const items = await drive(
    textEvent("The answer starts ") +
      reasoningEvent("a late thought") +
      textEvent("and finishes on the same line.") +
      `data: [DONE]\n\n`,
  );

  expect(items.map((it) => it.type)).toEqual(["thinking", "assistant_message"]);
  expect(items[1]).toMatchObject({
    content: "The answer starts and finishes on the same line.",
  });
});

test("reasoning after a tool call keeps the next text in a new segment", async () => {
  const items = await drive(
    textEvent("The answer starts ") +
      `event: tool_call\ndata: ${JSON.stringify({ toolCallId: "tc-late", title: "read", status: "pending" })}\n\n` +
      reasoningEvent("a late thought") +
      textEvent("and finishes below the action.") +
      `data: [DONE]\n\n`,
  );

  expect(items.map((it) => it.type)).toEqual([
    "assistant_message",
    "tool_call",
    "thinking",
    "assistant_message",
  ]);
  expect(items[3]).toMatchObject({
    content: "and finishes below the action.",
  });
});

test("a pending tool update from the tail buffer keeps the row's start time", async () => {
  const now = Date.now();
  vi.spyOn(Date, "now").mockReturnValue(now);
  const sse =
    `age: 12000\nevent: tool_call\ndata: ${JSON.stringify({ toolCallId: "tail-pending", title: "edit", status: "pending" })}\n\n` +
    `age: 5000\nevent: tool_call_update\ndata: ${JSON.stringify({ toolCallId: "tail-pending", status: "pending" })}`;

  const items = await drive(sse);
  vi.restoreAllMocks();

  const call = items.find((it) => it.type === "tool_call");
  expect(call?.type === "tool_call" && call.startedAtMs).toBe(now - 12000);
  expect(call?.type === "tool_call" && call.status).toBe("pending");
});

test("pending input snapshots update the preview without replacing full arguments", async () => {
  const frame = (event: string, value: unknown) =>
    `event: ${event}\ndata: ${JSON.stringify(value)}\n\n`;
  const items = await drive(
    frame("tool_call", {
      toolCallId: "c",
      title: "run_command",
      status: "pending",
    }) +
      frame("tool_call_update", {
        toolCallId: "c",
        status: "pending",
        _meta: { coddy: { toolInputProgress: { input_preview: "git" } } },
      }) +
      frame("tool_call_update", {
        toolCallId: "c",
        status: "pending",
        _meta: {
          coddy: { toolInputProgress: { input_preview: "git status" } },
        },
      }) +
      `data: [DONE]\n\n`,
  );
  const call = items.find((it) => it.type === "tool_call");
  expect(call?.type === "tool_call" && call.inputPreview).toBe("git status");
  expect(call?.type === "tool_call" && call.argsText).toBeUndefined();
});
