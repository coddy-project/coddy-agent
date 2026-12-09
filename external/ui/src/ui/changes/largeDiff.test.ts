import { expect, test } from "vitest";
import {
  assessLargeDiff,
  LARGE_DIFF_LINE_LIMIT,
  LARGE_DIFF_PATCH_CHAR_LIMIT,
} from "./largeDiff";

test("a patch at the line limit still renders automatically", () => {
  const patch = Array.from({ length: LARGE_DIFF_LINE_LIMIT }, () => "+x").join(
    "\n",
  );

  expect(assessLargeDiff(patch)).toBe(false);
});

test("a patch past the line limit waits for the reader", () => {
  const patch = Array.from(
    { length: LARGE_DIFF_LINE_LIMIT + 1 },
    () => "+x",
  ).join("\n");

  expect(assessLargeDiff(patch)).toBe(true);
});

test("a patch past the character limit waits for the reader", () => {
  const patch = `+${"x".repeat(LARGE_DIFF_PATCH_CHAR_LIMIT)}`;

  expect(assessLargeDiff(patch)).toBe(true);
});

test("a truncated patch still waits when the whole file is past the line limit", () => {
  expect(assessLargeDiff("+short", LARGE_DIFF_LINE_LIMIT + 1)).toBe(true);
});

test("an empty patch is not large", () => {
  expect(assessLargeDiff("")).toBe(false);
});
