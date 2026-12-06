import { afterEach, expect, test, vi } from "vitest";
import {
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
} from "@testing-library/react";
import { CursorAuthField } from "./CursorAuthField";
import { useProviderModels } from "./useProviderModels";
import { act, renderHook } from "@testing-library/react";

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

test("Cursor account login, model discovery and logout use the unsaved proxy", async () => {
  let connected = false;
  const calls: { url: string; init: RequestInit | undefined }[] = [];
  vi.stubGlobal(
    "fetch",
    vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input);
      calls.push({ url, init });
      const method = init?.method || "GET";
      let body: unknown;
      if (url.endsWith("/device") && method === "POST") {
        body = {
          login_id: "attempt",
          verification_url:
            "https://cursor.com/loginDeepControl?challenge=test",
          status: "pending",
        };
      } else if (url.endsWith("/device/attempt")) {
        connected = true;
        body = {
          status: "completed",
          connected: true,
          email: "dev@example.test",
        };
      } else if (url === "/coddy/providers/models") {
        body = { ok: true, models: [{ id: "sonnet", name: "Sonnet" }] };
      } else if (method === "DELETE") {
        connected = false;
        body = { connected: false };
      } else {
        body = { connected };
      }
      return new Response(JSON.stringify(body), { status: 200 });
    }),
  );
  const proxy = "http://draft.invalid:8080";
  render(
    <CursorAuthField
      providerName="work"
      proxy={proxy}
      texts={{ primary: "Cursor account" }}
    />,
  );
  const signInButton = await screen.findByRole("button", {
    name: "Sign in with Cursor",
  });
  expect(signInButton).toHaveClass("provider-auth__action");
  fireEvent.click(signInButton);
  const openLink = await screen.findByRole("link", {
    name: "Open sign-in page",
  });
  expect(openLink).toHaveClass("provider-auth__action");
  expect(openLink).toHaveAttribute(
    "href",
    "https://cursor.com/loginDeepControl?challenge=test",
  );
  expect(
    JSON.parse(
      String(calls.find((c) => c.url.endsWith("/device"))?.init?.body),
    ),
  ).toEqual({ proxy });
  await screen.findByText("Signed in as dev@example.test");
  const { result } = renderHook(() => useProviderModels());
  await act(async () => {
    expect(
      (
        await result.current.fetchModels({
          name: "work",
          type: "cursor",
          proxy,
        })
      )?.models,
    ).toEqual([{ id: "sonnet", name: "Sonnet" }]);
  });
  expect(
    JSON.parse(
      String(
        calls.find((c) => c.url === "/coddy/providers/models")?.init?.body,
      ),
    ),
  ).toMatchObject({ name: "work", type: "cursor", proxy });
  fireEvent.click(screen.getByRole("button", { name: "Sign out" }));
  await waitFor(() =>
    expect(
      screen.getByRole("button", { name: "Sign in with Cursor" }),
    ).toBeEnabled(),
  );
  expect(
    calls.some(
      (c) =>
        c.init?.method === "DELETE" &&
        c.url ===
          `/coddy/providers/work/cursor-auth?proxy=${encodeURIComponent(proxy)}`,
    ),
  ).toBe(true);
});

test("a completed Cursor login without a verification URL updates the account", async () => {
  vi.stubGlobal(
    "fetch",
    vi.fn(async (_input: RequestInfo | URL, init?: RequestInit) => {
      const body =
        init?.method === "POST"
          ? {
              login_id: "attempt",
              status: "completed",
              connected: true,
              email: "dev@example.test",
            }
          : { connected: false };
      return new Response(JSON.stringify(body), { status: 200 });
    }),
  );
  render(
    <CursorAuthField
      providerName="work"
      texts={{ primary: "Cursor account" }}
    />,
  );
  fireEvent.click(
    await screen.findByRole("button", { name: "Sign in with Cursor" }),
  );
  expect(
    await screen.findByText("Signed in as dev@example.test"),
  ).toBeInTheDocument();
  expect(screen.queryByRole("alert")).not.toBeInTheDocument();
});

