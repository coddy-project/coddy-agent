import { afterEach, beforeEach, describe, expect, test, vi } from "vitest";
import {
  ALERT_FAVICON_HREF,
  CODDY_UI_TAB_BLINK_COOKIE,
  NORMAL_FAVICON_HREF,
  TAB_BLINK_MS,
  disableTabBlink,
  enableTabBlink,
  readTabBlinkCookie,
  setTabBlinkViewedSession,
  startTabBlink,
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
