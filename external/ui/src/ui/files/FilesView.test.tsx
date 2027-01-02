import { afterEach, beforeEach, expect, test, vi, type Mock } from "vitest";
import { StrictMode, useState } from "react";
import {
  act,
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from "@testing-library/react";
import { pageWithoutClipboardApi, selectedOnce } from "../clipboardTestKit";
import { FilesView, forgetOpenFiles } from "./FilesView";
import { clearFileEditingSessions } from "./fileEditing";
import { t } from "../i18n/i18n";
import type { FileEntry } from "./api";

const drawGuard = vi.hoisted(() => ({
  hasDrawGuard: vi.fn(() => false),
  leaveDraw: vi.fn<() => Promise<boolean>>(),
}));
vi.mock("../canvas/drawGuard", async (importOriginal) => ({
  ...(await importOriginal<typeof import("../canvas/drawGuard")>()),
  ...drawGuard,
}));

/**
 * The files of a session open in a window of their own, the way the
 * documentation does: the workspace tree on the left, the files opened from it
 * as tabs on the right. The dock beside the chat keeps its background tasks
 * and its edits; it no longer carries a tab strip.
 */

function entry(path: string, kind: FileEntry["kind"] = "file"): FileEntry {
  return {
    name: path.split("/").pop() || path,
    path_rel: path,
    kind,
    size_bytes: 12,
    mod_time: "2026-10-05T12:00:00Z",
  };
}

const tree: Record<string, FileEntry[]> = {
  "": [
    entry("src", "directory"),
    entry("README.md"),
    entry("notes.txt"),
    entry("CLAUDE.md", "symlink"),
  ],
  src: [entry("src/main.go"), entry("src/lib", "directory")],
  "src/lib": [entry("src/lib/util.ts")],
  big: ["a", "b", "c", "d", "e"].map((n) => entry(`big/${n}.txt`)),
};
let mediaTokens = 0;
/** Overrides of the file type the node reports, by path. */
let types: Record<string, string> = {};
/** Status the node answers a text read of a path with, instead of the text. */
let textStatus: Record<string, number> = {};
/** Status the node answers a read of a path's bytes with, instead of them. */
let rawStatus: Record<string, number> = {};
/** Status the node answers a whole read of a path with. */
let wholeStatus: Record<string, number> = {};
/** Paths whose whole read the edit mode asked for. */
let wholeReads: string[] = [];
/** Writes the edit mode sent, in order. */
let writes: { path_rel: string; content: string; edit_etag: string }[] = [];
/** When true, a write carrying ⟂ answers 422, the terminal encode error. */
let encode422 = false;
/** Holds the tree reads of these folders until released. */
let holdTree: {
  dirs: Set<string>;
  release: () => void;
  waiting: (() => void)[];
} = {
  dirs: new Set(),
  release() {
    for (const go of this.waiting.splice(0)) go();
  },
  waiting: [],
};

let contents: Record<string, string>;
let fetcher: Mock<(input: unknown, init?: RequestInit) => Promise<Response>>;

function query(url: string, name: string): string {
  return new URL(url, "http://x").searchParams.get(name) || "";
}

beforeEach(() => {
  drawGuard.hasDrawGuard.mockReset().mockReturnValue(false);
  drawGuard.leaveDraw.mockReset().mockResolvedValue(true);
  forgetOpenFiles();
  mediaTokens = 0;
  types = {};
  textStatus = {};
  rawStatus = {};
  wholeStatus = {};
  wholeReads = [];
  writes = [];
  encode422 = false;
  holdTree.dirs = new Set();
  holdTree.waiting = [];
  tree[""] = tree[""]!.filter((e) => e.path_rel !== "new.txt");
  tree.src = [entry("src/main.go"), entry("src/lib", "directory")];
  if (!tree[""]!.some((e) => e.path_rel === "big"))
    tree[""]!.push(entry("big", "directory"));
  if (!tree[""]!.some((e) => e.path_rel === "media"))
    tree[""]!.push(entry("media", "directory"));
  tree.media = [entry("media/tone.wav")];
  Element.prototype.scrollIntoView = vi.fn();
  contents = {
    "README.md": "# Readme\n\nWelcome.",
    "notes.txt": "first note\nsecond note\nthird note",
    "src/main.go": "package main\n\nfunc main() {}",
    "src/lib/util.ts": "export const util = 1;",
  };
  fetcher = vi.fn(async (input: unknown, init?: RequestInit) => {
    const url = String(input);
    if (url.includes("/workspace/tree")) {
      const dir = query(url, "path_rel");
      if (holdTree.dirs.has(dir))
        await new Promise<void>((go) => holdTree.waiting.push(go));
      const all = tree[dir];
      if (!all) return new Response("{}", { status: 404 });
      // The big folder pages two rows at a time unless a limit says otherwise.
      const limit = Number(query(url, "limit")) || (dir === "big" ? 2 : 200);
      const cursor = query(url, "cursor");
      const start = cursor ? all.findIndex((e) => e.name === cursor) + 1 : 0;
      const rows = all.slice(start, start + limit);
      const more = start + limit < all.length;
      return new Response(
        JSON.stringify({
          entries: rows,
          has_more: more,
          next_cursor: more ? rows[rows.length - 1]!.name : "",
        }),
      );
    }
    if (url.includes("/workspace/media-token")) {
      mediaTokens += 1;
      return new Response(JSON.stringify({ token: `cap${mediaTokens}` }));
    }
    if (url.includes("/workspace/raw") && init?.method === "HEAD") {
      const path = query(url, "path_rel");
      const etag = `"${path}:${contents[path]?.length ?? 0}"`;
      const asked = (init.headers as Record<string, string> | undefined)?.[
        "If-None-Match"
      ];
      if (asked === etag) return new Response(null, { status: 304 });
      return new Response(null, {
        headers: {
          ETag: etag,
          "Content-Type": types[path]
            ? types[path]!
            : path.endsWith(".wav")
              ? "audio/wav"
              : path.endsWith(".md")
                ? "text/markdown; charset=utf-8"
                : "text/plain; charset=utf-8",
          "Content-Length": String(contents[path]?.length ?? 0),
          "Last-Modified": "Mon, 05 Oct 2026 12:00:00 GMT",
        },
      });
    }
    if (url.includes("/workspace/raw")) {
      // The bytes of a file, as the authenticated reader gets them.
      const path = query(url, "path_rel");
      if (!(path in contents)) return new Response("{}", { status: 404 });
      if (rawStatus[path])
        return new Response("{}", { status: rawStatus[path] });
      return new Response(contents[path], {
        headers: {
          "Content-Type": types[path] || "application/octet-stream",
        },
      });
    }
    if (url.includes("/workspace/text") && init?.method === "PUT") {
      const body = JSON.parse(String(init.body)) as {
        path_rel: string;
        content: string;
        edit_etag: string;
        newline: string;
        bom: boolean;
        final_newline: boolean;
      };
      const current = contents[body.path_rel];
      if (current === undefined) return new Response("{}", { status: 404 });
      writes.push({ ...body });
      const etag = `"${body.path_rel}:${current.length}"`;
      const same = current === body.content;
      if (!same && body.edit_etag !== etag) {
        return new Response(
          JSON.stringify({
            error: { message: "edit etag does not match the file on disk" },
          }),
          { status: 409 },
        );
      }
      if (encode422 && /⟂/.test(body.content)) {
        return new Response(
          JSON.stringify({
            error: {
              message: "character is not representable in windows-1251",
            },
          }),
          { status: 422 },
        );
      }
      if (!same) contents[body.path_rel] = body.content;
      return new Response(
        JSON.stringify({
          object: "coddy.workspace_text",
          path_rel: body.path_rel,
          edit_etag: `"${body.path_rel}:${body.content.length}"`,
          etag: `"${body.path_rel}:${body.content.length}"`,
          mod_time: "2026-10-05T12:00:00Z",
          size_bytes: body.content.length,
          charset: "utf-8",
          newline: body.newline,
          bom: body.bom,
          final_newline: body.final_newline,
          unchanged: same,
        }),
      );
    }
    if (url.includes("/workspace/text")) {
      const path = query(url, "path_rel");
      if (query(url, "whole")) {
        const text = contents[path];
        if (text === undefined) return new Response("{}", { status: 404 });
        if (wholeStatus[path]) {
          return new Response(
            JSON.stringify({ error: { message: "over the editing budget" } }),
            { status: wholeStatus[path] },
          );
        }
        wholeReads.push(path);
        return new Response(
          JSON.stringify({
            content: text,
            charset: "utf-8",
            newline: "lf",
            bom: false,
            final_newline: text.endsWith("\n"),
            line_count: text.split("\n").length,
            size_bytes: text.length,
            mod_time: "2026-10-05T12:00:00Z",
            etag: `"${path}:${text.length}"`,
            edit_etag: `"${path}:${text.length}"`,
          }),
        );
      }
      if (textStatus[path])
        return new Response(
          JSON.stringify({ error: { message: "file is not decodable text" } }),
          { status: textStatus[path] },
        );
      const etag = `"${path}:${contents[path]?.length ?? 0}"`;
      const asked = query(url, "etag");
      if (asked && asked !== etag)
        return new Response(
          JSON.stringify({
            error: {
              message: "file changed; reload before reading another page",
            },
          }),
          { status: 409 },
        );
      const all = (contents[path] || "").split("\n");
      const offset = Number(query(url, "offset")) || 0;
      const lines = all.slice(offset, offset + 300);
      return new Response(
        JSON.stringify({
          path_rel: path,
          lines,
          offset,
          next_offset: offset + lines.length,
          has_more: offset + lines.length < all.length,
          etag: `"${path}:${contents[path]?.length ?? 0}"`,
        }),
      );
    }
    if (url.startsWith("/coddy/mentions")) {
      const q = query(url, "q");
      if (q === "outside") {
        // What the "@" index answers for paths that leave the workspace.
        return new Response(
          JSON.stringify({
            items: [
              {
                kind: "file",
                insert: "@../outside.txt",
                label: "../outside.txt",
              },
              { kind: "file", insert: "@/etc/outside", label: "/etc/outside" },
              { kind: "file", insert: "@~/outside", label: "~/outside" },
              { kind: "directory", insert: "@../up/", label: "../up/" },
              {
                kind: "file",
                insert: "@\\Windows\\win.ini",
                label: "\\Windows\\win.ini",
              },
              {
                kind: "file",
                insert: "@\\\\server\\share\\x",
                label: "\\\\server\\share\\x",
              },
              {
                kind: "file",
                insert: "@notes/outside.md",
                label: "notes/outside.md",
              },
            ],
          }),
        );
      }
      const items = Object.keys(contents)
        .filter((p) => p.includes(q))
        .map((p) => ({ kind: "file", insert: `@${p}`, label: p }));
      return new Response(
        JSON.stringify({
          items: [
            ...items,
            // Not a file of the workspace: the window shows none of these.
            { kind: "session", insert: "@session:x", label: "session:x" },
          ],
        }),
      );
    }
    if (url.includes("/canvas/frames") && init?.method === "POST") {
      const page = JSON.parse(String(init.body)) as { path: string };
      return new Response(
        JSON.stringify({
          reason: "added",
          file: "canvas/site.canvas",
          created: true,
          frame: canvasFrame(page.path),
          revision: 1,
        }),
      );
    }
    if (url.includes("/canvas")) {
      const file = query(url, "file");
      return new Response(
        JSON.stringify({
          session_id: "s1",
          file,
          current: true,
          revision: 1,
          stamp: "f1",
          frames: [canvasFrame("site/index.html")],
          items: [],
          edges: [],
        }),
      );
    }
    return new Response("{}", { status: 404 });
  });
  vi.stubGlobal("fetch", fetcher);
});

function canvasFrame(path: string) {
  return {
    id: "aaaaaaaaaaaaaaaa",
    path,
    root: path.split("/")[0],
    width: 1280,
    height: 800,
    x: 0,
    y: 0,
    gen: 1,
    stamp: "s1",
    url: "/coddy/canvas/tok.sig/index.html",
    expires_at: new Date(Date.now() + 3600 * 1000).toISOString(),
  };
}

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
  pdfViewer(false);
  clearFileEditingSessions();
  vi.useRealTimers();
  document.cookie = "coddy_files_preview=; Path=/; Max-Age=0";
});

