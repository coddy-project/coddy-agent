/**
 * Shared test doubles for browser APIs jsdom lacks (Notification, page
 * attention, Web Audio, IndexedDB and BroadcastChannel).
 */
import { vi } from "vitest";

export type FakeNotificationInstance = {
  title: string;
  options: NotificationOptions;
  onclick: ((event: Event) => void) | null;
  close: ReturnType<typeof vi.fn>;
};

export type FakeNotificationClass = {
  permission: NotificationPermission;
  requestPermission: ReturnType<typeof vi.fn>;
  instances: FakeNotificationInstance[];
};

/** installFakeNotification stubs window.Notification with the given permission. */
export function installFakeNotification(
  permission: NotificationPermission,
): FakeNotificationClass {
  const instances: FakeNotificationInstance[] = [];
  class FakeNotification {
    static permission: NotificationPermission = permission;
    static requestPermission = vi.fn(async () => FakeNotification.permission);
    static instances = instances;
    title: string;
    options: NotificationOptions;
    onclick: ((event: Event) => void) | null = null;
    close = vi.fn();
    constructor(title: string, options: NotificationOptions = {}) {
      this.title = title;
      this.options = options;
      instances.push(this);
    }
  }
  vi.stubGlobal("Notification", FakeNotification);
  return FakeNotification as unknown as FakeNotificationClass;
}

const attentionSpies: { mockRestore: () => void }[] = [];

/** setPageAttention makes the page look watched (visible and focused) or not. */
export function setPageAttention(watched: boolean): void {
  restorePageAttention();
  attentionSpies.push(
    vi
      .spyOn(document, "visibilityState", "get")
      .mockReturnValue(watched ? "visible" : "hidden"),
    vi.spyOn(document, "hasFocus").mockReturnValue(watched),
  );
}

/**
 * restorePageAttention puts the page's own attention back. Use it rather than
 * vi.restoreAllMocks(), which would also undo the matchMedia stand-in that
 * vitest.setup.ts installs for every test.
 */
export function restorePageAttention(): void {
  for (const spy of attentionSpies.splice(0)) spy.mockRestore();
}

export type RecordedOsc = {
  type: OscillatorType;
  freqStarts: Array<[number, number]>;
  freqRamps: Array<[number, number]>;
  startedAt: number | null;
  stoppedAt: number | null;
  stopCalls: number;
};

export type RecordedBufferSource = {
  buffer: AudioBuffer | null;
  started: boolean;
  stopped: boolean;
};

export function installFakeAudio(
  opts: {
    initialState?: AudioContextState;
    resumeMode?: "resolve" | "reject" | "hang";
    decode?: (bytes: ArrayBuffer) => Promise<AudioBuffer>;
    throwOnConstruct?: boolean;
  } = {},
) {
  const createdContexts: FakeAudioContext[] = [];
  const oscillators: RecordedOsc[] = [];
  const bufferSources: RecordedBufferSource[] = [];
  const decodedInputs: Uint8Array[] = [];

  class FakeAudioContext {
    state: AudioContextState = opts.initialState ?? "running";
    currentTime = 0;
    destination = {};
    resume = vi.fn(() => {
      if (opts.resumeMode === "hang") {
        return new Promise<void>(() => {});
      }
      if (opts.resumeMode === "reject") {
        return Promise.reject(new DOMException("Blocked", "NotAllowedError"));
      }
      this.state = "running";
      return Promise.resolve();
    });
    close = vi.fn(async () => {
      this.state = "closed";
    });
    decodeAudioData = vi.fn(async (buf: ArrayBuffer) => {
      decodedInputs.push(new Uint8Array(buf.slice(0)));
      if (opts.decode) {
        return await opts.decode(buf);
      }
      return {
        duration: 0.4,
        length: Math.max(1, buf.byteLength),
        sampleRate: 44100,
        numberOfChannels: 1,
      } as unknown as AudioBuffer;
    });
    createGain = vi.fn(() => ({
      gain: {
        setValueAtTime: vi.fn(),
        linearRampToValueAtTime: vi.fn(),
        exponentialRampToValueAtTime: vi.fn(),
      },
      connect: vi.fn(),
      disconnect: vi.fn(),
    }));
    createOscillator = vi.fn(() => {
      const rec: RecordedOsc = {
        type: "sine",
        freqStarts: [],
        freqRamps: [],
        startedAt: null,
        stoppedAt: null,
        stopCalls: 0,
      };
      oscillators.push(rec);
      return {
        get type() {
          return rec.type;
        },
        set type(value: OscillatorType) {
          rec.type = value;
        },
        frequency: {
          setValueAtTime: vi.fn((val: number, at: number) => {
            rec.freqStarts.push([val, at]);
          }),
          linearRampToValueAtTime: vi.fn((val: number, at: number) => {
            rec.freqRamps.push([val, at]);
          }),
        },
        connect: vi.fn(),
        disconnect: vi.fn(),
        start: vi.fn((at = 0) => {
          rec.startedAt = at;
        }),
        stop: vi.fn((at?: number) => {
          rec.stopCalls++;
          if (at !== undefined) rec.stoppedAt = at;
        }),
        onended: null as (() => void) | null,
      };
    });
    createBufferSource = vi.fn(() => {
      const rec: RecordedBufferSource = {
        buffer: null,
        started: false,
        stopped: false,
      };
      bufferSources.push(rec);
      return {
        get buffer() {
          return rec.buffer;
        },
        set buffer(value: AudioBuffer | null) {
          rec.buffer = value;
        },
        connect: vi.fn(),
        disconnect: vi.fn(),
        start: vi.fn(() => {
          rec.started = true;
        }),
        stop: vi.fn(() => {
          rec.stopped = true;
        }),
        onended: null as (() => void) | null,
      };
    });
    constructor() {
      if (opts.throwOnConstruct) {
        throw new Error("Audio hardware unavailable");
      }
      createdContexts.push(this);
    }
  }

  vi.stubGlobal("AudioContext", FakeAudioContext);
  return { createdContexts, oscillators, bufferSources, decodedInputs };
}