test("changing the unsaved proxy preserves a pending Cursor sign-in", async () => {
  let polls = 0;
  vi.stubGlobal(
    "fetch",
    vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input);
      if (url.endsWith("/device") && init?.method === "POST")
        return new Response(
          JSON.stringify({
            login_id: "attempt",
            verification_url:
              "https://cursor.com/loginDeepControl?challenge=test",
            status: "pending",
          }),
          { status: 200 },
        );
      if (url.endsWith("/device/attempt")) {
        polls++;
        return new Response(
          JSON.stringify(
            polls === 1
              ? { status: "pending" }
              : {
                  status: "completed",
                  connected: true,
                  email: "dev@example.test",
                },
          ),
          { status: 200 },
        );
      }
      return new Response(JSON.stringify({ connected: false }), {
        status: 200,
      });
    }),
  );
  const props = { providerName: "work", texts: { primary: "Cursor account" } };
  const { rerender } = render(
    <CursorAuthField {...props} proxy="http://one.invalid" />,
  );
  fireEvent.click(
    await screen.findByRole("button", { name: "Sign in with Cursor" }),
  );
  const link = await screen.findByRole("link", { name: "Open sign-in page" });
  rerender(<CursorAuthField {...props} proxy="http://two.invalid" />);
  expect(link).toBeInTheDocument();
  await waitFor(
    () =>
      expect(
        screen.getByText("Signed in as dev@example.test"),
      ).toBeInTheDocument(),
    { timeout: 3500 },
  );
});

test("refreshes Cursor account state when login status confirmation fails", async () => {
  let connected = false;
  const fetcher = vi.fn(
    async (_input: RequestInfo | URL, init?: RequestInit) => {
      if (init?.method === "POST") {
        connected = true;
        return new Response(JSON.stringify({ error: "status check failed" }), {
          status: 502,
        });
      }
      return new Response(
        JSON.stringify({ connected, email: "dev@example.test" }),
        {
          status: 200,
        },
      );
    },
  );
  vi.stubGlobal("fetch", fetcher);
  render(
    <CursorAuthField
      providerName="work"
      texts={{ primary: "Cursor account" }}
    />,
  );
  const statusReads = () =>
    fetcher.mock.calls.filter(
      ([input, init]) =>
        String(input).endsWith("/cursor-auth") && init?.method !== "POST",
    ).length;
  await waitFor(() => expect(statusReads()).toBe(1));
  fireEvent.click(
    await screen.findByRole("button", { name: "Sign in with Cursor" }),
  );
  expect(
    await screen.findByText("Signed in as dev@example.test"),
  ).toBeInTheDocument();
  expect(statusReads()).toBe(2);
});

test("does not claim Cursor is connected when login status is unverified", async () => {
  const fetcher = vi.fn(
    async (_input: RequestInfo | URL, init?: RequestInit) => {
      if (init?.method === "POST")
        return new Response(
          JSON.stringify({
            login_id: "finished",
            status: "completed",
            connected: false,
            error:
              "Cursor CLI login succeeded, but account status could not be verified",
          }),
          { status: 200 },
        );
      return new Response(JSON.stringify({ connected: false }), {
        status: 200,
      });
    },
  );
  vi.stubGlobal("fetch", fetcher);
  render(
    <CursorAuthField
      providerName="work"
      texts={{ primary: "Cursor account" }}
    />,
  );
  await waitFor(() =>
    expect(
      fetcher.mock.calls.filter(([input]) =>
        String(input).endsWith("/cursor-auth"),
      ),
    ).toHaveLength(1),
  );
  fireEvent.click(
    await screen.findByRole("button", { name: "Sign in with Cursor" }),
  );
  expect(
    await screen.findByText(
      "Cursor CLI login succeeded, but account status could not be verified",
    ),
  ).toBeInTheDocument();
  expect(screen.queryByText(/Signed in as/)).toBeNull();
  expect(
    screen.getByRole("button", { name: "Sign in with Cursor" }),
  ).toBeInTheDocument();
  await waitFor(() =>
    expect(
      fetcher.mock.calls.filter(([input]) =>
        String(input).endsWith("/cursor-auth"),
      ),
    ).toHaveLength(2),
  );
});

