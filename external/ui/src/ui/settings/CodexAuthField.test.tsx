import { afterEach, expect, test, vi } from "vitest";
import {
  act,
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
} from "@testing-library/react";

import { CodexAuthField } from "./CodexAuthField";
import { I18nProvider } from "../i18n/I18nProvider";
import { initLocale } from "../i18n/i18n";
import { copyText } from "../clipboard";

vi.mock("../clipboard", () => ({ copyText: vi.fn() }));

afterEach(() => {
  cleanup();
  initLocale("en");
  vi.unstubAllGlobals();
  vi.resetAllMocks();
});

const endpoint = "/coddy/providers/codex/codex-auth";
const official = "https://auth.openai.com/codex/device";
const device = {
  login_id: "login-1",
  verification_url: official,
  user_code: "ABCD-EFGH",
  status: "pending",
};
const disconnected = { connected: false };
const managed = { connected: true, source: "coddy" };
const cli = { connected: true, source: "codex_cli" };
const json = (body: object, status = 200) => Response.json(body, { status });
const signIn = () => fireEvent.click(screen.getByTestId("codex-auth-sign-in"));
const code = () => screen.findByRole("textbox", { name: "Device code" });
const openLink = () =>
  screen.queryByRole("link", { name: "Open sign-in page" });

function deferred<T>() {
  let resolve!: (v: T) => void;
  const promise = new Promise<T>((r) => {
    resolve = r;
  });
  return { promise, resolve };
}

function field(name = "codex", proxy?: string) {
  return (
    <I18nProvider>
      <CodexAuthField
        providerName={name}
        {...(proxy === undefined ? {} : { proxy })}
        texts={{ primary: "ChatGPT account" }}
      />
    </I18nProvider>
  );
}

function mockAuth(
  options: {
    status?: () => Response | Promise<Response>;
    start?: () => Response | Promise<Response>;
    poll?: () => Response | Promise<Response>;
    remove?: () => Response | Promise<Response>;
    cancel?: () => Response | Promise<Response>;
  } = {},
) {
  const fetchMock = vi.fn(
    async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input);
      if (url === endpoint && init?.method === "GET")
        return options.status?.() ?? json(disconnected);
      if (url === endpoint && init?.method === "DELETE" && options.remove)
        return options.remove();
      if (url === `${endpoint}/device` && init?.method === "POST")
        return options.start?.() ?? json(device);
      if (
        url === `${endpoint}/device/login-1` &&
        init?.method === "DELETE" &&
        options.cancel
      )
        return options.cancel();
      if (url === `${endpoint}/device/login-1` && init?.method === "GET")
        return options.poll?.() ?? new Promise<Response>(() => {});
      if (url === "/coddy/providers/other/codex-auth" && init?.method === "GET")
        return json(disconnected);
      throw new Error(`Unexpected ${init?.method} ${url}`);
    },
  );
  const open = vi.fn(() => null); // Blocked pop-up; the link must still work.
  vi.stubGlobal("fetch", fetchMock);
  vi.stubGlobal("open", open);
  return { fetchMock, open };
}

test("offers one wait line, an inset copy button, and an official fallback link", async () => {
  const { fetchMock, open } = mockAuth();
  vi.mocked(copyText).mockResolvedValue(false);
  render(field("codex", "none"));
  signIn();
  const input = await code();
  expect(input).toHaveValue(device.user_code);
  expect(input).toHaveAttribute("readonly");
  const copy = screen.getByRole("button", { name: "Copy code" });
  expect(input.parentElement).toContainElement(copy);
  expect(input.parentElement?.nextElementSibling).toBe(openLink());
  expect(openLink()).toHaveAttribute("href", official);
  expect(openLink()).toHaveAttribute("title", "Open sign-in page");
  expect(openLink()?.textContent).toBe("");
  expect(open).toHaveBeenCalledWith(official, "_blank", "noopener,noreferrer");
  expect(fetchMock).toHaveBeenCalledWith(
    `${endpoint}/device`,
    expect.objectContaining({ method: "POST", body: '{"proxy":"none"}' }),
  );
  expect(screen.getAllByText(/waiting/i)).toEqual([
    screen.getByText("Waiting for confirmation from ChatGPT…"),
  ]);
  expect(screen.queryByTestId("codex-auth-sign-in")).toBeNull();
  const cancel = screen.getByRole("button", { name: "Cancel sign-in" });
  expect(openLink()?.nextElementSibling).toBe(cancel);
  expect(cancel).toHaveAttribute("title", "Cancel sign-in");
  expect(cancel).toHaveClass("settings-btn-icon");
  expect(cancel.textContent).toBe("");
  fireEvent.click(copy);
  expect(copyText).toHaveBeenCalledWith(device.user_code);
  expect(await screen.findByRole("alert")).toHaveTextContent(/could not copy/i);
});

