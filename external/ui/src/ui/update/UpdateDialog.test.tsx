import {
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from "@testing-library/react";
import { afterEach, expect, test, vi } from "vitest";
import { initLocale } from "../i18n/i18n";
import { UpdateProvider, UpdateSettingsButton } from "./UpdateProvider";

const status = {
  current: "1.0.0",
  latest: "1.1.0",
  available: true,
  notes: "<img src=x onerror=alert(1)>\nRelease details",
  phase: "idle",
  error: "",
  percent: 0,
  install: { route: "archive", can_install: true, reason: "", command: "" },
  restart: { route: "foreground" },
  active_sessions: 2,
  background_tasks: 3,
};

afterEach(() => {
  cleanup();
  initLocale("en");
  vi.unstubAllGlobals();
});

test("installs the presented version, asks before restarting and verifies the running version", async () => {
  let phase = "idle";
  let restartReads = 0;
  const request = vi.fn(async (path: string, init?: RequestInit) => {
    if (path === "/coddy/update" && init?.method === "POST") {
      phase = "installing";
      return new Response(null, { status: 202 });
    }
    if (path === "/coddy/update/restart") {
      return new Response(null, { status: 202 });
    }
    if (path === "/coddy/info") {
      if (++restartReads === 1) return new Response(null, { status: 503 });
      return Response.json({ version: status.latest });
    }
    const response = Response.json({ ...status, phase, percent: 60 });
    if (phase === "installing") phase = "installed";
    return response;
  });
  vi.stubGlobal("fetch", request);
  render(
    <UpdateProvider>
      <UpdateSettingsButton />
    </UpdateProvider>,
  );
  fireEvent.click(
    await screen.findByRole("button", { name: "Update available" }),
  );
  expect(screen.getByText("1.0.0 → 1.1.0")).toHaveClass(
    "confirm-dialog-message",
  );
  expect(screen.getByText(/<img src=x/).textContent).toBe(status.notes);
  expect(screen.queryByRole("img")).toBeNull();
  fireEvent.click(screen.getByRole("button", { name: "Update" }));
  expect(request).toHaveBeenCalledWith(
    "/coddy/update",
    expect.objectContaining({ method: "POST", body: '{"version":"1.1.0"}' }),
  );
  await screen.findByRole("progressbar");
  const restart = await screen.findByRole("button", { name: "Restart now" });
  expect(request.mock.calls.some(([path]) => path.endsWith("/restart"))).toBe(
    false,
  );
  expect(screen.getByText(/2 running sessions/)).toBeTruthy();
  expect(screen.getByText(/3 background tasks/)).toBeTruthy();
  fireEvent.click(restart);
  expect(request).toHaveBeenCalledWith(
    "/coddy/update/restart",
    expect.objectContaining({ method: "POST", body: '{"version":"1.1.0"}' }),
  );
  await waitFor(
    () => expect(screen.getByText("Updated to 1.1.0")).toBeTruthy(),
    { timeout: 5000 },
  );
});

test("a managed installation displays its command without an install action", async () => {
  vi.stubGlobal(
    "fetch",
    vi.fn(async () =>
      Response.json({
        ...status,
        install: {
          route: "docker",
          can_install: false,
          command: "docker compose pull && docker compose up -d",
        },
      }),
    ),
  );
  render(
    <UpdateProvider>
      <UpdateSettingsButton />
    </UpdateProvider>,
  );
  fireEvent.click(
    await screen.findByRole("button", { name: "Update available" }),
  );
  expect(
    screen.getByText("docker compose pull && docker compose up -d"),
  ).toBeTruthy();
  expect(screen.queryByRole("button", { name: "Update" })).toBeNull();
});

test("checks manually without starting an install on an unauthenticated server", async () => {
  let checked = false;
  const request = vi.fn(async (path: string, init?: RequestInit) => {
    if (path === "/coddy/update/check") {
      checked = true;
      return new Response(null, { status: 202 });
    }
    return Response.json(
      checked ? status : { ...status, latest: "", available: false, notes: "" },
    );
  });
  vi.stubGlobal("fetch", request);
  render(
    <UpdateProvider>
      <UpdateSettingsButton />
    </UpdateProvider>,
  );
  fireEvent.click(await screen.findByRole("button", { name: "Coddy updates" }));
  fireEvent.click(screen.getByRole("button", { name: "Check for updates" }));
  await screen.findByRole("button", { name: "Update" });
  expect(request).toHaveBeenCalledWith(
    "/coddy/update/check",
    expect.objectContaining({ method: "POST", body: "{}" }),
  );
  expect(
    request.mock.calls.some(
      ([path, init]) => path === "/coddy/update" && init?.method === "POST",
    ),
  ).toBe(false);
});

test.each([
  [
    "en",
    "windows",
    "foreground",
    "Close",
    "The update is staged. Exit Coddy, then start it again manually.",
  ],
  [
    "ru",
    "archive",
    "manual",
    "Закрыть",
    "Обновление подготовлено. Завершите работу Coddy и запустите его снова вручную.",
  ],
] as const)(
  "shows manual restart instructions for %s / %s / %s",
  async (locale, installRoute, restartRoute, closeLabel, instructions) => {
    initLocale(locale);
    const request = vi.fn(async (_path: string, _init?: RequestInit) =>
      Response.json({
        ...status,
        available: false,
        phase: "installed",
        install: { ...status.install, route: installRoute },
        restart: { route: restartRoute },
      }),
    );
    render(<UpdateProvider request={request} openOnMount />);

    const dialog = within(screen.getByRole("dialog"));
    await dialog.findByText("1.0.0 → 1.1.0");
    expect(
      dialog.getAllByRole("button").map((button) => button.textContent),
    ).toEqual([closeLabel]);
    expect(dialog.getByText(instructions)).toBeInTheDocument();
    expect(request.mock.calls.some(([, init]) => init?.method === "POST")).toBe(
      false,
    );
  },
);

test("hides server updates when the embedded mobile API denies the route", async () => {
  const request = vi.fn(
    async (_path: string, _init?: RequestInit) =>
      new Response("Unavailable on mobile", { status: 403 }),
  );
  request.mockResolvedValueOnce(Response.json(status));
  render(
    <UpdateProvider request={request}>
      <UpdateSettingsButton />
    </UpdateProvider>,
  );
  const button = await screen.findByRole("button", {
    name: "Update available",
  });
  fireEvent(document, new Event("visibilitychange"));
  await waitFor(() => expect(button).not.toBeInTheDocument());
  expect(request.mock.calls.some(([, init]) => init?.method === "POST")).toBe(
    false,
  );
});