/** Whether the browser the test plays has a PDF viewer of its own. */
function pdfViewer(enabled: boolean) {
  Object.defineProperty(navigator, "pdfViewerEnabled", {
    value: enabled,
    configurable: true,
  });
}

/** Object URLs the window makes, each with the blob it was made of. */
function blobUrls(): Blob[] {
  const made: Blob[] = [];
  vi.stubGlobal(
    "URL",
    Object.assign(URL, {
      createObjectURL: (blob: Blob) => {
        made.push(blob);
        return `blob:test/${made.length}`;
      },
      revokeObjectURL: () => {},
    }),
  );
  return made;
}

/** Whether the bytes of a path were read through the API reader. */
function rawRead(path: string): boolean {
  return fetcher.mock.calls.some(
    ([u, init]) =>
      String(u).includes("/workspace/raw") &&
      query(String(u), "path_rel") === path &&
      (init as RequestInit | undefined)?.method !== "HEAD",
  );
}

async function previewItem() {
  fireEvent.click(screen.getByTestId("files-more"));
  return screen.getByRole("menuitemcheckbox", { name: t("files.preview") });
}

/** The text of one numbered line, once it is on screen: highlighting splits it into spans. */
async function line(no: number, text: string) {
  await waitFor(() =>
    expect(
      document.querySelector(`[data-file-line="${no}"] code`)?.textContent,
    ).toBe(text),
  );
}

function view(over: Partial<React.ComponentProps<typeof FilesView>> = {}) {
  return (
    <FilesView
      sessionId="s1"
      workspacePath="/work/demo"
      onClose={() => {}}
      {...over}
    />
  );
}

function holdDrawConfirmation() {
  let settle!: (discard: boolean) => void;
  drawGuard.hasDrawGuard.mockReturnValue(true);
  drawGuard.leaveDraw.mockReturnValue(
    new Promise((resolve) => {
      settle = resolve;
    }),
  );
  return async (discard: boolean) => {
    if (discard) drawGuard.hasDrawGuard.mockReturnValue(false);
    await act(async () => settle(discard));
  };
}

test.each(["tab", "tree", "close tab", "close window", "Escape"])(
  "leaving a dirty canvas by %s waits for one confirmation",
  async (action) => {
    const onClose = vi.fn();
    const onNavigate = vi.fn();
    const { rerender } = render(view({ initialPath: "notes.txt" }));
    const file = "design/flow.canvas";
    rerender(view({ initialPath: file, onClose, onNavigate }));
    const canvasTab = await screen.findByRole("tab", {
      name: "flow.canvas",
      selected: true,
    });
    const go = () => {
      switch (action) {
        case "tab":
          return screen.getByRole("tab", { name: "notes.txt" });
        case "tree":
          return screen.getByRole("treeitem", { name: "README.md" });
        case "close tab":
          return screen.getByRole("button", {
            name: t("files.closeTab", { name: "flow.canvas" }),
          });
        case "close window":
          return screen.getByTestId("files-close");
        default:
          return screen.getByRole("searchbox");
      }
    };
    await screen.findByRole("treeitem", { name: "README.md" });
    const target = go();
    const navigate = () =>
      action === "Escape"
        ? fireEvent.keyDown(target, { key: "Escape" })
        : fireEvent.click(target);
    const keep = holdDrawConfirmation();
    navigate();
    navigate();
    expect(drawGuard.leaveDraw).toHaveBeenCalledTimes(1);
    expect(canvasTab).toHaveAttribute("aria-selected", "true");
    expect(onClose).not.toHaveBeenCalled();
    expect(onNavigate).not.toHaveBeenCalled();
    await keep(false);
    expect(canvasTab).toHaveAttribute("aria-selected", "true");
    expect(onClose).not.toHaveBeenCalled();
    expect(onNavigate).not.toHaveBeenCalled();

    const discard = holdDrawConfirmation();
    navigate();
    await discard(true);
    if (action === "close window" || action === "Escape") {
      expect(onClose).toHaveBeenCalledTimes(1);
    } else {
      expect(onNavigate).toHaveBeenCalledTimes(1);
      expect(onNavigate).toHaveBeenCalledWith(
        action === "tree" ? "README.md" : "notes.txt",
        1,
      );
      if (action === "close tab") expect(canvasTab).not.toBeInTheDocument();
    }
  },
);

test.each(["chat", "hash"])(
  "a new file request from %s preserves the dirty canvas and address on Keep",
  async (origin) => {
    const file = "design/flow.canvas";
    const onNavigate = vi.fn();
    const { rerender } = render(view({ initialPath: file, onNavigate }));
    const request = (path: string, line: number, seq: number) =>
      rerender(
        view({
          initialPath: path,
          initialLine: line,
          ...(origin === "chat" ? { openSeq: seq } : {}),
          onNavigate,
        }),
      );
    const keep = holdDrawConfirmation();
    request("notes.txt", 3, 1);
    expect(drawGuard.leaveDraw).toHaveBeenCalledTimes(1);
    expect(screen.queryByRole("tab", { name: "notes.txt" })).toBeNull();
    await keep(false);
    expect(onNavigate).toHaveBeenCalledWith(file, 1);
    expect(
      screen.getByRole("tab", { name: "flow.canvas", selected: true }),
    ).toBeTruthy();
    request(file, 1, 1);
    expect(drawGuard.leaveDraw).toHaveBeenCalledTimes(1);

    const discard = holdDrawConfirmation();
    request("notes.txt", 3, 2);
    await discard(true);
    expect(
      screen.getByRole("tab", { name: "notes.txt", selected: true }),
    ).toBeTruthy();
  },
);

