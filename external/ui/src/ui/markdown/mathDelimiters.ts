/**
 * Formula delimiters the Markdown parser does not know. Many models write
 * `\(x\)` and `\[x\]` (LaTeX's own delimiters) rather than `$x$` and `$$x$$`,
 * and Markdown reads `\(` as an escaped parenthesis, so the formula would come
 * out as plain text with its backslashes gone. This pass rewrites them to the
 * dollar forms remark-math parses, outside fenced code and code spans, and only
 * when the pair closes within the same paragraph.
 */

import remarkGfm from "remark-gfm";
import remarkParse from "remark-parse";
import { unified } from "unified";
import { standaloneSvg } from "./pictureRender";

/** A fence opener after any quote markers and any indentation (a list nests it deeper). */
const FENCE_OPEN = /^((?:[ \t]*>)*[ \t]*)(`{3,}|~{3,})/;
const BLANK_LINE = /\n[ \t\r]*\n/;
const BLANK = /^[ \t\r]*$/;
/** Indented code: four spaces or a tab, after a blank line. */
const INDENTED = /^(?: {4}|\t)/;

// A model may finish the XML but omit the Markdown closer before continuing
// its answer. Restore that boundary before protecting code from math rewrites.
function closeUnfinishedSvgFence(text: string): string {
  const boundary = /<\/svg>[ \t]*(?=\r?\n\s*[^\s<`~])/i;
  if (!boundary.test(text)) return text;
  const last = plainParser.parse(text).children.at(-1);
  if (
    last?.type !== "code" ||
    last.lang?.toLowerCase() !== "svg" ||
    !last.position
  )
    return text;
  const { start, end } = last.position;
  const lines = text.split("\n");
  const marker = lines[start.line - 1]?.match(FENCE_OPEN)?.[2];
  if (!marker) return text;
  const finalLine = lines[end.line - 1] ?? "";
  if (/^ {0,3}(`+|~+)[ \t\r]*$/.exec(finalLine)?.[1]?.startsWith(marker))
    return text;

  // Use Markdown's de-indented value for XML, but splice the original lines.
  // A comment can contain a false closer. Bound retries on malformed input.
  let attempts = 0;
  for (const match of last.value.matchAll(new RegExp(boundary, "gi"))) {
    if (++attempts > 4) break;
    const xml = last.value.slice(0, match.index + match[0].length);
    try {
      standaloneSvg(xml);
    } catch {
      continue;
    }
    lines.splice(start.line + xml.split("\n").length, 0, marker);
    return lines.join("\n");
  }
  return text;
}

export function normalizeMathDelimiters(text: string): string {
  text = closeUnfinishedSvgFence(text);
  if (!text.includes("\\(") && !text.includes("\\[") && !text.includes("$"))
    return text;
  const lines = text.split("\n");
  const out: string[] = [];
  let prose: string[] = [];
  let fence: { char: string; size: number } | null = null;
  let indented = false;
  let previousBlank = true;
  const flush = () => {
    if (prose.length)
      out.push(rewriteProse(escapeLiteralDollars(normalizeDisplays(prose))));
    prose = [];
  };
  for (const line of lines) {
    if (fence) {
      out.push(line);
      const close = line.match(FENCE_OPEN);
      if (
        close &&
        close[2]![0] === fence.char &&
        close[2]!.length >= fence.size &&
        line.slice(close[0].length).trim() === ""
      ) {
        fence = null;
      }
      previousBlank = false;
      continue;
    }
    const open = line.match(FENCE_OPEN);
    // A backtick fence's info string may not hold a backtick; such a line is
    // inline code, not a fence.
    if (
      open &&
      !(open[2]![0] === "`" && line.slice(open[0].length).includes("`"))
    ) {
      flush();
      out.push(line);
      fence = { char: open[2]![0]!, size: open[2]!.length };
      indented = false;
      previousBlank = false;
      continue;
    }
    // Indented code (or a list's indented paragraph, which is left alone too:
    // passing it through untouched is the safe side of the ambiguity).
    if (
      INDENTED.test(line) &&
      !BLANK.test(line) &&
      (previousBlank || indented)
    ) {
      flush();
      out.push(line);
      indented = true;
      previousBlank = false;
      continue;
    }
    if (!BLANK.test(line)) indented = false;
    previousBlank = BLANK.test(line);
    prose.push(line);
  }
  flush();
  return out.join("\n");
}

/** A block marker after an unfinished formula. A comparison or subtraction
 * on its own line (e.g. `> 0`, `- y`) may still be part of the TeX. */
function displayBoundary(line: string, next: string): boolean {
  return (
    /^ {0,3}(?:#{1,6}\s|(?:>|[-+*]|\d+[.)])\s+[\p{L}]{2,}|<\w+\b[^>]*>|(?:\*{3,}|_{3,}|-{3,})\s*$)/u.test(
      line,
    ) ||
    /^ {0,3}(?:={2,}|-+)\s*$/.test(next) ||
    (line.includes("|") && /^\s*\|?\s*:?-+:?\s*(?:\||$)/.test(next))
  );
}

/** remark-math treats text after a flow opener as metadata, and only
 * closes on a separate line. Leave indented list continuations alone. */
function normalizeDisplays(lines: string[]): string {
  const text = lines.join("\n");
  if (!text.includes("$$")) return text;
  const spans = codeSpans(text);
  let span = 0;
  const inCode = (at: number) => {
    while (span < spans.length && spans[span]![1] <= at) span++;
    return span < spans.length && spans[span]![0] <= at;
  };
  let offset = 0;
  let start = -1;
  let possibleHeading = -1;
  let recovery:
    | { opener: number; first: string; heading: number; close: number }
    | undefined;
  const abandon = () => {
    // Three fences can mean an unfinished display followed by a heading
    // and a complete display. Prefer that reading only for an orphan closer.
    if (
      recovery &&
      start > recovery.close + 1 &&
      lines[start]!.trim() === "$$"
    ) {
      start = recovery.opener;
      lines[start] = recovery.first;
      possibleHeading = recovery.heading;
    }
    recovery = undefined;
    // An unfinished flow fence would consume every following Markdown block.
    if (start >= 0 && lines[start]!.startsWith("$$"))
      lines[start] = "\\$\\$" + lines[start]!.slice(2);
    if (possibleHeading >= 0)
      lines[possibleHeading] = "\n" + lines[possibleHeading];
    start = -1;
    possibleHeading = -1;
  };
  for (let i = 0; i < lines.length; i++) {
    const line = lines[i]!;
    const pos = offset;
    offset += line.length + 1;
    const open = /^\$\$(?!\$)/.test(line) && !inCode(pos);
    const standalone =
      /^ {0,3}\$\$[ \t\r]*$/.test(line) && !inCode(pos + line.indexOf("$$"));
    if (
      recovery &&
      start < 0 &&
      !standalone &&
      (open || BLANK.test(line) || displayBoundary(line, lines[i + 1] ?? ""))
    )
      recovery = undefined;
    if (start >= 0 && !standalone) {
      const next = lines[i + 1] ?? "";
      if (BLANK.test(line)) {
        if (i !== start + 1 && next.trim() !== "$$") abandon();
        continue;
      }
      if (open || displayBoundary(line, next)) {
        abandon();
        if (!open) lines[i] = "\n" + line;
      } else if (possibleHeading < 0 && /^ {0,3}=\s*$/.test(next)) {
        // A lone '=' is an operator in a closed display. Restore the Setext
        // heading only if the display ends without a matching delimiter.
        possibleHeading = i;
      }
    }
    if (start < 0) {
      if (!open && !standalone) continue;
      start = i;
      if (standalone) continue;
    }
    if (!standalone) {
      const close = line.indexOf("$$", start === i ? 2 : 0);
      if (close < 0 || inCode(pos + close) || line[close + 2] === "$") continue;
      let back = close;
      while (line[back - 1] === "\\") back--;
      if ((close - back) % 2) continue;
      const tail = line.slice(close + 2).trimStart();
      if (start === i && tail) {
        // A pair followed by prose belongs to the inline parser.
        start = -1;
        continue;
      }
      if (!lines[start]!.startsWith("$$")) {
        abandon();
        continue;
      }
      lines[i] = line.slice(0, close) + "\n$$" + (tail ? "\n" + tail : "");
    }
    const first = lines[start]!;
    // A heading needs its own line after some unfinished TeX. Never take
    // the left side of an equation or the start of a group for a heading.
    recovery =
      standalone &&
      first.startsWith("$$") &&
      possibleHeading > start + (first.trim() === "$$" ? 1 : 0) &&
      !lines[possibleHeading - 1]!.trimEnd().endsWith("{")
        ? { opener: start, first, heading: possibleHeading, close: i }
        : undefined;
    if (first.trim() !== "$$") lines[start] = "$$\n" + first.slice(2);
    start = -1;
    possibleHeading = -1;
  }
  abandon();
  return lines.join("\n");
}

/** What opens a line inside a container: quote markers, a list marker, indentation. */
const CONTAINER_PREFIX = /^(?:[ \t]*>)+|^[ \t]*(?:[-*+]|\d+[.)])[ \t]+|^[ \t]+/;

function linePrefix(text: string, at: number): string {
  const start = text.lastIndexOf("\n", at - 1) + 1;
  return text.slice(start, at);
}

/**
 * Escapes, in a stretch of prose with no fenced code in it, every single
 * dollar that would open a formula remark-math should not see: one whose
 * partner dollar sits inside a code span (`${CODDY_HOME}/x and \`echo $HOME\``
 * would otherwise swallow the opening backtick and break the code), and one
 * whose span is text by the dollar rule (isLiteralDollarSpan). A pair that
 * reads as a formula is left as it is; dollars inside code spans are code.
 */
function escapeLiteralDollars(text: string): string {
  if (!text.includes("$")) return text;
  // The spans come in order and do not overlap: the scan keeps an index into
  // them, and a dollar is looked up by halving. Searching every span at every
  // character took seconds on a long page with thousands of code spans.
  const spans = codeSpans(text);
  const inCode = (at: number) => {
    let lo = 0;
    let hi = spans.length;
    while (lo < hi) {
      const mid = (lo + hi) >> 1;
      if (spans[mid]![1] <= at) lo = mid + 1;
      else hi = mid;
    }
    return lo < spans.length && spans[lo]![0] <= at;
  };
  const escapeAt = new Set<number>();
  let next = 0;
  let i = 0;
  while (i < text.length) {
    while (next < spans.length && spans[next]![1] <= i) next++;
    if (next < spans.length && spans[next]![0] <= i) {
      i = spans[next]![1];
      continue;
    }
    if (text[i] === "\\") {
      i += 2;
      continue;
    }
    if (text[i] !== "$") {
      i++;
      continue;
    }
    if (text[i + 1] === "$") {
      // A double dollar: display or inline $$...$$, never mistaken for prose.
      let end = i;
      while (text[end] === "$") end++;
      i = end;
      continue;
    }
    const close = nextSingleDollar(text, i + 1);
    if (close < 0) {
      i++;
      continue;
    }
    if (
      inCode(close) ||
      isLiteralDollarSpan(text, i, close + 1, text.slice(i + 1, close))
    ) {
      escapeAt.add(i);
      i++;
      continue;
    }
    // A formula: its content is not prose to scan.
    i = close + 1;
  }
  if (escapeAt.size === 0) return text;
  let out = "";
  for (let k = 0; k < text.length; k++)
    out += escapeAt.has(k) ? "\\$" : text[k];
  return out;
}

/** The next lone `$` after `from` the way remark-math pairs it: past code, not past a blank line. */
function nextSingleDollar(text: string, from: number): number {
  for (let i = from; i < text.length; i++) {
    const ch = text[i];
    if (ch === "\n" && /^\n[ \t\r]*\n/.test(text.slice(i, i + 64))) return -1;
    if (ch === "\\") {
      i++;
      continue;
    }
    if (ch !== "$") continue;
    if (text[i + 1] === "$") {
      while (text[i + 1] === "$") i++;
      continue;
    }
    return i;
  }
  return -1;
}

/** The [start, end) ranges of the code spans in a stretch of prose. */
function codeSpans(text: string): Array<[number, number]> {
  const out: Array<[number, number]> = [];
  let i = 0;
  while (i < text.length) {
    if (text[i] === "\\") {
      i += 2;
      continue;
    }
    if (text[i] !== "`") {
      i++;
      continue;
    }
    const end = codeSpanEnd(text, i);
    let run = i;
    while (text[run] === "`") run++;
    if (end > run) out.push([i, end]);
    i = end;
  }
  return out;
}

/** Rewrites the delimiters of a stretch of prose with no fenced code in it. */
function rewriteProse(text: string): string {
  let out = "";
  let i = 0;
  while (i < text.length) {
    const ch = text[i]!;
    if (ch === "`") {
      const end = codeSpanEnd(text, i);
      out += text.slice(i, end);
      i = end;
      continue;
    }
    if (ch !== "\\") {
      out += ch;
      i++;
      continue;
    }
    const next = text[i + 1];
    if (next === "(" || next === "[") {
      const closer = next === "(" ? "\\)" : "\\]";
      const close = findCloser(text, i + 2, closer);
      if (close >= 0) {
        const inner = text.slice(i + 2, close).trim();
        const before = i > 0 ? text[i - 1]! : "";
        if (inner && !WORD_BEFORE.test(before) && looksLikeFormula(inner)) {
          if (next === "(") {
            out += `$${inner}$`;
          } else if (CONTAINER_PREFIX.test(linePrefix(text, i))) {
            // Inside a quote or a list a block of its own would leave the
            // container: keep the formula on its line, joined into one.
            out += `$$${inner.replace(/\n(?:[ \t]*>)*[ \t]*/g, " ")}$$`;
          } else {
            const lead = out.length === 0 || out.endsWith("\n") ? "" : "\n";
            const afterAt = close + 2;
            const trail =
              afterAt >= text.length || text[afterAt] === "\n" ? "" : "\n";
            out += `${lead}$$\n${inner}\n$$${trail}`;
          }
          i = close + 2;
          continue;
        }
      }
    }
    // Any other backslash escapes the next character: keep the pair as it is,
    // so `\\(` stays a literal backslash before a parenthesis.
    out += text.slice(i, i + 2);
    i += 2;
  }
  return out;
}

const WORD_BEFORE = /[\p{L}\p{N}_]/u;

/**
 * Whether the text between `\(` and `\)` (or `\[` and `\]`) reads as a formula
 * rather than prose a writer escaped: Markdown escapes brackets and parentheses
 * too (`a\[0\]`, `\(see below\)`). A formula has a TeX command, a script, a
 * group or an operator, or is a short name such as `x` or `n`.
 */
function looksLikeFormula(inner: string): boolean {
  return (
    /[\\^_{}=<>+*/|-]/.test(inner) || /^[A-Za-z][A-Za-z0-9]{0,2}$/.test(inner)
  );
}

/**
 * Where the code span opening at `start` ends (just past its closing run), or
 * just past the opening run when nothing closes it: unmatched backticks are text.
 */
function codeSpanEnd(text: string, start: number): number {
  let run = start;
  while (text[run] === "`") run++;
  const size = run - start;
  let at = run;
  while (at < text.length) {
    const found = text.indexOf("`", at);
    if (found < 0) break;
    let end = found;
    while (text[end] === "`") end++;
    if (end - found === size) {
      const blank = text.slice(run, found).search(BLANK_LINE);
      return blank >= 0 ? run : end;
    }
    at = end;
  }
  return run;
}

/**
 * The index of `closer` after `from`, skipping escapes, before any blank line,
 * a new list item or a change of quote depth: a pair does not span containers.
 */
function findCloser(text: string, from: number, closer: string): number {
  const depth = quoteDepth(linePrefix(text, from));
  for (let i = from; i < text.length; i++) {
    const ch = text[i];
    if (ch === "\n") {
      const rest = text.slice(i, i + 64);
      if (/^\n[ \t\r]*\n/.test(rest)) return -1;
      const line = text.slice(
        i + 1,
        text.indexOf("\n", i + 1) < 0 ? text.length : text.indexOf("\n", i + 1),
      );
      if (/^(?:[ \t]*>)*[ \t]*(?:[-*+]|\d+[.)])[ \t]/.test(line)) return -1;
      if (quoteDepth(line) !== depth) return -1;
      continue;
    }
    if (ch !== "\\") continue;
    if (text.startsWith(closer, i)) return i;
    i++;
  }
  return -1;
}

