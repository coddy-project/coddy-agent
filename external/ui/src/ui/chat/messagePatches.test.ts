import { expect, test } from "vitest";
import { applyMessagePatches } from "./messagePatches";

test("message patches append, replace Unicode and clear", () => {
  expect(
    applyMessagePatches("a😀c", [
      { op: "replace", start: 1, end: 2, text: "X" },
      { op: "append", text: "!" },
    ]),
  ).toBe("aXc!");
  expect(
    applyMessagePatches("old", [
      { op: "clear" },
      { op: "append", text: "new" },
    ]),
  ).toBe("new");
  expect(() =>
    applyMessagePatches("original", [
      { op: "replace", start: 99, end: 100, text: "bad" },
    ]),
  ).toThrow(/outside/);
});

test("message patches accept payloads too large for function argument spreads", () => {
  const text = "x".repeat(512 * 1024);
  expect(applyMessagePatches("", [{ op: "append", text }])).toBe(text);
  expect(
    applyMessagePatches("a" + text + "z", [
      {
        op: "replace",
        start: 1,
        end: 1 + text.length,
        text: "b".repeat(text.length),
      },
    ]),
  ).toBe("a" + "b".repeat(text.length) + "z");
});