test("the files window shows the workspace tree beside an empty preview", async () => {
  render(view());
  const win = screen.getByRole("dialog", { name: t("files.title") });
  expect(win).toBe(screen.getByTestId("files-view"));
  // Titled the way the documentation window is, with the workspace under it.
  expect(within(win).getByText(t("files.title"))).toBeTruthy();
  expect(within(win).getByText("demo")).toBeTruthy();
  const treeEl = await screen.findByTestId("files-tree");
  await within(treeEl).findByText("README.md");
  expect(within(treeEl).getByText("src")).toBeTruthy();
  // A link is listed, marked, and not opened.
  const link = within(treeEl).getByText("CLAUDE.md").closest("button")!;
  expect(link).toBeDisabled();
  expect(link.querySelector(".files-tree-link")).toBeTruthy();
  expect(screen.getByTestId("files-empty").textContent).toContain(
    t("files.empty.title"),
  );
  expect(screen.queryByRole("tablist")).toBeNull();
});

test("a file picked in the tree opens in a tab, and a second one beside it", async () => {
  const onNavigate = vi.fn();
  render(view({ onNavigate }));
  fireEvent.click(await screen.findByText("notes.txt"));
  await screen.findByText("second note");
  const tabs = screen.getByRole("tablist", { name: t("files.openFiles") });
  expect(
    within(tabs)
      .getAllByRole("tab")
      .map((tab) => tab.textContent),
  ).toEqual(["notes.txt"]);
  expect(onNavigate).toHaveBeenLastCalledWith("notes.txt", 1);
  // Folders open in place.
  fireEvent.click(screen.getByText("src"));
  fireEvent.click(await screen.findByText("main.go"));
  await line(1, "package main");
  const names = within(tabs)
    .getAllByRole("tab")
    .map((tab) => [tab.textContent, tab.getAttribute("aria-selected")]);
  expect(names).toEqual([
    ["notes.txt", "false"],
    ["main.go", "true"],
  ]);
  expect(onNavigate).toHaveBeenLastCalledWith("src/main.go", 1);
  // Back to the first tab without reading the tree again.
  fireEvent.click(within(tabs).getByText("notes.txt"));
  await screen.findByText("second note");
  expect(onNavigate).toHaveBeenLastCalledWith("notes.txt", 1);
});

test("closing the tab on show shows the one beside it, and the last one the empty preview", async () => {
  render(view());
  fireEvent.click(await screen.findByText("notes.txt"));
  await screen.findByText("second note");
  fireEvent.click(screen.getByText("README.md"));
  await screen.findByText("Welcome.");
  fireEvent.click(
    screen.getByRole("button", {
      name: t("files.closeTab", { name: "README.md" }),
    }),
  );
  await screen.findByText("second note");
  fireEvent.click(
    screen.getByRole("button", {
      name: t("files.closeTab", { name: "notes.txt" }),
    }),
  );
  expect(await screen.findByTestId("files-empty")).toBeTruthy();
  expect(screen.queryByRole("tablist")).toBeNull();
});

test("an address scrolls the wrapped editor, without taking focus or moving the caret", async () => {
  contents["notes.txt"] = "first note that wraps\nsecond note\nthird note";
  const width = vi
    .spyOn(HTMLTextAreaElement.prototype, "clientWidth", "get")
    .mockReturnValue(200);
  const rowHeight = vi
    .spyOn(HTMLElement.prototype, "offsetHeight", "get")
    .mockImplementation(function (this: HTMLElement) {
      return this.textContent === "first note that wraps" ? 39 : 19;
    });
  try {
    const { rerender } = render(
      view({ initialPath: "notes.txt", initialLine: 3 }),
    );
    const ta = (await screen.findByRole("textbox", {
      name: t("files.edit.editor"),
    })) as HTMLTextAreaElement;
    const scroller = screen.getByTestId("files-editor");
    expect(scroller.scrollTop).toBeCloseTo(3 * 19.5);
    expect(ta).not.toHaveFocus();
    const focused = document.activeElement;
    ta.setSelectionRange(2, 4);
    rerender(view({ initialPath: "notes.txt", initialLine: 2 }));
    await waitFor(() => expect(scroller.scrollTop).toBeCloseTo(2 * 19.5));
    expect(document.activeElement).toBe(focused);
    expect(ta.selectionStart).toBe(2);
    expect(ta.selectionEnd).toBe(4);
    expect(screen.getByRole("textbox", { name: t("files.edit.editor") })).toBe(
      ta,
    );
  } finally {
    width.mockRestore();
    rowHeight.mockRestore();
  }
});

test("an address scrolls the large editor and its visible gutter together", async () => {
  contents["notes.txt"] = "line\n".repeat(3100);
  const { rerender } = render(
    view({ initialPath: "notes.txt", initialLine: 3050 }),
  );
  const ta = (await screen.findByRole("textbox", {
    name: t("files.edit.editor"),
  })) as HTMLTextAreaElement;
  expect(ta.scrollTop).toBe(3049 * 20);
  expect(
    within(screen.getByTestId("files-line-editor")).getByText("3050"),
  ).toBeTruthy();
  rerender(view({ initialPath: "notes.txt", initialLine: 3020 }));
  await waitFor(() => expect(ta.scrollTop).toBe(3019 * 20));
  expect(
    within(screen.getByTestId("files-line-editor")).getByText("3020"),
  ).toBeTruthy();
  expect(ta).not.toHaveFocus();
});

test("the filter searches the whole workspace, not only the folders opened", async () => {
  render(view());
  await screen.findByText("README.md");
  const filter = screen.getByRole("searchbox", { name: t("files.search") });
  fireEvent.change(filter, { target: { value: "util" } });
  const hit = await screen.findByText("src/lib/util.ts");
  // The search is the session's own workspace index.
  const call = fetcher.mock.calls.find(([u]) =>
    String(u).startsWith("/coddy/mentions"),
  )!;
  expect(query(String(call[0]), "q")).toBe("util");
  expect((call[1] as RequestInit).headers).toMatchObject({
    "X-Coddy-Session-ID": "s1",
  });
  expect(screen.queryByText("session:x")).toBeNull();
  fireEvent.click(hit);
  await line(1, "export const util = 1;");
});

test("Escape in the filter clears it first, then closes the window", async () => {
  const onClose = vi.fn();
  render(view({ onClose }));
  await screen.findByText("README.md");
  const filter = screen.getByRole("searchbox", { name: t("files.search") });
  fireEvent.change(filter, { target: { value: "util" } });
  fireEvent.keyDown(filter, { key: "Escape" });
  expect((filter as HTMLInputElement).value).toBe("");
  expect(onClose).not.toHaveBeenCalled();
  fireEvent.keyDown(filter, { key: "Escape" });
  expect(onClose).toHaveBeenCalledTimes(1);
});

test("the tree folds away to give the preview the width, and the window grows to the whole screen", async () => {
  render(view());
  await screen.findByText("README.md");
  const toggle = screen.getByTestId("files-toggle-tree");
  expect(toggle.getAttribute("aria-pressed")).toBe("true");
  fireEvent.click(toggle);
  expect(toggle.getAttribute("aria-pressed")).toBe("false");
  expect(screen.queryByTestId("files-tree")).toBeNull();
  const expand = screen.getByTestId("files-expand");
  fireEvent.click(expand);
  expect(screen.getByTestId("files-view")).toHaveClass("is-expanded");
  fireEvent.click(expand);
  expect(screen.getByTestId("files-view")).not.toHaveClass("is-expanded");
});

test("the window opened again keeps the files that were open in it", async () => {
  const { unmount } = render(view());
  fireEvent.click(await screen.findByText("notes.txt"));
  await screen.findByText("second note");
  fireEvent.click(screen.getByText("README.md"));
  await screen.findByText("Welcome.");
  unmount();
  render(view());
  const tabs = await screen.findByRole("tablist");
  expect(
    within(tabs)
      .getAllByRole("tab")
      .map((tab) => tab.textContent),
  ).toEqual(["notes.txt", "README.md"]);
  // Another chat has its own.
  cleanup();
  render(view({ sessionId: "s2" }));
  expect(await screen.findByTestId("files-empty")).toBeTruthy();
});

test("Copy path works without a clipboard API", async () => {
  const page = pageWithoutClipboardApi();
  render(view({ initialPath: "notes.txt" }));
  await screen.findByText("first note");
  fireEvent.click(screen.getByTestId("files-more"));
  fireEvent.click(screen.getByRole("menuitem", { name: t("files.copyPath") }));
  await waitFor(() => expect(page.copies).toEqual(selectedOnce("notes.txt")));
});

test("hidden files are a choice of the window's menu", async () => {
  render(view());
  await screen.findByText("README.md");
  fireEvent.click(screen.getByTestId("files-more"));
  const item = screen.getByRole("menuitemcheckbox", {
    name: t("files.hidden"),
  });
  expect(item.getAttribute("aria-checked")).toBe("false");
  fireEvent.click(item);
  await waitFor(() =>
    expect(
      fetcher.mock.calls.some(
        ([u]) =>
          String(u).includes("/workspace/tree") &&
          query(String(u), "include_hidden") === "1",
      ),
    ).toBe(true),
  );
});

