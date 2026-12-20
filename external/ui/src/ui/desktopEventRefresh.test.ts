import { afterEach, expect, test, vi } from "vitest";
import {
  createDesktopEventRefresh,
  createDesktopSnapshotGate,
} from "./desktopEventRefresh";

afterEach(() => vi.useRealTimers());

test("coalesces a burst of desktop turn events without losing a later edge", () => {
  vi.useFakeTimers();
  const refresh = vi.fn();
  const request = createDesktopEventRefresh(refresh);
  for (let i = 0; i < 100; i++) request.schedule();
  expect(refresh).not.toHaveBeenCalled();
  vi.advanceTimersByTime(100);
  expect(refresh).toHaveBeenCalledTimes(1);
  request.schedule();
  vi.advanceTimersByTime(100);
  expect(refresh).toHaveBeenCalledTimes(2);
  request.cancel();
});

test("a desktop snapshot defers turn refreshes until ready and resets after disconnect", () => {
  const gate = createDesktopSnapshotGate();
  expect(gate.live()).toBe(false);
  for (let i = 0; i < 100; i++) expect(gate.live()).toBe(false);
  gate.ready();
  expect(gate.live()).toBe(true);
  gate.disconnect();
  expect(gate.live()).toBe(false);
  gate.ready();
  expect(gate.live()).toBe(true);
});
