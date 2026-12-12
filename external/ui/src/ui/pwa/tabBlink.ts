/**
 * Blinking tab icon of the web UI (issue #834): while a chat this tab follows
 * waits for its person - a turn ended, a permission or a question is pending -
 * and the person is not looking at that chat, the tab's favicon alternates
 * between the Coddy mark and the same mark with a red alert badge, so the tab
 * strip itself says something is waiting.
 *
 * Off until the person turns it on in Settings → Appearance, beside the system
 * notifications switch. Unlike that switch it asks the browser for nothing: no
 * permission, no secure page. The choice is the cookie `coddy_ui_tab_blink`,
 * client-side like the theme. Blinking stops when the chat is opened in this
 * tab or the switch goes off (checked on every tick, so turning it off in
 * another tab stops this one too); under reduced motion the alert icon stands
 * instead of blinking, and a later OS change re-evaluates a pending chat.
 *
 * The tracker (attentionTracker.ts) decides which events deserve it,
 * notifications.ts shows system notices for the same events independently.
 *
 * Contract: DESIGN.md, "Installable app and notifications".
 */
import { pageHasAttention } from "./notifications";

export const CODDY_UI_TAB_BLINK_COOKIE = "coddy_ui_tab_blink";

/** How long each icon of the blink stands. */
export const TAB_BLINK_MS = 1000;

export const NORMAL_FAVICON_HREF = "/coddy-favicon.svg";
export const ALERT_FAVICON_HREF = "/coddy-favicon-alert.svg";

const MAX_AGE_SECONDS = 365 * 24 * 60 * 60;

export function readTabBlinkCookie(): boolean {
  if (typeof document === "undefined") {
    return false;
  }
  for (const part of document.cookie.split(";")) {
    const s = part.trim();
    if (s.startsWith(`${CODDY_UI_TAB_BLINK_COOKIE}=`)) {
      return s.slice(CODDY_UI_TAB_BLINK_COOKIE.length + 1).trim() === "on";
    }
  }
  return false;
}

function writeTabBlinkCookie(on: boolean): void {
  if (typeof document === "undefined") {
    return;
  }
  if (!on) {
    document.cookie = `${CODDY_UI_TAB_BLINK_COOKIE}=; Path=/; Max-Age=0; SameSite=Lax`;
    return;
  }
  const secure =
    typeof window !== "undefined" && window.location.protocol === "https:"
      ? "; Secure"
      : "";
  document.cookie = `${CODDY_UI_TAB_BLINK_COOKIE}=on; Path=/; Max-Age=${MAX_AGE_SECONDS}; SameSite=Lax${secure}`;
}

/** tabBlinkActive: the switch is on in this browser. No permission is involved. */
export function tabBlinkActive(): boolean {
  return readTabBlinkCookie();
}

const listeners = new Set<() => void>();

function emit(): void {
  for (const listener of [...listeners]) listener();
}