test("resizing keeps the open file visible and restores the desktop tree preference", async () => {
  const media = Object.assign(new EventTarget(), { matches: false });
  vi.stubGlobal("matchMedia", (query: string) =>
    query === "(max-width: 1199px)" ? media : new EventTarget(),
  );
  const resize = (width: number) =>
    act(() => {
      media.matches = width <= 1199;
      media.dispatchEvent(new Event("change"));
    });
  render(view({ initialPath: "notes.txt" }));
  await screen.findByText("first note");
  const tree = () => screen.queryByTestId("files-tree");
  expect(tree()).toBeTruthy();
  resize(1199);
  expect(tree()).toBeNull();
  resize(1200);
  expect(tree()).toBeTruthy();
  fireEvent.click(screen.getByTestId("files-toggle-tree"));
  resize(1199);
  fireEvent.click(screen.getByTestId("files-toggle-tree"));
  expect(tree()).toBeTruthy();
  resize(1200);
  expect(tree()).toBeNull();
});

// Mobile viewports show one column at a time: the tree, or the file.
test.each([390, 820, 1199])(
  "at %ipx the window shows the file it was opened on, and a file picked in the tree puts the tree away",
  async (width) => {
    vi.stubGlobal("matchMedia", (query: string) => ({
      matches: width <= Number(/max-width: (\d+)px/.exec(query)?.[1]),
      media: query,
      onchange: null,
      addListener: () => {},
      removeListener: () => {},
      addEventListener: () => {},
      removeEventListener: () => {},
      dispatchEvent: () => false,
    }));
    render(view({ initialPath: "notes.txt", initialLine: 2 }));
    await screen.findByText("second note");
    expect(screen.queryByTestId("files-tree")).toBeNull();
    fireEvent.click(screen.getByTestId("files-toggle-tree"));
    fireEvent.click(await screen.findByText("README.md"));
    await screen.findByText("Welcome.");
    expect(screen.queryByTestId("files-tree")).toBeNull();
  },
);

test.each([390, 820])(
  "at %ipx reopening Files shows the tree and keeps remembered tabs",
  async (width) => {
    vi.stubGlobal("matchMedia", (query: string) => ({
      matches: width <= Number(/max-width: (\d+)px/.exec(query)?.[1]),
      media: query,
      onchange: null,
      addListener: () => {},
      removeListener: () => {},
      addEventListener: () => {},
      removeEventListener: () => {},
      dispatchEvent: () => false,
    }));
    const first = render(view({ initialPath: "notes.txt" }));
    await screen.findByText("first note");
    first.unmount();

    const onNavigate = vi.fn();
    render(view({ onNavigate }));
    expect(onNavigate).not.toHaveBeenCalled();
    expect(screen.getByTestId("files-tree")).toBeTruthy();
    fireEvent.click(screen.getByTestId("files-toggle-tree"));
    expect(await screen.findByText("first note")).toBeTruthy();
  },
);

test("an open file revalidates on focus and reports a concurrent rewrite", async () => {
  render(view({ initialPath: "notes.txt" }));
  await screen.findByText("first note");
  contents["notes.txt"] = "rewritten note";
  await act(async () => {
    fireEvent.focus(window);
  });
  await screen.findByText("rewritten note", { selector: "code" });
  // The changed notice, not the editing head's save state, which is a
  // status of its own now that the file opened in edit mode.
  expect(document.querySelector(".files-changed")).toHaveTextContent(
    t("files.changed"),
  );
});

// The tab names the file; the file is its text. A text file opens straight
// in the editor, with no second name, no size or time, and no switch between
// a rendering and the source. The checkable Read only row of the More menu is
// the explicit opt-out: it shows the paged source, and clearing it returns to
// the editor. A binary file has no editing affordance at all.
test("a text file opens in edit mode, and Read only shows its source until cleared", async () => {
  contents["README.md"] = "# Demo\n\nSome *text* here.";
  render(view({ initialPath: "README.md" }));
  // No Edit click: the whole file is in the line editor at once.
  const ta = await waitFor(() => {
    const el = document.querySelector<HTMLTextAreaElement>(
      '[data-testid="files-line-editor"] textarea',
    );
    expect(el).not.toBeNull();
    return el!;
  });
  expect(ta.value).toBe("# Demo\n\nSome *text* here.");
  expect(wholeReads).toContain("README.md");
  expect(screen.queryByTestId("files-edit-start")).toBeNull();
  const preview = screen.getByTestId("files-file");
  expect(within(preview).queryByRole("spinbutton")).toBeNull();
  expect(preview.textContent).not.toMatch(/bytes|байт/);
  expect(preview.querySelector("time")).toBeNull();
  // Read only is the explicit opt-out: the paged source on show, and clearing
  // the check returns to the editor.
  fireEvent.click(screen.getByTestId("files-more"));
  const readOnly = screen.getByRole("menuitemcheckbox", {
    name: t("files.menu.readOnly"),
  });
  expect(readOnly.getAttribute("aria-checked")).toBe("false");
  fireEvent.click(readOnly);
  await line(1, "# Demo");
  await line(3, "Some *text* here.");
  expect(
    document.querySelector('[data-testid="files-line-editor"]'),
  ).toBeNull();
  const body = document.querySelector(".files-file-body") as HTMLElement;
  expect(body.hidden).toBe(false);
  fireEvent.click(screen.getByTestId("files-more"));
  const editingAgain = screen.getByRole("menuitemcheckbox", {
    name: t("files.menu.readOnly"),
  });
  expect(editingAgain.getAttribute("aria-checked")).toBe("true");
  fireEvent.click(editingAgain);
  await waitFor(() => {
    const el = document.querySelector<HTMLTextAreaElement>(
      '[data-testid="files-line-editor"] textarea',
    );
    expect(el?.value).toBe("# Demo\n\nSome *text* here.");
  });
});

test("a binary file has no file head and no Edit action", async () => {
  contents["data.bin"] = "\x00\x01\x02binary";
  textStatus["data.bin"] = 415;
  render(view({ initialPath: "data.bin" }));
  await screen.findByRole("alert");
  const preview = screen.getByTestId("files-file");
  expect(preview.querySelector(".files-file-head")).toBeNull();
  expect(within(preview).queryAllByRole("button")).toEqual([]);
});

// Markdown is text like any other: a picture or a script in it is a line to
// read, never something the window loads or runs.
test("workspace Markdown is shown as text: its pictures are not loaded and its HTML never runs", async () => {
  contents["docs/readme.md"] =
    "![remote](https://example.test/track.png)\n\n<script>window.stolen=true</script>";
  render(view({ initialPath: "docs/readme.md" }));
  await line(1, "![remote](https://example.test/track.png)");
  await line(3, "<script>window.stolen=true</script>");
  expect(document.querySelector("script")).toBeNull();
  expect(document.querySelector("img")).toBeNull();
  expect(
    fetcher.mock.calls.some(([url]) => String(url).includes("example.test")),
  ).toBe(false);
});

// Coming back to the page checks the open file; a file that did not change is
// not read again, so a sound keeps playing from the address it has.
test("a file that did not change is not read again when the page comes back, and a sound keeps its address", async () => {
  contents["media/tone.wav"] = "RIFF....WAVE";
  render(view({ initialPath: "media/tone.wav" }));
  await waitFor(() =>
    expect(document.querySelector("audio")?.getAttribute("src")).toContain(
      "access_token=cap1",
    ),
  );
  await act(async () => {
    fireEvent.focus(window);
    await new Promise((r) => setTimeout(r, 30));
  });
  expect(document.querySelector("audio")?.getAttribute("src")).toContain(
    "access_token=cap1",
  );
  expect(mediaTokens).toBe(1);

  fireEvent.click(await screen.findByText("notes.txt"));
  await screen.findByText("second note");
  // Only the paged reads count: opening a text file also reads it whole for
  // editing, and that read is the editor's, not the preview's revalidation.
  const textReads = () =>
    fetcher.mock.calls.filter(
      ([u]) =>
        String(u).includes("/workspace/text") && !query(String(u), "whole"),
    ).length;
  const before = textReads();
  await act(async () => {
    fireEvent.focus(window);
    await new Promise((r) => setTimeout(r, 30));
  });
  expect(screen.getByText("second note")).toBeTruthy();
  expect(textReads()).toBe(before);
});

test("the filter keeps to the workspace: paths that leave it are not offered", async () => {
  render(view());
  await screen.findByText("README.md");
  fireEvent.change(screen.getByRole("searchbox", { name: t("files.search") }), {
    target: { value: "outside" },
  });
  await screen.findByText("notes/outside.md");
  for (const away of [
    "../outside.txt",
    "/etc/outside",
    "~/outside",
    "../up",
    "\\Windows\\win.ini",
    "\\\\server\\share\\x",
  ])
    expect(screen.queryByText(away)).toBeNull();
});

