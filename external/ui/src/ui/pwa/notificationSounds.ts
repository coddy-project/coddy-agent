/**
 * Notification sounds for the web UI: browser-local opt-in preference,
 * exhaustive five-kind synthetic Web Audio cues, IndexedDB-authoritative
 * per-kind custom audio clips, and shared preview/event playback.
 */
import { telegramLaunch } from "../telegram/launch";
import {
  ATTENTION_KINDS,
  pageHasAttention,
  type AttentionKind,
} from "./attentionState";
import {
  MAX_SOUND_BYTES,
  MAX_SOUND_DURATION_SEC,
  deleteSoundRecord,
  putSoundRecord,
  readAllSoundMeta,
  readSoundRecord,
  sanitizeSoundFilename,
  type CustomSoundMeta,
  type StoredSoundRecord,
} from "./notificationSoundStore";

export type { CustomSoundMeta } from "./notificationSoundStore";

export const CODDY_UI_NOTIFY_SOUNDS_COOKIE = "coddy_ui_notify_sounds";
const STORE_SYNC_CHANNEL = "coddy_ui_notify_sounds_store";
const MAX_AGE_SECONDS = 365 * 24 * 60 * 60;
const RESUME_TIMEOUT_MS = 150;
const ALLOWED_EXTENSION_RE = /\.(mp3|wav|ogg|m4a|flac)$/i;
const GESTURE_EVENTS = ["pointerdown", "keydown", "click"] as const;

export const ALLOWED_SOUND_ACCEPT =
  ".mp3,.wav,.ogg,.m4a,.flac,audio/mpeg,audio/wav,audio/ogg,audio/mp4,audio/x-m4a,audio/flac";

export type CueStep = {
  readonly type: OscillatorType;
  readonly frequency: number;
  readonly endFrequency?: number;
  readonly delay: number;
  readonly duration: number;
  readonly gain: number;
};

/**
 * Five short non-musical synthetic UI cues, one per AttentionKind.
 * Each kind has a distinct waveform, frequency contour and rhythm.
 */
export const DEFAULT_SOUND_CUES: Readonly<
  Record<AttentionKind, readonly CueStep[]>
> = {
  turn_finished: [
    { type: "sine", frequency: 520, delay: 0, duration: 0.08, gain: 0.12 },
    { type: "sine", frequency: 760, delay: 0.09, duration: 0.13, gain: 0.14 },
  ],
  turn_failed: [
    {
      type: "triangle",
      frequency: 310,
      endFrequency: 215,
      delay: 0,
      duration: 0.12,
      gain: 0.15,
    },
    {
      type: "triangle",
      frequency: 240,
      endFrequency: 165,
      delay: 0.14,
      duration: 0.16,
      gain: 0.15,
    },
  ],
  permission: [
    { type: "triangle", frequency: 880, delay: 0, duration: 0.065, gain: 0.14 },
    {
      type: "triangle",
      frequency: 880,
      delay: 0.095,
      duration: 0.075,
      gain: 0.14,
    },
  ],
  question: [
    {
      type: "sine",
      frequency: 440,
      endFrequency: 660,
      delay: 0,
      duration: 0.1,
      gain: 0.13,
    },
    {
      type: "sine",
      frequency: 580,
      endFrequency: 840,
      delay: 0.11,
      duration: 0.12,
      gain: 0.13,
    },
  ],
  subagent_permission: [
    { type: "square", frequency: 1040, delay: 0, duration: 0.045, gain: 0.08 },
    {
      type: "square",
      frequency: 780,
      delay: 0.065,
      duration: 0.045,
      gain: 0.08,
    },
    {
      type: "square",
      frequency: 1180,
      delay: 0.13,
      duration: 0.06,
      gain: 0.09,
    },
  ],
};

export type SoundRefusal =
  | "empty"
  | "unsupported-format"
  | "too-large"
  | "too-long"
  | "unreadable"
  | "storage";

export type SoundChangeResult =
  | { ok: true; name?: string; skipped?: boolean }
  | { ok: false; refusal: SoundRefusal };

export type CustomSoundsSnapshot = Readonly<
  Partial<Record<AttentionKind, CustomSoundMeta>>
>;

