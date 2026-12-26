import { afterEach, beforeEach, expect, test, vi } from "vitest";
import {
  act,
  cleanup,
  fireEvent,
  render,
  screen,
} from "@testing-library/react";
import { CanvasFrame } from "./CanvasFrame";
import { CameraStore, SETTLE_MS } from "./cameraStore";
import type { CanvasFrame as Frame } from "./api";

vi.mock("./api", async (importOriginal) => ({
  ...(await importOriginal<typeof import("./api")>()),
  postReport: vi.fn(),
}));
import { postReport } from "./api";

const frame: Frame = {
  id: "aaaaaaaaaaaaaaaa",
  path: "site/index.html",
  root: "site",
  device: "desktop",
  width: 1280,
  height: 800,
  x: 0,
  y: 0,
  added_by: "agent",
  gen: 1,
  stamp: "s1",
  url: "/coddy/canvas/tok.sig/index.html",
  expires_at: "",
  title: "Shop",
};
const props = {
  sessionId: "s",
  file: "a.canvas",
  frame,
  readOnly: false,
  mode: "interact" as const,
  focused: false,
  onPick: vi.fn(),
  onEscape: vi.fn(),
  onResize: vi.fn(),
  onRemove: vi.fn(),
  onLeft: vi.fn(),
};

beforeEach(() => {
  vi.useFakeTimers();
  vi.mocked(postReport).mockClear();
  vi.spyOn(window, "requestAnimationFrame").mockImplementation((cb) =>
    window.setTimeout(() => cb(0), 0),
  );
});
afterEach(() => {
  cleanup();
  vi.useRealTimers();
  vi.restoreAllMocks();
});

function advance(ms = 1000) {
  act(() => {
    vi.advanceTimersByTime(ms);
  });
}
function move(camera: CameraStore, scale: number) {
  act(() => camera.move({ x: 10, y: 10, scale }));
  advance(1);
}

test("collapsed frames never load and report hidden once, not closed on transition", () => {
  const view = render(<CanvasFrame {...props} collapsed />);
  expect(screen.queryByTestId("canvas-frame")).toBeNull();
  advance();
  expect(
    vi.mocked(postReport).mock.calls.some((c) => c[3].hidden === "collapsed"),
  ).toBe(true);
  const count = vi.mocked(postReport).mock.calls.length;
  advance(5000);
  expect(postReport).toHaveBeenCalledTimes(count);
  view.rerender(<CanvasFrame {...props} collapsed={false} />);
  expect(screen.getByTitle("Shop")).toBeTruthy();
  expect(vi.mocked(postReport).mock.calls.some((c) => c[3].closed)).toBe(false);
  view.unmount();
  const after = vi.mocked(postReport).mock.calls.length;
  advance(5000);
  expect(postReport).toHaveBeenCalledTimes(after);
});

test("only deliberate zoom out unloads; pan and fit do not, and fit restores", () => {
  const camera = new CameraStore();
  camera.fitTo({ x: 0, y: 0, scale: 0.1 });
  advance();
  render(<CanvasFrame {...props} camera={camera} />);
  const iframe = document.querySelector("iframe");
  act(() => camera.move({ x: 10, y: 10, scale: 0.1 }));
  advance();
  expect(document.querySelector("iframe")).toBe(iframe);
  move(camera, 0.08);
  advance(SETTLE_MS);
  expect(document.querySelector("iframe")).toBeNull();
  expect(
    vi.mocked(postReport).mock.calls.some((c) => c[3].hidden === "zoom"),
  ).toBe(true);
  act(() => camera.fitTo({ x: 0, y: 0, scale: 0.1 }));
  advance(3000);
  expect(document.querySelector("iframe")).not.toBeNull();
});

test("hysteresis, staged restore and pinning preserve the live page", () => {
  const camera = new CameraStore();
  const view = render(<CanvasFrame {...props} camera={camera} />);
  move(camera, 0.2);
  advance(SETTLE_MS);
  expect(document.querySelector("iframe")).toBeNull();
  move(camera, 0.29);
  advance(1000);
  expect(document.querySelector("iframe")).toBeNull();
  move(camera, 0.4);
  expect(document.querySelector("iframe")).toBeNull();
  advance(1000);
  const iframe = document.querySelector("iframe");
  expect(iframe).not.toBeNull();
  view.rerender(<CanvasFrame {...props} camera={camera} pinned />);
  move(camera, 0.1);
  expect(document.querySelector("iframe")).toBe(iframe);
});

test("zoom thresholds use displayed width and wait until movement settles", () => {
  const camera = new CameraStore();
  const narrow = { ...frame, width: 800, id: "bbbbbbbbbbbbbbbb" };
  const view = render(
    <>
      <CanvasFrame {...props} camera={camera} />
      <CanvasFrame {...props} frame={narrow} camera={camera} />
    </>,
  );
  move(camera, 0.35);
  expect(document.querySelectorAll("iframe")).toHaveLength(2);
  advance(SETTLE_MS - 2);
  expect(document.querySelectorAll("iframe")).toHaveLength(2);
  advance(2);
  expect(document.querySelectorAll("iframe")).toHaveLength(1);
  expect(
    document.querySelector('[data-frame-id="aaaaaaaaaaaaaaaa"] iframe'),
  ).not.toBeNull();
  move(camera, 0.49);
  expect(document.querySelectorAll("iframe")).toHaveLength(1);
  advance(SETTLE_MS + 500);
  expect(document.querySelectorAll("iframe")).toHaveLength(2);
  view.unmount();
});

test("a hidden frame reports the new stamp once and never posts stale state after unmount", () => {
  const view = render(<CanvasFrame {...props} collapsed />);
  view.rerender(
    <CanvasFrame {...props} frame={{ ...frame, stamp: "s2" }} collapsed />,
  );
  expect(
    vi
      .mocked(postReport)
      .mock.calls.map((c) => c[3])
      .filter((r) => r.hidden)
      .map((r) => r.stamp),
  ).toEqual(["s1", "s2"]);
  view.unmount();
  const count = vi.mocked(postReport).mock.calls.length;
  advance(5000);
  expect(postReport).toHaveBeenCalledTimes(count);
});

test("ordinary interactions keep the live iframe", () => {
  const camera = new CameraStore();
  render(<CanvasFrame {...props} camera={camera} />);
  const iframe = document.querySelector("iframe");
  fireEvent.click(screen.getByRole("button", { name: /size/i }));
  fireEvent.keyDown(window, { key: "Escape" });
  act(() => camera.move({ x: 5, y: 5, scale: 1 }));
  advance();
  expect(document.querySelector("iframe")).toBe(iframe);
});
