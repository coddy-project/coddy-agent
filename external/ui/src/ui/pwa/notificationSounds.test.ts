import { afterEach, beforeEach, describe, expect, test, vi } from "vitest";
import { ATTENTION_KINDS, type AttentionKind } from "./notifications";
import {
  CODDY_UI_NOTIFY_SOUNDS_COOKIE,
  DEFAULT_SOUND_CUES,
  customSoundsSnapshot,
  installNotificationAudioActivation,
  loadCustomSounds,
  notificationSoundsActive,
  playNotificationSound,
  previewNotificationSound,
  readNotificationSoundsCookie,
  replaceCustomSound,
  resetCustomSound,
  resetNotificationSoundsForTests,
  setNotificationSounds,
} from "./notificationSounds";
import { MAX_SOUND_BYTES } from "./notificationSoundStore";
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
    // Cookie holds only the boolean opt-in, never audio bytes or filename.
    expect(document.cookie).toContain(`${CODDY_UI_NOTIFY_SOUNDS_COOKIE}=on`);
    expect(document.cookie).not.toContain("done.wav");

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

    // Simulate page reload by clearing in-memory state while preserving IndexedDB and cookie.
    resetNotificationSoundsForTests();
    document.cookie = `${CODDY_UI_NOTIFY_SOUNDS_COOKIE}=on; Path=/`;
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
    const backing = new Map<string, unknown>();
    installFakeIndexedDb(backing);
    const audio = installFakeAudio();
    setNotificationSounds(true);
    await replaceCustomSound(
      "turn_finished",
      makeAudioFile("done.wav", new Uint8Array([1, 2])),
    );
    expect(await playNotificationSound("turn_finished")).toBe(true);
    expect(audio.bufferSources).toHaveLength(1);
    backing.delete("turn_finished");
    expect(await playNotificationSound("turn_finished")).toBe(true);
    expect(audio.bufferSources).toHaveLength(1);
    expect(audio.oscillators.length).toBeGreaterThan(0);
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
    document.cookie = `${CODDY_UI_NOTIFY_SOUNDS_COOKIE}=on; Path=/`;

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
    expect(readNotificationSoundsCookie()).toBe(false);
  });

  test("muting in another tab stops active and in-flight events while Settings is unmounted", async () => {
    const bc = installFakeBroadcastChannel();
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
    const uninstall = installNotificationAudioActivation();
    setNotificationSounds(true);
    await replaceCustomSound(
      "turn_finished",
      makeAudioFile("clip.wav", new Uint8Array([1, 2, 3])),
    );

    // Active playback stops when another tab clears the cookie and broadcasts mute.
    expect(await playNotificationSound("turn_finished")).toBe(true);
    expect(audio.bufferSources).toHaveLength(1);
    expect(audio.bufferSources[0]!.stopped).toBe(false);
    document.cookie = `${CODDY_UI_NOTIFY_SOUNDS_COOKIE}=; Path=/; Max-Age=0`;
    bc.postFromAnotherTab(CODDY_UI_NOTIFY_SOUNDS_COOKIE, "off");
    expect(audio.bufferSources[0]!.stopped).toBe(true);

    // In-flight decode is also aborted by a cross-tab mute without Settings mounted.
    setNotificationSounds(true);
    pendingDecode = deferred<AudioBuffer>();
    const inflight = playNotificationSound("turn_finished");
    await vi.waitFor(() => expect(audio.decodedInputs).toHaveLength(3));
    document.cookie = `${CODDY_UI_NOTIFY_SOUNDS_COOKIE}=; Path=/; Max-Age=0`;
    bc.postFromAnotherTab(CODDY_UI_NOTIFY_SOUNDS_COOKIE, "off");
    pendingDecode.resolve({
      duration: 0.5,
      length: 3,
      sampleRate: 44100,
      numberOfChannels: 1,
    } as unknown as AudioBuffer);
    expect(await inflight).toBe(false);
    expect(audio.bufferSources).toHaveLength(1);
    uninstall();
  });

  test("handles unavailable or throwing BroadcastChannel and rejected gesture resume without unhandled errors", async () => {
    installFakeBroadcastChannel({ throwOnConstruct: true });
    installFakeIndexedDb();
    const audio = installFakeAudio({
      initialState: "suspended",
      resumeMode: "reject",
    });

    const uninstall = installNotificationAudioActivation();
    expect(() => setNotificationSounds(true)).not.toThrow();
    await Promise.resolve();
    const ctx = audio.createdContexts[0]!;
    const callsAfterReject = ctx.resume.mock.calls.length;
    // Gesture listener detached after rejected resume; further clicks do not hammer resume.
    window.dispatchEvent(new MouseEvent("pointerdown"));
    expect(ctx.resume.mock.calls.length).toBe(callsAfterReject);
    expect(() => setNotificationSounds(false)).not.toThrow();
    uninstall();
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
});