function openBroadcastChannel(name: string): BroadcastChannel | null {
  if (typeof BroadcastChannel !== "function") return null;
  try {
    return new BroadcastChannel(name);
  } catch {
    return null;
  }
}

function postBroadcast(name: string, payload: unknown): void {
  const channel = openBroadcastChannel(name);
  if (!channel) return;
  try {
    channel.postMessage(payload);
  } catch {
    /* ignore restricted broadcast environments */
  } finally {
    try {
      channel.close();
    } catch {
      /* ignore */
    }
  }
}

export function readNotificationSoundsCookie(): boolean {
  return (
    typeof document !== "undefined" &&
    document.cookie
      .split(";")
      .some((part) => part.trim() === `${CODDY_UI_NOTIFY_SOUNDS_COOKIE}=on`)
  );
}

/** Whether sound alerts are enabled in this browser and allowed on this surface. */
export function notificationSoundsActive(): boolean {
  return !telegramLaunch() && readNotificationSoundsCookie();
}

const stateListeners = new Set<() => void>();
let muteChannel: BroadcastChannel | null = null;
let muteChannelHandler: ((event: MessageEvent) => void) | null = null;

function ensureMuteBroadcastListener(): void {
  if (muteChannel) return;
  const channel = openBroadcastChannel(CODDY_UI_NOTIFY_SOUNDS_COOKIE);
  if (!channel) return;
  const onMessage = (event: MessageEvent) => {
    if (event.data === "off" || !notificationSoundsActive()) {
      stopNotificationSound();
    }
    for (const listener of [...stateListeners]) listener();
  };
  channel.addEventListener("message", onMessage);
  muteChannel = channel;
  muteChannelHandler = onMessage;
}

function closeMuteBroadcastListener(): void {
  if (!muteChannel) return;
  try {
    if (muteChannelHandler) {
      muteChannel.removeEventListener("message", muteChannelHandler);
    }
    muteChannel.close();
  } catch {
    /* ignore */
  }
  muteChannel = null;
  muteChannelHandler = null;
}

export function subscribeNotificationSoundsState(
  onChange: () => void,
): () => void {
  if (typeof window === "undefined") {
    return () => {};
  }
  const notify = () => {
    if (!notificationSoundsActive()) {
      stopNotificationSound();
    }
    onChange();
  };
  stateListeners.add(onChange);
  ensureMuteBroadcastListener();
  window.addEventListener("focus", notify);
  window.addEventListener(CODDY_UI_NOTIFY_SOUNDS_COOKIE, notify);
  return () => {
    stateListeners.delete(onChange);
    window.removeEventListener("focus", notify);
    window.removeEventListener(CODDY_UI_NOTIFY_SOUNDS_COOKIE, notify);
    if (stateListeners.size === 0 && !activationCleanup) {
      closeMuteBroadcastListener();
    }
  };
}

export function setNotificationSounds(on: boolean): void {
  if (typeof document !== "undefined") {
    const secure =
      typeof window !== "undefined" && window.location.protocol === "https:"
        ? "; Secure"
        : "";
    document.cookie = `${CODDY_UI_NOTIFY_SOUNDS_COOKIE}=${on ? "on" : ""}; Path=/; Max-Age=${on ? MAX_AGE_SECONDS : 0}; SameSite=Lax${secure}`;
  }
  if (!on) {
    stopNotificationSound();
  } else {
    primeNotificationAudio();
  }
  if (typeof window !== "undefined") {
    window.dispatchEvent(new Event(CODDY_UI_NOTIFY_SOUNDS_COOKIE));
  }
  postBroadcast(CODDY_UI_NOTIFY_SOUNDS_COOKIE, on ? "on" : "off");
}

// ── Custom sound metadata (Settings UI) & IndexedDB persistence ─────────────

const storeListeners = new Set<() => void>();
const latestWrite = new Map<AttentionKind, number>();
let writeSeq = 0;
let loadSeq = 0;
let snapshot: CustomSoundsSnapshot = {};

function updateSnapshot(next: CustomSoundsSnapshot): void {
  const unchanged = ATTENTION_KINDS.every(
    (k) =>
      snapshot[k]?.name === next[k]?.name &&
      snapshot[k]?.durationSec === next[k]?.durationSec,
  );
  if (unchanged) return;
  snapshot = next;
  for (const listener of [...storeListeners]) listener();
}

