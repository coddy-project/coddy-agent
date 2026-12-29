/**
 * Notification sounds for the web UI: origin-local opt-in preference,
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

export const CODDY_UI_NOTIFY_SOUNDS_STORAGE_KEY = "coddy_ui_notify_sounds";
export const CODDY_UI_NOTIFY_SOUNDS_ATTENTION_KEY =
  "coddy_ui_notify_sounds_attention";
export const SW_SOUND_INTERRUPT = "coddy-sound-interrupt";
const STORE_SYNC_CHANNEL = "coddy_ui_notify_sounds_store";

type SoundInterruptAction =
  | "attention"
  | "mute"
  | "enable"
  | "query"
  | "settled";
type OutgoingSoundInterruptAction =
  | "attention"
  | "mute"
  | "enable"
  | "sync"
  | "ack";
type SoundInterruptWorker = Pick<ServiceWorker, "postMessage">;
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

type PendingWorkerSync = SoundInterruptWorker | "discovering" | null;
const ATTENTION_TIMESTAMP_PREFIX = "at:";
const MAX_TRACKED_STORAGE_REMOVALS = 8;

let failedWriteMuteAt = 0;
let storedWorkerMuteAt = 0;
let workerRegistration: ServiceWorkerRegistration | null = null;
let workerDiscoveryActive = false;
let pendingWorkerSync: PendingWorkerSync = null;
let pendingWorkerEnableAt = 0;
let pendingWorkerMuteAt = 0;
let pendingWorkerMutePersisted = false;
let pendingEnableMuteAt = 0;
let pendingEnableMutePersisted = false;
let pendingWorkerAttentionAt = 0;
let lastStateWorkerId: string | null = null;
let lastStateSignalSeq = 0;
let lastStateSignalAction: "mute" | "enable" | null = null;
let lastStateSignalAt = 0;
let lastExplicitEnableAt = 0;
let enabledSinceAt = 0;
let lastLocalMuteAt = 0;
let lastMuteInterruptAt = 0;
let soundConsentCutoffAt = 0;
const accountedPersistedMutes = new Set<number>();
let expectedStorageRemovals = 0;
const unmatchedStorageRemovals: number[] = [];
let storageListenerAttachedAt = 0;
let lastActionAt = 0;
let lastFocusInterruptAt = 0;
let reportedAttentionWorker: SoundInterruptWorker | null | undefined;
let attentionChannel: BroadcastChannel | null = null;
let actionClockForTests: (() => number) | null = null;

function isValidActionTime(value: unknown): value is number {
  return typeof value === "number" && Number.isFinite(value) && value > 0;
}

function readActionClock(): number {
  if (actionClockForTests) {
    return actionClockForTests();
  }
  if (
    typeof performance !== "undefined" &&
    typeof performance.timeOrigin === "number" &&
    Number.isFinite(performance.timeOrigin) &&
    typeof performance.now === "function"
  ) {
    const now = performance.timeOrigin + performance.now();
    if (Number.isFinite(now) && now > 0) {
      return now;
    }
  }
  return Date.now();
}

function advanceActionClock(at: number): void {
  if (at > lastActionAt) {
    lastActionAt = at;
  }
}

/**
 * Returns a strictly increasing comparable monotonic instant for sound consent,
 * attention interruption and event ordering across live window contexts.
 */
export function nextNotificationActionTime(): number {
  const raw = readActionClock();
  if (raw > lastActionAt) {
    lastActionAt = raw;
    return raw;
  }
  const stepped = lastActionAt + 0.001;
  lastActionAt = stepped > lastActionAt ? stepped : lastActionAt + 1;
  return lastActionAt;
}

/** Replaces the monotonic action clock in tests to simulate exact action ordering. */
export function setNotificationActionClockForTests(
  clock: (() => number) | null,
): void {
  actionClockForTests = clock;
  if (interruptionCleanup) {
    storageListenerAttachedAt = readActionClock();
  }
}

function getLocalStorage(): Storage | null {
  if (typeof window === "undefined") return null;
  try {
    return window.localStorage ?? null;
  } catch {
    return null;
  }
}

function readStoredSoundsEnabled(): boolean {
  if (typeof window === "undefined") return false;
  const storage = getLocalStorage();
  if (!storage) {
    lastLocalMuteAt = nextNotificationActionTime();
    return false;
  }
  try {
    return storage.getItem(CODDY_UI_NOTIFY_SOUNDS_STORAGE_KEY) === "on";
  } catch {
    lastLocalMuteAt = nextNotificationActionTime();
    return false;
  }
}

function activeWorkerMuteAt(): number {
  return Math.max(failedWriteMuteAt, storedWorkerMuteAt);
}

export function readNotificationSoundsPreference(): boolean {
  if (
    lastLocalMuteAt ||
    failedWriteMuteAt ||
    storedWorkerMuteAt ||
    pendingWorkerSync
  ) {
    return false;
  }
  return readStoredSoundsEnabled();
}

/** Whether sound alerts are enabled in this origin and allowed on this surface. */
export function notificationSoundsActive(): boolean {
  return !telegramLaunch() && readNotificationSoundsPreference();
}

const stateListeners = new Set<() => void>();
let interruptionCleanup: (() => void) | null = null;
let attentionSignalSeq = 0;

function notifyStateListeners(): void {
  for (const listener of [...stateListeners]) listener();
}