test("a folder that is gone does not take the rest of the tree with it", async () => {
  render(view());
  fireEvent.click(await screen.findByText("src"));
  await screen.findByText("main.go");
  delete tree.src;
  tree[""]!.push(entry("new.txt"));
  await act(async () => {
    fireEvent.focus(window);
  });
  await screen.findByText("new.txt");
  expect(screen.queryByRole("alert")).toBeNull();
});

test("the rows a folder loaded with Load more stay through a refresh", async () => {
  render(view());
  fireEvent.click(await screen.findByText("big"));
  await screen.findByText("b.txt");
  fireEvent.click(screen.getByText(t("files.moreEntries")));
  await screen.findByText("d.txt");
  // Another folder opens, and the page comes back: neither reads big again
  // down to its first page.
  fireEvent.click(screen.getByText("src"));
  await screen.findByText("main.go");
  await act(async () => {
    fireEvent.focus(window);
    await new Promise((r) => setTimeout(r, 30));
  });
  await screen.findByText("d.txt");
  expect(screen.getByText("c.txt")).toBeTruthy();
});

test("the window opened again shows its file at the line it was on, and says so to the address", async () => {
  const { unmount } = render(
    view({ initialPath: "notes.txt", initialLine: 3 }),
  );
  await screen.findByRole("textbox", { name: t("files.edit.editor") });
  unmount();
  const onNavigate = vi.fn();
  render(view({ onNavigate }));
  await screen.findByRole("textbox", { name: t("files.edit.editor") });
  expect(screen.getByTestId("files-editor").scrollTop).toBeCloseTo(2 * 19.5);
  expect(onNavigate).toHaveBeenCalledWith("notes.txt", 3);
});

test("a file rewritten as another kind under the same path does not keep showing the old text", async () => {
  render(view({ initialPath: "notes.txt" }));
  await screen.findByText("second note");
  types["notes.txt"] = "application/pdf";
  contents["notes.txt"] = "%PDF-1.7 not text any more";
  await act(async () => {
    fireEvent.focus(window);
  });
  await screen.findByText(t("files.pdfDownload"));
  expect(screen.queryByText("second note")).toBeNull();
});

test("a folder opened while the open ones are read again keeps its rows", async () => {
  render(view());
  fireEvent.click(await screen.findByText("src"));
  await screen.findByText("main.go");
  holdTree.dirs = new Set(["", "src"]);
  await act(async () => {
    fireEvent.focus(window);
  });
  fireEvent.click(screen.getByText("big"));
  await waitFor(() => expect(holdTree.waiting.length).toBeGreaterThan(0));
  holdTree.dirs = new Set();
  // big is not held: it loads while the refresh still waits.
  await screen.findByText("b.txt");
  await act(async () => {
    holdTree.release();
    await new Promise((r) => setTimeout(r, 20));
  });
  expect(screen.getByText("b.txt")).toBeTruthy();
});

test("a new filter query never shows the hits of the one before", async () => {
  render(view());
  await screen.findByText("README.md");
  const filter = screen.getByRole("searchbox", { name: t("files.search") });
  fireEvent.change(filter, { target: { value: "util" } });
  await screen.findByText("src/lib/util.ts");
  fireEvent.change(filter, { target: { value: "readme" } });
  expect(screen.queryByText("src/lib/util.ts")).toBeNull();
});

/** Puts the file's scroll box at `top` of `height`, as a browser would lay it out. */
function scrollBody(top: number, height = 6000, view = 600) {
  const body = document.querySelector(".files-file-body") as HTMLElement;
  Object.defineProperty(body, "scrollHeight", {
    configurable: true,
    value: height,
  });
  Object.defineProperty(body, "clientHeight", {
    configurable: true,
    value: view,
  });
  body.scrollTop = top;
  fireEvent.scroll(body);
}

// A long file scrolls through: the next lines are read as the reader nears
// the end of those on screen, so there are no pages to click through.
test("a long file reads on as it is scrolled, with no pages to click", async () => {
  contents["long.txt"] = Array.from(
    { length: 700 },
    (_, i) => `line ${i + 1}`,
  ).join("\n");
  render(view({ initialPath: "long.txt" }));
  await screen.findByText("line 1");
  expect(screen.queryByText("line 301")).toBeNull();
  expect(document.querySelector(".files-pages")).toBeNull();
  scrollBody(5300);
  await screen.findByText("line 301");
  expect(screen.getByText("line 1")).toBeTruthy();
  scrollBody(11000, 11600);
  await screen.findByText("line 700");
  expect(document.querySelectorAll("[data-file-line]")).toHaveLength(700);
});

// A view still at the end once the lines went in reads on by itself: no
// second scroll event comes when the reader already stands at the bottom.
// Two reads and two renders of a growing list stand between the scroll and
// line 700, which outlasts the default second of findByText on a loaded
// runner (the full suite beside other work); with time it always arrives.
test("a view still at the end after a read reads on without another scroll", async () => {
  contents["long.txt"] = Array.from(
    { length: 700 },
    (_, i) => `line ${i + 1}`,
  ).join("\n");
  render(view({ initialPath: "long.txt" }));
  await screen.findByText("line 1");
  scrollBody(5500);
  await screen.findByText("line 700", {}, { timeout: 10000 });
}, 20000);

// Opened in the middle (an address, a link), the file reads back up as the
// reader scrolls to the top of what is on screen.
test("a file opened in the middle reads back up as it is scrolled", async () => {
  contents["long.txt"] = Array.from(
    { length: 700 },
    (_, i) => `line ${i + 1}`,
  ).join("\n");
  render(view({ initialPath: "long.txt", initialLine: 450 }));
  await screen.findByText("line 450");
  expect(screen.queryByText("line 1")).toBeNull();
  scrollBody(0);
  await screen.findByText("line 1");
  expect(screen.getByText("line 450")).toBeTruthy();
});

// A file rewritten while the reader scrolls on is not spliced from two
// versions: it says so and starts over at its top.
test("a file rewritten while it is read on starts over and says so", async () => {
  contents["long.txt"] = Array.from(
    { length: 700 },
    (_, i) => `line ${i + 1}`,
  ).join("\n");
  render(view({ initialPath: "long.txt" }));
  await screen.findByText("line 1");
  contents["long.txt"] = Array.from(
    { length: 700 },
    (_, i) => `new ${i + 1}`,
  ).join("\n");
  scrollBody(5300);
  await waitFor(() =>
    expect(document.querySelector(".files-changed")).toHaveTextContent(
      t("files.changed"),
    ),
  );
  await screen.findByText("new 1");
  expect(screen.queryByText("line 1")).toBeNull();
});

/** Lays the tab strip out as a browser would: `content` wide inside `width`. */
function layOutTabs(content: number, width = 300) {
  const strip = document.querySelector(".files-tabs") as HTMLElement;
  Object.defineProperty(strip, "scrollWidth", {
    configurable: true,
    value: content,
  });
  Object.defineProperty(strip, "clientWidth", {
    configurable: true,
    value: width,
  });
  fireEvent.scroll(strip);
  return strip;
}

// Tabs that do not fit scroll sideways with no arrows: the wheel turned over
// the strip moves it, a finger swipes it, and an end that has more fades out.
test("tabs that do not fit scroll sideways by the wheel, with no arrows", async () => {
  render(view({ initialPath: "notes.txt" }));
  await screen.findByText("first note");
  const strip = layOutTabs(900);
  expect(
    document.querySelector(
      ".files-tabs-bar button:not([role=tab]):not(.files-tab-close)",
    ),
  ).toBeNull();
  expect(strip).toHaveClass("has-more-right");
  expect(strip).not.toHaveClass("has-more-left");
  fireEvent.wheel(strip, { deltaY: 120 });
  expect(strip.scrollLeft).toBe(120);
  await waitFor(() => expect(strip).toHaveClass("has-more-left"));
  strip.scrollLeft = 600;
  fireEvent.scroll(strip);
  await waitFor(() => expect(strip).not.toHaveClass("has-more-right"));
});

// The tab on show is brought into the strip's view when it is picked or opened.
test("the tab on show is scrolled into the strip", async () => {
  render(view({ initialPath: "notes.txt" }));
  await screen.findByText("first note");
  fireEvent.click(screen.getByText("README.md"));
  await screen.findByText("Welcome.");
  const strip = layOutTabs(900);
  // notes.txt lies past the strip's right edge; showing it brings it in.
  const notes = screen.getByRole("tab", { name: "notes.txt" })
    .parentElement as HTMLElement;
  Object.defineProperty(notes, "offsetLeft", {
    configurable: true,
    value: 760,
  });
  Object.defineProperty(notes, "offsetWidth", {
    configurable: true,
    value: 120,
  });
  fireEvent.click(screen.getByRole("tab", { name: "notes.txt" }));
  await waitFor(() =>
    expect(strip.scrollLeft).toBeGreaterThanOrEqual(760 + 120 - 300),
  );
});

