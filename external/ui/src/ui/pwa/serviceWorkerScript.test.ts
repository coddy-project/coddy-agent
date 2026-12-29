/**
 * public/sw.js is a plain script the browser loads as it is, so the test runs
 * that very file against a stand-in for the worker's global scope.
 */
import { readFileSync } from "node:fs";
import path from "node:path";
import { beforeEach, describe, expect, test, vi } from "vitest";

const source = readFileSync(
  path.resolve(import.meta.dirname, "../../../public/sw.js"),
  "utf8",
);

type Listener = (event: any) => void;
type FakeClient = {
  id: string;
  focused: boolean;
  focus: ReturnType<typeof vi.fn>;
  postMessage: ReturnType<typeof vi.fn>;
};

let listeners: Map<string, Listener>;
let windows: FakeClient[];
let showNotification: ReturnType<typeof vi.fn>;
let openWindow: ReturnType<typeof vi.fn>;
let skipWaiting: ReturnType<typeof vi.fn>;
let claim: ReturnType<typeof vi.fn>;

function client(id: string, focused = false): FakeClient {
  return { id, focused, focus: vi.fn(async () => {}), postMessage: vi.fn() };
}

function boot() {
  listeners = new Map();
  showNotification = vi.fn(async () => {});
  openWindow = vi.fn(async () => null);
  skipWaiting = vi.fn();
  claim = vi.fn(async () => {});
  const self = {
    addEventListener: (type: string, fn: Listener) => listeners.set(type, fn),
    skipWaiting,
    clients: {
      matchAll: vi.fn(async () => windows),
      claim,
      openWindow,
    },
    registration: { showNotification },
  };
  new Function("self", source)(self);
}

/** dispatch runs a listener and waits for what it handed to waitUntil. */
async function dispatch(type: string, event: Record<string, unknown>) {
  let pending: Promise<unknown> = Promise.resolve();
  listeners.get(type)!({
    ...event,
    waitUntil: (p: Promise<unknown>) => {
      pending = p;
    },
  });
  await pending;
}

function notify(fields: Record<string, unknown>, sourceId = "tab-1") {
  return dispatch("message", {
    data: {
      type: "coddy-notify",
      title: "Fix the build",
      body: "The agent finished its turn.",
      tag: "coddy:local:sess_a:turn_finished:t1",
      sessionId: "sess_a",
      env: "local",
      url: "https://coddy.example/#/s/sess_a",
      ...fields,
    },
    source: { id: sourceId },
  });
}

beforeEach(() => {
  windows = [client("tab-1"), client("tab-2")];
  boot();
});

