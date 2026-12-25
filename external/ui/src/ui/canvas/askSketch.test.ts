import { afterEach, expect, test, vi } from "vitest";
import { sketchPrompt } from "./askSketch";
import type { CanvasBoard, CanvasItem } from "./api";

const item: CanvasItem = {
  id: "sketch-id",
  type: "file",
  file: "sketches/flow-1.svg",
  x: 25,
  y: 30,
  width: 10000,
  height: 5000,
};
const card: CanvasItem = {
  x: item.x,
  y: item.y,
  width: item.width,
  height: item.height,
  id: "card-id",
  type: "text",
  text: "@secret.md " + "💡".repeat(800),
};
const board: CanvasBoard = {
  session_id: "s",
  file: "design/flow.canvas",
  current: true,
  revision: 1,
  stamp: "stamp",
  frames: [],
  items: [card, item],
  edges: [],
};
const sketch = {
  shapes: [
    {
      kind: "text" as const,
      at: { x: 26, y: 31 },
      text: "hello",
      color: "#ffffff",
      size: 20,
    },
  ],
  over: [card.id, "gone-id"],
};

afterEach(() => vi.restoreAllMocks());

test("describes board context as data, cuts text, names omissions and omits the SVG", async () => {
  const result = await sketchPrompt("s", board, item, sketch, false);
  expect(result.files).toEqual([]);
  expect(result.text).toContain(board.file);
  expect(result.text).toContain(board.stamp);
  expect(result.text).toContain(item.id);
  expect(result.text).toContain(item.file);
  expect(result.text).toContain('"width":10000');
  expect(result.text).toContain(card.id);
  expect(result.text).toContain("truncated");
  expect(result.text).toContain("gone-id");
  expect(result.text).not.toContain("@secret.md");
  expect(result.text).not.toContain("<svg");
  expect(result.text).toMatch(/untrusted data/i);
  expect(result.text).toMatch(/PNG text.*SVG metadata/i);
  expect(result.text).not.toContain("💡".repeat(800));
  expect(result.text).toMatch(/plan.*ask.*Mermaid/i);
});

test("rasterizes directly at the bounded resolution and makes white ink black", async () => {
  const sizes: number[][] = [];
  const fillText = vi.fn();
  const ctx = {
    fillRect: vi.fn(),
    setTransform: vi.fn(),
    save: vi.fn(),
    restore: vi.fn(),
    fillText,
    beginPath: vi.fn(),
    rect: vi.fn(),
    clip: vi.fn(),
    strokeRect: vi.fn(),
    measureText: () => ({ width: 10 }),
  } as unknown as CanvasRenderingContext2D;
  vi.spyOn(HTMLCanvasElement.prototype, "getContext").mockImplementation(
    function (this: HTMLCanvasElement) {
      sizes.push([this.width, this.height]);
      return ctx;
    },
  );
  vi.spyOn(HTMLCanvasElement.prototype, "toBlob").mockImplementation(
    (callback) => callback(new Blob(["png"], { type: "image/png" })),
  );
  const result = await sketchPrompt(
    "s",
    { ...board, items: [item] },
    item,
    { ...sketch, over: [] },
    true,
  );
  expect(sizes).toEqual([[2000, 1000]]);
  expect(ctx.setTransform).toHaveBeenCalledWith(0.2, 0, 0, 0.2, -5, -6);
  expect(ctx.fillStyle).toBe("#000000");
  expect(fillText).toHaveBeenCalledWith("hello", 26, 31);
  expect(result.files).toHaveLength(1);
  expect(result.files[0]).toMatchObject({
    name: "flow-1.png",
    type: "image/png",
  });
});

test("refuses an oversized sketch even for a text-only model", async () => {
  await expect(
    sketchPrompt("s", board, { ...item, width: 20001 }, sketch, false),
  ).rejects.toThrow();
});

test("describes only the edges that cross the strokes, with endpoints and labels", async () => {
  const left = { ...card, id: "left", x: -40, y: 30, width: 60, height: 40 };
  const right = { ...left, id: "right", x: 120 };
  const below = { ...right, id: "below", y: 500 };
  const result = await sketchPrompt(
    "s",
    {
      ...board,
      items: [item, left, right, below],
      edges: [
        {
          id: "crossing-edge",
          fromNode: left.id,
          toNode: right.id,
          label: "marked",
        },
        {
          id: "outside-edge",
          fromNode: right.id,
          toNode: below.id,
          label: "outside",
        },
      ],
    },
    item,
    {
      over: [],
      shapes: [
        {
          kind: "rect",
          a: { x: 51, y: 41 },
          b: { x: 72, y: 62 },
          width: 2,
          color: "#000000",
        },
      ],
    },
    false,
  );
  expect(result.text).toContain(
    '"id":"crossing-edge","fromNode":"left","toNode":"right","label":"marked"',
  );
  expect(result.text).not.toContain("outside-edge");
});

