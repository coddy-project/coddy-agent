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
let matchAll: ReturnType<typeof vi.fn>;

function client(id: string, focused = false): FakeClient {
  return { id, focused, focus: vi.fn(async () => {}), postMessage: vi.fn() };
}

function boot() {
  listeners = new Map();
  showNotification = vi.fn(async () => {});
  openWindow = vi.fn(async () => null);
  skipWaiting = vi.fn();
  claim = vi.fn(async () => {});
  matchAll = vi.fn(async () => windows);
  const self = {
    addEventListener: (type: string, fn: Listener) => listeners.set(type, fn),
    skipWaiting,
    clients: {
      matchAll,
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
        at: Date.now(),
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
        at: Date.now(),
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
      muteAt: mutePayload.at,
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

  test("settles lone or acknowledged joins promptly and keeps an unresponsive legacy peer unresolved with bounded waitUntil until explicit enable", async () => {
    const sync = (sourceId: string) =>
      dispatch("message", {
        data: { type: "coddy-sound-interrupt", action: "sync" },
        source: { id: sourceId },
      });
    // Lone-client positive control settles immediately.
    const joining = Object.assign(windows[0]!, {
      url: "https://coddy.example/#/s/sess_a",
    });
    windows = [joining];
    await sync(joining.id);
    expect(joining.postMessage).toHaveBeenCalledExactlyOnceWith(
      expect.objectContaining({ action: "settled", seq: 0 }),
    );

    // Same-origin non-app windows (/docs/, /openapi.yaml, /desktop/) are never
    // queried during startup inquiry, while all-window focus exclusion stays intact.
    const docs = Object.assign(client("docs"), {
      url: "https://coddy.example/docs/",
    });
    const openapi = Object.assign(client("openapi"), {
      url: "https://coddy.example/openapi.yaml",
    });
    const desktop = Object.assign(client("desktop"), {
      url: "https://coddy.example/desktop/",
    });
    windows = [joining, docs, openapi, desktop];
    boot();
    joining.postMessage.mockClear();
    await sync(joining.id);
    expect(joining.postMessage).toHaveBeenCalledExactlyOnceWith(
      expect.objectContaining({ action: "settled", seq: 0 }),
    );
    expect(docs.postMessage).not.toHaveBeenCalled();
    expect(openapi.postMessage).not.toHaveBeenCalled();
    expect(desktop.postMessage).not.toHaveBeenCalled();

    docs.focused = true;
    await notify(
      {
        tag: "coddy:local:sess_a:turn_finished:docs-focused",
        kind: "turn_finished",
        sound: true,
      },
      joining.id,
    );
    expect(showNotification).not.toHaveBeenCalled();
    expect(joining.postMessage).toHaveBeenCalledTimes(1);
    const docsFocusPort = { postMessage: vi.fn() };
    await dispatch("message", {
      data: { type: "coddy-check-focus" },
      ports: [docsFocusPort],
    });
    expect(docsFocusPort.postMessage).toHaveBeenCalledWith({ focused: true });
    docs.focused = false;

    vi.useFakeTimers();
    try {
      const current = Object.assign(client("current"), {
        url: "https://coddy.example/index.html?tab=2#/s/sess_b",
      });
      const legacy = client("legacy");
      windows = [joining, current, legacy, docs];
      boot();
      joining.postMessage.mockClear();
      docs.postMessage.mockClear();
      const waiting = sync(joining.id);
      await Promise.resolve();
      expect(docs.postMessage).not.toHaveBeenCalled();
      const query = current.postMessage.mock.lastCall![0] as {
        workerId: string;
        seq: number;
      };
      expect(query).toMatchObject({ action: "query", seq: 0 });
      expect(legacy.postMessage).toHaveBeenCalledWith(query);
      const ack = {
        type: "coddy-sound-interrupt",
        action: "ack",
        workerId: query.workerId,
        replyToSeq: query.seq,
      };
      await dispatch("message", { data: ack, source: { id: current.id } });
      expect(joining.postMessage).not.toHaveBeenCalled();

      // Bounded waitUntil finishes after the inquiry timer, but silence never grants consent.
      await vi.advanceTimersByTimeAsync(1100);
      await waiting;
      expect(joining.postMessage).not.toHaveBeenCalled();
      expect(docs.postMessage).not.toHaveBeenCalled();

      // Visual notifications still deliver (without silent) while sound stays blocked.
      await notify(
        {
          tag: "coddy:local:sess_a:turn_finished:while-legacy-silent",
          kind: "turn_finished",
          sound: true,
        },
        joining.id,
      );
      expect(showNotification).toHaveBeenCalledTimes(1);
      expect(showNotification.mock.calls[0]![1]).not.toHaveProperty("silent");
      expect(joining.postMessage).not.toHaveBeenCalled();

      // A new client joining after the timeout also stays unresolved without re-granting from silence.
      const lateJoiner = client("late-joiner");
      windows.push(lateJoiner);
      await sync(lateJoiner.id);
      expect(lateJoiner.postMessage).not.toHaveBeenCalled();
      await notify(
        {
          tag: "coddy:local:sess_a:turn_finished:late-joiner-visual",
          kind: "turn_finished",
          sound: true,
        },
        lateJoiner.id,
      );
      expect(showNotification).toHaveBeenCalledTimes(2);
      expect(showNotification.mock.calls[1]![1]).not.toHaveProperty("silent");
      expect(lateJoiner.postMessage).not.toHaveBeenCalled();

      // Explicit enable succeeds without any reply from the legacy peer and restores sound handoff.
      await dispatch("message", {
        data: {
          type: "coddy-sound-interrupt",
          action: "enable",
          at: Date.now(),
        },
        source: { id: joining.id },
      });
      expect(lateJoiner.postMessage).toHaveBeenLastCalledWith(
        expect.objectContaining({
          type: "coddy-sound-interrupt",
          action: "enable",
          seq: 1,
          workerId: query.workerId,
        }),
      );
      await notify(
        {
          tag: "coddy:local:sess_a:turn_finished:after-explicit-enable",
          kind: "turn_finished",
          sound: true,
        },
        joining.id,
      );
      expect(joining.postMessage).toHaveBeenLastCalledWith(
        expect.objectContaining({ type: "coddy-play-sound" }),
      );
      expect(showNotification.mock.calls[2]![1]).toHaveProperty("silent", true);

      // All-acknowledged positive control settles immediately when every real/unknown app peer replies
      // without ever querying non-app /docs/.
      const malformed = Object.assign(client("malformed"), {
        url: "not-a-valid-url",
      });
      windows = [joining, current, malformed, docs];
      boot();
      joining.postMessage.mockClear();
      current.postMessage.mockClear();
      docs.postMessage.mockClear();
      const cooperative = sync(joining.id);
      await Promise.resolve();
      expect(docs.postMessage).not.toHaveBeenCalled();
      const nextQuery = current.postMessage.mock.lastCall![0] as typeof query;
      expect(malformed.postMessage).toHaveBeenCalledWith(nextQuery);
      await dispatch("message", {
        data: { ...ack, workerId: nextQuery.workerId },
        source: { id: current.id },
      });
      expect(joining.postMessage).not.toHaveBeenCalled();
      await dispatch("message", {
        data: { ...ack, workerId: nextQuery.workerId },
        source: { id: malformed.id },
      });
      await cooperative;
      expect(joining.postMessage).toHaveBeenCalledExactlyOnceWith(
        expect.objectContaining({
          action: "settled",
          workerId: nextQuery.workerId,
          seq: 0,
        }),
      );
      expect(docs.postMessage).not.toHaveBeenCalled();
    } finally {
      vi.useRealTimers();
    }
  });

  test("handles post-timeout ack, mute, peer departure, restart recovery and inquiry errors without granting stale permission", async () => {
    vi.useFakeTimers();
    const sync = (sourceId: string) =>
      dispatch("message", {
        data: { type: "coddy-sound-interrupt", action: "sync" },
        source: { id: sourceId },
      });
    try {
      // 1. Delayed neutral ack at 2.2s (after bounded waitUntil timeout) settles all joiners.
      const peerA = client("peer-a");
      const joinerC = client("joiner-c");
      const joinerD = client("joiner-d");
      windows = [peerA, joinerC];
      boot();
      const firstSync = sync(joinerC.id);
      await Promise.resolve();
      const q1 = peerA.postMessage.mock.lastCall![0] as {
        workerId: string;
        seq: number;
      };
      await vi.advanceTimersByTimeAsync(1100);
      await firstSync;
      windows.push(joinerD);
      await sync(joinerD.id);
      await vi.advanceTimersByTimeAsync(1100);
      expect(joinerC.postMessage).not.toHaveBeenCalled();
      expect(joinerD.postMessage).not.toHaveBeenCalled();

      await dispatch("message", {
        data: {
          type: "coddy-sound-interrupt",
          action: "ack",
          workerId: q1.workerId,
          replyToSeq: q1.seq,
        },
        source: { id: peerA.id },
      });
      expect(joinerC.postMessage).toHaveBeenCalledExactlyOnceWith(
        expect.objectContaining({
          action: "settled",
          seq: 0,
          workerId: q1.workerId,
        }),
      );
      expect(joinerD.postMessage).toHaveBeenCalledExactlyOnceWith(
        expect.objectContaining({
          action: "settled",
          seq: 0,
          workerId: q1.workerId,
        }),
      );

      // 2. Delayed mute at 2.2s after timeout still rehydrates mute to all joiners.
      const peerA2 = client("peer-a");
      const joinerC2 = client("joiner-c");
      const joinerD2 = client("joiner-d");
      windows = [peerA2, joinerC2];
      boot();
      const muteWait = sync(joinerC2.id);
      await Promise.resolve();
      const q2 = peerA2.postMessage.mock.lastCall![0] as {
        workerId: string;
        seq: number;
      };
      await vi.advanceTimersByTimeAsync(1100);
      await muteWait;
      windows.push(joinerD2);
      await sync(joinerD2.id);
      await vi.advanceTimersByTimeAsync(1100);
      expect(joinerC2.postMessage).not.toHaveBeenCalled();
      expect(joinerD2.postMessage).not.toHaveBeenCalled();

      const muteAt = Date.now() - 3000;
      await dispatch("message", {
        data: {
          type: "coddy-sound-interrupt",
          action: "mute",
          at: muteAt,
          workerId: q2.workerId,
          replyToSeq: q2.seq,
        },
        source: { id: peerA2.id },
      });
      expect(joinerC2.postMessage).toHaveBeenCalledExactlyOnceWith(
        expect.objectContaining({
          action: "mute",
          seq: 1,
          at: muteAt,
          workerId: q2.workerId,
        }),
      );
      expect(joinerD2.postMessage).toHaveBeenCalledExactlyOnceWith(
        expect.objectContaining({
          action: "mute",
          seq: 1,
          at: muteAt,
          workerId: q2.workerId,
        }),
      );

      // 3. When an unknown silent peer departs, a subsequent sync settles remaining live windows.
      const silent = client("silent");
      const stayC = client("stay-c");
      const nextD = client("next-d");
      windows = [silent, stayC];
      boot();
      const departWait = sync(stayC.id);
      await vi.advanceTimersByTimeAsync(1100);
      await departWait;
      expect(stayC.postMessage).not.toHaveBeenCalled();
      windows = [stayC, nextD];
      await sync(nextD.id);
      expect(stayC.postMessage).toHaveBeenCalledExactlyOnceWith(
        expect.objectContaining({ action: "settled", seq: 0 }),
      );
      expect(nextD.postMessage).toHaveBeenCalledExactlyOnceWith(
        expect.objectContaining({ action: "settled", seq: 0 }),
      );

      // 4. Inquiry exceptions (matchAll rejection or peer postMessage failure) stay fail-closed.
      const failingPeer = client("failing");
      const waiter = client("waiter");
      windows = [failingPeer, waiter];
      boot();
      matchAll.mockRejectedValueOnce(new Error("clients unavailable"));
      await sync(waiter.id);
      expect(waiter.postMessage).not.toHaveBeenCalled();
      await notify(
        {
          tag: "coddy:local:sess_a:turn_finished:after-matchall-error",
          kind: "turn_finished",
          sound: true,
        },
        waiter.id,
      );
      expect(showNotification).toHaveBeenCalledTimes(1);
      expect(showNotification.mock.calls[0]![1]).not.toHaveProperty("silent");
      expect(waiter.postMessage).not.toHaveBeenCalled();

      failingPeer.postMessage.mockImplementationOnce(() => {
        throw new Error("refused");
      });
      await sync(waiter.id);
      expect(waiter.postMessage).not.toHaveBeenCalled();

      // 5. Delayed old-worker reply waking a restarted worker does not trust stale state directly,
      // re-queries live windows under the new worker identity, and settles all live peers.
      const liveA = client("live-a");
      const liveC = client("live-c");
      windows = [liveA, liveC];
      boot();
      const restartedInquiry = dispatch("message", {
        data: {
          type: "coddy-sound-interrupt",
          action: "ack",
          workerId: "previous-worker-instance",
          replyToSeq: 0,
        },
        source: { id: liveA.id },
      });
      await Promise.resolve();
      const qRestart = liveA.postMessage.mock.lastCall![0] as {
        action: string;
        workerId: string;
        seq: number;
      };
      expect(qRestart).toMatchObject({ action: "query", seq: 0 });
      expect(qRestart.workerId).not.toBe("previous-worker-instance");
      expect(liveC.postMessage).toHaveBeenCalledWith(qRestart);
      await dispatch("message", {
        data: {
          type: "coddy-sound-interrupt",
          action: "ack",
          workerId: qRestart.workerId,
          replyToSeq: 0,
        },
        source: { id: liveA.id },
      });
      await dispatch("message", {
        data: {
          type: "coddy-sound-interrupt",
          action: "ack",
          workerId: qRestart.workerId,
          replyToSeq: 0,
        },
        source: { id: liveC.id },
      });
      await restartedInquiry;
      expect(liveC.postMessage).toHaveBeenLastCalledWith(
        expect.objectContaining({
          action: "settled",
          seq: 0,
          workerId: qRestart.workerId,
        }),
      );
    } finally {
      vi.useRealTimers();
    }
  });

  test("retains failed-write mute for joining tabs and audio dispatch gate, rehydrates on restart, and rejects stale replies", async () => {
    const tab3 = client("tab-3");
    windows = [client("tab-1"), client("tab-2"), tab3];
    boot();

    // 1. tab-1 reports failed-write mute; worker retains mute and blocks audio dispatch
    // while still delivering visual notifications without claiming the audio tag or setting silent.
    await dispatch("message", {
      data: { type: "coddy-sound-interrupt", action: "mute", at: Date.now() },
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
      data: { type: "coddy-sound-interrupt", action: "enable", at: Date.now() },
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

    const recovery = dispatch("message", {
      data: { type: "coddy-sound-interrupt", action: "sync" },
      source: { id: "tab-3" },
    });
    await Promise.resolve();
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
    const secondSync = dispatch("message", {
      data: { type: "coddy-sound-interrupt", action: "sync" },
      source: { id: "tab-3" },
    });
    expect(windows[0]!.postMessage).toHaveBeenCalledTimes(1);

    await notify(
      { tag: "while-recovering", kind: "turn_finished", sound: true },
      "tab-3",
    );
    expect(showNotification).toHaveBeenCalledTimes(1);
    expect(showNotification.mock.calls[0]![1]).not.toHaveProperty("silent");
    expect(windows[2]!.postMessage).not.toHaveBeenCalled();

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
    await Promise.all([recovery, secondSync]);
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
    const secondRecovery = dispatch("message", {
      data: { type: "coddy-sound-interrupt", action: "sync" },
      source: { id: "tab-2" },
    });
    await Promise.resolve();
    const query2 = windows[0]!.postMessage.mock.calls[0]![0] as {
      seq: number;
      workerId: string;
    };
    const enableAt = Date.now();
    await dispatch("message", {
      data: { type: "coddy-sound-interrupt", action: "enable", at: enableAt },
      source: { id: "tab-2" },
    });
    await secondRecovery;
    const tab2CallsBeforeStaleReply = windows[1]!.postMessage.mock.calls.length;
    const staleMuteAt = enableAt - 500;
    await dispatch("message", {
      data: {
        type: "coddy-sound-interrupt",
        action: "mute",
        at: staleMuteAt,
        replyToSeq: query2.seq,
        workerId: query2.workerId,
      },
      source: { id: "tab-1" },
    });
    expect(windows[1]!.postMessage).toHaveBeenCalledTimes(
      tab2CallsBeforeStaleReply + 1,
    );
    expect(windows[1]!.postMessage).toHaveBeenLastCalledWith({
      type: "coddy-sound-interrupt",
      action: "enable",
      seq: 1,
      at: enableAt,
      muteAt: staleMuteAt,
      workerId: query2.workerId,
    });
    // Duplicate or older stale mute reply does not re-relay once cutoff is recorded.
    await dispatch("message", {
      data: {
        type: "coddy-sound-interrupt",
        action: "mute",
        at: staleMuteAt,
        replyToSeq: query2.seq,
        workerId: query2.workerId,
      },
      source: { id: "tab-1" },
    });
    expect(windows[1]!.postMessage).toHaveBeenCalledTimes(
      tab2CallsBeforeStaleReply + 1,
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

  test("settles concurrent ready syncs independent of timer, keeps unresponsive peers closed, and resolves joiners missing from stale matchAll snapshots", async () => {
    vi.useFakeTimers();
    const sync = (source: FakeClient) =>
      dispatch("message", {
        data: { type: "coddy-sound-interrupt", action: "sync" },
        source,
      });
    try {
      // 1. Concurrent load: A syncs before B listens (B misses query), then B syncs while A is pending.
      const tabA = client("tab-a");
      const tabB = client("tab-b");
      windows = [tabA, tabB];
      boot();
      const pendingA = sync(tabA);
      await Promise.resolve();
      expect(tabB.postMessage).toHaveBeenCalledExactlyOnceWith(
        expect.objectContaining({ action: "query", seq: 0 }),
      );
      expect(tabA.postMessage).not.toHaveBeenCalled();

      // B sends ready sync without advancing any timer: both settle once immediately and fresh events play.
      await sync(tabB);
      await pendingA;
      expect(tabA.postMessage).toHaveBeenCalledExactlyOnceWith(
        expect.objectContaining({ action: "settled", seq: 0 }),
      );
      expect(tabB.postMessage).toHaveBeenCalledTimes(2);
      expect(tabB.postMessage).toHaveBeenLastCalledWith(
        expect.objectContaining({ action: "settled", seq: 0 }),
      );
      await dispatch("message", {
        data: {
          type: "coddy-notify-sound",
          kind: "turn_finished",
          tag: "coddy:local:sess_a:turn_finished:concurrent-ready",
          env: "local",
        },
        source: tabB,
      });
      expect(tabB.postMessage).toHaveBeenLastCalledWith(
        expect.objectContaining({ type: "coddy-play-sound" }),
      );

      // 2. No early grant when a third unresponsive peer C has not answered yet.
      const peerA = client("peer-a");
      const peerB = client("peer-b");
      const silentC = client("silent-c");
      windows = [peerA, peerB, silentC];
      boot();
      const waitA = sync(peerA);
      await Promise.resolve();
      const waitB = sync(peerB);
      await Promise.resolve();
      expect(peerA.postMessage).not.toHaveBeenCalled();
      expect(peerB.postMessage).toHaveBeenCalledTimes(1); // query only, no settled

      await notify(
        {
          tag: "coddy:local:sess_a:turn_finished:while-c-unanswered",
          kind: "turn_finished",
          sound: true,
        },
        peerA.id,
      );
      expect(showNotification).toHaveBeenCalledTimes(1);
      expect(showNotification.mock.calls[0]![1]).not.toHaveProperty("silent");
      expect(peerA.postMessage).not.toHaveBeenCalled();

      await vi.advanceTimersByTimeAsync(1100);
      await Promise.all([waitA, waitB]);
      expect(peerA.postMessage).not.toHaveBeenCalled();

      // When C finally sends ready sync, every waiting client receives one settled resolution.
      await sync(silentC);
      expect(peerA.postMessage).toHaveBeenCalledExactlyOnceWith(
        expect.objectContaining({ action: "settled", seq: 0 }),
      );
      expect(peerB.postMessage).toHaveBeenLastCalledWith(
        expect.objectContaining({ action: "settled", seq: 0 }),
      );
      expect(silentC.postMessage).toHaveBeenLastCalledWith(
        expect.objectContaining({ action: "settled", seq: 0 }),
      );

      // 3. Joiner B arriving during an in-flight matchAll snapshot that lacks B still receives one settled.
      const first = client("first");
      const lateInSnapshot = client("late-in-snapshot");
      windows = [first];
      boot();
      let resolveMatchAll!: (list: FakeClient[]) => void;
      matchAll.mockImplementationOnce(
        () =>
          new Promise<FakeClient[]>((resolve) => {
            resolveMatchAll = resolve;
          }),
      );
      const firstSync = sync(first);
      const lateSync = sync(lateInSnapshot);
      resolveMatchAll([first]); // stale snapshot lacking lateInSnapshot
      await Promise.all([firstSync, lateSync]);
      expect(first.postMessage).toHaveBeenCalledExactlyOnceWith(
        expect.objectContaining({ action: "settled", seq: 0 }),
      );
      expect(lateInSnapshot.postMessage).toHaveBeenCalledExactlyOnceWith(
        expect.objectContaining({ action: "settled", seq: 0 }),
      );

      // 4. Departed waiter from an earlier cycle is pruned on a subsequent matchAll without stale delivery.
      const holdA = client("hold-a");
      const goneB = client("gone-b");
      const unresponsiveC = client("unresponsive-c");
      const joinD = client("join-d");
      windows = [holdA, unresponsiveC];
      boot();
      let resolveFirstScan!: (list: FakeClient[]) => void;
      matchAll.mockImplementationOnce(
        () =>
          new Promise<FakeClient[]>((resolve) => {
            resolveFirstScan = resolve;
          }),
      );
      const scan1 = sync(holdA);
      const goneSync = sync(goneB);
      resolveFirstScan([holdA, unresponsiveC]);
      await vi.advanceTimersByTimeAsync(1100);
      await Promise.all([scan1, goneSync]);

      // Next inquiry scan no longer sees goneB; pruning removes it before C settles live windows.
      windows = [holdA, unresponsiveC, joinD];
      await sync(joinD);
      await sync(unresponsiveC);
      expect(holdA.postMessage).toHaveBeenCalledExactlyOnceWith(
        expect.objectContaining({ action: "settled", seq: 0 }),
      );
      expect(joinD.postMessage).toHaveBeenCalledExactlyOnceWith(
        expect.objectContaining({ action: "settled", seq: 0 }),
      );
      expect(goneB.postMessage).not.toHaveBeenCalled();

      // 5. Slow clients.matchAll() (>1s) must not invalidate ready syncs, even if B is missing from snapshot.
      const slowA = client("slow-a");
      const slowB = client("slow-b");
      windows = [slowA];
      boot();
      let resolveSlowScan!: (list: FakeClient[]) => void;
      matchAll.mockImplementationOnce(
        () =>
          new Promise<FakeClient[]>((resolve) => {
            resolveSlowScan = resolve;
          }),
      );
      const slowSyncA = sync(slowA);
      const slowSyncB = sync(slowB);
      await vi.advanceTimersByTimeAsync(1250);
      resolveSlowScan([slowA]); // stale snapshot lacking slowB after 1.25s enumeration
      await Promise.all([slowSyncA, slowSyncB]);
      expect(slowA.postMessage).toHaveBeenCalledExactlyOnceWith(
        expect.objectContaining({ action: "settled", seq: 0 }),
      );
      expect(slowB.postMessage).toHaveBeenCalledExactlyOnceWith(
        expect.objectContaining({ action: "settled", seq: 0 }),
      );
      windows = [slowA, slowB];
      await dispatch("message", {
        data: {
          type: "coddy-notify-sound",
          kind: "turn_finished",
          tag: "coddy:local:sess_a:turn_finished:after-slow-enum",
          env: "local",
        },
        source: slowB,
      });
      expect(slowB.postMessage).toHaveBeenLastCalledWith(
        expect.objectContaining({ type: "coddy-play-sound" }),
      );

      // 6. Slow clients.matchAll() with an unresponsive peer bounds only the peer response lease after enumeration.
      const waitSlow = client("wait-slow");
      const silentSlow = client("silent-slow");
      windows = [waitSlow, silentSlow];
      boot();
      let resolveSlowPeerScan!: (list: FakeClient[]) => void;
      matchAll.mockImplementationOnce(
        () =>
          new Promise<FakeClient[]>((resolve) => {
            resolveSlowPeerScan = resolve;
          }),
      );
      const pendingSlowPeer = sync(waitSlow);
      await vi.advanceTimersByTimeAsync(1250);
      resolveSlowPeerScan([waitSlow, silentSlow]);
      await Promise.resolve();
      const slowQuery = silentSlow.postMessage.mock.lastCall![0] as {
        workerId: string;
        seq: number;
      };
      expect(slowQuery).toMatchObject({ action: "query", seq: 0 });
      expect(waitSlow.postMessage).not.toHaveBeenCalled();

      // Visual lane still delivers without silent while sound stays blocked during and after the response lease.
      await vi.advanceTimersByTimeAsync(500);
      await notify(
        {
          tag: "coddy:local:sess_a:turn_finished:slow-peer-visual",
          kind: "turn_finished",
          sound: true,
        },
        waitSlow.id,
      );
      expect(showNotification).toHaveBeenCalledTimes(1);
      expect(showNotification.mock.calls[0]![1]).not.toHaveProperty("silent");
      expect(waitSlow.postMessage).not.toHaveBeenCalled();

      await vi.advanceTimersByTimeAsync(600);
      await pendingSlowPeer;
      expect(waitSlow.postMessage).not.toHaveBeenCalled();

      // Delayed client mute after the lease still denies audio, and explicit later enable restores it.
      await dispatch("message", {
        data: {
          type: "coddy-sound-interrupt",
          action: "mute",
          at: 500,
          workerId: slowQuery.workerId,
          replyToSeq: slowQuery.seq,
        },
        source: silentSlow,
      });
      expect(waitSlow.postMessage).toHaveBeenCalledExactlyOnceWith(
        expect.objectContaining({ action: "mute", seq: 1, at: 500 }),
      );
      await dispatch("message", {
        data: { type: "coddy-sound-interrupt", action: "enable", at: 600 },
        source: waitSlow,
      });
      await dispatch("message", {
        data: {
          type: "coddy-notify-sound",
          kind: "turn_finished",
          tag: "coddy:local:sess_a:turn_finished:after-slow-peer-enable",
          env: "local",
          issuedAt: 650,
        },
        source: waitSlow,
      });
      expect(waitSlow.postMessage).toHaveBeenLastCalledWith(
        expect.objectContaining({ type: "coddy-play-sound", issuedAt: 650 }),
      );
    } finally {
      vi.useRealTimers();
    }
  });

  test("coddy-check-focus rejects while muted, unresolved, or invalidated by a newer focus interrupt", async () => {
    const checkFocus = async (extra: Record<string, unknown> = {}) => {
      const port = { postMessage: vi.fn() };
      await dispatch("message", {
        data: { type: "coddy-check-focus", ...extra },
        ports: [port],
      });
      return port.postMessage.mock.calls[0]?.[0] as { focused: boolean };
    };

    // Unresolved inquiry rejects final focus probe even when no window is focused.
    const tab1 = windows[0]!;
    const tab2 = windows[1]!;
    const pendingSync = dispatch("message", {
      data: { type: "coddy-sound-interrupt", action: "sync" },
      source: tab1,
    });
    await Promise.resolve();
    expect(await checkFocus({ issuedAt: 100, interruptEpoch: 0 })).toEqual({
      focused: true,
    });
    const query = tab2.postMessage.mock.lastCall![0] as {
      workerId: string;
      seq: number;
    };
    await dispatch("message", {
      data: {
        type: "coddy-sound-interrupt",
        action: "ack",
        workerId: query.workerId,
        replyToSeq: query.seq,
      },
      source: tab2,
    });
    await pendingSync;
    expect(await checkFocus({ issuedAt: 100, interruptEpoch: 0 })).toEqual({
      focused: false,
    });

    // Timestamped attention rejects earlier issuedAt while allowing newer issuedAt.
    await dispatch("message", {
      data: { type: "coddy-sound-interrupt", action: "attention", at: 200 },
      source: tab2,
    });
    expect(await checkFocus({ issuedAt: 150, interruptEpoch: 0 })).toEqual({
      focused: true,
    });
    expect(await checkFocus({ issuedAt: 200, interruptEpoch: 0 })).toEqual({
      focused: true,
    });
    expect(await checkFocus({ issuedAt: 250, interruptEpoch: 0 })).toEqual({
      focused: false,
    });

    // Legacy un-timestamped attention advances interruptEpoch and rejects older grants.
    await dispatch("message", {
      data: { type: "coddy-sound-interrupt", action: "attention" },
      source: tab2,
    });
    expect(await checkFocus({ issuedAt: 250, interruptEpoch: 0 })).toEqual({
      focused: true,
    });
    expect(await checkFocus({ issuedAt: 250, interruptEpoch: 1 })).toEqual({
      focused: false,
    });

    // Active worker mute rejects final probe until explicit newer enable clears it.
    await dispatch("message", {
      data: { type: "coddy-sound-interrupt", action: "mute", at: 300 },
      source: tab2,
    });
    expect(await checkFocus({ issuedAt: 350, interruptEpoch: 1 })).toEqual({
      focused: true,
    });
    await dispatch("message", {
      data: { type: "coddy-sound-interrupt", action: "enable", at: 400 },
      source: tab2,
    });
    // A renewed opt-in cannot revive a grant issued before the opt-out.
    expect(await checkFocus({ issuedAt: 250, interruptEpoch: 1 })).toEqual({
      focused: true,
    });
    // A delayed occurrence issued while muted cannot play after re-enabling.
    expect(await checkFocus({ issuedAt: 350, interruptEpoch: 1 })).toEqual({
      focused: true,
    });
    expect(await checkFocus({ issuedAt: 450, interruptEpoch: 1 })).toEqual({
      focused: false,
    });

    // Grant path enforces the same monotone interval cutoff (including during mute) before issuing PLAY_SOUND.
    tab1.postMessage.mockClear();
    await dispatch("message", {
      data: {
        type: "coddy-notify-sound",
        kind: "turn_finished",
        tag: "coddy:local:sess_a:turn_finished:pre-mute-grant",
        env: "local",
        issuedAt: 250,
      },
      source: tab1,
    });
    await dispatch("message", {
      data: {
        type: "coddy-notify-sound",
        kind: "turn_finished",
        tag: "coddy:local:sess_a:turn_finished:during-mute-grant",
        env: "local",
        issuedAt: 350,
      },
      source: tab1,
    });
    expect(tab1.postMessage).not.toHaveBeenCalled();
    await dispatch("message", {
      data: {
        type: "coddy-notify-sound",
        kind: "turn_finished",
        tag: "coddy:local:sess_a:turn_finished:post-enable-grant",
        env: "local",
        issuedAt: 450,
      },
      source: tab1,
    });
    expect(tab1.postMessage).toHaveBeenCalledExactlyOnceWith(
      expect.objectContaining({
        type: "coddy-play-sound",
        issuedAt: 450,
        interruptEpoch: 1,
      }),
    );

    // Out-of-order enable@600 followed by mute@500 keeps state enabled, relays cutoff@500
    // at the existing seq without demoting ON, and ignores duplicate/older cutoffs or invalid muteAt.
    tab1.postMessage.mockClear();
    await dispatch("message", {
      data: { type: "coddy-sound-interrupt", action: "enable", at: 600 },
      source: tab2,
    });
    const enableAfter300 = tab1.postMessage.mock.lastCall![0] as {
      seq: number;
      workerId: string;
    };
    expect(enableAfter300).toEqual({
      type: "coddy-sound-interrupt",
      action: "enable",
      seq: 3,
      at: 600,
      muteAt: 300,
      workerId: expect.any(String),
    });
    // Redundant enable@600 without a distinct mute and stale historical mute@350 preserve live 450.
    expect(await checkFocus({ issuedAt: 450, interruptEpoch: 1 })).toEqual({
      focused: false,
    });
    await dispatch("message", {
      data: { type: "coddy-sound-interrupt", action: "mute", at: 350 },
      source: tab2,
    });
    expect(tab1.postMessage).toHaveBeenCalledTimes(1);
    expect(await checkFocus({ issuedAt: 450, interruptEpoch: 1 })).toEqual({
      focused: false,
    });
    await dispatch("message", {
      data: { type: "coddy-sound-interrupt", action: "mute", at: 500 },
      source: tab2,
    });
    expect(tab1.postMessage).toHaveBeenCalledTimes(2);
    expect(tab1.postMessage).toHaveBeenLastCalledWith({
      type: "coddy-sound-interrupt",
      action: "enable",
      seq: 3,
      at: 600,
      muteAt: 500,
      workerId: enableAfter300.workerId,
    });
    await dispatch("message", {
      data: { type: "coddy-sound-interrupt", action: "mute", at: 490 },
      source: tab2,
    });
    await dispatch("message", {
      data: {
        type: "coddy-sound-interrupt",
        action: "enable",
        at: 620,
        muteAt: 700,
      },
      source: tab2,
    });
    expect(tab1.postMessage).toHaveBeenCalledTimes(2);
    expect(await checkFocus({ issuedAt: 480, interruptEpoch: 1 })).toEqual({
      focused: true,
    });
    expect(await checkFocus({ issuedAt: 550, interruptEpoch: 1 })).toEqual({
      focused: true,
    });
    expect(await checkFocus({ issuedAt: 650, interruptEpoch: 1 })).toEqual({
      focused: false,
    });
    tab1.postMessage.mockClear();
    await dispatch("message", {
      data: {
        type: "coddy-notify-sound",
        kind: "turn_finished",
        tag: "coddy:local:sess_a:turn_finished:ooo-pre-mute",
        env: "local",
        issuedAt: 480,
      },
      source: tab1,
    });
    await dispatch("message", {
      data: {
        type: "coddy-notify-sound",
        kind: "turn_finished",
        tag: "coddy:local:sess_a:turn_finished:ooo-during-mute",
        env: "local",
        issuedAt: 550,
      },
      source: tab1,
    });
    expect(tab1.postMessage).not.toHaveBeenCalled();
    await dispatch("message", {
      data: {
        type: "coddy-notify-sound",
        kind: "turn_finished",
        tag: "coddy:local:sess_a:turn_finished:ooo-post-enable",
        env: "local",
        issuedAt: 650,
      },
      source: tab1,
    });
    expect(tab1.postMessage).toHaveBeenCalledExactlyOnceWith(
      expect.objectContaining({ type: "coddy-play-sound", issuedAt: 650 }),
    );

    // Sync with muteAt preserves unresolved inquiry admission and propagates cutoff on settle.
    const tabA = client("tab-a");
    const tabB = client("tab-b");
    windows = [tabA, tabB];
    boot();
    const pendingCutoffSync = dispatch("message", {
      data: { type: "coddy-sound-interrupt", action: "sync", muteAt: 420 },
      source: tabA,
    });
    await Promise.resolve();
    expect(tabA.postMessage).not.toHaveBeenCalled();
    const cutoffQuery = tabB.postMessage.mock.lastCall![0] as {
      action: string;
      seq: number;
      muteAt: number;
      workerId: string;
    };
    expect(cutoffQuery).toEqual({
      type: "coddy-sound-interrupt",
      action: "query",
      seq: 0,
      muteAt: 420,
      workerId: expect.any(String),
    });
    await dispatch("message", {
      data: {
        type: "coddy-sound-interrupt",
        action: "ack",
        replyToSeq: 0,
        workerId: cutoffQuery.workerId,
      },
      source: tabB,
    });
    await pendingCutoffSync;
    expect(tabA.postMessage).toHaveBeenCalledExactlyOnceWith({
      type: "coddy-sound-interrupt",
      action: "settled",
      seq: 0,
      muteAt: 420,
      workerId: cutoffQuery.workerId,
    });
  });
});