/** subscribeTabBlinkState and tabBlinkStateSnapshot drive useSyncExternalStore. */
export function subscribeTabBlinkState(onChange: () => void): () => void {
  listeners.add(onChange);
  // The choice can change in another tab of this browser while the page is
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

export function tabBlinkStateSnapshot(): string {
  return readTabBlinkCookie() ? "on" : "off";
}

/** enableTabBlink turns the blinking on in this browser. */
export function enableTabBlink(): void {
  writeTabBlinkCookie(true);
  emit();
}

/** disableTabBlink turns the blinking off and restores the tab's normal icon. */
export function disableTabBlink(): void {
  writeTabBlinkCookie(false);
  stopTabBlink();
  emit();
}

let timer: ReturnType<typeof setInterval> | null = null;
const pendingSessionIds = new Set<string>();
let viewedSessionId = "";
let alertShown = false;
let listening = false;
let motionQuery: MediaQueryList | null = null;

function faviconLink(): HTMLLinkElement | null {
  if (typeof document === "undefined") {
    return null;
  }
  return document.querySelector<HTMLLinkElement>(
    'link[rel="icon"][type="image/svg+xml"]',
  );
}

function ensureFaviconLink(): HTMLLinkElement | null {
  const existing = faviconLink();
  if (existing || typeof document === "undefined" || !document.head) {
    return existing;
  }
  const link = document.createElement("link");
  link.rel = "icon";
  link.type = "image/svg+xml";
  link.href = NORMAL_FAVICON_HREF;
  document.head.appendChild(link);
  return link;
}

function prefersReducedMotion(): boolean {
  return (
    typeof window !== "undefined" &&
    typeof window.matchMedia === "function" &&
    window.matchMedia("(prefers-reduced-motion: reduce)").matches
  );
}

function paint(): void {
  if (pendingSessionIds.size === 0) {
    return;
  }
  if (!tabBlinkActive()) {
    stopTabBlink();
    return;
  }
  const link = ensureFaviconLink();
  if (!link) {
    return;
  }
  alertShown = !alertShown;
  link.href = alertShown ? ALERT_FAVICON_HREF : NORMAL_FAVICON_HREF;
}

function stopTimer(): void {
  if (timer !== null) {
    clearInterval(timer);
    timer = null;
  }
}

function startTimer(): void {
  if (timer === null && pendingSessionIds.size > 0) {
    timer = setInterval(paint, TAB_BLINK_MS);
  }
}

/** stopTabBlink ends any blinking and puts the normal icon back on the tab. */
export function stopTabBlink(): void {
  stopTimer();
  pendingSessionIds.clear();
  alertShown = false;
  const link = faviconLink();
  if (link) {
    link.href = NORMAL_FAVICON_HREF;
  }
}

/** stopTabBlinkFor ends the blink for one chat; other waiting chats keep blinking. */
export function stopTabBlinkFor(sessionId: string): void {
  const sid = sessionId.trim();
  if (!sid || !pendingSessionIds.delete(sid)) {
    return;
  }
  if (pendingSessionIds.size === 0) {
    stopTabBlink();
  }
}

/** tabBlinkActiveFor: the tab icon is blinking (or standing alert) for this chat. */
export function tabBlinkActiveFor(sessionId: string): boolean {
  const sid = sessionId.trim();
  return sid !== "" && pendingSessionIds.has(sid);
}

function onAttentionBack(): void {
  if (!tabBlinkActive()) {
    stopTabBlink();
    return;
  }
  if (tabBlinkActiveFor(viewedSessionId) && pageHasAttention()) {
    stopTabBlinkFor(viewedSessionId);
  }
}

function viewedSessionIdFromHash(): string {
  if (typeof window === "undefined") {
    return "";
  }
  const match = window.location.hash.match(/#\/s\/([^/?#]+)/);
  if (!match?.[1]) {
    return "";
  }
  try {
    return decodeURIComponent(match[1]);
  } catch {
    return match[1];
  }
}

function onHashChange(): void {
  viewedSessionId = viewedSessionIdFromHash();
  if (tabBlinkActiveFor(viewedSessionId)) {
    stopTabBlinkFor(viewedSessionId);
  }
}

function onMotionChange(): void {
  if (pendingSessionIds.size === 0) {
    return;
  }
  if (!tabBlinkActive()) {
    stopTabBlink();
    return;
  }
  const link = ensureFaviconLink();
  if (!link) {
    return;
  }
  if (prefersReducedMotion()) {
    stopTimer();
    alertShown = true;
    link.href = ALERT_FAVICON_HREF;
    return;
  }
  if (timer === null) {
    alertShown = false;
    paint();
    startTimer();
  }
}

function ensureListeners(): void {
  if (listening || typeof document === "undefined") {
    return;
  }
  listening = true;
  const fromHash = viewedSessionIdFromHash();
  if (fromHash) {
    viewedSessionId = fromHash;
  }
  document.addEventListener("visibilitychange", onAttentionBack);
  window.addEventListener("focus", onAttentionBack);
  window.addEventListener("hashchange", onHashChange);
  if (
    typeof window !== "undefined" &&
    typeof window.matchMedia === "function"
  ) {
    motionQuery = window.matchMedia("(prefers-reduced-motion: reduce)");
    if (typeof motionQuery.addEventListener === "function") {
      motionQuery.addEventListener("change", onMotionChange);
    } else if (typeof motionQuery.addListener === "function") {
      motionQuery.addListener(onMotionChange);
    }
  }
}

/** disposeTabBlinkListeners removes the page listeners ensureListeners added. */
export function disposeTabBlinkListeners(): void {
  if (!listening) {
    return;
  }
  listening = false;
  document.removeEventListener("visibilitychange", onAttentionBack);
  window.removeEventListener("focus", onAttentionBack);
  window.removeEventListener("hashchange", onHashChange);
  if (motionQuery) {
    if (typeof motionQuery.removeEventListener === "function") {
      motionQuery.removeEventListener("change", onMotionChange);
    } else if (typeof motionQuery.removeListener === "function") {
      motionQuery.removeListener(onMotionChange);
    }
    motionQuery = null;
  }
}

/**
 * resetTabBlinkForTests puts the module state back to a fresh page's: no blink
 * pending, no viewed chat remembered, no listeners attached.
 */
export function resetTabBlinkForTests(): void {
  stopTabBlink();
  viewedSessionId = "";
  disposeTabBlinkListeners();
}

/**
 * setTabBlinkViewedSession remembers the chat on screen: opening it stops its
 * blinking at once (other waiting chats keep blinking), and coming back to the
 * tab stops it too.
 */
export function setTabBlinkViewedSession(sessionId: string): void {
  viewedSessionId = sessionId.trim();
  if (tabBlinkActiveFor(viewedSessionId)) {
    stopTabBlinkFor(viewedSessionId);
  }
}

/**
 * startTabBlink blinks the tab icon for a chat that waits for its person. It
 * answers whether the icon is blinking (or standing alert under reduced
 * motion) for the chat afterwards; a switch that is off blinks nothing.
 */
export function startTabBlink(sessionId: string): boolean {
  const sid = sessionId.trim();
  if (!sid || !tabBlinkActive()) {
    return false;
  }
  ensureListeners();
  if (sid === viewedSessionId && pageHasAttention()) {
    stopTabBlinkFor(sid);
    return tabBlinkActiveFor(sid);
  }
  const link = ensureFaviconLink();
  if (!link) {
    return false;
  }
  const isNew = !pendingSessionIds.has(sid);
  pendingSessionIds.add(sid);
  if (prefersReducedMotion()) {
    stopTimer();
    alertShown = true;
    link.href = ALERT_FAVICON_HREF;
    return true;
  }
  if (timer === null) {
    alertShown = false;
    paint();
    startTimer();
  } else if (isNew) {
    alertShown = false;
    paint();
  }
  return tabBlinkActiveFor(sid);
}