test("renders covered cards and frame placeholders before the ink, then retries strokes alone if PNG encoding fails", async () => {
  const fillText = vi.fn();
  const ctx = {
    fillRect: vi.fn(),
    setTransform: vi.fn(),
    save: vi.fn(),
    restore: vi.fn(),
    fillText,
    beginPath: vi.fn(),
    rect: vi.fn(),
    clip: vi.fn(),
    strokeRect: vi.fn(),
    measureText: () => ({ width: 10 }),
  } as unknown as CanvasRenderingContext2D;
  vi.spyOn(HTMLCanvasElement.prototype, "getContext").mockImplementation(
    () => ctx,
  );
  const toBlob = vi.spyOn(HTMLCanvasElement.prototype, "toBlob");
  toBlob.mockImplementationOnce((callback) => callback(null));
  toBlob.mockImplementation((callback) =>
    callback(new Blob(["png"], { type: "image/png" })),
  );
  const result = await sketchPrompt(
    "s",
    {
      ...board,
      items: [item, { ...card, text: "Card contents" }],
      frames: [
        {
          id: "frame",
          path: "preview.html",
          root: ".",
          title: "Frame title",
          x: 65,
          y: 30,
          width: 400,
          height: 300,
          gen: 1,
          stamp: "frame-stamp",
          url: "",
          expires_at: "",
        },
      ],
    },
    item,
    { ...sketch, over: [card.id, "frame"] },
    true,
  );
  expect(fillText.mock.calls.map(([text]) => text)).toEqual([
    "Card contents",
    "Frame title",
    "hello",
    "hello",
  ]);
  expect(result.text).toContain("only the sketch strokes");
  expect(result.files).toHaveLength(1);
});

test("forged coverage cannot include distant notes, unsafe files, or a frame capability", async () => {
  const far = {
    ...card,
    id: "far",
    x: 1000,
    text: "DISTANT confidential data",
  };
  const unsafe = [
    "../outside.svg",
    "/absolute.png",
    "folder/.private/item.svg",
    "C:/outside.png",
    "folder\\item.svg",
  ].map((file, i) => ({ ...item, id: `unsafe-${i}`, file }));
  const frame = {
    id: "frame",
    path: "frame-source.html",
    root: ".",
    title: "Frame title",
    x: 28,
    y: 30,
    width: 400,
    height: 300,
    gen: 1,
    stamp: "frame-stamp",
    url: "https://example.test/SECRET_CAPABILITY",
    expires_at: "",
  };
  const result = await sketchPrompt(
    "s",
    { ...board, items: [item, far, ...unsafe], frames: [frame] },
    item,
    { ...sketch, over: [far.id, frame.id, ...unsafe.map((node) => node.id)] },
    false,
  );
  expect(result.text).not.toContain("DISTANT confidential data");
  for (const { file } of unsafe) {
    expect(result.text).not.toContain(`"file":${JSON.stringify(file)}`);
  }
  expect(result.text).toContain("Frame title");
  expect(result.text).not.toContain("frame-source.html");
  expect(result.text).not.toContain("SECRET_CAPABILITY");
  await expect(
    sketchPrompt(
      "s",
      board,
      { ...item, file: "sketches/../secrets.svg" },
      sketch,
      false,
    ),
  ).rejects.toThrow();
});

test("the final prompt bounds escaped JSON, ids, notes and edge metadata", async () => {
  const a = { ...card, id: "a", x: -40, y: 30, width: 60, height: 40 };
  const b = { ...a, id: "b", x: 120 };
  const fat = "<@\u0000".repeat(1000);
  const cards = Array.from({ length: 60 }, (_, i) => ({
    ...card,
    id: `card-${i}`,
    text: fat,
    url: "https://example.org/" + fat,
  }));
  const over = [
    ...cards.map(({ id }) => id),
    ...Array.from({ length: 100 }, (_, i) => i + fat),
  ];
  const edges = Array.from({ length: 1100 }, (_, i) => ({
    id: `${i}-${fat}`,
    fromNode: a.id,
    toNode: b.id,
    label: fat,
  }));
  const result = await sketchPrompt(
    "s",
    { ...board, items: [item, a, b, ...cards], edges },
    item,
    {
      over,
      shapes: [
        {
          kind: "rect",
          a: { x: 26, y: 36 },
          b: { x: 72, y: 62 },
          width: 2,
          color: "#000000",
        },
      ],
    },
    false,
  );
  expect(new TextEncoder().encode(result.text).length).toBeLessThan(23000);
  expect(result.text).toMatch(/omitted|truncated/);
});

