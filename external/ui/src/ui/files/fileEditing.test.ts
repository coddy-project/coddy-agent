import { renderHook } from "@testing-library/react";
import { afterEach, beforeEach, expect, test, vi } from "vitest";

import {
  beginFileEditing,
  clearFileEditingSessions,
  endFileEditing,
  reloadFileEditing,
  saveFileNow,
  updateFileDraft,
  useFileEditing,
  fileEditingKey,
  mutateWithFileEditing,
} from "./fileEditing";

/**
 * The editing store's concurrency contract, driven against a scripted
 * workspace/text endpoint: strictly serialized saves, the pending-dirty
 * pipeline, the strong edit ETag chain, conflicts and the terminal encode
 * error. The debounce is real (800 ms) only in the browser; these tests
 * trigger saves by hand or with fake timers.
 */

interface WriteBody {
  path_rel: string;
  content: string;
  edit_etag: string;
  newline: string;
  bom: boolean;
  final_newline: boolean;
}

let content: string;
let writes: WriteBody[];
let keepaliveWrites: WriteBody[];
let writeStatus: number;
/** Writes held until released, for the in-flight pipeline. */
let holdWrites: boolean;
let held: (() => void)[];
/** When true a whole read answers the current content and nothing moves. */
let readCount: number;
let failRead: boolean;

function etagOf(text: string): string {
  return `"notes.txt:${text.length}"`;
}

function whole(text: string) {
  return {
    content: text,
    charset: "utf-8",
    newline: "lf",
    bom: false,
    final_newline: text.endsWith("\n"),
    line_count: text.split("\n").length,
    size_bytes: text.length,
    mod_time: "2026-10-05T12:00:00Z",
    etag: etagOf(text),
    edit_etag: etagOf(text),
  };
}

beforeEach(() => {
  content = "first\nsecond";
  writes = [];
  keepaliveWrites = [];
  writeStatus = 0;
  holdWrites = false;
  held = [];
  readCount = 0;
  failRead = false;
  vi.stubGlobal(
    "fetch",
    vi.fn(async (input: unknown, init?: RequestInit) => {
      const url = String(input);
      if (!url.includes("/workspace/text")) {
        return new Response("{}", { status: 404 });
      }
      if (init?.method === "PUT") {
        const body = JSON.parse(String(init.body)) as WriteBody;
        writes.push(body);
        if (init.keepalive) keepaliveWrites.push(body);
        if (holdWrites) {
          await new Promise<void>((go) => held.push(go));
        }
        if (writeStatus === 500) return new Response("error", { status: 500 });
        if (writeStatus === 409) {
          return new Response(
            JSON.stringify({ error: { message: "conflict" } }),
            { status: 409 },
          );
        }
        if (writeStatus === 422) {
          return new Response(
            JSON.stringify({ error: { message: "unrepresentable" } }),
            { status: 422 },
          );
        }
        const same = content === body.content;
        if (!same) content = body.content;
        return new Response(
          JSON.stringify({
            object: "coddy.workspace_text",
            path_rel: body.path_rel,
            edit_etag: etagOf(body.content),
            etag: etagOf(body.content),
            mod_time: "2026-10-05T12:00:00Z",
            size_bytes: body.content.length,
            charset: "utf-8",
            newline: body.newline,
            bom: body.bom,
            final_newline: body.content.endsWith("\n"),
            unchanged: same,
          }),
        );
      }
      readCount += 1;
      if (failRead) return new Response("error", { status: 500 });
      return new Response(JSON.stringify(whole(content)));
    }),
  );
});

afterEach(() => {
  clearFileEditingSessions();
  vi.unstubAllGlobals();
  vi.useRealTimers();
});

async function flush(rounds = 12) {
  for (let i = 0; i < rounds; i++) {
    await Promise.resolve();
  }
}

async function startEditing(): Promise<void> {
  beginFileEditing("s1", "notes.txt");
  await flush();
}

test("a save goes out against the whole read's edit etag", async () => {
  await startEditing();
  updateFileDraft("s1", "notes.txt", "first\nsecond\nthird");
  saveFileNow("s1", "notes.txt");
  await flush();
  expect(writes).toHaveLength(1);
  expect(writes[0]!.edit_etag).toBe(etagOf("first\nsecond"));
  expect(content).toBe("first\nsecond\nthird");
});

test("the autosave debounce writes once for a burst of typing", async () => {
  vi.useFakeTimers();
  await startEditing();
  updateFileDraft("s1", "notes.txt", "first\nsecond\na");
  updateFileDraft("s1", "notes.txt", "first\nsecond\nab");
  updateFileDraft("s1", "notes.txt", "first\nsecond\nabc");
  await vi.advanceTimersByTimeAsync(900);
  expect(writes).toHaveLength(1);
  expect(writes[0]!.content).toBe("first\nsecond\nabc");
});