test("ignores a sign-in recovery response from a superseded proxy", async () => {
  let oldStatusReads = 0;
  let resolveOldRecovery!: (response: Response) => void;
  let recoveryStarted!: () => void;
  const recoveryReady = new Promise<void>((resolve) => {
    recoveryStarted = resolve;
  });
  const fetcher = vi.fn(
    async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input);
      if (url.endsWith("/device") && init?.method === "POST")
        return new Response(JSON.stringify({ error: "login failed" }), {
          status: 502,
        });
      if (url.includes("proxy=http%3A%2F%2Fone.invalid")) {
        oldStatusReads++;
        if (oldStatusReads === 1)
          return new Response(JSON.stringify({ connected: false }), {
            status: 200,
          });
        recoveryStarted();
        return new Promise<Response>((resolve) => {
          resolveOldRecovery = resolve;
        });
      }
      return new Response(JSON.stringify({ connected: false }), {
        status: 200,
      });
    },
  );
  vi.stubGlobal("fetch", fetcher);
  const props = { providerName: "work", texts: { primary: "Cursor account" } };
  const { rerender } = render(
    <CursorAuthField {...props} proxy="http://one.invalid" />,
  );
  await waitFor(() => expect(oldStatusReads).toBe(1));
  fireEvent.click(
    await screen.findByRole("button", { name: "Sign in with Cursor" }),
  );
  await recoveryReady;
  rerender(<CursorAuthField {...props} proxy="http://two.invalid" />);
  await waitFor(() =>
    expect(fetcher).toHaveBeenCalledWith(
      "/coddy/providers/work/cursor-auth?proxy=http%3A%2F%2Ftwo.invalid",
      expect.anything(),
    ),
  );
  await act(async () => {
    resolveOldRecovery(
      new Response(
        JSON.stringify({ connected: true, email: "stale@example.test" }),
        { status: 200 },
      ),
    );
  });
  expect(
    screen.getByRole("button", { name: "Sign in with Cursor" }),
  ).toBeInTheDocument();
  expect(screen.queryByText("Signed in as stale@example.test")).toBeNull();
});

test("account status refreshes when the unsaved proxy changes", async () => {
  const fetcher = vi.fn(
    async () =>
      new Response(JSON.stringify({ connected: false }), { status: 200 }),
  );
  vi.stubGlobal("fetch", fetcher);
  const props = { providerName: "work", texts: { primary: "Cursor account" } };
  const { rerender } = render(
    <CursorAuthField {...props} proxy="http://one.invalid" />,
  );
  await waitFor(() =>
    expect(fetcher).toHaveBeenCalledWith(
      "/coddy/providers/work/cursor-auth?proxy=http%3A%2F%2Fone.invalid",
      expect.anything(),
    ),
  );
  rerender(<CursorAuthField {...props} proxy="http://two.invalid" />);
  await waitFor(() =>
    expect(fetcher).toHaveBeenCalledWith(
      "/coddy/providers/work/cursor-auth?proxy=http%3A%2F%2Ftwo.invalid",
      expect.anything(),
    ),
  );
});

test("terminal Cursor sign-in polling errors stop retrying", async () => {
  const fetcher = vi.fn(
    async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input);
      if (url.endsWith("/device") && init?.method === "POST")
        return new Response(
          JSON.stringify({
            login_id: "expired",
            verification_url:
              "https://cursor.com/loginDeepControl?challenge=test",
            status: "pending",
          }),
          { status: 200 },
        );
      if (url.endsWith("/device/expired"))
        return new Response(
          JSON.stringify({ error: "unknown Cursor sign-in" }),
          {
            status: 404,
          },
        );
      return new Response(JSON.stringify({ connected: false }), {
        status: 200,
      });
    },
  );
  vi.stubGlobal("fetch", fetcher);
  render(
    <CursorAuthField
      providerName="work"
      texts={{ primary: "Cursor account" }}
    />,
  );
  fireEvent.click(
    await screen.findByRole("button", { name: "Sign in with Cursor" }),
  );
  await screen.findByRole("link", { name: "Open sign-in page" });
  await screen.findByRole("alert");
  const pollsAfterError = fetcher.mock.calls.filter(([input]) =>
    String(input).endsWith("/device/expired"),
  ).length;
  await new Promise((resolve) => setTimeout(resolve, 2200));
  expect(
    fetcher.mock.calls.filter(([input]) =>
      String(input).endsWith("/device/expired"),
    ),
  ).toHaveLength(pollsAfterError);
});