test("Reload puts away the notice that the file changed", async () => {
  render(view({ initialPath: "notes.txt" }));
  await screen.findByText("first note");
  contents["notes.txt"] = "rewritten note";
  await act(async () => {
    fireEvent.focus(window);
  });
  await waitFor(() =>
    expect(document.querySelector(".files-changed")).not.toBeNull(),
  );
  fireEvent.click(screen.getByTestId("files-more"));
  fireEvent.click(screen.getByRole("menuitem", { name: t("files.reload") }));
  // The editing head's save state is a status of its own; what Reload puts
  // away is the changed notice.
  await waitFor(() =>
    expect(document.querySelector(".files-changed")).toBeNull(),
  );
});

test("the binary notice is for a file that is not text, not for any failed read", async () => {
  textStatus["blob.bin"] = 415;
  contents["blob.bin"] = "\u0000\u0001";
  render(view({ initialPath: "blob.bin" }));
  const alert = await screen.findByRole("alert");
  expect(alert.textContent).toContain(t("files.binary"));
  cleanup();
  textStatus["notes.txt"] = 500;
  render(view({ initialPath: "notes.txt" }));
  const failed = await screen.findByRole("alert");
  expect(failed.textContent).not.toContain(t("files.binary"));
});

test("the open files survive the window learning its workspace folder", async () => {
  const { unmount } = render(view({ workspacePath: "" }));
  fireEvent.click(await screen.findByText("notes.txt"));
  await screen.findByText("second note");
  unmount();
  render(view({ workspacePath: "/work/demo" }));
  const tabs = await screen.findByRole("tablist");
  expect(
    within(tabs)
      .getAllByRole("tab")
      .map((tab) => tab.textContent),
  ).toEqual(["notes.txt"]);
});

// An open file is coloured as one text: a comment that spans lines is a
// comment on every one of them.
test("a block comment is coloured on every line of an open file", async () => {
  contents["src/main.go"] = "/* one\n   two */\npackage main";
  render(view({ initialPath: "src/main.go" }));
  await line(2, "   two */");
  expect(
    document.querySelector('[data-file-line="2"] code .hljs-comment'),
  ).not.toBeNull();
  expect(
    document.querySelector('[data-file-line="3"] code .hljs-keyword'),
  ).not.toBeNull();
});

test("a file in a language the chat's code blocks know is coloured in the window too", async () => {
  contents["Dockerfile"] = "FROM alpine:3.20\nRUN echo hi";
  render(view({ initialPath: "Dockerfile" }));
  await line(1, "FROM alpine:3.20");
  expect(
    document.querySelector('[data-file-line="1"] code .hljs-keyword'),
  ).not.toBeNull();
});

// The browser's own viewer shows a PDF where it has one; its bytes come
// through the API reader, so a remote environment and a relay work too.
test("a PDF opens in the browser's own viewer where the browser has one", async () => {
  pdfViewer(true);
  const blobs = blobUrls();
  types["docs/guide.pdf"] = "application/pdf";
  contents["docs/guide.pdf"] = "%PDF-1.7 guide";
  render(view({ initialPath: "docs/guide.pdf" }));
  await waitFor(() =>
    expect(document.querySelector("iframe.files-pdf")).not.toBeNull(),
  );
  const frame = document.querySelector("iframe.files-pdf")!;
  expect(frame.getAttribute("src")).toBe("blob:test/1");
  expect(frame.hasAttribute("sandbox")).toBe(false);
  expect(blobs[0]?.type).toBe("application/pdf");
  expect(rawRead("docs/guide.pdf")).toBe(true);
  expect(screen.queryByText(t("files.pdfDownload"))).toBeNull();
});

test("a PDF is offered as a download where the browser has no viewer of its own", async () => {
  pdfViewer(false);
  types["docs/guide.pdf"] = "application/pdf";
  contents["docs/guide.pdf"] = "%PDF-1.7 guide";
  render(view({ initialPath: "docs/guide.pdf" }));
  await screen.findByText(t("files.pdfDownload"));
  expect(document.querySelector("iframe")).toBeNull();
  expect(rawRead("docs/guide.pdf")).toBe(false);
});

// An SVG is a picture: an <img> of its bytes, where nothing in it runs and
// nothing it names is loaded. Its source is a choice of the window's menu.
test("an SVG opens as a picture, and Preview in the menu shows its source", async () => {
  const blobs = blobUrls();
  const source =
    '<svg xmlns="http://www.w3.org/2000/svg"><script>window.stolen = true</script><circle id="from-file" r="4"/></svg>';
  contents["art/logo.svg"] = source;
  render(view({ initialPath: "art/logo.svg" }));
  // A data: address, never a blob: one: a blob carries the page's origin,
  // and an SVG opened from it in a tab of its own would run there.
  await waitFor(() =>
    expect(
      document.querySelector(".files-image img")?.getAttribute("src"),
    ).toMatch(/^data:image\/svg\+xml;base64,/),
  );
  expect(blobs[0]?.type).toBe("image/svg+xml");
  expect(
    document.querySelector(".files-image img")?.getAttribute("draggable"),
  ).toBe("false");
  expect(document.querySelector("#from-file, script")).toBeNull();
  const item = await previewItem();
  expect(item.getAttribute("aria-checked")).toBe("true");
  fireEvent.click(item);
  await line(1, source);
  expect(document.querySelector(".files-image")).toBeNull();
  expect((window as { stolen?: boolean }).stolen).toBeUndefined();
});

test("the choice of Preview is remembered for every file of its kind", async () => {
  blobUrls();
  contents["art/logo.svg"] = "<svg/>";
  contents["art/icon.svg"] = "<svg><rect/></svg>";
  const first = render(view({ initialPath: "art/logo.svg" }));
  fireEvent.click(await previewItem());
  await line(1, "<svg/>");
  first.unmount();
  forgetOpenFiles();
  render(view({ initialPath: "art/icon.svg" }));
  await line(1, "<svg><rect/></svg>");
  expect(document.querySelector(".files-image")).toBeNull();
});

test("the Preview choice is offered only for a file that has one", async () => {
  render(view({ initialPath: "notes.txt" }));
  await screen.findByText("first note");
  fireEvent.click(screen.getByTestId("files-more"));
  expect(
    screen.queryByRole("menuitemcheckbox", { name: t("files.preview") }),
  ).toBeNull();
});

// An HTML file is source first. Its page shows in a frame that runs nothing,
// has no origin of its own and loads nothing: the sandbox and the policy the
// preview puts at the top of the document.
test("an HTML file opens as its source, and Preview shows it in a sandbox where nothing runs", async () => {
  contents["site/index.html"] =
    "<h1>Hello</h1>\n<script>window.stolen = true</script>";
  render(view({ initialPath: "site/index.html" }));
  await line(1, "<h1>Hello</h1>");
  const item = await previewItem();
  expect(item.getAttribute("aria-checked")).toBe("false");
  fireEvent.click(item);
  await waitFor(() =>
    expect(document.querySelector("iframe.files-html")).not.toBeNull(),
  );
  const frame = document.querySelector("iframe.files-html")!;
  expect(frame.getAttribute("sandbox")).toBe("");
  const page = frame.getAttribute("srcdoc") || "";
  expect(page).toContain("default-src 'none'");
  expect(page).toContain("<h1>Hello</h1>");
  expect(page).not.toContain("<script");
  expect(document.querySelector("[data-file-line]")).toBeNull();
  expect((window as { stolen?: boolean }).stolen).toBeUndefined();
});

// A picture of the workspace keeps its file's name when it is saved from the
// picture's menu (components/ImageMenu.tsx).
test("a picture of the workspace is named after its file for saving", async () => {
  blobUrls();
  types["assets/logo.png"] = "image/png";
  contents["assets/logo.png"] = "\u0089PNG picture bytes";
  render(view({ initialPath: "assets/logo.png" }));
  await waitFor(() =>
    expect(
      document
        .querySelector(".files-image img")
        ?.getAttribute("data-image-name"),
    ).toBe("logo.png"),
  );
});

// Reload reads a picture and a PDF again even when the file did not change,
// so a read that failed on its way (a relay restarting) is not stuck.
test("Reload reads a picture and a PDF again after a read that failed", async () => {
  pdfViewer(true);
  blobUrls();
  types["assets/logo.png"] = "image/png";
  contents["assets/logo.png"] = "\u0089PNG picture bytes";
  rawStatus["assets/logo.png"] = 502;
  const picture = render(view({ initialPath: "assets/logo.png" }));
  await screen.findByText(t("files.imageUnavailable"));
  delete rawStatus["assets/logo.png"];
  fireEvent.click(screen.getByTestId("files-more"));
  fireEvent.click(screen.getByRole("menuitem", { name: t("files.reload") }));
  await waitFor(() =>
    expect(document.querySelector(".files-image img")).not.toBeNull(),
  );
  picture.unmount();
  forgetOpenFiles();
  types["docs/guide.pdf"] = "application/pdf";
  contents["docs/guide.pdf"] = "%PDF-1.7 guide";
  rawStatus["docs/guide.pdf"] = 502;
  render(view({ initialPath: "docs/guide.pdf" }));
  await screen.findByText(t("files.pdfDownload"));
  delete rawStatus["docs/guide.pdf"];
  fireEvent.click(screen.getByTestId("files-more"));
  fireEvent.click(screen.getByRole("menuitem", { name: t("files.reload") }));
  await waitFor(() =>
    expect(document.querySelector("iframe.files-pdf")).not.toBeNull(),
  );
});