export function subscribeCustomSounds(onChange: () => void): () => void {
  storeListeners.add(onChange);
  const channel = openBroadcastChannel(STORE_SYNC_CHANNEL);
  const onRemote = () => {
    void loadCustomSounds();
  };
  channel?.addEventListener("message", onRemote);
  return () => {
    storeListeners.delete(onChange);
    try {
      channel?.removeEventListener("message", onRemote);
      channel?.close();
    } catch {
      /* ignore */
    }
  };
}

export function customSoundsSnapshot(): CustomSoundsSnapshot {
  return snapshot;
}

/** Refreshes per-kind display metadata from IndexedDB without overriding newer local writes. */
export async function loadCustomSounds(): Promise<void> {
  const myLoad = ++loadSeq;
  const writesAtStart = new Map(latestWrite);
  let stored: Partial<Record<AttentionKind, CustomSoundMeta>>;
  try {
    stored = await readAllSoundMeta();
  } catch {
    return;
  }
  if (myLoad !== loadSeq) return;
  const next: Partial<Record<AttentionKind, CustomSoundMeta>> = {};
  for (const kind of ATTENTION_KINDS) {
    const meta =
      latestWrite.get(kind) !== writesAtStart.get(kind)
        ? snapshot[kind]
        : stored[kind];
    if (meta) next[kind] = meta;
  }
  updateSnapshot(next);
}

async function readFileBytes(file: File): Promise<ArrayBuffer> {
  if (typeof file.arrayBuffer === "function") {
    return await file.arrayBuffer();
  }
  return await new Promise<ArrayBuffer>((resolve, reject) => {
    const reader = new FileReader();
    reader.onload = () => {
      if (reader.result instanceof ArrayBuffer) {
        resolve(reader.result);
      } else {
        reject(new Error("Could not read file bytes"));
      }
    };
    reader.onerror = () =>
      reject(reader.error ?? new Error("Could not read file bytes"));
    reader.readAsArrayBuffer(file);
  });
}

/**
 * Validates, decodes through the browser's Web Audio engine, and commits a
 * replacement sound for one attention kind. Leaves the previous sound intact
 * on any validation, decode or storage failure.
 */
export async function replaceCustomSound(
  kind: AttentionKind,
  file: File | null | undefined,
): Promise<SoundChangeResult> {
  if (!file) {
    return { ok: true, skipped: true };
  }
  if (file.size <= 0) {
    return { ok: false, refusal: "empty" };
  }
  if (file.size > MAX_SOUND_BYTES) {
    return { ok: false, refusal: "too-large" };
  }
  const extMatch = ALLOWED_EXTENSION_RE.exec(file.name);
  if (!extMatch) {
    return { ok: false, refusal: "unsupported-format" };
  }
  const safeName = sanitizeSoundFilename(file.name, extMatch[0].toLowerCase());
  const seq = ++writeSeq;
  latestWrite.set(kind, seq);

  let bytes: ArrayBuffer;
  try {
    bytes = await readFileBytes(file);
  } catch {
    return { ok: false, refusal: "unreadable" };
  }
  if (bytes.byteLength <= 0) {
    return { ok: false, refusal: "empty" };
  }
  if (bytes.byteLength > MAX_SOUND_BYTES) {
    return { ok: false, refusal: "too-large" };
  }
  if (latestWrite.get(kind) !== seq) {
    return { ok: true, skipped: true };
  }

  const ctx = ensureAudioContext();
  if (!ctx) {
    return { ok: false, refusal: "unreadable" };
  }
  let decoded: AudioBuffer;
  try {
    decoded = await decodeAudioBuffer(ctx, bytes);
  } catch {
    return { ok: false, refusal: "unreadable" };
  }
  if (
    !decoded ||
    !Number.isFinite(decoded.duration) ||
    decoded.duration <= 0 ||
    decoded.length <= 0
  ) {
    return { ok: false, refusal: "unreadable" };
  }
  if (decoded.duration > MAX_SOUND_DURATION_SEC) {
    return { ok: false, refusal: "too-long" };
  }
  if (latestWrite.get(kind) !== seq) {
    return { ok: true, skipped: true };
  }

  const record: StoredSoundRecord = {
    name: safeName,
    mimeType: typeof file.type === "string" ? file.type : "",
    bytes: bytes.slice(0),
    durationSec: decoded.duration,
    updatedAt: Date.now(),
  };
  try {
    await putSoundRecord(kind, record);
  } catch {
    return { ok: false, refusal: "storage" };
  }
  if (latestWrite.get(kind) !== seq) {
    return { ok: true, skipped: true };
  }
  updateSnapshot({
    ...snapshot,
    [kind]: { name: record.name, durationSec: record.durationSec },
  });
  postBroadcast(STORE_SYNC_CHANNEL, null);
  return { ok: true, name: record.name };
}

