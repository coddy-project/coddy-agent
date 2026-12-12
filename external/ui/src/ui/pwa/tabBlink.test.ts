import { afterEach, beforeEach, describe, expect, test, vi } from "vitest";
import {
  ALERT_FAVICON_HREF,
  CODDY_UI_TAB_BLINK_COOKIE,
  NORMAL_FAVICON_HREF,
  TAB_BLINK_MS,
  disableTabBlink,
  enableTabBlink,
  readTabBlinkCookie,
  resetTabBlinkForTests,
  setTabBlinkViewedSession,
  startTabBlink,
  stopTabBlinkFor,
  tabBlinkActiveFor,
} from "./tabBlink";
import { restorePageAttention, setPageAttention } from "./notifications.fakes";

function installFavicon(): HTMLLinkElement {
  document.head
    .querySelectorAll('link[rel="icon"]')
    .forEach((link) => link.remove());
  const link = document.createElement("link");
  link.rel = "icon";
  link.type = "image/svg+xml";
  link.href = NORMAL_FAVICON_HREF;
  document.head.appendChild(link);
  return link;
}

let link: HTMLLinkElement;

beforeEach(() => {
  vi.useFakeTimers();
  resetTabBlinkForTests();
  document.cookie = `${CODDY_UI_TAB_BLINK_COOKIE}=; Path=/; Max-Age=0`;
  link = installFavicon();
  setPageAttention(false);
  history.replaceState(null, "", "/");
});

afterEach(() => {
  disableTabBlink();
  vi.useRealTimers();
  vi.unstubAllGlobals();
  restorePageAttention();
  document.cookie = `${CODDY_UI_TAB_BLINK_COOKIE}=; Path=/; Max-Age=0`;
});