export function usableServiceWorker(worker: unknown): ServiceWorker | null {
  if (
    worker &&
    typeof (worker as { postMessage?: unknown }).postMessage === "function"
  ) {
    return worker as ServiceWorker;
  }
  return null;
}

export function activeRegistrationWorker(
  reg: ServiceWorkerRegistration | null | undefined,
): ServiceWorker | null {
  try {
    return usableServiceWorker(reg?.active);
  } catch {
    return null;
  }
}

/** adoptServiceWorker hands notices and sound signals to the registered worker (serviceWorker.ts). */
export function adoptServiceWorker(
  reg: ServiceWorkerRegistration | null,
): void {
  workerRegistration = reg;
}

/** activeServiceWorker is the single shared worker target for notices, focus, sync and consent signals. */
export function activeServiceWorker(): ServiceWorker | null {
  if (typeof navigator !== "undefined" && "serviceWorker" in navigator) {
    try {
      const controller = usableServiceWorker(
        navigator.serviceWorker?.controller,
      );
      if (controller) return controller;
    } catch {
      /* ignore restricted serviceWorker getters */
    }
  }
  return activeRegistrationWorker(workerRegistration);
}

function postWorkerSoundInterrupt(
  action: OutgoingSoundInterruptAction,
  extra?: Record<string, unknown>,
  worker?: SoundInterruptWorker | null,
): boolean {
  const target = usableServiceWorker(
    worker === undefined ? activeServiceWorker() : worker,
  );
  if (!target) {
    return false;
  }
  try {
    target.postMessage(
      extra
        ? { type: SW_SOUND_INTERRUPT, action, ...extra }
        : { type: SW_SOUND_INTERRUPT, action },
    );
    return true;
  } catch {
    return false;
  }
}

function clearPendingWorkerSync(): boolean {
  if (!pendingWorkerSync) return false;
  pendingWorkerSync = null;
  return true;
}

export function isNotificationSoundWorkerDiscoveryActive(): boolean {
  return workerDiscoveryActive;
}

/**
 * Holds stale stored consent closed while service worker registration is in
 * flight without a controller yet.
 */
export function beginNotificationSoundWorkerDiscovery(): void {
  if (activeServiceWorker()) {
    return;
  }
  workerDiscoveryActive = true;
  const alreadyListening = Boolean(interruptionCleanup);
  ensureSoundInterruptionListeners();
  if (alreadyListening && pageHasAttention() && !pendingWorkerAttentionAt) {
    const at = nextNotificationActionTime();
    pendingWorkerAttentionAt = at;
    signalCrossTabAttentionLocally(at);
  }
  if (activeWorkerMuteAt() || pendingWorkerEnableAt || pendingWorkerSync) {
    return;
  }
  pendingWorkerSync = "discovering";
  notifyStateListeners();
}

/**
 * Releases the startup discovery gate when no service worker becomes available.
 * Pass keepPending=true when a waiting worker may still activate later so
 * pre-adoption timestamps are preserved without stranding existing clients.
 */
export function finishNotificationSoundWorkerDiscovery(
  keepPending = false,
): void {
  if (keepPending && !activeServiceWorker()) {
    if (pendingWorkerSync === "discovering") {
      pendingWorkerSync = null;
      notifyStateListeners();
    }
    return;
  }
  workerDiscoveryActive = false;
  if (!activeServiceWorker()) {
    pendingWorkerAttentionAt = 0;
    pendingWorkerMuteAt = 0;
    pendingWorkerMutePersisted = false;
    if (pendingWorkerSync) {
      pendingWorkerSync = null;
      notifyStateListeners();
    }
    if (stateListeners.size === 0 && !activationCleanup) {
      closeSoundInterruptionListeners();
    }
    return;
  }
  if (pendingWorkerSync === "discovering") {
    pendingWorkerSync = null;
    notifyStateListeners();
  }
}

/**
 * Synchronizes failed-write mute or pre-adoption explicit enable state with the
 * active service worker after a client installs its message listener or
 * acquires a controller. Never reads localStorage and never propagates a
 * read-denied local latch.
 */
