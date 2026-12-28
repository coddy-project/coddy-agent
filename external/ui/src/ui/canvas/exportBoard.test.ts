import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { CanvasBoard } from "./api";
import { objectUrlBlob } from "../files/objectUrl";
import { exportBoard } from "./exportBoard";
import { ExportRaster } from "./exportBoardRaster";
import { edgeShape } from "./jsonCanvas";

vi.mock("../files/objectUrl", { spy: true });

const board: CanvasBoard = {
  session_id: "test",
  file: "example.canvas",
  current: true,
  revision: 1,
  stamp: "test",
  items: [
    {
      id: "card",
      type: "text",
      x: 500,
      y: 200,
      width: 140,
      height: 45,
      text: "**Selected card**\nHidden line",
      truncated: true,
    },
    {
      id: "link",
      type: "link",
      x: 0,
      y: 0,
      width: 240,
      height: 100,
      url: "https://outside.invalid/link",
    },
  ],
  frames: [
    {
      id: "frame",
      path: "preview.html",
      root: ".",
      title: "Local preview",
      x: 710,
      y: 200,
      width: 200,
      height: 200,
      url: "https://outside.invalid/frame",
      gen: 1,
      stamp: "test",
      expires_at: "",
    },
  ],
  edges: [
    { id: "edge", fromNode: "card", toNode: "frame", label: "Connected" },
  ],
};

let element: HTMLDivElement;
let createUrl: ReturnType<typeof vi.fn>;

beforeEach(() => {
  element = document.createElement("div");
  element.className = "canvas-board";
  document.body.append(element);
  createUrl = vi.fn(() => "blob:export");
  vi.stubGlobal(
    "URL",
    Object.assign(class extends URL {}, {
      createObjectURL: createUrl,
      revokeObjectURL: vi.fn(),
    }),
  );
  vi.spyOn(HTMLAnchorElement.prototype, "click").mockImplementation(() => {});
  vi.stubGlobal(
    "fetch",
    vi.fn().mockRejectedValue(new Error("Unexpected request")),
  );
});

afterEach(() => {
  element.remove();
  vi.useRealTimers();
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
});

async function svg(
  selection: string[],
  transparent = true,
  sourceBoard = board,
) {
  await exportBoard(
    sourceBoard,
    element,
    new Set(selection),
    "svg",
    transparent,
  );
  const blob = createUrl.mock.calls[0]?.[0] as Blob;
  expect(blob.type).toBe("image/svg+xml");
  const source = await new Promise<string>((resolve, reject) => {
    const reader = new FileReader();
    reader.onload = () => resolve(String(reader.result));
    reader.onerror = reject;
    reader.readAsText(blob);
  });
  return new DOMParser().parseFromString(source, "image/svg+xml");
}

