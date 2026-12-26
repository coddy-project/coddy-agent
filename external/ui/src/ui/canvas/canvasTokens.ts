import type { segmentComposerMirrorSpans } from "../skills/composerMirrorSegments";

export type CanvasToken = {
  id: string;
  literal: string;
  title: string;
  start?: number;
};

type MirrorSegment = ReturnType<typeof segmentComposerMirrorSpans>[number];

export function makeCanvasToken(
  id: string,
  label: string,
  title: string,
  start?: number,
): CanvasToken {
  const safeLabel =
    label
      .replace(/[^\p{L}\p{N}_.#-]+/gu, "-")
      .replace(/^-+|-+$/g, "")
      .slice(0, 24) || "element";
  return {
    id,
    title,
    literal: `#${id.replace(/^pick-/, "")}\u00a0${safeLabel}\u00a0×`,
    ...(start === undefined ? {} : { start }),
  };
}

function tokenStart(text: string, token: CanvasToken): number {
  if (!token.literal) return -1;
  const { start } = token;
  if (start === undefined) return text.indexOf(token.literal);
  return Number.isInteger(start) &&
    start >= 0 &&
    text.startsWith(token.literal, start)
    ? start
    : -1;
}

export function removeToken(
  text: string,
  token: CanvasToken,
): { text: string; caret: number } {
  const start = tokenStart(text, token);
  if (start < 0) return { text, caret: text.length };
  return {
    text: text.slice(0, start) + text.slice(start + token.literal.length),
    caret: start,
  };
}

export function tokenAtDeletion(
  text: string,
  tokens: readonly CanvasToken[],
  key: string,
  start: number,
  end: number,
): CanvasToken | undefined {
  // Range edits go through the native input event and normalizeTokenEdit:
  // a selection can contain text and several picks.
  if (start !== end || (key !== "Backspace" && key !== "Delete"))
    return undefined;
  return tokens.find((token) => {
    const pos = tokenStart(text, token);
    if (pos < 0) return false;
    const last = pos + token.literal.length;
    if (start > pos && start < last) return true;
    if (key === "Backspace")
      return start === last || (start === last + 1 && text[last] === " ");
    return start === pos || (start === pos - 1 && text[start] === " ");
  });
}

function editRange(text: string, next: string, caret?: number) {
  let start = 0;
  while (
    start < text.length &&
    start < next.length &&
    text[start] === next[start]
  )
    start++;

  // The caret marks the end of the insertion, or the start of a cut.
  // Shared text on the boundary (such as two '#'s) otherwise shifts the edit.
  if (
    caret !== undefined &&
    Number.isInteger(caret) &&
    caret >= 0 &&
    caret <= next.length
  ) {
    const oldEnd = text.length - (next.length - caret);
    if (oldEnd >= 0 && text.slice(oldEnd) === next.slice(caret))
      return { start: Math.min(start, oldEnd, caret), oldEnd, newEnd: caret };
  }

  let oldEnd = text.length,
    newEnd = next.length;
  while (
    oldEnd > start &&
    newEnd > start &&
    text[oldEnd - 1] === next[newEnd - 1]
  ) {
    oldEnd--;
    newEnd--;
  }
  return { start, oldEnd, newEnd };
}

export function normalizeTokenEdit(
  text: string,
  next: string,
  tokens: readonly CanvasToken[],
  caret?: number,
): { text: string; tokens: CanvasToken[]; caret?: number } {
  if (text === next)
    return {
      text: next,
      tokens: tokens.filter((token) => tokenStart(text, token) >= 0),
    };

  const { start, oldEnd, newEnd } = editRange(text, next, caret);
  let left = start,
    right = oldEnd;
  const kept: { token: CanvasToken; pos: number }[] = [];
  for (const token of tokens) {
    const pos = tokenStart(text, token);
    if (pos < 0) continue;
    const end = pos + token.literal.length;
    if (start < end && oldEnd > pos) {
      left = Math.min(left, pos);
      right = Math.max(right, end);
    } else kept.push({ token, pos });
  }

  const delta = left + newEnd - start - right;
  const remaining = kept.map(({ token, pos }) =>
    token.start !== undefined && pos >= right && delta !== 0
      ? { ...token, start: pos + delta }
      : token,
  );
  if (left !== start || right !== oldEnd) {
    const insertion = next.slice(start, newEnd);
    return {
      text: text.slice(0, left) + insertion + text.slice(right),
      tokens: remaining,
      caret: left + insertion.length,
    };
  }
  return { text: next, tokens: remaining };
}

export function splitCanvasSegments(
  segments: ReturnType<typeof segmentComposerMirrorSpans>,
  tokens: readonly CanvasToken[],
): (MirrorSegment | { type: "canvas"; token: CanvasToken })[] {
  const values = segments.map((segment) =>
    segment.type === "text" ? segment.value : segment.literal,
  );
  const text = values.join("");
  const live = tokens
    .map((token) => ({ token, pos: tokenStart(text, token) }))
    .filter(({ pos }) => pos >= 0)
    .sort((a, b) => a.pos - b.pos);
  const result: (MirrorSegment | { type: "canvas"; token: CanvasToken })[] = [];
  let segmentStart = 0,
    offset = 0,
    i = 0;
  for (const segment of segments) {
    const end =
      segmentStart +
      (segment.type === "text" ? segment.value : segment.literal).length;
    if (offset <= segmentStart && (live[i]?.pos ?? end) >= end) {
      result.push(segment);
      offset = end;
    } else {
      // A clipped mention or slash segment is no longer valid markup.
      while (i < live.length) {
        const entry = live[i];
        if (!entry || entry.pos >= end) break;
        const { token, pos } = entry;
        i++;
        if (pos < offset) continue;
        if (pos > offset)
          result.push({ type: "text", value: text.slice(offset, pos) });
        result.push({ type: "canvas", token });
        offset = pos + token.literal.length;
      }
      if (offset < end) {
        result.push({ type: "text", value: text.slice(offset, end) });
        offset = end;
      }
    }
    segmentStart = end;
  }
  return result;
}