export function syncNotificationSoundsWithWorker(
  worker?: SoundInterruptWorker | null,
): boolean {
  const target = usableServiceWorker(
    worker === undefined ? activeServiceWorker() : worker,
  );
  if (!target) {
    return false;
  }
  if (pendingWorkerAttentionAt) {
    const at = pendingWorkerAttentionAt;
    if (postWorkerSoundInterrupt("attention", { at }, target)) {
      pendingWorkerAttentionAt = 0;
      if (pageHasAttention()) {
        reportedAttentionWorker = target;
      }
    }
  } else {
    reportPageAttention(target);
  }
  const hadPending = clearPendingWorkerSync();
  if (failedWriteMuteAt) {
    const sent = postWorkerSoundInterrupt(
      "mute",
      { at: failedWriteMuteAt },
      target,
    );
    if (sent) {
      pendingWorkerMuteAt = 0;
      pendingWorkerMutePersisted = false;
      workerDiscoveryActive = false;
    }
    if (hadPending) notifyStateListeners();
    return sent;
  }
  if (pendingWorkerEnableAt) {
    const at = pendingWorkerEnableAt;
    const muteAt =
      pendingEnableMuteAt > 0 && pendingEnableMuteAt <= at
        ? pendingEnableMuteAt
        : pendingWorkerMuteAt > 0 && pendingWorkerMuteAt <= at
          ? pendingWorkerMuteAt
          : undefined;
    const persistedMute =
      muteAt !== undefined &&
      ((muteAt === pendingEnableMuteAt && pendingEnableMutePersisted) ||
        (muteAt === pendingWorkerMuteAt && pendingWorkerMutePersisted));
    const sent = postWorkerSoundInterrupt(
      "enable",
      muteAt !== undefined
        ? persistedMute
          ? { at, muteAt, persisted: true }
          : { at, muteAt }
        : { at },
      target,
    );
    if (sent) {
      pendingWorkerEnableAt = 0;
      pendingWorkerMuteAt = 0;
      pendingWorkerMutePersisted = false;
      pendingEnableMuteAt = 0;
      pendingEnableMutePersisted = false;
      workerDiscoveryActive = false;
    }
    if (hadPending) notifyStateListeners();
    return sent;
  }
  pendingWorkerSync = target;
  notifyStateListeners();
  const sent = postWorkerSoundInterrupt(
    "sync",
    pendingWorkerMuteAt
      ? pendingWorkerMutePersisted
        ? { muteAt: pendingWorkerMuteAt, persisted: true }
        : { muteAt: pendingWorkerMuteAt }
      : undefined,
    target,
  );
  if (sent) {
    pendingWorkerMuteAt = 0;
    pendingWorkerMutePersisted = false;
    workerDiscoveryActive = false;
  }
  return sent;
}

function isSoundInterruptAction(value: unknown): value is SoundInterruptAction {
  return (
    value === "attention" ||
    value === "mute" ||
    value === "enable" ||
    value === "query" ||
    value === "settled"
  );
}

function rememberPersistedMute(at: number): boolean {
  if (accountedPersistedMutes.has(at)) {
    return false;
  }
  if (accountedPersistedMutes.size >= MAX_TRACKED_STORAGE_REMOVALS) {
    accountedPersistedMutes.delete(Math.min(...accountedPersistedMutes));
  }
  accountedPersistedMutes.add(at);
  return true;
}

function recordPersistedRemoteMute(at: number): void {
  if (
    !storageListenerAttachedAt ||
    at < storageListenerAttachedAt ||
    !rememberPersistedMute(at)
  ) {
    return;
  }
  const matchedIndex = unmatchedStorageRemovals.findIndex(
    (recordedAt) => recordedAt >= at,
  );
  if (matchedIndex >= 0) {
    unmatchedStorageRemovals.splice(matchedIndex, 1);
  } else {
    expectedStorageRemovals++;
  }
}

function recordRemoteMuteCutoff(
  muteAt: number,
  coveredByEnableAt?: number,
  persisted = false,
): void {
  advanceActionClock(muteAt);
  if (muteAt > lastMuteInterruptAt) {
    lastMuteInterruptAt = muteAt;
  }
  if (persisted) {
    recordPersistedRemoteMute(muteAt);
  }
  if (muteAt > soundConsentCutoffAt) {
    let cutoff = muteAt;
    if (coveredByEnableAt !== undefined && coveredByEnableAt >= muteAt) {
      cutoff = coveredByEnableAt;
    } else if (!activeWorkerMuteAt() && lastExplicitEnableAt >= muteAt) {
      if (enabledSinceAt >= muteAt) {
        cutoff = enabledSinceAt;
      } else {
        enabledSinceAt = lastExplicitEnableAt;
        cutoff = lastExplicitEnableAt;
      }
    }
    cancelNotificationSoundsAt(cutoff);
  }
}

/**
 * Handles bounded cross-tab sound interruption, failed-off/re-opt signals and
 * worker restart rehydration inquiries. Never rebroadcasts state signals, never
 * activates audio and never opts in an origin whose localStorage does not hold
 * "on".
 */
