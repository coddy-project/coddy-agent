export const SW_SOUND_REQUEST = "coddy-sound-request";
export const SW_PLAY_SOUND = "coddy-play-sound";
const SW_ATTENTION_RETURN = "coddy-attention-return";
const AWAY_SOUND_KEY = "coddy_ui_notify_sounds_played";

let registration: ServiceWorkerRegistration | null = null;
let returnPending = false;

export function adoptServiceWorker(
  reg: ServiceWorkerRegistration | null,
): void {
  registration = reg;
  flushReturn(activeServiceWorker());
}

export function activeServiceWorker(): ServiceWorker | null {
  return registration?.active ?? null;
}

function postSoundMessage(worker: ServiceWorker, type: string): boolean {
  try {
    worker.postMessage({ type });
    return true;
  } catch {
    // The active worker may have become redundant while the page was open.
    return false;
  }
}

function flushReturn(worker: ServiceWorker | null): void {
  if (returnPending && worker) {
    returnPending = !postSoundMessage(worker, SW_ATTENTION_RETURN);
  }
}

export function pageHasAttention(): boolean {
  return (
    typeof document !== "undefined" &&
    document.visibilityState === "visible" &&
    document.hasFocus()
  );
}

let ready: (() => boolean) | undefined;
let play: (() => void) | undefined;
let played = false;

export function installAttentionSound(
  canPlay: () => boolean,
  playCue: () => void,
): () => void {
  ready = canPlay;
  play = playCue;
  const returned = () => {
    if (!pageHasAttention()) return;
    played = false;
    try {
      localStorage.removeItem(AWAY_SOUND_KEY);
    } catch {
      // Storage is optional; the page and worker can still arbitrate in memory.
    }
    returnPending = true;
    flushReturn(activeServiceWorker());
  };
  window.addEventListener("focus", returned);
  document.addEventListener("visibilitychange", returned);
  returned();
  return () => {
    ready = play = undefined;
    returnPending = false;
    window.removeEventListener("focus", returned);
    document.removeEventListener("visibilitychange", returned);
  };
}

export function requestAttentionSound(): boolean {
  if (!ready?.()) return false;
  const worker = activeServiceWorker();
  if (worker) {
    flushReturn(worker);
    if (postSoundMessage(worker, SW_SOUND_REQUEST)) return true;
  }
  playAwaySound();
  return true;
}

export function playAwaySound(): void {
  if (pageHasAttention() || !ready?.()) return;
  // The worker elects one tab; storage keeps the latch across worker restarts
  // and is a best-effort shared latch when no service worker is available.
  try {
    if (localStorage.getItem(AWAY_SOUND_KEY)) return;
    localStorage.setItem(AWAY_SOUND_KEY, "1");
  } catch {
    if (played) return;
  }
  played = true;
  play?.();
}
