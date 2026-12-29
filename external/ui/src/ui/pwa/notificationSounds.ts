import { telegramLaunch } from "../telegram/launch";
import { installAttentionSound } from "./attentionState";

const PREFERENCE_KEY = "coddy_ui_notify_sounds";
const listeners = new Set<() => void>();
const gestures = ["pointerdown", "pointerup", "touchend", "keydown", "click"];
let audio: AudioContext | undefined;
let preference: boolean | undefined;
let syncGestures: (() => void) | undefined;

export function readNotificationSoundsPreference(): boolean {
  if (preference === undefined) {
    try {
      preference = localStorage.getItem(PREFERENCE_KEY) === "on";
    } catch {
      preference = false;
    }
  }
  return preference;
}

export function subscribeNotificationSoundsState(
  onChange: () => void,
): () => void {
  listeners.add(onChange);
  return () => listeners.delete(onChange);
}

function notifyChange(): void {
  for (const listener of listeners) listener();
}

export function setNotificationSounds(on: boolean): void {
  preference = on;
  try {
    if (on) localStorage.setItem(PREFERENCE_KEY, "on");
    else localStorage.removeItem(PREFERENCE_KEY);
  } catch {
    // The preference still works in this page when storage is blocked.
  }
  if (on) void activateAudio();
  else closeAudio();
  syncGestures?.();
  notifyChange();
}

function enabled(): boolean {
  return !telegramLaunch() && readNotificationSoundsPreference();
}

function audioConstructor(): typeof AudioContext | undefined {
  return (
    window.AudioContext ??
    (window as Window & { webkitAudioContext?: typeof AudioContext })
      .webkitAudioContext
  );
}

async function activateAudio(): Promise<AudioContext | undefined> {
  if (!enabled()) return;
  try {
    const Audio = audioConstructor();
    if (!Audio) return;
    if (!audio) {
      audio = new Audio();
      audio.addEventListener("statechange", () => syncGestures?.());
    }
    const current = audio;
    if (current.state !== "running") await current.resume();
    if (current === audio && current.state === "running" && enabled()) {
      return current;
    }
  } catch {
    // Web Audio can be unsupported or blocked by the browser's autoplay policy.
  } finally {
    syncGestures?.();
  }
}

function closeAudio(): void {
  const current = audio;
  audio = undefined;
  void current?.close().catch(() => {});
}

export function installNotificationAudioActivation(): () => void {
  const activate = () => void activateAudio();
  let listening = false;
  const listen = (on: boolean) => {
    if (on === listening) return;
    listening = on;
    for (const gesture of gestures) {
      if (on)
        window.addEventListener(gesture, activate, {
          capture: true,
          passive: true,
        });
      else window.removeEventListener(gesture, activate, true);
    }
  };
  const sync = () =>
    listen(enabled() && audio?.state !== "running" && !!audioConstructor());
  const storageChanged = (event: StorageEvent) => {
    if (event.key !== PREFERENCE_KEY && event.key !== null) return;
    preference = event.key === PREFERENCE_KEY && event.newValue === "on";
    if (!enabled()) closeAudio();
    sync();
    notifyChange();
  };
  syncGestures = sync;
  sync();
  window.addEventListener("storage", storageChanged);
  const stopAttention = installAttentionSound(
    () => audio?.state === "running" && enabled(),
    () => void playNotificationSound(),
  );
  return () => {
    syncGestures = undefined;
    listen(false);
    window.removeEventListener("storage", storageChanged);
    stopAttention();
    closeAudio();
  };
}

export async function playNotificationSound(): Promise<boolean> {
  if (!enabled()) return false;
  const context = audio?.state === "running" ? audio : await activateAudio();
  if (!context) return false;
  try {
    const now = context.currentTime;
    for (const [frequency, delay, duration, volume] of [
      [520, 0, 0.08, 0.12],
      [760, 0.09, 0.13, 0.14],
    ] as const) {
      const start = now + delay;
      const end = start + duration;
      const tone = context.createOscillator();
      const envelope = context.createGain();
      tone.type = "sine";
      tone.frequency.setValueAtTime(frequency, start);
      envelope.gain.setValueAtTime(0.0001, start);
      envelope.gain.linearRampToValueAtTime(volume, start + 0.01);
      envelope.gain.exponentialRampToValueAtTime(0.0001, end);
      tone.connect(envelope);
      envelope.connect(context.destination);
      tone.addEventListener("ended", () => {
        tone.disconnect();
        envelope.disconnect();
      });
      tone.start(start);
      tone.stop(end + 0.01);
    }
    return true;
  } catch {
    return false;
  }
}
