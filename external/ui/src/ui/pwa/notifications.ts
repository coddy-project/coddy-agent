/**
 * System notifications of the web UI (issue #508): while Coddy is in the
 * background, the browser says when the agent finished a turn or waits for an
 * answer, and a click on the notification opens that chat.
 *
 * Off until the person turns it on in Settings → Appearance: the switch asks
 * the browser for the permission (which needs a click) and remembers the
 * choice in the cookie `coddy_ui_notify`, client-side like the theme. The
 * browser's permission stays the browser's: the switch is on only while both
 * say so.
 *
 * A notice is shown only when this page does not have the person's attention
 * (hidden, or its window not focused), and, through the service worker, only
 * when no other window of the app has it either (public/sw.js). Every tab of
 * one environment hears the same server events, so a notice is tagged by what
 * it is about and the service worker shows a tag once. Without a service
 * worker (a browser that runs none here) the page shows the notice itself.
 *
 * Contract: DESIGN.md, "Installable app and notifications".
 */
import { envStorageSuffix } from "../env/remoteEnv";
import {
  ATTENTION_KINDS,
  isAttentionKind,
  pageHasAttention,
  type AttentionKind,
} from "./attentionState";
import {
  activeServiceWorker,
  adoptServiceWorker,
  currentNotificationEventGeneration,
  nextNotificationActionTime,
  notificationSoundsActive,
  playNotificationSound,
} from "./notificationSounds";

export {
  ATTENTION_KINDS,
  activeServiceWorker,
  adoptServiceWorker,
  isAttentionKind,
  pageHasAttention,
  type AttentionKind,
};

export const CODDY_UI_NOTIFY_COOKIE = "coddy_ui_notify";

const MAX_AGE_SECONDS = 365 * 24 * 60 * 60;

/** The messages a tab and the service worker exchange for notices and sounds. */
export const SW_NOTIFY = "coddy-notify";
export const SW_NOTIFY_SOUND = "coddy-notify-sound";
export const SW_OPEN = "coddy-open";
export const SW_PLAY_SOUND = "coddy-play-sound";
export const SW_CHECK_FOCUS = "coddy-check-focus";

const FOCUS_CHECK_TIMEOUT_MS = 250;
const LOCAL_SOUND_DEDUP_MS = 30 * 1000;

const recentLocalSounds = new Map<string, number>();

export function resetLocalNotificationSoundsForTests(): void {
  recentLocalSounds.clear();
}

function claimRecentLocalSound(soundKey: string): boolean {
  const now = Date.now();
  for (const [seen, at] of recentLocalSounds) {
    if (now - at > LOCAL_SOUND_DEDUP_MS) recentLocalSounds.delete(seen);
  }
  if (recentLocalSounds.has(soundKey)) {
    return false;
  }
  recentLocalSounds.set(soundKey, now);
  return true;
}

/**
 * ATTENTION_EVENT is fired on the window when a notice is shown: a session
 * changed state while the person was not looking, so a board that polls while
 * visible can read again instead of waiting for its next tick.
 */
export const ATTENTION_EVENT = "coddy:attention";

function dispatchAttention(): void {
  if (typeof window === "undefined") {
    return;
  }
  window.dispatchEvent(new Event(ATTENTION_EVENT));
}

/**
 * NotificationSupport is what this browser can do here: notifications exist
 * only in a secure context (https, localhost), and the permission is the
 * browser's ("denied" is changed in the browser's site settings only).
 */
export type NotificationSupport =
  | "unsupported"
  | "insecure"
  | "default"
  | "granted"
  | "denied";

export function notificationSupport(): NotificationSupport {
  if (typeof window === "undefined") {
    return "unsupported";
  }
  if (typeof Notification === "undefined") {
    return window.isSecureContext === false ? "insecure" : "unsupported";
  }
  const permission = Notification.permission;
  return permission === "granted" || permission === "denied"
    ? permission
    : "default";
}

export function readNotifyCookie(): boolean {
  if (typeof document === "undefined") {
    return false;
  }
  for (const part of document.cookie.split(";")) {
    const s = part.trim();
    if (s.startsWith(`${CODDY_UI_NOTIFY_COOKIE}=`)) {
      return s.slice(CODDY_UI_NOTIFY_COOKIE.length + 1).trim() === "on";
    }
  }
  return false;
}

function writeNotifyCookie(on: boolean): void {
  if (typeof document === "undefined") {
    return;
  }
  if (!on) {
    document.cookie = `${CODDY_UI_NOTIFY_COOKIE}=; Path=/; Max-Age=0; SameSite=Lax`;
    return;
  }
  const secure =
    typeof window !== "undefined" && window.location.protocol === "https:"
      ? "; Secure"
      : "";
  document.cookie = `${CODDY_UI_NOTIFY_COOKIE}=on; Path=/; Max-Age=${MAX_AGE_SECONDS}; SameSite=Lax${secure}`;
}

const listeners = new Set<() => void>();

function emit(): void {
  for (const listener of [...listeners]) listener();
}

