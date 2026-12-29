import { readFileSync } from "node:fs";
import path from "node:path";
import { afterEach, beforeEach, describe, expect, test, vi } from "vitest";
import {
  ATTENTION_EVENT,
  CODDY_UI_NOTIFY_COOKIE,
  SW_CHECK_FOCUS,
  SW_NOTIFY,
  SW_NOTIFY_SOUND,
  SW_PLAY_SOUND,
  adoptServiceWorker,
  disableNotifications,
  emitOpen,
  emitPlaySound,
  enableNotifications,
  noticeTag,
  notificationSupport,
  notificationsActive,
  notifyAttention,
  onNotificationOpen,
  readNotifyCookie,
  type AttentionNotice,
} from "./notifications";
import {
  registerServiceWorker,
  resetServiceWorkerForTests,
} from "./serviceWorker";
import {
  replaceCustomSound,
  resetNotificationSoundsForTests,
  setNotificationSounds,
} from "./notificationSounds";
import { envStorageSuffix } from "../env/remoteEnv";
import {
  installFakeAudio,
  installFakeIndexedDb,
  installFakeNotification,
  makeAudioFile,
  restorePageAttention,
  setPageAttention,
  type FakeNotificationClass,
} from "./notifications.fakes";

const notice: AttentionNotice = {
  kind: "turn_finished",
  sessionId: "sess_a",
  key: "2026-10-10T10:00:00Z",
  title: "Fix the build",
  body: "The agent finished its turn.",
};

let Fake: FakeNotificationClass;

beforeEach(() => {
  Fake = installFakeNotification("granted");
  resetNotificationSoundsForTests();
  document.cookie = `${CODDY_UI_NOTIFY_COOKIE}=; Path=/; Max-Age=0`;
  setPageAttention(false);
});

afterEach(() => {
  resetServiceWorkerForTests();
  adoptServiceWorker(null);
  resetNotificationSoundsForTests();
  vi.unstubAllGlobals();
  vi.useRealTimers();
  restorePageAttention();
  document.cookie = `${CODDY_UI_NOTIFY_COOKIE}=; Path=/; Max-Age=0`;
});

describe("notificationSupport", () => {
  test("names what the browser allows", () => {
    expect(notificationSupport()).toBe("granted");
    Fake.permission = "denied";
    expect(notificationSupport()).toBe("denied");
    Fake.permission = "default";
    expect(notificationSupport()).toBe("default");
  });

  test("tells an insecure page from a browser without notifications", () => {
    vi.stubGlobal("Notification", undefined);
    // jsdom has no isSecureContext of its own.
    const secure = (value: boolean) =>
      Object.defineProperty(window, "isSecureContext", {
        configurable: true,
        get: () => value,
      });
    try {
      secure(false);
      expect(notificationSupport()).toBe("insecure");
      secure(true);
      expect(notificationSupport()).toBe("unsupported");
    } finally {
      delete (window as { isSecureContext?: boolean }).isSecureContext;
    }
  });
});

describe("the switch", () => {
  test("turning it on asks the browser once and remembers a yes", async () => {
    Fake.permission = "default";
    Fake.requestPermission.mockImplementation(async () => {
      Fake.permission = "granted";
      return "granted";
    });
    expect(await enableNotifications()).toBe("granted");
    expect(Fake.requestPermission).toHaveBeenCalledTimes(1);
    expect(readNotifyCookie()).toBe(true);
    expect(notificationsActive()).toBe(true);

    disableNotifications();
    expect(readNotifyCookie()).toBe(false);
    expect(notificationsActive()).toBe(false);
  });

  test("a refusal leaves it off", async () => {
    Fake.permission = "default";
    Fake.requestPermission.mockImplementation(async () => {
      Fake.permission = "denied";
      return "denied";
    });
    expect(await enableNotifications()).toBe("denied");
    expect(readNotifyCookie()).toBe(false);
  });

  test("a browser that took the permission back turns it off", async () => {
    await enableNotifications();
    expect(notificationsActive()).toBe(true);
    Fake.permission = "denied";
    expect(notificationsActive()).toBe(false);
  });
});