export function handleNotificationSoundInterrupt(
  data: unknown,
  worker?: SoundInterruptWorker | null,
): boolean {
  if (!data || typeof data !== "object") {
    return false;
  }
  const msg = data as {
    type?: unknown;
    action?: unknown;
    seq?: unknown;
    at?: unknown;
    muteAt?: unknown;
    persisted?: unknown;
    workerId?: unknown;
  };
  if (msg.type !== SW_SOUND_INTERRUPT || !isSoundInterruptAction(msg.action)) {
    return false;
  }
  const currentWorker = activeServiceWorker();
  const targetWorker = worker === undefined ? currentWorker : worker;
  if (worker !== undefined && currentWorker && worker !== currentWorker) {
    return false;
  }
  if (msg.action === "attention") {
    if (msg.at === undefined) {
      cancelNotificationEventSounds();
      return true;
    }
    if (!isValidActionTime(msg.at)) {
      return false;
    }
    advanceActionClock(msg.at);
    cancelNotificationEventSounds(msg.at);
    return true;
  }
  const { action, seq, at, muteAt, workerId } = msg;
  const persisted = msg.persisted === true;
  if (
    typeof seq !== "number" ||
    !Number.isSafeInteger(seq) ||
    seq < 0 ||
    typeof workerId !== "string" ||
    workerId.length === 0 ||
    (muteAt !== undefined && !isValidActionTime(muteAt))
  ) {
    return false;
  }
  if (action === "query") {
    if (muteAt !== undefined) {
      recordRemoteMuteCutoff(muteAt, undefined, persisted);
    }
    postWorkerSoundInterrupt(
      failedWriteMuteAt ? "mute" : "ack",
      {
        replyToSeq: seq,
        workerId,
        ...(failedWriteMuteAt ? { at: failedWriteMuteAt } : {}),
      },
      targetWorker,
    );
    return true;
  }
  if (
    pendingWorkerSync &&
    pendingWorkerSync !== "discovering" &&
    targetWorker !== pendingWorkerSync
  ) {
    return false;
  }
  if (action === "settled") {
    if (seq !== 0 || at !== undefined || pendingWorkerSync === "discovering") {
      return false;
    }
    if (muteAt !== undefined) {
      recordRemoteMuteCutoff(muteAt, undefined, persisted);
    }
    const hadStoredMute = Boolean(storedWorkerMuteAt);
    storedWorkerMuteAt = 0;
    if (clearPendingWorkerSync() || hadStoredMute) notifyStateListeners();
    return true;
  }
  if (seq === 0 || !isValidActionTime(at)) {
    return false;
  }
  if (action === "enable" && muteAt !== undefined && muteAt > at) {
    return false;
  }
  const coveredMute =
    action === "enable" &&
    (Boolean(activeWorkerMuteAt()) ||
      (muteAt !== undefined && muteAt > soundConsentCutoffAt) ||
      (lastMuteInterruptAt > 0 &&
        (lastMuteInterruptAt > soundConsentCutoffAt || !enabledSinceAt)));
  if (action === "mute") {
    recordRemoteMuteCutoff(Math.max(at, muteAt ?? 0), undefined, persisted);
  } else if (muteAt !== undefined) {
    recordRemoteMuteCutoff(muteAt, at, persisted);
  }
  if (
    at < Math.max(activeWorkerMuteAt(), lastExplicitEnableAt) ||
    (workerId === lastStateWorkerId && seq <= lastStateSignalSeq)
  ) {
    const isCurrentSyncReply =
      pendingWorkerSync !== null &&
      pendingWorkerSync !== "discovering" &&
      workerId === lastStateWorkerId &&
      seq === lastStateSignalSeq &&
      action === lastStateSignalAction &&
      at === lastStateSignalAt &&
      (action === "mute"
        ? activeWorkerMuteAt() === at && at >= lastExplicitEnableAt
        : !activeWorkerMuteAt() && lastExplicitEnableAt === at);
    if (!isCurrentSyncReply) {
      return false;
    }
    clearPendingWorkerSync();
    if (action === "mute") {
      notifyStateListeners();
      return true;
    }
    const allowed = at >= lastLocalMuteAt && readStoredSoundsEnabled();
    if (allowed) lastLocalMuteAt = 0;
    notifyStateListeners();
    return allowed;
  }
  advanceActionClock(at);
  lastStateWorkerId = workerId;
  lastStateSignalSeq = seq;
  lastStateSignalAction = action;
  lastStateSignalAt = at;
  const hadPendingSync =
    pendingWorkerSync !== "discovering" ? clearPendingWorkerSync() : false;
  if (action === "mute") {
    if (at >= pendingWorkerEnableAt) pendingWorkerEnableAt = 0;
    if (persisted && at > failedWriteMuteAt) {
      failedWriteMuteAt = 0;
      storedWorkerMuteAt = at;
    } else if (!persisted) {
      failedWriteMuteAt = at;
      storedWorkerMuteAt = 0;
    } else {
      storedWorkerMuteAt = Math.max(storedWorkerMuteAt, at);
    }
    enabledSinceAt = 0;
    stopNotificationSound();
    notifyStateListeners();
    return true;
  }
  const wasMuted = Boolean(activeWorkerMuteAt() || lastLocalMuteAt);
  if (at >= pendingWorkerEnableAt) pendingWorkerEnableAt = 0;
  failedWriteMuteAt = 0;
  storedWorkerMuteAt = 0;
  lastExplicitEnableAt = at;
  if (coveredMute) {
    enabledSinceAt = at;
    cancelNotificationSoundsAt(at);
  } else if (!enabledSinceAt) {
    enabledSinceAt = at;
  }
  if (pendingWorkerSync === "discovering") {
    return false;
  }
  const allowed = at >= lastLocalMuteAt && readStoredSoundsEnabled();
  if (allowed) lastLocalMuteAt = 0;
  if (wasMuted || hadPendingSync || lastLocalMuteAt) notifyStateListeners();
  return allowed;
}

function signalCrossTabAttentionLocally(at: number): void {
  const storage = getLocalStorage();
  if (storage) {
    let wrote = false;
    try {
      storage.setItem(
        CODDY_UI_NOTIFY_SOUNDS_ATTENTION_KEY,
        `${ATTENTION_TIMESTAMP_PREFIX}${at}:${++attentionSignalSeq}`,
      );
      wrote = true;
    } catch {
      wrote = false;
    }
    if (wrote) {
      try {
        storage.removeItem(CODDY_UI_NOTIFY_SOUNDS_ATTENTION_KEY);
      } catch {
        /* ignore cleanup failure */
      }
      return;
    }
  }
  const payload = { type: SW_SOUND_INTERRUPT, action: "attention", at };
  if (attentionChannel) {
    try {
      attentionChannel.postMessage(payload);
    } catch {
      /* ignore restricted broadcast environments */
    }
    return;
  }
  postBroadcast(CODDY_UI_NOTIFY_SOUNDS_ATTENTION_KEY, payload);
}