/** Removes a custom sound for one kind and restores the built-in cue. */
export async function resetCustomSound(
  kind: AttentionKind,
): Promise<SoundChangeResult> {
  const seq = ++writeSeq;
  latestWrite.set(kind, seq);
  try {
    await deleteSoundRecord(kind);
  } catch {
    return { ok: false, refusal: "storage" };
  }
  if (latestWrite.get(kind) !== seq) {
    return { ok: true, skipped: true };
  }
  const next = { ...snapshot };
  delete next[kind];
  updateSnapshot(next);
  postBroadcast(STORE_SYNC_CHANNEL, null);
  return { ok: true };
}

// ── Web Audio engine & shared playback path ─────────────────────────────────

let audioContext: AudioContext | null = null;
let stopGeneration = 0;
let previewGeneration = 0;
const activeEventStoppers = new Set<() => void>();
const activePreviewStoppers = new Set<() => void>();
let gestureCleanup: (() => void) | null = null;
let activationCleanup: (() => void) | null = null;
let priming = false;

function audioContextCtor(): (new () => AudioContext) | null {
  if (typeof globalThis === "undefined") return null;
  const g = globalThis as {
    AudioContext?: new () => AudioContext;
    webkitAudioContext?: new () => AudioContext;
  };
  return g.AudioContext ?? g.webkitAudioContext ?? null;
}

function ensureAudioContext(): AudioContext | null {
  if (audioContext && audioContext.state !== "closed") {
    return audioContext;
  }
  const Ctor = audioContextCtor();
  if (!Ctor) return null;
  try {
    audioContext = new Ctor();
    return audioContext;
  } catch {
    audioContext = null;
    return null;
  }
}

async function decodeAudioBuffer(
  ctx: AudioContext,
  bytes: ArrayBuffer,
): Promise<AudioBuffer> {
  const copy = bytes.slice(0);
  return await new Promise<AudioBuffer>((resolve, reject) => {
    let settled = false;
    const done = (buffer: AudioBuffer) => {
      if (settled) return;
      settled = true;
      resolve(buffer);
    };
    const fail = (error: unknown) => {
      if (settled) return;
      settled = true;
      reject(error instanceof Error ? error : new Error("Audio decode failed"));
    };
    try {
      const maybePromise = ctx.decodeAudioData(copy, done, fail);
      if (maybePromise && typeof maybePromise.then === "function") {
        maybePromise.then(done, fail);
      }
    } catch (error) {
      fail(error);
    }
  });
}

function isContextRunning(ctx: AudioContext): boolean {
  return ctx.state === "running";
}

async function ensureRunning(ctx: AudioContext): Promise<boolean> {
  if (isContextRunning(ctx)) {
    return true;
  }
  if (ctx.state === "closed") {
    return false;
  }
  let timer: ReturnType<typeof setTimeout> | undefined;
  try {
    const resumed = await Promise.race([
      Promise.resolve(ctx.resume()).then(
        () => true,
        () => false,
      ),
      new Promise<boolean>((resolve) => {
        timer = setTimeout(() => resolve(false), RESUME_TIMEOUT_MS);
      }),
    ]);
    return resumed && isContextRunning(ctx);
  } catch {
    return false;
  } finally {
    if (timer !== undefined) clearTimeout(timer);
  }
}

