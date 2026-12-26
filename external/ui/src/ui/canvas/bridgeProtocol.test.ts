import { readFileSync } from "node:fs";
import { resolve } from "node:path";
import { afterEach, expect, test, vi } from "vitest";
import { BRIDGE_PROTOCOL } from "./bridgeProtocol";

const script = readFileSync(resolve("../../internal/canvas/bridge.js"), "utf8");

function mountBridge() {
  const doc = document.implementation.createHTMLDocument();
  doc.body.innerHTML =
    '<button id="picked">Picked</button><button id="hovered">Hovered</button>';
  const target = new EventTarget();
  const win = Object.assign(target, {
    parent: window,
    requestAnimationFrame: (cb: FrameRequestCallback) =>
      window.setTimeout(cb, 16),
    cancelAnimationFrame: window.clearTimeout.bind(window),
  });
  const nativeAttach = Element.prototype.attachShadow;
  vi.spyOn(Element.prototype, "attachShadow").mockImplementation(function (
    this: Element,
  ) {
    return nativeAttach.call(this, { mode: "open" });
  });
  vi.spyOn(window, "postMessage").mockImplementation(() => {});
  const location = { href: "http://example.test/" };
  new Function(
    "window",
    "document",
    "location",
    "console",
    "setInterval",
    script,
  )(win, doc, location, { error() {}, warn() {} }, vi.fn());
  const identity = { gen: 2, frame: "picked-frame" };
  const send = (
    type: string,
    fields: Record<string, unknown> = {},
    origin = "http://parent.test",
    source: Window | null = window,
  ) => {
    win.dispatchEvent(
      new MessageEvent("message", {
        source,
        origin,
        data: { proto: BRIDGE_PROTOCOL, type, ...fields },
      }),
    );
  };
  const highlight = (
    selector: unknown,
    fields: Record<string, unknown> = {},
    origin?: string,
    source?: Window | null,
  ) => send("highlight", { ...identity, selector, ...fields }, origin, source);
  const overlays = () =>
    Array.from(doc.querySelectorAll("coddy-canvas-outline"))
      .flatMap((host) => Array.from(host.shadowRoot!.querySelectorAll("div")))
      .filter((box) => box.style.display === "block");
  send("hello", identity);
  return { win, doc, location, send, highlight, overlays };
}

afterEach(() => {
  vi.useRealTimers();
  vi.restoreAllMocks();
});

test("the bridge drops the highlight when the document changes its URL", () => {
  vi.useFakeTimers();
  const { location, highlight, overlays } = mountBridge();
  highlight("#picked");
  expect(overlays()).toHaveLength(1);
  location.href += "#other";
  vi.advanceTimersByTime(16);
  expect(overlays()).toHaveLength(0);
  highlight("#hovered");
  expect(overlays()).toHaveLength(0);
});

test("the bridge only outlines for its parent origin, frame and generation", () => {
  vi.useFakeTimers();
  const { highlight, overlays } = mountBridge();
  highlight("#picked", {}, undefined, null);
  highlight("#picked", {}, "http://different.test");
  highlight("#picked", { frame: "different" });
  highlight("#picked", { gen: 1 });
  expect(overlays()).toHaveLength(0);
  highlight("#picked");
  expect(overlays()).toHaveLength(1);
  highlight("[");
  expect(overlays()).toHaveLength(0);
  highlight("#picked");
  highlight("#picked" + " ".repeat(300));
  expect(overlays()).toHaveLength(0);
});

test("chip highlighting is independent of Comment hover and clears on removal or pagehide", () => {
  vi.useFakeTimers();
  const { win, doc, send, highlight, overlays } = mountBridge();
  highlight("#picked");
  expect(overlays()).toHaveLength(1);
  send("mode", { mode: "comment" });
  doc
    .getElementById("hovered")!
    .dispatchEvent(new MouseEvent("mousemove", { bubbles: true }));
  expect(overlays()).toHaveLength(2);
  highlight("");
  expect(overlays()).toHaveLength(1);
  highlight("#picked");
  doc.getElementById("picked")!.remove();
  vi.advanceTimersByTime(16);
  expect(overlays()).toHaveLength(1);
  highlight("#hovered");
  win.dispatchEvent(new Event("pagehide"));
  expect(overlays()).toHaveLength(0);
});