describe("the tab icon blink", () => {
  test("names the exact icons and period the tab strip shows", () => {
    expect(NORMAL_FAVICON_HREF).toBe("/coddy-favicon.svg");
    expect(ALERT_FAVICON_HREF).toBe("/coddy-favicon-alert.svg");
    expect(TAB_BLINK_MS).toBe(1000);
  });

  test("blinks for a finished turn and stops on the chat", () => {
    enableTabBlink();
    expect(readTabBlinkCookie()).toBe(true);
    expect(startTabBlink("sess_a")).toBe(true);
    expect(link.getAttribute("href")).toBe(ALERT_FAVICON_HREF);

    vi.advanceTimersByTime(TAB_BLINK_MS);
    expect(link.getAttribute("href")).toBe(NORMAL_FAVICON_HREF);
    vi.advanceTimersByTime(TAB_BLINK_MS);
    expect(link.getAttribute("href")).toBe(ALERT_FAVICON_HREF);

    setTabBlinkViewedSession("sess_a");
    expect(link.getAttribute("href")).toBe(NORMAL_FAVICON_HREF);
    vi.advanceTimersByTime(2 * TAB_BLINK_MS);
    expect(link.getAttribute("href")).toBe(NORMAL_FAVICON_HREF);
  });

  test("stays quiet while its switch is off", () => {
    expect(readTabBlinkCookie()).toBe(false);
    expect(startTabBlink("sess_a")).toBe(false);
    expect(link.getAttribute("href")).toBe(NORMAL_FAVICON_HREF);
    vi.advanceTimersByTime(2 * TAB_BLINK_MS);
    expect(link.getAttribute("href")).toBe(NORMAL_FAVICON_HREF);
  });

  test("stops when the chat opens in this tab", () => {
    enableTabBlink();
    expect(startTabBlink("sess_a")).toBe(true);
    expect(link.getAttribute("href")).toBe(ALERT_FAVICON_HREF);

    history.replaceState(null, "", "/#/s/sess_a");
    window.dispatchEvent(new HashChangeEvent("hashchange"));
    expect(link.getAttribute("href")).toBe(NORMAL_FAVICON_HREF);
    vi.advanceTimersByTime(2 * TAB_BLINK_MS);
    expect(link.getAttribute("href")).toBe(NORMAL_FAVICON_HREF);
  });

  test("stays quiet for the chat being looked at", () => {
    enableTabBlink();
    setTabBlinkViewedSession("sess_a");
    setPageAttention(true);
    expect(startTabBlink("sess_a")).toBe(false);
    expect(link.getAttribute("href")).toBe(NORMAL_FAVICON_HREF);
    vi.advanceTimersByTime(2 * TAB_BLINK_MS);
    expect(link.getAttribute("href")).toBe(NORMAL_FAVICON_HREF);
  });

  test("stops when the person comes back to the tab", () => {
    enableTabBlink();
    setTabBlinkViewedSession("sess_a");
    expect(startTabBlink("sess_a")).toBe(true);
    expect(link.getAttribute("href")).toBe(ALERT_FAVICON_HREF);

    setPageAttention(true);
    document.dispatchEvent(new Event("visibilitychange"));
    expect(link.getAttribute("href")).toBe(NORMAL_FAVICON_HREF);
    vi.advanceTimersByTime(2 * TAB_BLINK_MS);
    expect(link.getAttribute("href")).toBe(NORMAL_FAVICON_HREF);
  });

  test("disabling mid-blink restores the normal icon", () => {
    enableTabBlink();
    expect(startTabBlink("sess_a")).toBe(true);
    expect(link.getAttribute("href")).toBe(ALERT_FAVICON_HREF);

    disableTabBlink();
    expect(link.getAttribute("href")).toBe(NORMAL_FAVICON_HREF);
    vi.advanceTimersByTime(2 * TAB_BLINK_MS);
    expect(link.getAttribute("href")).toBe(NORMAL_FAVICON_HREF);
  });

  test("stops when the switch goes off in another tab", () => {
    enableTabBlink();
    expect(startTabBlink("sess_a")).toBe(true);
    expect(link.getAttribute("href")).toBe(ALERT_FAVICON_HREF);

    // Another tab of this browser turned the switch off (same cookie).
    document.cookie = `${CODDY_UI_TAB_BLINK_COOKIE}=; Path=/; Max-Age=0`;
    vi.advanceTimersByTime(TAB_BLINK_MS);
    expect(link.getAttribute("href")).toBe(NORMAL_FAVICON_HREF);
    vi.advanceTimersByTime(2 * TAB_BLINK_MS);
    expect(link.getAttribute("href")).toBe(NORMAL_FAVICON_HREF);
  });

  test("a second chat takes over and each stops on its own", () => {
    enableTabBlink();
    expect(startTabBlink("sess_a")).toBe(true);
    expect(startTabBlink("sess_b")).toBe(true);
    expect(tabBlinkActiveFor("sess_a")).toBe(true);
    expect(tabBlinkActiveFor("sess_b")).toBe(true);
    // The newest notice paints the alert icon at once.
    expect(link.getAttribute("href")).toBe(ALERT_FAVICON_HREF);

    // Opening the first chat stops only its own blink; the second keeps going.
    setTabBlinkViewedSession("sess_a");
    expect(tabBlinkActiveFor("sess_a")).toBe(false);
    expect(tabBlinkActiveFor("sess_b")).toBe(true);
    vi.advanceTimersByTime(TAB_BLINK_MS);
    expect(link.getAttribute("href")).toBe(NORMAL_FAVICON_HREF);
    vi.advanceTimersByTime(TAB_BLINK_MS);
    expect(link.getAttribute("href")).toBe(ALERT_FAVICON_HREF);

    stopTabBlinkFor("sess_b");
    expect(link.getAttribute("href")).toBe(NORMAL_FAVICON_HREF);
    vi.advanceTimersByTime(2 * TAB_BLINK_MS);
    expect(link.getAttribute("href")).toBe(NORMAL_FAVICON_HREF);
  });

  test("creates the svg favicon link when the page has none", () => {
    link.remove();
    enableTabBlink();
    expect(startTabBlink("sess_a")).toBe(true);
    const created = document.querySelector<HTMLLinkElement>(
      'link[rel="icon"][type="image/svg+xml"]',
    );
    expect(created).not.toBeNull();
    expect(created!.getAttribute("href")).toBe(ALERT_FAVICON_HREF);
  });

  test("stands still under reduced motion", () => {
    vi.stubGlobal(
      "matchMedia",
      vi.fn((query: string) => ({
        matches: query.includes("reduce"),
        media: query,
        onchange: null,
        addListener: vi.fn(),
        removeListener: vi.fn(),
        addEventListener: vi.fn(),
        removeEventListener: vi.fn(),
        dispatchEvent: vi.fn(),
      })),
    );
    enableTabBlink();
    expect(startTabBlink("sess_a")).toBe(true);
    expect(link.getAttribute("href")).toBe(ALERT_FAVICON_HREF);
    vi.advanceTimersByTime(3 * TAB_BLINK_MS);
    expect(link.getAttribute("href")).toBe(ALERT_FAVICON_HREF);
  });
});