test("an unchanged draft is never written", async () => {
  await startEditing();
  updateFileDraft("s1", "notes.txt", "first\nsecond");
  saveFileNow("s1", "notes.txt");
  await flush();
  expect(writes).toEqual([]);
});

test("saves are strictly serialized: an edit in flight pipelines exactly one follow-up", async () => {
  await startEditing();
  holdWrites = true;
  updateFileDraft("s1", "notes.txt", "one");
  saveFileNow("s1", "notes.txt");
  await flush(4);
  expect(writes).toHaveLength(1);
  // Two edits while the first write is held: both end in the second write.
  updateFileDraft("s1", "notes.txt", "two");
  saveFileNow("s1", "notes.txt");
  updateFileDraft("s1", "notes.txt", "three");
  saveFileNow("s1", "notes.txt");
  await flush(4);
  expect(writes).toHaveLength(1);
  holdWrites = false;
  for (const go of held.splice(0)) go();
  // The follow-up is armed on a zero-delay timer once the first write
  // settles: real timers, a few milliseconds of wall clock.
  await new Promise((go) => setTimeout(go, 20));
  await flush();
  // The follow-up carries the newest draft, against the edit etag the first
  // write adopted: the chain never skips a link.
  expect(writes).toHaveLength(2);
  expect(writes[1]!.content).toBe("three");
  expect(writes[1]!.edit_etag).toBe(etagOf("one"));
  expect(writes.length).toBe(2);
});

test("a 409 never discards the draft and the reload re-reads the file", async () => {
  await startEditing();
  updateFileDraft("s1", "notes.txt", "local draft");
  writeStatus = 409;
  saveFileNow("s1", "notes.txt");
  await flush();
  expect(writes).toHaveLength(1);
  // The conflict stops the autosave: further saves are not even attempted.
  writeStatus = 0;
  updateFileDraft("s1", "notes.txt", "local draft!");
  saveFileNow("s1", "notes.txt");
  await flush();
  expect(writes).toHaveLength(1);
  // Reload reads the file whole again; the draft is discarded explicitly.
  content = "on\ndisk";
  reloadFileEditing("s1", "notes.txt");
  await flush();
  expect(readCount).toBe(2);
  updateFileDraft("s1", "notes.txt", "on\ndisk\nnew");
  saveFileNow("s1", "notes.txt");
  await flush();
  expect(writes).toHaveLength(2);
  expect(writes[1]!.edit_etag).toBe(etagOf("on\ndisk"));
});

test("a terminal encode error stops retries of the same text but not of changed text", async () => {
  await startEditing();
  writeStatus = 422;
  updateFileDraft("s1", "notes.txt", "bad ⟂ text");
  saveFileNow("s1", "notes.txt");
  await flush();
  expect(writes).toHaveLength(1);
  // The exact text the 422 answered is never written again.
  saveFileNow("s1", "notes.txt");
  await flush();
  expect(writes).toHaveLength(1);
  // Changed text retries, and a success clears the terminal state.
  writeStatus = 0;
  updateFileDraft("s1", "notes.txt", "good text");
  saveFileNow("s1", "notes.txt");
  await flush();
  expect(writes).toHaveLength(2);
  expect(content).toBe("good text");
});

test("an unchanged answer still adopts the chain and clears the dirty state", async () => {
  await startEditing();
  // The first save's response was lost in the story the idempotent retry
  // tells: the file on disk already holds the content, the server answers
  // unchanged - and the session must not loop.
  content = "first\nsecond\nalready";
  updateFileDraft("s1", "notes.txt", "first\nsecond\nalready");
  saveFileNow("s1", "notes.txt");
  await flush();
  expect(writes).toHaveLength(1);
  updateFileDraft("s1", "notes.txt", "first\nsecond\nalready");
  saveFileNow("s1", "notes.txt");
  await flush();
  expect(writes).toHaveLength(1);
});

test("ending the session drops it; re-entering starts a new baseline read", async () => {
  await startEditing();
  expect(readCount).toBe(1);
  endFileEditing("s1", "notes.txt");
  await flush();
  beginFileEditing("s1", "notes.txt");
  await flush();
  expect(readCount).toBe(2);
});

test("a dirty draft is flushed once when the session ends", async () => {
  await startEditing();
  updateFileDraft("s1", "notes.txt", "first\nsecond\nunsaved");
  endFileEditing("s1", "notes.txt");
  await flush();
  expect(writes).toHaveLength(1);
  expect(writes[0]!.content).toBe("first\nsecond\nunsaved");
});

