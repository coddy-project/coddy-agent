import {
  act,
  cleanup,
  fireEvent,
  render,
  screen,
  within,
} from "@testing-library/react";
import { afterEach, expect, test, vi } from "vitest";
import { stylesSource } from "../../stylesSource";
import { AssistantMessage } from "./AssistantMessage";
import { MessageList } from "./MessageList";
import { PrivacyPolicyLink } from "../settings/PrivacyPolicyLink";

const reportName = "Report response";

function openReport() {
  const trigger = screen.getByRole("button", { name: reportName });
  trigger.focus();
  fireEvent.click(trigger);
  return within(screen.getByRole("dialog", { name: reportName }));
}

afterEach(() => {
  cleanup();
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

test("opens a blank public GitHub issue from a finished response", () => {
  const fetch = vi.fn();
  vi.stubGlobal("fetch", fetch);
  render(<AssistantMessage content="Private transcript excerpt" />);
  const dialog = openReport();
  expect(dialog.getByText(/issues are public/i)).toHaveTextContent(
    /GitHub account.*API keys.*personal data.*does not fill in/i,
  );
  expect(
    dialog.queryByText(/private transcript excerpt/i),
  ).not.toBeInTheDocument();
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

test("opens the native mobile report destination with an ordinary link", () => {
  vi.useFakeTimers();
  document.documentElement.dataset.coddyMobile = "true";
  const fetch = vi.fn();
  vi.stubGlobal("fetch", fetch);
  render(<AssistantMessage content="Private transcript excerpt" />);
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

test("restores focus on cancel and hides the flag on streaming responses", () => {
  const { rerender } = render(<AssistantMessage content="Answer" />);
  const dialog = openReport();
  fireEvent.click(dialog.getByRole("button", { name: "Cancel" }));
  expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
  expect(screen.getByRole("button", { name: reportName })).toHaveFocus();
  const slot = screen.getByRole("button", { name: reportName }).className;
  rerender(<AssistantMessage content="Answer" streaming />);
  expect(
    screen.queryByRole("button", { name: reportName }),
  ).not.toBeInTheDocument();
  const placeholder = document.querySelector(
    ".msg-assistant-stack",
  )?.lastElementChild;
  expect(placeholder).toHaveClass(slot);
  expect(placeholder).toHaveAttribute("aria-hidden", "true");
  expect(placeholder).not.toBeVisible();
});

test("keeps the report slot beside prose before tool and thinking rows", () => {
  const selector =
    ".msg-assistant-stack:has(> .msg-report-btn):has(+ .thinking-row)";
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
    expect(
      Array.from(container.querySelectorAll(selector), (row) =>
        row.getAttribute("data-row-id"),
      ),
    ).toEqual(["a", "b"]);
  }
  const rule = stylesSource().split(`${selector} {`)[1]?.split("}")[0];
  expect(rule).toBeDefined();
  expect(rule).toContain("display: grid");
  expect(rule).toContain("grid-template-columns: minmax(0, 1fr) auto");
});