test("the Files menu has no shortcut to the current chat canvas", () => {
  render(view());
  fireEvent.click(screen.getByTestId("files-more"));
  expect(
    within(screen.getByRole("menu")).queryByRole("menuitem", {
      name: t("canvas.openCurrent"),
    }),
  ).toBeNull();
});

// A .canvas file is a tab of the window like any other file: its board, with
// the prompt bar under it, where a file shows its body.
test("a .canvas file opens as its board in a tab, the prompt bar under it", async () => {
  render(view({ initialPath: "design/flow.canvas" }));
  const board = await screen.findByTestId("canvas-view", {}, { timeout: 8000 });
  expect(board.closest(".files-main")).not.toBeNull();
  expect(screen.getByRole("tab", { name: "flow.canvas" })).toBeTruthy();
  expect(within(board).getByTestId("canvas-bar")).toBeTruthy();
  await waitFor(() =>
    expect(document.querySelector("iframe.canvas-frame-page")).not.toBeNull(),
  );
  const open = fetcher.mock.calls.find(([u]) =>
    String(u).includes("/canvas/open"),
  );
  expect(String(open![0])).toContain("file=design%2Fflow.canvas");
  // Preview off shows the file's JSON instead.
  const item = await previewItem();
  expect(item.getAttribute("aria-checked")).toBe("true");
});

test("an explicit canvas open survives StrictMode effects", async () => {
  document.cookie = "coddy_files_preview=svg%2C!canvas; Path=/";
  render(
    <StrictMode>
      {view({
        initialPath: "design/flow.canvas",
        canvasFocus: { file: "design/flow.canvas", frame: "", seq: 1 },
      })}
    </StrictMode>,
  );
  await screen.findByTestId("canvas-view", {}, { timeout: 3500 });
  expect(document.cookie).toContain("!canvas");
});

test("an explicit canvas open shows the board without changing the saved JSON preference", async () => {
  document.cookie = "coddy_files_preview=svg%2C!canvas; Path=/";
  contents["design/flow.canvas"] = '{"nodes":[]}';
  const focus = { file: "design/flow.canvas", frame: "", seq: 1 };
  const { rerender } = render(
    view({ initialPath: focus.file, openSeq: 1, canvasFocus: focus }),
  );
  await screen.findByTestId("canvas-view", {}, { timeout: 8000 });
  expect(document.cookie).toContain("!canvas");
  rerender(view({ initialPath: focus.file, openSeq: 2 }));
  await line(1, '{"nodes":[]}');
  rerender(
    view({
      initialPath: focus.file,
      openSeq: 3,
      canvasFocus: { ...focus, seq: 2 },
    }),
  );
  await screen.findByTestId("canvas-view", {}, { timeout: 8000 });
  const item = await previewItem();
  expect(item).toHaveAttribute("aria-checked", "true");
  fireEvent.click(item);
  await line(1, '{"nodes":[]}');
  expect(document.cookie).toContain("!canvas");

  rerender(
    view({
      initialPath: focus.file,
      openSeq: 4,
      canvasFocus: { ...focus, seq: 3 },
    }),
  );
  await screen.findByTestId("canvas-view", {}, { timeout: 8000 });
  expect(document.cookie).toContain("!canvas");
});

test("Open on canvas puts an HTML page on the chat's canvas and opens that file on it", async () => {
  contents["site/index.html"] = "<h1>Hello</h1>";
  render(view({ initialPath: "site/index.html" }));
  await line(1, "<h1>Hello</h1>");
  fireEvent.click(screen.getByTestId("files-more"));
  fireEvent.click(screen.getByTestId("files-open-on-canvas"));
  await screen.findByTestId("canvas-view", {}, { timeout: 8000 });
  expect(
    screen.getByRole("tab", { name: "site.canvas", selected: true }),
  ).toBeTruthy();
  const add = fetcher.mock.calls.find(
    ([u, init]) =>
      String(u).includes("/canvas/frames") &&
      (init as RequestInit | undefined)?.method === "POST",
  );
  expect(JSON.parse(String((add![1] as RequestInit).body))).toEqual({
    path: "site/index.html",
  });
});

test("canvas opened from HTML survives the address echo", async () => {
  document.cookie = "coddy_files_preview=svg%2C!canvas; Path=/";
  contents["site/index.html"] = "<h1>Hello</h1>";
  function Echo() {
    const [path, setPath] = useState("site/index.html");
    return view({ initialPath: path, openSeq: 1, onNavigate: setPath });
  }
  render(<Echo />);
  fireEvent.click(await screen.findByTestId("files-more"));
  fireEvent.click(screen.getByTestId("files-open-on-canvas"));
  await screen.findByTestId("canvas-view", {}, { timeout: 3500 });
  expect(document.cookie).toContain("!canvas");
});

test("canvas board stays selected when switching tabs", async () => {
  document.cookie = "coddy_files_preview=svg%2C!canvas; Path=/";
  render(
    view({
      initialPath: "design/flow.canvas",
      canvasFocus: { file: "design/flow.canvas", frame: "", seq: 1 },
    }),
  );
  await screen.findByTestId("canvas-view", {}, { timeout: 3500 });
  fireEvent.click(await screen.findByText("notes.txt"));
  await screen.findByText("second note");
  fireEvent.click(screen.getByRole("tab", { name: "flow.canvas" }));
  await screen.findByTestId("canvas-view", {}, { timeout: 3500 });
});

test("an initial canvas focus does not read source metadata", async () => {
  document.cookie = "coddy_files_preview=svg%2C!canvas; Path=/";
  render(
    view({
      initialPath: "design/flow.canvas",
      canvasFocus: { file: "design/flow.canvas", frame: "", seq: 1 },
    }),
  );
  await screen.findByTestId("canvas-view", {}, { timeout: 3500 });
  expect(
    fetcher.mock.calls.some(
      ([url, init]) =>
        String(url).includes("/workspace/raw") &&
        query(String(url), "path_rel") === "design/flow.canvas" &&
        init?.method === "HEAD",
    ),
  ).toBe(false);
});

/** Types text into the open file editor, once it is on screen. */
async function typeInEditor(text: string) {
  const ta = await waitFor(() => {
    const el = document.querySelector<HTMLTextAreaElement>(
      '[data-testid="files-line-editor"] textarea',
    );
    expect(el).not.toBeNull();
    return el!;
  });
  fireEvent.change(ta, { target: { value: text } });
  return ta;
}

test("the same file placeholder stays visible until editable text is ready", async () => {
  const respond = fetcher.getMockImplementation()!;
  let releasePage!: () => void;
  let releaseWhole!: () => void;
  const page = new Promise<void>((resolve) => (releasePage = resolve));
  const whole = new Promise<void>((resolve) => (releaseWhole = resolve));
  fetcher.mockImplementation(async (input, init) => {
    const url = String(input);
    if (url.includes("/workspace/text"))
      await (query(url, "whole") ? whole : page);
    return respond(input, init);
  });
  render(<FilesView sessionId="s" workspacePath="/work" onClose={() => {}} />);
  fireEvent.click(await screen.findByText("README.md"));
  const placeholder = screen.getByTestId("files-content-placeholder");
  expect(placeholder).toBeVisible();
  expect(screen.queryByText(t("files.loading"))).not.toBeInTheDocument();

  await act(async () => releasePage());
  await waitFor(() =>
    expect(
      fetcher.mock.calls.some(([url]) => query(String(url), "whole") === "1"),
    ).toBe(true),
  );
  expect(screen.getByTestId("files-content-placeholder")).toBe(placeholder);
  expect(screen.queryByRole("textbox")).not.toBeInTheDocument();

  await act(async () => releaseWhole());
  expect(await screen.findByRole("textbox")).toHaveValue(contents["README.md"]);
  expect(placeholder).not.toBeInTheDocument();
});

test("the whole file opens in the line editor, and Read only closes it", async () => {
  contents["notes.txt"] = "first\nsecond\nthird";
  render(view({ initialPath: "notes.txt" }));
  const ta = await waitFor(() => {
    const el = document.querySelector<HTMLTextAreaElement>(
      '[data-testid="files-line-editor"] textarea',
    );
    expect(el).not.toBeNull();
    return el!;
  });
  expect(ta.value).toBe("first\nsecond\nthird");
  expect(wholeReads).toContain("notes.txt");
  // The paged preview is out of the way while editing.
  const body = document.querySelector(".files-file-body") as HTMLElement;
  expect(body.hidden).toBe(true);
  fireEvent.click(screen.getByTestId("files-more"));
  fireEvent.click(
    screen.getByRole("menuitemcheckbox", { name: t("files.menu.readOnly") }),
  );
  await line(1, "first");
  expect(
    document.querySelector('[data-testid="files-line-editor"]'),
  ).toBeNull();
});