export function installFakeIndexedDb(
  backing = new Map<string, unknown>(),
  opts: {
    abortWriteAfterSuccess?: boolean;
    blockOpen?: boolean;
    throwOpen?: boolean;
    failReads?: boolean;
  } = {},
) {
  const open = vi.fn(() => {
    if (opts.throwOpen) {
      throw new Error("IndexedDB open denied");
    }
    const req: {
      result?: unknown;
      onsuccess?: () => void;
      onblocked?: () => void;
      onupgradeneeded?: () => void;
    } = {};
    const db = {
      objectStoreNames: { contains: () => true },
      createObjectStore: vi.fn(),
      close: vi.fn(),
      transaction: (_name: string, mode: IDBTransactionMode) => {
        const staged = new Map<string, unknown>();
        const deleted = new Set<string>();
        const tx: {
          oncomplete?: () => void;
          onabort?: () => void;
          onerror?: () => void;
          error?: Error;
          objectStore: () => {
            get: (key: string) => { result?: unknown };
            put: (value: unknown, key: string) => { onsuccess?: () => void };
            delete: (key: string) => { onsuccess?: () => void };
          };
        } = {
          objectStore: () => ({
            get: (key: string) => ({ result: backing.get(key) }),
            put: (value: unknown, key: string) => {
              const op: { onsuccess?: () => void } = {};
              staged.set(key, value);
              queueMicrotask(() => op.onsuccess?.());
              return op;
            },
            delete: (key: string) => {
              const op: { onsuccess?: () => void } = {};
              deleted.add(key);
              queueMicrotask(() => op.onsuccess?.());
              return op;
            },
          }),
        };
        queueMicrotask(() => {
          if (
            (mode === "readwrite" && opts.abortWriteAfterSuccess) ||
            (mode === "readonly" && opts.failReads)
          ) {
            tx.error = new Error("TransactionAborted");
            tx.onerror?.();
            tx.onabort?.();
            return;
          }
          if (mode === "readwrite") {
            for (const [k, v] of staged) backing.set(k, v);
            for (const k of deleted) backing.delete(k);
          }
          tx.oncomplete?.();
        });
        return tx;
      },
    };
    req.result = db;
    queueMicrotask(() => {
      if (opts.blockOpen) req.onblocked?.();
      else req.onsuccess?.();
    });
    return req;
  });
  vi.stubGlobal("indexedDB", { open });
  return { backing, open };
}

export function makeAudioFile(
  name: string,
  bytes: Uint8Array,
  type = "audio/wav",
): File {
  const file = new File([bytes.slice().buffer], name, { type });
  file.arrayBuffer = async () => bytes.slice().buffer;
  return file;
}

export function installFakeBroadcastChannel(
  opts: { throwOnConstruct?: boolean } = {},
) {
  const openChannels = new Set<FakeBroadcastChannel>();
  class FakeBroadcastChannel extends EventTarget {
    readonly name: string;
    closed = false;
    constructor(name: string) {
      super();
      if (opts.throwOnConstruct) {
        throw new DOMException("BroadcastChannel unavailable", "SecurityError");
      }
      this.name = name;
      openChannels.add(this);
    }
    postMessage(data: unknown) {
      if (this.closed) return;
      for (const peer of [...openChannels]) {
        if (peer !== this && peer.name === this.name && !peer.closed) {
          peer.dispatchEvent(new MessageEvent("message", { data }));
        }
      }
    }
    close() {
      this.closed = true;
      openChannels.delete(this);
    }
  }
  vi.stubGlobal("BroadcastChannel", FakeBroadcastChannel);
  return {
    openChannels,
    postFromAnotherTab(name: string, data: unknown) {
      const peer = new FakeBroadcastChannel(name);
      peer.postMessage(data);
      peer.close();
    },
  };
}
