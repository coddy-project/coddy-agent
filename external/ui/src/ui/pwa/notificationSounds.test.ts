import { afterEach, beforeEach, describe, expect, test, vi } from "vitest";
import { ATTENTION_KINDS, type AttentionKind } from "./notifications";
import {
  CODDY_UI_NOTIFY_SOUNDS_ATTENTION_KEY,
  CODDY_UI_NOTIFY_SOUNDS_STORAGE_KEY,
  DEFAULT_SOUND_CUES,
  SW_SOUND_INTERRUPT,
  adoptServiceWorker,
  beginNotificationSoundWorkerDiscovery,
  customSoundsSnapshot,
  finishNotificationSoundWorkerDiscovery,
  handleNotificationSoundInterrupt,
  installNotificationAudioActivation,
  loadCustomSounds,
  nextNotificationActionTime,
  notificationSoundsActive,
  playNotificationSound,
  previewNotificationSound,
  primeNotificationAudio,
  readNotificationSoundsPreference,
  replaceCustomSound,
  resetCustomSound,
  resetNotificationSoundsForTests,
  setNotificationActionClockForTests,
  setNotificationSounds,
  subscribeCustomSounds,
  subscribeNotificationSoundsState,
  syncNotificationSoundsWithWorker,
} from "./notificationSounds";
import {
  MAX_SOUND_BYTES,
  type StoredSoundRecord,
} from "./notificationSoundStore";
import {
  installFakeAudio,
  installFakeBroadcastChannel,
  installFakeIndexedDb,
  makeAudioFile,
  restorePageAttention,
  setPageAttention,
} from "./notifications.fakes";
import { telegramLaunch } from "../telegram/launch";

vi.mock("../telegram/launch", () => ({ telegramLaunch: vi.fn(() => null) }));

function deferred<T>() {
  let resolve!: (value: T) => void;
  let reject!: (reason?: unknown) => void;
  const promise = new Promise<T>((res, rej) => {
    resolve = res;
    reject = rej;
  });
  return { promise, resolve, reject };
}

function dispatchRemoteStorage(
  key: string | null,
  oldValue: string | null,
  newValue: string | null,
  storageArea: Storage | null = window.localStorage,
): void {
  window.dispatchEvent(
    new StorageEvent("storage", {
      key,
      oldValue,
      newValue,
      storageArea,
    }),
  );
}

beforeEach(() => {
  resetNotificationSoundsForTests();
  vi.mocked(telegramLaunch).mockReturnValue(null);
  setPageAttention(false);
});

afterEach(() => {
  resetNotificationSoundsForTests();
  restorePageAttention();
  vi.unstubAllGlobals();
  vi.useRealTimers();
  vi.mocked(telegramLaunch).mockReturnValue(null);
});

