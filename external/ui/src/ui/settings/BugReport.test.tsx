import {
  act,
  cleanup,
  fireEvent,
  render,
  screen,
  within,
} from "@testing-library/react";
import { afterEach, expect, test, vi } from "vitest";
import { openSettings, resetPage } from "./settingsServer.fakes";
import { resetSettingsConfigForTests } from "./settingsConfigStore";
import { MessageList } from "../messages/MessageList";
import { PrivacyPolicyLink } from "./PrivacyPolicyLink";

const reportName = "Report a bug";

function openReport() {
  const trigger = screen.getByRole("button", { name: reportName });
  trigger.focus();
  fireEvent.click(trigger);
  return within(screen.getByRole("dialog", { name: reportName }));
}

afterEach(() => {
  cleanup();
  resetSettingsConfigForTests();
  resetPage();
  vi.useRealTimers();
  delete document.documentElement.dataset.coddyMobile;
  vi.unstubAllGlobals();
});

test("shows a safe policy link or dispatches the native mobile privacy event", () => {
  const { rerender } = render(<PrivacyPolicyLink />);
  const link = screen.getByRole("link", { name: "Privacy policy" });
  expect(link).toHaveAttribute("href", "https://coddy.dev/privacy/agent/");
  expect(link).toHaveAttribute("target", "_blank");
  expect(link).toHaveAttribute("rel", "noopener noreferrer");

  document.documentElement.dataset.coddyMobile = "true";
  const event = vi.fn();
  window.addEventListener("coddy:mobile-privacy", event, { once: true });
  rerender(<PrivacyPolicyLink />);
  fireEvent.click(screen.getByRole("button", { name: "Privacy policy" }));
  expect(event).toHaveBeenCalledOnce();
});

test("opens a blank public GitHub issue from Settings", async () => {
  const { fetch } = await openSettings();
  fetch.mockClear();
  const dialog = openReport();
  expect(dialog.getByText(/issues are public/i)).toHaveTextContent(
    /GitHub account.*API keys.*personal data.*does not fill in/i,
  );
  expect(dialog.queryByRole("textbox")).not.toBeInTheDocument();
  const link = dialog.getByRole("link", { name: "Open GitHub" });
  expect(link).toHaveAttribute(
    "href",
    "https://github.com/coddy-project/coddy-agent/issues/new",
  );
  expect(link).toHaveAttribute("target", "_blank");
  expect(link).toHaveAttribute("rel", "noopener noreferrer");
  expect(link).not.toHaveAttribute("download");
  expect(fireEvent.click(link)).toBe(true);
  expect(fetch).not.toHaveBeenCalled();
});

test("opens the native mobile report destination with an ordinary link", async () => {
  document.documentElement.dataset.coddyMobile = "true";
  const { fetch } = await openSettings({ width: 390 });
  vi.useFakeTimers();
  fetch.mockClear();
  const dialog = openReport();
  const link = dialog.getByRole("link", { name: "Open GitHub" });
  expect(link.tagName).toBe("A");
  expect(link).toHaveAttribute("href", "/coddy/mobile/open-report");
  expect(link).not.toHaveAttribute("target");
  expect(link).not.toHaveAttribute("download");
  // Stand in for the native host so jsdom does not attempt to load the page.
  const navigate = vi.fn((event: Event) => {
    expect(link).toBeInTheDocument();
    expect(event.defaultPrevented).toBe(false);
    event.preventDefault();
  });
  window.addEventListener("click", navigate, { once: true });
  fireEvent.click(link);
  expect(navigate).toHaveBeenCalledOnce();
  // Flush the deferred dismissal and React's focus restoration together.
  act(() => {
    vi.runOnlyPendingTimers();
  });
  expect(screen.queryByRole("dialog")).toBeNull();
  expect(screen.getByRole("button", { name: reportName })).toHaveFocus();
  expect(fetch).not.toHaveBeenCalled();
});

test("places the bug button before the privacy policy in Settings", async () => {
  await openSettings();
  const trigger = screen.getByRole("button", { name: reportName });
  const policy = screen.getByRole("link", { name: "Privacy policy" });
  expect(trigger.nextElementSibling).toBe(policy);
  expect(trigger).toHaveAttribute("title", reportName);
  expect(policy).toHaveAttribute("title", "Privacy policy");
  const dialog = openReport();
  fireEvent.click(dialog.getByRole("button", { name: "Cancel" }));
  expect(trigger).toHaveFocus();
});

test("keeps the phone section footer clear of support controls", async () => {
  await openSettings({ width: 390, section: "appearance" });
  expect(screen.getByTestId("settings-head-back")).toBeVisible();
  expect(screen.queryByRole("button", { name: reportName })).toBeNull();
  expect(screen.queryByRole("link", { name: "Privacy policy" })).toBeNull();
});

test("ends every assistant row at the message body", () => {
  const list = (streaming: boolean) => (
    <MessageList
      items={[
        { id: "a", type: "assistant_message", content: "Checking", streaming },
        {
          id: "call",
          type: "tool_call",
          toolCallId: "1",
          title: "read",
          status: "completed",
        },
        { id: "b", type: "assistant_message", content: "Comparing", streaming },
        {
          id: "think",
          type: "thinking",
          content: "Review",
          status: "completed",
        },
        { id: "end", type: "assistant_message", content: "Done", streaming },
      ]}
    />
  );
  const { container, rerender } = render(list(true));
  for (const streaming of [true, false]) {
    rerender(list(streaming));
    const answers = container.querySelectorAll("article.msg-assistant-stack");
    expect(answers).toHaveLength(3);
    for (const answer of answers) {
      expect(answer.lastElementChild).toHaveClass("msg-assistant");
    }
  }
});
