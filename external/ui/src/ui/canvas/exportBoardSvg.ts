import type { Rect } from "./camera";
import { pixelSize } from "./exportBoardRaster";

const svgNamespace = "http://www.w3.org/2000/svg";
type Tag =
  | "svg"
  | "defs"
  | "pattern"
  | "g"
  | "rect"
  | "ellipse"
  | "circle"
  | "path"
  | "polygon"
  | "polyline"
  | "text"
  | "image";

export function svgNode(
  tag: Tag,
  attrs: Record<string, number | string> = {},
  text?: string,
) {
  const node = document.createElementNS(svgNamespace, tag);
  for (const [key, value] of Object.entries(attrs))
    node.setAttribute(key, String(value));
  if (text !== undefined) node.textContent = cleanText(text);
  return node;
}

export function cleanText(text: string): string {
  // XML 1.0 disallows control characters, lone surrogates, and U+FFFE/FFFF.
  return text.replace(
    /[^\u0009\u000a\u000d\u0020-\ud7ff\ue000-\ufffd\u{10000}-\u{10ffff}]/gu,
    "\ufffd",
  );
}

export function svgRoot(box: Rect, width: number, height: number) {
  return svgNode("svg", {
    width,
    height,
    viewBox: `${box.x} ${box.y} ${box.width} ${box.height}`,
  });
}

export function serializeSvg(tree: Element) {
  return new XMLSerializer().serializeToString(tree);
}

export function solidColor(
  value: string | null | undefined,
  fallback: string,
): string {
  const color = value?.trim().toLowerCase() || "";
  return /^(?:#[0-9a-f]{3,8}|(?:rgba?|hsla?|oklch|oklab|lch|lab|color)\([a-z0-9.%,/ +\-]+\)|black|white|transparent|none)$/.test(
    color,
  )
    ? color
    : fallback;
}

const sketchGeometry = {
  path: ["d"],
  polygon: ["points"],
  rect: ["x", "y", "width", "height"],
  ellipse: ["cx", "cy", "rx", "ry"],
  circle: ["cx", "cy", "r"],
  text: ["x", "y", "textLength", "font-size"],
} as const;
const sketchNumber = /^-?(?:\d+(?:\.\d+)?|\.\d+)(?:e[+-]?\d+)?$/i;
const sketchTokens = /^[MQL0-9eE+., \-]+$/;

function sketchShape(shape: Element) {
  const tag = shape.localName as keyof typeof sketchGeometry;
  if (
    shape.namespaceURI !== svgNamespace ||
    !Object.hasOwn(sketchGeometry, tag)
  )
    return null;
  const attrs: Record<string, string> = {
    fill: solidColor(shape.getAttribute("fill"), "none"),
    stroke: solidColor(shape.getAttribute("stroke"), "none"),
    "stroke-linecap": "round",
    "stroke-linejoin": "round",
  };
  if (tag === "text")
    Object.assign(attrs, {
      "dominant-baseline": "text-before-edge",
      lengthAdjust: "spacingAndGlyphs",
      "font-weight": "bold",
      "font-family": "sans-serif",
    });
  for (const attr of [...sketchGeometry[tag], "stroke-width"]) {
    const value = shape.getAttribute(attr);
    if (!value) return null;
    if (attr === "d" || attr === "points") {
      if (
        value.length > 256 ||
        !sketchTokens.test(value) ||
        value
          .split(/[MQL, ]+/)
          .some(
            (n) => n && (!sketchNumber.test(n) || Math.abs(Number(n)) > 1e7),
          )
      )
        return null;
    } else if (
      value.length > 40 ||
      !sketchNumber.test(value) ||
      Math.abs(Number(value)) > 1e7
    )
      return null;
    attrs[attr] = value;
  }
  return svgNode(
    tag,
    attrs,
    tag === "text" ? shape.textContent?.slice(0, 2048) : undefined,
  );
}

export function sketchSvg(box: Rect, shapes: readonly Element[]) {
  const size = pixelSize(box.width, box.height, 1536, 2_000_000);
  const tree = svgRoot(box, size.width, size.height);
  let length = 0;
  for (const shape of shapes) {
    const node = sketchShape(shape);
    if (!node) continue;
    length += node.textContent?.length ?? 0;
    if (length > 32_000) break;
    tree.append(node);
  }
  return tree.childElementCount ? serializeSvg(tree) : null;
}