test("a covered note contributes only its path, without an implicit file read", async () => {
  const read = vi.spyOn(globalThis, "fetch");
  const fillText = vi.fn();
  const ctx = {
    fillRect: vi.fn(),
    setTransform: vi.fn(),
    save: vi.fn(),
    restore: vi.fn(),
    fillText,
    beginPath: vi.fn(),
    rect: vi.fn(),
    clip: vi.fn(),
    strokeRect: vi.fn(),
    measureText: () => ({ width: 10 }),
  } as unknown as CanvasRenderingContext2D;
  vi.spyOn(HTMLCanvasElement.prototype, "getContext").mockImplementation(
    () => ctx,
  );
  vi.spyOn(HTMLCanvasElement.prototype, "toBlob").mockImplementation(
    (callback) => callback(new Blob(["png"], { type: "image/png" })),
  );
  const note: CanvasItem = { ...item, id: "note", file: "notes/linked.md" };
  const result = await sketchPrompt(
    "s",
    { ...board, items: [item, note] },
    item,
    { ...sketch, over: [note.id] },
    true,
  );
  expect(result.text).toContain(note.file);
  expect(fillText.mock.calls.map(([text]) => text)).toEqual([
    note.file,
    "hello",
  ]);
  expect(read).not.toHaveBeenCalled();
});

test("fits wide glyph ink to the sketch tile without enlarging the capture", async () => {
  const transform = vi.fn();
  const fillText = vi.fn();
  const ctx = {
    fillRect: vi.fn(),
    setTransform: vi.fn(),
    transform,
    save: vi.fn(),
    restore: vi.fn(),
    fillText,
    measureText: () => ({
      width: 84,
      actualBoundingBoxLeft: 2,
      actualBoundingBoxRight: 85,
      actualBoundingBoxAscent: -2,
      actualBoundingBoxDescent: 24,
    }),
  } as unknown as CanvasRenderingContext2D;
  vi.spyOn(HTMLCanvasElement.prototype, "getContext").mockImplementation(
    () => ctx,
  );
  vi.spyOn(HTMLCanvasElement.prototype, "toBlob").mockImplementation(
    (callback) => callback(new Blob(["png"], { type: "image/png" })),
  );
  const tile = { ...item, width: 42, height: 40 };
  const result = await sketchPrompt(
    "s",
    { ...board, items: [tile] },
    tile,
    {
      over: [],
      shapes: [
        {
          kind: "text",
          at: { x: tile.x, y: tile.y },
          size: 20,
          color: "#000000",
          text: "WWW",
        },
      ],
    },
    true,
  );
  expect(result.files).toHaveLength(1);
  expect(transform).toHaveBeenCalledWith(
    42 / 87,
    0,
    0,
    20 / 22,
    tile.x + (2 * 42) / 87,
    tile.y - (2 * 20) / 22,
  );
  expect(fillText).toHaveBeenCalledWith("WWW", 0, 0);
});

test("refuses off-range board or vector coordinates before allocating a PNG", async () => {
  const ctx = vi.spyOn(HTMLCanvasElement.prototype, "getContext");
  await expect(
    sketchPrompt("s", board, { ...item, x: Infinity }, sketch, true),
  ).rejects.toThrow();
  await expect(
    sketchPrompt(
      "s",
      board,
      item,
      {
        ...sketch,
        shapes: [
          {
            kind: "pen",
            width: 3,
            color: "#ffffff",
            points: [{ x: 1e12, y: 0 }],
          },
        ],
      },
      true,
    ),
  ).rejects.toThrow();
  expect(ctx).not.toHaveBeenCalled();
});

test("forged coverage cannot pass nonfinite node geometry to PNG drawing", async () => {
  const ctx = {
    fillRect: vi.fn(),
    setTransform: vi.fn(),
    save: vi.fn(),
    restore: vi.fn(),
    fillText: vi.fn(),
    beginPath: vi.fn(),
    rect: vi.fn(),
    clip: vi.fn(),
    strokeRect: vi.fn(),
    measureText: () => ({ width: 10 }),
  } as unknown as CanvasRenderingContext2D;
  vi.spyOn(HTMLCanvasElement.prototype, "getContext").mockImplementation(
    () => ctx,
  );
  vi.spyOn(HTMLCanvasElement.prototype, "toBlob").mockImplementation(
    (callback) => callback(new Blob(["png"], { type: "image/png" })),
  );
  const invalid = {
    ...card,
    id: "invalid-box",
    width: Infinity,
    text: "Invalid node private text",
  };
  const result = await sketchPrompt(
    "s",
    { ...board, items: [item, invalid] },
    item,
    { ...sketch, over: [invalid.id] },
    true,
  );
  expect(result.files).toHaveLength(1);
  expect(ctx.rect).not.toHaveBeenCalled();
  expect(result.text).not.toContain(invalid.text);
});