function stopNodes(stoppers: Set<() => void>): void {
  for (const stop of [...stoppers]) {
    try {
      stop();
    } catch {
      /* node already ended */
    }
  }
  stoppers.clear();
}

/** Immediately halts any playing or pending notification sound. */
export function stopNotificationSound(): void {
  stopGeneration++;
  previewGeneration++;
  stopNodes(activeEventStoppers);
  stopNodes(activePreviewStoppers);
}

function detachGestureListeners(): void {
  gestureCleanup?.();
  gestureCleanup = null;
}

/**
 * Unlocks Web Audio on a trusted user gesture when notification sounds are on.
 * Never constructs an AudioContext while sounds are disabled or reads storage.
 */
export function primeNotificationAudio(): void {
  if (!notificationSoundsActive() || priming) {
    return;
  }
  const ctx = ensureAudioContext();
  if (!ctx || ctx.state === "closed") {
    return;
  }
  if (isContextRunning(ctx)) {
    detachGestureListeners();
    return;
  }
  priming = true;
  try {
    const promise = Promise.resolve(ctx.resume());
    if (isContextRunning(ctx)) {
      detachGestureListeners();
    }
    void promise.then(
      () => {
        priming = false;
        if (isContextRunning(ctx)) {
          detachGestureListeners();
        }
      },
      () => {
        priming = false;
        detachGestureListeners();
      },
    );
  } catch {
    priming = false;
    detachGestureListeners();
  }
}

/**
 * Attaches passive trusted-interaction listeners so audio can unlock after a
 * reload when notification sounds are enabled, and keeps cross-tab mute sync
 * active even while Settings is unmounted.
 */
export function installNotificationAudioActivation(): () => void {
  if (typeof window === "undefined") {
    return () => {};
  }
  if (activationCleanup) {
    return activationCleanup;
  }
  ensureMuteBroadcastListener();
  const onGesture = (event: Event) => {
    if (!event.isTrusted || !notificationSoundsActive()) return;
    if (audioContext && audioContext.state === "running") {
      detachGestureListeners();
      return;
    }
    primeNotificationAudio();
  };
  for (const name of GESTURE_EVENTS) {
    window.addEventListener(name, onGesture, true);
  }
  gestureCleanup = () => {
    for (const name of GESTURE_EVENTS) {
      window.removeEventListener(name, onGesture, true);
    }
  };
  activationCleanup = () => {
    detachGestureListeners();
    activationCleanup = null;
    if (stateListeners.size === 0) {
      closeMuteBroadcastListener();
    }
  };
  return activationCleanup;
}

function trackNode(
  node: AudioScheduledSourceNode,
  gain: GainNode,
  source: "event" | "preview",
): void {
  const stoppers =
    source === "preview" ? activePreviewStoppers : activeEventStoppers;
  const cleanup = () => {
    stoppers.delete(stop);
    try {
      node.disconnect();
      gain.disconnect();
    } catch {
      /* already disconnected */
    }
  };
  const stop = () => {
    try {
      node.stop();
    } catch {
      /* already stopped */
    }
    cleanup();
  };
  stoppers.add(stop);
  node.onended = cleanup;
}

function scheduleSyntheticCue(
  ctx: AudioContext,
  kind: AttentionKind,
  source: "event" | "preview",
): void {
  const base = Number.isFinite(ctx.currentTime) ? ctx.currentTime : 0;
  for (const step of DEFAULT_SOUND_CUES[kind]) {
    const osc = ctx.createOscillator();
    const gain = ctx.createGain();
    const start = base + step.delay;
    const end = start + step.duration;
    const attack = Math.min(0.01, step.duration / 4);

    osc.type = step.type;
    osc.frequency.setValueAtTime(step.frequency, start);
    if (
      step.endFrequency !== undefined &&
      step.endFrequency !== step.frequency
    ) {
      osc.frequency.linearRampToValueAtTime(step.endFrequency, end);
    }

    gain.gain.setValueAtTime(0.0001, start);
    gain.gain.linearRampToValueAtTime(step.gain, start + attack);
    gain.gain.exponentialRampToValueAtTime(0.0001, end);

    osc.connect(gain);
    gain.connect(ctx.destination);
    trackNode(osc, gain, source);
    osc.start(start);
    osc.stop(end + 0.01);
  }
}

