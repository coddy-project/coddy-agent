import { act, renderHook } from "@testing-library/react";
import { expect, test, vi } from "vitest";
import { getEnv, setEnv } from "../env/remoteEnv";
import type { CanvasItem, NodeChange } from "./api";
import { useCanvasNudge } from "./useCanvasNudge";

function pendingMove() {
  const nodes: CanvasItem[] = ["a", "b", "c"].map((id) => ({
    id,
    type: "text",
    x: 0,
    y: 0,
    width: 100,
    height: 100,
  }));
  let resolve!: (ok: boolean) => void;
  const pending = new Promise<boolean>((done) => {
    resolve = done;
  });
  const place = vi
    .fn<(moves: NodeChange[]) => Promise<boolean>>()
    .mockResolvedValue(true)
    .mockReturnValueOnce(pending);
  const { result, unmount } = renderHook(() => useCanvasNudge(place));
  const press = (ids: string, held = false) =>
    act(() => {
      result.current.step("ArrowRight", { x: 1, y: 0 }, new Set(ids), nodes);
      if (!held) result.current.release();
    });
  press("a");
  return { press, place, unmount, resolve };
}

test("closing a board drains queued and held steps on that board", async () => {
  const { press, place, unmount, resolve } = pendingMove();
  press("a");
  press("a", true);
  unmount();
  await act(async () => resolve(true));
  expect(place.mock.calls.map(([moves]) => moves[0]?.x)).toEqual([1, 2, 3]);
});

test("a conflict discards only moves depending on rejected coordinates", async () => {
  const { press, place, unmount, resolve } = pendingMove();
  press("ab");
  press("b");
  press("c");
  await act(async () => resolve(false));
  expect(place.mock.calls.map(([moves]) => moves.map((m) => m.id))).toEqual([
    ["a"],
    ["c"],
  ]);
  unmount();
});

test("a remote switch never sends pending edits to another server", async () => {
  const before = getEnv();
  const { press, place, unmount, resolve } = pendingMove();
  try {
    press("a");
    setEnv({ mode: "remote", baseUrl: "https://other.example", token: "" });
    unmount();
    await act(async () => resolve(true));
    expect(place).toHaveBeenCalledTimes(1);
  } finally {
    setEnv(before);
  }
});