function quoteDepth(line: string): number {
  const m = /^(?:[ \t]*>)*/.exec(line);
  return m ? (m[0].match(/>/g) || []).length : 0;
}

/**
 * Whether a `$...$` match is ordinary text rather than a formula: "costs $5 and
 * $10" parses as math holding "5 and ", and no formula starts or ends with a
 * space (Pandoc's rule for dollar math).
 */
export function isLiteralDollarMath(source: string): boolean {
  return source === "" || /^\s|\s$/.test(source);
}

type MdNode = {
  type: string;
  value?: string;
  children?: MdNode[];
  position?: { start: { offset?: number }; end: { offset?: number } };
};

const WORD_CHAR = /[\p{L}\p{N}_]/u;
/** `${NAME}`: a shell or config reference, which agents quote all the time. */
const VARIABLE_REFERENCE = /^\{[A-Za-z_][A-Za-z0-9_]*\}/;

/**
 * Whether the single-dollar formula `source`, written at [start, end) of
 * `text`, is ordinary text: Pandoc's rule (no space inside either dollar, no
 * digit or letter right outside them), plus a `${NAME}` reference. Prices,
 * `$HOME$PATH`, `$argon2id$v=19` and `${CODDY_HOME}/x and ${CWD}` stay text.
 */
export function isLiteralDollarSpan(
  text: string,
  start: number,
  end: number,
  source: string,
): boolean {
  if (isLiteralDollarMath(source)) return true;
  if (VARIABLE_REFERENCE.test(source)) return true;
  const before = start > 0 ? text[start - 1]! : "";
  const after = end < text.length ? text[end]! : "";
  return WORD_CHAR.test(before) || WORD_CHAR.test(after);
}