function scheduleCustomBuffer(
  ctx: AudioContext,
  buffer: AudioBuffer,
  source: "event" | "preview",
): void {
  const node = ctx.createBufferSource();
  const gain = ctx.createGain();
  node.buffer = buffer;
  gain.gain.setValueAtTime(
    0.85,
    Number.isFinite(ctx.currentTime) ? ctx.currentTime : 0,
  );
  node.connect(gain);
  gain.connect(ctx.destination);
  trackNode(node, gain, source);
  node.start(0);
}

function playbackStillAllowed(
  stopToken: number,
  previewToken: number,
  source: "event" | "preview",
  ctx: AudioContext,
): boolean {
  if (
    stopToken !== stopGeneration ||
    ctx.state !== "running" ||
    telegramLaunch()
  ) {
    return false;
  }
  if (source === "preview") {
    return previewToken === previewGeneration;
  }
  return notificationSoundsActive() && !pageHasAttention();
}

export type PlayNotificationSoundOptions = {
  source?: "event" | "preview";
  beforeStart?: () => Promise<boolean>;
};

/**
 * Shared playback path for both background attention events and settings
 * previews. Reads the kind's clip directly from IndexedDB and rechecks mute,
 * foreground attention, optional cross-tab focus revalidation and superseding
 * preview calls after every async step.
 */
export async function playNotificationSound(
  kind: AttentionKind,
  options: PlayNotificationSoundOptions = {},
): Promise<boolean> {
  const source = options.source ?? "event";
  if (telegramLaunch()) {
    return false;
  }
  if (
    source === "event" &&
    (!notificationSoundsActive() || pageHasAttention())
  ) {
    return false;
  }

  ensureMuteBroadcastListener();
  const stopToken = stopGeneration;
  const previewToken = source === "preview" ? ++previewGeneration : 0;
  if (source === "preview") {
    stopNodes(activePreviewStoppers);
  }

  const ctx = ensureAudioContext();
  if (!ctx) {
    return false;
  }
  const running = await ensureRunning(ctx);
  if (!running || !playbackStillAllowed(stopToken, previewToken, source, ctx)) {
    return false;
  }

  let custom: StoredSoundRecord | null = null;
  try {
    custom = await readSoundRecord(kind);
  } catch {
    custom = null;
  }
  if (!playbackStillAllowed(stopToken, previewToken, source, ctx)) {
    return false;
  }

  let customBuffer: AudioBuffer | null = null;
  if (custom) {
    try {
      customBuffer = await decodeAudioBuffer(ctx, custom.bytes);
    } catch {
      customBuffer = null;
    }
    if (!playbackStillAllowed(stopToken, previewToken, source, ctx)) {
      return false;
    }
  }

  if (options.beforeStart) {
    let allowed = false;
    try {
      allowed = await options.beforeStart();
    } catch {
      allowed = false;
    }
    if (
      !allowed ||
      !playbackStillAllowed(stopToken, previewToken, source, ctx)
    ) {
      return false;
    }
  }

  try {
    if (customBuffer) {
      scheduleCustomBuffer(ctx, customBuffer, source);
    } else {
      scheduleSyntheticCue(ctx, kind, source);
    }
    return true;
  } catch {
    return false;
  }
}

export function previewNotificationSound(
  kind: AttentionKind,
): Promise<boolean> {
  return playNotificationSound(kind, { source: "preview" });
}

/** Clears cached audio state, listeners and cookie between unit tests. */
export function resetNotificationSoundsForTests(): void {
  stopNotificationSound();
  activationCleanup?.();
  detachGestureListeners();
  closeMuteBroadcastListener();
  priming = false;
  if (audioContext) {
    try {
      void audioContext.close?.();
    } catch {
      /* ignore */
    }
    audioContext = null;
  }
  latestWrite.clear();
  writeSeq = 0;
  loadSeq = 0;
  snapshot = {};
  if (typeof document !== "undefined") {
    document.cookie = `${CODDY_UI_NOTIFY_SOUNDS_COOKIE}=; Path=/; Max-Age=0`;
  }
  for (const listener of [...storeListeners]) listener();
}
