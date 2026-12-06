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
  fireEvent.click(
    await screen.findByRole("button", { name: "Sign in with Cursor" }),
  );
  expect(
    await screen.findByRole("link", { name: "Open sign-in page" }),
  ).toHaveAttribute(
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