describe("exportBoard", () => {
  it("exports selection geometry and wrapped plain text without the other items", async () => {
    const tree = await svg(["card"]);
    expect(tree.documentElement.localName).toBe("svg");
    expect(
      tree.documentElement.getAttribute("viewBox")?.split(" ").map(Number)[0],
    ).toBeGreaterThan(0);
    expect(tree.documentElement.textContent).toContain("Selected card…");
    expect(tree.documentElement.textContent).not.toMatch(
      /\*\*|Hidden line|Local preview|outside\.invalid|Connected/,
    );
    expect(HTMLAnchorElement.prototype.click).toHaveBeenCalledOnce();
  });

  it("uses frame placeholders and never exports executable DOM or live links", async () => {
    element.innerHTML = `<div data-node-id="card"><foreignObject onload="evil()"></foreignObject><img src="https://outside.invalid/picture"><a href="javascript:evil()">Link</a></div>`;
    const tree = await svg([], false);
    expect(tree.documentElement.textContent).toContain("Local preview");
    expect(tree.documentElement.textContent).toContain("preview.html");
    expect(tree.documentElement.textContent).toContain("Connected");
    expect(tree.documentElement.textContent).toContain(
      "https://outside.invalid/link",
    );
    expect(tree.documentElement.textContent).not.toContain(
      "outside.invalid/frame",
    );
    expect(
      tree.querySelector("a,foreignObject,script,[onload],[src]"),
    ).toBeNull();
    expect(tree.querySelector("[href]")).toBeNull();
    expect(tree.documentElement.firstElementChild?.localName).toBe("rect");
    expect(fetch).not.toHaveBeenCalled();
  });

  it("rasterizes safe images and substitutes a placeholder when canvas is tainted", async () => {
    element.innerHTML = `<div class="canvas-node" data-node-id="card"><div class="canvas-node-text"><img alt="Diagram 1"><img alt="Diagram 2"><img alt="Remote image"></div></div>`;
    const images = element.querySelectorAll("img");
    const inline = "data:image/svg+xml,%3Csvg%20onload='%20'%20/%3E";
    images[0]!.src = images[1]!.src = inline;
    images[2]!.src = "https://outside.invalid/picture";
    for (const image of images)
      Object.defineProperties(image, {
        complete: { value: true },
        naturalWidth: { value: 40 },
        naturalHeight: { value: 30 },
      });
    const drawImage = vi.fn();
    vi.spyOn(HTMLCanvasElement.prototype, "getContext").mockReturnValue({
      drawImage,
    } as unknown as CanvasRenderingContext2D);
    vi.spyOn(HTMLCanvasElement.prototype, "toDataURL")
      .mockReturnValueOnce("data:image/png;base64,abc")
      .mockImplementationOnce(() => {
        throw new DOMException("tainted", "SecurityError");
      });
    const tree = await svg(["card"], true, {
      ...board,
      items: [{ ...board.items[0]!, width: 250, height: 190 }],
    });
    expect(
      Array.from(tree.querySelectorAll("[href]"), (image) =>
        image.getAttribute("href"),
      ),
    ).toEqual(["data:image/png;base64,abc"]);
    expect(tree.documentElement.textContent).toContain("Diagram 2");
    expect(tree.documentElement.textContent).toContain("Remote image");
    expect(tree.querySelector("[onload],foreignObject,script")).toBeNull();
    expect(drawImage).toHaveBeenCalledTimes(2);
    expect(fetch).not.toHaveBeenCalled();
  });

  it("rebuilds sketch primitives and only embeds their raster output", async () => {
    element.innerHTML = `<svg class="canvas-draw-layer"><g transform="scale(2)"><rect data-node-id="sketch" x="0" y="0" width="40" height="30" stroke-width="2" stroke="#ffee00" fill="none" onload="evil()"/><image data-node-id="sketch" href="https://outside.invalid"/><path data-node-id="sketch" d="M 0 0 L 10 10" fill="url(https://outside.invalid)" stroke="#ffee00" stroke-width="2"/></g></svg>`;
    const sources: string[] = [];
    vi.stubGlobal(
      "Image",
      class extends EventTarget {
        naturalWidth = 40;
        naturalHeight = 30;
        set src(value: string) {
          sources.push(value);
          queueMicrotask(() => this.dispatchEvent(new Event("load")));
        }
      },
    );
    vi.spyOn(HTMLCanvasElement.prototype, "getContext").mockReturnValue({
      drawImage: vi.fn(),
    } as unknown as CanvasRenderingContext2D);
    vi.spyOn(HTMLCanvasElement.prototype, "toDataURL").mockReturnValue(
      "data:image/png;base64,abc",
    );
    const tree = await svg(["sketch"], true, {
      ...board,
      items: [{ ...board.items[0]!, id: "sketch", sketch: true, x: 0, y: 0 }],
    });
    expect(tree.querySelector("image")?.getAttribute("href")).toBe(
      "data:image/png;base64,abc",
    );
    const source = decodeURIComponent(sources[0]!);
    expect(source).toContain("<rect");
    expect(source).toContain("M 0 0 L 10 10");
    expect(source).not.toMatch(/outside\.invalid|<image|onload|transform/);
  });

  it("strips link credentials and URL suffixes and replaces unsupported links", async () => {
    const link = { ...board.items[1]!, width: 900 };
    const tree = await svg([], true, {
      ...board,
      frames: [],
      edges: [],
      items: [
        {
          ...link,
          url: "https://secret-user:secret-password@example.test/path?secret-query=1#secret-fragment",
        },
        { ...link, id: "unsafe", url: "javascript:secret-script()" },
      ],
    });
    expect(tree.documentElement.textContent).toBe(
      "https://example.test/path[Link]",
    );
    expect(tree.querySelector("a,[href],[src]")).toBeNull();
  });

  it("uses ranked stacking within each layer and exports the canonical styled arrowheads", async () => {
    const low = {
      ...board.items[0]!,
      id: "low",
      rank: 1,
      text: "Card low",
      truncated: false,
    };
    const high = { ...low, id: "high", rank: 9, x: 700, text: "Card high" };
    const frame = board.frames[0]!;
    const edges = [
      {
        id: "long",
        fromNode: low.id,
        toNode: high.id,
        styleAttributes: { path: "long-dashed", arrow: "circle-outline" },
      },
      {
        id: "short",
        fromNode: high.id,
        toNode: low.id,
        styleAttributes: { path: "short-dashed", arrow: "blunt" },
      },
      {
        id: "legacy",
        fromNode: low.id,
        toNode: high.id,
        styleAttributes: { path: "dashed", arrow: "diamond-outline" },
      },
    ];
    const tree = await svg([], true, {
      ...board,
      edges,
      frames: [
        { ...frame, rank: 20, title: "Frame high", path: "" },
        { ...frame, id: "frame-low", rank: -1, title: "Frame low", path: "" },
      ],
      items: [
        high,
        low,
        {
          ...low,
          type: "group",
          id: "group-high",
          rank: 4,
          label: "Group high",
        },
        { ...low, type: "group", id: "group-low", rank: 3, label: "Group low" },
      ],
    });
    expect(
      Array.from(
        tree.querySelectorAll("text"),
        (node) => node.textContent,
      ).filter(Boolean),
    ).toEqual([
      "Group low",
      "Group high",
      "Card low",
      "Card high",
      "Frame low",
      "Frame high",
    ]);
    expect(
      Array.from(tree.querySelectorAll("path[stroke-dasharray]"), (node) =>
        node.getAttribute("stroke-dasharray"),
      ),
    ).toEqual(["12 6", "5 4", "8 5"]);
    const rects = new Map([
      [low.id, low],
      [high.id, high],
    ]);
    const circle = edgeShape(edges[0]!, rects, 1)?.arrowheads?.[0];
    const line = edgeShape(edges[1]!, rects, 1)?.arrowheads?.[0];
    const diamond = edgeShape(edges[2]!, rects, 1)?.arrowheads?.[0];
    expect(circle?.kind).toBe("circle");
    expect(line?.kind).toBe("line");
    expect(diamond?.kind).toBe("polygon");
    expect(
      tree
        .querySelector("circle[stroke][stroke-width='1.5']")
        ?.getAttribute("r"),
    ).toBe(String(circle?.kind === "circle" && circle.r));
    expect(
      tree
        .querySelector("polyline[stroke][fill='none']")
        ?.getAttribute("points"),
    ).toBe(line?.kind === "line" && line.points);
    expect(
      tree
        .querySelector("polygon[stroke][stroke-width='1.5']")
        ?.getAttribute("points"),
    ).toBe(diamond?.kind === "polygon" && diamond.points);
  });

  it("decodes a pending managed blob and never loads an HTTP or unverified blob source", async () => {
    const sources: string[] = [];
    vi.mocked(objectUrlBlob).mockImplementation((source) =>
      source === "blob:managed"
        ? new Blob([], { type: "image/png" })
        : undefined,
    );
    vi.stubGlobal(
      "Image",
      class extends EventTarget {
        naturalWidth = 40;
        naturalHeight = 30;
        set src(value: string) {
          sources.push(value);
          queueMicrotask(() => this.dispatchEvent(new Event("load")));
        }
      },
    );
    const drawImage = vi.fn();
    vi.spyOn(HTMLCanvasElement.prototype, "getContext").mockReturnValue({
      drawImage,
    } as unknown as CanvasRenderingContext2D);
    vi.spyOn(HTMLCanvasElement.prototype, "toDataURL").mockReturnValue(
      "data:image/png;base64,abc",
    );
    const raster = new ExportRaster();
    for (const [source, expected] of [
      ["blob:managed", "data:image/png;base64,abc"],
      ["blob:unverified", null],
      [new URL("/pending.png", location.href).href, null],
    ] as const) {
      const image = document.createElement("img");
      image.src = source;
      expect(await raster.fromImage(image, board.items[0]!)).toBe(expected);
    }
    const loadedHttp = document.createElement("img");
    loadedHttp.src = new URL("/ready.png", location.href).href;
    Object.defineProperties(loadedHttp, {
      complete: { value: true },
      naturalWidth: { value: 40 },
      naturalHeight: { value: 30 },
    });
    expect(await raster.fromImage(loadedHttp, board.items[0]!)).toBeNull();
    expect(sources).toEqual(["blob:managed"]);
    expect(drawImage).toHaveBeenCalledOnce();
    expect(fetch).not.toHaveBeenCalled();
  });

  it("abandons a managed image that does not decode by the deadline", async () => {
    vi.useFakeTimers();
    vi.mocked(objectUrlBlob).mockReturnValue(
      new Blob([], { type: "image/png" }),
    );
    const cancel = vi.fn();
    vi.stubGlobal(
      "Image",
      class extends EventTarget {
        src = "";
        removeAttribute = cancel;
      },
    );
    const image = document.createElement("img");
    image.src = "blob:stalled";
    Object.defineProperty(image, "complete", { value: false });
    const raster = new ExportRaster().fromImage(image, board.items[0]!);
    await vi.advanceTimersByTimeAsync(3000);
    await expect(raster).resolves.toBeNull();
    expect(cancel).toHaveBeenCalledWith("src");
  });

  it("omits invisible group outlines and labels, but keeps invisible card text", async () => {
    const invisible = { border: "invisible" };
    const card = {
      ...board.items[0]!,
      styleAttributes: invisible,
      truncated: false,
      text: "Keep body",
    };
    const tree = await svg([], true, {
      ...board,
      edges: [],
      frames: [],
      items: [
        card,
        {
          ...card,
          id: "folded",
          type: "group",
          collapsed: true,
          label: "Folded",
        },
        { ...card, id: "open", type: "group", label: "Open" },
      ],
    });
    expect(tree.querySelector("rect,ellipse,polygon,path,image")).toBeNull();
    expect(tree.documentElement.textContent).toBe("Keep body");
  });

  it("replaces implicit embed previews without exporting their text, hrefs or pixels", async () => {
    element.innerHTML = `<div class="canvas-node" data-node-id="card"><div class="canvas-node-text"><p>Public text <span class="canvas-embed"><a href="https://other.invalid/private">Secret title</a><img alt="Secret image" src="data:image/png;base64,abc"></span></p></div></div>`;
    const image = element.querySelector("img")!;
    Object.defineProperties(image, {
      complete: { value: true },
      naturalWidth: { value: 40 },
      naturalHeight: { value: 30 },
    });
    const drawImage = vi.fn();
    vi.spyOn(HTMLCanvasElement.prototype, "getContext").mockReturnValue({
      drawImage,
    } as unknown as CanvasRenderingContext2D);
    vi.spyOn(HTMLCanvasElement.prototype, "toDataURL").mockReturnValue(
      "data:image/png;base64,abc",
    );
    const tree = await svg([], true, {
      ...board,
      edges: [],
      frames: [],
      items: [
        { ...board.items[0]!, width: 400, height: 190, truncated: false },
        {
          ...board.items[0]!,
          id: "raw-fallback",
          width: 400,
          height: 190,
          truncated: false,
          text: "Another ![[private.canvas#node]]",
        },
      ],
    });
    expect(tree.documentElement.textContent).toBe(
      "Public text [Embed]Another [Embed]",
    );
    expect(tree.querySelector("[href],[src],image")).toBeNull();
    expect(drawImage).not.toHaveBeenCalled();
  });

  it("scales down the PNG target before allocating the canvas", async () => {
    const big = {
      ...board,
      frames: [],
      edges: [],
      items: [{ ...board.items[0]!, width: 24_000, height: 12_000 }],
    };
    const drawImage = vi.fn();
    vi.spyOn(HTMLCanvasElement.prototype, "getContext").mockReturnValue({
      drawImage,
    } as unknown as CanvasRenderingContext2D);
    const size = vi.fn();
    vi.spyOn(HTMLCanvasElement.prototype, "toBlob").mockImplementation(
      function (this: HTMLCanvasElement, done) {
        size(this.width, this.height);
        done(new Blob([], { type: "image/png" }));
      },
    );
    vi.stubGlobal(
      "Image",
      class extends EventTarget {
        set src(_value: string) {
          queueMicrotask(() => this.dispatchEvent(new Event("load")));
        }
      },
    );
    await exportBoard(big, element, new Set(), "png", true);
    const [width, height] = size.mock.calls[0]!;
    expect(Math.max(width, height)).toBeLessThanOrEqual(8192);
    expect(width * height).toBeLessThanOrEqual(16_000_000);
    expect(width / height).toBeCloseTo(2, 1);
    expect(HTMLAnchorElement.prototype.click).toHaveBeenCalledOnce();
  });
});
