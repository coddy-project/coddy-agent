import { readFileSync } from "node:fs";
import { join } from "node:path";
import { afterEach, beforeEach, describe, expect, test, vi } from "vitest";
import html from "../../index.html?raw";
import { AttentionTracker, TURN_END_SETTLE_MS } from "./attentionTracker";
import { restorePageAttention, setPageAttention } from "./notifications.fakes";
import { CODDY_UI_TAB_BLINK_COOKIE, setTabBlink } from "./tabBlink";

const A = "sess_a",
  B = "sess_b";
const child = {
  phase: "asked" as const,
  childSessionId: "sess_child",
  toolCallId: "call_1",
  agentName: "explore",
  toolTitle: "write",
};
let tracker: AttentionTracker;
let viewed: string;
let motion: MediaQueryList;
const icons = () =>
  Array.from(
    document.head.querySelectorAll<HTMLLinkElement>('link[rel="icon"]'),
  );
const icon = () => icons().at(-1)!.getAttribute("href");
const uiRoot = join(import.meta.dirname, "../../..");
const mark = readFileSync(join(uiRoot, "coddy-favicon.svg"), "utf8").split(
  "</svg>",
)[0];
const normal = "/favicon.ico?v=2";
const error = "/coddy-favicon-alert.svg?v=2";

function open(sid: string) {
  viewed = sid;
  history.replaceState(null, "", `/#/s/${sid}`);
  window.dispatchEvent(new HashChangeEvent("hashchange"));
}
function finish(sid: string, failed = false) {
  tracker.turnEnded(sid, "t1");
  if (failed) tracker.noteStreamError(sid, "provider error");
  vi.advanceTimersByTime(TURN_END_SETTLE_MS);
}
function ask(sid = A) {
  tracker.question({
    sessionId: sid,
    requestId: "q1",
    questions: [{ question: "Which branch?", options: [] }],
  });
}

beforeEach(() => {
  vi.useFakeTimers();
  const page = new DOMParser().parseFromString(html, "text/html");
  document.head.append(...page.querySelectorAll('link[rel="icon"]'));
  motion = Object.assign(new EventTarget(), {
    matches: false,
  }) as MediaQueryList;
  vi.stubGlobal("matchMedia", () => motion);
  setPageAttention(false);
  open(A);
  tracker = new AttentionTracker({
    viewedSessionId: () => viewed,
    sessionTitle: () => "Build",
  });
  tracker.setLive(true);
  tracker.noteSent(A);
  setTabBlink(true);
});

afterEach(() => {
  setTabBlink(false);
  icons().forEach((link) => link.remove());
  vi.useRealTimers();
  vi.unstubAllGlobals();
  restorePageAttention();
  history.replaceState(null, "", "/");
});

describe("the tab icon", () => {
  test("Vite and the embedded app serve the same mark and fallbacks", () => {
    for (const [source, target] of [
      ["coddy-logo-mark-flat.svg", "coddy-favicon.svg"],
      ["coddy-logo-mark-flat-alert.svg", "coddy-favicon-alert.svg"],
      ["favicon-32.png", "favicon-32.png"],
      ["favicon.ico", "favicon.ico"],
      ["apple-touch-icon.png", "apple-touch-icon.png"],
    ] as const) {
      const original = readFileSync(join(uiRoot, "../../docs/assets", source));
      for (const dir of ["public", "."]) {
        expect(
          readFileSync(join(uiRoot, dir, target)).equals(original),
          target,
        ).toBe(true);
      }
    }
    expect(
      readFileSync(join(uiRoot, "coddy-favicon-alert.svg"), "utf8"),
    ).toContain(mark);
  });

  test("pulses for input, holds a dot for a finished turn and clears on return", () => {
    const originals = icons();
    ask();
    expect(icon()).toMatch(/^data:image\/svg\+xml/);
    expect(icons()).toHaveLength(1);
    expect(icons().at(-1)?.getAttribute("sizes")).toBe("any");
    const bright = icon();
    expect(decodeURIComponent(bright!)).toContain(mark);
    vi.advanceTimersByTime(1000);
    expect(icon()).not.toBe(bright);
    expect(icon()).not.toBe(normal);
    vi.advanceTimersByTime(1000);
    expect(icon()).toBe(bright);
    finish(A);
    expect(decodeURIComponent(icon()!)).toContain('r="12" fill="#c4b5fd"');
    expect(icon()).not.toBe(bright);
    expect(vi.getTimerCount()).toBe(0);
    setPageAttention(true);
    window.dispatchEvent(new Event("focus"));
    expect(icons()).toEqual(originals);
    expect(icon()).toBe(normal);
  });
  test("a failure stays still and survives another hidden chat finishing", () => {
    tracker.noteSent(B);
    finish(A, true);
    expect(icon()).toBe(error);
    finish(B);
    expect(icon()).toBe(error);
    expect(vi.getTimerCount()).toBe(0);
    open(B);
    setPageAttention(true);
    document.dispatchEvent(new Event("visibilitychange"));
    expect(icon()).toBe(error);
    open(A);
    expect(icon()).toBe(normal);
  });
  test("settling a child removes only that request", () => {
    finish(A);
    const done = icon();
    tracker.subagentPermission(A, child);
    tracker.subagentPermission(A, { ...child, toolCallId: "call_2" });
    tracker.subagentPermission(A, { ...child, phase: "settled" });
    expect(vi.getTimerCount()).toBe(1);
    tracker.subagentPermission(A, {
      ...child,
      toolCallId: "call_2",
      phase: "settled",
    });
    expect(icon()).toBe(done);
    expect(vi.getTimerCount()).toBe(0);
  });
  test("a hidden route change does not acknowledge a chat", () => {
    finish(A);
    open(B);
    open(A);
    expect(icon()).not.toBe(normal);
    setPageAttention(true);
    window.dispatchEvent(new Event("focus"));
    expect(icon()).toBe(normal);
  });
  test("stays quiet for watched or unrelated chats and while disabled", () => {
    setPageAttention(true);
    finish(A);
    finish(B);
    ask(B);
    expect(icon()).toBe(normal);
    setPageAttention(false);
    setTabBlink(false);
    finish(A);
    expect(icon()).toBe(normal);
    expect(vi.getTimerCount()).toBe(0);
  });
  test("permission takes priority over an error until its chat is opened", () => {
    tracker.noteSent(B);
    finish(B, true);
    tracker.permission({
      sessionId: A,
      toolCall: { toolCallId: "c" },
      options: [],
    });
    expect(vi.getTimerCount()).toBe(1);
    setPageAttention(true);
    open(A);
    expect(icon()).toBe(error);
    setTabBlink(false);
    expect(icon()).toBe(normal);
    expect(vi.getTimerCount()).toBe(0);
  });
  test("reduced motion follows live changes and disabling from another tab", () => {
    const channels: EventTarget[] = [];
    vi.stubGlobal(
      "BroadcastChannel",
      class extends EventTarget {
        constructor() {
          super();
          channels.push(this);
        }
        close() {}
        postMessage() {}
      },
    );
    ask();
    Object.assign(motion, { matches: true });
    motion.dispatchEvent(new Event("change"));
    expect(icon()).not.toBe(normal);
    expect(vi.getTimerCount()).toBe(0);
    document.cookie = `${CODDY_UI_TAB_BLINK_COOKIE}=; Path=/; Max-Age=0`;
    for (const channel of channels)
      channel.dispatchEvent(new MessageEvent("message"));
    expect(icon()).toBe(normal);
  });
});