/**
 * A remark plugin, after remark-math: an inline formula that is really text
 * goes back to the text it was written as. Double-dollar spans are left alone:
 * nobody writes `$$` around prose by accident outside code.
 */
export function remarkLiteralDollars() {
  return (tree: MdNode, file: { value?: unknown }) => {
    const text =
      typeof file.value === "string" ? file.value : String(file.value ?? "");
    const walk = (node: MdNode) => {
      if (!node.children) return;
      node.children = node.children.flatMap((child) => {
        if (child.type !== "inlineMath") {
          walk(child);
          return [child];
        }
        const start = child.position?.start.offset;
        const end = child.position?.end.offset;
        if (start === undefined || end === undefined) return [child];
        const raw = text.slice(start, end);
        if (raw.startsWith("$$")) return [child];
        if (!isLiteralDollarSpan(text, start, end, child.value ?? ""))
          return [child];
        return reparseWithoutMath(raw);
      });
    };
    walk(tree);
  };
}

/**
 * The inline content of a span remark-math took for a formula, read again as
 * ordinary Markdown: between "$10/month and the **Pro** plan is $" lie a bold
 * word and maybe a link, which must not come out as raw asterisks.
 */
const plainParser = unified().use(remarkParse).use(remarkGfm);

function reparseWithoutMath(raw: string): MdNode[] {
  const root = plainParser.runSync(plainParser.parse(raw)) as unknown as MdNode;
  const first = root.children?.[0];
  if (
    root.children?.length === 1 &&
    first?.type === "paragraph" &&
    first.children
  ) {
    return first.children;
  }
  return [{ type: "text", value: raw }];
}
