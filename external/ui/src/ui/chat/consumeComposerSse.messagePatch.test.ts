import { expect, test } from "vitest";
import { consumeComposerSseReader } from "./consumeComposerSse";
import type { TranscriptItem } from "./types";

test("message_patch updates the assistant row and ignores old revisions", async () => {
  const chunks = [
    'event: message_patch\ndata: {"messageId":"msg_1","revision":1,"patches":[{"op":"append","text":"hello"}]}\n\n',
    'event: message_patch\ndata: {"messageId":"msg_1","revision":2,"patches":[{"op":"append","text":"!"}]}\n\n',
    'event: message_patch\ndata: {"messageId":"msg_1","revision":1,"patches":[{"op":"clear"}]}\n\n',
  ];
  let items: TranscriptItem[] = [];
  await consumeComposerSseReader({
    reader: new ReadableStream<Uint8Array>({
      start(controller) {
        for (const chunk of chunks)
          controller.enqueue(new TextEncoder().encode(chunk));
        controller.close();
      },
    }).getReader(),
    dec: new TextDecoder(),
    carry: { buf: "" },
    assistantId: "answer",
    applyStreamItems: (fn) => {
      items = fn(items);
    },
    setTokenUsage() {},
    setContextUsage() {},
    tokenBaselineRef: { current: { input: 0, output: 0, total: 0 } },
    reasoningDurationMsByContentRef: { current: new Map() },
    newId: (prefix) => prefix,
  });
  expect(items).toEqual([
    expect.objectContaining({
      type: "assistant_message",
      messageId: "msg_1",
      content: "hello!",
    }),
  ]);
});

test("message_patch opens a new segment after a tool and rejects invalid ranges", async () => {
  const chunks = [
    'event: message_patch\ndata: {"messageId":"msg_1","revision":1,"patches":[{"op":"append","text":"first"}]}\n\n',
    'event: tool_call\ndata: {"toolCallId":"tool_1","title":"read","status":"pending"}\n\n',
    'event: message_patch\ndata: {"messageId":"msg_2","revision":1,"patches":[{"op":"append","text":"second"}]}\n\n',
    'event: message_patch\ndata: {"messageId":"msg_2","revision":2,"patches":[{"op":"replace","start":99,"end":100,"text":"bad"}]}\n\n',
  ];
  let items: TranscriptItem[] = [];
  let id = 0;
  await consumeComposerSseReader({
    reader: new ReadableStream<Uint8Array>({
      start(controller) {
        for (const chunk of chunks)
          controller.enqueue(new TextEncoder().encode(chunk));
        controller.close();
      },
    }).getReader(),
    dec: new TextDecoder(),
    carry: { buf: "" },
    assistantId: "answer",
    applyStreamItems: (fn) => {
      items = fn(items);
    },
    setTokenUsage() {},
    setContextUsage() {},
    tokenBaselineRef: { current: { input: 0, output: 0, total: 0 } },
    reasoningDurationMsByContentRef: { current: new Map() },
    newId: (prefix) => `${prefix}-${++id}`,
  });
  expect(items.map((item) => item.type)).toEqual([
    "assistant_message",
    "tool_call",
    "assistant_message",
  ]);
  expect(
    items
      .filter((item) => item.type === "assistant_message")
      .map((item) => item.content),
  ).toEqual(["first", "second"]);
});

test("message_patch retries a failed revision and does not reuse another message row", async () => {
  const chunks = [
    'event: message_patch\ndata: {"messageId":"msg_1","revision":1,"patches":[{"op":"append","text":"first"}]}\n\n',
    'event: message_patch\ndata: {"messageId":"msg_1","revision":2,"patches":[{"op":"replace","start":99,"end":100,"text":"bad"}]}\n\n',
    'event: message_patch\ndata: {"messageId":"msg_1","revision":2,"patches":[{"op":"append","text":"!"}]}\n\n',
    'event: message_patch\ndata: {"messageId":"msg_2","revision":1,"patches":[{"op":"append","text":"second"}]}\n\n',
  ];
  let items: TranscriptItem[] = [];
  let id = 0;
  await consumeComposerSseReader({
    reader: new ReadableStream<Uint8Array>({
      start(controller) {
        for (const chunk of chunks)
          controller.enqueue(new TextEncoder().encode(chunk));
        controller.close();
      },
    }).getReader(),
    dec: new TextDecoder(),
    carry: { buf: "" },
    assistantId: "answer",
    applyStreamItems: (fn) => {
      items = fn(items);
    },
    setTokenUsage() {},
    setContextUsage() {},
    tokenBaselineRef: { current: { input: 0, output: 0, total: 0 } },
    reasoningDurationMsByContentRef: { current: new Map() },
    newId: (prefix) => `${prefix}-${++id}`,
  });
  expect(
    items
      .filter((item) => item.type === "assistant_message")
      .map((item) => [item.messageId, item.content]),
  ).toEqual([
    ["msg_1", "first!"],
    ["msg_2", "second"],
  ]);
});
