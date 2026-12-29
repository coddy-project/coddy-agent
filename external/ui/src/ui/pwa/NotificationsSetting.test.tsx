import { afterEach, beforeEach, describe, expect, test, vi } from "vitest";
import {
  act,
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
} from "@testing-library/react";
import { NotificationsSetting } from "./NotificationsSetting";
import { AppearanceThemePicker } from "../theme/AppearanceModal";
import { CODDY_UI_NOTIFY_COOKIE, readNotifyCookie } from "./notifications";
import { CODDY_UI_TAB_BLINK_COOKIE, readTabBlinkCookie } from "./tabBlink";
import { readNotificationSoundsPreference } from "./notificationSounds";
import {
  installFakeNotification,
  type FakeNotificationClass,
} from "./notifications.fakes";
import { initLocale } from "../i18n/i18n";
import { telegramLaunch } from "../telegram/launch";

vi.mock("../telegram/launch", () => ({ telegramLaunch: vi.fn(() => null) }));

let Fake: FakeNotificationClass;

beforeEach(() => {
  initLocale("en");
  window.localStorage.clear();
  document.cookie = `${CODDY_UI_NOTIFY_COOKIE}=; Path=/; Max-Age=0`;
  document.cookie = `${CODDY_UI_TAB_BLINK_COOKIE}=; Path=/; Max-Age=0`;
  Fake = installFakeNotification("default");
});

afterEach(() => {
  cleanup();
  window.localStorage.clear();
  vi.unstubAllGlobals();
  vi.mocked(telegramLaunch).mockReturnValue(null);
  document.cookie = `${CODDY_UI_NOTIFY_COOKIE}=; Path=/; Max-Age=0`;
  document.cookie = `${CODDY_UI_TAB_BLINK_COOKIE}=; Path=/; Max-Age=0`;
  initLocale("en");
});

function theSwitch(): HTMLInputElement {
  return screen.getByTestId(
    "appearance-notifications-switch",
  ) as HTMLInputElement;
}

describe("Settings → Appearance → Notifications", () => {
  test("stands under the language picker", () => {
    render(<AppearanceThemePicker />);
    const language = screen.getByTestId("appearance-language-picker");
    const notifications = screen.getByTestId("appearance-notifications");
    expect(
      language.compareDocumentPosition(notifications) &
        Node.DOCUMENT_POSITION_FOLLOWING,
    ).toBeTruthy();
    expect(screen.getByText("Notifications")).toBeInTheDocument();
  });

  test("turning the switch on asks the browser and stays on when allowed", async () => {
    Fake.requestPermission.mockImplementation(async () => {
      Fake.permission = "granted";
      return "granted";
    });
    render(<NotificationsSetting />);
    expect(theSwitch()).not.toBeChecked();
    expect(theSwitch()).toBeEnabled();

    await act(async () => {
      fireEvent.click(theSwitch());
    });
    await waitFor(() => expect(theSwitch()).toBeChecked());
    expect(Fake.requestPermission).toHaveBeenCalledTimes(1);
    expect(readNotifyCookie()).toBe(true);

    await act(async () => {
      fireEvent.click(theSwitch());
    });
    expect(theSwitch()).not.toBeChecked();
    expect(readNotifyCookie()).toBe(false);
  });

  test("notification sounds are off by default and the one switch works independently of system notifications", () => {
    Fake.permission = "denied";
    render(<NotificationsSetting />);
    const sound = screen.getByTestId(
      "appearance-notification-sounds-switch",
    ) as HTMLInputElement;
    expect(sound).not.toBeChecked();
    expect(readNotificationSoundsPreference()).toBe(false);
    fireEvent.click(sound);
    expect(sound).toBeChecked();
    expect(readNotificationSoundsPreference()).toBe(true);
    expect(Fake.requestPermission).not.toHaveBeenCalled();
    expect(theSwitch()).not.toBeChecked();
    expect(screen.getAllByRole("switch")).toHaveLength(3);
    expect(document.querySelector('input[type="file"]')).toBeNull();
    fireEvent.click(sound);
    expect(sound).not.toBeChecked();
    expect(readNotificationSoundsPreference()).toBe(false);
  });

  test("the tab blink switch asks for nothing and is remembered here", async () => {
    render(<NotificationsSetting />);
    const blink = screen.getByTestId(
      "appearance-tab-blink-switch",
    ) as HTMLInputElement;
    expect(blink).not.toBeChecked();
    expect(blink).toBeEnabled();

    await act(async () => {
      fireEvent.click(blink);
    });
    expect(blink).toBeChecked();
    expect(readTabBlinkCookie()).toBe(true);
    expect(Fake.requestPermission).not.toHaveBeenCalled();

    await act(async () => {
      fireEvent.click(blink);
    });
    expect(blink).not.toBeChecked();
    expect(readTabBlinkCookie()).toBe(false);
  });

  test("a refusal leaves it off and says where to allow them", async () => {
    Fake.requestPermission.mockImplementation(async () => {
      Fake.permission = "denied";
      return "denied";
    });
    render(<NotificationsSetting />);
    await act(async () => {
      fireEvent.click(theSwitch());
    });
    await waitFor(() =>
      expect(
        screen.getByTestId("appearance-notifications-status"),
      ).toHaveTextContent("The browser blocks notifications for this site."),
    );
    expect(theSwitch()).not.toBeChecked();
    expect(theSwitch()).toBeDisabled();
  });

  test("a page without notifications says why the switch is off", async () => {
    vi.stubGlobal("Notification", undefined);
    render(<NotificationsSetting />);
    expect(theSwitch()).toBeDisabled();
    expect(
      screen.getByTestId("appearance-notifications-status"),
    ).toHaveTextContent("This browser shows no notifications from web pages.");
    const blink = screen.getByTestId(
      "appearance-tab-blink-switch",
    ) as HTMLInputElement;
    expect(blink).toBeEnabled();
    await act(async () => {
      fireEvent.click(blink);
    });
    expect(blink).toBeChecked();
    expect(readTabBlinkCookie()).toBe(true);
  });

  test("reads in Russian", () => {
    initLocale("ru");
    render(<NotificationsSetting />);
    expect(screen.getByText("Уведомления")).toBeInTheDocument();
    expect(screen.getByText("Системные уведомления")).toBeInTheDocument();
    fireEvent.click(
      screen.getByRole("button", { name: "Пояснение: Звуки уведомлений" }),
    );
    expect(
      screen.getByText(/пока Вы не вернётесь в Coddy/),
    ).toBeInTheDocument();
    expect(
      screen.getByRole("switch", { name: "Звуки уведомлений" }),
    ).not.toBeChecked();
  });

  test("is not there inside the Telegram Mini App", () => {
    vi.mocked(telegramLaunch).mockReturnValue({} as never);
    render(<NotificationsSetting />);
    expect(screen.queryByTestId("appearance-notifications")).toBeNull();
  });
});
