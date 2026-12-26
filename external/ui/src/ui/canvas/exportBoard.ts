import type { CanvasBoard, CanvasItem } from "./api";
import { boundsOf, type Rect } from "./camera";
import {
  canvasColor,
  drawOrder,
  edgeShape,
  isImageFile,
  safeLinkUrl,
} from "./jsonCanvas";
import { ExportRaster, loadExportImage, pixelSize } from "./exportBoardRaster";
import {
  serializeSvg,
  sketchSvg,
  solidColor,
  svgNode,
  svgRoot,
} from "./exportBoardSvg";

const MAX_ITEMS = 1000;
const MAX_EDGES = 2000;
const MAX_DRAWING_PARTS = 8192;
const MAX_TEXT = 4096;
const EMBED_SELECTOR = ".canvas-embed";
const EMBED_PLACEHOLDER = "[Embed]";
const MAX_COORDINATE = 1_000_000_000;

function validBox(box: Rect): boolean {
  return (
    [box.x, box.y, box.width, box.height].every(
      (n) => Number.isFinite(n) && Math.abs(n) <= MAX_COORDINATE,
    ) &&
    box.width > 0 &&
    box.height > 0
  );
}

function theme(element: HTMLElement) {
  const css = getComputedStyle(element);
  const background = solidColor(css.getPropertyValue("--bg"), "#20242c");
  const board = solidColor(css.backgroundColor, background);
  return {
    background,
    board:
      board === "transparent" || board === "rgba(0, 0, 0, 0)"
        ? background
        : board,
    text: solidColor(css.getPropertyValue("--text"), "#eef0f4"),
  };
}

type Theme = ReturnType<typeof theme>;

function nodeColor(color: string | undefined, fallback: string) {
  return solidColor(canvasColor(color), fallback);
}

function boxNode(
  box: Rect,
  fill: string,
  attrs: Record<string, number | string> = {},
) {
  return svgNode("rect", {
    x: box.x,
    y: box.y,
    width: box.width,
    height: box.height,
    fill,
    ...attrs,
  });
}

function imageNode(box: Rect, href: string, fit = "xMidYMid meet") {
  return svgNode("image", {
    x: box.x,
    y: box.y,
    width: box.width,
    height: box.height,
    href,
    preserveAspectRatio: fit,
  });
}