describe("the service worker", () => {
  test("takes over at once and caches nothing", async () => {
    listeners.get("install")!({});
    expect(skipWaiting).toHaveBeenCalled();
    await dispatch("activate", {});
    expect(claim).toHaveBeenCalled();
    expect(listeners.has("fetch")).toBe(false);
  });

  test("shows a tab's notice when no window of the app has the focus", async () => {
    await notify({});
    expect(showNotification).toHaveBeenCalledWith("Fix the build", {
      body: "The agent finished its turn.",
      icon: "/icon-192.png",
      tag: "coddy:local:sess_a:turn_finished:t1",
      data: {
        url: "https://coddy.example/#/s/sess_a",
        sessionId: "sess_a",
        env: "local",
        client: "tab-1",
      },
    });
  });

  test("shows the same tag once when several tabs heard the event", async () => {
    await notify({}, "tab-1");
    await notify({}, "tab-2");
    expect(showNotification).toHaveBeenCalledTimes(1);
    await notify({ tag: "coddy:local:sess_a:turn_finished:t2" });
    expect(showNotification).toHaveBeenCalledTimes(2);
  });

  test("shows nothing while another window of the app has the focus", async () => {
    windows = [client("tab-1"), client("tab-2", true)];
    await notify({});
    expect(showNotification).not.toHaveBeenCalled();
  });

  test("ignores a message that is not a notice", async () => {
    await dispatch("message", { data: { type: "other" }, source: null });
    await dispatch("message", { data: null, source: null });
    expect(showNotification).not.toHaveBeenCalled();
  });

  test("a click focuses the tab that asked and tells it which chat to open", async () => {
    const close = vi.fn();
    await dispatch("notificationclick", {
      notification: {
        close,
        data: {
          url: "https://coddy.example/#/s/sess_a",
          sessionId: "sess_a",
          env: "local",
          client: "tab-2",
        },
      },
    });
    expect(close).toHaveBeenCalled();
    const asked = windows[1]!;
    expect(asked.focus).toHaveBeenCalled();
    expect(asked.postMessage).toHaveBeenCalledWith({
      type: "coddy-open",
      sessionId: "sess_a",
      env: "local",
    });
    expect(windows[0]!.focus).not.toHaveBeenCalled();
    expect(openWindow).not.toHaveBeenCalled();
  });

  test("with the asking tab gone a click goes to any tab, with none to a new window", async () => {
    const data = {
      url: "https://coddy.example/#/s/sess_a",
      sessionId: "sess_a",
      env: "local",
      client: "tab-closed",
    };
    await dispatch("notificationclick", {
      notification: { close: vi.fn(), data },
    });
    expect(windows[0]!.postMessage).toHaveBeenCalled();

    windows = [];
    await dispatch("notificationclick", {
      notification: { close: vi.fn(), data },
    });
    expect(openWindow).toHaveBeenCalledWith("https://coddy.example/#/s/sess_a");
  });

  test("authorizes sound once per tag for combined notices and sets silent on the visual notice", async () => {
    await notify({ kind: "turn_finished", sound: true }, "tab-1");
    await notify({ kind: "turn_finished", sound: true }, "tab-2");

    expect(showNotification).toHaveBeenCalledTimes(1);
    expect(showNotification).toHaveBeenCalledWith(
      "Fix the build",
      expect.objectContaining({
        tag: "coddy:local:sess_a:turn_finished:t1",
        silent: true,
      }),
    );
    expect(windows[0]!.postMessage).toHaveBeenCalledTimes(1);
    expect(windows[0]!.postMessage).toHaveBeenCalledWith({
      type: "coddy-play-sound",
      kind: "turn_finished",
      env: "local",
      checkFocus: true,
    });
    expect(windows[1]!.postMessage).not.toHaveBeenCalled();
  });

  test("keeps visual and sound dedup lanes independent across legacy and new tabs in either order", async () => {
    // Legacy visual-only tab first, then new combined tab for the same tag.
    await notify({}, "tab-1");
    await notify({ kind: "turn_finished", sound: true }, "tab-2");
    expect(showNotification).toHaveBeenCalledTimes(1);
    expect(windows[0]!.postMessage).not.toHaveBeenCalled();
    expect(windows[1]!.postMessage).toHaveBeenCalledTimes(1);
    expect(windows[1]!.postMessage).toHaveBeenCalledWith({
      type: "coddy-play-sound",
      kind: "turn_finished",
      env: "local",
      checkFocus: true,
    });

    // Reverse order for a new tag: combined tab first, then legacy visual-only tab.
    const nextTag = "coddy:local:sess_a:turn_finished:t2";
    await notify({ tag: nextTag, kind: "turn_finished", sound: true }, "tab-2");
    await notify({ tag: nextTag }, "tab-1");
    expect(showNotification).toHaveBeenCalledTimes(2);
    expect(windows[1]!.postMessage).toHaveBeenCalledTimes(2);
    expect(windows[0]!.postMessage).not.toHaveBeenCalled();
  });

  test("handles sound-only requests without showing a notification or consuming the visual lane", async () => {
    const tag = "coddy:local:sess_a:question:q1";
    await dispatch("message", {
      data: {
        type: "coddy-notify-sound",
        kind: "question",
        tag,
        env: "local",
      },
      source: { id: "tab-1" },
    });
    expect(showNotification).not.toHaveBeenCalled();
    expect(windows[0]!.postMessage).toHaveBeenCalledWith({
      type: "coddy-play-sound",
      kind: "question",
      env: "local",
      checkFocus: true,
    });

    // A second tab with visual notifications enabled still gets the visual notice.
    await notify({ tag }, "tab-2");
    expect(showNotification).toHaveBeenCalledTimes(1);
    expect(windows[1]!.postMessage).not.toHaveBeenCalled();
  });

  test("authorizes neither visual nor sound while another window has focus", async () => {
    windows = [client("tab-1"), client("tab-2", true)];
    await notify({ kind: "permission", sound: true }, "tab-1");
    await dispatch("message", {
      data: {
        type: "coddy-notify-sound",
        kind: "permission",
        tag: "coddy:local:sess_a:permission:p1",
        env: "local",
      },
      source: { id: "tab-1" },
    });
    expect(showNotification).not.toHaveBeenCalled();
    expect(windows[0]!.postMessage).not.toHaveBeenCalled();
    expect(windows[1]!.postMessage).not.toHaveBeenCalled();
  });

  test("failed sound post does not suppress visual notification and leaves sound lane open for another tab", async () => {
    windows[0]!.postMessage.mockImplementationOnce(() => {
      throw new Error("tab disconnected");
    });
    await notify({ kind: "turn_failed", sound: true }, "tab-1");
    expect(showNotification).toHaveBeenCalledTimes(1);
    // Sound was not authorized, so visual notification did not force silent.
    expect(showNotification.mock.calls[0]![1]).not.toHaveProperty("silent");

    // A second capable tab can still play sound for the same tag without duplicate visual.
    await notify({ kind: "turn_failed", sound: true }, "tab-2");
    expect(showNotification).toHaveBeenCalledTimes(1);
    expect(windows[1]!.postMessage).toHaveBeenCalledWith({
      type: "coddy-play-sound",
      kind: "turn_failed",
      env: "local",
      checkFocus: true,
    });
  });

  test("ignores unknown sound kinds and never falls back to an unrelated tab for sound", async () => {
    await dispatch("message", {
      data: {
        type: "coddy-notify-sound",
        kind: "unknown_kind",
        tag: "coddy:local:sess_a:unknown:1",
        env: "local",
      },
      source: { id: "tab-1" },
    });
    await dispatch("message", {
      data: {
        type: "coddy-notify-sound",
        kind: "question",
        tag: "coddy:local:sess_a:question:closed",
        env: "local",
      },
      source: { id: "tab-closed" },
    });
    expect(windows[0]!.postMessage).not.toHaveBeenCalled();
    expect(windows[1]!.postMessage).not.toHaveBeenCalled();
  });

  test("answers coddy-check-focus across all windows without reclaiming sound tags", async () => {
    const tag = "coddy:local:sess_a:turn_finished:t-recheck";
    await dispatch("message", {
      data: {
        type: "coddy-notify-sound",
        kind: "turn_finished",
        tag,
        env: "local",
      },
      source: { id: "tab-1" },
    });
    expect(windows[0]!.postMessage).toHaveBeenCalledTimes(1);

    const portBackground = { postMessage: vi.fn() };
    await dispatch("message", {
      data: { type: "coddy-check-focus" },
      ports: [portBackground],
    });
    expect(portBackground.postMessage).toHaveBeenCalledWith({ focused: false });

    // Another tab takes focus: check-focus reports focused=true and does not reclaim tag.
    windows[1]!.focused = true;
    const portFocused = { postMessage: vi.fn() };
    await dispatch("message", {
      data: { type: "coddy-check-focus" },
      ports: [portFocused],
    });
    expect(portFocused.postMessage).toHaveBeenCalledWith({ focused: true });

    // After tabs unfocus again, the same tag remains suppressed while a new tag plays.
    windows[1]!.focused = false;
    await dispatch("message", {
      data: {
        type: "coddy-notify-sound",
        kind: "turn_finished",
        tag,
        env: "local",
      },
      source: { id: "tab-2" },
    });
    expect(windows[1]!.postMessage).not.toHaveBeenCalled();

    await dispatch("message", {
      data: {
        type: "coddy-notify-sound",
        kind: "turn_finished",
        tag: "coddy:local:sess_a:turn_finished:t-next",
        env: "local",
      },
      source: { id: "tab-2" },
    });
    expect(windows[1]!.postMessage).toHaveBeenCalledWith({
      type: "coddy-play-sound",
      kind: "turn_finished",
      env: "local",
      checkFocus: true,
    });

    // Missing port is ignored safely.
    await dispatch("message", {
      data: { type: "coddy-check-focus" },
      ports: [],
    });
  });
});
