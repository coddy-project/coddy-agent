import { afterEach, beforeEach, expect, test, vi } from "vitest";
import {
  act,
  cleanup,
  fireEvent,
  render,
  screen,
} from "@testing-library/react";
import { setEnv } from "../env/remoteEnv";
import { CanvasFrame, LEFT_CANVAS_MS } from "./CanvasFrame";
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
  setEnv({ mode: "local" });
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

test.each([
  "data:text/html,untrusted",
  "javascript:void(0)",
  "https://user:pass@relay.example",
  "https://relay.example/?query=1",
])("never loads a frame from an invalid environment base %s", (baseUrl) => {
  setEnv({ mode: "remote", baseUrl, token: "secret" });
  render(<CanvasFrame {...props} />);
  expect(document.querySelector("iframe")).toBeNull();
  expect(screen.getByRole("status")).toHaveTextContent("Invalid page address");
});

test.each([
  "https://outside.example/index.html",
  "//outside.example/index.html",
  "/coddy/canvas/tok.sig/%2e%2e/other/index.html",
  "/coddy/canvas/tok.sig/%2e%2e%2fother/index.html",
  "/coddy/canvas/tok.sig/pages%5Cindex.html",
  "/coddy/canvas/tok.sig/bad%00.html",
  "/coddy/canvas/tok.sig/malformed%.html",
  "/coddy/sessions",
])("rejects a frame address outside its capability path: %s", (url) => {
  render(<CanvasFrame {...props} frame={{ ...frame, url }} />);
  expect(document.querySelector("iframe")).toBeNull();
  expect(screen.getByRole("status")).toHaveTextContent("Invalid page address");
});

test("keeps the mounted relay path and escaped page name without its token", () => {
  const baseUrl = "https://relay.example:8443/swarm/nodes/a";
  setEnv({ mode: "remote", baseUrl, token: "secret" });
  const url = "/coddy/canvas/tok.sig/pages/a%20b%23c.html";
  render(<CanvasFrame {...props} frame={{ ...frame, url }} />);
  expect(screen.getByTitle("Shop")).toHaveAttribute("src", baseUrl + url);
});

test("a blocked address does not revoke the frame and a valid reload recovers", () => {
  const onLeft = vi.fn();
  const view = render(
    <CanvasFrame {...props} onLeft={onLeft} frame={{ ...frame, url: "" }} />,
  );
  const iframe = document.querySelector("iframe");
  if (iframe) fireEvent.load(iframe);
  advance(LEFT_CANVAS_MS + 1);
  expect(onLeft).not.toHaveBeenCalled();
  view.rerender(<CanvasFrame {...props} onLeft={onLeft} />);
  expect(screen.getByTitle("Shop")).toHaveAttribute(
    "src",
    window.location.origin + frame.url,
  );
});

const picked = {
  selector: "#checkout",
  tag: "button",
  id: "checkout",
  classes: [],
  text: "Checkout",
  html: "<button>Checkout</button>",
  rect: { x: 0, y: 0, width: 20, height: 15 },
  styles: {},
};

function bridgeMessage(
  source: Window,
  type: string,
  fields: Record<string, unknown> = {},
) {
  act(() => {
    window.dispatchEvent(
      new MessageEvent("message", {
        origin: "null",
        source,
        data: { proto: "coddy-canvas/1", type, ...fields },
      }),
    );
  });
}

function frameBridge() {
  const iframe = screen.getByTitle("Shop") as HTMLIFrameElement;
  const win = iframe.contentWindow!;
  const send = vi.spyOn(win, "postMessage");
  const highlights = () =>
    send.mock.calls.filter(([data]) => data.type === "highlight");
  const ready = (href = iframe.src) => {
    bridgeMessage(win, "ready");
    const hello = send.mock.calls
      .filter(([data]) => data.type === "hello")
      .at(-1)![0];
    const identity = { gen: hello.gen, frame: hello.frame };
    bridgeMessage(win, "location", { ...identity, href });
    bridgeMessage(win, "loaded", identity);
    return identity;
  };
  return { win, highlights, ready };
}

function highlightMessage(
  identity: { gen: number; frame: string },
  selector: string,
) {
  return [
    { proto: "coddy-canvas/1", type: "highlight", ...identity, selector },
    "*",
  ];
}

test("highlights a picked element only after verification, then clears on prop removal", () => {
  const view = render(<CanvasFrame {...props} highlight={picked} />);
  const { win, highlights, ready } = frameBridge();
  expect(highlights()).toEqual([]);
  bridgeMessage(window, "ready");
  bridgeMessage(win, "ready");
  bridgeMessage(win, "location", {
    gen: 1,
    frame: "another",
    href: window.location.origin + frame.url,
  });
  bridgeMessage(win, "loaded", { gen: 1, frame: frame.id });
  expect(highlights()).toEqual([]);
  const identity = ready();
  expect(highlights()).toContainEqual(
    highlightMessage(identity, picked.selector),
  );
  view.rerender(<CanvasFrame {...props} />);
  expect(highlights().at(-1)).toEqual(highlightMessage(identity, ""));
});

test("clears on navigation and never highlights a different document under the same root", () => {
  render(<CanvasFrame {...props} highlight={picked} />);
  const { win, highlights, ready } = frameBridge();
  const identity = ready();
  expect(highlights()).toContainEqual(
    highlightMessage(identity, picked.selector),
  );
  bridgeMessage(win, "leaving", identity);
  expect(highlights().at(-1)).toEqual(highlightMessage(identity, ""));
  const count = highlights().length;
  ready(window.location.origin + frame.url.replace("index.html", "other.html"));
  expect(highlights()).toHaveLength(count);
});

test("clears on page replacement and frame removal", () => {
  const view = render(<CanvasFrame {...props} highlight={picked} />);
  const first = frameBridge();
  const identity = first.ready();
  expect(first.highlights()).toContainEqual(
    highlightMessage(identity, picked.selector),
  );
  const replacement = {
    ...frame,
    path: "site/other.html",
    url: frame.url.replace("index.html", "other.html"),
  };
  view.rerender(<CanvasFrame {...props} frame={replacement} />);
  expect(first.highlights().at(-1)).toEqual(highlightMessage(identity, ""));
  const next = frameBridge();
  const nextIdentity = next.ready();
  expect(next.highlights()).toEqual([]);
  view.rerender(
    <CanvasFrame {...props} frame={replacement} highlight={picked} />,
  );
  expect(next.highlights()).toContainEqual(
    highlightMessage(nextIdentity, picked.selector),
  );
  view.unmount();
  expect(next.highlights().at(-1)).toEqual(highlightMessage(nextIdentity, ""));
});

test("clears on a new stamp even when the frame keeps the same address", () => {
  const view = render(<CanvasFrame {...props} highlight={picked} />);
  const first = frameBridge();
  const identity = first.ready();
  expect(first.highlights()).toContainEqual(
    highlightMessage(identity, picked.selector),
  );
  view.rerender(
    <CanvasFrame
      {...props}
      frame={{ ...frame, stamp: "s2" }}
      highlight={picked}
    />,
  );
  expect(first.highlights().at(-1)).toEqual(highlightMessage(identity, ""));
  const next = frameBridge();
  next.ready();
  expect(next.highlights()).toEqual([]);
});