function reportPageAttention(
  worker: SoundInterruptWorker | null = activeServiceWorker(),
): void {
  if (!pageHasAttention()) {
    reportedAttentionWorker = undefined;
    return;
  }
  if (
    reportedAttentionWorker === worker ||
    (!worker && reportedAttentionWorker)
  )
    return;
  const at = nextNotificationActionTime();
  if (reportedAttentionWorker === undefined) cancelNotificationEventSounds(at);
  reportedAttentionWorker = worker;
  if (!worker) {
    if (workerDiscoveryActive) {
      pendingWorkerAttentionAt = Math.max(pendingWorkerAttentionAt, at);
      signalCrossTabAttentionLocally(at);
    }
  } else if (!postWorkerSoundInterrupt("attention", { at }, worker)) {
    reportedAttentionWorker = undefined;
  }
}

function ensureSoundInterruptionListeners(): void {
  if (interruptionCleanup || typeof window === "undefined") return;
  storageListenerAttachedAt = readActionClock();
  const onFocus = () => reportPageAttention();
  const onBlur = () => {
    reportedAttentionWorker = undefined;
  };
  const onAttentionBroadcast = (event: Event) => {
    if (!activeServiceWorker()) {
      return;
    }
    const data = (event as MessageEvent).data as
      | { type?: unknown; action?: unknown; at?: unknown }
      | null
      | undefined;
    if (
      !data ||
      data.type !== SW_SOUND_INTERRUPT ||
      data.action !== "attention" ||
      !isValidActionTime(data.at)
    ) {
      return;
    }
    advanceActionClock(data.at);
    cancelNotificationEventSounds(data.at);
  };
  attentionChannel = openBroadcastChannel(CODDY_UI_NOTIFY_SOUNDS_ATTENTION_KEY);
  attentionChannel?.addEventListener("message", onAttentionBroadcast);
  const onStorage = (event: StorageEvent) => {
    const storage = getLocalStorage();
    if (event.storageArea && storage && event.storageArea !== storage) {
      return;
    }
    if (event.key === CODDY_UI_NOTIFY_SOUNDS_ATTENTION_KEY) {
      if (!activeServiceWorker()) {
        return;
      }
      if (event.newValue !== null) {
        if (event.newValue.startsWith(ATTENTION_TIMESTAMP_PREFIX)) {
          const rest = event.newValue.slice(ATTENTION_TIMESTAMP_PREFIX.length);
          const colon = rest.indexOf(":");
          const parsed = Number(colon >= 0 ? rest.slice(0, colon) : rest);
          if (isValidActionTime(parsed)) {
            advanceActionClock(parsed);
            cancelNotificationEventSounds(parsed);
          }
        } else {
          cancelNotificationEventSounds();
        }
      }
      return;
    }
    if (event.key === null) {
      stopNotificationSound();
      notifyStateListeners();
      return;
    }
    if (event.key === CODDY_UI_NOTIFY_SOUNDS_STORAGE_KEY) {
      if (event.newValue !== "on") {
        if (expectedStorageRemovals > 0) {
          expectedStorageRemovals--;
          if (!notificationSoundsActive()) {
            stopNotificationSound();
          } else if (soundConsentCutoffAt > 0) {
            cancelNotificationSoundsAt(soundConsentCutoffAt);
          } else {
            stopNotificationSound();
          }
        } else {
          if (unmatchedStorageRemovals.length >= MAX_TRACKED_STORAGE_REMOVALS) {
            unmatchedStorageRemovals.shift();
          }
          unmatchedStorageRemovals.push(nextNotificationActionTime());
          stopNotificationSound();
        }
      } else if (!notificationSoundsActive()) {
        stopNotificationSound();
      }
      notifyStateListeners();
    }
  };
  window.addEventListener("focus", onFocus);
  window.addEventListener("blur", onBlur);
  window.addEventListener("storage", onStorage);
  if (typeof document !== "undefined") {
    document.addEventListener("visibilitychange", onFocus);
  }
  interruptionCleanup = () => {
    window.removeEventListener("focus", onFocus);
    window.removeEventListener("blur", onBlur);
    window.removeEventListener("storage", onStorage);
    if (typeof document !== "undefined") {
      document.removeEventListener("visibilitychange", onFocus);
    }
    try {
      attentionChannel?.removeEventListener("message", onAttentionBroadcast);
      attentionChannel?.close();
    } catch {
      /* ignore */
    }
    attentionChannel = null;
    storageListenerAttachedAt = 0;
    interruptionCleanup = null;
  };
  reportPageAttention();
}

function closeSoundInterruptionListeners(): void {
  interruptionCleanup?.();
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
  ensureSoundInterruptionListeners();
  window.addEventListener("focus", notify);
  window.addEventListener(CODDY_UI_NOTIFY_SOUNDS_STORAGE_KEY, notify);
  return () => {
    stateListeners.delete(onChange);
    window.removeEventListener("focus", notify);
    window.removeEventListener(CODDY_UI_NOTIFY_SOUNDS_STORAGE_KEY, notify);
    if (
      stateListeners.size === 0 &&
      !activationCleanup &&
      !workerDiscoveryActive
    ) {
      closeSoundInterruptionListeners();
    }
  };
}