test.each([
  [
    "en",
    "Device code",
    "Copy code",
    "Code copied",
    "Enter this one-time code in the ChatGPT page:",
  ],
  [
    "ru",
    "Код устройства",
    "Скопировать код",
    "Код скопирован",
    "Введите этот одноразовый код на странице ChatGPT:",
  ],
] as const)(
  "announces repeated copies without adding a caption or moving focus (%s)",
  async (locale, fieldName, copyName, copied, caption) => {
    initLocale(locale);
    mockAuth();
    vi.mocked(copyText).mockResolvedValue(true);
    render(field());
    signIn();
    expect(await screen.findByRole("textbox", { name: fieldName })).toHaveValue(
      device.user_code,
    );
    expect(screen.queryByText(caption)).not.toBeInTheDocument();
    if (locale === "ru") {
      const cancel = screen.getByRole("button", { name: "Отменить вход" });
      expect(cancel).toHaveAttribute("title", "Отменить вход");
      expect(screen.getAllByText(/Ждём подтверждения/i)).toEqual([
        screen.getByText("Ждём подтверждения от ChatGPT…"),
      ]);
    }
    const region = screen
      .getAllByRole("status")
      .find((node) => node.classList.contains("sr-only"));
    expect(region).toBeInTheDocument();
    expect(region).toBeEmptyDOMElement();
    const button = screen.getByRole("button", { name: copyName });
    button.focus();
    for (let i = 0; i < 2; i++) {
      fireEvent.click(button);
      expect(region).toBeEmptyDOMElement();
      expect(await screen.findByText(copied)).toBe(region);
      expect(region).toHaveClass("sr-only");
      expect(button).toHaveFocus();
    }
    expect(copyText).toHaveBeenCalledTimes(2);
  },
);

test.each([
  "javascript:void(0)",
  "https://auth.openai.com.evil.example/codex/device",
  "https://elsewhere.example@auth.openai.com/codex/device",
  "https://auth.openai.com/codex/device?redirect=https://evil.example",
])(
  "rejects an unsafe verification URL (%s) before opening or linking it",
  async (url) => {
    const { open } = mockAuth({
      start: () => json({ ...device, verification_url: url }),
    });
    render(field());
    signIn();
    expect(await screen.findByRole("alert")).toHaveTextContent(
      /verification page/i,
    );
    expect(open).not.toHaveBeenCalled();
    expect(openLink()).toBeNull();
    expect(screen.getByTestId("codex-auth-sign-in")).toBeEnabled();
  },
);

test.each([
  ["failed", () => json({ status: "failed", error: "Authorization expired" })],
  ["404", () => json({ error: "Unknown Codex login" }, 404)],
])(
  "clears the spent code on %s, ignores late copy feedback and allows retry",
  async (_label, failure) => {
    const copy = deferred<boolean>();
    vi.mocked(copyText).mockReturnValue(copy.promise);
    const { fetchMock } = mockAuth({ poll: failure });
    render(field());
    signIn();
    await code();
    fireEvent.click(screen.getByRole("button", { name: "Copy code" }));
    expect(await screen.findByRole("alert")).toBeVisible();
    expect(screen.queryByRole("textbox", { name: "Device code" })).toBeNull();
    expect(openLink()).toBeNull();
    signIn();
    await code();
    await act(async () => copy.resolve(false));
    expect(screen.queryByRole("alert")).toBeNull();
    expect(
      fetchMock.mock.calls.filter(([, init]) => init?.method === "POST"),
    ).toHaveLength(2);
    expect(
      fetchMock.mock.calls.some(([, init]) => init?.method === "DELETE"),
    ).toBe(false);
  },
);

test("a delayed connected status removes the code and releases the sign-out button", async () => {
  const status = deferred<Response>();
  mockAuth({ status: () => status.promise });
  render(field());
  signIn();
  await code();
  await act(async () => status.resolve(json(managed)));
  expect(screen.getByText("Connected with ChatGPT.")).toBeVisible();
  expect(openLink()).toBeNull();
  expect(screen.getByRole("button", { name: "Sign out" })).toBeEnabled();
  expect(screen.queryByTestId("codex-auth-sign-in")).toBeNull();
});

test("does not open a sign-in whose start responds after switching rows", async () => {
  const start = deferred<Response>();
  const { open } = mockAuth({ start: () => start.promise });
  const { rerender } = render(field());
  signIn();
  rerender(field("other"));
  await act(async () => start.resolve(json(device)));
  expect(open).not.toHaveBeenCalled();
  expect(openLink()).toBeNull();
  expect(screen.getByTestId("codex-auth-sign-in")).toBeEnabled();
});

test.each(["status", "poll", "remove"] as const)(
  "ignores a %s response for the previous row",
  async (kind) => {
    const late = deferred<Response>();
    const { fetchMock } = mockAuth({
      [kind]: () => late.promise,
      ...(kind === "remove" ? { status: () => json(managed) } : {}),
    });
    const { rerender } = render(field());
    if (kind === "remove")
      fireEvent.click(await screen.findByRole("button", { name: "Sign out" }));
    if (kind === "poll") {
      signIn();
      await waitFor(() =>
        expect(
          fetchMock.mock.calls.some(
            ([url]) => url === `${endpoint}/device/login-1`,
          ),
        ).toBe(true),
      );
    }
    rerender(field("other"));
    await act(async () =>
      late.resolve(json({ ...managed, status: "completed" })),
    );
    expect(screen.queryByText("Connected with ChatGPT.")).toBeNull();
    expect(screen.getByTestId("codex-auth-sign-in")).toBeEnabled();
  },
);

