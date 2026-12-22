import { expect, test, vi } from "vitest";

import { buildGutterRows, measureAllVisualRows } from "./markdownLineGutter";

test("buildGutterRows numbers only first visual row per logical line", () => {
  const rows = buildGutterRows([1, 3, 1]);
  expect(rows).toHaveLength(5);
  expect(rows.filter((r) => r.showNumber).map((r) => r.logicalLine)).toEqual([
    0, 1, 2,
  ]);
  expect(rows[2]?.showNumber).toBe(false);
  expect(rows[3]?.showNumber).toBe(false);
});

test("measureAllVisualRows reuses cached measurements for unchanged lines", () => {
  const probe = document.createElement("div");
  const height = vi
    .spyOn(HTMLElement.prototype, "offsetHeight", "get")
    .mockReturnValue(20);
  try {
    const cache = new Map<string, number>();
    const first = measureAllVisualRows(
      ["same", "changed"],
      200,
      17.4,
      probe,
      cache,
    );
    expect(height).toHaveBeenCalledTimes(2);
    const second = measureAllVisualRows(
      ["same", "updated"],
      200,
      17.4,
      probe,
      cache,
    );
    expect(second).toEqual(first);
    expect(height).toHaveBeenCalledTimes(3);
  } finally {
    height.mockRestore();
  }
});

test("measureAllVisualRows batches uncached measurements and rounds partial rows up", () => {
  const probe = document.createElement("div");
  const batches: string[][] = [];
  const height = vi
    .spyOn(HTMLElement.prototype, "offsetHeight", "get")
    .mockImplementation(function (this: HTMLElement) {
      batches.push(Array.from(probe.children, (row) => row.textContent ?? ""));
      return this.textContent === "wrapped" ? 40 : 17;
    });
  try {
    expect(
      measureAllVisualRows(["wrapped", "", "wrapped"], 200, 17.4, probe),
    ).toEqual([3, 1, 3]);
    expect(batches).toEqual([
      ["wrapped", "\u00a0"],
      ["wrapped", "\u00a0"],
    ]);
    expect(probe.children).toHaveLength(0);
  } finally {
    height.mockRestore();
  }
});
