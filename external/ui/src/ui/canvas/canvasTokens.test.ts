import { describe, expect, it } from "vitest";
import {
  makeCanvasToken,
  normalizeTokenEdit,
  removeToken,
  splitCanvasSegments,
  tokenAtDeletion,
} from "./canvasTokens";
import { segmentComposerMirrorSpans } from "../skills/composerMirrorSegments";

const a = makeCanvasToken("pick-1", "h1.hero", "Heading");
const b = makeCanvasToken("sketch-1", "h1.hero", "Sketch");

describe("canvas tokens", () => {
  it("makes short safe nonbreaking unique literals", () => {
    expect(a.literal).toContain("1");
    expect(a.literal).not.toMatch(/[ \t\r\n\u200b]/u);
    expect(a.literal).not.toBe(b.literal);
    expect(
      makeCanvasToken("pick-2", "<img src=x onerror=alert(1)> @ /", "x")
        .literal,
    ).not.toMatch(/[<>@/]/);
    expect(
      makeCanvasToken("pick-2", "x".repeat(500), "x").literal.length,
    ).toBeLessThan(80);
  });
  it("removes a whole literal and returns its caret", () => {
    expect(removeToken(`hi ${a.literal} there`, a)).toEqual({
      text: "hi  there",
      caret: 3,
    });
    expect(removeToken("hi", a)).toEqual({ text: "hi", caret: 2 });
  });
  it("finds deletion at either edge and across one space", () => {
    const text = `x ${a.literal} y`;
    const start = text.indexOf(a.literal),
      end = start + a.literal.length;
    expect(tokenAtDeletion(text, [a], "Backspace", end + 1, end + 1)).toEqual(
      a,
    );
    expect(tokenAtDeletion(text, [a], "Delete", start - 1, start - 1)).toEqual(
      a,
    );
    expect(
      tokenAtDeletion(text, [a], "Backspace", start + 2, start + 2),
    ).toEqual(a);
    expect(tokenAtDeletion(text, [a], "Delete", 0, 0)).toBeUndefined();
  });
  it("normalizes partial replacement and keeps inserted and surrounding text", () => {
    const text = `left ${a.literal} right`;
    const i = text.indexOf(a.literal);
    const next = text.slice(0, i + 2) + "NEW" + text.slice(i + 5);
    expect(normalizeTokenEdit(text, next, [a])).toEqual({
      text: "left NEW right",
      tokens: [],
      caret: 8,
    });
    expect(normalizeTokenEdit(text, "left  right", [a]).tokens).toEqual([]);
    expect(normalizeTokenEdit(text, text + "!", [a]).tokens).toEqual([a]);
  });
  it("removes all touched tokens and preserves replacement", () => {
    const text = `A ${a.literal} middle ${b.literal} Z`;
    const next =
      text.slice(0, 4) + "X" + text.slice(text.indexOf(b.literal) + 3);
    expect(normalizeTokenEdit(text, next, [a, b])).toEqual({
      text: "A X Z",
      tokens: [],
      caret: 3,
    });
  });
  it("splits the original mirror without altering its concatenated text", () => {
    const text = `hi ${a.literal} @file /foo`;
    const original = segmentComposerMirrorSpans(text, text.length, null, null);
    const result = splitCanvasSegments(original, [a]);
    expect(result.some((s) => s.type === "canvas" && s.token === a)).toBe(true);
    expect(
      result
        .map((s) =>
          s.type === "canvas"
            ? s.token.literal
            : s.type === "text"
              ? s.value
              : s.literal,
        )
        .join(""),
    ).toBe(text);
    expect(result.some((s) => s.type === "at")).toBe(true);
  });
});

it("copying a token literal does not duplicate its live reference", () => {
  const text = `${a.literal} and ${a.literal}`;
  const segments = splitCanvasSegments([{ type: "text", value: text }], [a]);
  expect(segments.filter((s) => s.type === "canvas")).toHaveLength(1);
  expect(segments.at(-1)).toEqual({ type: "text", value: ` and ${a.literal}` });
});