/** subscribeNotificationState and notificationStateSnapshot drive useSyncExternalStore. */
export function subscribeNotificationState(onChange: () => void): () => void {
  listeners.add(onChange);
  // The permission can change in the browser's own settings while the page is
  // open; the page reads it again when it comes back.
  const recheck = () => onChange();
  if (typeof window !== "undefined") {
    window.addEventListener("focus", recheck);
  }
  return () => {
    listeners.delete(onChange);
    if (typeof window !== "undefined") {
      window.removeEventListener("focus", recheck);
    }
  };
}

export function notificationStateSnapshot(): string {
  return `${readNotifyCookie() ? "on" : "off"}:${notificationSupport()}`;
}

/** notificationsActive: the switch is on and the browser allows them. */
export function notificationsActive(): boolean {
  return readNotifyCookie() && notificationSupport() === "granted";
}

/**
 * enableNotifications runs from the switch's click: it asks the browser when
 * it has not been asked yet, and turns notifications on only when they are
 * allowed. It answers what the browser said.
 */
export async function enableNotifications(): Promise<NotificationSupport> {
  let support = notificationSupport();
  if (support === "default") {
    try {
      const answer = await Notification.requestPermission();
      support =
        answer === "granted" || answer === "denied" ? answer : "default";
    } catch {
      support = notificationSupport();
    }
  }
  writeNotifyCookie(support === "granted");
  emit();
  return support;
}

export function disableNotifications(): void {
  writeNotifyCookie(false);
  emit();
}

export type AttentionNotice = {
  kind: AttentionKind;
  sessionId: string;
  /**
   * What makes this occurrence one: every tab that hears the same event builds
   * the same key, so the notice is shown once (a turn's start time, a prompt's
   * id). A later occurrence of the same kind gets a key of its own.
   */
  key: string;
  title: string;
  body: string;
};

/** sessionAddress is where a new window opens a chat. */
export function sessionAddress(sessionId: string): string {
  const origin =
    typeof window !== "undefined" ? window.location.origin : "http://localhost";
  return `${origin}/#/s/${encodeURIComponent(sessionId)}`;
}

/** noticeTag names one occurrence in one environment, the same in every tab. */
export function noticeTag(notice: AttentionNotice, env: string): string {
  return `coddy:${env}:${notice.sessionId}:${notice.kind}:${notice.key}`;
}

/**
 * noticeSoundKey names one audible occurrence in one environment. Terminal
 * turn outcomes (turn_finished and turn_failed) for the same environment,
 * session and timestamp share one audio claim while keeping their visible OS
 * tags distinct.
 */
export function noticeSoundKey(notice: AttentionNotice, env: string): string {
  const kind =
    notice.kind === "turn_finished" || notice.kind === "turn_failed"
      ? "turn_ended"
      : notice.kind;
  return `coddy:${env}:${notice.sessionId}:${kind}:${notice.key}`;
}

function showBrowserNotification(
  title: string,
  options: NotificationOptions,
): Notification {
  try {
    return new Notification(title, options);
  } catch (error) {
    if (options.silent && error instanceof TypeError) {
      const { silent: _ignored, ...fallback } = options;
      return new Notification(title, fallback);
    }
    throw error;
  }
}

/**
 * notifyAttention delivers visual notifications and/or notification sounds
 * independently when the person is not looking at this page. It answers
 * whether at least one channel was handed on (to the service worker, which
 * enforces cross-tab focus and tag deduplication, or directly on the page).
 */
export function notifyAttention(notice: AttentionNotice): boolean {
  const visual = notificationsActive();
  const sound = notificationSoundsActive();
  if ((!visual && !sound) || pageHasAttention()) {
    return false;
  }
  const env = envStorageSuffix();
  const tag = noticeTag(notice, env);
  const soundKey = sound ? noticeSoundKey(notice, env) : "";
  const eventGeneration = sound ? currentNotificationEventGeneration() : 0;
  const issuedAt = sound ? nextNotificationActionTime() : 0;
  const lang =
    typeof document !== "undefined" ? document.documentElement.lang : "";
  const worker = activeServiceWorker();
  if (worker) {
    if (visual) {
      try {
        worker.postMessage({
          type: SW_NOTIFY,
          title: notice.title,
          body: notice.body,
          tag,
          sessionId: notice.sessionId,
          env,
          url: sessionAddress(notice.sessionId),
          lang,
          ...(sound
            ? {
                kind: notice.kind,
                sound: true,
                soundKey,
                eventGeneration,
                issuedAt,
              }
            : {}),
        });
        dispatchAttention();
        return true;
      } catch {
        return false;
      }
    }
    try {
      worker.postMessage({
        type: SW_NOTIFY_SOUND,
        kind: notice.kind,
        tag,
        soundKey,
        env,
        eventGeneration,
        issuedAt,
      });
      return true;
    } catch {
      return false;
    }
  }
  let visualDispatched = false;
  if (visual) {
    try {
      const shown = showBrowserNotification(notice.title, {
        body: notice.body,
        tag,
        icon: "/icon-192.png",
        ...(lang ? { lang } : {}),
        ...(sound ? { silent: true } : {}),
      });
      shown.onclick = () => {
        try {
          window.focus();
        } catch {
          /* a browser may refuse */
        }
        emitOpen(notice.sessionId, env);
        shown.close();
      };
      dispatchAttention();
      visualDispatched = true;
    } catch {
      // Chrome on Android constructs no notification without a service worker.
    }
  }
  let soundDispatched = false;
  if (sound && claimRecentLocalSound(soundKey)) {
    soundDispatched = true;
    try {
      void playNotificationSound(notice.kind, {
        source: "event",
        eventGeneration,
        issuedAt,
      }).catch(() => {});
    } catch {
      /* never let audio failure affect visual delivery */
    }
  }
  return visualDispatched || soundDispatched;
}

