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

let started = false;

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
  if (!window.isSecureContext || !("serviceWorker" in navigator)) {
    return;
  }
  const container = navigator.serviceWorker;
  container.addEventListener("message", (event: MessageEvent) => {
    const data = event.data as
      | {
          type?: unknown;
          sessionId?: unknown;
          kind?: unknown;
          env?: unknown;
          checkFocus?: unknown;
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
        checkFocus: data.checkFocus === true,
        worker: messageSourceWorker(event.source, container.controller),
      });
    }
  });
  container
    .register("/sw.js", { scope: "/" })
    .then((reg) => adoptServiceWorker(reg))
    .catch(() => {
      /* the page notifies by itself */
    });
}

/** resetServiceWorkerForTests forgets the registration between tests. */
export function resetServiceWorkerForTests(): void {
  adoptServiceWorker(null);
  started = false;
}