test("sessions of two files never share a save", async () => {
  beginFileEditing("s1", "notes.txt");
  beginFileEditing("s1", "other.txt");
  await flush();
  updateFileDraft("s1", "notes.txt", "notes draft");
  updateFileDraft("s1", "other.txt", "other draft");
  saveFileNow("s1", "notes.txt");
  saveFileNow("s1", "other.txt");
  await flush();
  expect(writes).toHaveLength(2);
  expect(writes.map((w) => w.path_rel).sort()).toEqual([
    "notes.txt",
    "other.txt",
  ]);
});

test("fileEditingKey scopes a file to its session", () => {
  expect(fileEditingKey("s1", "a.txt")).not.toBe(fileEditingKey("s2", "a.txt"));
  expect(fileEditingKey("s1", "a.txt")).not.toBe(fileEditingKey("s1", "b.txt"));
  expect(fileEditingKey("s1", "2a")).not.toBe(fileEditingKey("s12", "a"));
});

test("save adopts the changed final newline for the next precondition", async () => {
  await startEditing();
  updateFileDraft("s1", "notes.txt", "first\n");
  saveFileNow("s1", "notes.txt");
  await flush();
  updateFileDraft("s1", "notes.txt", "second\n");
  saveFileNow("s1", "notes.txt");
  await flush();
  expect(writes[1]!.final_newline).toBe(true);
});

test("reload waits for the active write and permits subsequent saves", async () => {
  await startEditing();
  holdWrites = true;
  updateFileDraft("s1", "notes.txt", "in flight");
  saveFileNow("s1", "notes.txt");
  await flush();
  reloadFileEditing("s1", "notes.txt");
  expect(readCount).toBe(1);
  holdWrites = false;
  held.splice(0).forEach((go) => go());
  await flush(30);
  expect(readCount).toBe(2);
  updateFileDraft("s1", "notes.txt", "after reload");
  saveFileNow("s1", "notes.txt");
  await flush();
  expect(writes).toHaveLength(2);
  expect(writes[1]!.edit_etag).toBe(etagOf("in flight"));
});

test("ending during a write flushes the latest draft after it succeeds", async () => {
  await startEditing();
  holdWrites = true;
  updateFileDraft("s1", "notes.txt", "first write\n");
  saveFileNow("s1", "notes.txt");
  await flush();
  updateFileDraft("s1", "notes.txt", "latest");
  const ended = endFileEditing("s1", "notes.txt");
  expect(writes).toHaveLength(1);
  holdWrites = false;
  held.splice(0).forEach((go) => go());
  await ended;
  await flush(30);
  expect(writes).toHaveLength(2);
  expect(writes[1]!.edit_etag).toBe(etagOf("first write\n"));
  expect(writes[1]!.final_newline).toBe(true);
  expect(content).toBe("latest");
});

test("reopening immediately after Done waits for the final write before its snapshot", async () => {
  await startEditing();
  holdWrites = true;
  updateFileDraft("s1", "notes.txt", "first write");
  saveFileNow("s1", "notes.txt");
  await flush();
  updateFileDraft("s1", "notes.txt", "latest");
  const ended = endFileEditing("s1", "notes.txt");
  beginFileEditing("s1", "notes.txt");
  expect(readCount).toBe(1);
  holdWrites = false;
  held.splice(0).forEach((go) => go());
  await ended;
  await flush(30);
  expect(writes).toHaveLength(2);
  expect(content).toBe("latest");
  expect(readCount).toBe(1);
});

test("Done restores the draft when the in-flight write and final flush both fail", async () => {
  await startEditing();
  holdWrites = true;
  updateFileDraft("s1", "notes.txt", "first write");
  saveFileNow("s1", "notes.txt");
  await flush();
  updateFileDraft("s1", "notes.txt", "latest draft");
  const ended = endFileEditing("s1", "notes.txt");
  writeStatus = 500;
  holdWrites = false;
  held.splice(0).forEach((go) => go());
  await ended;

  const { result, unmount } = renderHook(() =>
    useFileEditing("s1", "notes.txt"),
  );
  expect(result.current?.draft).toBe("latest draft");
  expect(result.current?.dirty).toBe(true);
  expect(result.current?.saveError).toBe("HTTP 500");
  expect(writes.map((write) => write.content)).toEqual([
    "first write",
    "latest draft",
  ]);
  unmount();
});

test("Done restores the conflict and draft when an in-flight save conflicts", async () => {
  await startEditing();
  holdWrites = true;
  updateFileDraft("s1", "notes.txt", "first write");
  saveFileNow("s1", "notes.txt");
  await flush();
  updateFileDraft("s1", "notes.txt", "latest draft");
  const ended = endFileEditing("s1", "notes.txt");
  writeStatus = 409;
  holdWrites = false;
  held.splice(0).forEach((go) => go());
  await ended;

  const { result, unmount } = renderHook(() =>
    useFileEditing("s1", "notes.txt"),
  );
  expect(result.current?.draft).toBe("latest draft");
  expect(result.current?.dirty).toBe(true);
  expect(result.current?.conflict).toBe(true);
  expect(writes).toHaveLength(1);
  unmount();
});