test("offers to replace the server CLI login without deleting it, and signs out managed credentials only", async () => {
  const { fetchMock } = mockAuth({
    status: () => json(cli),
    poll: () => json({ status: "completed", connected: true }),
    remove: () => json(cli),
  });
  render(field());
  expect(
    await screen.findByText(
      "Connected via the Codex CLI login on this server.",
    ),
  ).toBeVisible();
  expect(screen.queryByRole("button", { name: "Sign out" })).toBeNull();
  fireEvent.click(
    screen.getByRole("button", { name: "Sign in with your own account" }),
  );
  await code();
  expect(await screen.findByText("Connected with ChatGPT.")).toBeVisible();
  expect(openLink()).toBeNull();
  expect(
    fetchMock.mock.calls.some(([, init]) => init?.method === "DELETE"),
  ).toBe(false);
  fireEvent.click(screen.getByRole("button", { name: "Sign out" }));
  expect(
    await screen.findByText(
      "Connected via the Codex CLI login on this server.",
    ),
  ).toBeVisible();
  expect(fetchMock).toHaveBeenCalledWith(
    endpoint,
    expect.objectContaining({ method: "DELETE" }),
  );
  expect(screen.queryByRole("button", { name: "Sign out" })).toBeNull();
});

const cancelDevice = (name = "Cancel sign-in") =>
  fireEvent.click(screen.getByRole("button", { name }));
const deviceEndpoint = `${endpoint}/device/login-1`;

test.each([204, 404])(
  "clears cancelled attempts on %s without deleting a CLI credential or accepting a stale poll",
  async (status) => {
    const poll = deferred<Response>();
    const cancelling = deferred<Response>();
    const { fetchMock } = mockAuth({
      status: () => json(cli),
      poll: () => poll.promise,
      cancel: () => cancelling.promise,
    });
    render(field());
    fireEvent.click(
      await screen.findByRole("button", {
        name: "Sign in with your own account",
      }),
    );
    await code();
    await waitFor(() =>
      expect(fetchMock).toHaveBeenCalledWith(
        deviceEndpoint,
        expect.objectContaining({ method: "GET" }),
      ),
    );
    cancelDevice();
    expect(
      screen.getByRole("button", { name: "Cancel sign-in" }),
    ).toBeDisabled();
    expect(fetchMock).toHaveBeenCalledWith(
      deviceEndpoint,
      expect.objectContaining({ method: "DELETE" }),
    );
    await act(async () => poll.resolve(json({ status: "completed" })));
    expect(screen.queryByText("Connected with ChatGPT.")).toBeNull();
    expect(openLink()).toBeInTheDocument();
    await act(async () => cancelling.resolve(new Response(null, { status })));
    expect(openLink()).toBeNull();
    expect(screen.queryByRole("alert")).toBeNull();
    expect(
      screen.getByRole("button", { name: "Sign in with your own account" }),
    ).toBeEnabled();
    expect(
      fetchMock.mock.calls
        .filter(([, init]) => init?.method === "DELETE")
        .map(([url]) => url),
    ).toEqual([deviceEndpoint]);
  },
);

test("keeps the attempt retryable when DELETE fails and refreshes a completed conflict", async () => {
  const { fetchMock } = mockAuth({
    status: vi
      .fn<() => Response>()
      .mockImplementationOnce(() => json(disconnected))
      .mockImplementation(() => json(managed)),
    cancel: vi
      .fn<() => Response>()
      .mockImplementationOnce(() => json({ error: "Cancellation failed" }, 500))
      .mockImplementation(() => new Response(null, { status: 409 })),
  });
  render(field());
  signIn();
  await code();
  cancelDevice();
  expect(await screen.findByRole("alert")).toHaveTextContent(
    "Cancellation failed",
  );
  expect(openLink()).toBeVisible();
  expect(screen.queryByTestId("codex-auth-sign-in")).toBeNull();
  cancelDevice();
  expect(await screen.findByText("Connected with ChatGPT.")).toBeVisible();
  expect(openLink()).toBeNull();
  expect(screen.queryByRole("alert")).toBeNull();
  expect(
    fetchMock.mock.calls.filter(
      ([url, init]) => url === endpoint && init?.method === "GET",
    ),
  ).toHaveLength(2);
});

test("ignores a cancellation conflict after changing rows", async () => {
  const cancelling = deferred<Response>();
  const { fetchMock } = mockAuth({ cancel: () => cancelling.promise });
  const { rerender } = render(field());
  signIn();
  await code();
  cancelDevice();
  rerender(field("other"));
  await act(async () =>
    cancelling.resolve(new Response(null, { status: 409 })),
  );
  expect(
    fetchMock.mock.calls.filter(
      ([url, init]) => url === endpoint && init?.method === "GET",
    ),
  ).toHaveLength(1);
  expect(openLink()).toBeNull();
  expect(screen.getByTestId("codex-auth-sign-in")).toBeEnabled();
});
