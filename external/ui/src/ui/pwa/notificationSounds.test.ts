// @vitest-environment jsdom
import {
  afterEach,
  beforeEach,
  describe,
  expect,
  onTestFinished,
  test,
  vi,
} from "vitest";
import {
  installNotificationAudioActivation,
  playNotificationSound,
  readNotificationSoundsPreference,
  setNotificationSounds,
  subscribeNotificationSoundsState,
} from "./notificationSounds";
import {
  adoptServiceWorker,
  enableNotifications,
  notifyAttention,
  type AttentionNotice,
} from "./notifications";
import {
  installFakeNotification,
  restorePageAttention,
  setPageAttention,
} from "./notifications.fakes";
import { telegramLaunch } from "../telegram/launch";

vi.mock("../telegram/launch", () => ({ telegramLaunch: vi.fn() }));

const frequencies: number[] = [];
const close = vi.fn(async () => {});
const context = vi.fn(function () {
  return {
    state: "running",
    currentTime: 0,
    destination: {},
    addEventListener: vi.fn(),
    close,
    createOscillator: () => ({
      frequency: { setValueAtTime: (value: number) => frequencies.push(value) },
      connect: vi.fn(),
      addEventListener: vi.fn(),
      start: vi.fn(),
      stop: vi.fn(),
    }),
    createGain: () => ({
      gain: {
        setValueAtTime: vi.fn(),
        linearRampToValueAtTime: vi.fn(),
        exponentialRampToValueAtTime: vi.fn(),
      },
      connect: vi.fn(),
    }),
  };
});

let uninstall: () => void;
const finished: AttentionNotice = {
  kind: "turn_finished",
  sessionId: "sess_a",
  key: "turn-a",
  title: "A",
  body: "A finished",
};

beforeEach(() => {
  localStorage.clear();
  document.cookie = "coddy_ui_notify=; Max-Age=0; Path=/";
  vi.mocked(telegramLaunch).mockReturnValue(null);
  vi.stubGlobal("AudioContext", context);
  setPageAttention(true);
  uninstall = installNotificationAudioActivation();
});

afterEach(() => {
  setNotificationSounds(false);
  uninstall();
  adoptServiceWorker(null);
  frequencies.length = 0;
  vi.clearAllMocks();
  vi.unstubAllGlobals();
  restorePageAttention();
});