export function setNotificationSounds(on: boolean): void {
  const at = nextNotificationActionTime();
  const storage = getLocalStorage();
  if (on) {
    let persistedOn = false;
    if (storage) {
      try {
        storage.setItem(CODDY_UI_NOTIFY_SOUNDS_STORAGE_KEY, "on");
        persistedOn =
          storage.getItem(CODDY_UI_NOTIFY_SOUNDS_STORAGE_KEY) === "on";
      } catch {
        persistedOn = false;
      }
    }
    if (persistedOn) {
      const coveredMute =
        Boolean(activeWorkerMuteAt()) ||
        (lastMuteInterruptAt > 0 &&
          (lastMuteInterruptAt > soundConsentCutoffAt || !enabledSinceAt));
      if (at >= Math.max(activeWorkerMuteAt(), lastExplicitEnableAt)) {
        lastLocalMuteAt = 0;
        failedWriteMuteAt = 0;
        storedWorkerMuteAt = 0;
        clearPendingWorkerSync();
        lastExplicitEnableAt = at;
        if (coveredMute) {
          enabledSinceAt = at;
          cancelNotificationSoundsAt(at);
        } else if (!enabledSinceAt) {
          enabledSinceAt = at;
        }
        primeNotificationAudio();
      }
      const muteAt =
        pendingEnableMuteAt > 0 && pendingEnableMuteAt <= at
          ? pendingEnableMuteAt
          : pendingWorkerMuteAt > 0 && pendingWorkerMuteAt <= at
            ? pendingWorkerMuteAt
            : undefined;
      const persistedMute =
        muteAt !== undefined &&
        ((muteAt === pendingEnableMuteAt && pendingEnableMutePersisted) ||
          (muteAt === pendingWorkerMuteAt && pendingWorkerMutePersisted));
      if (
        postWorkerSoundInterrupt(
          "enable",
          muteAt !== undefined
            ? persistedMute
              ? { at, muteAt, persisted: true }
              : { at, muteAt }
            : { at },
        )
      ) {
        pendingWorkerEnableAt = 0;
        pendingWorkerMuteAt = 0;
        pendingWorkerMutePersisted = false;
        pendingEnableMuteAt = 0;
        pendingEnableMutePersisted = false;
      } else {
        pendingWorkerEnableAt = Math.max(pendingWorkerEnableAt, at);
      }
    } else {
      lastLocalMuteAt = at;
      stopNotificationSound();
    }
  } else {
    pendingWorkerEnableAt = 0;
    enabledSinceAt = 0;
    if (at > lastMuteInterruptAt) {
      lastMuteInterruptAt = at;
    }
    if (at > soundConsentCutoffAt) {
      soundConsentCutoffAt = at;
    }
    let persistedOff = false;
    let storageChanged = false;
    if (storage) {
      let before: string | null | undefined;
      try {
        before = storage.getItem(CODDY_UI_NOTIFY_SOUNDS_STORAGE_KEY);
      } catch {
        before = undefined;
      }
      try {
        storage.removeItem(CODDY_UI_NOTIFY_SOUNDS_STORAGE_KEY);
        const after = storage.getItem(CODDY_UI_NOTIFY_SOUNDS_STORAGE_KEY);
        persistedOff = after !== "on";
        storageChanged =
          persistedOff && before !== undefined && before !== after;
      } catch {
        try {
          storage.setItem(CODDY_UI_NOTIFY_SOUNDS_STORAGE_KEY, "off");
          const after = storage.getItem(CODDY_UI_NOTIFY_SOUNDS_STORAGE_KEY);
          persistedOff = after !== "on";
          storageChanged =
            persistedOff && before !== undefined && before !== after;
        } catch {
          persistedOff = false;
        }
      }
    }
    if (persistedOff) {
      lastLocalMuteAt = 0;
      failedWriteMuteAt = 0;
      storedWorkerMuteAt = 0;
      if (storageChanged) {
        rememberPersistedMute(at);
        if (at >= pendingEnableMuteAt) {
          pendingEnableMuteAt = at;
          pendingEnableMutePersisted = true;
        }
        if (postWorkerSoundInterrupt("mute", { at, persisted: true })) {
          pendingWorkerMuteAt = 0;
          pendingWorkerMutePersisted = false;
          clearPendingWorkerSync();
        } else if (at >= pendingWorkerMuteAt) {
          pendingWorkerMuteAt = at;
          pendingWorkerMutePersisted = true;
        }
      }
    } else {
      clearPendingWorkerSync();
      storedWorkerMuteAt = 0;
      failedWriteMuteAt = Math.max(failedWriteMuteAt, at);
      if (failedWriteMuteAt >= pendingEnableMuteAt) {
        pendingEnableMuteAt = failedWriteMuteAt;
        pendingEnableMutePersisted = false;
      }
      if (postWorkerSoundInterrupt("mute", { at: failedWriteMuteAt })) {
        pendingWorkerMuteAt = 0;
        pendingWorkerMutePersisted = false;
      } else if (failedWriteMuteAt >= pendingWorkerMuteAt) {
        pendingWorkerMuteAt = failedWriteMuteAt;
        pendingWorkerMutePersisted = false;
      }
    }
    stopNotificationSound();
  }
  if (typeof window !== "undefined") {
    window.dispatchEvent(new Event(CODDY_UI_NOTIFY_SOUNDS_STORAGE_KEY));
  }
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
    // Keep the original bytes for persistence; Web Audio detaches its input.
    decoded = await decodeAudioBuffer(ctx, bytes.slice(0));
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
let eventGeneration = 0;
let previewGeneration = 0;
const activeEventStoppers = new Map<() => void, number>();
const activePreviewStoppers = new Map<() => void, number>();
let gestureCleanup: (() => void) | null = null;
let activationCleanup: (() => void) | null = null;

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

/** Decodes an owned buffer that Web Audio may detach. */
async function decodeAudioBuffer(
  ctx: AudioContext,
  bytes: ArrayBuffer,
): Promise<AudioBuffer> {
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
      const maybePromise = ctx.decodeAudioData(bytes, done, fail);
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

function stopTrackedNodes(
  stoppers: Map<() => void, number>,
  upTo?: number,
): void {
  for (const [stop, startedAt] of [...stoppers]) {
    if (upTo === undefined || startedAt <= upTo) {
      try {
        stop();
      } catch {
        /* node already ended */
      }
      stoppers.delete(stop);
    }
  }
}

function cancelNotificationEventSounds(at?: number): void {
  if (at !== undefined) {
    if (at > lastFocusInterruptAt) {
      lastFocusInterruptAt = at;
    }
    stopTrackedNodes(activeEventStoppers, at);
    return;
  }
  eventGeneration++;
  stopTrackedNodes(activeEventStoppers);
}

function cancelNotificationSoundsAt(at: number): void {
  if (at > soundConsentCutoffAt) {
    soundConsentCutoffAt = at;
  }
  stopTrackedNodes(activeEventStoppers, soundConsentCutoffAt);
  stopTrackedNodes(activePreviewStoppers, soundConsentCutoffAt);
}

/**
 * Returns the current monotonic event-audio generation and ensures local and
 * cross-tab interruption listeners are active before dispatching an event.
 */
export function currentNotificationEventGeneration(): number {
  ensureSoundInterruptionListeners();
  return eventGeneration;
}

/** Immediately halts any playing or pending notification sound. */
export function stopNotificationSound(): void {
  eventGeneration++;
  previewGeneration++;
  stopTrackedNodes(activeEventStoppers);
  stopTrackedNodes(activePreviewStoppers);
}

function detachGestureListeners(): void {
  gestureCleanup?.();
  gestureCleanup = null;
}

function isActivationGesture(event: Event): boolean {
  if (!event.isTrusted) {
    return false;
  }
  if (event.type === "pointerdown") {
    const pointer = event as Partial<PointerEvent>;
    if (pointer.pointerType === "touch") {
      return false;
    }
    if (typeof pointer.button === "number" && pointer.button !== 0) {
      return false;
    }
  }
  if (event.type === "keydown") {
    const keyEvent = event as Partial<KeyboardEvent>;
    if (
      keyEvent.repeat ||
      keyEvent.key === "Escape" ||
      keyEvent.key === "Shift" ||
      keyEvent.key === "Control" ||
      keyEvent.key === "Alt" ||
      keyEvent.key === "Meta"
    ) {
      return false;
    }
  }
  return true;
}

/**
 * Unlocks Web Audio on a trusted user gesture when notification sounds are on.
 * Never constructs an AudioContext while sounds are disabled or reads storage.
 */
export function primeNotificationAudio(): void {
  if (!notificationSoundsActive()) {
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
  void ensureRunning(ctx).then((running) => {
    if (running && ctx === audioContext && isContextRunning(ctx)) {
      detachGestureListeners();
    }
  });
  if (isContextRunning(ctx)) {
    detachGestureListeners();
  }
}

/**
 * Attaches passive trusted-interaction listeners so audio can unlock after a
 * reload when notification sounds are enabled, and keeps local focus and
 * cross-tab interruption sync active even while Settings is unmounted.
 */
export function installNotificationAudioActivation(): () => void {
  if (typeof window === "undefined") {
    return () => {};
  }
  if (activationCleanup) {
    return activationCleanup;
  }
  ensureSoundInterruptionListeners();
  const onGesture = (event: Event) => {
    if (!notificationSoundsActive() || !isActivationGesture(event)) return;
    if (audioContext && isContextRunning(audioContext)) {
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
    if (stateListeners.size === 0 && !workerDiscoveryActive) {
      closeSoundInterruptionListeners();
    }
  };
  return activationCleanup;
}

function trackNode(
  node: AudioScheduledSourceNode,
  gain: GainNode,
  source: "event" | "preview",
  startedAt = 0,
): void {
  const cleanup = () => {
    if (source === "preview") {
      activePreviewStoppers.delete(stop);
    } else {
      activeEventStoppers.delete(stop);
    }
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
  if (source === "preview") {
    activePreviewStoppers.set(stop, startedAt);
  } else {
    activeEventStoppers.set(stop, startedAt);
  }
  node.onended = cleanup;
}

function scheduleSyntheticCue(
  ctx: AudioContext,
  kind: AttentionKind,
  source: "event" | "preview",
  eventIssuedAt: number,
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
    trackNode(osc, gain, source, eventIssuedAt);
    osc.start(start);
    osc.stop(end + 0.01);
  }
}

function scheduleCustomBuffer(
  ctx: AudioContext,
  buffer: AudioBuffer,
  source: "event" | "preview",
  eventIssuedAt: number,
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
  trackNode(node, gain, source, eventIssuedAt);
  node.start(0);
}

function playbackStillAllowed(
  eventToken: number,
  eventIssuedAt: number,
  previewToken: number,
  previewStartedAt: number,
  source: "event" | "preview",
  ctx: AudioContext,
): boolean {
  if (ctx.state !== "running" || !notificationSoundsActive()) {
    return false;
  }
  if (source === "preview") {
    return (
      previewToken === previewGeneration &&
      previewStartedAt > soundConsentCutoffAt
    );
  }
  return (
    eventToken === eventGeneration &&
    eventIssuedAt > Math.max(lastFocusInterruptAt, soundConsentCutoffAt) &&
    !pageHasAttention()
  );
}

export type PlayNotificationSoundOptions = {
  source?: "event" | "preview";
  eventGeneration?: number;
  issuedAt?: number;
  beforeStart?: () => Promise<boolean>;
};

/**
 * Shared playback path for both background attention events and settings
 * previews. Reads the kind's clip directly from IndexedDB and rechecks mute,
 * monotonic event cancellation, foreground attention, optional cross-tab focus
 * revalidation and superseding preview calls after every async step.
 */
export async function playNotificationSound(
  kind: AttentionKind,
  options: PlayNotificationSoundOptions = {},
): Promise<boolean> {
  const source = options.source ?? "event";
  if (!notificationSoundsActive()) {
    return false;
  }
  ensureSoundInterruptionListeners();
  const eventToken =
    source === "event" ? (options.eventGeneration ?? eventGeneration) : 0;
  const eventIssuedAt =
    source === "event" ? (options.issuedAt ?? nextNotificationActionTime()) : 0;
  if (eventIssuedAt > 0) {
    advanceActionClock(eventIssuedAt);
  }
  if (
    source === "event" &&
    (eventToken !== eventGeneration ||
      eventIssuedAt <= Math.max(lastFocusInterruptAt, soundConsentCutoffAt) ||
      pageHasAttention())
  ) {
    return false;
  }

  const previewToken = source === "preview" ? ++previewGeneration : 0;
  const previewStartedAt =
    source === "preview" ? nextNotificationActionTime() : 0;
  if (source === "preview") {
    stopTrackedNodes(activePreviewStoppers);
  }

  const ctx = ensureAudioContext();
  if (!ctx) {
    return false;
  }
  const running = await ensureRunning(ctx);
  if (
    !running ||
    !playbackStillAllowed(
      eventToken,
      eventIssuedAt,
      previewToken,
      previewStartedAt,
      source,
      ctx,
    )
  ) {
    return false;
  }

  let custom: StoredSoundRecord | null = null;
  try {
    custom = await readSoundRecord(kind);
  } catch {
    custom = null;
  }
  if (
    !playbackStillAllowed(
      eventToken,
      eventIssuedAt,
      previewToken,
      previewStartedAt,
      source,
      ctx,
    )
  ) {
    return false;
  }

  let customBuffer: AudioBuffer | null = null;
  if (custom) {
    try {
      customBuffer = await decodeAudioBuffer(ctx, custom.bytes);
    } catch {
      customBuffer = null;
    }
    if (
      !playbackStillAllowed(
        eventToken,
        eventIssuedAt,
        previewToken,
        previewStartedAt,
        source,
        ctx,
      )
    ) {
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
      !playbackStillAllowed(
        eventToken,
        eventIssuedAt,
        previewToken,
        previewStartedAt,
        source,
        ctx,
      )
    ) {
      return false;
    }
  }

  const startedAt = source === "preview" ? previewStartedAt : eventIssuedAt;
  try {
    if (customBuffer) {
      scheduleCustomBuffer(ctx, customBuffer, source, startedAt);
    } else {
      scheduleSyntheticCue(ctx, kind, source, startedAt);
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

/** Clears cached audio state, listeners and stored preference between unit tests. */
export function resetNotificationSoundsForTests(): void {
  stopNotificationSound();
  activationCleanup?.();
  detachGestureListeners();
  closeSoundInterruptionListeners();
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
  attentionSignalSeq = 0;
  failedWriteMuteAt = 0;
  storedWorkerMuteAt = 0;
  workerRegistration = null;
  workerDiscoveryActive = false;
  clearPendingWorkerSync();
  pendingWorkerEnableAt = 0;
  pendingWorkerMuteAt = 0;
  pendingWorkerMutePersisted = false;
  pendingEnableMuteAt = 0;
  pendingEnableMutePersisted = false;
  pendingWorkerAttentionAt = 0;
  lastStateWorkerId = null;
  lastStateSignalSeq = 0;
  lastStateSignalAction = null;
  lastStateSignalAt = 0;
  lastExplicitEnableAt = 0;
  enabledSinceAt = 0;
  lastLocalMuteAt = 0;
  lastMuteInterruptAt = 0;
  soundConsentCutoffAt = 0;
  accountedPersistedMutes.clear();
  expectedStorageRemovals = 0;
  unmatchedStorageRemovals.length = 0;
  storageListenerAttachedAt = 0;
  lastActionAt = 0;
  lastFocusInterruptAt = 0;
  reportedAttentionWorker = undefined;
  actionClockForTests = null;
  const storage = getLocalStorage();
  if (storage) {
    try {
      storage.removeItem(CODDY_UI_NOTIFY_SOUNDS_STORAGE_KEY);
      storage.removeItem(CODDY_UI_NOTIFY_SOUNDS_ATTENTION_KEY);
    } catch {
      /* ignore */
    }
  }
  for (const listener of [...storeListeners]) listener();
}