const openListeners = new Set<(sessionId: string) => void>();

/**
 * onNotificationOpen subscribes to clicks on a notice of this environment:
 * the listener opens the chat. A notice of another environment only brings
 * the window forward.
 */
export function onNotificationOpen(
  listener: (sessionId: string) => void,
): () => void {
  openListeners.add(listener);
  return () => openListeners.delete(listener);
}

/** emitOpen hands a click on to the listeners when it names this environment. */
export function emitOpen(sessionId: string, env: string): void {
  if (!sessionId || env !== envStorageSuffix()) {
    return;
  }
  for (const listener of [...openListeners]) listener(sessionId);
}

export type FocusCheckWorker = Pick<ServiceWorker, "postMessage">;

export type EmitPlaySoundOptions = {
  eventGeneration?: unknown;
  issuedAt?: unknown;
  interruptEpoch?: unknown;
  worker?: FocusCheckWorker | null;
};

function isValidEventGeneration(value: unknown): value is number {
  return typeof value === "number" && Number.isSafeInteger(value) && value >= 0;
}

function isValidActionTime(value: unknown): value is number {
  return typeof value === "number" && Number.isFinite(value) && value > 0;
}

function confirmBackgroundWithWorker(
  worker: FocusCheckWorker | null,
  issuedAt?: number,
  interruptEpoch?: number,
): Promise<boolean> {
  if (!worker || typeof MessageChannel !== "function") {
    return Promise.resolve(false);
  }
  return new Promise<boolean>((resolve) => {
    let channel: MessageChannel;
    try {
      channel = new MessageChannel();
    } catch {
      resolve(false);
      return;
    }
    let settled = false;
    let timer: ReturnType<typeof setTimeout> | undefined;
    const finish = (allowed: boolean) => {
      if (settled) return;
      settled = true;
      if (timer !== undefined) clearTimeout(timer);
      channel.port1.onmessage = null;
      channel.port1.onmessageerror = null;
      try {
        channel.port1.close();
      } catch {
        /* ignore */
      }
      resolve(allowed);
    };
    channel.port1.onmessage = (event: MessageEvent) => {
      const data = event.data as { focused?: unknown } | null | undefined;
      finish(Boolean(data && data.focused === false));
    };
    channel.port1.onmessageerror = () => finish(false);
    timer = setTimeout(() => finish(false), FOCUS_CHECK_TIMEOUT_MS);
    const payload: Record<string, unknown> = { type: SW_CHECK_FOCUS };
    if (issuedAt !== undefined) payload.issuedAt = issuedAt;
    if (interruptEpoch !== undefined) payload.interruptEpoch = interruptEpoch;
    try {
      worker.postMessage(payload, [channel.port2]);
    } catch {
      try {
        channel.port2.close();
      } catch {
        /* ignore */
      }
      finish(false);
    }
  });
}

/** emitPlaySound plays a worker-authorized cue for this environment only. */
export function emitPlaySound(
  kind: unknown,
  env: string,
  options: EmitPlaySoundOptions = {},
): Promise<boolean> {
  if (
    !isAttentionKind(kind) ||
    env !== envStorageSuffix() ||
    !isValidEventGeneration(options.eventGeneration)
  ) {
    return Promise.resolve(false);
  }
  let issuedAt: number | undefined;
  if (options.issuedAt !== undefined) {
    if (!isValidActionTime(options.issuedAt)) {
      return Promise.resolve(false);
    }
    issuedAt = options.issuedAt;
  }
  let interruptEpoch: number | undefined;
  if (options.interruptEpoch !== undefined) {
    if (!isValidEventGeneration(options.interruptEpoch)) {
      return Promise.resolve(false);
    }
    interruptEpoch = options.interruptEpoch;
  }
  const targetWorker =
    options.worker === undefined ? activeServiceWorker() : options.worker;
  if (!targetWorker) {
    return Promise.resolve(false);
  }
  try {
    return playNotificationSound(kind, {
      source: "event",
      eventGeneration: options.eventGeneration,
      ...(issuedAt !== undefined ? { issuedAt } : {}),
      beforeStart: () =>
        confirmBackgroundWithWorker(targetWorker, issuedAt, interruptEpoch),
    }).catch(() => false);
  } catch {
    return Promise.resolve(false);
  }
}