describe("built-in notification sound cues", () => {
  test("all five attention kinds produce distinct Web Audio signals", async () => {
    const audio = installFakeAudio();
    setNotificationSounds(true);

    const signatures = new Map<AttentionKind, string>();
    for (const kind of ATTENTION_KINDS) {
      const startIndex = audio.oscillators.length;
      expect(await playNotificationSound(kind, { source: "event" })).toBe(true);
      const played = audio.oscillators.slice(startIndex);
      expect(played.length).toBe(DEFAULT_SOUND_CUES[kind].length);
      signatures.set(
        kind,
        JSON.stringify(
          played.map((o) => ({
            type: o.type,
            freqStarts: o.freqStarts,
            freqRamps: o.freqRamps,
            startedAt: o.startedAt,
          })),
        ),
      );
    }

    expect(signatures.size).toBe(5);
    expect(new Set(signatures.values()).size).toBe(5);
  });

  test("independent authorized events do not supersede pending playback", async () => {
    const audio = installFakeAudio();
    setNotificationSounds(true);
    const results = await Promise.all([
      playNotificationSound("turn_finished"),
      playNotificationSound("question"),
    ]);
    expect(results).toEqual([true, true]);
    expect(audio.oscillators).toHaveLength(
      DEFAULT_SOUND_CUES.turn_finished.length +
        DEFAULT_SOUND_CUES.question.length,
    );
  });

  test("overlapping custom events of the same kind both start without cutting short active audio, while mute cancels active and pending sounds without replay", async () => {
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
    setNotificationSounds(true);
    await replaceCustomSound(
      "turn_finished",
      makeAudioFile("done.wav", new Uint8Array([1, 2, 3, 4])),
    );

    holdDecodes = true;
    const first = playNotificationSound("turn_finished");
    await vi.waitFor(() => expect(pendingDecodes).toHaveLength(1));
    const second = playNotificationSound("turn_finished");
    await vi.waitFor(() => expect(pendingDecodes).toHaveLength(2));

    // Releasing the first starts it; releasing the second starts it too without stopping the first.
    pendingDecodes[0]!.resolve(makeBuffer());
    expect(await first).toBe(true);
    expect(audio.bufferSources).toHaveLength(1);
    expect(audio.bufferSources[0]!.started).toBe(true);
    expect(audio.bufferSources[0]!.stopped).toBe(false);

    pendingDecodes[1]!.resolve(makeBuffer());
    expect(await second).toBe(true);
    expect(audio.bufferSources).toHaveLength(2);
    expect(audio.bufferSources[0]!.stopped).toBe(false);
    expect(audio.bufferSources[1]!.started).toBe(true);
    expect(audio.bufferSources[1]!.stopped).toBe(false);

    // A third pending event is cancelled by mute along with both active events and never replays after unmute.
    const third = playNotificationSound("turn_finished");
    await vi.waitFor(() => expect(pendingDecodes).toHaveLength(3));
    setNotificationSounds(false);
    expect(audio.bufferSources[0]!.stopped).toBe(true);
    expect(audio.bufferSources[1]!.stopped).toBe(true);

    setNotificationSounds(true);
    pendingDecodes[2]!.resolve(makeBuffer());
    expect(await third).toBe(false);
    expect(audio.bufferSources).toHaveLength(2);

    // A new event after unmute plays normally.
    holdDecodes = false;
    expect(await playNotificationSound("turn_finished")).toBe(true);
    expect(audio.bufferSources).toHaveLength(3);
  });

  test("replacing a preview supersedes an earlier preview without stopping an active event", async () => {
    installFakeIndexedDb();
    const pendingDecodes: Array<ReturnType<typeof deferred<AudioBuffer>>> = [];
    let holdDecodes = false;
    const makeBuffer = () =>
      ({
        duration: 0.4,
        length: 8000,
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
    setNotificationSounds(true);
    await replaceCustomSound(
      "turn_finished",
      makeAudioFile("event.wav", new Uint8Array([1, 2])),
    );
    await replaceCustomSound(
      "question",
      makeAudioFile("preview.wav", new Uint8Array([3, 4])),
    );

    // Active event stays playing while previews supersede one another.
    expect(await playNotificationSound("turn_finished")).toBe(true);
    expect(audio.bufferSources).toHaveLength(1);
    expect(audio.bufferSources[0]!.stopped).toBe(false);

    holdDecodes = true;
    const firstPreview = previewNotificationSound("question");
    await vi.waitFor(() => expect(pendingDecodes).toHaveLength(1));
    const secondPreview = previewNotificationSound("question");
    await vi.waitFor(() => expect(pendingDecodes).toHaveLength(2));

    pendingDecodes[0]!.resolve(makeBuffer());
    expect(await firstPreview).toBe(false);
    expect(audio.bufferSources).toHaveLength(1);

    pendingDecodes[1]!.resolve(makeBuffer());
    expect(await secondPreview).toBe(true);
    expect(audio.bufferSources).toHaveLength(2);
    expect(audio.bufferSources[0]!.stopped).toBe(false);
    expect(audio.bufferSources[1]!.stopped).toBe(false);

    // A third preview stops the second preview but leaves the active event untouched.
    holdDecodes = false;
    expect(await previewNotificationSound("question")).toBe(true);
    expect(audio.bufferSources).toHaveLength(3);
    expect(audio.bufferSources[0]!.stopped).toBe(false);
    expect(audio.bufferSources[1]!.stopped).toBe(true);
    expect(audio.bufferSources[2]!.stopped).toBe(false);
  });

  test("beforeStart revalidation gates fallback cues and rechecks mute and local focus afterwards", async () => {
    installFakeIndexedDb();
    let failDecode = false;
    const audio = installFakeAudio({
      decode: async (buf) => {
        if (failDecode) throw new Error("corrupt");
        return {
          duration: 0.4,
          length: buf.byteLength,
          sampleRate: 44100,
          numberOfChannels: 1,
        } as unknown as AudioBuffer;
      },
    });
    setNotificationSounds(true);
    await replaceCustomSound(
      "question",
      makeAudioFile("clip.wav", new Uint8Array([1, 2, 3])),
    );

    // Corrupt stored audio falls back to built-in cue only if beforeStart still approves.
    failDecode = true;
    expect(
      await playNotificationSound("question", {
        source: "event",
        beforeStart: async () => false,
      }),
    ).toBe(false);
    expect(audio.bufferSources).toHaveLength(0);
    expect(audio.oscillators).toHaveLength(0);

    // Muting while beforeStart is pending prevents delayed start even if beforeStart returns true.
    failDecode = false;
    const gateMute = deferred<boolean>();
    const mutedDuringCheck = playNotificationSound("question", {
      source: "event",
      beforeStart: () => gateMute.promise,
    });
    await vi.waitFor(() => expect(audio.decodedInputs).toHaveLength(3));
    setNotificationSounds(false);
    gateMute.resolve(true);
    expect(await mutedDuringCheck).toBe(false);
    expect(audio.bufferSources).toHaveLength(0);

    // Local focus gained while beforeStart is pending also suppresses start.
    setNotificationSounds(true);
    const gateFocus = deferred<boolean>();
    const focusedDuringCheck = playNotificationSound("question", {
      source: "event",
      beforeStart: () => gateFocus.promise,
    });
    await vi.waitFor(() => expect(audio.decodedInputs).toHaveLength(4));
    setPageAttention(true);
    gateFocus.resolve(true);
    expect(await focusedDuringCheck).toBe(false);
    expect(audio.bufferSources).toHaveLength(0);
  });

  test("preview and background events use the same Web Audio path", async () => {
    const audio = installFakeAudio();
    setNotificationSounds(true);
    setPageAttention(true);
    // Background event is suppressed when page has attention, preview still plays.
    expect(await playNotificationSound("question", { source: "event" })).toBe(
      false,
    );
    expect(audio.oscillators).toHaveLength(0);
    expect(await previewNotificationSound("question")).toBe(true);
    expect(audio.oscillators).toHaveLength(DEFAULT_SOUND_CUES.question.length);
  });
});

describe("custom notification sound lifecycle", () => {
  test("plays each fresh IndexedDB buffer without copying it before decode", async () => {
    const backing = new Map<string, StoredSoundRecord>();
    const readStored = backing.get.bind(backing);
    const reads: ArrayBuffer[] = [];
    // Model IndexedDB's structured deserialization; the shared fake returns references.
    vi.spyOn(backing, "get").mockImplementation((kind) => {
      const record = readStored(kind);
      if (!record) return undefined;
      const bytes = record.bytes.slice(0);
      reads.push(bytes);
      return { ...record, bytes };
    });
    installFakeIndexedDb(backing);
    const audio = installFakeAudio({
      decode: async (bytes) => {
        const length = bytes.byteLength;
        structuredClone(bytes, { transfer: [bytes] });
        return { duration: 0.4, length } as AudioBuffer;
      },
    });
    setNotificationSounds(true);
    const kind = "turn_finished";
    expect(
      await replaceCustomSound(
        kind,
        makeAudioFile("done.wav", new Uint8Array([1, 2])),
      ),
    ).toEqual({ ok: true, name: "done.wav" });
    const saved = readStored(kind)!;
    expect(saved.bytes.byteLength).toBe(2);

    expect(await playNotificationSound(kind)).toBe(true);
    const decode = audio.createdContexts[0]!.decodeAudioData;
    expect(decode.mock.lastCall?.[0] === reads[0]).toBe(true);
    expect(reads[0]!.byteLength).toBe(0);
    expect(saved.bytes.byteLength).toBe(2);

    expect(await previewNotificationSound(kind)).toBe(true);
    expect(decode.mock.lastCall?.[0] === reads[1]).toBe(true);
    expect(reads[1] === reads[0]).toBe(false);

    // Another tab can replace the clip without changing metadata or notifying this tab.
    backing.set(kind, { ...saved, bytes: new Uint8Array([3, 4]).buffer });
    expect(await playNotificationSound(kind)).toBe(true);
    expect(decode.mock.lastCall?.[0] === reads[2]).toBe(true);
    expect(audio.decodedInputs.slice(1)).toEqual([
      new Uint8Array([1, 2]),
      new Uint8Array([1, 2]),
      new Uint8Array([3, 4]),
    ]);
    expect(audio.bufferSources).toHaveLength(3);
  });

  test("saved custom file plays for its kind across reload while others stay default, and reset restores default", async () => {
    const backing = new Map<string, unknown>();
    installFakeIndexedDb(backing);
    const audio = installFakeAudio();
    setNotificationSounds(true);

    const rawBytes = new Uint8Array([10, 20, 30, 40]);
    const saved = await replaceCustomSound(
      "turn_finished",
      makeAudioFile("done.wav", rawBytes),
    );
    expect(saved).toEqual({ ok: true, name: "done.wav" });
    // Origin-local storage holds only the boolean opt-in, never audio bytes, filename or a host-wide cookie.
    expect(localStorage.getItem(CODDY_UI_NOTIFY_SOUNDS_STORAGE_KEY)).toBe("on");
    expect(document.cookie).not.toContain(CODDY_UI_NOTIFY_SOUNDS_STORAGE_KEY);

    // Mutate source buffer to verify an independent clone was persisted.
    rawBytes.fill(0);

    // Event for turn_finished plays custom clip; turn_failed still plays synthetic default.
    expect(await playNotificationSound("turn_finished")).toBe(true);
    expect(audio.bufferSources).toHaveLength(1);
    expect(audio.decodedInputs.at(-1)).toEqual(
      new Uint8Array([10, 20, 30, 40]),
    );

    const oscBefore = audio.oscillators.length;
    expect(await playNotificationSound("turn_failed")).toBe(true);
    expect(audio.oscillators.length).toBeGreaterThan(oscBefore);
    expect(audio.bufferSources).toHaveLength(1);

    // Simulate page reload by clearing in-memory state while preserving IndexedDB and origin storage.
    resetNotificationSoundsForTests();
    localStorage.setItem(CODDY_UI_NOTIFY_SOUNDS_STORAGE_KEY, "on");
    await loadCustomSounds();
    expect(customSoundsSnapshot().turn_finished?.name).toBe("done.wav");
    expect(customSoundsSnapshot().turn_failed).toBeUndefined();

    expect(await playNotificationSound("turn_finished")).toBe(true);
    expect(audio.bufferSources).toHaveLength(2);

    // Reset restores built-in cue for turn_finished.
    expect(await resetCustomSound("turn_finished")).toEqual({ ok: true });
    expect(customSoundsSnapshot().turn_finished).toBeUndefined();
    expect(backing.has("turn_finished")).toBe(false);
    const oscAfterReset = audio.oscillators.length;
    expect(await playNotificationSound("turn_finished")).toBe(true);
    expect(audio.oscillators.length).toBeGreaterThan(oscAfterReset);
  });

  test("a reset in another tab also takes effect in an open chat", async () => {
    const bc = installFakeBroadcastChannel();
    const backing = new Map<string, unknown>();
    installFakeIndexedDb(backing);
    const audio = installFakeAudio();
    const onStoreChange = vi.fn();
    const unsubscribe = subscribeCustomSounds(onStoreChange);
    setNotificationSounds(true);
    await replaceCustomSound(
      "turn_finished",
      makeAudioFile("done.wav", new Uint8Array([1, 2])),
    );
    expect(await playNotificationSound("turn_finished")).toBe(true);
    expect(audio.bufferSources).toHaveLength(1);
    backing.delete("turn_finished");
    bc.postFromAnotherTab("coddy_ui_notify_sounds_store", null);
    await vi.waitFor(() =>
      expect(customSoundsSnapshot().turn_finished).toBeUndefined(),
    );
    expect(await playNotificationSound("turn_finished")).toBe(true);
    expect(audio.bufferSources).toHaveLength(1);
    expect(audio.oscillators.length).toBeGreaterThan(0);
    unsubscribe();
  });

  test("accepts all five supported extensions when browser decodes them", async () => {
    installFakeIndexedDb();
    installFakeAudio();
    for (const ext of ["mp3", "wav", "ogg", "m4a", "flac"] as const) {
      const res = await replaceCustomSound(
        "permission",
        makeAudioFile(`cue.${ext}`, new Uint8Array([1, 2, 3]), "audio/mpeg"),
      );
      expect(res).toEqual({ ok: true, name: `cue.${ext}` });
    }
  });
});

describe("invalid replacement and storage safety", () => {
  test("rejects empty, unsupported extension and >1 MiB before decoding", async () => {
    installFakeIndexedDb();
    const audio = installFakeAudio();

    expect(
      await replaceCustomSound(
        "question",
        makeAudioFile("empty.wav", new Uint8Array()),
      ),
    ).toEqual({ ok: false, refusal: "empty" });

    expect(
      await replaceCustomSound(
        "question",
        makeAudioFile("fake.txt", new Uint8Array([1, 2, 3]), "audio/mpeg"),
      ),
    ).toEqual({ ok: false, refusal: "unsupported-format" });

    const big = new Uint8Array(MAX_SOUND_BYTES + 1);
    expect(
      await replaceCustomSound(
        "question",
        makeAudioFile("huge.mp3", big, "audio/mpeg"),
      ),
    ).toEqual({ ok: false, refusal: "too-large" });

    // No AudioContext was even constructed or decodeAudioData called.
    expect(audio.createdContexts).toHaveLength(0);
    expect(audio.decodedInputs).toHaveLength(0);
  });

  test("rejects corrupt audio and clips longer than 10 seconds while preserving previous choice", async () => {
    installFakeIndexedDb();
    let mode: "ok" | "corrupt" | "long" = "ok";
    installFakeAudio({
      decode: async (buf) => {
        if (mode === "corrupt") throw new Error("Decode error");
        return {
          duration: mode === "long" ? 10.5 : 0.8,
          length: buf.byteLength,
          sampleRate: 44100,
          numberOfChannels: 1,
        } as unknown as AudioBuffer;
      },
    });

    expect(
      await replaceCustomSound(
        "turn_failed",
        makeAudioFile("valid.ogg", new Uint8Array([5, 6, 7])),
      ),
    ).toEqual({ ok: true, name: "valid.ogg" });

    mode = "corrupt";
    expect(
      await replaceCustomSound(
        "turn_failed",
        makeAudioFile("corrupt.mp3", new Uint8Array([9, 9, 9]), "audio/mpeg"),
      ),
    ).toEqual({ ok: false, refusal: "unreadable" });
    expect(customSoundsSnapshot().turn_failed?.name).toBe("valid.ogg");

    mode = "long";
    expect(
      await replaceCustomSound(
        "turn_failed",
        makeAudioFile("symphony.mp3", new Uint8Array([1, 2, 3]), "audio/mpeg"),
      ),
    ).toEqual({ ok: false, refusal: "too-long" });
    expect(customSoundsSnapshot().turn_failed?.name).toBe("valid.ogg");
  });

  test("aborted or failed IndexedDB transaction preserves previous choice and reports storage error", async () => {
    const backing = new Map<string, unknown>();
    installFakeIndexedDb(backing);
    installFakeAudio();
    expect(
      await replaceCustomSound(
        "permission",
        makeAudioFile("first.wav", new Uint8Array([1, 2])),
      ),
    ).toEqual({ ok: true, name: "first.wav" });

    installFakeIndexedDb(backing, { abortWriteAfterSuccess: true });
    expect(
      await replaceCustomSound(
        "permission",
        makeAudioFile("second.wav", new Uint8Array([3, 4])),
      ),
    ).toEqual({ ok: false, refusal: "storage" });
    expect(customSoundsSnapshot().permission?.name).toBe("first.wav");

    installFakeIndexedDb(backing, { blockOpen: true });
    expect(await resetCustomSound("permission")).toEqual({
      ok: false,
      refusal: "storage",
    });
    expect(customSoundsSnapshot().permission?.name).toBe("first.wav");

    installFakeIndexedDb(backing, { throwOpen: true });
    expect(
      await replaceCustomSound(
        "permission",
        makeAudioFile("third.wav", new Uint8Array([5, 6])),
      ),
    ).toEqual({ ok: false, refusal: "storage" });
    expect(customSoundsSnapshot().permission?.name).toBe("first.wav");
  });

  test("stale replacement cannot overwrite a newer reset on the same kind", async () => {
    const { backing } = installFakeIndexedDb();
    const slowDecode = deferred<AudioBuffer>();
    installFakeAudio({ decode: () => slowDecode.promise });

    const slowReplace = replaceCustomSound(
      "subagent_permission",
      makeAudioFile("slow.wav", new Uint8Array([1, 2, 3])),
    );
    const reset = resetCustomSound("subagent_permission");
    slowDecode.resolve({
      duration: 0.5,
      length: 3,
      sampleRate: 44100,
      numberOfChannels: 1,
    } as unknown as AudioBuffer);

    await Promise.all([slowReplace, reset]);
    expect(customSoundsSnapshot().subagent_permission).toBeUndefined();
    expect(backing.has("subagent_permission")).toBe(false);
  });

  test("falls back directly to built-in cue when IndexedDB read fails or stored clip cannot decode", async () => {
    const backing = new Map<string, unknown>();
    installFakeIndexedDb(backing);
    let failDecode = false;
    const audio = installFakeAudio({
      decode: async (buf) => {
        if (failDecode) throw new Error("corrupt");
        return {
          duration: 0.4,
          length: buf.byteLength,
          sampleRate: 44100,
          numberOfChannels: 1,
        } as unknown as AudioBuffer;
      },
    });
    setNotificationSounds(true);
    await replaceCustomSound(
      "question",
      makeAudioFile("clip.wav", new Uint8Array([1, 2, 3])),
    );

    failDecode = true;
    expect(await playNotificationSound("question")).toBe(true);
    expect(audio.bufferSources).toHaveLength(0);
    expect(audio.oscillators.length).toBe(DEFAULT_SOUND_CUES.question.length);

    failDecode = false;
    installFakeIndexedDb(backing, { failReads: true });
    const oscBefore = audio.oscillators.length;
    expect(await playNotificationSound("question")).toBe(true);
    expect(audio.oscillators.length).toBeGreaterThan(oscBefore);
  });
});

describe("autoplay, mute, foreground and Telegram safety", () => {
  test("without opt-in neither events nor previews open the audio context or the sound store", async () => {
    const idb = installFakeIndexedDb(
      new Map<string, StoredSoundRecord>([
        [
          "question",
          {
            name: "saved.wav",
            mimeType: "audio/wav",
            bytes: new Uint8Array([1, 2]).buffer,
            durationSec: 0.4,
            updatedAt: 1,
          },
        ],
      ]),
    );
    const audio = installFakeAudio();

    expect(readNotificationSoundsPreference()).toBe(false);
    primeNotificationAudio();
    expect(await playNotificationSound("question")).toBe(false);
    expect(await previewNotificationSound("question")).toBe(false);
    expect(audio.createdContexts).toHaveLength(0);
    expect(idb.open).not.toHaveBeenCalled();
  });

  test("never waits indefinitely on a hanging autoplay resume and unlocks on a later trusted gesture", async () => {
    vi.useFakeTimers();
    const idb = installFakeIndexedDb();
    const listeners = new Map<string, EventListener>();
    const addSpy = vi
      .spyOn(window, "addEventListener")
      .mockImplementation((type, listener) => {
        if (typeof listener === "function") {
          listeners.set(String(type), listener);
        }
      });
    const audio = installFakeAudio({
      initialState: "suspended",
      resumeMode: "hang",
    });
    const uninstall = installNotificationAudioActivation();
    addSpy.mockRestore();
    localStorage.setItem(CODDY_UI_NOTIFY_SOUNDS_STORAGE_KEY, "on");

    const blockedPlay = playNotificationSound("turn_finished");
    await vi.advanceTimersByTimeAsync(200);
    expect(await blockedPlay).toBe(false);
    expect(audio.oscillators).toHaveLength(0);

    const ctx = audio.createdContexts[0]!;
    ctx.resume.mockImplementation(() => {
      ctx.state = "running";
      return Promise.resolve();
    });
    const resumeCallsBefore = ctx.resume.mock.calls.length;
    const idbOpensBefore = idb.open.mock.calls.length;

    // Untrusted synthetic events do not unlock audio.
    const onPointerDown = listeners.get("pointerdown")!;
    onPointerDown({ isTrusted: false } as Event);
    expect(ctx.state).toBe("suspended");

    // Later trusted user interaction unlocks the context cleanly without touching IndexedDB.
    onPointerDown({ isTrusted: true } as Event);
    expect(ctx.state).toBe("running");
    expect(ctx.resume.mock.calls.length).toBe(resumeCallsBefore + 1);
    expect(idb.open.mock.calls.length).toBe(idbOpensBefore);
    // Repeated gestures do not keep calling resume once unlocked.
    onPointerDown({ isTrusted: true } as Event);
    expect(ctx.resume.mock.calls.length).toBe(resumeCallsBefore + 1);
    expect(audio.oscillators).toHaveLength(0);

    // Subsequent background event plays normally.
    expect(await playNotificationSound("turn_finished")).toBe(true);
    expect(audio.oscillators.length).toBeGreaterThan(0);
    uninstall();
  });

  test("muting or returning to foreground during pending decode prevents stale playback and stops active audio", async () => {
    installFakeIndexedDb();
    let pendingDecode: ReturnType<typeof deferred<AudioBuffer>> | null = null;
    const audio = installFakeAudio({
      decode: async (buf) => {
        if (pendingDecode) return await pendingDecode.promise;
        return {
          duration: 0.5,
          length: buf.byteLength,
          sampleRate: 44100,
          numberOfChannels: 1,
        } as unknown as AudioBuffer;
      },
    });
    setNotificationSounds(true);
    await replaceCustomSound(
      "turn_finished",
      makeAudioFile("clip.wav", new Uint8Array([1, 2, 3])),
    );

    // Case 1: Mute while async decode is pending.
    pendingDecode = deferred<AudioBuffer>();
    const playWhileMuting = playNotificationSound("turn_finished");
    await vi.waitFor(() => expect(audio.decodedInputs).toHaveLength(2));
    setNotificationSounds(false);
    pendingDecode.resolve({
      duration: 0.5,
      length: 3,
      sampleRate: 44100,
      numberOfChannels: 1,
    } as unknown as AudioBuffer);
    expect(await playWhileMuting).toBe(false);
    expect(audio.bufferSources).toHaveLength(0);

    // Case 2: Return to foreground while async decode is pending.
    setNotificationSounds(true);
    pendingDecode = deferred<AudioBuffer>();
    const playWhileReturning = playNotificationSound("turn_finished");
    await vi.waitFor(() => expect(audio.decodedInputs).toHaveLength(3));
    setPageAttention(true);
    pendingDecode.resolve({
      duration: 0.5,
      length: 3,
      sampleRate: 44100,
      numberOfChannels: 1,
    } as unknown as AudioBuffer);
    expect(await playWhileReturning).toBe(false);
    expect(audio.bufferSources).toHaveLength(0);

    // Case 3: Active playing cue stops immediately when disabled.
    setPageAttention(false);
    pendingDecode = null;
    expect(await playNotificationSound("turn_finished")).toBe(true);
    expect(audio.bufferSources).toHaveLength(1);
    expect(audio.bufferSources[0]!.stopped).toBe(false);
    setNotificationSounds(false);
    expect(audio.bufferSources[0]!.stopped).toBe(true);
    expect(readNotificationSoundsPreference()).toBe(false);
    expect(localStorage.getItem(CODDY_UI_NOTIFY_SOUNDS_STORAGE_KEY)).toBeNull();
  });

  test("muting in another tab stops active and in-flight events while Settings is unmounted", async () => {
    vi.stubGlobal("BroadcastChannel", undefined);
    installFakeIndexedDb();
    const pendingDecodes: Array<ReturnType<typeof deferred<AudioBuffer>>> = [];
    let holdDecodes = false;
    const makeBuffer = () =>
      ({
        duration: 0.5,
        length: 3,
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
    const uninstall = installNotificationAudioActivation();
    setNotificationSounds(true);
    await replaceCustomSound(
      "turn_finished",
      makeAudioFile("clip.wav", new Uint8Array([1, 2, 3])),
    );

    // Active playback stops when another tab removes the opt-in key, even without BroadcastChannel.
    expect(await playNotificationSound("turn_finished")).toBe(true);
    expect(audio.bufferSources).toHaveLength(1);
    expect(audio.bufferSources[0]!.stopped).toBe(false);
    localStorage.removeItem(CODDY_UI_NOTIFY_SOUNDS_STORAGE_KEY);
    dispatchRemoteStorage(CODDY_UI_NOTIFY_SOUNDS_STORAGE_KEY, "on", null);
    expect(audio.bufferSources[0]!.stopped).toBe(true);

    // Rapid mute -> reenable in another tab still cancels in-flight audio via oldValue/newValue
    // even when localStorage already reads "on" again, without swallowing a fresh event afterwards.
    setNotificationSounds(true);
    holdDecodes = true;
    const inflight = playNotificationSound("turn_finished");
    await vi.waitFor(() => expect(pendingDecodes).toHaveLength(1));
    // Simulate another tab turning off then immediately back on before storage events flush here.
    localStorage.removeItem(CODDY_UI_NOTIFY_SOUNDS_STORAGE_KEY);
    localStorage.setItem(CODDY_UI_NOTIFY_SOUNDS_STORAGE_KEY, "on");
    dispatchRemoteStorage(CODDY_UI_NOTIFY_SOUNDS_STORAGE_KEY, "on", null);
    const freshAfterMute = playNotificationSound("turn_finished");
    await vi.waitFor(() => expect(pendingDecodes).toHaveLength(2));
    dispatchRemoteStorage(CODDY_UI_NOTIFY_SOUNDS_STORAGE_KEY, null, "on");

    // Unrelated sessionStorage event does not cancel legitimate event audio.
    dispatchRemoteStorage(
      CODDY_UI_NOTIFY_SOUNDS_STORAGE_KEY,
      "on",
      null,
      window.sessionStorage,
    );

    pendingDecodes[0]!.resolve(makeBuffer());
    pendingDecodes[1]!.resolve(makeBuffer());
    expect(await inflight).toBe(false);
    expect(await freshAfterMute).toBe(true);
    expect(audio.bufferSources).toHaveLength(2);

    // Out-of-order mute@300 after enable@400 cancels pre-300 event & preview without killing post-400 work,
    // and a delayed storage removal after enable@400 does not kill newer work while a real off still stops audio.
    const clockBase = Date.now() + 10_000;
    let clock = clockBase + 100;
    setNotificationActionClockForTests(() => clock);
    const worker = { postMessage: vi.fn() };
    adoptServiceWorker({
      active: worker,
    } as unknown as ServiceWorkerRegistration);
    try {
      clock = clockBase + 200;
      const oldEvent = playNotificationSound("turn_finished");
      await vi.waitFor(() => expect(pendingDecodes).toHaveLength(3));
      const oldPreview = previewNotificationSound("turn_finished");
      await vi.waitFor(() => expect(pendingDecodes).toHaveLength(4));

      clock = clockBase + 400;
      expect(
        handleNotificationSoundInterrupt(
          {
            type: SW_SOUND_INTERRUPT,
            action: "enable",
            seq: 2,
            at: clockBase + 400,
            workerId: "w-ooo",
          },
          worker,
        ),
      ).toBe(true);
      clock = clockBase + 450;
      const newEvent = playNotificationSound("turn_finished");
      await vi.waitFor(() => expect(pendingDecodes).toHaveLength(5));
      const newPreview = previewNotificationSound("turn_finished");
      await vi.waitFor(() => expect(pendingDecodes).toHaveLength(6));

      // Out-of-order persisted mute@300 and delayed storage removal from off@300 arrive after enable@400.
      expect(
        handleNotificationSoundInterrupt(
          {
            type: SW_SOUND_INTERRUPT,
            action: "mute",
            seq: 1,
            at: clockBase + 300,
            persisted: true,
            workerId: "w-ooo",
          },
          worker,
        ),
      ).toBe(false);
      dispatchRemoteStorage(CODDY_UI_NOTIFY_SOUNDS_STORAGE_KEY, "on", null);
      expect(readNotificationSoundsPreference()).toBe(true);

      pendingDecodes[2]!.resolve(makeBuffer());
      pendingDecodes[3]!.resolve(makeBuffer());
      pendingDecodes[4]!.resolve(makeBuffer());
      pendingDecodes[5]!.resolve(makeBuffer());
      expect(await oldEvent).toBe(false);
      expect(await oldPreview).toBe(false);
      expect(await newEvent).toBe(true);
      expect(await newPreview).toBe(true);
      expect(audio.bufferSources).toHaveLength(4);

      // Same-seq enable@560 carrying an advanced muteAt@520 retires pre-mute AND during-mute audio
      // without demoting ON or stopping post-560 audio, while invalid muteAt is ignored.
      holdDecodes = false;
      clock = clockBase + 500;
      expect(await playNotificationSound("turn_finished")).toBe(true);
      const preCutoffEventNode = audio.bufferSources.at(-1)!;
      expect(await previewNotificationSound("turn_finished")).toBe(true);
      const preCutoffPreviewNode = audio.bufferSources.at(-1)!;
      clock = clockBase + 550;
      expect(await playNotificationSound("turn_finished")).toBe(true);
      const duringMuteEventNode = audio.bufferSources.at(-1)!;
      clock = clockBase + 570;
      expect(await playNotificationSound("turn_finished")).toBe(true);
      const postCutoffEventNode = audio.bufferSources.at(-1)!;
      expect(
        handleNotificationSoundInterrupt(
          {
            type: SW_SOUND_INTERRUPT,
            action: "enable",
            seq: 2,
            at: clockBase + 560,
            muteAt: clockBase + 570,
            workerId: "w-ooo",
          },
          worker,
        ),
      ).toBe(false);
      expect(preCutoffEventNode.stopped).toBe(false);
      expect(preCutoffPreviewNode.stopped).toBe(false);
      expect(duringMuteEventNode.stopped).toBe(false);
      expect(postCutoffEventNode.stopped).toBe(false);
      expect(
        handleNotificationSoundInterrupt(
          {
            type: SW_SOUND_INTERRUPT,
            action: "enable",
            seq: 2,
            at: clockBase + 560,
            muteAt: clockBase + 520,
            workerId: "w-ooo",
          },
          worker,
        ),
      ).toBe(false);
      expect(preCutoffEventNode.stopped).toBe(true);
      expect(preCutoffPreviewNode.stopped).toBe(true);
      expect(duringMuteEventNode.stopped).toBe(true);
      expect(postCutoffEventNode.stopped).toBe(false);
      expect(readNotificationSoundsPreference()).toBe(true);

      // Accepted active mute stops an active preview started while the mute relay was in flight.
      clock = clockBase + 610;
      expect(await previewNotificationSound("turn_finished")).toBe(true);
      const inFlightPreviewNode = audio.bufferSources.at(-1)!;
      expect(
        handleNotificationSoundInterrupt(
          {
            type: SW_SOUND_INTERRUPT,
            action: "mute",
            seq: 3,
            at: clockBase + 600,
            workerId: "w-ooo",
          },
          worker,
        ),
      ).toBe(true);
      expect(readNotificationSoundsPreference()).toBe(false);
      expect(inFlightPreviewNode.stopped).toBe(true);

      // Failed-write mute@600 -> enable@620 produces no storage removal, so an unmatched removal stops audio,
      // and an older unmatched removal never breaks a subsequent persisted cycle; full clear is never covered.
      clock = clockBase + 620;
      expect(
        handleNotificationSoundInterrupt(
          {
            type: SW_SOUND_INTERRUPT,
            action: "enable",
            seq: 4,
            at: clockBase + 620,
            muteAt: clockBase + 600,
            workerId: "w-ooo",
          },
          worker,
        ),
      ).toBe(true);
      clock = clockBase + 630;
      expect(await playNotificationSound("turn_finished")).toBe(true);
      const afterFailedCycleNode = audio.bufferSources.at(-1)!;
      dispatchRemoteStorage(CODDY_UI_NOTIFY_SOUNDS_STORAGE_KEY, "on", null);
      expect(afterFailedCycleNode.stopped).toBe(true);

      // Subsequent persisted cycle@650->660 is unaffected by the older unmatched removal@630.
      clock = clockBase + 650;
      expect(
        handleNotificationSoundInterrupt(
          {
            type: SW_SOUND_INTERRUPT,
            action: "mute",
            seq: 5,
            at: clockBase + 650,
            persisted: true,
            workerId: "w-ooo",
          },
          worker,
        ),
      ).toBe(true);
      clock = clockBase + 660;
      expect(
        handleNotificationSoundInterrupt(
          {
            type: SW_SOUND_INTERRUPT,
            action: "enable",
            seq: 6,
            at: clockBase + 660,
            muteAt: clockBase + 650,
            persisted: true,
            workerId: "w-ooo",
          },
          worker,
        ),
      ).toBe(true);
      clock = clockBase + 670;
      expect(await playNotificationSound("turn_finished")).toBe(true);
      const afterPersistedCycleNode = audio.bufferSources.at(-1)!;
      // Full clear (key === null) is never covered even when a key removal is expected.
      dispatchRemoteStorage(null, null, null);
      expect(afterPersistedCycleNode.stopped).toBe(true);
      clock = clockBase + 680;
      expect(await playNotificationSound("turn_finished")).toBe(true);
      const survivedMatchedRemovalNode = audio.bufferSources.at(-1)!;
      dispatchRemoteStorage(CODDY_UI_NOTIFY_SOUNDS_STORAGE_KEY, "on", null);
      expect(survivedMatchedRemovalNode.stopped).toBe(false);

      // A real subsequent off (storage actually removed) still halts active audio immediately.
      localStorage.removeItem(CODDY_UI_NOTIFY_SOUNDS_STORAGE_KEY);
      dispatchRemoteStorage(CODDY_UI_NOTIFY_SOUNDS_STORAGE_KEY, "on", null);
      expect(audio.bufferSources[2]!.stopped).toBe(true);
      expect(audio.bufferSources[3]!.stopped).toBe(true);
      expect(survivedMatchedRemovalNode.stopped).toBe(true);

      // This page won't receive a storage event for its own persisted off.
      clock = clockBase + 700;
      setNotificationSounds(true);
      clock = clockBase + 710;
      setNotificationSounds(false);
      clock = clockBase + 720;
      localStorage.setItem(CODDY_UI_NOTIFY_SOUNDS_STORAGE_KEY, "on");
      handleNotificationSoundInterrupt(
        {
          type: SW_SOUND_INTERRUPT,
          action: "enable",
          at: clock,
          muteAt: clockBase + 710,
          persisted: true,
          seq: 20,
          workerId: "w-ooo",
        },
        worker,
      );
      clock = clockBase + 730;
      expect(await previewNotificationSound("turn_finished")).toBe(true);
      const nextPreview = audio.bufferSources.at(-1)!;
      dispatchRemoteStorage(CODDY_UI_NOTIFY_SOUNDS_STORAGE_KEY, "on", null);
      expect(nextPreview.stopped).toBe(true);

      // Local persisted off keeps a genuinely owed earlier remote removal, and a no-op off creates no credit.
      clock = clockBase + 740;
      handleNotificationSoundInterrupt(
        {
          type: SW_SOUND_INTERRUPT,
          action: "mute",
          at: clock,
          persisted: true,
          seq: 21,
          workerId: "w-ooo",
        },
        worker,
      );
      clock = clockBase + 750;
      handleNotificationSoundInterrupt(
        {
          type: SW_SOUND_INTERRUPT,
          action: "enable",
          at: clock,
          muteAt: clockBase + 740,
          persisted: true,
          seq: 22,
          workerId: "w-ooo",
        },
        worker,
      );
      clock = clockBase + 760;
      setNotificationSounds(false);
      worker.postMessage.mockClear();
      clock = clockBase + 765;
      setNotificationSounds(false);
      expect(worker.postMessage).not.toHaveBeenCalled();
      clock = clockBase + 770;
      localStorage.setItem(CODDY_UI_NOTIFY_SOUNDS_STORAGE_KEY, "on");
      handleNotificationSoundInterrupt(
        {
          type: SW_SOUND_INTERRUPT,
          action: "enable",
          at: clock,
          muteAt: clockBase + 760,
          persisted: true,
          seq: 23,
          workerId: "w-ooo",
        },
        worker,
      );
      clock = clockBase + 780;
      expect(await previewNotificationSound("turn_finished")).toBe(true);
      const owedPreview = audio.bufferSources.at(-1)!;
      dispatchRemoteStorage(CODDY_UI_NOTIFY_SOUNDS_STORAGE_KEY, "on", null);
      expect(owedPreview.stopped).toBe(false);
      dispatchRemoteStorage(CODDY_UI_NOTIFY_SOUNDS_STORAGE_KEY, "on", null);
      expect(owedPreview.stopped).toBe(true);

      // Same transitions, but the peer signals are delivered AFTER this page wrote off.
      clock = clockBase + 860;
      setNotificationSounds(false);
      const peer = {
        type: SW_SOUND_INTERRUPT,
        persisted: true,
        workerId: "w-ooo",
      };
      handleNotificationSoundInterrupt(
        { ...peer, action: "mute", at: clockBase + 840, seq: 24 },
        worker,
      );
      handleNotificationSoundInterrupt(
        {
          ...peer,
          action: "enable",
          at: clockBase + 850,
          muteAt: clockBase + 840,
          seq: 25,
        },
        worker,
      );
      clock = clockBase + 870;
      localStorage.setItem(CODDY_UI_NOTIFY_SOUNDS_STORAGE_KEY, "on");
      handleNotificationSoundInterrupt(
        {
          ...peer,
          action: "enable",
          at: clock,
          muteAt: clockBase + 860,
          seq: 26,
        },
        worker,
      );
      clock = clockBase + 880;
      expect(await previewNotificationSound("turn_finished")).toBe(true);
      const afterLatePeer = audio.bufferSources.at(-1)!;
      dispatchRemoteStorage(CODDY_UI_NOTIFY_SOUNDS_STORAGE_KEY, "on", null);
      expect(afterLatePeer.stopped).toBe(false);
      dispatchRemoteStorage(CODDY_UI_NOTIFY_SOUNDS_STORAGE_KEY, "on", null);
      expect(afterLatePeer.stopped).toBe(true);

      holdDecodes = true;
      const decodesBeforePending = pendingDecodes.length;
      const pendingPreview = previewNotificationSound("turn_finished");
      await vi.waitFor(() =>
        expect(pendingDecodes).toHaveLength(decodesBeforePending + 1),
      );
      dispatchRemoteStorage(CODDY_UI_NOTIFY_SOUNDS_STORAGE_KEY, "on", null);
      pendingDecodes[decodesBeforePending]!.resolve(makeBuffer());
      expect(await pendingPreview).toBe(false);
    } finally {
      setNotificationActionClockForTests(null);
      adoptServiceWorker(null);
    }
    uninstall();
  });

  test("a host-wide cookie does not opt another browser origin into sound", () => {
    document.cookie = "coddy_ui_notify_sounds=on; Path=/";
    try {
      expect(readNotificationSoundsPreference()).toBe(false);
      expect(notificationSoundsActive()).toBe(false);
    } finally {
      document.cookie = "coddy_ui_notify_sounds=; Path=/; Max-Age=0";
    }
  });

  test("fails closed without throwing when localStorage is unavailable or throws", async () => {
    const audio = installFakeAudio();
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
      expect(readNotificationSoundsPreference()).toBe(false);
      expect(notificationSoundsActive()).toBe(false);
      expect(() => setNotificationSounds(true)).not.toThrow();
      expect(readNotificationSoundsPreference()).toBe(false);
      expect(audio.createdContexts).toHaveLength(0);
      expect(await playNotificationSound("turn_finished")).toBe(false);
      expect(() => setNotificationSounds(false)).not.toThrow();
    } finally {
      if (originalDescriptor) {
        Object.defineProperty(window, "localStorage", originalDescriptor);
      }
    }

    // Throwing setItem/removeItem also fails closed while still allowing mute to stop active audio.
    setNotificationSounds(true);
    expect(await playNotificationSound("turn_finished")).toBe(true);
    expect(audio.oscillators.length).toBeGreaterThan(0);
    const setItemSpy = vi
      .spyOn(Storage.prototype, "setItem")
      .mockImplementation(() => {
        throw new DOMException("Quota exceeded", "QuotaExceededError");
      });
    const removeItemSpy = vi
      .spyOn(Storage.prototype, "removeItem")
      .mockImplementation(() => {
        throw new DOMException("Restricted", "SecurityError");
      });
    try {
      expect(() => setNotificationSounds(false)).not.toThrow();
      expect(readNotificationSoundsPreference()).toBe(false);
      expect(await playNotificationSound("turn_finished")).toBe(false);
      expect(() => setNotificationSounds(true)).not.toThrow();
      expect(notificationSoundsActive()).toBe(false);
    } finally {
      setItemSpy.mockRestore();
      removeItemSpy.mockRestore();
    }
  });

  test("retains mute override across storage read/remove/write failures until a valid explicit enable succeeds", async () => {
    const audio = installFakeAudio({ initialState: "suspended" });
    const snapshots: boolean[] = [];
    const unsubState = subscribeNotificationSoundsState(() => {
      snapshots.push(readNotificationSoundsPreference());
    });
    const uninstallActivation = installNotificationAudioActivation();

    // 1. Browser persisted "on"; both removeItem and setItem throw while getItem still reads "on".
    setNotificationSounds(true);
    expect(readNotificationSoundsPreference()).toBe(true);
    expect(await playNotificationSound("turn_finished")).toBe(true);
    const activeEventOsc = audio.oscillators[0]!;
    expect(await previewNotificationSound("question")).toBe(true);
    const activePreviewOsc = audio.oscillators.at(-1)!;
    expect(activeEventOsc.stopCalls).toBe(1);
    expect(activePreviewOsc.stopCalls).toBe(1);

    const setItemSpy = vi
      .spyOn(Storage.prototype, "setItem")
      .mockImplementation(() => {
        throw new DOMException("Quota exceeded", "QuotaExceededError");
      });
    const removeItemSpy = vi
      .spyOn(Storage.prototype, "removeItem")
      .mockImplementation(() => {
        throw new DOMException("Restricted", "SecurityError");
      });
    try {
      expect(localStorage.getItem(CODDY_UI_NOTIFY_SOUNDS_STORAGE_KEY)).toBe(
        "on",
      );
      snapshots.length = 0;
      setNotificationSounds(false);

      // Effective mute override takes priority in snapshots, guards, events, previews and gestures.
      expect(activeEventOsc.stopCalls).toBe(2);
      expect(activePreviewOsc.stopCalls).toBe(2);
      expect(snapshots).toEqual([false]);
      expect(readNotificationSoundsPreference()).toBe(false);
      expect(notificationSoundsActive()).toBe(false);
      expect(await playNotificationSound("turn_finished")).toBe(false);
      expect(await previewNotificationSound("question")).toBe(false);

      const resumeBeforeMutedPrime =
        audio.createdContexts[0]!.resume.mock.calls.length;
      audio.createdContexts[0]!.state = "suspended";
      primeNotificationAudio();
      expect(audio.createdContexts[0]!.resume.mock.calls.length).toBe(
        resumeBeforeMutedPrime,
      );

      // Rejected enable while writes still throw keeps the mute override closed.
      setNotificationSounds(true);
      expect(readNotificationSoundsPreference()).toBe(false);
      expect(notificationSoundsActive()).toBe(false);
      expect(await playNotificationSound("turn_finished")).toBe(false);
      expect(await previewNotificationSound("question")).toBe(false);
      expect(audio.createdContexts[0]!.resume.mock.calls.length).toBe(
        resumeBeforeMutedPrime,
      );
    } finally {
      setItemSpy.mockRestore();
      removeItemSpy.mockRestore();
    }

    // Even after writes are restored, a stale storage read ("on") does NOT clear muteOverride.
    expect(localStorage.getItem(CODDY_UI_NOTIFY_SOUNDS_STORAGE_KEY)).toBe("on");
    expect(readNotificationSoundsPreference()).toBe(false);
    expect(await playNotificationSound("turn_finished")).toBe(false);

    // Explicit enable succeeds after writes are restored and allows the actual next event & preview.
    snapshots.length = 0;
    setNotificationSounds(true);
    expect(snapshots).toEqual([true]);
    expect(readNotificationSoundsPreference()).toBe(true);
    expect(notificationSoundsActive()).toBe(true);
    expect(await playNotificationSound("turn_finished")).toBe(true);
    expect(await previewNotificationSound("question")).toBe(true);

    // 2. A transient getItem failure also latches fail-closed until explicit enable.
    const getItemSpy = vi
      .spyOn(Storage.prototype, "getItem")
      .mockImplementation(() => {
        throw new DOMException("Read denied", "SecurityError");
      });
    try {
      expect(readNotificationSoundsPreference()).toBe(false);
      expect(notificationSoundsActive()).toBe(false);
      expect(await playNotificationSound("turn_finished")).toBe(false);
    } finally {
      getItemSpy.mockRestore();
    }
    expect(localStorage.getItem(CODDY_UI_NOTIFY_SOUNDS_STORAGE_KEY)).toBe("on");
    expect(readNotificationSoundsPreference()).toBe(false);
    setNotificationSounds(true);
    expect(readNotificationSoundsPreference()).toBe(true);

    // 3. When only removeItem throws but setItem works, off persists an unambiguous "off" value.
    const removeOnlySpy = vi
      .spyOn(Storage.prototype, "removeItem")
      .mockImplementation(() => {
        throw new DOMException("Remove denied", "SecurityError");
      });
    try {
      setNotificationSounds(false);
      expect(localStorage.getItem(CODDY_UI_NOTIFY_SOUNDS_STORAGE_KEY)).toBe(
        "off",
      );
      expect(readNotificationSoundsPreference()).toBe(false);
      expect(await playNotificationSound("turn_finished")).toBe(false);
      // Even without in-memory override, "off" keeps a fresh session/reload disabled.
      expect(localStorage.getItem(CODDY_UI_NOTIFY_SOUNDS_STORAGE_KEY)).not.toBe(
        "on",
      );
      // Explicit re-enable works normally afterwards.
      setNotificationSounds(true);
      expect(localStorage.getItem(CODDY_UI_NOTIFY_SOUNDS_STORAGE_KEY)).toBe(
        "on",
      );
      expect(readNotificationSoundsPreference()).toBe(true);
      expect(await playNotificationSound("turn_finished")).toBe(true);
    } finally {
      removeOnlySpy.mockRestore();
    }

    // 4. Test reset clears latched mute override cleanly.
    const setSpy2 = vi
      .spyOn(Storage.prototype, "setItem")
      .mockImplementation(() => {
        throw new DOMException("Quota exceeded", "QuotaExceededError");
      });
    const removeSpy2 = vi
      .spyOn(Storage.prototype, "removeItem")
      .mockImplementation(() => {
        throw new DOMException("Restricted", "SecurityError");
      });
    try {
      setNotificationSounds(false);
      expect(readNotificationSoundsPreference()).toBe(false);
    } finally {
      setSpy2.mockRestore();
      removeSpy2.mockRestore();
    }
    unsubState();
    uninstallActivation();
    resetNotificationSoundsForTests();
    localStorage.setItem(CODDY_UI_NOTIFY_SOUNDS_STORAGE_KEY, "on");
    expect(readNotificationSoundsPreference()).toBe(true);
  });

  test("bounded worker sound interrupt handler rejects invalid payloads, stale mutes, disabled-origin enables and never rebroadcasts", async () => {
    const audio = installFakeAudio();
    const postMessage = vi.fn();
    let clock = 10000;
    setNotificationActionClockForTests(() => clock);
    const expectAck = (seq: number, workerId: string) =>
      expect(postMessage).toHaveBeenLastCalledWith({
        type: SW_SOUND_INTERRUPT,
        action: "ack",
        replyToSeq: seq,
        workerId,
      });
    const originalSw = navigator.serviceWorker;
    Object.defineProperty(navigator, "serviceWorker", {
      configurable: true,
      value: { controller: { postMessage } },
    });
    try {
      // Invalid messages are rejected with no side effects.
      expect(handleNotificationSoundInterrupt(null)).toBe(false);
      expect(handleNotificationSoundInterrupt({ type: "other" })).toBe(false);
      expect(
        handleNotificationSoundInterrupt({
          type: SW_SOUND_INTERRUPT,
          action: "play",
        }),
      ).toBe(false);
      expect(
        handleNotificationSoundInterrupt({
          type: SW_SOUND_INTERRUPT,
          action: "mute",
          seq: -1,
        }),
      ).toBe(false);
      expect(
        handleNotificationSoundInterrupt({
          type: SW_SOUND_INTERRUPT,
          action: "mute",
          at: Number.NaN,
        }),
      ).toBe(false);

      // A peer "enable" cannot opt in a disabled origin or construct AudioContext.
      expect(readNotificationSoundsPreference()).toBe(false);
      expect(
        handleNotificationSoundInterrupt({
          type: SW_SOUND_INTERRUPT,
          action: "enable",
          seq: 1,
          workerId: "w1",
        }),
      ).toBe(false);
      expect(readNotificationSoundsPreference()).toBe(false);
      expect(audio.createdContexts).toHaveLength(0);

      // Enable origin, then receive peer mute -> newer enable -> stale mute (older seq & older at).
      setNotificationSounds(true);
      const now = clock;
      postMessage.mockClear();
      expect(
        handleNotificationSoundInterrupt({
          type: SW_SOUND_INTERRUPT,
          action: "mute",
          seq: 2,
          at: now,
          workerId: "w1",
        }),
      ).toBe(true);
      expect(readNotificationSoundsPreference()).toBe(false);
      expect(
        handleNotificationSoundInterrupt({
          type: SW_SOUND_INTERRUPT,
          action: "enable",
          seq: 3,
          at: now,
          workerId: "w1",
        }),
      ).toBe(true);
      expect(readNotificationSoundsPreference()).toBe(true);

      // Replayed/stale mute with older seq cannot override newer enable.
      expect(
        handleNotificationSoundInterrupt({
          type: SW_SOUND_INTERRUPT,
          action: "mute",
          seq: 2,
          at: now,
          workerId: "w1",
        }),
      ).toBe(false);
      expect(readNotificationSoundsPreference()).toBe(true);

      // Older mute timestamp cannot override a newer local explicit enable even from a new worker.
      clock += 10;
      setNotificationSounds(true);
      expect(
        handleNotificationSoundInterrupt({
          type: SW_SOUND_INTERRUPT,
          action: "mute",
          seq: 1,
          at: clock - 1000,
          workerId: "w2",
        }),
      ).toBe(false);
      expect(readNotificationSoundsPreference()).toBe(true);

      expect(postMessage).toHaveBeenCalledExactlyOnceWith({
        type: SW_SOUND_INTERRUPT,
        action: "enable",
        at: expect.any(Number),
      });
      postMessage.mockClear();
      // Handling peer signals never rebroadcasts back to the worker.
      expect(
        handleNotificationSoundInterrupt({
          type: SW_SOUND_INTERRUPT,
          action: "attention",
        }),
      ).toBe(true);
      expect(postMessage).not.toHaveBeenCalled();

      // Only valid queries receive a neutral acknowledgement when there is no shared mute.
      expect(
        handleNotificationSoundInterrupt({
          type: SW_SOUND_INTERRUPT,
          action: "query",
          seq: -1,
          workerId: "w3",
        }),
      ).toBe(false);
      expect(
        handleNotificationSoundInterrupt({
          type: SW_SOUND_INTERRUPT,
          action: "query",
          seq: 0,
          workerId: "w3",
        }),
      ).toBe(true);
      expect(postMessage).toHaveBeenCalledTimes(1);
      expectAck(0, "w3");
      postMessage.mockClear();

      // A local read denial acknowledges the inquiry without reporting a shared mute.
      const getItemSpy = vi
        .spyOn(Storage.prototype, "getItem")
        .mockImplementation(() => {
          throw new DOMException("Denied", "SecurityError");
        });
      try {
        expect(readNotificationSoundsPreference()).toBe(false);
        expect(
          handleNotificationSoundInterrupt({
            type: SW_SOUND_INTERRUPT,
            action: "query",
            seq: 0,
            workerId: "w3",
          }),
        ).toBe(true);
        expect(postMessage).toHaveBeenCalledTimes(1);
        expectAck(0, "w3");
        expect(syncNotificationSoundsWithWorker()).toBe(true);
        expect(postMessage).toHaveBeenLastCalledWith({
          type: SW_SOUND_INTERRUPT,
          action: "sync",
        });
      } finally {
        getItemSpy.mockRestore();
      }

      // Valid newer worker enable retires superseded shared mute evidence even when
      // this page cannot read localStorage or has a newer local read-failure timestamp,
      // while older enables keep the active shared mute intact and blocked readers stay muted.
      postMessage.mockClear();
      const later = clock + 20;
      expect(
        handleNotificationSoundInterrupt({
          type: SW_SOUND_INTERRUPT,
          action: "mute",
          seq: 1,
          at: later,
          workerId: "before-restart",
        }),
      ).toBe(true);
      const denied = vi
        .spyOn(Storage.prototype, "getItem")
        .mockImplementation(() => {
          throw new DOMException("blocked", "SecurityError");
        });
      try {
        expect(
          handleNotificationSoundInterrupt({
            type: SW_SOUND_INTERRUPT,
            action: "enable",
            seq: 1,
            at: later - 1,
            workerId: "older-worker",
          }),
        ).toBe(false);
        expect(
          handleNotificationSoundInterrupt({
            type: SW_SOUND_INTERRUPT,
            action: "query",
            seq: 0,
            workerId: "still-muted",
          }),
        ).toBe(true);
        expect(postMessage).toHaveBeenCalledTimes(1);

        postMessage.mockClear();
        expect(
          handleNotificationSoundInterrupt({
            type: SW_SOUND_INTERRUPT,
            action: "enable",
            seq: 2,
            at: later + 1,
            workerId: "before-restart",
          }),
        ).toBe(false);
        expect(readNotificationSoundsPreference()).toBe(false);
        expect(
          handleNotificationSoundInterrupt({
            type: SW_SOUND_INTERRUPT,
            action: "query",
            seq: 0,
            workerId: "after-restart",
          }),
        ).toBe(true);
        expect(postMessage).toHaveBeenCalledTimes(1);
        expectAck(0, "after-restart");
        expect(syncNotificationSoundsWithWorker()).toBe(true);
        expect(postMessage).toHaveBeenLastCalledWith({
          type: SW_SOUND_INTERRUPT,
          action: "sync",
        });

        // Replayed older mute from another worker cannot resurrect the retired mute.
        postMessage.mockClear();
        expect(
          handleNotificationSoundInterrupt({
            type: SW_SOUND_INTERRUPT,
            action: "mute",
            seq: 1,
            at: later,
            workerId: "replayed-worker",
          }),
        ).toBe(false);
        expect(
          handleNotificationSoundInterrupt({
            type: SW_SOUND_INTERRUPT,
            action: "query",
            seq: 1,
            workerId: "after-restart",
          }),
        ).toBe(true);
        expect(postMessage).toHaveBeenCalledTimes(1);
        expectAck(1, "after-restart");
      } finally {
        denied.mockRestore();
      }
      // Restoring read access alone does not grant consent after a local read failure.
      expect(readNotificationSoundsPreference()).toBe(false);

      clock = later + 2;

      // Shared mute retirement compares against the shared mute timestamp, not a
      // newer local read-failure timestamp.
      setNotificationSounds(true);
      postMessage.mockClear();
      const clockBase = clock + 100;
      clock = clockBase + 10;
      const deniedLater = vi
        .spyOn(Storage.prototype, "getItem")
        .mockImplementation(() => {
          throw new DOMException("blocked", "SecurityError");
        });
      try {
        expect(
          handleNotificationSoundInterrupt({
            type: SW_SOUND_INTERRUPT,
            action: "mute",
            seq: 1,
            at: clockBase,
            workerId: "clock-worker",
          }),
        ).toBe(true);
        setNotificationSounds(true);
        deniedLater.mockRestore();
        expect(
          handleNotificationSoundInterrupt({
            type: SW_SOUND_INTERRUPT,
            action: "enable",
            seq: 2,
            at: clockBase + 5,
            workerId: "clock-worker",
          }),
        ).toBe(false);
        expect(readNotificationSoundsPreference()).toBe(false);
        expect(
          handleNotificationSoundInterrupt({
            type: SW_SOUND_INTERRUPT,
            action: "query",
            seq: 0,
            workerId: "clock-after",
          }),
        ).toBe(true);
        expect(postMessage).toHaveBeenCalledTimes(1);
        expectAck(0, "clock-after");
      } finally {
        deniedLater.mockRestore();
        clock = clockBase + 11;
      }

      // Active failed-write mute replies to worker query and survives a failed enable,
      // then clears once explicit enable succeeds.
      postMessage.mockClear();
      setNotificationSounds(true);
      const setItemSpy = vi
        .spyOn(Storage.prototype, "setItem")
        .mockImplementation(() => {
          throw new DOMException("Quota exceeded", "QuotaExceededError");
        });
      const removeItemSpy = vi
        .spyOn(Storage.prototype, "removeItem")
        .mockImplementation(() => {
          throw new DOMException("Restricted", "SecurityError");
        });
      try {
        clock = clockBase + 12;
        setNotificationSounds(false);
        postMessage.mockClear();
        clock = clockBase + 13;
        setNotificationSounds(true);
        expect(readNotificationSoundsPreference()).toBe(false);
        expect(postMessage).not.toHaveBeenCalled();
        expect(
          handleNotificationSoundInterrupt({
            type: SW_SOUND_INTERRUPT,
            action: "query",
            seq: 0,
            workerId: "w4",
          }),
        ).toBe(true);
        expect(postMessage).toHaveBeenCalledTimes(1);
        expect(postMessage).toHaveBeenCalledWith({
          type: SW_SOUND_INTERRUPT,
          action: "mute",
          at: expect.any(Number),
          replyToSeq: 0,
          workerId: "w4",
        });
      } finally {
        setItemSpy.mockRestore();
        removeItemSpy.mockRestore();
      }

      postMessage.mockClear();
      clock = clockBase + 14;
      setNotificationSounds(true);
      expect(readNotificationSoundsPreference()).toBe(true);
      expect(postMessage).toHaveBeenCalledWith({
        type: SW_SOUND_INTERRUPT,
        action: "enable",
        at: clock,
        muteAt: clockBase + 12,
      });
      // Redundant enable without a distinct mute omits muteAt and preserves live audio.
      expect(await playNotificationSound("turn_finished")).toBe(true);
      const liveOsc = audio.oscillators.at(-1)!;
      const stopCallsBeforeRedundant = liveOsc.stopCalls;
      postMessage.mockClear();
      clock = clockBase + 15;
      setNotificationSounds(true);
      expect(postMessage).toHaveBeenCalledWith({
        type: SW_SOUND_INTERRUPT,
        action: "enable",
        at: clock,
      });
      expect(liveOsc.stopCalls).toBe(stopCallsBeforeRedundant);
      postMessage.mockClear();
      expect(
        handleNotificationSoundInterrupt({
          type: SW_SOUND_INTERRUPT,
          action: "query",
          seq: 1,
          workerId: "w4",
        }),
      ).toBe(true);
      expect(postMessage).toHaveBeenCalledTimes(1);
      expectAck(1, "w4");
    } finally {
      setNotificationActionClockForTests(null);
      Object.defineProperty(navigator, "serviceWorker", {
        configurable: true,
        value: originalSw,
      });
    }
  });

  test("a stalled unlock does not block a later activation attempt", async () => {
    vi.useFakeTimers();
    const opts = {
      initialState: "suspended" as const,
      resumeMode: "hang" as "hang" | "resolve",
    };
    const audio = installFakeAudio(opts);
    setNotificationSounds(true);
    await vi.advanceTimersByTimeAsync(500);
    opts.resumeMode = "resolve";
    setNotificationSounds(true);
    expect(audio.createdContexts[0]!.state).toBe("running");
  });

  test("handles unavailable or throwing BroadcastChannel and rejected or hanging gesture resume before later success", async () => {
    installFakeBroadcastChannel({ throwOnConstruct: true });
    installFakeIndexedDb();
    const listeners = new Map<string, EventListener>();
    const removed = new Set<string>();
    const addSpy = vi
      .spyOn(window, "addEventListener")
      .mockImplementation((type, listener) => {
        if (typeof listener === "function") {
          listeners.set(String(type), listener);
        }
      });
    const removeSpy = vi
      .spyOn(window, "removeEventListener")
      .mockImplementation((type) => {
        removed.add(String(type));
      });
    const opts = {
      initialState: "suspended" as const,
      resumeMode: "reject" as "reject" | "hang" | "resolve",
    };
    const audio = installFakeAudio(opts);

    const uninstall = installNotificationAudioActivation();
    addSpy.mockRestore();
    removeSpy.mockRestore();

    // While sounds are disabled, trusted gestures never construct an AudioContext.
    listeners.get("pointerdown")!({
      type: "pointerdown",
      pointerType: "mouse",
      button: 0,
      isTrusted: true,
    } as unknown as Event);
    expect(audio.createdContexts).toHaveLength(0);

    expect(() => setNotificationSounds(true)).not.toThrow();
    await Promise.resolve();
    const ctx = audio.createdContexts[0]!;
    expect(ctx.state).toBe("suspended");
    expect(removed.size).toBe(0);

    // Inappropriate activation events are ignored without hammering resume.
    const callsBeforeIgnored = ctx.resume.mock.calls.length;
    listeners.get("pointerdown")!({
      type: "pointerdown",
      pointerType: "touch",
      button: 0,
      isTrusted: true,
    } as unknown as Event);
    listeners.get("pointerdown")!({
      type: "pointerdown",
      pointerType: "mouse",
      button: 2,
      isTrusted: true,
    } as unknown as Event);
    listeners.get("keydown")!({
      type: "keydown",
      key: "Escape",
      repeat: false,
      isTrusted: true,
    } as unknown as Event);
    listeners.get("keydown")!({
      type: "keydown",
      key: "Shift",
      repeat: false,
      isTrusted: true,
    } as unknown as Event);
    listeners.get("keydown")!({
      type: "keydown",
      key: "Enter",
      repeat: true,
      isTrusted: true,
    } as unknown as Event);
    expect(ctx.resume.mock.calls.length).toBe(callsBeforeIgnored);

    // A rejected trusted gesture keeps listeners attached; a hanging pointerdown
    // does not block an immediate activating click right behind it.
    opts.resumeMode = "hang";
    listeners.get("pointerdown")!({
      type: "pointerdown",
      pointerType: "mouse",
      button: 0,
      isTrusted: true,
    } as unknown as Event);
    expect(ctx.state).toBe("suspended");
    expect(ctx.resume.mock.calls.length).toBe(callsBeforeIgnored + 1);
    expect(removed.size).toBe(0);

    opts.resumeMode = "resolve";
    const detachSpy = vi
      .spyOn(window, "removeEventListener")
      .mockImplementation((type) => {
        removed.add(String(type));
      });
    listeners.get("click")!({
      type: "click",
      isTrusted: true,
    } as unknown as Event);
    detachSpy.mockRestore();
    expect(ctx.state).toBe("running");
    expect(ctx.resume.mock.calls.length).toBe(callsBeforeIgnored + 2);
    expect(removed.has("pointerdown")).toBe(true);
    expect(removed.has("keydown")).toBe(true);
    expect(removed.has("click")).toBe(true);

    expect(() => setNotificationSounds(false)).not.toThrow();
    uninstall();
  });

  test("workerless direct play keeps focus page-local, ignores peer attention signals, and still honors own focus and shared off", async () => {
    const bc = installFakeBroadcastChannel();
    installFakeIndexedDb();
    const pendingDecodes: Array<ReturnType<typeof deferred<AudioBuffer>>> = [];
    let holdDecodes = false;
    const makeBuffer = () =>
      ({
        duration: 3,
        length: 8000,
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
    const uninstall = installNotificationAudioActivation();

    const recordedWrites: Array<[string, string]> = [];
    const bcReceived: unknown[] = [];
    const peerBc = new BroadcastChannel(CODDY_UI_NOTIFY_SOUNDS_ATTENTION_KEY);
    peerBc.addEventListener("message", (event) => {
      bcReceived.push((event as MessageEvent).data);
    });
    const origSetItem = Storage.prototype.setItem;
    const setItemSpy = vi
      .spyOn(Storage.prototype, "setItem")
      .mockImplementation(function (this: Storage, key: string, value: string) {
        if (this === window.localStorage) {
          recordedWrites.push([key, value]);
        }
        return origSetItem.call(this, key, value);
      });

    try {
      // Steady-state workerless focus emits neither storage nor BroadcastChannel signals.
      setPageAttention(true);
      window.dispatchEvent(new Event("focus"));
      expect(recordedWrites).toHaveLength(0);
      expect(bcReceived).toHaveLength(0);
      setPageAttention(false);
      window.dispatchEvent(new Event("blur"));

      setNotificationSounds(true);
      await replaceCustomSound(
        "turn_finished",
        makeAudioFile("done.wav", new Uint8Array([1, 2, 3])),
      );
      await replaceCustomSound(
        "question",
        makeAudioFile("preview.wav", new Uint8Array([4, 5, 6])),
      );
      recordedWrites.length = 0;

      // Active direct-play event ignores cross-tab attention on BOTH storage and BroadcastChannel,
      // and stops on this tab's own focus without emitting peer focus signals or stopping previews.
      expect(await playNotificationSound("turn_finished")).toBe(true);
      expect(await previewNotificationSound("question")).toBe(true);
      expect(audio.bufferSources).toHaveLength(2);
      const peerAt = nextNotificationActionTime();
      dispatchRemoteStorage(
        CODDY_UI_NOTIFY_SOUNDS_ATTENTION_KEY,
        null,
        `at:${peerAt}:1`,
      );
      bc.postFromAnotherTab(CODDY_UI_NOTIFY_SOUNDS_ATTENTION_KEY, {
        type: SW_SOUND_INTERRUPT,
        action: "attention",
        at: nextNotificationActionTime(),
      });
      expect(audio.bufferSources[0]!.stopped).toBe(false);
      expect(audio.bufferSources[1]!.stopped).toBe(false);

      bcReceived.length = 0;
      setPageAttention(true);
      window.dispatchEvent(new Event("focus"));
      expect(audio.bufferSources[0]!.stopped).toBe(true);
      expect(audio.bufferSources[1]!.stopped).toBe(false);
      expect(recordedWrites).toHaveLength(0);
      expect(bcReceived).toHaveLength(0);

      // Local focus -> blur while decode is pending cancels stale playback permanently;
      // transient peer attention on storage or BroadcastChannel does not cancel direct pending decode.
      setPageAttention(false);
      window.dispatchEvent(new Event("blur"));
      holdDecodes = true;
      const localPending = playNotificationSound("turn_finished");
      await vi.waitFor(() => expect(pendingDecodes).toHaveLength(1));
      setPageAttention(true);
      document.dispatchEvent(new Event("visibilitychange"));
      setPageAttention(false);
      document.dispatchEvent(new Event("visibilitychange"));
      pendingDecodes[0]!.resolve(makeBuffer());
      expect(await localPending).toBe(false);
      expect(audio.bufferSources).toHaveLength(2);

      const peerIgnoredPending = playNotificationSound("turn_finished");
      await vi.waitFor(() => expect(pendingDecodes).toHaveLength(2));
      dispatchRemoteStorage(
        CODDY_UI_NOTIFY_SOUNDS_ATTENTION_KEY,
        null,
        `at:${nextNotificationActionTime()}:2`,
      );
      bc.postFromAnotherTab(CODDY_UI_NOTIFY_SOUNDS_ATTENTION_KEY, {
        type: SW_SOUND_INTERRUPT,
        action: "attention",
        at: nextNotificationActionTime(),
      });
      pendingDecodes[1]!.resolve(makeBuffer());
      expect(await peerIgnoredPending).toBe(true);
      expect(audio.bufferSources).toHaveLength(3);
      expect(audio.bufferSources[2]!.stopped).toBe(false);

      // Shared origin-wide mute still stops active workerless audio immediately.
      localStorage.removeItem(CODDY_UI_NOTIFY_SOUNDS_STORAGE_KEY);
      dispatchRemoteStorage(CODDY_UI_NOTIFY_SOUNDS_STORAGE_KEY, "on", null);
      expect(audio.bufferSources[2]!.stopped).toBe(true);
    } finally {
      peerBc.close();
      setItemSpy.mockRestore();
      uninstall();
    }
  });

  test("discovery sender emits early attention and bound worker receiver cancels earlier events across storage and BroadcastChannel without affecting previews", async () => {
    vi.stubGlobal("BroadcastChannel", undefined);
    installFakeIndexedDb();
    const pendingDecodes: Array<ReturnType<typeof deferred<AudioBuffer>>> = [];
    let holdDecodes = false;
    const makeBuffer = () =>
      ({
        duration: 0.5,
        length: 8000,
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

    const recordedWrites: Array<[string, string]> = [];
    const recordedRemovals: string[] = [];
    const origSetItem = Storage.prototype.setItem;
    const origRemoveItem = Storage.prototype.removeItem;
    const setItemSpy = vi
      .spyOn(Storage.prototype, "setItem")
      .mockImplementation(function (this: Storage, key: string, value: string) {
        if (this === window.localStorage) {
          recordedWrites.push([key, value]);
        }
        return origSetItem.call(this, key, value);
      });
    const removeItemSpy = vi
      .spyOn(Storage.prototype, "removeItem")
      .mockImplementation(function (this: Storage, key: string) {
        if (this === window.localStorage) {
          recordedRemovals.push(key);
        }
        return origRemoveItem.call(this, key);
      });

    const uninstall = installNotificationAudioActivation();
    try {
      // Discovery sender writes and immediately removes a timestamped attention key on focus,
      // and stops emitting once discovery finishes without a worker.
      beginNotificationSoundWorkerDiscovery();
      setPageAttention(true);
      window.dispatchEvent(new Event("focus"));
      expect(recordedWrites).toHaveLength(1);
      expect(recordedWrites[0]![0]).toBe(CODDY_UI_NOTIFY_SOUNDS_ATTENTION_KEY);
      expect(recordedRemovals).toEqual([CODDY_UI_NOTIFY_SOUNDS_ATTENTION_KEY]);
      expect(
        localStorage.getItem(CODDY_UI_NOTIFY_SOUNDS_ATTENTION_KEY),
      ).toBeNull();
      const capturedAttentionToken = recordedWrites[0]![1];
      expect(capturedAttentionToken.startsWith("at:")).toBe(true);

      setPageAttention(false);
      window.dispatchEvent(new Event("blur"));
      finishNotificationSoundWorkerDiscovery();
      recordedWrites.length = 0;
      setPageAttention(true);
      window.dispatchEvent(new Event("focus"));
      expect(recordedWrites).toHaveLength(0);
      setPageAttention(false);
      window.dispatchEvent(new Event("blur"));

      // Bound worker receiver honors timestamped storage attention even with BroadcastChannel undefined,
      // without disturbing a pending preview or a newer event (even on cleanup removal or older replay).
      const worker = { postMessage: vi.fn() };
      adoptServiceWorker({
        active: worker,
      } as unknown as ServiceWorkerRegistration);
      setNotificationSounds(true);
      await replaceCustomSound(
        "turn_finished",
        makeAudioFile("done.wav", new Uint8Array([1, 2, 3])),
      );
      await replaceCustomSound(
        "question",
        makeAudioFile("preview.wav", new Uint8Array([4, 5, 6])),
      );

      holdDecodes = true;
      const crossTabPending = playNotificationSound("turn_finished");
      await vi.waitFor(() => expect(pendingDecodes).toHaveLength(1));
      const previewPending = previewNotificationSound("question");
      await vi.waitFor(() => expect(pendingDecodes).toHaveLength(2));
      const freshAttentionToken = `at:${nextNotificationActionTime()}:99`;
      dispatchRemoteStorage(
        CODDY_UI_NOTIFY_SOUNDS_ATTENTION_KEY,
        null,
        freshAttentionToken,
      );

      const freshAfterAttention = playNotificationSound("turn_finished");
      await vi.waitFor(() => expect(pendingDecodes).toHaveLength(3));
      dispatchRemoteStorage(
        CODDY_UI_NOTIFY_SOUNDS_ATTENTION_KEY,
        freshAttentionToken,
        null,
      );
      dispatchRemoteStorage(
        CODDY_UI_NOTIFY_SOUNDS_ATTENTION_KEY,
        null,
        capturedAttentionToken,
      );

      pendingDecodes[0]!.resolve(makeBuffer());
      pendingDecodes[1]!.resolve(makeBuffer());
      pendingDecodes[2]!.resolve(makeBuffer());
      expect(await crossTabPending).toBe(false);
      expect(await previewPending).toBe(true);
      expect(await freshAfterAttention).toBe(true);
      expect(audio.bufferSources).toHaveLength(2);

      // Bound worker receiver also honors BroadcastChannel attention when available,
      // cancelling earlier active/pending events without stopping previews or newer events.
      const bc = installFakeBroadcastChannel();
      uninstall();
      const uninstallBc = installNotificationAudioActivation();
      try {
        const bcPending = playNotificationSound("turn_finished");
        await vi.waitFor(() => expect(pendingDecodes).toHaveLength(4));
        const bcPreview = previewNotificationSound("question");
        await vi.waitFor(() => expect(pendingDecodes).toHaveLength(5));
        bc.postFromAnotherTab(CODDY_UI_NOTIFY_SOUNDS_ATTENTION_KEY, {
          type: SW_SOUND_INTERRUPT,
          action: "attention",
          at: nextNotificationActionTime(),
        });
        const afterBc = playNotificationSound("turn_finished");
        await vi.waitFor(() => expect(pendingDecodes).toHaveLength(6));
        pendingDecodes[3]!.resolve(makeBuffer());
        pendingDecodes[4]!.resolve(makeBuffer());
        pendingDecodes[5]!.resolve(makeBuffer());
        expect(await bcPending).toBe(false);
        expect(await bcPreview).toBe(true);
        expect(await afterBc).toBe(true);
        expect(audio.bufferSources[1]!.stopped).toBe(true);
      } finally {
        uninstallBc();
      }
    } finally {
      adoptServiceWorker(null);
      setItemSpy.mockRestore();
      removeItemSpy.mockRestore();
      uninstall();
    }
  });

  test("skips audio silently when AudioContext is missing or inside Telegram Mini App", async () => {
    vi.stubGlobal("AudioContext", undefined);
    setNotificationSounds(true);
    expect(await playNotificationSound("permission")).toBe(false);

    const audio = installFakeAudio();
    vi.mocked(telegramLaunch).mockReturnValue({} as never);
    expect(notificationSoundsActive()).toBe(false);
    expect(await playNotificationSound("permission")).toBe(false);
    expect(audio.createdContexts).toHaveLength(0);
  });

  test("worker sync stays fail-closed across elapsed time and postMessage exceptions, resolves via adopted active worker, and ignores stale worker replies", async () => {
    vi.useFakeTimers();
    const audio = installFakeAudio();
    localStorage.setItem(CODDY_UI_NOTIFY_SOUNDS_STORAGE_KEY, "on");

    // Throwing postMessage on sync never authorizes stale localStorage "on".
    const throwingWorker = {
      postMessage: vi.fn(() => {
        throw new Error("worker unreachable");
      }),
    };
    adoptServiceWorker({
      active: throwingWorker,
    } as unknown as ServiceWorkerRegistration);
    expect(syncNotificationSoundsWithWorker()).toBe(false);
    expect(readNotificationSoundsPreference()).toBe(false);
    expect(await previewNotificationSound("question")).toBe(false);

    // Adopting a working active worker without navigator.serviceWorker.controller still syncs
    // and never times out into positive consent.
    const workerA = { postMessage: vi.fn() };
    const workerB = { postMessage: vi.fn() };
    adoptServiceWorker({
      active: workerA,
    } as unknown as ServiceWorkerRegistration);
    expect(syncNotificationSoundsWithWorker()).toBe(true);
    expect(workerA.postMessage).toHaveBeenCalledWith({
      type: SW_SOUND_INTERRUPT,
      action: "sync",
    });

    await vi.advanceTimersByTimeAsync(5000);
    expect(readNotificationSoundsPreference()).toBe(false);
    expect(notificationSoundsActive()).toBe(false);
    expect(await previewNotificationSound("question")).toBe(false);
    expect(audio.oscillators).toHaveLength(0);

    // Switching to workerB rejects stale settled from workerA, keeps pending sync closed
    // when query carries muteAt, and settles on workerB.
    adoptServiceWorker({
      active: workerB,
    } as unknown as ServiceWorkerRegistration);
    expect(syncNotificationSoundsWithWorker()).toBe(true);
    expect(
      handleNotificationSoundInterrupt(
        {
          type: SW_SOUND_INTERRUPT,
          action: "query",
          seq: 0,
          muteAt: 100,
          workerId: "wB",
        },
        workerB,
      ),
    ).toBe(true);
    expect(readNotificationSoundsPreference()).toBe(false);
    expect(
      handleNotificationSoundInterrupt(
        { type: SW_SOUND_INTERRUPT, action: "settled", seq: 0, workerId: "wA" },
        workerA,
      ),
    ).toBe(false);
    expect(readNotificationSoundsPreference()).toBe(false);
    expect(
      handleNotificationSoundInterrupt(
        {
          type: SW_SOUND_INTERRUPT,
          action: "settled",
          seq: 0,
          muteAt: Number.NaN,
          workerId: "wB",
        },
        workerB,
      ),
    ).toBe(false);
    expect(readNotificationSoundsPreference()).toBe(false);
    expect(
      handleNotificationSoundInterrupt(
        { type: SW_SOUND_INTERRUPT, action: "settled", seq: 0, workerId: "wB" },
        workerB,
      ),
    ).toBe(true);
    expect(readNotificationSoundsPreference()).toBe(true);
    expect(await previewNotificationSound("question")).toBe(true);
    expect(audio.oscillators.length).toBeGreaterThan(0);
  });
});