describe("notifyAttention", () => {
  test("says nothing while the switch is off", () => {
    expect(notifyAttention(notice)).toBe(false);
    expect(Fake.instances).toHaveLength(0);
  });

  test("says nothing while the person looks at the page", async () => {
    await enableNotifications();
    setPageAttention(true);
    expect(notifyAttention(notice)).toBe(false);
    expect(Fake.instances).toHaveLength(0);
  });

  test("hands the notice to the service worker with a tag every tab builds alike", async () => {
    await enableNotifications();
    const postMessage = vi.fn();
    adoptServiceWorker({
      active: { postMessage },
    } as unknown as ServiceWorkerRegistration);

    expect(notifyAttention(notice)).toBe(true);
    const env = envStorageSuffix();
    expect(postMessage).toHaveBeenCalledWith(
      expect.objectContaining({
        type: SW_NOTIFY,
        title: "Fix the build",
        body: "The agent finished its turn.",
        tag: `coddy:${env}:sess_a:turn_finished:2026-10-10T10:00:00Z`,
        sessionId: "sess_a",
        env,
        url: `${window.location.origin}/#/s/sess_a`,
      }),
    );
    expect(noticeTag(notice, env)).toBe(
      `coddy:${env}:sess_a:turn_finished:2026-10-10T10:00:00Z`,
    );
    expect(Fake.instances).toHaveLength(0);
  });

  test("without a service worker the page shows it, and a click opens the chat", async () => {
    await enableNotifications();
    const opened: string[] = [];
    const off = onNotificationOpen((sid) => opened.push(sid));
    const focus = vi.spyOn(window, "focus").mockImplementation(() => {});

    expect(notifyAttention(notice)).toBe(true);
    expect(Fake.instances).toHaveLength(1);
    const shown = Fake.instances[0]!;
    expect(shown.title).toBe("Fix the build");
    expect(shown.options.body).toBe("The agent finished its turn.");
    expect(shown.options.icon).toBe("/icon-192.png");

    shown.onclick?.(new Event("click"));
    expect(focus).toHaveBeenCalled();
    expect(opened).toEqual(["sess_a"]);
    expect(shown.close).toHaveBeenCalled();
    off();
    focus.mockRestore();
  });

  test("a click on a notice of another environment opens nothing here", () => {
    const opened: string[] = [];
    const off = onNotificationOpen((sid) => opened.push(sid));
    emitOpen("sess_a", "remote:https://elsewhere.example");
    emitOpen("sess_a", envStorageSuffix());
    expect(opened).toEqual(["sess_a"]);
    off();
  });

  test("sound-only via service worker sends distinct message with no title and no dashboard event", () => {
    Fake.permission = "denied";
    setNotificationSounds(true);
    const postMessage = vi.fn();
    adoptServiceWorker({
      active: { postMessage },
    } as unknown as ServiceWorkerRegistration);
    const onAttention = vi.fn();
    window.addEventListener(ATTENTION_EVENT, onAttention);

    expect(notifyAttention(notice)).toBe(true);
    const env = envStorageSuffix();
    expect(postMessage).toHaveBeenCalledWith({
      type: SW_NOTIFY_SOUND,
      kind: "turn_finished",
      tag: noticeTag(notice, env),
      env,
    });
    expect(onAttention).not.toHaveBeenCalled();
    expect(Fake.instances).toHaveLength(0);
    window.removeEventListener(ATTENTION_EVENT, onAttention);
  });

  test("combined visual and sound via service worker includes kind and sound flag", async () => {
    await enableNotifications();
    setNotificationSounds(true);
    const postMessage = vi.fn();
    adoptServiceWorker({
      active: { postMessage },
    } as unknown as ServiceWorkerRegistration);

    expect(notifyAttention(notice)).toBe(true);
    expect(postMessage).toHaveBeenCalledWith(
      expect.objectContaining({
        type: SW_NOTIFY,
        title: "Fix the build",
        kind: "turn_finished",
        sound: true,
      }),
    );
  });

  test("without a service worker, sound plays locally even when Notification is denied", async () => {
    const audio = installFakeAudio();
    Fake.permission = "denied";
    setNotificationSounds(true);
    const onAttention = vi.fn();
    window.addEventListener(ATTENTION_EVENT, onAttention);

    expect(notifyAttention(notice)).toBe(true);
    await vi.waitFor(() => expect(audio.oscillators.length).toBeGreaterThan(0));
    expect(Fake.instances).toHaveLength(0);
    expect(onAttention).not.toHaveBeenCalled();
    window.removeEventListener(ATTENTION_EVENT, onAttention);
  });

  test("direct combined notice passes silent and still delivers visual when audio fails", async () => {
    installFakeAudio({ throwOnConstruct: true });
    await enableNotifications();
    setNotificationSounds(true);

    expect(notifyAttention(notice)).toBe(true);
    expect(Fake.instances).toHaveLength(1);
    expect(Fake.instances[0]!.options.silent).toBe(true);
  });

  test("emitPlaySound validates kind, environment, mute state and attention", async () => {
    const audio = installFakeAudio();
    setNotificationSounds(true);

    emitPlaySound("not_a_kind", envStorageSuffix());
    emitPlaySound("turn_finished", "remote:https://other.example");
    setPageAttention(true);
    emitPlaySound("turn_finished", envStorageSuffix());
    await Promise.resolve();
    await Promise.resolve();
    expect(audio.oscillators).toHaveLength(0);

    setPageAttention(false);
    emitPlaySound("turn_finished", envStorageSuffix());
    await vi.waitFor(() => expect(audio.oscillators.length).toBeGreaterThan(0));
  });

  test("registerServiceWorker routes SW_PLAY_SOUND messages for this environment to playback", async () => {
    const audio = installFakeAudio();
    const swTarget = new EventTarget();
    const register = vi.fn(async () => ({ active: null }));
    Object.defineProperty(window, "isSecureContext", {
      configurable: true,
      get: () => true,
    });
    const originalSw = navigator.serviceWorker;
    Object.defineProperty(navigator, "serviceWorker", {
      configurable: true,
      value: Object.assign(swTarget, { register }),
    });
    try {
      setNotificationSounds(true);
      registerServiceWorker();
      swTarget.dispatchEvent(
        new MessageEvent("message", {
          data: {
            type: SW_PLAY_SOUND,
            kind: "question",
            env: envStorageSuffix(),
          },
        }),
      );
      await vi.waitFor(() =>
        expect(audio.oscillators.length).toBeGreaterThan(0),
      );
    } finally {
      delete (window as { isSecureContext?: boolean }).isSecureContext;
      Object.defineProperty(navigator, "serviceWorker", {
        configurable: true,
        value: originalSw,
      });
    }
  });
});

