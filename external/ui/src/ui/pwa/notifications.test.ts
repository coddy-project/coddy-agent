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
  notificationSoundsActive,
  previewNotificationSound,
  readNotificationSoundsPreference,
  replaceCustomSound,
  resetNotificationSoundsForTests,
  setNotificationSounds,
  subscribeNotificationSoundsState,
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
      soundKey: noticeSoundKey(notice, env),
      env,
      eventGeneration: expect.any(Number),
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

function installRealServiceWorkerBridge(tabIds: [string, ...string[]]) {
  const swSource = readFileSync(
    path.resolve(import.meta.dirname, "../../../public/sw.js"),
    "utf8",
  );
  const listeners = new Map<string, (event: unknown) => void>();
  const swTarget = new EventTarget();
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
          source: { id: tabIds[0] },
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
    swTarget,
    matchAll,
    showNotification,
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
    const uninstall = installNotificationAudioActivation();
    let setItemSpy: ReturnType<typeof vi.spyOn> | undefined;
    try {
      await enableNotifications();
      const blockedRead = vi
        .spyOn(Storage.prototype, "getItem")
        .mockImplementation(() => {
          throw new DOMException("Denied", "SecurityError");
        });
      setPageAttention(true);
      window.dispatchEvent(new Event("focus"));
      await sw.flushWorker();
      expect(blockedRead).not.toHaveBeenCalled();
      blockedRead.mockRestore();
      expect(sw.windows[1]!.postMessage).toHaveBeenCalledWith({
        type: SW_SOUND_INTERRUPT,
        action: "attention",
      });
      sw.windows[1]!.postMessage.mockClear();
      setNotificationSounds(true);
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
      uninstall();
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
      // Normal enable does not spam peer tabs over the worker channel.
      await sw.flushWorker();
      expect(sw.windows[1]!.postMessage).not.toHaveBeenCalled();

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
        }),
      );

      // Peer enable never opts in a disabled origin.
      setNotificationSounds(false);
      expect(readNotificationSoundsPreference()).toBe(false);
      await sw.postFromTab("tab-2", {
        type: SW_SOUND_INTERRUPT,
        action: "enable",
      });
      expect(readNotificationSoundsPreference()).toBe(false);
    } finally {
      setItemSpy?.mockRestore();
      removeItemSpy?.mockRestore();
      unsub();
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
      await sw.postFromTab("tab-2", {
        type: SW_SOUND_INTERRUPT,
        action: "sync",
      });
      await sw.flushWorker();
      expect(sw.windows[1]!.postMessage).toHaveBeenCalledWith(
        expect.objectContaining({
          type: SW_SOUND_INTERRUPT,
          action: "mute",
          seq: 1,
        }),
      );

      // controllerchange onto a new controller object pushes active failed-write mute cleanly.
      const nextController = { postMessage: vi.fn() };
      Object.defineProperty(navigator.serviceWorker, "controller", {
        configurable: true,
        value: nextController,
      });
      sw.swTarget.dispatchEvent(new Event("controllerchange"));
      expect(nextController.postMessage).toHaveBeenCalledTimes(1);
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
});