describe("notification sound", () => {
  test("is off by default, plays the two-tone demo, and closes audio when turned off", async () => {
    const changed = vi.fn();
    const unsubscribe = subscribeNotificationSoundsState(changed);
    expect(readNotificationSoundsPreference()).toBe(false);
    window.dispatchEvent(new Event("pointerdown"));
    expect(await playNotificationSound()).toBe(false);
    expect(context).not.toHaveBeenCalled();
    setNotificationSounds(true);
    expect(readNotificationSoundsPreference()).toBe(true);
    expect(await playNotificationSound()).toBe(true);
    expect(frequencies).toEqual([520, 760]);
    setNotificationSounds(false);
    expect(close).toHaveBeenCalledTimes(1);
    expect(changed).toHaveBeenCalledTimes(2);
    unsubscribe();
  });

  test("chimes once across kinds and chats until Coddy is visible and focused again", async () => {
    setNotificationSounds(true);
    setPageAttention(false);
    notifyAttention({ ...finished, kind: "question" });
    notifyAttention({ ...finished, kind: "permission", sessionId: "sess_b" });
    expect(frequencies).toEqual([520, 760]);

    setPageAttention(false, "visible");
    document.dispatchEvent(new Event("visibilitychange"));
    notifyAttention(finished);
    expect(frequencies).toEqual([520, 760]);

    setPageAttention(true);
    window.dispatchEvent(new Event("focus"));
    notifyAttention(finished);
    expect(frequencies).toEqual([520, 760]);
    setPageAttention(false);
    notifyAttention({ ...finished, kind: "turn_failed" });
    expect(frequencies).toEqual([520, 760, 520, 760]);
  });

  test("stays silent in Telegram even when the browser preference is enabled", async () => {
    setNotificationSounds(true);
    vi.mocked(telegramLaunch).mockReturnValue(
      {} as NonNullable<ReturnType<typeof telegramLaunch>>,
    );
    setPageAttention(false);
    notifyAttention(finished);
    expect(await playNotificationSound()).toBe(false);
    expect(frequencies).toEqual([]);
  });

  test("keeps the system sound available while Web Audio is unavailable", async () => {
    const notification = installFakeNotification("granted");
    await enableNotifications();
    vi.stubGlobal("AudioContext", undefined);
    setNotificationSounds(true);
    setPageAttention(false);
    notifyAttention(finished);
    expect(notification.instances[0]!.options.silent).not.toBe(true);
  });

  test("keeps OS notices visible and silent after the cue has played", async () => {
    const notification = installFakeNotification("granted");
    await enableNotifications();
    setNotificationSounds(true);
    setPageAttention(false);
    notifyAttention(finished);
    notifyAttention({ ...finished, kind: "question", sessionId: "sess_b" });
    expect(notification.instances.map(({ options }) => options.silent)).toEqual(
      [true, true],
    );
    expect(frequencies).toEqual([520, 760]);
  });

  test("reports a visible return that preceded worker registration", () => {
    const postMessage = vi.fn();
    adoptServiceWorker({
      active: { postMessage },
    } as unknown as ServiceWorkerRegistration);
    expect(postMessage).toHaveBeenCalledExactlyOnceWith({
      type: "coddy-attention-return",
    });
  });

  test("falls back when the active worker becomes redundant", async () => {
    const notification = installFakeNotification("granted");
    await enableNotifications();
    adoptServiceWorker({
      active: {
        postMessage() {
          throw new DOMException("Redundant worker", "InvalidStateError");
        },
      },
    } as unknown as ServiceWorkerRegistration);
    setNotificationSounds(true);
    setPageAttention(false);
    expect(notifyAttention(finished)).toBe(true);
    expect(notification.instances).toHaveLength(1);
    expect(notification.instances[0]?.options.silent).toBe(true);
    expect(frequencies).toEqual([520, 760]);
  });

  test("listens for activation only while opted in and waiting for audio", () => {
    uninstall();
    const add = vi.spyOn(window, "addEventListener");
    const remove = vi.spyOn(window, "removeEventListener");
    const read = vi.spyOn(Storage.prototype, "getItem");
    onTestFinished(() => {
      add.mockRestore();
      remove.mockRestore();
      read.mockRestore();
    });
    uninstall = installNotificationAudioActivation();
    read.mockClear();
    window.dispatchEvent(new Event("keydown"));
    window.dispatchEvent(new Event("click"));
    expect(add.mock.calls.some(([event]) => event === "keydown")).toBe(false);
    expect(read).not.toHaveBeenCalled();
    expect(context).not.toHaveBeenCalled();

    const key = "coddy_ui_notify_sounds";
    localStorage.setItem(key, "on");
    window.dispatchEvent(new StorageEvent("storage", { key, newValue: "on" }));
    expect(readNotificationSoundsPreference()).toBe(true);
    expect(add.mock.calls.some(([event]) => event === "keydown")).toBe(true);
    window.dispatchEvent(new Event("keydown"));
    expect(context).toHaveBeenCalledTimes(1);
    expect(remove.mock.calls.some(([event]) => event === "keydown")).toBe(true);
    window.dispatchEvent(new Event("keydown"));
    window.dispatchEvent(new Event("click"));
    expect(read).not.toHaveBeenCalled();

    localStorage.removeItem(key);
    window.dispatchEvent(new StorageEvent("storage", { key }));
    expect(readNotificationSoundsPreference()).toBe(false);
    expect(close).toHaveBeenCalledTimes(1);
  });

  test("mutes in the current page when storage refuses to remove the preference", async () => {
    setNotificationSounds(true);
    const remove = vi
      .spyOn(Storage.prototype, "removeItem")
      .mockImplementation(() => {
        throw new DOMException("Storage is read-only", "SecurityError");
      });
    onTestFinished(() => remove.mockRestore());
    setNotificationSounds(false);
    expect(localStorage.getItem("coddy_ui_notify_sounds")).toBe("on");
    expect(readNotificationSoundsPreference()).toBe(false);
    expect(await playNotificationSound()).toBe(false);
    expect(context).toHaveBeenCalledTimes(1);
    expect(close).toHaveBeenCalledTimes(1);
  });
});