test("pagehide does not race a keepalive write against an in-flight save", async () => {
  await startEditing();
  holdWrites = true;
  updateFileDraft("s1", "notes.txt", "first write");
  saveFileNow("s1", "notes.txt");
  await flush();
  updateFileDraft("s1", "notes.txt", "latest draft");

  window.dispatchEvent(new Event("pagehide"));
  expect(keepaliveWrites).toEqual([]);

  holdWrites = false;
  held.splice(0).forEach((go) => go());
  await new Promise((resolve) => setTimeout(resolve, 20));
  await flush();
  expect(writes).toHaveLength(2);
  expect(writes[1]!.content).toBe("latest draft");
});

test("pagehide stays within one shared keepalive body budget", async () => {
  await startEditing();
  beginFileEditing("s1", "other.txt");
  await flush();
  const largeDraft = "x".repeat(36 * 1024);
  updateFileDraft("s1", "notes.txt", largeDraft);
  updateFileDraft("s1", "other.txt", largeDraft);

  window.dispatchEvent(new Event("pagehide"));

  expect(keepaliveWrites).toHaveLength(1);
  const bytes = new TextEncoder().encode(
    JSON.stringify(keepaliveWrites[0]),
  ).byteLength;
  expect(bytes).toBeLessThanOrEqual(60 * 1024);
});

test("a failed save does not retry until another edit", async () => {
  vi.useFakeTimers();
  await startEditing();
  writeStatus = 500;
  updateFileDraft("s1", "notes.txt", "failure");
  await vi.advanceTimersByTimeAsync(5000);
  expect(writes).toHaveLength(1);
  writeStatus = 0;
  updateFileDraft("s1", "notes.txt", "recovered");
  await vi.advanceTimersByTimeAsync(800);
  expect(writes).toHaveLength(2);
});

test("an older failed write does not drop a newer draft", async () => {
  vi.useFakeTimers();
  await startEditing();
  holdWrites = true;
  updateFileDraft("s1", "notes.txt", "older edit");
  saveFileNow("s1", "notes.txt");
  await flush();
  updateFileDraft("s1", "notes.txt", "newer edit");
  await vi.advanceTimersByTimeAsync(800);
  expect(writes).toHaveLength(1);

  writeStatus = 500;
  holdWrites = false;
  held.splice(0).forEach((go) => go());
  await flush(30);
  writeStatus = 0;
  await vi.advanceTimersByTimeAsync(5000);

  expect(writes.map((write) => write.content)).toEqual([
    "older edit",
    "newer edit",
  ]);
  expect(content).toBe("newer edit");
});

test("Done preserves an undo to the original while an older save is in flight", async () => {
  await startEditing();
  const original = content;
  holdWrites = true;
  updateFileDraft("s1", "notes.txt", "older edit");
  saveFileNow("s1", "notes.txt");
  await flush();
  updateFileDraft("s1", "notes.txt", original);
  const ended = endFileEditing("s1", "notes.txt");
  holdWrites = false;
  held.splice(0).forEach((go) => go());
  await ended;
  await flush();
  expect(content).toBe(original);
});

test("mutation waits for the closing draft and blocks writes until completion", async () => {
  await startEditing();
  holdWrites = true;
  updateFileDraft("s1", "notes.txt", "draft");
  const ended = endFileEditing("s1", "notes.txt");
  let releaseMutation!: () => void;
  let mutated = false;
  const mutation = mutateWithFileEditing("s1", "", async () => {
    mutated = true;
    await new Promise<void>((resolve) => {
      releaseMutation = resolve;
    });
    return true;
  });
  await flush();
  expect(mutated).toBe(false);
  holdWrites = false;
  held.splice(0).forEach((go) => go());
  await ended;
  await flush(30);
  expect(mutated).toBe(true);
  releaseMutation();
  expect(await mutation).toBe(true);
});

test("failed reload preserves a conflict and its editable draft", async () => {
  await startEditing();
  updateFileDraft("s1", "notes.txt", "local");
  writeStatus = 409;
  saveFileNow("s1", "notes.txt");
  await flush();
  failRead = true;
  reloadFileEditing("s1", "notes.txt");
  await flush(30);
  const { result, unmount } = renderHook(() =>
    useFileEditing("s1", "notes.txt"),
  );
  expect(result.current).toMatchObject({
    ready: true,
    conflict: true,
    draft: "local",
    saveError: "HTTP 500",
  });
  unmount();
});
