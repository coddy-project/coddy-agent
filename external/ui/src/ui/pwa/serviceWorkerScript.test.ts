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

    // A second tab with visual notifications enabled still gets the visual notice,
    // silenced because audio was already handled for that tag.
    await notify({ tag }, "tab-2");
    expect(showNotification).toHaveBeenCalledTimes(1);
    expect(showNotification).toHaveBeenCalledWith(
      "Fix the build",
      expect.objectContaining({ tag, silent: true }),
    );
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

  test("claims one sound for turn_failed and turn_finished at the same timestamp in either order while keeping distinct events independent", async () => {
    // Order 1: turn_failed first, then turn_finished (raw wire without soundKey, colon session id).
    const remoteEnv = "remote:https://coddy.example:8443";
    const colonSid = "org:team:sess:1";
    await dispatch("message", {
      data: {
        type: "coddy-notify-sound",
        kind: "turn_failed",
        tag: `coddy:${remoteEnv}:${colonSid}:turn_failed:2026-10-10T10:00:00Z`,
        env: remoteEnv,
        eventGeneration: 4,
      },
      source: { id: "tab-1" },
    });
    await dispatch("message", {
      data: {
        type: "coddy-notify-sound",
        kind: "turn_finished",
        tag: `coddy:${remoteEnv}:${colonSid}:turn_finished:2026-10-10T10:00:00Z`,
        env: remoteEnv,
        eventGeneration: 5,
      },
      source: { id: "tab-2" },
    });
    expect(windows[0]!.postMessage).toHaveBeenCalledTimes(1);
    expect(windows[0]!.postMessage).toHaveBeenCalledWith({
      type: "coddy-play-sound",
      kind: "turn_failed",
      env: remoteEnv,
      checkFocus: true,
      eventGeneration: 4,
    });
    expect(windows[1]!.postMessage).not.toHaveBeenCalled();

    // Order 2: turn_finished first (with explicit soundKey), then turn_failed for another timestamp.
    const sharedKey = `coddy:${remoteEnv}:${colonSid}:turn_ended:2026-10-10T10:01:00Z`;
    await dispatch("message", {
      data: {
        type: "coddy-notify-sound",
        kind: "turn_finished",
        tag: `coddy:${remoteEnv}:${colonSid}:turn_finished:2026-10-10T10:01:00Z`,
        soundKey: sharedKey,
        env: remoteEnv,
        eventGeneration: 6,
      },
      source: { id: "tab-2" },
    });
    await dispatch("message", {
      data: {
        type: "coddy-notify-sound",
        kind: "turn_failed",
        tag: `coddy:${remoteEnv}:${colonSid}:turn_failed:2026-10-10T10:01:00Z`,
        soundKey: sharedKey,
        env: remoteEnv,
        eventGeneration: 7,
      },
      source: { id: "tab-1" },
    });
    expect(windows[1]!.postMessage).toHaveBeenCalledTimes(1);
    expect(windows[1]!.postMessage).toHaveBeenCalledWith({
      type: "coddy-play-sound",
      kind: "turn_finished",
      env: remoteEnv,
      checkFocus: true,
      eventGeneration: 6,
    });
    expect(windows[0]!.postMessage).toHaveBeenCalledTimes(1);

    // Distinct chat, distinct env, distinct timestamp, and non-turn events stay independent.
    await dispatch("message", {
      data: {
        type: "coddy-notify-sound",
        kind: "turn_finished",
        tag: `coddy:${remoteEnv}:sess_b:turn_finished:2026-10-10T10:00:00Z`,
        env: remoteEnv,
      },
      source: { id: "tab-1" },
    });
    await dispatch("message", {
      data: {
        type: "coddy-notify-sound",
        kind: "turn_finished",
        tag: `coddy:local:${colonSid}:turn_finished:2026-10-10T10:00:00Z`,
        env: "local",
      },
      source: { id: "tab-1" },
    });
    await dispatch("message", {
      data: {
        type: "coddy-notify-sound",
        kind: "permission",
        tag: `coddy:${remoteEnv}:${colonSid}:permission:2026-10-10T10:00:00Z`,
        env: remoteEnv,
      },
      source: { id: "tab-1" },
    });
    expect(windows[0]!.postMessage).toHaveBeenCalledTimes(4);
  });

  test("silences legacy visual-only notices when audio already handled that turn end and preserves silent fallback", async () => {
    await dispatch("message", {
      data: {
        type: "coddy-notify-sound",
        kind: "turn_failed",
        tag: "coddy:local:sess_a:turn_failed:t9",
        soundKey: "coddy:local:sess_a:turn_ended:t9",
        env: "local",
        eventGeneration: 1,
      },
      source: { id: "tab-1" },
    });

    // Legacy visual-only tab sends turn_finished for the same turn end: silenced, no extra audio.
    const firstAttemptSilent: unknown[] = [];
    showNotification.mockImplementationOnce(
      (_title: string, opts: { silent?: boolean }) => {
        firstAttemptSilent.push(opts.silent);
        return Promise.reject(new TypeError("silent unsupported"));
      },
    );
    await notify(
      {
        tag: "coddy:local:sess_a:turn_finished:t9",
        sessionId: "sess_a",
      },
      "tab-2",
    );
    expect(windows[1]!.postMessage).not.toHaveBeenCalled();
    expect(showNotification).toHaveBeenCalledTimes(2);
    expect(firstAttemptSilent).toEqual([true]);
    expect(showNotification.mock.calls[1]![1]).not.toHaveProperty("silent");

    // Legacy visual-only notice with no prior audio stays unsilenced.
    await notify(
      {
        tag: "coddy:local:sess_a:turn_finished:t10",
        sessionId: "sess_a",
      },
      "tab-2",
    );
    expect(showNotification).toHaveBeenCalledTimes(3);
    expect(showNotification.mock.calls[2]![1]).not.toHaveProperty("silent");
  });

  test("relays validated coddy-sound-interrupt signals to other window clients without arbitrary forwarding", async () => {
    const tab3 = client("tab-3");
    windows = [client("tab-1"), client("tab-2"), tab3];
    boot();

    // Valid attention signal relays only the fixed minimal payload to other tabs, skipping source.
    await dispatch("message", {
      data: {
        type: "coddy-sound-interrupt",
        action: "attention",
        extra: "must-not-forward",
      },
      source: { id: "tab-2" },
    });
    expect(windows[1]!.postMessage).not.toHaveBeenCalled();
    expect(windows[0]!.postMessage).toHaveBeenCalledWith({
      type: "coddy-sound-interrupt",
      action: "attention",
    });
    expect(tab3.postMessage).toHaveBeenCalledWith({
      type: "coddy-sound-interrupt",
      action: "attention",
    });
    expect(showNotification).not.toHaveBeenCalled();

    // Failed-off mute and later enable receive strictly increasing worker-assigned seq and strip extras.
    windows[0]!.postMessage.mockImplementationOnce(() => {
      throw new Error("tab-1 disconnected");
    });
    await dispatch("message", {
      data: {
        type: "coddy-sound-interrupt",
        action: "mute",
        seq: 999,
        forged: true,
      },
      source: { id: "tab-2" },
    });
    expect(windows[1]!.postMessage).not.toHaveBeenCalled();
    const mutePayload = tab3.postMessage.mock.calls.at(-1)![0] as Record<
      string,
      unknown
    >;
    expect(mutePayload).toEqual({
      type: "coddy-sound-interrupt",
      action: "mute",
      seq: 1,
      at: expect.any(Number),
      workerId: expect.any(String),
    });
    expect(mutePayload).not.toHaveProperty("forged");

    await dispatch("message", {
      data: {
        type: "coddy-sound-interrupt",
        action: "enable",
      },
      source: { id: "tab-2" },
    });
    const enablePayload = windows[0]!.postMessage.mock.calls.at(
      -1,
    )![0] as Record<string, unknown>;
    expect(enablePayload).toEqual({
      type: "coddy-sound-interrupt",
      action: "enable",
      seq: 2,
      at: expect.any(Number),
      workerId: mutePayload.workerId,
    });

    // Invalid actions and missing source are ignored completely.
    const callsBefore =
      windows[0]!.postMessage.mock.calls.length +
      windows[1]!.postMessage.mock.calls.length +
      tab3.postMessage.mock.calls.length;
    await dispatch("message", {
      data: { type: "coddy-sound-interrupt", action: "play" },
      source: { id: "tab-1" },
    });
    await dispatch("message", {
      data: { type: "coddy-sound-interrupt", action: "attention" },
      source: null,
    });
    expect(
      windows[0]!.postMessage.mock.calls.length +
        windows[1]!.postMessage.mock.calls.length +
        tab3.postMessage.mock.calls.length,
    ).toBe(callsBefore);
  });

  test("retains failed-write mute for joining tabs and audio dispatch gate, rehydrates on restart, and rejects stale replies", async () => {
    const tab3 = client("tab-3");
    windows = [client("tab-1"), client("tab-2"), tab3];
    boot();

    // 1. tab-1 reports failed-write mute; worker retains mute and blocks audio dispatch
    // while still delivering visual notifications without claiming the audio tag or setting silent.
    await dispatch("message", {
      data: { type: "coddy-sound-interrupt", action: "mute" },
      source: { id: "tab-1" },
    });
    const combinedTag = "coddy:local:sess_a:turn_finished:muted-1";
    await notify(
      { tag: combinedTag, kind: "turn_finished", sound: true },
      "tab-3",
    );
    await dispatch("message", {
      data: {
        type: "coddy-notify-sound",
        kind: "question",
        tag: "coddy:local:sess_a:question:muted-q",
        env: "local",
      },
      source: { id: "tab-3" },
    });
    expect(showNotification).toHaveBeenCalledTimes(1);
    expect(showNotification.mock.calls[0]![1]).not.toHaveProperty("silent");
    expect(tab3.postMessage).not.toHaveBeenCalledWith(
      expect.objectContaining({ type: "coddy-play-sound" }),
    );

    // 2. Late-joining client requesting sync receives mute directly without broadcasting to peers.
    const tab4 = client("tab-4");
    windows.push(tab4);
    const tab1CallsBeforeSync = windows[0]!.postMessage.mock.calls.length;
    await dispatch("message", {
      data: { type: "coddy-sound-interrupt", action: "sync" },
      source: { id: "tab-4" },
    });
    expect(tab4.postMessage).toHaveBeenCalledTimes(1);
    expect(tab4.postMessage).toHaveBeenCalledWith({
      type: "coddy-sound-interrupt",
      action: "mute",
      seq: 1,
      at: expect.any(Number),
      workerId: expect.any(String),
    });
    expect(windows[0]!.postMessage).toHaveBeenCalledTimes(tab1CallsBeforeSync);

    // 3. Explicit enable clears worker mute; previously unclaimed sound tag can now authorize audio.
    await dispatch("message", {
      data: { type: "coddy-sound-interrupt", action: "enable" },
      source: { id: "tab-4" },
    });
    await dispatch("message", {
      data: {
        type: "coddy-notify-sound",
        kind: "turn_finished",
        tag: combinedTag,
        env: "local",
      },
      source: { id: "tab-4" },
    });
    expect(tab4.postMessage).toHaveBeenLastCalledWith({
      type: "coddy-play-sound",
      kind: "turn_finished",
      env: "local",
      checkFocus: true,
    });

    // 4. Restarted worker performs one bounded inquiry to peers on sync, rehydrates mute once,
    // ignores duplicate peer replies and forged client queries, and never loops.
    windows = [client("tab-1"), client("tab-2"), client("tab-3")];
    boot();
    await dispatch("message", {
      data: { type: "coddy-sound-interrupt", action: "query" },
      source: { id: "tab-1" },
    });
    expect(windows[0]!.postMessage).not.toHaveBeenCalled();
    expect(windows[1]!.postMessage).not.toHaveBeenCalled();

    await dispatch("message", {
      data: { type: "coddy-sound-interrupt", action: "sync" },
      source: { id: "tab-3" },
    });
    expect(windows[0]!.postMessage).toHaveBeenCalledTimes(1);
    expect(windows[1]!.postMessage).toHaveBeenCalledTimes(1);
    expect(windows[2]!.postMessage).not.toHaveBeenCalled();
    const query = windows[0]!.postMessage.mock.calls[0]![0] as {
      type: string;
      action: string;
      seq: number;
      workerId: string;
    };
    expect(query).toEqual({
      type: "coddy-sound-interrupt",
      action: "query",
      seq: 0,
      workerId: expect.any(String),
    });

    // Second sync before reply does not re-query peers.
    await dispatch("message", {
      data: { type: "coddy-sound-interrupt", action: "sync" },
      source: { id: "tab-3" },
    });
    expect(windows[0]!.postMessage).toHaveBeenCalledTimes(1);

    // First peer reply rehydrates mute and delivers to tab-3; second duplicate reply is ignored.
    const muteAt = Date.now() - 500;
    await dispatch("message", {
      data: {
        type: "coddy-sound-interrupt",
        action: "mute",
        at: muteAt,
        replyToSeq: query.seq,
        workerId: query.workerId,
      },
      source: { id: "tab-1" },
    });
    expect(windows[2]!.postMessage).toHaveBeenCalledTimes(1);
    expect(windows[2]!.postMessage).toHaveBeenCalledWith({
      type: "coddy-sound-interrupt",
      action: "mute",
      seq: 1,
      at: muteAt,
      workerId: query.workerId,
    });
    await dispatch("message", {
      data: {
        type: "coddy-sound-interrupt",
        action: "mute",
        at: muteAt,
        replyToSeq: query.seq,
        workerId: query.workerId,
      },
      source: { id: "tab-2" },
    });
    expect(windows[2]!.postMessage).toHaveBeenCalledTimes(1);

    // 5. On another restart, an explicit enable arriving before a delayed peer reply blocks re-mute.
    windows = [client("tab-1"), client("tab-2")];
    boot();
    await dispatch("message", {
      data: { type: "coddy-sound-interrupt", action: "sync" },
      source: { id: "tab-2" },
    });
    const query2 = windows[0]!.postMessage.mock.calls[0]![0] as {
      seq: number;
      workerId: string;
    };
    await dispatch("message", {
      data: { type: "coddy-sound-interrupt", action: "enable" },
      source: { id: "tab-2" },
    });
    const tab2CallsBeforeStaleReply = windows[1]!.postMessage.mock.calls.length;
    await dispatch("message", {
      data: {
        type: "coddy-sound-interrupt",
        action: "mute",
        at: Date.now(),
        replyToSeq: query2.seq,
        workerId: query2.workerId,
      },
      source: { id: "tab-1" },
    });
    expect(windows[1]!.postMessage).toHaveBeenCalledTimes(
      tab2CallsBeforeStaleReply,
    );
    await dispatch("message", {
      data: {
        type: "coddy-notify-sound",
        kind: "turn_finished",
        tag: "coddy:local:sess_a:turn_finished:after-stale-reply",
        env: "local",
      },
      source: { id: "tab-2" },
    });
    expect(windows[1]!.postMessage).toHaveBeenLastCalledWith({
      type: "coddy-play-sound",
      kind: "turn_finished",
      env: "local",
      checkFocus: true,
    });
  });
});
