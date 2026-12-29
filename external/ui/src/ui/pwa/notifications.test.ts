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
  noticeSoundKey,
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
  CODDY_UI_NOTIFY_SOUNDS_ATTENTION_KEY,
  CODDY_UI_NOTIFY_SOUNDS_STORAGE_KEY,
  SW_SOUND_INTERRUPT,
  currentNotificationEventGeneration,
  installNotificationAudioActivation,
  nextNotificationActionTime,
  notificationSoundsActive,
  previewNotificationSound,
  readNotificationSoundsPreference,
  replaceCustomSound,
  resetNotificationSoundsForTests,
  setNotificationActionClockForTests,
  setNotificationSounds,
  subscribeNotificationSoundsState,
} from "./notificationSounds";
import { envStorageSuffix } from "../env/remoteEnv";
import {
  installFakeAudio,
  installFakeBroadcastChannel,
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

  test("a rejected worker sound handoff does not interrupt other alerts", () => {
    Fake.permission = "denied";
    setNotificationSounds(true);
    const postMessage = vi.fn(() => {
      throw new DOMException("Worker unavailable", "InvalidStateError");
    });
    adoptServiceWorker({
      active: { postMessage },
    } as unknown as ServiceWorkerRegistration);
    expect(notifyAttention(notice)).toBe(false);
    expect(postMessage).toHaveBeenCalledWith(
      expect.objectContaining({ type: SW_NOTIFY_SOUND }),
    );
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
      soundKey: noticeSoundKey(notice, env),
      env,
      eventGeneration: expect.any(Number),
      issuedAt: expect.any(Number),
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
    const env = envStorageSuffix();
    expect(postMessage).toHaveBeenCalledWith(
      expect.objectContaining({
        type: SW_NOTIFY,
        title: "Fix the build",
        kind: "turn_finished",
        sound: true,
        soundKey: noticeSoundKey(notice, env),
        eventGeneration: expect.any(Number),
      }),
    );
  });

  test("a page without a worker hands off the same audible occurrence only once", async () => {
    const audio = installFakeAudio();
    const now = vi.spyOn(Date, "now").mockReturnValue(1000);
    try {
      Fake.permission = "denied";
      setNotificationSounds(true);
      const current = { ...notice, key: "local-one" };
      expect(notifyAttention(current)).toBe(true);
      expect(notifyAttention(current)).toBe(false);
      expect(notifyAttention({ ...current, kind: "turn_failed" })).toBe(false);
      expect(notifyAttention({ ...notice, key: "local-two" })).toBe(true);
      await vi.waitFor(() => expect(audio.oscillators).toHaveLength(4));

      Fake.permission = "granted";
      await enableNotifications();
      now.mockReturnValue(31000);
      expect(notifyAttention({ ...current, kind: "turn_failed" })).toBe(true);
      expect(Fake.instances).toHaveLength(1);
      expect(Fake.instances[0]!.options.silent).toBe(true);

      now.mockReturnValue(31001);
      expect(notifyAttention(current)).toBe(true);
      await vi.waitFor(() => expect(audio.oscillators).toHaveLength(6));
    } finally {
      now.mockRestore();
    }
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

  test("visual notification still succeeds when localStorage is unavailable or throws", async () => {
    await enableNotifications();
    const originalDescriptor = Object.getOwnPropertyDescriptor(
      window,
      "localStorage",
    );
    try {
      Object.defineProperty(window, "localStorage", {
        configurable: true,
        get() {
          throw new DOMException("Storage disabled", "SecurityError");
        },
      });
      expect(notifyAttention(notice)).toBe(true);
      expect(Fake.instances).toHaveLength(1);
      expect(Fake.instances[0]!.options.silent).toBeUndefined();
    } finally {
      if (originalDescriptor) {
        Object.defineProperty(window, "localStorage", originalDescriptor);
      }
    }
  });

  test("emitPlaySound validates kind, environment, event generation, mute state and attention", async () => {
    const audio = installFakeAudio();
    const sw = installRealServiceWorkerBridge(["tab-1", "tab-2"]);
    try {
      setNotificationSounds(true);
      const env = envStorageSuffix();
      const generation = currentNotificationEventGeneration();

      expect(
        await emitPlaySound("not_a_kind", env, {
          eventGeneration: generation,
          worker: sw.worker,
        }),
      ).toBe(false);
      expect(
        await emitPlaySound("turn_finished", "remote:https://other.example", {
          eventGeneration: generation,
          worker: sw.worker,
        }),
      ).toBe(false);
      expect(
        await emitPlaySound("turn_finished", env, {
          worker: sw.worker,
        }),
      ).toBe(false);
      expect(
        await emitPlaySound("turn_finished", env, {
          eventGeneration: generation - 1,
          worker: sw.worker,
        }),
      ).toBe(false);
      setPageAttention(true);
      expect(
        await emitPlaySound("turn_finished", env, {
          eventGeneration: generation,
          worker: sw.worker,
        }),
      ).toBe(false);
      expect(audio.oscillators).toHaveLength(0);

      setPageAttention(false);
      expect(
        await emitPlaySound("turn_finished", env, {
          eventGeneration: generation,
          worker: sw.worker,
        }),
      ).toBe(true);
      expect(audio.oscillators.length).toBeGreaterThan(0);
    } finally {
      sw.cleanup();
    }
  });

  test("registerServiceWorker routes SW_PLAY_SOUND messages for this environment to playback", async () => {
    const audio = installFakeAudio();
    const sw = installRealServiceWorkerBridge(["tab-1", "tab-2"]);
    try {
      setNotificationSounds(true);
      const env = envStorageSuffix();
      const generation = currentNotificationEventGeneration();

      // Messages missing a valid eventGeneration are ignored.
      sw.windows[0]!.postMessage({
        type: SW_PLAY_SOUND,
        kind: "question",
        env,
      });
      await Promise.resolve();
      await Promise.resolve();
      expect(audio.oscillators).toHaveLength(0);

      // Valid worker-authorized message with matching generation plays after focus check.
      sw.windows[0]!.postMessage({
        type: SW_PLAY_SOUND,
        kind: "question",
        env,
        eventGeneration: generation,
      });
      await vi.waitFor(() =>
        expect(audio.oscillators.length).toBeGreaterThan(0),
      );
    } finally {
      sw.cleanup();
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

function installRealServiceWorkerBridge(
  tabIds: [string, ...string[]],
  options: { controller?: boolean } = {},
) {
  const swSource = readFileSync(
    path.resolve(import.meta.dirname, "../../../public/sw.js"),
    "utf8",
  );
  const listeners = new Map<string, (event: unknown) => void>();
  const swTarget = new EventTarget();
  let pageId = tabIds[0];
  const pendingWaitUntil: Promise<unknown>[] = [];
  const showNotification = vi.fn(
    async (_title: string, _options?: NotificationOptions) => {},
  );

  const worker = {
    postMessage: vi.fn(
      (
        data: unknown,
        transfer?: Transferable[] | StructuredSerializeOptions,
      ) => {
        const ports = Array.isArray(transfer) ? transfer : [];
        listeners.get("message")?.({
          data,
          source: { id: pageId },
          ports,
          waitUntil: (p: Promise<unknown>) => {
            pendingWaitUntil.push(p);
          },
        });
      },
    ),
  };

  const windows = tabIds.map((id) => ({
    id,
    focused: false,
    focus: vi.fn(async () => {}),
    postMessage: vi.fn((data: unknown) => {
      if (id === pageId) {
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
  const register = vi.fn<() => Promise<ServiceWorkerRegistration | null>>(
    async () =>
      ({
        active: worker,
      }) as unknown as ServiceWorkerRegistration,
  );
  Object.defineProperty(navigator, "serviceWorker", {
    configurable: true,
    value: Object.assign(swTarget, {
      register,
      controller: options.controller === false ? null : worker,
    }),
  });
  registerServiceWorker();
  if (options.controller !== false) {
    adoptServiceWorker({
      active: worker,
    } as unknown as ServiceWorkerRegistration);
  }

  return {
    windows,
    worker,
    register,
    swTarget,
    matchAll,
    showNotification,
    useTab(id: string) {
      pageId = id;
    },
    restartWorker() {
      listeners.clear();
      new Function("self", swSource)(selfScope);
    },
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
      while (pendingWaitUntil.length > 0) {
        await Promise.all(pendingWaitUntil.splice(0));
      }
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
      await sw.flushWorker();
      sw.windows[1]!.postMessage.mockClear();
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
      expect(
        sw.windows[0]!.postMessage.mock.calls.filter(
          ([msg]) => (msg as { type?: string }).type === SW_PLAY_SOUND,
        ),
      ).toHaveLength(2);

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
      sw.windows[1]!.postMessage.mockClear();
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

  test("focus revalidation and event generation are mandatory and fail closed on timeout, missing worker or stale generation", async () => {
    vi.useFakeTimers();
    const audio = installFakeAudio();
    setNotificationSounds(true);
    const env = envStorageSuffix();
    const generation = currentNotificationEventGeneration();

    // Unresponsive worker fails closed once the bounded timeout elapses.
    const hangingWorker = { postMessage: vi.fn() };
    const timedOut = emitPlaySound("turn_finished", env, {
      eventGeneration: generation,
      worker: hangingWorker,
    });
    await vi.advanceTimersByTimeAsync(300);
    expect(await timedOut).toBe(false);
    expect(hangingWorker.postMessage).toHaveBeenCalledWith(
      { type: SW_CHECK_FOCUS },
      expect.any(Array),
    );
    expect(audio.oscillators).toHaveLength(0);

    // Missing worker handle fails closed.
    expect(
      await emitPlaySound("turn_finished", env, {
        eventGeneration: generation,
        worker: null,
      }),
    ).toBe(false);

    // Missing or stale eventGeneration fails closed before contacting the worker.
    const callsBefore = hangingWorker.postMessage.mock.calls.length;
    expect(
      await emitPlaySound("turn_finished", env, {
        worker: hangingWorker,
      }),
    ).toBe(false);
    expect(
      await emitPlaySound("turn_finished", env, {
        eventGeneration: generation + 1,
        worker: hangingWorker,
      }),
    ).toBe(false);
    expect(hangingWorker.postMessage.mock.calls.length).toBe(callsBefore);
    expect(audio.oscillators).toHaveLength(0);
  });

  test("focus then blur on another tab or mute then reenable while worker reply or decode is delayed never starts stale audio", async () => {
    vi.stubGlobal("BroadcastChannel", undefined);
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

      // 1. Hold pending WAV decode in hidden tab-1 with BroadcastChannel undefined;
      // tab-2 focuses (emitting storage attention write/remove) and blurs before release.
      holdDecodes = true;
      expect(notifyAttention({ ...notice, key: "brief-focus" })).toBe(true);
      await vi.waitFor(() => expect(pendingDecodes).toHaveLength(1));
      sw.windows[1]!.focused = true;
      window.dispatchEvent(
        new StorageEvent("storage", {
          key: CODDY_UI_NOTIFY_SOUNDS_ATTENTION_KEY,
          oldValue: null,
          newValue: "1000:1",
          storageArea: window.localStorage,
        }),
      );
      window.dispatchEvent(
        new StorageEvent("storage", {
          key: CODDY_UI_NOTIFY_SOUNDS_ATTENTION_KEY,
          oldValue: "1000:1",
          newValue: null,
          storageArea: window.localStorage,
        }),
      );
      sw.windows[1]!.focused = false;
      // Both tabs are hidden again when decode finishes; stale sound must not start.
      pendingDecodes[0]!.resolve(makeBuffer());
      await sw.flushWorker();
      await Promise.resolve();
      expect(audio.bufferSources).toHaveLength(0);
      expect(audio.oscillators).toHaveLength(0);

      // 2. Rapid mute and reenable in another tab while worker reply is queued in transit.
      holdDecodes = false;
      const queuedReplies: unknown[] = [];
      const deliverToTab1 = sw.windows[0]!.postMessage.getMockImplementation()!;
      sw.windows[0]!.postMessage.mockImplementation((data: unknown) => {
        queuedReplies.push(data);
      });
      expect(notifyAttention({ ...notice, key: "mute-reenable" })).toBe(true);
      await sw.flushWorker();
      expect(queuedReplies).toHaveLength(1);
      localStorage.removeItem(CODDY_UI_NOTIFY_SOUNDS_STORAGE_KEY);
      localStorage.setItem(CODDY_UI_NOTIFY_SOUNDS_STORAGE_KEY, "on");
      window.dispatchEvent(
        new StorageEvent("storage", {
          key: CODDY_UI_NOTIFY_SOUNDS_STORAGE_KEY,
          oldValue: "on",
          newValue: null,
          storageArea: window.localStorage,
        }),
      );
      window.dispatchEvent(
        new StorageEvent("storage", {
          key: CODDY_UI_NOTIFY_SOUNDS_STORAGE_KEY,
          oldValue: null,
          newValue: "on",
          storageArea: window.localStorage,
        }),
      );
      sw.windows[0]!.postMessage.mockImplementation(deliverToTab1);
      deliverToTab1(queuedReplies[0]);
      await sw.flushWorker();
      await Promise.resolve();
      expect(audio.bufferSources).toHaveLength(0);
      expect(audio.oscillators).toHaveLength(0);

      // 3. Foreground preview still works and a new background event after leaving plays.
      setPageAttention(true);
      expect(await previewNotificationSound("turn_finished")).toBe(true);
      expect(audio.bufferSources).toHaveLength(1);
      setPageAttention(false);
      expect(notifyAttention({ ...notice, key: "after-leaving" })).toBe(true);
      await vi.waitFor(() => expect(audio.bufferSources).toHaveLength(2));
      expect(audio.bufferSources[1]!.started).toBe(true);
    } finally {
      sw.cleanup();
    }
  });

  test("same-session turn_failed and turn_finished at the same timestamp claim one audio occurrence preserving the first kind", async () => {
    const audio = installFakeAudio();
    const sw = installRealServiceWorkerBridge(["tab-1", "tab-2"]);
    try {
      setNotificationSounds(true);
      const env = envStorageSuffix();
      const colonSession = "org:team:sess:1";
      const failed: AttentionNotice = {
        ...notice,
        sessionId: colonSession,
        kind: "turn_failed",
        key: "2026-10-10T10:00:00Z",
      };
      const finished: AttentionNotice = {
        ...notice,
        sessionId: colonSession,
        kind: "turn_finished",
        key: "2026-10-10T10:00:00Z",
      };
      expect(noticeSoundKey(failed, env)).toBe(noticeSoundKey(finished, env));
      expect(noticeTag(failed, env)).not.toBe(noticeTag(finished, env));

      // First tab knows turn_failed -> plays turn_failed once.
      expect(notifyAttention(failed)).toBe(true);
      await vi.waitFor(() =>
        expect(audio.oscillators.length).toBeGreaterThan(0),
      );
      const oscAfterFirst = audio.oscillators.length;
      expect(sw.windows[0]!.postMessage).toHaveBeenLastCalledWith(
        expect.objectContaining({
          type: SW_PLAY_SOUND,
          kind: "turn_failed",
          env,
        }),
      );

      // Second tab only knows turn_finished for the same timestamp -> suppressed.
      await sw.flushWorker();
      sw.windows[1]!.postMessage.mockClear();
      await sw.postFromTab("tab-2", {
        type: SW_NOTIFY_SOUND,
        kind: "turn_finished",
        tag: noticeTag(finished, env),
        soundKey: noticeSoundKey(finished, env),
        env,
        eventGeneration: currentNotificationEventGeneration(),
      });
      expect(sw.windows[1]!.postMessage).not.toHaveBeenCalled();
      expect(audio.oscillators).toHaveLength(oscAfterFirst);

      // A later timestamp for the same session plays normally.
      expect(
        notifyAttention({ ...finished, key: "2026-10-10T10:01:00Z" }),
      ).toBe(true);
      await vi.waitFor(() =>
        expect(audio.oscillators.length).toBeGreaterThan(oscAfterFirst),
      );
    } finally {
      sw.cleanup();
    }
  });

  test("relays focus cancellation over the service worker without storage writes when BroadcastChannel is absent and quota is full", async () => {
    vi.stubGlobal("BroadcastChannel", undefined);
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
    let uninstall: (() => void) | undefined;
    let setItemSpy: ReturnType<typeof vi.spyOn> | undefined;
    try {
      await enableNotifications();
      const blockedRead = vi
        .spyOn(Storage.prototype, "getItem")
        .mockImplementation(() => {
          throw new DOMException("Denied", "SecurityError");
        });
      setPageAttention(true);
      uninstall = installNotificationAudioActivation();
      window.dispatchEvent(new Event("focus"));
      document.dispatchEvent(new Event("visibilitychange"));
      await sw.flushWorker();
      expect(blockedRead).not.toHaveBeenCalled();
      blockedRead.mockRestore();
      expect(sw.windows[1]!.postMessage).toHaveBeenCalledWith({
        type: SW_SOUND_INTERRUPT,
        action: "attention",
        at: expect.any(Number),
      });
      expect(
        sw.windows[1]!.postMessage.mock.calls.filter(
          ([msg]) => (msg as { action?: string }).action === "attention",
        ),
      ).toHaveLength(1);
      setPageAttention(false);
      window.dispatchEvent(new Event("blur"));
      setNotificationSounds(true);
      await sw.flushWorker();
      sw.windows[1]!.postMessage.mockClear();
      sw.windows[0]!.postMessage.mockClear();
      await replaceCustomSound(
        "turn_finished",
        makeAudioFile("done.wav", new Uint8Array([1, 2, 3, 4])),
      );
      await replaceCustomSound(
        "question",
        makeAudioFile("preview.wav", new Uint8Array([5, 6, 7, 8])),
      );

      // Simulate a full storage quota: reads still return "on", writes throw.
      let setItemAttempts = 0;
      setItemSpy = vi
        .spyOn(Storage.prototype, "setItem")
        .mockImplementation(() => {
          setItemAttempts++;
          throw new DOMException("Quota exceeded", "QuotaExceededError");
        });

      // Local focus on a SW-controlled page uses only the worker channel (zero storage writes).
      setPageAttention(true);
      window.dispatchEvent(new Event("focus"));
      await sw.flushWorker();
      expect(setItemAttempts).toBe(0);
      expect(sw.windows[1]!.postMessage).toHaveBeenCalledWith({
        type: SW_SOUND_INTERRUPT,
        action: "attention",
        at: expect.any(Number),
      });
      expect(sw.windows[0]!.postMessage).not.toHaveBeenCalled();

      // Hidden tab-1 holds WAV decode while tab-2 focuses (relayed through real sw.js -> serviceWorker.ts)
      // and then blurs before tab-1 releases decode.
      setPageAttention(false);
      holdDecodes = true;
      expect(notifyAttention({ ...notice, key: "sw-focus-blur" })).toBe(true);
      await vi.waitFor(() => expect(pendingDecodes).toHaveLength(1));

      // Also keep a pending preview in tab-1 to confirm cross-tab attention never cancels previews.
      const pendingPreview = previewNotificationSound("question");
      await vi.waitFor(() => expect(pendingDecodes).toHaveLength(2));

      sw.windows[1]!.focused = true;
      await sw.postFromTab("tab-2", {
        type: SW_SOUND_INTERRUPT,
        action: "attention",
      });
      sw.windows[1]!.focused = false;

      // Release both decodes while both tabs are blurred again: stale event stays silent, preview plays.
      pendingDecodes[0]!.resolve(makeBuffer());
      pendingDecodes[1]!.resolve(makeBuffer());
      await sw.flushWorker();
      expect(await pendingPreview).toBe(true);
      expect(audio.bufferSources).toHaveLength(1);
      expect(audio.oscillators).toHaveLength(0);
      expect(setItemAttempts).toBe(0);

      // Visual notification delivery was untouched and a fresh background event plays normally.
      expect(sw.showNotification).toHaveBeenCalledTimes(1);
      holdDecodes = false;
      expect(notifyAttention({ ...notice, key: "after-sw-focus" })).toBe(true);
      await vi.waitFor(() => expect(audio.bufferSources).toHaveLength(2));
      expect(audio.bufferSources[1]!.started).toBe(true);
      expect(sw.showNotification).toHaveBeenCalledTimes(2);
    } finally {
      setItemSpy?.mockRestore();
      uninstall?.();
      sw.cleanup();
    }
  });

  test("propagates failed-off mute and corresponding valid re-opt across tabs over the service worker without letting stale messages or peers override consent", async () => {
    vi.stubGlobal("BroadcastChannel", undefined);
    const audio = installFakeAudio();
    const sw = installRealServiceWorkerBridge(["tab-1", "tab-2"]);
    const snapshots: boolean[] = [];
    const unsub = subscribeNotificationSoundsState(() => {
      snapshots.push(readNotificationSoundsPreference());
    });
    let setItemSpy: ReturnType<typeof vi.spyOn> | undefined;
    let removeItemSpy: ReturnType<typeof vi.spyOn> | undefined;
    try {
      await enableNotifications();
      await sw.flushWorker();
      // Registration sync sends at most one bounded mute inquiry to an existing peer.
      expect(sw.windows[1]!.postMessage).toHaveBeenCalledTimes(1);
      expect(sw.windows[1]!.postMessage).toHaveBeenCalledWith({
        type: SW_SOUND_INTERRUPT,
        action: "query",
        seq: 0,
        workerId: expect.any(String),
      });
      sw.windows[1]!.postMessage.mockClear();
      setNotificationSounds(true);
      // The explicit enable relays once, with its originating action time.
      await sw.flushWorker();
      expect(sw.windows[1]!.postMessage).toHaveBeenCalledExactlyOnceWith(
        expect.objectContaining({
          type: SW_SOUND_INTERRUPT,
          action: "enable",
          at: expect.any(Number),
        }),
      );

      // Active event and preview in tab-1.
      expect(notifyAttention({ ...notice, key: "before-peer-mute" })).toBe(
        true,
      );
      await vi.waitFor(() =>
        expect(audio.oscillators.length).toBeGreaterThan(0),
      );
      const eventOsc = audio.oscillators[0]!;
      expect(await previewNotificationSound("question")).toBe(true);
      const previewOsc = audio.oscillators.at(-1)!;
      expect(eventOsc.stopCalls).toBe(1);
      expect(previewOsc.stopCalls).toBe(1);

      // Peer tab-2 fails to persist off and sends mute through real sw.js -> serviceWorker.ts -> tab-1.
      snapshots.length = 0;
      await sw.postFromTab("tab-2", {
        type: SW_SOUND_INTERRUPT,
        action: "mute",
        at: nextNotificationActionTime(),
      });
      const deliveredMute = sw.windows[0]!.postMessage.mock.calls.at(-1)![0];
      expect(eventOsc.stopCalls).toBe(2);
      expect(previewOsc.stopCalls).toBe(2);
      expect(snapshots).toEqual([false]);
      expect(readNotificationSoundsPreference()).toBe(false);
      expect(notificationSoundsActive()).toBe(false);

      // Visual notification still works while sound is muted.
      const oscCountWhileMuted = audio.oscillators.length;
      expect(notifyAttention({ ...notice, key: "visual-while-muted" })).toBe(
        true,
      );
      await sw.flushWorker();
      expect(sw.showNotification).toHaveBeenCalledTimes(2);
      expect(audio.oscillators).toHaveLength(oscCountWhileMuted);

      // Peer tab-2 later succeeds explicit enable while localStorage still holds "on":
      // tab-1 clears mute override without starting playback from the peer message alone.
      snapshots.length = 0;
      await sw.postFromTab("tab-2", {
        type: SW_SOUND_INTERRUPT,
        action: "enable",
        at: nextNotificationActionTime(),
      });
      expect(snapshots).toEqual([true]);
      expect(readNotificationSoundsPreference()).toBe(true);
      expect(audio.oscillators).toHaveLength(oscCountWhileMuted);

      // Replaying the older mute message cannot override the newer enable.
      sw.windows[0]!.postMessage(deliveredMute);
      expect(readNotificationSoundsPreference()).toBe(true);

      // Actual next background event plays now that re-opt succeeded.
      expect(notifyAttention({ ...notice, key: "after-peer-reenable" })).toBe(
        true,
      );
      await vi.waitFor(() =>
        expect(audio.oscillators.length).toBeGreaterThan(oscCountWhileMuted),
      );

      // Local failed-off in tab-1 relays mute to tab-2, and local restored enable relays enable to tab-2.
      setItemSpy = vi
        .spyOn(Storage.prototype, "setItem")
        .mockImplementation(() => {
          throw new DOMException("Quota exceeded", "QuotaExceededError");
        });
      removeItemSpy = vi
        .spyOn(Storage.prototype, "removeItem")
        .mockImplementation(() => {
          throw new DOMException("Restricted", "SecurityError");
        });
      setNotificationSounds(false);
      await sw.flushWorker();
      expect(readNotificationSoundsPreference()).toBe(false);
      expect(sw.windows[1]!.postMessage).toHaveBeenLastCalledWith(
        expect.objectContaining({
          type: SW_SOUND_INTERRUPT,
          action: "mute",
          at: expect.any(Number),
        }),
      );
      // Rejected enable while storage still throws does not relay enable to tab-2.
      const tab2CallsAfterMute = sw.windows[1]!.postMessage.mock.calls.length;
      setNotificationSounds(true);
      await sw.flushWorker();
      expect(readNotificationSoundsPreference()).toBe(false);
      expect(sw.windows[1]!.postMessage).toHaveBeenCalledTimes(
        tab2CallsAfterMute,
      );

      // Restore storage writes -> explicit enable succeeds and relays enable to tab-2.
      setItemSpy.mockRestore();
      removeItemSpy.mockRestore();
      setItemSpy = undefined;
      removeItemSpy = undefined;
      setNotificationSounds(true);
      await sw.flushWorker();
      expect(readNotificationSoundsPreference()).toBe(true);
      expect(sw.windows[1]!.postMessage).toHaveBeenLastCalledWith(
        expect.objectContaining({
          type: SW_SOUND_INTERRUPT,
          action: "enable",
          at: expect.any(Number),
        }),
      );

      // Peer enable never opts in a disabled origin.
      setNotificationSounds(false);
      expect(readNotificationSoundsPreference()).toBe(false);
      await sw.postFromTab("tab-2", {
        type: SW_SOUND_INTERRUPT,
        action: "enable",
        at: nextNotificationActionTime(),
      });
      expect(readNotificationSoundsPreference()).toBe(false);
    } finally {
      setItemSpy?.mockRestore();
      removeItemSpy?.mockRestore();
      unsub();
      sw.cleanup();
    }
  });

  test.each([true, false])(
    "an unversioned storage on delivered before mute=%s cannot order shared mute",
    async (storageFirst) => {
      const sw = installRealServiceWorkerBridge(["tab-1"]);
      const audio = installFakeAudio();
      let clock = 1000;
      setNotificationActionClockForTests(() => clock);
      const unsub = subscribeNotificationSoundsState(() => {});
      const signal = (action: "mute" | "enable", at: number) =>
        sw.postFromTab("tab-2", { type: SW_SOUND_INTERRUPT, action, at });
      const storage = (key: string | null, newValue: string | null) =>
        window.dispatchEvent(
          new StorageEvent("storage", {
            key,
            newValue,
            storageArea: localStorage,
          }),
        );
      try {
        await enableNotifications();
        setNotificationSounds(true);
        clock = 3000;
        if (storageFirst) storage(CODDY_UI_NOTIFY_SOUNDS_STORAGE_KEY, "on");
        await signal("mute", 2000);
        if (!storageFirst) storage(CODDY_UI_NOTIFY_SOUNDS_STORAGE_KEY, "on");
        storage(CODDY_UI_NOTIFY_SOUNDS_STORAGE_KEY, "off");
        storage(null, null);
        expect(readNotificationSoundsPreference()).toBe(false);
        expect(await previewNotificationSound("question")).toBe(false);
        expect(
          notifyAttention({ ...notice, key: "visual-despite-storage" }),
        ).toBe(true);
        await sw.flushWorker();
        expect(sw.showNotification).toHaveBeenCalledExactlyOnceWith(
          notice.title,
          expect.not.objectContaining({ silent: true }),
        );
        expect(audio.oscillators).toHaveLength(0);

        clock = 4000;
        await signal("enable", 4000);
        expect(readNotificationSoundsPreference()).toBe(true);
        expect(audio.oscillators).toHaveLength(0);
        expect(
          notifyAttention({ ...notice, key: "after-ordered-enable" }),
        ).toBe(true);
        await vi.waitFor(() => expect(audio.oscillators).toHaveLength(2));
      } finally {
        setNotificationActionClockForTests(null);
        unsub();
        sw.cleanup();
      }
    },
  );

  test("consent transitions use the active registration even without a controller", async () => {
    const postMessage = vi.fn();
    adoptServiceWorker({
      active: { postMessage },
    } as unknown as ServiceWorkerRegistration);
    setNotificationSounds(true);
    expect(postMessage).toHaveBeenCalledWith(
      expect.objectContaining({
        type: SW_SOUND_INTERRUPT,
        action: "enable",
        at: expect.any(Number),
      }),
    );

    // End-to-end with real sw.js and navigator.serviceWorker.controller === null:
    // A's failed off reaches the active registered worker, joining B stays muted while visuals
    // still deliver, and a later valid explicit enable restores playback.
    resetServiceWorkerForTests();
    resetNotificationSoundsForTests();
    const audio = installFakeAudio();
    const sw = installRealServiceWorkerBridge(["tab-a", "tab-b"], {
      controller: false,
    });
    let setItemSpy: ReturnType<typeof vi.spyOn> | undefined;
    let removeItemSpy: ReturnType<typeof vi.spyOn> | undefined;
    try {
      await enableNotifications();
      // Wait for register() promise to adopt { active: sw.worker } without a controller.
      await vi.waitFor(() =>
        expect(sw.worker.postMessage).toHaveBeenCalledWith({
          type: SW_SOUND_INTERRUPT,
          action: "sync",
        }),
      );
      expect(navigator.serviceWorker.controller).toBeNull();

      // Tab A enables, then loses BOTH localStorage writes on user off.
      sw.worker.postMessage.mockClear();
      setNotificationSounds(true);
      await sw.flushWorker();
      expect(sw.worker.postMessage).toHaveBeenCalledWith(
        expect.objectContaining({
          type: SW_SOUND_INTERRUPT,
          action: "enable",
          at: expect.any(Number),
        }),
      );

      // Focus attention with controller === null routes to active registration without storage writes.
      const denyStorage = () => {
        throw new DOMException("Quota exceeded", "QuotaExceededError");
      };
      setItemSpy = vi
        .spyOn(Storage.prototype, "setItem")
        .mockImplementation(denyStorage);
      removeItemSpy = vi
        .spyOn(Storage.prototype, "removeItem")
        .mockImplementation(denyStorage);

      setNotificationSounds(false);
      await sw.flushWorker();
      expect(readNotificationSoundsPreference()).toBe(false);
      expect(sw.worker.postMessage).toHaveBeenLastCalledWith(
        expect.objectContaining({
          type: SW_SOUND_INTERRUPT,
          action: "mute",
          at: expect.any(Number),
        }),
      );
      setItemSpy.mockRestore();
      removeItemSpy.mockRestore();
      setItemSpy = undefined;
      removeItemSpy = undefined;

      // Tab B joins with stale "on" in localStorage and controller === null:
      // receives mute via active registration, blocks preview/audio, keeps visual unaffected.
      expect(localStorage.getItem(CODDY_UI_NOTIFY_SOUNDS_STORAGE_KEY)).toBe(
        "on",
      );
      resetServiceWorkerForTests();
      resetNotificationSoundsForTests();
      localStorage.setItem(CODDY_UI_NOTIFY_SOUNDS_STORAGE_KEY, "on");
      sw.useTab("tab-b");
      registerServiceWorker();
      await vi.waitFor(() =>
        expect(sw.windows[1]!.postMessage).toHaveBeenLastCalledWith(
          expect.objectContaining({
            type: SW_SOUND_INTERRUPT,
            action: "mute",
          }),
        ),
      );
      await sw.flushWorker();
      expect(readNotificationSoundsPreference()).toBe(false);
      expect(notificationSoundsActive()).toBe(false);
      expect(await previewNotificationSound("question")).toBe(false);
      expect(audio.oscillators).toHaveLength(0);

      expect(notifyAttention({ ...notice, key: "no-controller-visual" })).toBe(
        true,
      );
      await sw.flushWorker();
      expect(sw.showNotification).toHaveBeenCalledTimes(1);
      expect(sw.showNotification.mock.calls[0]![1]).not.toHaveProperty(
        "silent",
      );
      expect(audio.oscillators).toHaveLength(0);

      // Explicit subsequent valid enable still without controller clears mute and grants next sound.
      setNotificationSounds(true);
      await sw.flushWorker();
      expect(readNotificationSoundsPreference()).toBe(true);
      expect(notifyAttention({ ...notice, key: "no-controller-enabled" })).toBe(
        true,
      );
      await vi.waitFor(() => expect(audio.oscillators).toHaveLength(2));
      expect(sw.showNotification).toHaveBeenCalledTimes(2);
      expect(sw.showNotification.mock.calls[1]![1]).toHaveProperty(
        "silent",
        true,
      );

      // Controller acquisition to a new worker rejects stale messages from the old active worker.
      const nextController = { postMessage: vi.fn() };
      Object.defineProperty(navigator.serviceWorker, "controller", {
        configurable: true,
        value: nextController,
      });
      sw.swTarget.dispatchEvent(new Event("controllerchange"));
      expect(nextController.postMessage).toHaveBeenCalledWith({
        type: SW_SOUND_INTERRUPT,
        action: "sync",
      });
      expect(readNotificationSoundsPreference()).toBe(false);
      const staleSettled = new MessageEvent("message", {
        data: {
          type: SW_SOUND_INTERRUPT,
          action: "settled",
          seq: 0,
          workerId: "old-worker",
        },
      });
      Object.defineProperty(staleSettled, "source", { value: sw.worker });
      sw.swTarget.dispatchEvent(staleSettled);
      expect(readNotificationSoundsPreference()).toBe(false);
    } finally {
      setItemSpy?.mockRestore();
      removeItemSpy?.mockRestore();
      sw.cleanup();
    }
  });

  test("delayed peer reply after both previous timers never admits stale consent, preserves visuals, and resolves on actual mute, ack or explicit enable", async () => {
    vi.useFakeTimers();
    const audio = installFakeAudio();
    const sw = installRealServiceWorkerBridge([
      "peer-a",
      "joiner-c",
      "joiner-d",
    ]);
    let setItemSpy: ReturnType<typeof vi.spyOn> | undefined;
    let removeItemSpy: ReturnType<typeof vi.spyOn> | undefined;
    try {
      await enableNotifications();
      setNotificationSounds(true);
      await sw.flushWorker();

      // 1. Peer A opted in, then loses ALL localStorage writes on user off (still alive).
      const denyWrite = () => {
        throw new DOMException("Quota exceeded", "QuotaExceededError");
      };
      setItemSpy = vi
        .spyOn(Storage.prototype, "setItem")
        .mockImplementation(denyWrite);
      removeItemSpy = vi
        .spyOn(Storage.prototype, "removeItem")
        .mockImplementation(denyWrite);
      setNotificationSounds(false);
      await sw.flushWorker();
      setItemSpy.mockRestore();
      removeItemSpy.mockRestore();
      setItemSpy = undefined;
      removeItemSpy = undefined;
      expect(localStorage.getItem(CODDY_UI_NOTIFY_SOUNDS_STORAGE_KEY)).toBe(
        "on",
      );

      // Worker restarts. Hold peer A's real muted reply to the worker query for 2.2 seconds.
      sw.restartWorker();
      const heldMuteReply = deferred<unknown>();
      const deliver = sw.worker.postMessage.getMockImplementation()!;
      sw.worker.postMessage.mockImplementation((data, ports) => {
        if ((data as { replyToSeq?: number }).replyToSeq !== undefined) {
          heldMuteReply.resolve(data);
        } else {
          deliver(data, ports);
        }
      });
      const firstJoinSync = sw.postFromTab("joiner-c", {
        type: SW_SOUND_INTERRUPT,
        action: "sync",
      });
      const realMuteReply = await heldMuteReply.promise;
      expect(realMuteReply).toMatchObject({
        type: SW_SOUND_INTERRUPT,
        action: "mute",
        replyToSeq: 0,
      });

      // Joiner C mounts with stale localStorage "on" while peer A's reply is delayed 2.2s.
      resetServiceWorkerForTests();
      resetNotificationSoundsForTests();
      localStorage.setItem(CODDY_UI_NOTIFY_SOUNDS_STORAGE_KEY, "on");
      sw.useTab("joiner-c");
      sw.worker.postMessage.mockImplementation(deliver);
      sw.windows[1]!.postMessage.mockClear();
      registerServiceWorker();

      // Advance 2200ms (past both old 1000ms SW and 1500ms page timers):
      // SW waitUntil finishes cleanly, but C MUST stay unchecked with no preview or sound dispatch.
      await vi.advanceTimersByTimeAsync(2200);
      await firstJoinSync;
      expect(readNotificationSoundsPreference()).toBe(false);
      expect(notificationSoundsActive()).toBe(false);
      expect(await previewNotificationSound("question")).toBe(false);
      expect(audio.oscillators).toHaveLength(0);

      // Visual notification still delivers without silent, no premature SW_PLAY_SOUND dispatch.
      expect(notifyAttention({ ...notice, key: "delayed-mute-visual" })).toBe(
        true,
      );
      await sw.flushWorker();
      expect(sw.showNotification).toHaveBeenCalledTimes(1);
      expect(sw.showNotification.mock.calls[0]![1]).not.toHaveProperty(
        "silent",
      );
      expect(sw.windows[1]!.postMessage).not.toHaveBeenCalledWith(
        expect.objectContaining({ type: SW_PLAY_SOUND }),
      );

      // A new joiner D after the timeout also stays unresolved with no settled reply.
      sw.windows[2]!.postMessage.mockClear();
      await sw.postFromTab("joiner-d", {
        type: SW_SOUND_INTERRUPT,
        action: "sync",
      });
      expect(sw.windows[2]!.postMessage).not.toHaveBeenCalled();

      // Releasing peer A's real muted reply at 2.2s propagates mute to both C and D.
      await sw.postFromTab("peer-a", realMuteReply);
      await sw.flushWorker();
      expect(sw.windows[1]!.postMessage).toHaveBeenLastCalledWith(
        expect.objectContaining({
          type: SW_SOUND_INTERRUPT,
          action: "mute",
          seq: 1,
        }),
      );
      expect(sw.windows[2]!.postMessage).toHaveBeenLastCalledWith(
        expect.objectContaining({
          type: SW_SOUND_INTERRUPT,
          action: "mute",
          seq: 1,
        }),
      );
      expect(readNotificationSoundsPreference()).toBe(false);
      expect(await previewNotificationSound("question")).toBe(false);

      // 2. Separately: delayed real neutral ack after 2.2s resolves C cleanly without premature grant.
      resetServiceWorkerForTests();
      resetNotificationSoundsForTests();
      localStorage.setItem(CODDY_UI_NOTIFY_SOUNDS_STORAGE_KEY, "on");
      sw.useTab("peer-a");
      sw.windows.length = 2; // [peer-a, joiner-c]
      sw.restartWorker();
      registerServiceWorker();
      setNotificationSounds(true); // peer-a has no failed-write mute
      await sw.flushWorker();

      sw.restartWorker();
      const heldAckReply = deferred<unknown>();
      sw.worker.postMessage.mockImplementation((data, ports) => {
        if ((data as { replyToSeq?: number }).replyToSeq !== undefined) {
          heldAckReply.resolve(data);
        } else {
          deliver(data, ports);
        }
      });
      const ackSync = sw.postFromTab("joiner-c", {
        type: SW_SOUND_INTERRUPT,
        action: "sync",
      });
      const realAckReply = await heldAckReply.promise;
      expect(realAckReply).toMatchObject({
        type: SW_SOUND_INTERRUPT,
        action: "ack",
        replyToSeq: 0,
      });

      resetServiceWorkerForTests();
      resetNotificationSoundsForTests();
      localStorage.setItem(CODDY_UI_NOTIFY_SOUNDS_STORAGE_KEY, "on");
      sw.useTab("joiner-c");
      sw.worker.postMessage.mockImplementation(deliver);
      registerServiceWorker();

      await vi.advanceTimersByTimeAsync(2200);
      await ackSync;
      expect(readNotificationSoundsPreference()).toBe(false);
      expect(await previewNotificationSound("question")).toBe(false);
      expect(audio.oscillators).toHaveLength(0);

      // Releasing the real neutral ack resolves C and enables preview + next alert.
      await sw.postFromTab("peer-a", realAckReply);
      await sw.flushWorker();
      expect(readNotificationSoundsPreference()).toBe(true);
      expect(await previewNotificationSound("question")).toBe(true);
      const oscAfterPreview = audio.oscillators.length;
      expect(notifyAttention({ ...notice, key: "after-delayed-ack" })).toBe(
        true,
      );
      await vi.advanceTimersByTimeAsync(0);
      await sw.flushWorker();
      await vi.waitFor(() =>
        expect(audio.oscillators.length).toBeGreaterThan(oscAfterPreview),
      );
      expect(sw.showNotification.mock.calls.at(-1)![1]).toHaveProperty(
        "silent",
        true,
      );

      // 3. With a silent unresponsive peer after 2.2s, explicit valid enable on C restores playback.
      resetServiceWorkerForTests();
      resetNotificationSoundsForTests();
      localStorage.setItem(CODDY_UI_NOTIFY_SOUNDS_STORAGE_KEY, "on");
      sw.useTab("joiner-c");
      sw.restartWorker();
      registerServiceWorker();
      await vi.advanceTimersByTimeAsync(2200);
      await sw.flushWorker();
      expect(readNotificationSoundsPreference()).toBe(false);

      const oscBeforeExplicit = audio.oscillators.length;
      setNotificationSounds(true);
      await sw.flushWorker();
      expect(readNotificationSoundsPreference()).toBe(true);
      expect(
        notifyAttention({
          ...notice,
          key: "after-explicit-enable-over-silent",
        }),
      ).toBe(true);
      await vi.advanceTimersByTimeAsync(0);
      await sw.flushWorker();
      await vi.waitFor(() =>
        expect(audio.oscillators.length).toBeGreaterThan(oscBeforeExplicit),
      );
    } finally {
      setItemSpy?.mockRestore();
      removeItemSpy?.mockRestore();
      sw.cleanup();
    }
  });

  test("a waking worker orders queued enable and failed mute by the setters' action times", async () => {
    const sw = installRealServiceWorkerBridge(["tab-1", "tab-2"]);
    const audio = installFakeAudio();
    let clock = 5000;
    setNotificationActionClockForTests(() => clock);
    const deliver = sw.worker.postMessage.getMockImplementation()!;
    const queued: unknown[] = [];
    try {
      await enableNotifications();
      sw.worker.postMessage.mockImplementation((data) => {
        queued.push(data);
      });
      setNotificationSounds(true);
      clock = 6000;
      const deny = () => {
        throw new DOMException("Quota exceeded", "QuotaExceededError");
      };
      const set = vi
        .spyOn(Storage.prototype, "setItem")
        .mockImplementation(deny);
      const remove = vi
        .spyOn(Storage.prototype, "removeItem")
        .mockImplementation(deny);
      try {
        setNotificationSounds(false);
      } finally {
        set.mockRestore();
        remove.mockRestore();
      }
      expect(queued).toEqual([
        { type: SW_SOUND_INTERRUPT, action: "enable", at: 5000 },
        { type: SW_SOUND_INTERRUPT, action: "mute", at: 6000 },
      ]);
      await sw.flushWorker();
      sw.restartWorker();
      clock = 8000;
      sw.worker.postMessage.mockImplementation(deliver);
      for (const message of queued) deliver(message);
      for (const key of ["queued-1", "queued-2"]) {
        await sw.postFromTab("tab-2", {
          type: SW_NOTIFY,
          title: notice.title,
          tag: noticeTag({ ...notice, key }, envStorageSuffix()),
          kind: notice.kind,
          sound: true,
        });
      }
      expect(sw.showNotification).toHaveBeenCalledTimes(2);
      expect(
        sw.showNotification.mock.calls.every(([, opts]) => !opts?.silent),
      ).toBe(true);
      expect(sw.windows[1]!.postMessage).not.toHaveBeenCalledWith(
        expect.objectContaining({ type: SW_PLAY_SOUND }),
      );

      clock = 9000;
      setNotificationSounds(true);
      expect(notifyAttention({ ...notice, key: "after-queued-mute" })).toBe(
        true,
      );
      await vi.waitFor(() => expect(audio.oscillators).toHaveLength(2));
      expect(sw.showNotification).toHaveBeenLastCalledWith(
        notice.title,
        expect.objectContaining({ silent: true }),
      );
    } finally {
      setNotificationActionClockForTests(null);
      sw.cleanup();
    }
  });

  test("a read-denied peer acknowledges recovery after enable and eligible tabs keep their next sound", async () => {
    const sw = installRealServiceWorkerBridge(["denied", "valid", "joining"]);
    const audio = installFakeAudio();
    let clock = 1000;
    setNotificationActionClockForTests(() => clock);
    const peerAction = (action: "enable" | "mute", at: number) =>
      sw.postFromTab("valid", { type: SW_SOUND_INTERRUPT, action, at });
    try {
      await enableNotifications();
      setNotificationSounds(true);
      await sw.flushWorker();
      clock = 2000;
      await peerAction("mute", 2000);

      const denyRead = vi
        .spyOn(Storage.prototype, "getItem")
        .mockImplementation(() => {
          throw new DOMException("Denied", "SecurityError");
        });
      try {
        clock = 3000;
        await peerAction("enable", 3000);
        expect(readNotificationSoundsPreference()).toBe(false);
        sw.restartWorker();
        const recovery = sw.postFromTab("valid", {
          type: SW_SOUND_INTERRUPT,
          action: "sync",
        });
        await Promise.resolve();
        const query = sw.windows[2]!.postMessage.mock.lastCall![0] as {
          workerId: string;
          seq: number;
        };
        expect(query).toMatchObject({ action: "query", seq: 0 });
        const ack = {
          type: SW_SOUND_INTERRUPT,
          action: "ack",
          workerId: query.workerId,
          replyToSeq: query.seq,
        };
        expect(sw.worker.postMessage).toHaveBeenCalledWith(ack);
        await sw.postFromTab("joining", ack);
        await recovery;

        await sw.postFromTab("valid", {
          type: SW_NOTIFY_SOUND,
          kind: notice.kind,
          tag: "valid-after-recovery",
        });
        expect(sw.windows[1]!.postMessage).toHaveBeenLastCalledWith(
          expect.objectContaining({ type: SW_PLAY_SOUND }),
        );
        expect(
          notifyAttention({ ...notice, key: "denied-after-recovery" }),
        ).toBe(true);
        await sw.flushWorker();
        expect(sw.showNotification).toHaveBeenCalledTimes(1);
        expect(sw.showNotification.mock.calls[0]![1]).not.toHaveProperty(
          "silent",
        );
        expect(await previewNotificationSound("question")).toBe(false);
        expect(audio.oscillators).toHaveLength(0);
      } finally {
        denyRead.mockRestore();
      }

      resetServiceWorkerForTests();
      resetNotificationSoundsForTests();
      localStorage.setItem(CODDY_UI_NOTIFY_SOUNDS_STORAGE_KEY, "on");
      sw.useTab("joining");
      registerServiceWorker();
      await sw.flushWorker();
      expect(readNotificationSoundsPreference()).toBe(true);
      expect(
        notifyAttention({ ...notice, key: "joining-after-recovery" }),
      ).toBe(true);
      await vi.waitFor(() => expect(audio.oscillators).toHaveLength(2));
      expect(sw.showNotification.mock.calls[1]![1]).toHaveProperty(
        "silent",
        true,
      );
    } finally {
      setNotificationActionClockForTests(null);
      sw.cleanup();
    }
  });

  test("syncs failed-write mute to late-joining controlled clients, blocks worker audio while keeping visual notices, clears on explicit enable, and rehydrates after worker restart", async () => {
    vi.stubGlobal("BroadcastChannel", undefined);
    const audio = installFakeAudio();
    const sw = installRealServiceWorkerBridge(["tab-1", "tab-2"]);
    let setItemSpy: ReturnType<typeof vi.spyOn> | undefined;
    let removeItemSpy: ReturnType<typeof vi.spyOn> | undefined;
    let unsub: (() => void) | undefined;
    try {
      await enableNotifications();
      await sw.flushWorker();
      setNotificationSounds(true);

      // 1. Peer tab-2 fails to remove persisted "on" and notifies the live service worker.
      await sw.postFromTab("tab-2", {
        type: SW_SOUND_INTERRUPT,
        action: "mute",
        at: nextNotificationActionTime(),
      });
      await sw.flushWorker();
      expect(localStorage.getItem(CODDY_UI_NOTIFY_SOUNDS_STORAGE_KEY)).toBe(
        "on",
      );

      // 2. Simulate a brand-new controlled tab joining while persisted "on" still sits in localStorage:
      // clean re-registration syncs effective mute without losing visual delivery.
      resetServiceWorkerForTests();
      resetNotificationSoundsForTests();
      localStorage.setItem(CODDY_UI_NOTIFY_SOUNDS_STORAGE_KEY, "on");
      const snapshots: boolean[] = [];
      unsub = subscribeNotificationSoundsState(() => {
        snapshots.push(readNotificationSoundsPreference());
      });
      registerServiceWorker();
      adoptServiceWorker({
        active: sw.worker,
      } as unknown as ServiceWorkerRegistration);
      await sw.flushWorker();

      expect(snapshots).toContain(false);
      expect(readNotificationSoundsPreference()).toBe(false);
      expect(notificationSoundsActive()).toBe(false);
      expect(await previewNotificationSound("question")).toBe(false);
      expect(audio.oscillators).toHaveLength(0);

      // Combined notice delivers visual without silent while audio stays blocked.
      expect(notifyAttention({ ...notice, key: "late-join-visual" })).toBe(
        true,
      );
      await sw.flushWorker();
      expect(sw.showNotification).toHaveBeenCalledTimes(1);
      expect(sw.showNotification.mock.calls[0]![1]).not.toHaveProperty(
        "silent",
      );
      expect(audio.oscillators).toHaveLength(0);

      // Even a raw SW combined notice with sound:true from an unsynced peer is blocked at the SW gate
      // without suppressing visual delivery or claiming the audio tag.
      const gatedTag = noticeTag(
        { ...notice, key: "late-join-raw-combined" },
        envStorageSuffix(),
      );
      sw.windows[1]!.postMessage.mockClear();
      await sw.postFromTab("tab-2", {
        type: SW_NOTIFY,
        title: notice.title,
        body: notice.body,
        tag: gatedTag,
        sessionId: notice.sessionId,
        env: envStorageSuffix(),
        url: "https://coddy.example/#/s/sess_a",
        kind: "turn_finished",
        sound: true,
      });
      expect(sw.showNotification).toHaveBeenCalledTimes(2);
      expect(sw.showNotification.mock.calls[1]![1]).not.toHaveProperty(
        "silent",
      );
      expect(sw.windows[1]!.postMessage).not.toHaveBeenCalled();

      // 3. Failed enable keeps mute active; explicit successful enable while storage already holds "on"
      // clears worker & local mute and restores preview and future alerts.
      setItemSpy = vi
        .spyOn(Storage.prototype, "setItem")
        .mockImplementation(() => {
          throw new DOMException("Quota exceeded", "QuotaExceededError");
        });
      setNotificationSounds(true);
      await sw.flushWorker();
      expect(readNotificationSoundsPreference()).toBe(false);
      setItemSpy.mockRestore();
      setItemSpy = undefined;

      snapshots.length = 0;
      expect(localStorage.getItem(CODDY_UI_NOTIFY_SOUNDS_STORAGE_KEY)).toBe(
        "on",
      );
      setNotificationSounds(true);
      await sw.flushWorker();
      expect(snapshots).toEqual([true]);
      expect(readNotificationSoundsPreference()).toBe(true);
      expect(notificationSoundsActive()).toBe(true);
      expect(await previewNotificationSound("question")).toBe(true);
      const oscAfterPreview = audio.oscillators.length;
      expect(
        notifyAttention({ ...notice, key: "after-late-join-enable" }),
      ).toBe(true);
      await vi.waitFor(() =>
        expect(audio.oscillators.length).toBeGreaterThan(oscAfterPreview),
      );
      expect(sw.showNotification).toHaveBeenCalledTimes(3);
      expect(sw.showNotification.mock.calls[2]![1]).toHaveProperty(
        "silent",
        true,
      );

      // 4. Service worker restart rehydrates active failed-write mute from still-open tab-1
      // when tab-2 syncs, and controllerchange syncs a fresh worker cleanly.
      setItemSpy = vi
        .spyOn(Storage.prototype, "setItem")
        .mockImplementation(() => {
          throw new DOMException("Quota exceeded", "QuotaExceededError");
        });
      removeItemSpy = vi
        .spyOn(Storage.prototype, "removeItem")
        .mockImplementation(() => {
          throw new DOMException("Restricted", "SecurityError");
        });
      setNotificationSounds(false);
      await sw.flushWorker();
      setItemSpy.mockRestore();
      removeItemSpy.mockRestore();
      setItemSpy = undefined;
      removeItemSpy = undefined;

      sw.restartWorker();
      sw.windows[1]!.postMessage.mockClear();
      const stagedReply = deferred<unknown>();
      const deliver = sw.worker.postMessage.getMockImplementation()!;
      sw.worker.postMessage.mockImplementation((data, ports) => {
        if ((data as { replyToSeq?: number }).replyToSeq !== undefined) {
          stagedReply.resolve(data);
        } else {
          deliver(data, ports);
        }
      });
      const rehydration = sw.postFromTab("tab-2", {
        type: SW_SOUND_INTERRUPT,
        action: "sync",
      });
      const muteReply = await stagedReply.promise;
      expect(muteReply).toMatchObject({ action: "mute", replyToSeq: 0 });

      // Join with a fresh page and stale persisted consent while tab-1's reply is held.
      unsub?.();
      resetServiceWorkerForTests();
      resetNotificationSoundsForTests();
      localStorage.setItem(CODDY_UI_NOTIFY_SOUNDS_STORAGE_KEY, "on");
      sw.useTab("tab-2");
      registerServiceWorker();
      expect(readNotificationSoundsPreference()).toBe(false);
      expect(await previewNotificationSound("question")).toBe(false);
      expect(
        notifyAttention({ ...notice, key: "visual-pending-recovery" }),
      ).toBe(true);
      await vi.waitFor(() =>
        expect(sw.showNotification).toHaveBeenCalledTimes(4),
      );
      expect(sw.showNotification.mock.calls[3]![1]).not.toHaveProperty(
        "silent",
      );
      expect(sw.windows[1]!.postMessage).not.toHaveBeenCalledWith(
        expect.objectContaining({ type: SW_PLAY_SOUND }),
      );

      sw.worker.postMessage.mockImplementation(deliver);
      await sw.postFromTab("tab-1", muteReply);
      await rehydration;
      await sw.flushWorker();
      expect(sw.windows[1]!.postMessage).toHaveBeenCalledExactlyOnceWith(
        expect.objectContaining({
          type: SW_SOUND_INTERRUPT,
          action: "mute",
          seq: 1,
        }),
      );
      expect(readNotificationSoundsPreference()).toBe(false);

      // controllerchange onto a new controller object pushes active failed-write mute cleanly.
      const nextController = { postMessage: vi.fn() };
      Object.defineProperty(navigator.serviceWorker, "controller", {
        configurable: true,
        value: nextController,
      });
      setPageAttention(true);
      sw.swTarget.dispatchEvent(new Event("controllerchange"));
      expect(nextController.postMessage).toHaveBeenCalledTimes(2);
      expect(nextController.postMessage).toHaveBeenNthCalledWith(1, {
        type: SW_SOUND_INTERRUPT,
        action: "attention",
        at: expect.any(Number),
      });
      expect(nextController.postMessage).toHaveBeenCalledWith(
        expect.objectContaining({
          type: SW_SOUND_INTERRUPT,
          action: "mute",
          at: expect.any(Number),
        }),
      );
    } finally {
      setItemSpy?.mockRestore();
      removeItemSpy?.mockRestore();
      unsub?.();
      sw.cleanup();
    }
  });

  test("gates stale stored consent while registration is pending, forwards pre-adoption enable in order, and releases on unavailable registration", async () => {
    const audio = installFakeAudio();
    const sw = installRealServiceWorkerBridge(["tab-a", "tab-b"], {
      controller: false,
    });
    let clock = 100;
    setNotificationActionClockForTests(() => clock);
    let setItemSpy: ReturnType<typeof vi.spyOn> | undefined;
    let removeItemSpy: ReturnType<typeof vi.spyOn> | undefined;
    try {
      await enableNotifications();
      await vi.waitFor(() =>
        expect(sw.worker.postMessage).toHaveBeenCalledWith({
          type: SW_SOUND_INTERRUPT,
          action: "sync",
        }),
      );
      setNotificationSounds(true);
      await sw.flushWorker();

      // Tab A fails to persist off at t=200 while localStorage stays "on".
      clock = 200;
      const denyWrite = () => {
        throw new DOMException("Quota exceeded", "QuotaExceededError");
      };
      setItemSpy = vi
        .spyOn(Storage.prototype, "setItem")
        .mockImplementation(denyWrite);
      removeItemSpy = vi
        .spyOn(Storage.prototype, "removeItem")
        .mockImplementation(denyWrite);
      setNotificationSounds(false);
      await sw.flushWorker();
      setItemSpy.mockRestore();
      removeItemSpy.mockRestore();
      setItemSpy = undefined;
      removeItemSpy = undefined;

      // 1. Joining tab B with controller===null and pending register() hides stale stored "on".
      resetServiceWorkerForTests();
      resetNotificationSoundsForTests();
      setNotificationActionClockForTests(() => clock);
      localStorage.setItem(CODDY_UI_NOTIFY_SOUNDS_STORAGE_KEY, "on");
      sw.useTab("tab-b");
      const pendingReg1 = deferred<ServiceWorkerRegistration>();
      sw.register.mockImplementationOnce(() => pendingReg1.promise);
      registerServiceWorker();

      expect(readNotificationSoundsPreference()).toBe(false);
      expect(notificationSoundsActive()).toBe(false);
      expect(await previewNotificationSound("question")).toBe(false);
      expect(notifyAttention({ ...notice, key: "during-discovery" })).toBe(
        true,
      );
      expect(Fake.instances).toHaveLength(1);
      expect(Fake.instances[0]!.options.silent).toBeUndefined();
      expect(audio.oscillators).toHaveLength(0);

      // Adoption transfers discovery gate to worker sync; worker replies mute@200.
      pendingReg1.resolve({
        active: sw.worker,
      } as unknown as ServiceWorkerRegistration);
      await vi.waitFor(() =>
        expect(sw.windows[1]!.postMessage).toHaveBeenLastCalledWith(
          expect.objectContaining({
            type: SW_SOUND_INTERRUPT,
            action: "mute",
            at: 200,
          }),
        ),
      );
      expect(readNotificationSoundsPreference()).toBe(false);

      // 2. Explicit opt-in before adoption at t=300 is forwarded on adoption so older mute@200 cannot strand or re-mute.
      resetServiceWorkerForTests();
      resetNotificationSoundsForTests();
      setNotificationActionClockForTests(() => clock);
      localStorage.setItem(CODDY_UI_NOTIFY_SOUNDS_STORAGE_KEY, "on");
      const pendingReg2 = deferred<ServiceWorkerRegistration>();
      sw.register.mockImplementationOnce(() => pendingReg2.promise);
      registerServiceWorker();
      expect(readNotificationSoundsPreference()).toBe(false);

      clock = 300;
      setNotificationSounds(true);
      expect(readNotificationSoundsPreference()).toBe(true);
      sw.worker.postMessage.mockClear();
      pendingReg2.resolve({
        active: sw.worker,
      } as unknown as ServiceWorkerRegistration);
      await vi.waitFor(() =>
        expect(sw.worker.postMessage).toHaveBeenCalledWith({
          type: SW_SOUND_INTERRUPT,
          action: "enable",
          at: 300,
        }),
      );
      await sw.flushWorker();
      expect(readNotificationSoundsPreference()).toBe(true);
      clock = 310;
      expect(
        notifyAttention({ ...notice, key: "after-pre-adoption-enable" }),
      ).toBe(true);
      await vi.waitFor(() => expect(audio.oscillators).toHaveLength(2));

      // 3. Pre-adoption enable at t=350 is superseded when worker already received a newer mute at t=400.
      await sw.postFromTab("tab-a", {
        type: SW_SOUND_INTERRUPT,
        action: "mute",
        at: 400,
      });
      resetServiceWorkerForTests();
      resetNotificationSoundsForTests();
      setNotificationActionClockForTests(() => clock);
      localStorage.setItem(CODDY_UI_NOTIFY_SOUNDS_STORAGE_KEY, "on");
      const pendingReg3 = deferred<ServiceWorkerRegistration>();
      sw.register.mockImplementationOnce(() => pendingReg3.promise);
      registerServiceWorker();
      clock = 350;
      setNotificationSounds(true);
      expect(readNotificationSoundsPreference()).toBe(true);
      pendingReg3.resolve({
        active: sw.worker,
      } as unknown as ServiceWorkerRegistration);
      await vi.waitFor(() =>
        expect(readNotificationSoundsPreference()).toBe(false),
      );

      // 4. Denied read before adoption stays local-only and never sends a shared mute on adoption.
      await sw.postFromTab("tab-a", {
        type: SW_SOUND_INTERRUPT,
        action: "enable",
        at: 450,
      });
      resetServiceWorkerForTests();
      resetNotificationSoundsForTests();
      setNotificationActionClockForTests(() => clock);
      localStorage.setItem(CODDY_UI_NOTIFY_SOUNDS_STORAGE_KEY, "on");
      const pendingReg4 = deferred<ServiceWorkerRegistration>();
      sw.register.mockImplementationOnce(() => pendingReg4.promise);
      registerServiceWorker();
      clock = 460;
      setNotificationSounds(true);
      const denyRead = vi
        .spyOn(Storage.prototype, "getItem")
        .mockImplementation(() => {
          throw new DOMException("Read denied", "SecurityError");
        });
      try {
        clock = 470;
        expect(readNotificationSoundsPreference()).toBe(false);
      } finally {
        denyRead.mockRestore();
      }
      sw.worker.postMessage.mockClear();
      pendingReg4.resolve({
        active: sw.worker,
      } as unknown as ServiceWorkerRegistration);
      await vi.waitFor(() =>
        expect(sw.worker.postMessage).toHaveBeenCalledWith({
          type: SW_SOUND_INTERRUPT,
          action: "enable",
          at: 460,
        }),
      );
      expect(sw.worker.postMessage).not.toHaveBeenCalledWith(
        expect.objectContaining({ action: "mute" }),
      );
      expect(readNotificationSoundsPreference()).toBe(false);
      await sw.postFromTab("tab-a", {
        type: SW_SOUND_INTERRUPT,
        action: "enable",
        at: 480,
      });
      expect(readNotificationSoundsPreference()).toBe(true);

      // 5. Rejected, null, or synchronously throwing registration releases discovery gate for local no-SW sound.
      for (const mode of ["reject", "null", "throw"] as const) {
        resetServiceWorkerForTests();
        resetNotificationSoundsForTests();
        localStorage.setItem(CODDY_UI_NOTIFY_SOUNDS_STORAGE_KEY, "on");
        const pendingFail = deferred<ServiceWorkerRegistration | null>();
        if (mode === "throw") {
          sw.register.mockImplementationOnce(() => {
            throw new DOMException("Blocked", "SecurityError");
          });
        } else {
          sw.register.mockImplementationOnce(() => pendingFail.promise);
        }
        registerServiceWorker();
        if (mode === "reject") {
          expect(readNotificationSoundsPreference()).toBe(false);
          pendingFail.reject(new Error("registration refused"));
        } else if (mode === "null") {
          expect(readNotificationSoundsPreference()).toBe(false);
          pendingFail.resolve(null);
        }
        await vi.waitFor(() =>
          expect(readNotificationSoundsPreference()).toBe(true),
        );
        const oscBefore = audio.oscillators.length;
        expect(notifyAttention({ ...notice, key: `local-after-${mode}` })).toBe(
          true,
        );
        await vi.waitFor(() =>
          expect(audio.oscillators.length).toBeGreaterThan(oscBefore),
        );
      }

      // 6. Early container.getRegistration resolves active worker while register() is pending,
      // and out-of-date lookups after confirmed failure or newer worker adoption never steal ownership.
      resetServiceWorkerForTests();
      resetNotificationSoundsForTests();
      localStorage.setItem(CODDY_UI_NOTIFY_SOUNDS_STORAGE_KEY, "on");
      const slowReg = deferred<ServiceWorkerRegistration>();
      const fastLookup = deferred<ServiceWorkerRegistration | undefined>();
      const getRegistration = vi.fn(() => fastLookup.promise);
      Object.defineProperty(navigator.serviceWorker, "getRegistration", {
        configurable: true,
        value: getRegistration,
      });
      sw.register.mockImplementationOnce(() => slowReg.promise);
      sw.worker.postMessage.mockClear();
      registerServiceWorker();
      expect(getRegistration).toHaveBeenCalledWith("/");
      expect(readNotificationSoundsPreference()).toBe(false);

      fastLookup.resolve({
        active: sw.worker,
      } as unknown as ServiceWorkerRegistration);
      await vi.waitFor(() =>
        expect(sw.worker.postMessage).toHaveBeenCalledWith({
          type: SW_SOUND_INTERRUPT,
          action: "sync",
        }),
      );
      // Resolving register() with the same active worker does not double-sync.
      const callsAfterEarlySync = sw.worker.postMessage.mock.calls.length;
      slowReg.resolve({
        active: sw.worker,
      } as unknown as ServiceWorkerRegistration);
      await Promise.resolve();
      await Promise.resolve();
      expect(sw.worker.postMessage).toHaveBeenCalledTimes(callsAfterEarlySync);

      // Out-of-date lookup resolving after confirmed registration failure never leaves a stuck sync override.
      resetServiceWorkerForTests();
      resetNotificationSoundsForTests();
      localStorage.setItem(CODDY_UI_NOTIFY_SOUNDS_STORAGE_KEY, "on");
      const failReg = deferred<ServiceWorkerRegistration>();
      const staleLookup = deferred<ServiceWorkerRegistration | undefined>();
      getRegistration.mockImplementationOnce(() => staleLookup.promise);
      sw.register.mockImplementationOnce(() => failReg.promise);
      const staleWorker = { postMessage: vi.fn() };
      registerServiceWorker();
      failReg.reject(new Error("blocked"));
      await vi.waitFor(() =>
        expect(readNotificationSoundsPreference()).toBe(true),
      );
      staleLookup.resolve({
        active: staleWorker,
      } as unknown as ServiceWorkerRegistration);
      await Promise.resolve();
      await Promise.resolve();
      expect(staleWorker.postMessage).not.toHaveBeenCalled();
      expect(readNotificationSoundsPreference()).toBe(true);

      // Out-of-date lookup resolving after register() adopted another worker does not make an unrelated worker owner.
      resetServiceWorkerForTests();
      resetNotificationSoundsForTests();
      localStorage.setItem(CODDY_UI_NOTIFY_SOUNDS_STORAGE_KEY, "on");
      const fastReg = deferred<ServiceWorkerRegistration>();
      const lateLookup = deferred<ServiceWorkerRegistration | undefined>();
      getRegistration.mockImplementationOnce(() => lateLookup.promise);
      sw.register.mockImplementationOnce(() => fastReg.promise);
      const unrelatedWorker = { postMessage: vi.fn() };
      sw.worker.postMessage.mockClear();
      registerServiceWorker();
      fastReg.resolve({
        active: sw.worker,
      } as unknown as ServiceWorkerRegistration);
      await vi.waitFor(() =>
        expect(sw.worker.postMessage).toHaveBeenCalledWith({
          type: SW_SOUND_INTERRUPT,
          action: "sync",
        }),
      );
      lateLookup.resolve({
        active: unrelatedWorker,
      } as unknown as ServiceWorkerRegistration);
      await Promise.resolve();
      await Promise.resolve();
      expect(unrelatedWorker.postMessage).not.toHaveBeenCalled();

      // 7. Incoming authentic worker mute during discovery cancels a pending preview started
      // after local explicit opt-in and mutes the tab, while arbitrary non-SW sources are ignored.
      installFakeIndexedDb();
      let holdDiscoveryDecode = false;
      const heldDiscoveryDecode = deferred<AudioBuffer>();
      const discoveryBuffer = {
        duration: 0.4,
        length: 3,
        sampleRate: 44100,
        numberOfChannels: 1,
      } as unknown as AudioBuffer;
      const discoveryAudio = installFakeAudio({
        decode: () =>
          holdDiscoveryDecode
            ? heldDiscoveryDecode.promise
            : Promise.resolve(discoveryBuffer),
      });
      resetServiceWorkerForTests();
      resetNotificationSoundsForTests();
      setNotificationActionClockForTests(() => clock);
      localStorage.setItem(CODDY_UI_NOTIFY_SOUNDS_STORAGE_KEY, "on");
      const pendingRegDiscoveryMute = deferred<ServiceWorkerRegistration>();
      const pendingLookupDiscoveryMute = deferred<
        ServiceWorkerRegistration | undefined
      >();
      getRegistration.mockImplementationOnce(
        () => pendingLookupDiscoveryMute.promise,
      );
      sw.register.mockImplementationOnce(() => pendingRegDiscoveryMute.promise);
      registerServiceWorker();
      clock = 510;
      setNotificationSounds(true);
      expect(readNotificationSoundsPreference()).toBe(true);
      expect(
        await replaceCustomSound(
          "question",
          makeAudioFile("clip.wav", new Uint8Array([1, 2, 3])),
        ),
      ).toEqual({ ok: true, name: "clip.wav" });
      holdDiscoveryDecode = true;
      const decodesBeforePreview = discoveryAudio.decodedInputs.length;
      const pendingPreview = previewNotificationSound("question");
      await vi.waitFor(() =>
        expect(discoveryAudio.decodedInputs.length).toBe(
          decodesBeforePreview + 1,
        ),
      );

      // Arbitrary non-SW source (window) is ignored during discovery.
      const forgedMute = new MessageEvent("message", {
        data: {
          type: SW_SOUND_INTERRUPT,
          action: "mute",
          seq: 1,
          at: 520,
          workerId: "w-disc",
        },
      });
      Object.defineProperty(forgedMute, "source", { value: window });
      sw.swTarget.dispatchEvent(forgedMute);
      expect(readNotificationSoundsPreference()).toBe(true);

      // Authentic SW mute arriving during discovery cancels pending preview and mutes tab.
      const authenticMute = new MessageEvent("message", {
        data: {
          type: SW_SOUND_INTERRUPT,
          action: "mute",
          seq: 1,
          at: 520,
          workerId: "w-disc",
        },
      });
      Object.defineProperty(authenticMute, "source", { value: sw.worker });
      sw.swTarget.dispatchEvent(authenticMute);
      expect(readNotificationSoundsPreference()).toBe(false);
      heldDiscoveryDecode.resolve(discoveryBuffer);
      expect(await pendingPreview).toBe(false);
      expect(discoveryAudio.bufferSources).toHaveLength(0);

      // 8. Installing/waiting worker preserves pre-adoption timestamps until activation,
      // releases UI gate while waiting, and drops timestamps if redundant.
      resetServiceWorkerForTests();
      resetNotificationSoundsForTests();
      setNotificationActionClockForTests(() => clock);
      localStorage.setItem(CODDY_UI_NOTIFY_SOUNDS_STORAGE_KEY, "on");
      const waitingWorker = Object.assign(new EventTarget(), {
        state: "installed" as ServiceWorkerState,
        postMessage: vi.fn(),
      });
      const pendingWaitingReg = deferred<ServiceWorkerRegistration>();
      getRegistration.mockImplementationOnce(() => Promise.resolve(undefined));
      sw.register.mockImplementationOnce(() => pendingWaitingReg.promise);
      clock = 600;
      setPageAttention(true);
      registerServiceWorker();
      clock = 610;
      setPageAttention(false);
      window.dispatchEvent(new Event("blur"));
      pendingWaitingReg.resolve({
        active: null,
        waiting: waitingWorker,
        installing: null,
      } as unknown as ServiceWorkerRegistration);
      // Waiting worker releases UI gate without stranding existing clients or dropping timestamp@600.
      await vi.waitFor(() =>
        expect(readNotificationSoundsPreference()).toBe(true),
      );
      waitingWorker.state = "activated";
      waitingWorker.dispatchEvent(new Event("statechange"));
      expect(waitingWorker.postMessage).toHaveBeenCalledWith({
        type: SW_SOUND_INTERRUPT,
        action: "attention",
        at: 600,
      });

      // Redundant installing worker releases cleanly and drops preserved timestamps.
      resetServiceWorkerForTests();
      resetNotificationSoundsForTests();
      setNotificationActionClockForTests(() => clock);
      localStorage.setItem(CODDY_UI_NOTIFY_SOUNDS_STORAGE_KEY, "on");
      const failingInstall = Object.assign(new EventTarget(), {
        state: "installing" as ServiceWorkerState,
        postMessage: vi.fn(),
      });
      const pendingInstallReg = deferred<ServiceWorkerRegistration>();
      getRegistration.mockImplementationOnce(() => Promise.resolve(undefined));
      sw.register.mockImplementationOnce(() => pendingInstallReg.promise);
      clock = 700;
      setPageAttention(true);
      registerServiceWorker();
      pendingInstallReg.resolve({
        active: null,
        waiting: null,
        installing: failingInstall,
      } as unknown as ServiceWorkerRegistration);
      await Promise.resolve();
      await Promise.resolve();
      expect(readNotificationSoundsPreference()).toBe(false);
      failingInstall.state = "redundant";
      failingInstall.dispatchEvent(new Event("statechange"));
      expect(readNotificationSoundsPreference()).toBe(true);
      setPageAttention(false);
    } finally {
      setItemSpy?.mockRestore();
      removeItemSpy?.mockRestore();
      setNotificationActionClockForTests(null);
      sw.cleanup();
    }
  });

  test("preserves consent order when Date.now steps backward and on same-sender action ties", async () => {
    const audio = installFakeAudio();
    const sw = installRealServiceWorkerBridge(["tab-1", "tab-2"]);
    const wallClock = vi.spyOn(Date, "now").mockReturnValue(9000);
    let setItemSpy: ReturnType<typeof vi.spyOn> | undefined;
    let removeItemSpy: ReturnType<typeof vi.spyOn> | undefined;
    try {
      await enableNotifications();
      await sw.flushWorker();

      // 1. Opted in at wallclock 9000 -> first event grants 1 sound + visual 1.
      setNotificationSounds(true);
      await sw.flushWorker();
      expect(notifyAttention({ ...notice, key: "wall-1" })).toBe(true);
      await vi.waitFor(() => expect(audio.oscillators).toHaveLength(2));
      expect(sw.showNotification).toHaveBeenCalledTimes(1);
      expect(sw.showNotification.mock.calls[0]![1]).toHaveProperty(
        "silent",
        true,
      );

      // 2. Wallclock jumps backward to 4000; failed storage off must keep mute (0 sound grants + visual 2).
      wallClock.mockReturnValue(4000);
      const deny = () => {
        throw new DOMException("Quota exceeded", "QuotaExceededError");
      };
      setItemSpy = vi
        .spyOn(Storage.prototype, "setItem")
        .mockImplementation(deny);
      removeItemSpy = vi
        .spyOn(Storage.prototype, "removeItem")
        .mockImplementation(deny);
      setNotificationSounds(false);
      await sw.flushWorker();
      setItemSpy.mockRestore();
      removeItemSpy.mockRestore();
      setItemSpy = undefined;
      removeItemSpy = undefined;

      expect(readNotificationSoundsPreference()).toBe(false);
      const playCallsBeforeMuted = sw.windows[0]!.postMessage.mock.calls.filter(
        ([m]) => (m as { type?: string }).type === SW_PLAY_SOUND,
      ).length;
      expect(playCallsBeforeMuted).toBe(1);
      expect(notifyAttention({ ...notice, key: "wall-2" })).toBe(true);
      await sw.flushWorker();
      expect(sw.showNotification).toHaveBeenCalledTimes(2);
      expect(sw.showNotification.mock.calls[1]![1]).not.toHaveProperty(
        "silent",
      );
      expect(
        sw.windows[0]!.postMessage.mock.calls.filter(
          ([m]) => (m as { type?: string }).type === SW_PLAY_SOUND,
        ),
      ).toHaveLength(1);
      expect(audio.oscillators).toHaveLength(2);

      // 3. Wallclock jumps backward again to 3000; explicit re-enable restores sound (1 grant + visual 3).
      wallClock.mockReturnValue(3000);
      setNotificationSounds(true);
      await sw.flushWorker();
      expect(readNotificationSoundsPreference()).toBe(true);
      expect(notifyAttention({ ...notice, key: "wall-3" })).toBe(true);
      await vi.waitFor(() => expect(audio.oscillators).toHaveLength(4));
      expect(
        sw.windows[0]!.postMessage.mock.calls.filter(
          ([m]) => (m as { type?: string }).type === SW_PLAY_SOUND,
        ),
      ).toHaveLength(2);
      expect(sw.showNotification).toHaveBeenCalledTimes(3);
      expect(sw.showNotification.mock.calls[2]![1]).toHaveProperty(
        "silent",
        true,
      );

      // 4. Same-sender constant monotonic clock ties still strictly order enable -> failed mute -> enable.
      setNotificationActionClockForTests(() => 5000);
      setNotificationSounds(true);
      setItemSpy = vi
        .spyOn(Storage.prototype, "setItem")
        .mockImplementation(deny);
      removeItemSpy = vi
        .spyOn(Storage.prototype, "removeItem")
        .mockImplementation(deny);
      setNotificationSounds(false);
      await sw.flushWorker();
      setItemSpy.mockRestore();
      removeItemSpy.mockRestore();
      setItemSpy = undefined;
      removeItemSpy = undefined;
      expect(readNotificationSoundsPreference()).toBe(false);
      setNotificationSounds(true);
      await sw.flushWorker();
      expect(readNotificationSoundsPreference()).toBe(true);
    } finally {
      setItemSpy?.mockRestore();
      removeItemSpy?.mockRestore();
      setNotificationActionClockForTests(null);
      wallClock.mockRestore();
      sw.cleanup();
    }
  });

  test("delayed older focus relay silences earlier events without cancelling newer events issued after blur", async () => {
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
    let clock = 100;
    setNotificationActionClockForTests(() => clock);
    try {
      setNotificationSounds(true);
      await sw.flushWorker();
      await replaceCustomSound(
        "turn_finished",
        makeAudioFile("done.wav", new Uint8Array([1, 2, 3, 4])),
      );

      // 1. Event 1 issued at t=100 while both tabs are hidden; decode is held.
      holdDecodes = true;
      clock = 100;
      expect(notifyAttention({ ...notice, key: "before-visit" })).toBe(true);
      await vi.waitFor(() => expect(pendingDecodes).toHaveLength(1));

      // 2. Visiting tab-2 focuses at t=200; hold its relayed attention message to tab-1.
      const heldRelays: unknown[] = [];
      const deliverToTab1 = sw.windows[0]!.postMessage.getMockImplementation()!;
      sw.windows[0]!.postMessage.mockImplementation((data: unknown) => {
        if ((data as { action?: string }).action === "attention") {
          heldRelays.push(data);
        } else {
          deliverToTab1(data);
        }
      });
      sw.windows[1]!.focused = true;
      await sw.postFromTab("tab-2", {
        type: SW_SOUND_INTERRUPT,
        action: "attention",
        at: 200,
      });
      expect(heldRelays).toEqual([
        { type: SW_SOUND_INTERRUPT, action: "attention", at: 200 },
      ]);

      // 3. Visiting tab-2 blurs at t=250; new event 2 issued at t=300 starts decoding.
      sw.windows[1]!.focused = false;
      clock = 300;
      expect(notifyAttention({ ...notice, key: "after-blur" })).toBe(true);
      await vi.waitFor(() => expect(pendingDecodes).toHaveLength(2));

      // 4. Releasing event 1 (t=100) BEFORE the relay arrives is still silenced by SW's final focus probe;
      // then the held old focus relay from t=200 arrives while event 2 (t=300) is decoding and must not cancel it.
      pendingDecodes[0]!.resolve(makeBuffer());
      await sw.flushWorker();
      await Promise.resolve();
      expect(audio.bufferSources).toHaveLength(0);

      sw.windows[0]!.postMessage.mockImplementation(deliverToTab1);
      deliverToTab1(heldRelays[0]);

      pendingDecodes[1]!.resolve(makeBuffer());
      await vi.waitFor(() => expect(audio.bufferSources).toHaveLength(1));
      await sw.flushWorker();
      expect(audio.bufferSources).toHaveLength(1);
      expect(audio.bufferSources[0]!.started).toBe(true);
      expect(audio.bufferSources[0]!.stopped).toBe(false);

      // 5. Next normal event at t=500 also plays.
      holdDecodes = false;
      clock = 500;
      expect(notifyAttention({ ...notice, key: "next-normal" })).toBe(true);
      await vi.waitFor(() => expect(audio.bufferSources).toHaveLength(2));
      expect(audio.bufferSources[1]!.started).toBe(true);

      // 6. Successful persistent off at t=600 -> re-enable at t=700 never revives pre-off event/preview,
      // and delayed storage removal after enable@700 preserves newer event/preview at t=750.
      holdDecodes = true;
      clock = 550;
      expect(notifyAttention({ ...notice, key: "pre-persistent-off" })).toBe(
        true,
      );
      await vi.waitFor(() => expect(pendingDecodes).toHaveLength(3));
      const preOffPreview = previewNotificationSound("turn_finished");
      await vi.waitFor(() => expect(pendingDecodes).toHaveLength(4));

      // Verify local successful persistent off sends mute@at (persisted) to SW.
      clock = 600;
      localStorage.removeItem(CODDY_UI_NOTIFY_SOUNDS_STORAGE_KEY);
      await sw.postFromTab("tab-2", {
        type: SW_SOUND_INTERRUPT,
        action: "mute",
        at: 600,
        persisted: true,
      });
      clock = 700;
      localStorage.setItem(CODDY_UI_NOTIFY_SOUNDS_STORAGE_KEY, "on");
      await sw.postFromTab("tab-2", {
        type: SW_SOUND_INTERRUPT,
        action: "enable",
        at: 700,
      });
      expect(readNotificationSoundsPreference()).toBe(true);

      clock = 750;
      expect(notifyAttention({ ...notice, key: "post-persistent-on" })).toBe(
        true,
      );
      await vi.waitFor(() => expect(pendingDecodes).toHaveLength(5));
      const postOnPreview = previewNotificationSound("turn_finished");
      await vi.waitFor(() => expect(pendingDecodes).toHaveLength(6));

      // Delayed StorageEvent removal from off@600 arrives after enable@700 and post-on starts.
      window.dispatchEvent(
        new StorageEvent("storage", {
          key: CODDY_UI_NOTIFY_SOUNDS_STORAGE_KEY,
          oldValue: "on",
          newValue: null,
          storageArea: window.localStorage,
        }),
      );

      pendingDecodes[2]!.resolve(makeBuffer());
      pendingDecodes[3]!.resolve(makeBuffer());
      pendingDecodes[4]!.resolve(makeBuffer());
      pendingDecodes[5]!.resolve(makeBuffer());
      await sw.flushWorker();
      expect(await preOffPreview).toBe(false);
      expect(await postOnPreview).toBe(true);
      await vi.waitFor(() => expect(audio.bufferSources).toHaveLength(4));

      // Second persisted off/on cycle preserves valid post-enable audio across delayed removal too.
      clock = 751;
      localStorage.removeItem(CODDY_UI_NOTIFY_SOUNDS_STORAGE_KEY);
      await sw.postFromTab("tab-2", {
        type: SW_SOUND_INTERRUPT,
        action: "mute",
        at: 751,
        persisted: true,
      });
      clock = 752;
      localStorage.setItem(CODDY_UI_NOTIFY_SOUNDS_STORAGE_KEY, "on");
      await sw.postFromTab("tab-2", {
        type: SW_SOUND_INTERRUPT,
        action: "enable",
        at: 752,
        muteAt: 751,
        persisted: true,
      });
      holdDecodes = false;
      clock = 753;
      expect(await previewNotificationSound("turn_finished")).toBe(true);
      const secondCycleNode = audio.bufferSources.at(-1)!;
      window.dispatchEvent(
        new StorageEvent("storage", {
          key: CODDY_UI_NOTIFY_SOUNDS_STORAGE_KEY,
          oldValue: "on",
          newValue: null,
          storageArea: window.localStorage,
        }),
      );
      expect(secondCycleNode.stopped).toBe(false);
      holdDecodes = true;

      // A failed storage write produces no removal. Even if enable is delivered
      // first, the worker must tell a peer to retire the old preview and event only.
      clock = 755;
      const delayedPreview = previewNotificationSound("turn_finished");
      await vi.waitFor(() => expect(pendingDecodes).toHaveLength(7));
      expect(notifyAttention({ ...notice, key: "pre-delayed-mute" })).toBe(
        true,
      );
      await vi.waitFor(() => expect(pendingDecodes).toHaveLength(8));
      clock = 775;
      for (const [action, at] of [
        ["enable", 770],
        ["mute", 760],
      ] as const) {
        await sw.postFromTab("tab-2", { type: SW_SOUND_INTERRUPT, action, at });
      }
      pendingDecodes[6]!.resolve(makeBuffer());
      pendingDecodes[7]!.resolve(makeBuffer());
      await sw.flushWorker();
      expect(await delayedPreview).toBe(false);
      expect(audio.bufferSources).toHaveLength(5);
      holdDecodes = false;
      expect(await previewNotificationSound("turn_finished")).toBe(true);
      expect(notifyAttention({ ...notice, key: "post-delayed-mute" })).toBe(
        true,
      );
      await vi.waitFor(() => expect(audio.bufferSources).toHaveLength(7));

      // Successful local persistent off sends mute@at with persisted:true, and subsequent local
      // enable propagates muteAt + persisted:true even when the original mute post succeeded.
      sw.worker.postMessage.mockClear();
      clock = 780;
      setNotificationSounds(false);
      await sw.flushWorker();
      expect(sw.worker.postMessage).toHaveBeenCalledWith({
        type: SW_SOUND_INTERRUPT,
        action: "mute",
        at: 780,
        persisted: true,
      });
      sw.worker.postMessage.mockClear();
      clock = 790;
      setNotificationSounds(true);
      await sw.flushWorker();
      expect(sw.worker.postMessage).toHaveBeenCalledWith({
        type: SW_SOUND_INTERRUPT,
        action: "enable",
        at: 790,
        muteAt: 780,
        persisted: true,
      });
    } finally {
      setNotificationActionClockForTests(null);
      sw.cleanup();
    }
  });

  test("uncontrolled visiting window captures focus before discovery, posts original timestamp once on adoption even after blur, silences pre-visit decode, and preserves failed-write off and post-blur events", async () => {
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
    const sw = installRealServiceWorkerBridge(["tab-a", "tab-b"], {
      controller: false,
    });
    let clock = 100;
    setNotificationActionClockForTests(() => clock);
    let getItemSpy: ReturnType<typeof vi.spyOn> | undefined;
    let setItemSpy: ReturnType<typeof vi.spyOn> | undefined;
    let removeItemSpy: ReturnType<typeof vi.spyOn> | undefined;
    try {
      // 1. Uncontrolled B opens focused at t=200 while controller=null and both lookup promises
      // are held (even with localStorage reads denied): B immediately relays at=200 via transient
      // storage (and falls back to BroadcastChannel when quota is full) without reading getItem or
      // writing opt-in, then blurs at t=250 before register() resolves at t=300.
      resetServiceWorkerForTests();
      resetNotificationSoundsForTests();
      setNotificationActionClockForTests(() => clock);
      sw.useTab("tab-b");
      const pendingRegB = deferred<ServiceWorkerRegistration>();
      const pendingLookupB = deferred<ServiceWorkerRegistration | undefined>();
      Object.defineProperty(navigator.serviceWorker, "getRegistration", {
        configurable: true,
        value: vi.fn(() => pendingLookupB.promise),
      });
      sw.register.mockImplementationOnce(() => pendingRegB.promise);
      const storageWrites: Array<[string, string]> = [];
      const origSetItem = Storage.prototype.setItem;
      const trackSetItem = vi
        .spyOn(Storage.prototype, "setItem")
        .mockImplementation(function (this: Storage, k: string, v: string) {
          storageWrites.push([k, v]);
          return origSetItem.call(this, k, v);
        });
      getItemSpy = vi
        .spyOn(Storage.prototype, "getItem")
        .mockImplementation(() => {
          throw new DOMException("Denied", "SecurityError");
        });
      clock = 200;
      setPageAttention(true);
      registerServiceWorker();
      trackSetItem.mockRestore();
      expect(getItemSpy).not.toHaveBeenCalled();
      expect(storageWrites).toEqual([
        [
          CODDY_UI_NOTIFY_SOUNDS_ATTENTION_KEY,
          expect.stringMatching(/^at:200:/),
        ],
      ]);
      const discoveryAttentionToken = storageWrites[0]![1];

      clock = 250;
      setPageAttention(false);
      window.dispatchEvent(new Event("blur"));
      expect(getItemSpy).not.toHaveBeenCalled();

      // Adoption at t=300 still posts original focus timestamp 200 (not 300) exactly once.
      sw.worker.postMessage.mockClear();
      clock = 300;
      pendingRegB.resolve({
        active: sw.worker,
      } as unknown as ServiceWorkerRegistration);
      await vi.waitFor(() =>
        expect(sw.worker.postMessage).toHaveBeenCalledWith({
          type: SW_SOUND_INTERRUPT,
          action: "attention",
          at: 200,
        }),
      );
      await sw.flushWorker();
      expect(
        sw.worker.postMessage.mock.calls.filter(
          ([m]) => (m as { action?: string }).action === "attention",
        ),
      ).toHaveLength(1);
      expect(getItemSpy).not.toHaveBeenCalled();

      // Normal focus/blur reaction on B after adoption still posts fresh attention timestamp.
      clock = 400;
      setPageAttention(true);
      window.dispatchEvent(new Event("focus"));
      expect(sw.worker.postMessage).toHaveBeenLastCalledWith({
        type: SW_SOUND_INTERRUPT,
        action: "attention",
        at: 400,
      });
      await sw.flushWorker();
      clock = 450;
      setPageAttention(false);
      window.dispatchEvent(new Event("blur"));
      getItemSpy.mockRestore();
      getItemSpy = undefined;

      // 2. Real Chrome race: controlled A awaits WAV decode from t=100 while uncontrolled B visits
      // at t=200 and blurs at t=250 with both lookup promises still held. A's WAV finishes BEFORE B
      // learns controller -> silenced by B's immediate timestamped relay (storage and BroadcastChannel
      // quota fallback), while post-blur event@260 plays!
      const bc = installFakeBroadcastChannel();
      resetServiceWorkerForTests();
      resetNotificationSoundsForTests();
      setNotificationActionClockForTests(() => clock);
      sw.restartWorker();
      sw.useTab("tab-a");
      Object.defineProperty(navigator.serviceWorker, "controller", {
        configurable: true,
        value: sw.worker,
      });
      registerServiceWorker();
      clock = 50;
      setNotificationSounds(true);
      await sw.flushWorker();
      await replaceCustomSound(
        "turn_finished",
        makeAudioFile("done.wav", new Uint8Array([1, 2, 3, 4])),
      );

      holdDecodes = true;
      clock = 100;
      expect(notifyAttention({ ...notice, key: "before-b-visit" })).toBe(true);
      await vi.waitFor(() => expect(pendingDecodes).toHaveLength(1));

      // B's immediate discovery storage relay at t=200 arrives BEFORE B adopts controller.
      window.dispatchEvent(
        new StorageEvent("storage", {
          key: CODDY_UI_NOTIFY_SOUNDS_ATTENTION_KEY,
          oldValue: null,
          newValue: discoveryAttentionToken,
          storageArea: window.localStorage,
        }),
      );

      // Post-blur event issued at t=260 (after B blurred at 250, before B's adoption at 300).
      clock = 260;
      expect(notifyAttention({ ...notice, key: "after-b-blur" })).toBe(true);
      await vi.waitFor(() => expect(pendingDecodes).toHaveLength(2));

      // Releasing both decodes BEFORE B adopts controller silences t=100 and plays post-blur t=260.
      pendingDecodes[0]!.resolve(makeBuffer());
      pendingDecodes[1]!.resolve(makeBuffer());
      await vi.waitFor(() => expect(audio.bufferSources).toHaveLength(1));
      await sw.flushWorker();
      expect(audio.bufferSources).toHaveLength(1);
      expect(audio.bufferSources[0]!.started).toBe(true);

      // Quota-full BroadcastChannel fallback: when localStorage.setItem throws during discovery,
      // B falls back to BroadcastChannel with the original timestamp, cancelling A's earlier decode
      // while preserving post-blur audio.
      const bcReceived: unknown[] = [];
      const peerBc = new BroadcastChannel(CODDY_UI_NOTIFY_SOUNDS_ATTENTION_KEY);
      peerBc.addEventListener("message", (event) => {
        bcReceived.push((event as MessageEvent).data);
      });
      resetServiceWorkerForTests();
      resetNotificationSoundsForTests();
      setNotificationActionClockForTests(() => clock);
      sw.useTab("tab-b");
      Object.defineProperty(navigator.serviceWorker, "controller", {
        configurable: true,
        value: null,
      });
      const pendingRegQuota = deferred<ServiceWorkerRegistration>();
      sw.register.mockImplementationOnce(() => pendingRegQuota.promise);
      setItemSpy = vi
        .spyOn(Storage.prototype, "setItem")
        .mockImplementation(() => {
          throw new DOMException("Quota exceeded", "QuotaExceededError");
        });
      clock = 280;
      setPageAttention(true);
      registerServiceWorker();
      setItemSpy.mockRestore();
      setItemSpy = undefined;
      setPageAttention(false);
      peerBc.close();
      expect(bcReceived).toEqual([
        { type: SW_SOUND_INTERRUPT, action: "attention", at: 280 },
      ]);

      // Restore tab-a to verify receiving the BroadcastChannel fallback payload selectively cancels
      // pre-visit@270 while keeping post-blur@310.
      resetServiceWorkerForTests();
      resetNotificationSoundsForTests();
      setNotificationActionClockForTests(() => clock);
      sw.restartWorker();
      sw.useTab("tab-a");
      Object.defineProperty(navigator.serviceWorker, "controller", {
        configurable: true,
        value: sw.worker,
      });
      registerServiceWorker();
      clock = 265;
      setNotificationSounds(true);
      await sw.flushWorker();
      holdDecodes = true;
      clock = 270;
      expect(notifyAttention({ ...notice, key: "before-bc-visit" })).toBe(true);
      await vi.waitFor(() => expect(pendingDecodes).toHaveLength(3));
      bc.postFromAnotherTab(
        CODDY_UI_NOTIFY_SOUNDS_ATTENTION_KEY,
        bcReceived[0],
      );
      clock = 310;
      expect(notifyAttention({ ...notice, key: "after-bc-blur" })).toBe(true);
      await vi.waitFor(() => expect(pendingDecodes).toHaveLength(4));
      pendingDecodes[2]!.resolve(makeBuffer());
      pendingDecodes[3]!.resolve(makeBuffer());
      await vi.waitFor(() => expect(audio.bufferSources).toHaveLength(2));
      await sw.flushWorker();
      expect(audio.bufferSources).toHaveLength(2);
      expect(audio.bufferSources[1]!.started).toBe(true);

      // B's adoption at t=300 still delivers original attention@200 to SW without breaking post-blur audio.
      await sw.postFromTab("tab-b", {
        type: SW_SOUND_INTERRUPT,
        action: "attention",
        at: 200,
      });
      await sw.flushWorker();
      expect(sw.windows[0]!.postMessage).toHaveBeenLastCalledWith({
        type: SW_SOUND_INTERRUPT,
        action: "attention",
        at: 200,
      });

      // 3. Failed-write off in the same discovery interval as focus/blur is never lost on adoption.
      resetServiceWorkerForTests();
      resetNotificationSoundsForTests();
      setNotificationActionClockForTests(() => clock);
      localStorage.setItem(CODDY_UI_NOTIFY_SOUNDS_STORAGE_KEY, "on");
      sw.useTab("tab-b");
      Object.defineProperty(navigator.serviceWorker, "controller", {
        configurable: true,
        value: null,
      });
      const pendingRegMute = deferred<ServiceWorkerRegistration>();
      sw.register.mockImplementationOnce(() => pendingRegMute.promise);
      clock = 500;
      setPageAttention(true);
      registerServiceWorker();

      const denyWrite = () => {
        throw new DOMException("Quota exceeded", "QuotaExceededError");
      };
      setItemSpy = vi
        .spyOn(Storage.prototype, "setItem")
        .mockImplementation(denyWrite);
      removeItemSpy = vi
        .spyOn(Storage.prototype, "removeItem")
        .mockImplementation(denyWrite);
      clock = 520;
      setNotificationSounds(false);
      setItemSpy.mockRestore();
      removeItemSpy.mockRestore();
      setItemSpy = undefined;
      removeItemSpy = undefined;

      clock = 550;
      setPageAttention(false);
      window.dispatchEvent(new Event("blur"));

      sw.worker.postMessage.mockClear();
      clock = 600;
      pendingRegMute.resolve({
        active: sw.worker,
      } as unknown as ServiceWorkerRegistration);
      await vi.waitFor(() =>
        expect(sw.worker.postMessage).toHaveBeenCalledWith({
          type: SW_SOUND_INTERRUPT,
          action: "mute",
          at: 520,
        }),
      );
      expect(sw.worker.postMessage).toHaveBeenCalledWith({
        type: SW_SOUND_INTERRUPT,
        action: "attention",
        at: 500,
      });
      expect(
        sw.worker.postMessage.mock.calls.filter(
          ([m]) => (m as { action?: string }).action === "attention",
        ),
      ).toHaveLength(1);

      // 4. Pre-adoption failed-write off coalesced with explicit re-enable still carries
      // its mute cutoff on adoption so a peer retires pre-mute preview/event while fresh
      // preview, fresh event and independent visual delivery still work.
      resetServiceWorkerForTests();
      resetNotificationSoundsForTests();
      setNotificationActionClockForTests(() => clock);
      localStorage.setItem(CODDY_UI_NOTIFY_SOUNDS_STORAGE_KEY, "on");
      sw.restartWorker();
      sw.useTab("tab-b");
      Object.defineProperty(navigator.serviceWorker, "controller", {
        configurable: true,
        value: null,
      });
      const pendingRegCoalesced = deferred<ServiceWorkerRegistration>();
      sw.register.mockImplementationOnce(() => pendingRegCoalesced.promise);
      registerServiceWorker();
      setItemSpy = vi
        .spyOn(Storage.prototype, "setItem")
        .mockImplementation(denyWrite);
      removeItemSpy = vi
        .spyOn(Storage.prototype, "removeItem")
        .mockImplementation(denyWrite);
      clock = 720;
      setNotificationSounds(false);
      setItemSpy.mockRestore();
      removeItemSpy.mockRestore();
      setItemSpy = undefined;
      removeItemSpy = undefined;
      clock = 740;
      setNotificationSounds(true);

      const capturedPreAdoption: unknown[] = [];
      const deliverCoalesced = sw.worker.postMessage.getMockImplementation()!;
      sw.worker.postMessage.mockImplementation((data) => {
        capturedPreAdoption.push(data);
      });
      pendingRegCoalesced.resolve({
        active: sw.worker,
      } as unknown as ServiceWorkerRegistration);
      await vi.waitFor(() =>
        expect(capturedPreAdoption).toContainEqual({
          type: SW_SOUND_INTERRUPT,
          action: "enable",
          at: 740,
          muteAt: 720,
        }),
      );
      sw.worker.postMessage.mockImplementation(deliverCoalesced);

      // Controlled peer tab-a holds a decoded WAV preview and granted event from t=700;
      // delivering tab-b's adopted enable@740+muteAt@720 retires both without demoting ON
      // or blocking fresh preview, fresh event and visual notification.
      resetServiceWorkerForTests();
      resetNotificationSoundsForTests();
      setNotificationActionClockForTests(() => clock);
      sw.restartWorker();
      sw.useTab("tab-a");
      Object.defineProperty(navigator.serviceWorker, "controller", {
        configurable: true,
        value: sw.worker,
      });
      registerServiceWorker();
      await enableNotifications();
      clock = 650;
      setNotificationSounds(true);
      await sw.flushWorker();
      holdDecodes = false;
      await replaceCustomSound(
        "turn_finished",
        makeAudioFile("done.wav", new Uint8Array([1, 2, 3, 4])),
      );

      holdDecodes = true;
      const decodesBefore = pendingDecodes.length;
      const sourcesBefore = audio.bufferSources.length;
      const visualsBefore = sw.showNotification.mock.calls.length;
      clock = 700;
      const preCoalescedPreview = previewNotificationSound("turn_finished");
      await vi.waitFor(() =>
        expect(pendingDecodes).toHaveLength(decodesBefore + 1),
      );
      expect(notifyAttention({ ...notice, key: "pre-coalesced-mute" })).toBe(
        true,
      );
      await vi.waitFor(() =>
        expect(pendingDecodes).toHaveLength(decodesBefore + 2),
      );

      for (const msg of capturedPreAdoption) {
        await sw.postFromTab("tab-b", msg);
      }
      pendingDecodes[decodesBefore]!.resolve(makeBuffer());
      pendingDecodes[decodesBefore + 1]!.resolve(makeBuffer());
      await sw.flushWorker();
      expect(await preCoalescedPreview).toBe(false);
      expect(audio.bufferSources).toHaveLength(sourcesBefore);
      expect(readNotificationSoundsPreference()).toBe(true);

      holdDecodes = false;
      clock = 760;
      expect(await previewNotificationSound("turn_finished")).toBe(true);
      expect(notifyAttention({ ...notice, key: "post-coalesced-enable" })).toBe(
        true,
      );
      await vi.waitFor(() =>
        expect(audio.bufferSources).toHaveLength(sourcesBefore + 2),
      );
      expect(sw.showNotification.mock.calls.length).toBe(visualsBefore + 2);
      expect(sw.showNotification.mock.calls.at(-1)![1]).toHaveProperty(
        "silent",
        true,
      );
    } finally {
      getItemSpy?.mockRestore();
      setItemSpy?.mockRestore();
      removeItemSpy?.mockRestore();
      setNotificationActionClockForTests(null);
      sw.cleanup();
    }
  });

  test("completes pending worker sync on identical current reply after discovery without letting stale, wrong-source or discovery-only messages clear the gate", async () => {
    const audio = installFakeAudio();
    const sw = installRealServiceWorkerBridge(["tab-a", "tab-b"], {
      controller: false,
    });
    let clock = 100;
    setNotificationActionClockForTests(() => clock);
    let unsub: (() => void) | undefined;
    try {
      await enableNotifications();
      await vi.waitFor(() =>
        expect(sw.worker.postMessage).toHaveBeenCalledWith({
          type: SW_SOUND_INTERRUPT,
          action: "sync",
        }),
      );

      // 1. Tab B loads with controller=null and both register() and getRegistration() deferred.
      resetServiceWorkerForTests();
      resetNotificationSoundsForTests();
      setNotificationActionClockForTests(() => clock);
      sw.useTab("tab-b");
      const pendingReg1 = deferred<ServiceWorkerRegistration>();
      const pendingLookup1 = deferred<ServiceWorkerRegistration | undefined>();
      const getRegistration = vi.fn(() => pendingLookup1.promise);
      Object.defineProperty(navigator.serviceWorker, "getRegistration", {
        configurable: true,
        value: getRegistration,
      });
      sw.register.mockImplementationOnce(() => pendingReg1.promise);
      const snapshots: boolean[] = [];
      unsub = subscribeNotificationSoundsState(() => {
        snapshots.push(readNotificationSoundsPreference());
      });
      registerServiceWorker();
      expect(readNotificationSoundsPreference()).toBe(false);

      // Tab A enables while B is still discovering: B receives real SW enable (seq 1) during discovery.
      clock = 200;
      localStorage.setItem(CODDY_UI_NOTIFY_SOUNDS_STORAGE_KEY, "on");
      await sw.postFromTab("tab-a", {
        type: SW_SOUND_INTERRUPT,
        action: "enable",
        at: 200,
      });
      await sw.flushWorker();
      const enableSeq1 = sw.windows[1]!.postMessage.mock.calls.at(-1)![0] as {
        workerId: string;
        seq: number;
        at: number;
      };
      expect(enableSeq1).toMatchObject({
        type: SW_SOUND_INTERRUPT,
        action: "enable",
        seq: 1,
        at: 200,
      });
      // Discovery-only messages (including duplicates) never clear the discovery gate.
      expect(readNotificationSoundsPreference()).toBe(false);
      expect(await previewNotificationSound("question")).toBe(false);
      sw.windows[1]!.postMessage(enableSeq1);
      expect(readNotificationSoundsPreference()).toBe(false);

      // Adopting via getRegistration syncs with the same worker, which replies with the exact same enable.
      snapshots.length = 0;
      pendingLookup1.resolve({
        active: sw.worker,
      } as unknown as ServiceWorkerRegistration);
      await vi.waitFor(() =>
        expect(readNotificationSoundsPreference()).toBe(true),
      );
      expect(snapshots).toContain(true);
      expect(await previewNotificationSound("question")).toBe(true);
      expect(audio.oscillators.length).toBeGreaterThan(0);

      // Subsequent deferred register() resolution reconciles cleanly without re-closing.
      pendingReg1.resolve({
        active: sw.worker,
      } as unknown as ServiceWorkerRegistration);
      await Promise.resolve();
      await Promise.resolve();
      expect(readNotificationSoundsPreference()).toBe(true);

      // 2. While pending sync against the active worker, older seq and wrong source cannot clear the gate.
      clock = 300;
      await sw.postFromTab("tab-a", {
        type: SW_SOUND_INTERRUPT,
        action: "mute",
        at: 300,
        persisted: true,
      });
      clock = 400;
      await sw.postFromTab("tab-a", {
        type: SW_SOUND_INTERRUPT,
        action: "enable",
        at: 400,
      });
      const enableSeq3 = sw.windows[1]!.postMessage.mock.calls.at(-1)![0] as {
        workerId: string;
        seq: number;
        at: number;
      };
      expect(enableSeq3).toMatchObject({ action: "enable", seq: 3, at: 400 });

      unsub();
      unsub = undefined;
      resetServiceWorkerForTests();
      resetNotificationSoundsForTests();
      setNotificationActionClockForTests(() => clock);
      localStorage.setItem(CODDY_UI_NOTIFY_SOUNDS_STORAGE_KEY, "on");
      const pendingReg2 = deferred<ServiceWorkerRegistration>();
      const pendingLookup2 = deferred<ServiceWorkerRegistration | undefined>();
      getRegistration.mockImplementationOnce(() => pendingLookup2.promise);
      sw.register.mockImplementationOnce(() => pendingReg2.promise);
      registerServiceWorker();
      sw.windows[1]!.postMessage(enableSeq3);
      expect(readNotificationSoundsPreference()).toBe(false);

      const heldReplies: unknown[] = [];
      const deliverToTabB = sw.windows[1]!.postMessage.getMockImplementation()!;
      sw.windows[1]!.postMessage.mockImplementation((data: unknown) => {
        heldReplies.push(data);
      });
      pendingReg2.resolve({
        active: sw.worker,
      } as unknown as ServiceWorkerRegistration);
      await vi.waitFor(() => expect(heldReplies).toHaveLength(1));

      // Wrong source with exact current payload cannot clear pending sync.
      const wrongSourceEvent = new MessageEvent("message", {
        data: enableSeq3,
      });
      Object.defineProperty(wrongSourceEvent, "source", {
        value: { postMessage: vi.fn() },
      });
      sw.swTarget.dispatchEvent(wrongSourceEvent);
      expect(readNotificationSoundsPreference()).toBe(false);

      // Older sequence from the right worker cannot clear pending sync.
      deliverToTabB(enableSeq1);
      expect(readNotificationSoundsPreference()).toBe(false);

      // Exact current reply from the pending active worker clears the gate.
      sw.windows[1]!.postMessage.mockImplementation(deliverToTabB);
      deliverToTabB(heldReplies[0]);
      expect(readNotificationSoundsPreference()).toBe(true);

      // 3. Disabled origin (no "on" in storage) never opts in on matching enable sync reply.
      resetServiceWorkerForTests();
      resetNotificationSoundsForTests();
      setNotificationActionClockForTests(() => clock);
      const pendingReg3 = deferred<ServiceWorkerRegistration>();
      getRegistration.mockImplementationOnce(() => Promise.resolve(undefined));
      sw.register.mockImplementationOnce(() => pendingReg3.promise);
      registerServiceWorker();
      sw.windows[1]!.postMessage(enableSeq3);
      pendingReg3.resolve({
        active: sw.worker,
      } as unknown as ServiceWorkerRegistration);
      await sw.flushWorker();
      await Promise.resolve();
      expect(readNotificationSoundsPreference()).toBe(false);

      // 4. Matching mute reply completes sync while preserving current mute over stale "on" and keeping visuals.
      clock = 500;
      await sw.postFromTab("tab-a", {
        type: SW_SOUND_INTERRUPT,
        action: "mute",
        at: 500,
        persisted: true,
      });
      const muteSeq4 = sw.windows[1]!.postMessage.mock.calls.at(-1)![0];
      expect(muteSeq4).toMatchObject({
        action: "mute",
        seq: 4,
        at: 500,
        persisted: true,
      });

      resetServiceWorkerForTests();
      resetNotificationSoundsForTests();
      setNotificationActionClockForTests(() => clock);
      localStorage.setItem(CODDY_UI_NOTIFY_SOUNDS_STORAGE_KEY, "on");
      const pendingReg4 = deferred<ServiceWorkerRegistration>();
      getRegistration.mockImplementationOnce(() => Promise.resolve(undefined));
      sw.register.mockImplementationOnce(() => pendingReg4.promise);
      registerServiceWorker();
      sw.windows[1]!.postMessage(muteSeq4);
      pendingReg4.resolve({
        active: sw.worker,
      } as unknown as ServiceWorkerRegistration);
      await sw.flushWorker();
      await Promise.resolve();
      expect(readNotificationSoundsPreference()).toBe(false);
      expect(await previewNotificationSound("question")).toBe(false);
      const visualsBefore = sw.showNotification.mock.calls.length;
      expect(notifyAttention({ ...notice, key: "matching-mute-visual" })).toBe(
        true,
      );
      await sw.flushWorker();
      expect(sw.showNotification).toHaveBeenCalledTimes(visualsBefore + 1);
      expect(sw.showNotification.mock.calls.at(-1)![1]).not.toHaveProperty(
        "silent",
      );

      // Subsequent enable from A clears the preserved mute cleanly.
      clock = 600;
      await sw.postFromTab("tab-a", {
        type: SW_SOUND_INTERRUPT,
        action: "enable",
        at: 600,
      });
      expect(readNotificationSoundsPreference()).toBe(true);
    } finally {
      unsub?.();
      setNotificationActionClockForTests(null);
      sw.cleanup();
    }
  });
});
