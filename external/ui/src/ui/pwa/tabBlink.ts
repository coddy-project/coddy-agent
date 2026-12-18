import mark from "../../../coddy-favicon.svg?raw";
import { parseAppHash } from "../scheduler/hashRoute";
import { pageHasAttention, type AttentionNotice } from "./notifications";

export const CODDY_UI_TAB_BLINK_COOKIE = "coddy_ui_tab_blink";

export function readTabBlinkCookie(): boolean {
  return (
    typeof document !== "undefined" &&
    document.cookie
      .split(";")
      .some((part) => part.trim() === `${CODDY_UI_TAB_BLINK_COOKIE}=on`)
  );
}

// A message is only an invalidation. Never take a preference or a URL from another tab.
export function subscribeTabBlinkState(onChange: () => void): () => void {
  const channel =
    typeof BroadcastChannel === "function"
      ? new BroadcastChannel(CODDY_UI_TAB_BLINK_COOKIE)
      : null;
  channel?.addEventListener("message", onChange);
  window.addEventListener("focus", onChange);
  window.addEventListener(CODDY_UI_TAB_BLINK_COOKIE, onChange);
  return () => {
    channel?.close();
    window.removeEventListener("focus", onChange);
    window.removeEventListener(CODDY_UI_TAB_BLINK_COOKIE, onChange);
  };
}

export function setTabBlink(on: boolean): void {
  const secure = location.protocol === "https:" ? "; Secure" : "";
  document.cookie = `${CODDY_UI_TAB_BLINK_COOKIE}=${on ? "on" : ""}; Path=/; Max-Age=${on ? 31536000 : 0}; SameSite=Lax${secure}`;
  window.dispatchEvent(new Event(CODDY_UI_TAB_BLINK_COOKIE));
  if (typeof BroadcastChannel === "function") {
    const channel = new BroadcastChannel(CODDY_UI_TAB_BLINK_COOKIE);
    channel.postMessage(null);
    channel.close();
  }
}

// Only fixed artwork enters the SVG. Keep both frames local: a hidden tab can
// revalidate a network favicon on every tick, or freeze on either frame.
function badge(art: string): string {
  return `data:image/svg+xml,${encodeURIComponent(mark.replace("</svg>", `${art}</svg>`))}`;
}
function question(fill: string, ink: string): string {
  return badge(`<circle cx="44" cy="44" r="18" fill="${fill}" stroke="#211932" stroke-width="3"/>
    <path d="M37 39a7 6 0 1 1 11 5q-4 2-4 4" fill="none" stroke="${ink}" stroke-width="5" stroke-linecap="round"/>
    <circle cx="44" cy="55" r="2.6" fill="${ink}"/>`);
}
const done = badge(
  '<circle cx="50" cy="50" r="12" fill="#c4b5fd" stroke="#211932" stroke-width="4"/>',
);
const failed = "/coddy-favicon-alert.svg?v=2";
const bright = question("#ddd6fe", "#271448");
const dim = question("#6d28d9", "#ffffff");

type Pending = { result?: string; input?: boolean; children: Set<string> };
const pending = new Map<string, Pending>();
let link: HTMLLinkElement | undefined;
let motion: MediaQueryList | undefined;
let unsubscribe: (() => void) | undefined;
let timer: number | undefined;

function paint() {
  let href = done;
  for (const chat of pending.values()) {
    if (chat.input || chat.children.size) {
      href = bright;
      break;
    }
    if (chat.result === failed) href = failed;
  }
  const pulse = pending.size && href === bright && !motion?.matches;
  if (!pulse && timer !== undefined) {
    window.clearInterval(timer);
    timer = undefined;
  }
  if (!pending.size) {
    link?.remove();
    link = undefined;
    unsubscribe?.();
    unsubscribe = undefined;
    motion = undefined;
    return;
  }
  if (!link) {
    link = document.createElement("link");
    link.rel = "icon";
    link.type = "image/svg+xml";
    link.setAttribute("sizes", "any");
    link.href = href;
    document.head.append(link);
  } else if (timer === undefined && link.getAttribute("href") !== href) {
    link.href = href;
  }
  if (pulse && timer === undefined) {
    timer = window.setInterval(() => {
      if (link) link.href = link.getAttribute("href") === bright ? dim : bright;
    }, 1000);
  }
}

function recheck() {
  if (!readTabBlinkCookie()) pending.clear();
  else if (pageHasAttention()) {
    const route = parseAppHash();
    if (route.branch === "session") pending.delete(route.sessionId);
  }
  paint();
}

function watch() {
  // Chromium can prefer the ICO even over a later SVG with sizes=any.
  // Leave the original nodes in place, but offer only one icon until reset.
  const originals = document.head.querySelectorAll('link[rel="icon"]');
  originals.forEach((icon) => icon.removeAttribute("rel"));
  const off = subscribeTabBlinkState(recheck);
  document.addEventListener("visibilitychange", recheck);
  window.addEventListener("hashchange", recheck);
  motion = window.matchMedia?.("(prefers-reduced-motion: reduce)");
  motion?.addEventListener?.("change", paint);
  unsubscribe = () => {
    originals.forEach((icon) => icon.setAttribute("rel", "icon"));
    off();
    document.removeEventListener("visibilitychange", recheck);
    window.removeEventListener("hashchange", recheck);
    motion?.removeEventListener?.("change", paint);
  };
}

export function showTabNotice(notice: AttentionNotice, viewed: string) {
  const { sessionId, kind, key } = notice;
  if (!readTabBlinkCookie() || (sessionId === viewed && pageHasAttention()))
    return;
  if (!pending.size) watch();
  const chat: Pending = pending.get(sessionId) ?? { children: new Set() };
  pending.set(sessionId, chat);
  if (kind === "subagent_permission") chat.children.add(key);
  else if (kind === "question" || kind === "permission") chat.input = true;
  else chat.result = kind === "turn_failed" ? failed : done;
  paint();
}

// A parent turn and each detached child settle independently. Clear the
// turn's prompt before the settle delay, not a successor's later request.
export function settleTabPrompt(sessionId: string, childKey?: string) {
  const chat = pending.get(sessionId);
  if (!chat) return;
  if (childKey !== undefined) chat.children.delete(childKey);
  else chat.input = false;
  if (!chat.input && !chat.children.size && !chat.result)
    pending.delete(sessionId);
  paint();
}
