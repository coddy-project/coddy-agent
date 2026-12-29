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
import {
  CODDY_UI_NOTIFY_SOUNDS_COOKIE,
  readNotificationSoundsCookie,
  resetNotificationSoundsForTests,
} from "./notificationSounds";
import {
  installFakeAudio,
  installFakeIndexedDb,
  installFakeNotification,
  makeAudioFile,
  type FakeNotificationClass,
} from "./notifications.fakes";
import { initLocale } from "../i18n/i18n";
import { telegramLaunch } from "../telegram/launch";

vi.mock("../telegram/launch", () => ({ telegramLaunch: vi.fn(() => null) }));

let Fake: FakeNotificationClass;

beforeEach(() => {
  initLocale("en");
  resetNotificationSoundsForTests();
  document.cookie = `${CODDY_UI_NOTIFY_COOKIE}=; Path=/; Max-Age=0`;
  document.cookie = `${CODDY_UI_TAB_BLINK_COOKIE}=; Path=/; Max-Age=0`;
  document.cookie = `${CODDY_UI_NOTIFY_SOUNDS_COOKIE}=; Path=/; Max-Age=0`;
  Fake = installFakeNotification("default");
});

afterEach(() => {
  cleanup();
  resetNotificationSoundsForTests();
  vi.unstubAllGlobals();
  vi.mocked(telegramLaunch).mockReturnValue(null);
  document.cookie = `${CODDY_UI_NOTIFY_COOKIE}=; Path=/; Max-Age=0`;
  document.cookie = `${CODDY_UI_TAB_BLINK_COOKIE}=; Path=/; Max-Age=0`;
  document.cookie = `${CODDY_UI_NOTIFY_SOUNDS_COOKIE}=; Path=/; Max-Age=0`;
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

  test("notification sounds work independently of system notifications", () => {
    Fake.permission = "denied";
    render(<NotificationsSetting />);
    const sound = screen.getByRole("switch", { name: "Notification sounds" });
    expect(sound).not.toBeChecked();
    fireEvent.click(sound);
    expect(sound).toBeChecked();
    expect(Fake.requestPermission).not.toHaveBeenCalled();
    expect(theSwitch()).not.toBeChecked();
    fireEvent.click(sound);
    expect(sound).not.toBeChecked();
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
    expect(screen.getByText(/1 МиБ/)).toBeInTheDocument();
    const sound = screen.getByRole("switch", { name: "Звуки уведомлений" });
    fireEvent.click(sound);
    expect(screen.getByText("Ход завершён")).toBeInTheDocument();
    expect(screen.getByText("Ошибка хода")).toBeInTheDocument();
    expect(screen.getByText("Запрос разрешения")).toBeInTheDocument();
    expect(screen.getByText("Вопрос агента")).toBeInTheDocument();
    expect(screen.getByText("Разрешение субагенту")).toBeInTheDocument();
    expect(
      screen.getByRole("button", { name: "Прослушать звук: Ход завершён" }),
    ).toBeInTheDocument();
    expect(
      screen.getByRole("button", {
        name: "Вернуть встроенный звук: Ход завершён",
      }),
    ).toBeInTheDocument();
  });

  test("enabling notification sounds reveals five per-event rows with preview, custom replacement and reset", async () => {
    const audio = installFakeAudio();
    installFakeIndexedDb();
    Fake.permission = "denied";
    render(<NotificationsSetting />);

    expect(screen.queryByTestId("appearance-sound-list")).toBeNull();
    const sound = screen.getByRole("switch", { name: "Notification sounds" });
    fireEvent.click(sound);
    expect(readNotificationSoundsCookie()).toBe(true);

    const expectedLabels = [
      "Turn finished",
      "Turn failed",
      "Permission request",
      "Agent question",
      "Subagent permission",
    ];
    for (const label of expectedLabels) {
      expect(screen.getByText(label)).toBeInTheDocument();
      const preview = screen.getByRole("button", {
        name: `Preview sound for ${label}`,
      });
      const change = screen.getByRole("button", {
        name: `Choose custom sound for ${label}`,
      });
      const reset = screen.getByRole("button", {
        name: `Reset sound for ${label} to default`,
      });
      expect(preview).toHaveAttribute("type", "button");
      expect(change).toHaveAttribute("type", "button");
      expect(reset).toHaveAttribute("type", "button");
      expect(reset).toBeDisabled();
    }

    // Preview plays synthetic cue via Web Audio.
    await act(async () => {
      fireEvent.click(
        screen.getByRole("button", {
          name: "Preview sound for Turn finished",
        }),
      );
    });
    expect(audio.oscillators.length).toBeGreaterThan(0);

    // Replace one event with a custom file; another event stays Default.
    const input = screen.getByTestId(
      "appearance-sound-input-turn_finished",
    ) as HTMLInputElement;
    const customFile = makeAudioFile(
      "<img src=x onerror=alert(1)>-" + "a".repeat(100) + ".wav",
      new Uint8Array([1, 2, 3, 4]),
    );
    await act(async () => {
      fireEvent.change(input, { target: { files: [customFile] } });
    });
    await waitFor(() =>
      expect(
        screen.getByTestId("appearance-sound-name-turn_finished").textContent,
      ).not.toBe("Default"),
    );
    const savedName = screen.getByTestId(
      "appearance-sound-name-turn_finished",
    ).textContent!;
    expect(savedName.length).toBeLessThanOrEqual(80);
    expect(savedName.endsWith(".wav")).toBe(true);
    expect(savedName).toContain("<img src=x onerror=alert(1)>");
    expect(
      screen.getByTestId("appearance-sound-name-turn_failed"),
    ).toHaveTextContent("Default");

    // Preview of customized kind now uses decoded AudioBufferSource.
    await act(async () => {
      fireEvent.click(
        screen.getByRole("button", {
          name: "Preview sound for Turn finished",
        }),
      );
    });
    await waitFor(() => expect(audio.bufferSources).toHaveLength(1));

    // Turning sounds off hides rows without losing custom choices on reopen.
    fireEvent.click(sound);
    expect(screen.queryByTestId("appearance-sound-list")).toBeNull();
    fireEvent.click(sound);
    expect(
      screen.getByTestId("appearance-sound-name-turn_finished"),
    ).toHaveTextContent(savedName);
    expect(Fake.requestPermission).not.toHaveBeenCalled();

    // Resetting returns the row to Default.
    const resetFinished = screen.getByRole("button", {
      name: "Reset sound for Turn finished to default",
    });
    expect(resetFinished).toBeEnabled();
    await act(async () => {
      fireEvent.click(resetFinished);
    });
    await waitFor(() =>
      expect(
        screen.getByTestId("appearance-sound-name-turn_finished"),
      ).toHaveTextContent("Default"),
    );
    expect(resetFinished).toBeDisabled();
  });

  test("remounting settings refreshes sound metadata from IndexedDB after another tab resets a clip", async () => {
    installFakeAudio();
    const { backing } = installFakeIndexedDb();
    const { unmount } = render(<NotificationsSetting />);
    fireEvent.click(
      screen.getByRole("switch", { name: "Notification sounds" }),
    );
    const input = screen.getByTestId(
      "appearance-sound-input-turn_finished",
    ) as HTMLInputElement;
    await act(async () => {
      fireEvent.change(input, {
        target: {
          files: [makeAudioFile("chime.wav", new Uint8Array([1, 2, 3]))],
        },
      });
    });
    await waitFor(() =>
      expect(
        screen.getByTestId("appearance-sound-name-turn_finished"),
      ).toHaveTextContent("chime.wav"),
    );

    unmount();
    backing.delete("turn_finished");

    render(<NotificationsSetting />);
    await waitFor(() =>
      expect(
        screen.getByTestId("appearance-sound-name-turn_finished"),
      ).toHaveTextContent("Default"),
    );
  });

  test("invalid custom sound reports a row-scoped error and keeps the previous choice", async () => {
    const audio = installFakeAudio();
    const { backing } = installFakeIndexedDb();
    render(<NotificationsSetting />);
    fireEvent.click(
      screen.getByRole("switch", { name: "Notification sounds" }),
    );

    const input = screen.getByTestId(
      "appearance-sound-input-question",
    ) as HTMLInputElement;
    await act(async () => {
      fireEvent.change(input, {
        target: {
          files: [makeAudioFile("ping.wav", new Uint8Array([1, 2, 3]))],
        },
      });
    });
    await waitFor(() =>
      expect(
        screen.getByTestId("appearance-sound-name-question"),
      ).toHaveTextContent("ping.wav"),
    );

    // File chooser cancel is a no-op.
    await act(async () => {
      fireEvent.change(input, { target: { files: [] } });
    });
    expect(screen.queryByTestId("appearance-sound-error-question")).toBeNull();
    expect(
      screen.getByTestId("appearance-sound-name-question"),
    ).toHaveTextContent("ping.wav");

    // Unsupported extension reports error on this row only and preserves ping.wav.
    await act(async () => {
      fireEvent.change(input, {
        target: {
          files: [
            makeAudioFile("notes.txt", new Uint8Array([1, 2]), "text/plain"),
          ],
        },
      });
    });
    await waitFor(() =>
      expect(
        screen.getByTestId("appearance-sound-error-question"),
      ).toHaveTextContent("Unsupported file type"),
    );
    expect(
      screen.getByTestId("appearance-sound-name-question"),
    ).toHaveTextContent("ping.wav");
    expect(
      screen.queryByTestId("appearance-sound-error-turn_finished"),
    ).toBeNull();

    // Storage failure keeps ping.wav and reports localized storage error on this row only.
    installFakeIndexedDb(backing, { abortWriteAfterSuccess: true });
    await act(async () => {
      fireEvent.change(input, {
        target: {
          files: [makeAudioFile("second.wav", new Uint8Array([4, 5, 6]))],
        },
      });
    });
    await waitFor(() =>
      expect(
        screen.getByTestId("appearance-sound-error-question"),
      ).toHaveTextContent("Could not save the sound"),
    );
    expect(
      screen.getByTestId("appearance-sound-name-question"),
    ).toHaveTextContent("ping.wav");

    // Keyboard-accessible preview reports playback error when Web Audio is unavailable.
    for (const ctx of audio.createdContexts) ctx.state = "closed";
    vi.stubGlobal("AudioContext", undefined);
    const previewBtn = screen.getByRole("button", {
      name: "Preview sound for Agent question",
    });
    previewBtn.focus();
    expect(previewBtn).toHaveFocus();
    await act(async () => {
      fireEvent.click(previewBtn);
    });
    await waitFor(() =>
      expect(
        screen.getByTestId("appearance-sound-error-question"),
      ).toHaveTextContent("Could not play the sound"),
    );
  });

  test("is not there inside the Telegram Mini App", () => {
    vi.mocked(telegramLaunch).mockReturnValue({} as never);
    render(<NotificationsSetting />);
    expect(screen.queryByTestId("appearance-notifications")).toBeNull();
  });
});