function deferred<T>() {
  let resolve!: (value: T) => void;
  let reject!: (reason?: unknown) => void;
  const promise = new Promise<T>((res, rej) => {
    resolve = res;
    reject = rej;
  });
  return { promise, resolve, reject };
}

function installRealServiceWorkerBridge(tabIds: [string, ...string[]]) {
  const swSource = readFileSync(
    path.resolve(import.meta.dirname, "../../../public/sw.js"),
    "utf8",
  );
  const listeners = new Map<string, (event: unknown) => void>();
  const swTarget = new EventTarget();
  const pendingWaitUntil: Promise<unknown>[] = [];
  const showNotification = vi.fn(async () => {});

  const worker = {
    postMessage: vi.fn((data: unknown, transfer?: Transferable[]) => {
      const ports = Array.isArray(transfer) ? transfer : [];
      listeners.get("message")?.({
        data,
        source: { id: tabIds[0] },
        ports,
        waitUntil: (p: Promise<unknown>) => {
          pendingWaitUntil.push(p);
        },
      });
    }),
  };

  const windows = tabIds.map((id) => ({
    id,
    focused: false,
    focus: vi.fn(async () => {}),
    postMessage: vi.fn((data: unknown) => {
      if (id === tabIds[0]) {
        const event = new MessageEvent("message", { data });
        Object.defineProperty(event, "source", { value: worker });
        swTarget.dispatchEvent(event);
      }
    }),
  }));

  const matchAll = vi.fn(async () => windows);
  const selfScope = {
    addEventListener: (type: string, fn: (event: unknown) => void) =>
      listeners.set(type, fn),
    skipWaiting: vi.fn(),
    clients: {
      matchAll,
      claim: vi.fn(async () => {}),
      openWindow: vi.fn(async () => null),
    },
    registration: { showNotification },
  };
  new Function("self", swSource)(selfScope);

  const originalSw = navigator.serviceWorker;
  Object.defineProperty(window, "isSecureContext", {
    configurable: true,
    get: () => true,
  });
  const register = vi.fn(async () => ({
    active: worker,
  }));
  Object.defineProperty(navigator, "serviceWorker", {
    configurable: true,
    value: Object.assign(swTarget, { register, controller: worker }),
  });
  registerServiceWorker();
  adoptServiceWorker({
    active: worker,
  } as unknown as ServiceWorkerRegistration);

  return {
    windows,
    worker,
    matchAll,
    showNotification,
    postFromTab(tabId: string, data: unknown) {
      let pending: Promise<unknown> = Promise.resolve();
      listeners.get("message")?.({
        data,
        source: { id: tabId },
        ports: [],
        waitUntil: (p: Promise<unknown>) => {
          pending = p;
        },
      });
      return pending;
    },
    async flushWorker() {
      await Promise.all(pendingWaitUntil.splice(0));
    },
    cleanup() {
      delete (window as { isSecureContext?: boolean }).isSecureContext;
      Object.defineProperty(navigator, "serviceWorker", {
        configurable: true,
        value: originalSw,
      });
    },
  };
}

