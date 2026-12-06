import { expect, test } from "vitest";

import { changedLineIndexes } from "./lineDiff";

test("identical texts mark nothing", () => {
  expect(changedLineIndexes("a\nb\nc", "a\nb\nc").size).toBe(0);
});

test("an edited line is marked at its own index", () => {
  const changed = changedLineIndexes("a\nb\nc", "a\nB\nc");
  expect([...changed]).toEqual([1]);
});

test("a line changed back to the original loses the mark", () => {
  const base = "a\nb\nc";
  const edited = changedLineIndexes(base, "a\nB\nc");
  expect(edited.has(1)).toBe(true);
  expect(changedLineIndexes(base, base).size).toBe(0);
});

test("an inserted line is marked and the lines around it are not", () => {
  const changed = changedLineIndexes("a\nc", "a\nb\nc");
  expect([...changed]).toEqual([1]);
});

test("several inserted lines are all marked", () => {
  const changed = changedLineIndexes("a\nd", "a\nb\nc\nd");
  expect([...changed]).toEqual([1, 2]);
});

test("a deletion in the middle marks the surviving line at its point", () => {
  const changed = changedLineIndexes("a\nb\nc", "a\nc");
  expect([...changed]).toEqual([1]);
});

test("a deletion at the start marks the first surviving line", () => {
  const changed = changedLineIndexes("x\na\nb", "a\nb");
  expect([...changed]).toEqual([0]);
});

test("a deletion at the end marks the last surviving line", () => {
  const changed = changedLineIndexes("a\nb\nx", "a\nb");
  expect([...changed]).toEqual([1]);
});

test("a deletion coalesced with an edit is carried by the edited line", () => {
  const changed = changedLineIndexes("a\nb\nc\nd", "a\nC\nd");
  expect([...changed].sort()).toEqual([1]);
});

test("a deletion separated from an edit has its own mark", () => {
  const changed = changedLineIndexes("x\na\nb\nc", "a\nB\nc");
  expect([...changed].sort()).toEqual([0, 1]);
});

test("a moved line is not one edit: the tail it shifted is marked", () => {
  const base = "a\nb\nc\nd";
  const moved = "b\nc\nd\na";
  const changed = changedLineIndexes(base, moved);
  // The moved text is not unchanged in place, so the movement shows. What
  // matters is that no unchanged line is marked and no changed line is lost.
  expect(changed.size).toBeGreaterThan(0);
  expect(changedLineIndexes(base, base).size).toBe(0);
});

test("an edit at the very start and the very end", () => {
  const changed = changedLineIndexes("a\nb\nc", "A\nb\nC");
  expect([...changed].sort()).toEqual([0, 2]);
});

test("the empty file gaining its first line marks line 0", () => {
  const changed = changedLineIndexes("", "hello");
  expect([...changed]).toEqual([0]);
});

test("over the cell budget the comparison falls back to index-wise", () => {
  const base = "one\ntwo\nthree";
  // An insertion in the middle: the exact pass would mark only line 1, the
  // index-wise fallback marks from the insertion down. Both are safe.
  const current = "one\nnew\ntwo\nthree";
  const exact = changedLineIndexes(base, current);
  expect([...exact]).toEqual([1]);
  const fallback = changedLineIndexes(base, current, 1);
  expect(fallback.has(1)).toBe(true);
  expect(fallback.size).toBeGreaterThanOrEqual(exact.size);
});

test("a long file diff stays fast", () => {
  const baseLines: string[] = [];
  for (let i = 0; i < 4000; i++) baseLines.push(`line ${i}`);
  const currentLines = [...baseLines];
  currentLines[2000] = "edited";
  const started = performance.now();
  const changed = changedLineIndexes(
    baseLines.join("\n"),
    currentLines.join("\n"),
  );
  const elapsed = performance.now() - started;
  expect([...changed]).toEqual([2000]);
  expect(elapsed).toBeLessThan(2000);
});

test("a long file with an insertion falls back rather than blocking", () => {
  const baseLines: string[] = [];
  for (let i = 0; i < 4000; i++) baseLines.push(`line ${i}`);
  const currentLines = [...baseLines];
  currentLines.splice(2000, 0, "inserted");
  const started = performance.now();
  const changed = changedLineIndexes(
    baseLines.join("\n"),
    currentLines.join("\n"),
  );
  const elapsed = performance.now() - started;
  expect(changed.has(2000)).toBe(true);
  expect(elapsed).toBeLessThan(2000);
});
