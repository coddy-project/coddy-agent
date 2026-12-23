import {
  act,
  cleanup,
  fireEvent,
  render,
  screen,
  within,
} from "@testing-library/react";
import { afterEach, expect, test, vi } from "vitest";
import { AssistantMessage } from "./AssistantMessage";
import { PrivacyPolicyLink } from "../settings/PrivacyPolicyLink";

const reportName = "Report response";
const id = "0123456789abcdef0123456789abcdef";

function openReport() {
  const trigger = screen.getByRole("button", { name: reportName });
  trigger.focus();
  fireEvent.click(trigger);
  return within(screen.getByRole("dialog", { name: reportName }));
}

function mockFetch(response: Promise<Response>) {
  const fetch = vi.fn(() => response);
  vi.stubGlobal("fetch", fetch);
  return fetch;
}

afterEach(() => {
  cleanup();
  delete document.documentElement.dataset.coddyMobile;
  vi.unstubAllGlobals();
  vi.useRealTimers();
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

test("reports a finished response without including its text by default", async () => {
  const fetch = mockFetch(
    Promise.resolve(Response.json({ id }, { status: 201 })),
  );
  const { rerender } = render(
    <AssistantMessage content="private text" streaming />,
  );
  expect(
    screen.queryByRole("button", { name: reportName }),
  ).not.toBeInTheDocument();
  rerender(<AssistantMessage content="private text" />);
  const dialog = openReport();
  expect(dialog.getByText(/private GitHub issue/i)).toBeInTheDocument();
  expect(dialog.getByRole("textbox")).toHaveValue("");
  const send = dialog.getByRole("button", { name: "Send report" });
  expect(send).toBeDisabled();
  fireEvent.change(dialog.getByRole("combobox"), {
    target: { value: "unsafe" },
  });
  expect(fetch).not.toHaveBeenCalled();
  fireEvent.click(send);
  expect(fetch).toHaveBeenCalledWith("https://coddy.dev/api/response-reports", {
    method: "POST",
    mode: "cors",
    credentials: "omit",
    redirect: "error",
    referrerPolicy: "no-referrer",
    headers: { "Content-Type": "application/json" },
    body: '{"reason":"unsafe"}',
    signal: expect.any(AbortSignal),
  });
  expect(await dialog.findByText(id)).toBeInTheDocument();
  expect(
    dialog.queryByRole("button", { name: "Send report" }),
  ).not.toBeInTheDocument();
  fireEvent.click(dialog.getByRole("button", { name: "Done" }));
  expect(screen.getByRole("button", { name: reportName })).toHaveFocus();
  expect(openReport().getByText(id)).toBeInTheDocument();
  expect(fetch).toHaveBeenCalledOnce();
});

test("lets the user insert and edit an excerpt before sending through the mobile relay", async () => {
  document.documentElement.dataset.coddyMobile = "true";
  let finish!: (response: Response) => void;
  const fetch = mockFetch(
    new Promise((resolve) => {
      finish = resolve;
    }),
  );
  render(<AssistantMessage content={"𐀀".repeat(2001)} />);
  const dialog = openReport();
  const excerpt = dialog.getByRole("textbox");
  fireEvent.click(dialog.getByRole("button", { name: "Insert response text" }));
  expect(excerpt).toHaveValue("𐀀".repeat(2000));
  fireEvent.change(excerpt, { target: { value: "edited text" } });
  fireEvent.change(dialog.getByRole("combobox"), {
    target: { value: "privacy" },
  });
  const send = dialog.getByRole("button", { name: "Send report" });
  fireEvent.click(send);
  fireEvent.click(send);
  expect(fetch).toHaveBeenCalledOnce();
  expect(fetch).toHaveBeenCalledWith(
    "/coddy/mobile/response-reports",
    expect.objectContaining({
      method: "POST",
      mode: "same-origin",
      credentials: "same-origin",
      body: '{"reason":"privacy","excerpt":"edited text"}',
    }),
  );
  finish(Response.json({ id }, { status: 201 }));
  expect(await dialog.findByText(id)).toBeInTheDocument();
});

test.each([
  [200, id],
  [201, id.toUpperCase()],
  [503, id],
])(
  "does not report success for HTTP %i with receipt %s",
  async (status, receipt) => {
    mockFetch(Promise.resolve(Response.json({ id: receipt }, { status })));
    render(<AssistantMessage content="answer" />);
    const dialog = openReport();
    fireEvent.change(dialog.getByRole("combobox"), {
      target: { value: "other" },
    });
    fireEvent.click(dialog.getByRole("button", { name: "Send report" }));
    expect(await dialog.findByRole("alert")).toHaveTextContent(
      /could not confirm/i,
    );
    expect(dialog.queryByText(receipt)).not.toBeInTheDocument();
    expect(dialog.getByRole("button", { name: "Send report" })).toBeEnabled();
  },
);

test("does not retry after an aborted submission", async () => {
  vi.useFakeTimers();
  const fetch = vi.fn(
    (_url: string, init: RequestInit) =>
      new Promise<Response>((_, reject) => {
        init.signal?.addEventListener(
          "abort",
          () => reject(new DOMException("Aborted", "AbortError")),
          { once: true },
        );
      }),
  );
  vi.stubGlobal("fetch", fetch);
  render(<AssistantMessage content="answer" />);
  const dialog = openReport();
  fireEvent.change(dialog.getByRole("combobox"), {
    target: { value: "other" },
  });
  fireEvent.click(dialog.getByRole("button", { name: "Send report" }));
  expect(dialog.getByRole("status")).toHaveTextContent("Sending report");
  await act(() => vi.advanceTimersByTimeAsync(10_000));
  expect(dialog.getByRole("alert")).toHaveTextContent(/could not confirm/i);
  expect(fetch).toHaveBeenCalledOnce();
});

test("does not accept an invalid JSON receipt", async () => {
  mockFetch(Promise.resolve(new Response("not JSON", { status: 201 })));
  render(<AssistantMessage content="answer" />);
  const dialog = openReport();
  fireEvent.change(dialog.getByRole("combobox"), {
    target: { value: "other" },
  });
  fireEvent.click(dialog.getByRole("button", { name: "Send report" }));
  expect(await dialog.findByRole("alert")).toHaveTextContent(
    /could not confirm/i,
  );
});