test("typing autosaves after the pause and the head shows the save state", async () => {
  contents["notes.txt"] = "first\nsecond";
  render(view({ initialPath: "notes.txt" }));
  const ta = await waitFor(() => {
    const el = document.querySelector<HTMLTextAreaElement>(
      '[data-testid="files-line-editor"] textarea',
    );
    expect(el).not.toBeNull();
    return el!;
  });
  fireEvent.change(ta, { target: { value: "first\nsecond\nthird" } });
  expect(screen.getByRole("status").textContent).toContain(
    t("files.edit.dirty"),
  );
  // No write before the debounce fires.
  expect(writes).toEqual([]);
  await waitFor(() => expect(writes).toHaveLength(1), { timeout: 3000 });
  expect(writes[0]).toMatchObject({
    path_rel: "notes.txt",
    content: "first\nsecond\nthird",
    edit_etag: '"notes.txt:12"',
  });
  expect(contents["notes.txt"]).toBe("first\nsecond\nthird");
  await waitFor(() =>
    expect(screen.getByRole("status").textContent).toContain("Saved"),
  );
});

test("a line edited against the baseline carries the changed decoration and loses it when reverted", async () => {
  contents["notes.txt"] = "first\nsecond\nthird";
  render(view({ initialPath: "notes.txt" }));
  const ta = await waitFor(() => {
    const el = document.querySelector<HTMLTextAreaElement>(
      '[data-testid="files-line-editor"] textarea',
    );
    expect(el).not.toBeNull();
    return el!;
  });
  fireEvent.change(ta, { target: { value: "first\nSECOND\nthird" } });
  await waitFor(() => {
    const bands = document.querySelectorAll(
      ".md-line-editor-hl-band.is-changed",
    );
    expect(bands.length).toBe(1);
  });
  expect(
    document.querySelectorAll(".md-line-editor-gutter-line.is-changed").length,
  ).toBe(1);
  fireEvent.change(ta, { target: { value: "first\nsecond\nthird" } });
  await waitFor(() => {
    expect(
      document.querySelectorAll(".md-line-editor-hl-band.is-changed").length,
    ).toBe(0);
  });
});

test("a 409 conflict keeps the draft and Reload latest discards it explicitly", async () => {
  contents["notes.txt"] = "first\nsecond";
  render(view({ initialPath: "notes.txt" }));
  const ta = await typeInEditor("first\nEDITED");
  // The file moves on disk before the autosave: the write conflicts.
  contents["notes.txt"] = "first\nsecond\nthird on disk";
  await waitFor(() => expect(writes).toHaveLength(1), { timeout: 3000 });
  await waitFor(() =>
    expect(screen.getByRole("status").textContent).toContain(
      t("files.edit.conflict").split(".")[0]!,
    ),
  );
  // The draft is still in the editor.
  expect(ta.value).toBe("first\nEDITED");
  // A failed reload leaves both the conflict and the retry available.
  wholeStatus["notes.txt"] = 503;
  fireEvent.click(
    screen.getByRole("button", { name: t("files.edit.reloadLatest") }),
  );
  expect(await screen.findByText("over the editing budget")).toBeVisible();
  expect(screen.getByRole("status").textContent).toContain(
    t("files.edit.conflict"),
  );
  expect(
    screen.getByRole("textbox", { name: t("files.edit.editor") }),
  ).toHaveValue("first\nEDITED");
  delete wholeStatus["notes.txt"];
  // Reload latest is explicit, and a successful reload discards the draft.
  fireEvent.click(
    screen.getByRole("button", { name: t("files.edit.reloadLatest") }),
  );
  await waitFor(() => {
    const fresh = document.querySelector<HTMLTextAreaElement>(
      '[data-testid="files-line-editor"] textarea',
    );
    expect(fresh?.value).toBe("first\nsecond\nthird on disk");
  });
  await waitFor(() =>
    expect(
      screen.queryByRole("button", { name: t("files.edit.reloadLatest") }),
    ).not.toBeInTheDocument(),
  );
});

test("a terminal encode error stops the autosave until the text changes", async () => {
  encode422 = true;
  contents["notes.txt"] = "first\nsecond";
  render(view({ initialPath: "notes.txt" }));
  const ta = await waitFor(() => {
    const el = document.querySelector<HTMLTextAreaElement>(
      '[data-testid="files-line-editor"] textarea',
    );
    expect(el).not.toBeNull();
    return el!;
  });
  fireEvent.change(ta, { target: { value: "first\n⟂\nsecond" } });
  await waitFor(() => expect(writes).toHaveLength(1), { timeout: 3000 });
  await waitFor(() =>
    expect(screen.getByRole("status").textContent).toContain("charset"),
  );
  // The error is terminal for the exact text it answered: the same text
  // never goes out again. New text does, and the terminal error answers
  // once more.
  fireEvent.change(ta, { target: { value: "first\n⟂\nsecond!" } });
  await waitFor(() => expect(writes).toHaveLength(2), { timeout: 3000 });
});

test("an oversized file explains why it is read-only and falls back to its preview", async () => {
  wholeStatus["notes.txt"] = 413;
  render(view({ initialPath: "notes.txt" }));
  await screen.findByText(t("files.edit.tooLarge"));
  expect(
    document.querySelector('[data-testid="files-line-editor"] textarea'),
  ).toBeNull();
  // What the file cannot be as an editor it still is as a read: the paged
  // preview stays on show.
  await line(1, "first note");
  const body = document.querySelector(".files-file-body") as HTMLElement;
  expect(body.hidden).toBe(false);
});

test("mixed newlines explain why the file is read-only and fall back to the preview", async () => {
  wholeStatus["notes.txt"] = 422;
  render(view({ initialPath: "notes.txt" }));
  await screen.findByText(t("files.edit.notUniform"));
  await line(1, "first note");
  const body = document.querySelector(".files-file-body") as HTMLElement;
  expect(body.hidden).toBe(false);
});

test("switching tabs keeps the draft and the editing session in memory", async () => {
  contents["notes.txt"] = "first\nsecond";
  contents["src/main.go"] = "package main";
  render(view({ initialPath: "notes.txt" }));
  await typeInEditor("first\nsecond\nTYPED");
  // Open another file, then come back: the draft is still there.
  fireEvent.click(await screen.findByText("src"));
  fireEvent.click(await screen.findByText("main.go"));
  await line(1, "package main");
  fireEvent.click(screen.getByRole("tab", { name: "notes.txt" }));
  await waitFor(() => {
    const el = document.querySelector<HTMLTextAreaElement>(
      '[data-testid="files-line-editor"] textarea',
    );
    expect(el?.value).toBe("first\nsecond\nTYPED");
  });
});

test("Ctrl+S inside the editor saves at once, without waiting for the debounce", async () => {
  contents["notes.txt"] = "first\nsecond";
  render(view({ initialPath: "notes.txt" }));
  const ta = await waitFor(() => {
    const el = document.querySelector<HTMLTextAreaElement>(
      '[data-testid="files-line-editor"] textarea',
    );
    expect(el).not.toBeNull();
    return el!;
  });
  fireEvent.change(ta, { target: { value: "first\nsecond\nthird" } });
  expect(fireEvent.keyDown(ta, { key: "s", ctrlKey: true })).toBe(false);
  await waitFor(() => expect(writes).toHaveLength(1), { timeout: 3000 });
  expect(writes[0]!.content).toBe("first\nsecond\nthird");
});

test("save follows the physical key when the layout reports another character", async () => {
  render(view({ initialPath: "notes.txt" }));
  const ta = await typeInEditor("draft");
  expect(fireEvent.keyDown(ta, { code: "KeyL", key: "s", metaKey: true })).toBe(
    true,
  );
  expect(fireEvent.keyDown(ta, { code: "KeyS", key: "ы", metaKey: true })).toBe(
    false,
  );
  await waitFor(() => expect(writes).toHaveLength(1));
});

test("a growing draft drops decorations without replacing the native textarea", async () => {
  render(view({ initialPath: "notes.txt" }));
  const ta = await typeInEditor("small\nchange");
  expect(
    screen
      .getByTestId("files-line-editor")
      .querySelectorAll(".md-line-editor-gutter-line").length,
  ).toBeGreaterThan(0);
  ta.focus();
  const grown = "line\n".repeat(3100);
  fireEvent.change(ta, { target: { value: grown } });
  expect(screen.getByRole("textbox", { name: t("files.edit.editor") })).toBe(
    ta,
  );
  expect(ta).toHaveFocus();
  expect(ta.value).toBe(grown);
  expect(
    screen
      .getByTestId("files-line-editor")
      .querySelectorAll(".md-line-editor-gutter-line"),
  ).toHaveLength(0);
});
