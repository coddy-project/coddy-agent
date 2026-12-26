import { describe, it, expect, vi, afterEach } from "vitest";
import { cleanup, render, screen, waitFor } from "@testing-library/react";
import { CanvasMarkdown, resolveCanvasPath } from "./CanvasMarkdown";
import * as files from "../files/api";
import * as canvas from "./api";

vi.mock("../files/api", async (original) => ({
  ...(await original<typeof import("../files/api")>()),
  searchFiles: vi.fn(),
}));
vi.mock("./api", async (original) => ({
  ...(await original<typeof import("./api")>()),
  readBoard: vi.fn(),
}));

afterEach(() => cleanup());

describe("canvas links", () => {
  it("keeps ordinary Markdown images and line breaks", () => {
    const { container } = render(
      <CanvasMarkdown
        sessionId="s"
        source="board.canvas"
        text={"first\nsecond\n\n![picture](/picture.png)"}
      />,
    );
    expect(container.querySelector("br")).not.toBeNull();
    expect(screen.getByAltText("picture")).toHaveAttribute(
      "src",
      "/picture.png",
    );
  });
  it("keeps diagram blocks and images alongside a wikilink", () => {
    vi.mocked(files.searchFiles).mockResolvedValue([]);
    const { container } = render(
      <CanvasMarkdown
        sessionId="s"
        source="board.canvas"
        text={
          "[[map.canvas#x]]\n\n![picture](/picture.png)\n\n```mermaid\ngraph TD\nA-->B\n```"
        }
      />,
    );
    expect(screen.getByAltText("picture")).toBeTruthy();
    expect(container.querySelector(".md-figure")).not.toBeNull();
  });
  it("resolves exact paths then same-folder names and rejects ambiguity", () => {
    const hits = ["a/map.canvas", "b/map.canvas", "c/other.canvas"];
    expect(resolveCanvasPath("b/map.canvas", "a/note.md", hits)).toBe(
      "b/map.canvas",
    );
    expect(resolveCanvasPath("map.canvas", "a/note.md", hits)).toBe(
      "a/map.canvas",
    );
    expect(resolveCanvasPath("map.canvas", "c/note.md", hits)).toBeNull();
    expect(resolveCanvasPath("../map.canvas", "a/note.md", hits)).toBeNull();
    expect(
      resolveCanvasPath("archive/map.canvas", "a/note.md", [
        "private/map.canvas",
      ]),
    ).toBeNull();
    expect(
      resolveCanvasPath("secret.canvas", "a/note.md", [
        ".hidden/secret.canvas",
      ]),
    ).toBeNull();
  });
  it("does not interpret authored canvas-node URLs as embeds", async () => {
    vi.mocked(files.searchFiles)
      .mockReset()
      .mockResolvedValue([{ kind: "file", path: "other.canvas" }]);
    vi.mocked(canvas.readBoard).mockReset();
    render(
      <CanvasMarkdown
        text="[preview](canvas-node:other.canvas:x:1)"
        source="board.canvas"
        sessionId="forged"
      />,
    );
    await new Promise((resolve) => setTimeout(resolve, 30));
    expect(files.searchFiles).not.toHaveBeenCalled();
    expect(canvas.readBoard).not.toHaveBeenCalled();
  });
  it("keeps an exact hit even when the search page is full", async () => {
    vi.mocked(files.searchFiles)
      .mockReset()
      .mockResolvedValue(
        Array.from({ length: 60 }, (_, i) => ({
          kind: "file" as const,
          path: i === 0 ? "archive/map.canvas" : `dir${i}/map.canvas`,
        })),
      );
    render(
      <CanvasMarkdown
        text="[[archive/map.canvas#x]]"
        source="board.canvas"
        sessionId="full-page"
      />,
    );
    await waitFor(() =>
      expect(screen.getByRole("link")).toHaveAttribute(
        "href",
        expect.stringContaining("archive%2Fmap.canvas"),
      ),
    );
  });
  it("aborts a shared active lookup only after its last subscriber leaves", async () => {
    let signal: AbortSignal | undefined;
    vi.mocked(files.searchFiles)
      .mockReset()
      .mockImplementation((_id, _cwd, _q, s) => {
        signal = s;
        return new Promise((_resolve, reject) =>
          s?.addEventListener("abort", () =>
            reject(new DOMException("aborted", "AbortError")),
          ),
        );
      });
    const first = render(
      <CanvasMarkdown
        text="[[same.canvas#x]]"
        source="a.canvas"
        sessionId="shared"
      />,
    );
    const second = render(
      <CanvasMarkdown
        text="[[same.canvas#y]]"
        source="a.canvas"
        sessionId="shared"
      />,
    );
    await waitFor(() => expect(files.searchFiles).toHaveBeenCalledTimes(1));
    expect(signal).toBeDefined();
    first.unmount();
    expect(signal?.aborted).toBe(false);
    second.unmount();
    expect(signal?.aborted).toBe(true);
  });
  it("aborts an in-flight board read when its last subscriber leaves", async () => {
    vi.mocked(files.searchFiles)
      .mockReset()
      .mockResolvedValue([{ kind: "file", path: "slow.canvas" }]);
    let signal: AbortSignal | undefined;
    vi.mocked(canvas.readBoard)
      .mockReset()
      .mockImplementation((_id, _file, s) => {
        signal = s;
        return new Promise((_resolve, reject) =>
          s?.addEventListener("abort", () =>
            reject(new DOMException("aborted", "AbortError")),
          ),
        );
      });
    const view = render(
      <CanvasMarkdown
        text="![[slow.canvas#x]]"
        source="board.canvas"
        sessionId="slow-board"
      />,
    );
    await waitFor(() => expect(canvas.readBoard).toHaveBeenCalledTimes(1));
    expect(signal).toBeDefined();
    view.unmount();
    expect(signal?.aborted).toBe(true);
  });
  it("embeds card text without loading frames", async () => {
    vi.mocked(files.searchFiles).mockResolvedValue([
      { kind: "file", path: "map.canvas" },
    ]);
    vi.mocked(canvas.readBoard).mockResolvedValue({
      items: [
        {
          id: "x",
          type: "text",
          x: 0,
          y: 0,
          width: 100,
          height: 100,
          text: "Hello",
        },
      ],
      frames: [],
      edges: [],
      session_id: "s",
      file: "map.canvas",
      current: false,
      revision: 0,
      stamp: "",
    });
    render(
      <CanvasMarkdown
        text="![[map.canvas#x]]"
        sessionId="s"
        source="board.canvas"
      />,
    );
    await waitFor(() => expect(screen.getByText("Hello")).toBeTruthy());
    expect(document.querySelector("iframe")).toBeNull();
  });
  it("does not load a nested embed", async () => {
    vi.mocked(files.searchFiles).mockResolvedValue([
      { kind: "file", path: "map.canvas" },
    ]);
    vi.mocked(canvas.readBoard)
      .mockClear()
      .mockResolvedValue({
        items: [
          {
            id: "x",
            type: "text",
            x: 0,
            y: 0,
            width: 100,
            height: 100,
            text: "![[map.canvas#x]]",
          },
        ],
        frames: [],
        edges: [],
        session_id: "s",
        file: "map.canvas",
        current: false,
        revision: 0,
        stamp: "",
      });
    render(
      <CanvasMarkdown
        text="![[map.canvas#x]]"
        sessionId="s"
        source="board.canvas"
      />,
    );
    await waitFor(() => expect(screen.getByRole("link")).toBeTruthy());
    expect(canvas.readBoard).toHaveBeenCalledTimes(1);
  });
  it("bounds concurrent lookups and deduplicates identical links", async () => {
    const resolvers: Array<(hits: files.FileHit[]) => void> = [];
    vi.mocked(files.searchFiles)
      .mockReset()
      .mockImplementation(
        () => new Promise((resolve) => resolvers.push(resolve)),
      );
    const text =
      Array.from({ length: 12 }, (_, i) => `[[board${i}.canvas#x]]`).join(" ") +
      " [[board0.canvas#x]]";
    const view = render(
      <CanvasMarkdown
        text={text}
        sessionId="limit-test"
        source="board.canvas"
      />,
    );
    await waitFor(() => expect(files.searchFiles).toHaveBeenCalledTimes(4));
    expect(resolvers).toHaveLength(4);
    view.unmount();
    for (const resolve of resolvers) resolve([]);
    await new Promise((resolve) => setTimeout(resolve, 30));
    expect(files.searchFiles).toHaveBeenCalledTimes(4);
  });
  it("limits automatic board loads and handles unfinished brackets", async () => {
    vi.mocked(files.searchFiles)
      .mockReset()
      .mockImplementation(async (_sid, _cwd, name) => [
        { kind: "file", path: name },
      ]);
    vi.mocked(canvas.readBoard)
      .mockReset()
      .mockImplementation(async (_sid, file) => ({
        items: [],
        frames: [],
        edges: [],
        session_id: "s",
        file,
        current: false,
        revision: 0,
        stamp: "",
      }));
    const text =
      "[[".repeat(10000) +
      " " +
      Array.from({ length: 12 }, (_, i) => `![[limit${i}.canvas#x]]`).join(" ");
    render(
      <CanvasMarkdown
        text={text}
        sessionId="budget-test"
        source="board.canvas"
      />,
    );
    await waitFor(() => expect(canvas.readBoard).toHaveBeenCalledTimes(8));
    expect(document.querySelector("iframe")).toBeNull();
  });
});
