/**
 * Registers the service worker of public/sw.js, which makes the web UI an
 * installable app and shows its notifications (notifications.ts), and hears
 * the clicks on them.
 *
 * Browsers run a service worker only in a secure context (https, localhost);
 * elsewhere, or where the registration fails, the web UI works as before and
 * the page shows its notifications itself. The worker caches nothing.
 *
 * Contract: DESIGN.md, "Installable app and notifications".
 */
import {
  SW_OPEN,
  SW_PLAY_SOUND,
  activeServiceWorker,
  adoptServiceWorker,
  emitOpen,
  emitPlaySound,
  type FocusCheckWorker,
} from "./notifications";
import {
  SW_SOUND_INTERRUPT,
  handleNotificationSoundInterrupt,
  syncNotificationSoundsWithWorker,
} from "./notificationSounds";

let started = false;
let registrationSeq = 0;
let syncedWorker: FocusCheckWorker | null = null;
let cleanupListeners: (() => void) | null = null;

function messageSourceWorker(
  source: MessageEventSource | null,
  controller: ServiceWorker | null | undefined,
): FocusCheckWorker | null {
  if (
    source &&
    typeof (source as { postMessage?: unknown }).postMessage === "function"
  ) {
    return source as FocusCheckWorker;
  }
  return activeServiceWorker() ?? controller ?? null;
}

/** registerServiceWorker runs once per page, after the app has mounted. */
export function registerServiceWorker(): void {
  if (started || typeof window === "undefined") {
    return;
  }
  started = true;
  const seq = ++registrationSeq;
  if (!window.isSecureContext || !("serviceWorker" in navigator)) {
    return;
  }
  const container = navigator.serviceWorker;
  const syncWithWorker = (worker: FocusCheckWorker | null | undefined) => {
    if (
      seq !== registrationSeq ||
      !worker ||
      typeof worker.postMessage !== "function" ||
      worker === syncedWorker
    ) {
      return;
    }
    if (syncNotificationSoundsWithWorker(worker)) {
      syncedWorker = worker;
    }
  };
  const onMessage = (event: Event) => {
    const msgEvent = event as MessageEvent;
    const data = msgEvent.data as
      | {
          type?: unknown;
          sessionId?: unknown;
          kind?: unknown;
          env?: unknown;
          eventGeneration?: unknown;
        }
      | null
      | undefined;
    if (!data) {
      return;
    }
    const env = typeof data.env === "string" ? data.env : "";
    if (data.type === SW_OPEN) {
      emitOpen(typeof data.sessionId === "string" ? data.sessionId : "", env);
      return;
    }
    if (data.type === SW_PLAY_SOUND) {
      void emitPlaySound(data.kind, env, {
        eventGeneration: data.eventGeneration,
        worker: messageSourceWorker(msgEvent.source, container.controller),
      });
      return;
    }
    if (data.type === SW_SOUND_INTERRUPT) {
      handleNotificationSoundInterrupt(
        data,
        messageSourceWorker(msgEvent.source, container.controller),
      );
    }
  };
  const onControllerChange = () => {
    syncWithWorker(container.controller);
  };
  container.addEventListener("message", onMessage);
  container.addEventListener("controllerchange", onControllerChange);
  cleanupListeners = () => {
    container.removeEventListener?.("message", onMessage);
    container.removeEventListener?.("controllerchange", onControllerChange);
    cleanupListeners = null;
  };
  syncWithWorker(container.controller);
  container
    .register("/sw.js", { scope: "/" })
    .then((reg) => {
      if (seq !== registrationSeq) {
        return;
      }
      adoptServiceWorker(reg);
      syncWithWorker(container.controller ?? reg?.active ?? null);
    })
    .catch(() => {
      /* the page notifies by itself */
    });
}

/** resetServiceWorkerForTests forgets the registration between tests. */
export function resetServiceWorkerForTests(): void {
  registrationSeq++;
  cleanupListeners?.();
  syncedWorker = null;
  adoptServiceWorker(null);
  started = false;
}
