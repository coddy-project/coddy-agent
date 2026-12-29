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
  resetLocalNotificationSoundsForTests,
  type FocusCheckWorker,
} from "./notifications";
import {
  SW_SOUND_INTERRUPT,
  activeRegistrationWorker,
  beginNotificationSoundWorkerDiscovery,
  finishNotificationSoundWorkerDiscovery,
  handleNotificationSoundInterrupt,
  syncNotificationSoundsWithWorker,
  usableServiceWorker,
} from "./notificationSounds";

let started = false;
let registrationSeq = 0;
let syncedWorker: FocusCheckWorker | null = null;
let cleanupListeners: (() => void) | null = null;

/** registerServiceWorker runs once per page, after the app has mounted. */
export function registerServiceWorker(): void {
  if (started || typeof window === "undefined") {
    return;
  }
  started = true;
  const seq = ++registrationSeq;
  let container: ServiceWorkerContainer | undefined;
  try {
    if (!window.isSecureContext || !("serviceWorker" in navigator)) {
      return;
    }
    container = navigator.serviceWorker;
  } catch {
    return;
  }
  if (!container || typeof container.register !== "function") {
    return;
  }
  let registrationSettled = false;
  const syncWithWorker = (worker: FocusCheckWorker | null | undefined) => {
    const target = usableServiceWorker(worker);
    if (seq !== registrationSeq || !target || target === syncedWorker) {
      return;
    }
    if (syncNotificationSoundsWithWorker(target)) {
      syncedWorker = target;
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
          issuedAt?: unknown;
          interruptEpoch?: unknown;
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
      const worker = activeServiceWorker();
      if (worker && (!msgEvent.source || msgEvent.source === worker)) {
        void emitPlaySound(data.kind, env, {
          eventGeneration: data.eventGeneration,
          issuedAt: data.issuedAt,
          interruptEpoch: data.interruptEpoch,
          worker,
        });
      }
      return;
    }
    if (data.type === SW_SOUND_INTERRUPT) {
      const worker = activeServiceWorker();
      if (worker && msgEvent.source === worker) {
        handleNotificationSoundInterrupt(data, worker);
      }
    }
  };
  const onControllerChange = () => {
    syncWithWorker(activeServiceWorker());
  };
  try {
    container.addEventListener("message", onMessage);
    container.addEventListener("controllerchange", onControllerChange);
  } catch {
    return;
  }
  cleanupListeners = () => {
    try {
      container.removeEventListener?.("message", onMessage);
      container.removeEventListener?.("controllerchange", onControllerChange);
    } catch {
      /* ignore */
    }
    cleanupListeners = null;
  };
  const current = activeServiceWorker();
  if (current) {
    syncWithWorker(current);
  } else {
    beginNotificationSoundWorkerDiscovery();
  }
  let registration: Promise<ServiceWorkerRegistration>;
  try {
    registration = container.register("/sw.js", { scope: "/" });
  } catch {
    registrationSettled = true;
    finishNotificationSoundWorkerDiscovery();
    return;
  }
  if (!current && typeof container.getRegistration === "function") {
    try {
      Promise.resolve(container.getRegistration("/"))
        .then((reg) => {
          if (
            seq !== registrationSeq ||
            registrationSettled ||
            activeServiceWorker() ||
            !activeRegistrationWorker(reg)
          ) {
            return;
          }
          adoptServiceWorker(reg ?? null);
          const target = activeServiceWorker();
          if (target) {
            syncWithWorker(target);
          }
        })
        .catch(() => {});
    } catch {
      /* ignore restricted getRegistration implementations */
    }
  }
  Promise.resolve(registration)
    .then((reg) => {
      if (seq !== registrationSeq) {
        return;
      }
      registrationSettled = true;
      adoptServiceWorker(reg ?? null);
      const target = activeServiceWorker();
      if (target) {
        syncWithWorker(target);
      } else {
        syncedWorker = null;
        finishNotificationSoundWorkerDiscovery();
      }
    })
    .catch(() => {
      if (seq !== registrationSeq) {
        return;
      }
      registrationSettled = true;
      if (!activeServiceWorker()) {
        finishNotificationSoundWorkerDiscovery();
      }
    });
}

/** resetServiceWorkerForTests forgets the registration between tests. */
export function resetServiceWorkerForTests(): void {
  registrationSeq++;
  cleanupListeners?.();
  syncedWorker = null;
  adoptServiceWorker(null);
  finishNotificationSoundWorkerDiscovery();
  resetLocalNotificationSoundsForTests();
  started = false;
}