describe("service worker sound handoff", () => {
  test("plays two overlapping same-kind events with distinct tags while deduplicating same-tag repeats", async () => {
    installFakeIndexedDb();
    const pendingDecodes: Array<ReturnType<typeof deferred<AudioBuffer>>> = [];
    let holdDecodes = false;
    const makeBuffer = () =>
      ({
        duration: 0.37,
        length: 16384,
        sampleRate: 44100,
        numberOfChannels: 1,
      }) as unknown as AudioBuffer;
    const audio = installFakeAudio({
      decode: async () => {
        if (!holdDecodes) return makeBuffer();
        const gate = deferred<AudioBuffer>();
        pendingDecodes.push(gate);
        return await gate.promise;
      },
    });
    const sw = installRealServiceWorkerBridge(["tab-1", "tab-2"]);
    try {
      setNotificationSounds(true);
      await replaceCustomSound(
        "turn_finished",
        makeAudioFile("done.wav", new Uint8Array([1, 2, 3, 4])),
      );

      holdDecodes = true;
      const firstNotice: AttentionNotice = { ...notice, key: "t1" };
      const secondNotice: AttentionNotice = { ...notice, key: "t2" };

      expect(notifyAttention(firstNotice)).toBe(true);
      await vi.waitFor(() => expect(pendingDecodes).toHaveLength(1));

      // Duplicate of t1 from the second tab is suppressed by SW tag dedup.
      await sw.postFromTab("tab-2", {
        type: SW_NOTIFY_SOUND,
        kind: "turn_finished",
        tag: noticeTag(firstNotice, envStorageSuffix()),
        env: envStorageSuffix(),
      });
      expect(sw.windows[1]!.postMessage).not.toHaveBeenCalled();

      // Second distinct event of the same kind arrives while first decode is still held.
      expect(notifyAttention(secondNotice)).toBe(true);
      await vi.waitFor(() => expect(pendingDecodes).toHaveLength(2));
      expect(sw.windows[0]!.postMessage).toHaveBeenCalledTimes(2);

      // Releasing both decodes starts both AudioBufferSourceNodes without cancelling either.
      pendingDecodes[0]!.resolve(makeBuffer());
      pendingDecodes[1]!.resolve(makeBuffer());
      await vi.waitFor(() => expect(audio.bufferSources).toHaveLength(2));
      expect(audio.bufferSources[0]!.started).toBe(true);
      expect(audio.bufferSources[0]!.stopped).toBe(false);
      expect(audio.bufferSources[1]!.started).toBe(true);
      expect(audio.bufferSources[1]!.stopped).toBe(false);
    } finally {
      sw.cleanup();
    }
  });

  test("suppresses delayed decode and fallback when another tab gains focus, retains same-tag suppression, and allows later background events", async () => {
    installFakeIndexedDb();
    const pendingDecodes: Array<ReturnType<typeof deferred<AudioBuffer>>> = [];
    let holdDecodes = false;
    const makeBuffer = () =>
      ({
        duration: 0.37,
        length: 16384,
        sampleRate: 44100,
        numberOfChannels: 1,
      }) as unknown as AudioBuffer;
    const audio = installFakeAudio({
      decode: async () => {
        if (!holdDecodes) return makeBuffer();
        const gate = deferred<AudioBuffer>();
        pendingDecodes.push(gate);
        return await gate.promise;
      },
    });
    const sw = installRealServiceWorkerBridge(["tab-1", "tab-2"]);
    try {
      setNotificationSounds(true);
      await replaceCustomSound(
        "turn_finished",
        makeAudioFile("done.wav", new Uint8Array([1, 2, 3, 4])),
      );

      // Event 1 authorized while both tabs are hidden; tab-2 gains focus while decode is pending.
      holdDecodes = true;
      const firstNotice: AttentionNotice = { ...notice, key: "t1" };
      expect(notifyAttention(firstNotice)).toBe(true);
      await vi.waitFor(() => expect(pendingDecodes).toHaveLength(1));

      sw.windows[1]!.focused = true;
      const checkCallsBefore = sw.worker.postMessage.mock.calls.filter(
        (call) => (call[0] as { type?: string })?.type === SW_CHECK_FOCUS,
      ).length;
      pendingDecodes[0]!.resolve(makeBuffer());
      await vi.waitFor(() => {
        const checkCalls = sw.worker.postMessage.mock.calls.filter(
          (call) => (call[0] as { type?: string })?.type === SW_CHECK_FOCUS,
        ).length;
        expect(checkCalls).toBe(checkCallsBefore + 1);
      });
      await sw.flushWorker();
      expect(sw.matchAll).toHaveBeenLastCalledWith({
        type: "window",
        includeUncontrolled: true,
      });
      expect(audio.bufferSources).toHaveLength(0);
      expect(audio.oscillators).toHaveLength(0);

      // Failed decode (fallback cue path) is also suppressed when another tab takes focus.
      sw.windows[1]!.focused = false;
      const fallbackNotice: AttentionNotice = { ...notice, key: "t-fallback" };
      expect(notifyAttention(fallbackNotice)).toBe(true);
      await vi.waitFor(() => expect(pendingDecodes).toHaveLength(2));
      sw.windows[1]!.focused = true;
      pendingDecodes[1]!.reject(new Error("corrupt wav"));
      await vi.waitFor(() => {
        const checkCalls = sw.worker.postMessage.mock.calls.filter(
          (call) => (call[0] as { type?: string })?.type === SW_CHECK_FOCUS,
        ).length;
        expect(checkCalls).toBe(checkCallsBefore + 2);
      });
      await sw.flushWorker();
      expect(audio.bufferSources).toHaveLength(0);
      expect(audio.oscillators).toHaveLength(0);

      // Once tab-2 unfocuses again, same tag t1 stays suppressed (no reclaim), while a new tag plays.
      sw.windows[1]!.focused = false;
      await sw.postFromTab("tab-2", {
        type: SW_NOTIFY_SOUND,
        kind: "turn_finished",
        tag: noticeTag(firstNotice, envStorageSuffix()),
        env: envStorageSuffix(),
      });
      expect(sw.windows[1]!.postMessage).not.toHaveBeenCalled();

      holdDecodes = false;
      const laterNotice: AttentionNotice = { ...notice, key: "t2" };
      expect(notifyAttention(laterNotice)).toBe(true);
      await vi.waitFor(() => expect(audio.bufferSources).toHaveLength(1));
      expect(audio.bufferSources[0]!.started).toBe(true);
    } finally {
      sw.cleanup();
    }
  });

  test("focus revalidation fails closed on timeout or missing worker while staying compatible with legacy workers", async () => {
    vi.useFakeTimers();
    const audio = installFakeAudio();
    setNotificationSounds(true);
    const env = envStorageSuffix();

    // Unresponsive worker fails closed once the bounded timeout elapses.
    const hangingWorker = { postMessage: vi.fn() };
    const timedOut = emitPlaySound("turn_finished", env, {
      checkFocus: true,
      worker: hangingWorker,
    });
    await vi.advanceTimersByTimeAsync(300);
    expect(await timedOut).toBe(false);
    expect(hangingWorker.postMessage).toHaveBeenCalledWith(
      { type: SW_CHECK_FOCUS },
      expect.any(Array),
    );
    expect(audio.oscillators).toHaveLength(0);

    // Missing worker handle with checkFocus=true also fails closed.
    expect(
      await emitPlaySound("turn_finished", env, {
        checkFocus: true,
        worker: null,
      }),
    ).toBe(false);
    expect(audio.oscillators).toHaveLength(0);

    // Legacy active worker message without checkFocus still plays via local guards.
    expect(
      await emitPlaySound("turn_finished", env, {
        checkFocus: false,
        worker: hangingWorker,
      }),
    ).toBe(true);
    expect(audio.oscillators.length).toBeGreaterThan(0);
  });
});