describe("positioned canvas tokens", () => {
  const first = { ...a, start: 0 };
  const second = {
    ...makeCanvasToken("pick-2", "h1.hero", "Second"),
    start: first.literal.length + 1,
  };
  const text = `${first.literal} ${second.literal}`;

  it("sets the optional start without losing a zero offset", () => {
    expect(makeCanvasToken("pick-1", "h1.hero", "Heading", 0)).toEqual(first);
  });

  it("cuts the first token and space without consuming the next token's #", () => {
    const result = normalizeTokenEdit(text, second.literal, [first, second], 0);
    expect(result).toEqual({
      text: second.literal,
      tokens: [{ ...second, start: 0 }],
    });
  });

  it("inserts # before a token without editing it", () => {
    const next = `#${text}`;
    expect(normalizeTokenEdit(text, next, [first, second], 1)).toEqual({
      text: next,
      tokens: [
        { ...first, start: 1 },
        { ...second, start: second.start + 1 },
      ],
    });
  });

  it("deletes an adjacent # and retains the token after it", () => {
    const next = `#${text}`;
    const tokens = [
      { ...first, start: 1 },
      { ...second, start: second.start + 1 },
    ];
    expect(normalizeTokenEdit(next, text, tokens, 0)).toEqual({
      text,
      tokens: [first, second],
    });
  });

  it("leaves a pasted copy inert in the mirror and deletion helpers", () => {
    const copy = `${second.literal} `;
    const next = copy + text;
    const edited = normalizeTokenEdit(text, next, [first, second], copy.length);
    const live = { ...second, start: second.start + copy.length };
    expect(edited.text).toBe(next);
    expect(edited.tokens).toEqual([{ ...first, start: copy.length }, live]);
    expect(
      splitCanvasSegments([{ type: "text", value: next }], edited.tokens),
    ).toEqual([
      { type: "text", value: copy },
      { type: "canvas", token: edited.tokens[0] },
      { type: "text", value: " " },
      { type: "canvas", token: edited.tokens[1] },
    ]);
    expect(tokenAtDeletion(next, [live], "Delete", 0, 0)).toBeUndefined();
    expect(
      tokenAtDeletion(next, [live], "Delete", live.start, live.start),
    ).toBe(live);
    expect(removeToken(next, live)).toEqual({
      text: copy + first.literal + " ",
      caret: live.start,
    });
  });

  it("distinguishes prepending and appending the same literal", () => {
    const next = first.literal.repeat(2);
    expect(
      normalizeTokenEdit(first.literal, next, [first], first.literal.length)
        .tokens,
    ).toEqual([{ ...first, start: first.literal.length }]);
    expect(
      normalizeTokenEdit(first.literal, next, [first], next.length).tokens[0],
    ).toBe(first);
  });

  it("normalizes a selection replacement and keeps an unchanged prefix token", () => {
    const original = `${text} end`;
    const left = second.start + 2;
    const next = `${original.slice(0, left)}NEW end`;
    const result = normalizeTokenEdit(
      original,
      next,
      [first, second],
      left + 3,
    );
    expect(result).toEqual({
      text: `${first.literal} NEW end`,
      tokens: [first],
      caret: second.start + 3,
    });
    expect(result.tokens[0]).toBe(first);
  });

  it("does not recover a stale positioned token from an identical literal elsewhere", () => {
    const stale = { ...first, start: 1 };
    expect(removeToken(first.literal, stale)).toEqual({
      text: first.literal,
      caret: first.literal.length,
    });
    expect(
      tokenAtDeletion(first.literal, [stale], "Delete", 0, 0),
    ).toBeUndefined();
    expect(
      normalizeTokenEdit(first.literal, `${first.literal}!`, [stale]).tokens,
    ).toEqual([]);
    expect(
      splitCanvasSegments([{ type: "text", value: first.literal }], [stale]),
    ).toEqual([{ type: "text", value: first.literal }]);
  });

  it("splits a token that crosses a mention boundary without masking it", () => {
    const token = { ...first, start: 5 };
    const mention = {
      type: "at" as const,
      literal: "@other",
      pathRel: "other",
    };
    const segments = [
      {
        type: "at" as const,
        literal: `@file${token.literal.slice(0, 2)}`,
        pathRel: "file#1",
      },
      { type: "text" as const, value: `${token.literal.slice(2)} ` },
      mention,
    ];
    expect(splitCanvasSegments(segments, [token])).toEqual([
      { type: "text", value: "@file" },
      { type: "canvas", token },
      { type: "text", value: " " },
      mention,
    ]);
  });
});