function markdownText(input: string): string {
  return input
    .slice(0, MAX_TEXT + 1)
    .replace(/!\[\[[^\n]*?(?:\]\]|$)/gm, EMBED_PLACEHOLDER)
    .replace(/^ {0,3}(?:[#>*+-]+|\d+\.) +/gm, "")
    .replace(/!?\[([^\]\n]*)\]\([^\n)]*\)/g, "$1")
    .replace(/<(https?:\/\/[^<>\n]+)>/g, "$1")
    .replace(/[*_`~]/g, "");
}

function shownText(
  content: Element | null | undefined,
  fallback: string,
): string {
  if (!content) return markdownText(fallback);
  // Only collect text nodes, not HTML, source toggles or code for a figure
  // that has already rendered to a picture.
  const walker = document.createTreeWalker(
    content,
    NodeFilter.SHOW_ELEMENT | NodeFilter.SHOW_TEXT,
    {
      acceptNode(node) {
        if (node.parentElement?.closest(EMBED_SELECTOR))
          return NodeFilter.FILTER_REJECT;
        return node instanceof Element &&
          node.matches(
            "script,style,svg,iframe,button,.md-figure,.md-remote-media",
          )
          ? NodeFilter.FILTER_REJECT
          : NodeFilter.FILTER_ACCEPT;
      },
    },
  );
  let result = "";
  for (let i = 0; i < MAX_TEXT && result.length <= MAX_TEXT; i++) {
    const node = walker.nextNode();
    if (!node) break;
    if (node instanceof Element && node.matches(EMBED_SELECTOR))
      result += EMBED_PLACEHOLDER;
    else if (
      node instanceof Element &&
      node.matches("p,li,pre,br,h1,h2,h3,h4,h5,h6,blockquote")
    )
      result += "\n";
    else if (node.nodeType === Node.TEXT_NODE)
      result += node.textContent?.slice(0, MAX_TEXT + 1 - result.length) ?? "";
  }
  return result.trim();
}

function textLines(
  text: string,
  columns: number,
  rows: number,
  truncated: boolean,
): string[] {
  const lines: string[] = [];
  const normalized = text.slice(0, MAX_TEXT).replace(/\r\n?/g, "\n");
  let cut = truncated || text.length > MAX_TEXT;
  paragraphs: for (const paragraph of normalized.split("\n")) {
    let chars = Array.from(paragraph.trim().replace(/\s+/g, " "));
    while (chars.length > columns) {
      if (lines.length === rows) {
        cut = true;
        break paragraphs;
      }
      const split = chars.slice(0, columns + 1).lastIndexOf(" ");
      const n = split > 0 ? split : columns;
      lines.push(chars.slice(0, n).join(""));
      chars = chars.slice(n + (split > 0 ? 1 : 0));
    }
    if (lines.length === rows) {
      cut = true;
      break;
    }
    lines.push(chars.join(""));
  }
  if (cut)
    lines[lines.length - 1] =
      Array.from(lines.at(-1) || "")
        .slice(0, columns - 1)
        .join("")
        .trimEnd() + "…";
  return lines;
}

function drawText(
  parent: Element,
  box: Rect,
  text: string,
  color: string,
  truncated = false,
  size = 14,
) {
  const columns = Math.min(256, Math.floor(box.width / (size * 0.53)));
  const step = size + 4;
  const rows = Math.min(30, Math.floor(box.height / step));
  if (columns <= 0 || rows <= 0) return;
  for (const [i, line] of textLines(text, columns, rows, truncated).entries()) {
    const estimatedWidth = Array.from(line).reduce(
      (width, char) =>
        width + (char.codePointAt(0)! > 0x02ff ? size : size * 0.7),
      0,
    );
    const fitting =
      estimatedWidth > box.width
        ? { textLength: box.width, lengthAdjust: "spacingAndGlyphs" }
        : {};
    parent.append(
      svgNode(
        "text",
        {
          x: box.x,
          y: box.y + size + i * step,
          fill: color,
          "font-family": "sans-serif",
          "font-size": size,
          ...fitting,
        },
        line,
      ),
    );
  }
}

function bodyBox(box: Rect): Rect {
  return {
    x: box.x + 12,
    y: box.y + 10,
    width: box.width - 24,
    height: box.height - 20,
  };
}

function dash(path?: string): Record<string, string> {
  if (path === "long-dashed") return { "stroke-dasharray": "12 6" };
  if (path === "short-dashed") return { "stroke-dasharray": "5 4" };
  if (path === "dashed") return { "stroke-dasharray": "8 5" };
  if (path === "dotted") return { "stroke-dasharray": "1 5" };
  return {};
}

function card(parent: Element, item: CanvasItem, colors: Theme) {
  const attrs = {
    stroke: nodeColor(item.color, colors.text),
    "stroke-opacity": item.color ? 1 : 0.3,
    ...dash(item.styleAttributes?.border),
  };
  if (item.styleAttributes?.border === "invisible") return;
  if (item.type === "group") {
    parent.append(
      boxNode(item, attrs.stroke, { ...attrs, "fill-opacity": 0.08, rx: 10 }),
    );
    return;
  }
  const { x, y, width: w, height: h } = item;
  const fill = colors.background;
  switch (item.styleAttributes?.shape) {
    case "pill":
      parent.append(boxNode(item, fill, { ...attrs, rx: Math.min(w, h) / 2 }));
      return;
    case "parallelogram":
      parent.append(
        svgNode("polygon", {
          points: `${x + 0.16 * w},${y} ${x + w},${y} ${x + 0.84 * w},${y + h} ${x},${y + h}`,
          fill,
          ...attrs,
        }),
      );
      return;
    case "predefined-process":
      parent.append(
        boxNode(item, fill, attrs),
        svgNode("path", {
          d: `M ${x + 0.1 * w} ${y} v ${h} M ${x + 0.9 * w} ${y} v ${h}`,
          fill: "none",
          ...attrs,
        }),
      );
      return;
    case "document":
      parent.append(
        svgNode("path", {
          d: `M ${x} ${y} h ${w} v ${0.8 * h} C ${x + w / 2} ${y + 0.6 * h}, ${x + w / 2} ${y + 1.15 * h}, ${x} ${y + 0.95 * h} Z`,
          fill,
          ...attrs,
        }),
      );
      return;
    case "database": {
      const cap = h * 0.12;
      parent.append(
        svgNode("path", {
          d: `M ${x} ${y + cap} a ${w / 2} ${cap} 0 0 1 ${w} 0 v ${h - 2 * cap} a ${w / 2} ${cap} 0 0 1 ${-w} 0 Z`,
          fill,
          ...attrs,
        }),
        svgNode("path", {
          d: `M ${x} ${y + cap} a ${w / 2} ${cap} 0 0 0 ${w} 0`,
          fill: "none",
          ...attrs,
        }),
      );
      return;
    }
    case "circle":
      parent.append(
        svgNode("ellipse", {
          cx: x + w / 2,
          cy: y + h / 2,
          rx: w / 2,
          ry: h / 2,
          fill,
          ...attrs,
        }),
      );
      return;
    case "diamond":
      parent.append(
        svgNode("polygon", {
          points: `${x + w / 2},${y} ${x + w},${y + h / 2} ${x + w / 2},${y + h} ${x},${y + h / 2}`,
          fill,
          ...attrs,
        }),
      );
      return;
    default:
      parent.append(boxNode(item, fill, { ...attrs, rx: 8 }));
  }
}

function within(child: Rect, group: Rect) {
  return (
    child.x >= group.x &&
    child.y >= group.y &&
    child.x + child.width <= group.x + group.width &&
    child.y + child.height <= group.y + group.height
  );
}

function scanNodes(element: HTMLElement, ids: ReadonlySet<string>) {
  const cards = new Map<string, Element>();
  const shapes = new Map<string, Element[]>();
  let parts = 0;
  for (const node of element.querySelectorAll(
    ".canvas-node[data-node-id],.canvas-group[data-node-id],.canvas-draw-layer [data-node-id]",
  )) {
    const id = node.getAttribute("data-node-id")!;
    if (!ids.has(id) || node.closest(EMBED_SELECTOR)) continue;
    if (
      node.classList.contains("canvas-node") ||
      node.classList.contains("canvas-group")
    )
      cards.set(id, node);
    else if (parts++ < MAX_DRAWING_PARTS) {
      const list = shapes.get(id) ?? [];
      list.push(node);
      shapes.set(id, list);
    }
  }
  return { cards, shapes };
}

function linkText(value?: string): string {
  const safe = value && value.length <= 16_384 ? safeLinkUrl(value) : undefined;
  if (!safe) return "[Link]";
  const url = new URL(safe);
  return url.origin + url.pathname;
}

async function itemBody(
  tree: Element,
  item: CanvasItem,
  node: Element | undefined,
  raster: ExportRaster,
  colors: Theme,
) {
  const textBox = bodyBox(item);
  const image = node?.querySelector<HTMLImageElement>(
    `img.canvas-node-image:not(${EMBED_SELECTOR} *)`,
  );
  if (item.type === "link") {
    drawText(tree, textBox, linkText(item.url), colors.text, item.truncated);
    return;
  }
  if (item.type === "file" && (image || isImageFile(item.file || ""))) {
    const png = image && (await raster.fromImage(image, item));
    if (png) tree.append(imageNode(item, png));
    else drawText(tree, textBox, item.file || "", colors.text, item.truncated);
    return;
  }
  const content = node?.querySelector(".canvas-node-text");
  const media = Array.from(
    content?.querySelectorAll<HTMLImageElement>(
      `img:not(${EMBED_SELECTOR} *)`,
    ) ?? [],
  ).slice(0, 8);
  const text = shownText(content, item.text || item.file || "");
  if (!media.length || textBox.width <= 0 || textBox.height <= 0) {
    drawText(tree, textBox, text, colors.text, item.truncated);
    return;
  }
  const textHeight = text
    ? Math.min(
        textBox.height / 2,
        18 *
          Math.max(
            1,
            Math.ceil(
              text.length / Math.max(1, Math.floor(textBox.width / 14)),
            ),
          ),
      )
    : 0;
  if (text)
    drawText(
      tree,
      { ...textBox, height: textHeight },
      text,
      colors.text,
      item.truncated,
    );
  const height = (textBox.height - textHeight) / media.length;
  for (const [i, img] of media.entries()) {
    const box = { ...textBox, y: textBox.y + textHeight + i * height, height };
    const png = await raster.fromImage(img, box);
    if (png) tree.append(imageNode(box, png));
    else {
      tree.append(boxNode(box, colors.text, { "fill-opacity": 0.1, rx: 4 }));
      drawText(tree, box, img.alt || "[Image]", colors.text);
    }
  }
}

async function rasterPng(
  tree: Element,
  width: number,
  height: number,
): Promise<Blob> {
  const source = URL.createObjectURL(
    new Blob([serializeSvg(tree)], { type: "image/svg+xml" }),
  );
  const canvas = document.createElement("canvas");
  try {
    const image = await loadExportImage(source);
    canvas.width = width;
    canvas.height = height;
    const context = canvas.getContext("2d");
    if (!context) throw new Error("Canvas export is unavailable");
    context.drawImage(image, 0, 0, width, height);
    return await new Promise<Blob>((resolve, reject) =>
      canvas.toBlob((blob) => {
        if (blob) resolve(blob);
        else reject(new Error("Canvas export could not be encoded"));
      }, "image/png"),
    );
  } finally {
    URL.revokeObjectURL(source);
    canvas.width = canvas.height = 0;
  }
}

function download(blob: Blob, file: string, format: string) {
  const url = URL.createObjectURL(blob);
  const revoke = URL.revokeObjectURL.bind(URL);
  const link = document.createElement("a");
  link.href = url;
  const name =
    file
      .split(/[\\/]/)
      .at(-1)
      ?.replace(/\.canvas$/i, "")
      .slice(0, 160)
      .replace(/[^\p{L}\p{N}_. -]/gu, "_") || "canvas";
  link.download = `${name}.${format}`;
  document.body.append(link);
  try {
    link.click();
  } finally {
    link.remove();
    setTimeout(() => revoke(url), 1000);
  }
}

export async function exportBoard(
  board: CanvasBoard,
  element: HTMLElement,
  selection: ReadonlySet<string>,
  format: "svg" | "png",
  transparent: boolean,
): Promise<void> {
  if (
    board.items.length + board.frames.length > MAX_ITEMS ||
    board.edges.length > MAX_EDGES
  )
    throw new Error("Board is too large to export");
  const byRank = (a: { rank?: number }, b: { rank?: number }) =>
    (a.rank ?? 0) - (b.rank ?? 0);
  const items = drawOrder(board.items.filter(validBox).sort(byRank));
  const frames = board.frames.filter(validBox).sort(byRank);
  const groups = selection.size
    ? items.filter(
        (item) =>
          item.type === "group" && !item.collapsed && selection.has(item.id),
      )
    : [];
  const includes = (node: Rect & { id: string }) =>
    !selection.size ||
    selection.has(node.id) ||
    groups.some((group) => within(node, group));
  const selectedItems = items.filter(includes);
  const selectedFrames = frames.filter(includes);
  const visible = new Map([...items, ...frames].map((node) => [node.id, node]));
  const rects = new Map(
    [...selectedItems, ...selectedFrames].map((node) => [node.id, node]),
  );
  const bounds: Rect[] = [...rects.values()];
  const edges = board.edges.flatMap((edge) => {
    const shape = edgeShape(edge, selection.has(edge.id) ? visible : rects, 1);
    if (!shape) return [];
    for (const point of shape.controls)
      bounds.push({ ...point, width: 0, height: 0 });
    if (edge.label)
      bounds.push({
        x: shape.mid.x - 110,
        y: shape.mid.y - 12,
        width: 220,
        height: 24,
      });
    return [{ edge, shape }];
  });
  const world = boundsOf(bounds) ?? { x: 0, y: 0, width: 1, height: 1 };
  const box = {
    x: world.x - 24,
    y: world.y - 24,
    width: world.width + 48,
    height: world.height + 48,
  };
  const { width, height } = pixelSize(box.width, box.height);
  const tree = svgRoot(box, width, height);
  const colors = theme(element);
  const raster = new ExportRaster();
  const dom = scanNodes(element, new Set(selectedItems.map((item) => item.id)));
  if (!transparent) tree.append(boxNode(box, colors.board));
  const defs = svgNode("defs");
  tree.append(defs);
  for (const item of selectedItems) {
    if (item.type !== "group") continue;
    if (item.styleAttributes?.border === "invisible") continue;
    card(tree, item, colors);
    const background = dom.cards
      .get(item.id)
      ?.querySelector<HTMLElement>(".canvas-group-background");
    const source = background?.style.backgroundImage.match(
      /^url\(["']?(.*?)["']?\)$/,
    )?.[1];
    const png =
      source && !item.collapsed && (await raster.fromBackground(source, item));
    if (png) {
      if (item.backgroundStyle === "repeat") {
        const id = `tile-${defs.childElementCount}`;
        const tile = {
          x: 0,
          y: 0,
          width: Math.min(item.width, png.width),
          height: Math.min(item.height, png.height),
        };
        const pattern = svgNode("pattern", {
          id,
          width: tile.width,
          height: tile.height,
          patternUnits: "userSpaceOnUse",
        });
        pattern.append(imageNode(tile, png.href));
        defs.append(pattern);
        tree.append(boxNode(item, `url(#${id})`));
      } else
        tree.append(
          imageNode(
            item,
            png.href,
            item.backgroundStyle !== "ratio" ? "xMidYMid slice" : undefined,
          ),
        );
    } else if (item.background && !item.collapsed)
      drawText(tree, bodyBox(item), item.background, colors.text);
    drawText(
      tree,
      item.collapsed
        ? bodyBox(item)
        : { x: item.x + 4, y: item.y - 19, width: item.width, height: 18 },
      item.label || "",
      colors.text,
      item.truncated,
      12,
    );
  }
  for (const { edge, shape } of edges) {
    const stroke = nodeColor(edge.color, colors.text);
    tree.append(
      svgNode("path", {
        d: shape.d,
        fill: "none",
        stroke,
        "stroke-width": 2,
        "stroke-opacity": edge.color ? 1 : 0.5,
        "stroke-linecap": "round",
        ...dash(edge.styleAttributes?.path),
      }),
    );
    if (shape.arrowheads) {
      const outline = { stroke, "stroke-width": 1.5 };
      for (const arrow of shape.arrowheads) {
        if (arrow.kind === "line") {
          tree.append(
            svgNode("polyline", {
              points: arrow.points,
              fill: "none",
              ...outline,
            }),
          );
          continue;
        }
        const paint = arrow.outline
          ? { fill: colors.background, ...outline }
          : { fill: stroke };
        if (arrow.kind === "circle") {
          tree.append(
            svgNode("circle", {
              cx: arrow.cx,
              cy: arrow.cy,
              r: arrow.r,
              ...paint,
            }),
          );
        } else
          tree.append(svgNode("polygon", { points: arrow.points, ...paint }));
      }
    } else {
      for (const points of shape.arrows)
        tree.append(svgNode("polygon", { points, fill: stroke }));
    }
  }
  for (const item of selectedItems) {
    if (item.type === "group" || item.sketch) continue;
    card(tree, item, colors);
    await itemBody(tree, item, dom.cards.get(item.id), raster, colors);
  }
  for (const frame of selectedFrames) {
    tree.append(
      boxNode(frame, colors.background, {
        stroke: colors.text,
        "stroke-opacity": 0.45,
        rx: 8,
      }),
    );
    drawText(
      tree,
      bodyBox(frame),
      frame.title && frame.title !== frame.path
        ? `${frame.title}\n${frame.path}`
        : frame.path,
      colors.text,
    );
  }
  for (const { edge, shape } of edges) {
    if (!edge.label) continue;
    const labelBox = {
      x: shape.mid.x - 110,
      y: shape.mid.y - 8,
      width: 220,
      height: 16,
    };
    drawText(tree, labelBox, edge.label, colors.text, edge.truncated, 12);
  }
  for (const item of selectedItems) {
    if (!item.sketch) continue;
    const shapes = dom.shapes.get(item.id);
    const svg = shapes && sketchSvg(item, shapes);
    const png = svg && (await raster.fromSketch(svg, item));
    if (png) tree.append(imageNode(item, png));
    else {
      tree.append(
        boxNode(item, colors.background, { "fill-opacity": 0.5, rx: 8 }),
      );
      drawText(tree, bodyBox(item), item.file || "[Sketch]", colors.text);
    }
  }
  if (!defs.childElementCount) defs.remove();
  const blob =
    format === "png"
      ? await rasterPng(tree, width, height)
      : new Blob([serializeSvg(tree)], { type: "image/svg+xml" });
  download(blob, board.file, format);
}
