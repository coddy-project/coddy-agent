import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import { initLocale } from "../i18n/i18n";
import { ProviderStrip } from "./ProviderStrip";

const json = (body: unknown, status = 200) =>
  new Response(JSON.stringify(body), {
    status,
    headers: { "Content-Type": "application/json" },
  });

const providers = {
  providers: [
    {
      provider: "acme",
      providerType: "openai",
      windows: [
        { id: "session", label: "5h", usedPercent: 20, used: 200, limit: 1000 },
        { id: "week", label: "week", usedPercent: 75, used: 1500, limit: 2000 },
      ],
    },
    {
      provider: "free",
      providerType: "codex",
      unlimited: true,
      windows: [],
    },
    {
      provider: "cursor",
      providerType: "cursor",
      unsupported: true,
      windows: [],
    },
    {
      provider: "junie",
      providerType: "junie",
      error: "unavailable",
      windows: [],
    },
  ],
};

beforeEach(() => {
  initLocale("en");
});

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

test("refresh also opens a folded strip and reads just once", async () => {
  const fetchMock = vi.fn(async (_input?: RequestInfo | URL) =>
    json(providers),
  );
  vi.stubGlobal("fetch", fetchMock);
  render(<ProviderStrip />);
  expect(fetchMock).not.toHaveBeenCalled();
  const refresh = screen.getByRole("button", {
    name: "Refresh provider limits",
  });
  expect(refresh).toHaveClass("settings-legend-action");
  expect(refresh.textContent).toBe("");
  expect(refresh).toHaveAttribute("title", "Refresh provider limits");
  expect(refresh.querySelector("svg")).toHaveAttribute("aria-hidden", "true");
  expect(refresh.previousElementSibling).toBe(screen.getByRole("heading"));
  expect(screen.queryByText("Limits are not loaded.")).toBeNull();

  fireEvent.click(screen.getByTestId("dashboard-providers-refresh"));
  await screen.findAllByTestId("dashboard-provider");
  expect(fetchMock).toHaveBeenCalledTimes(1);
  expect(String(fetchMock.mock.calls[0]?.[0])).toBe(
    "/coddy/providers/usage?refresh=1",
  );

  // Nothing reads again on its own: only the button does.
  await new Promise((resolve) => setTimeout(resolve, 20));
  expect(fetchMock).toHaveBeenCalledTimes(1);
  fireEvent.click(screen.getByTestId("dashboard-providers-refresh"));
  await screen.findAllByTestId("dashboard-provider");
  expect(fetchMock).toHaveBeenCalledTimes(2);
});

test("every window of a provider is a row of its own, with label and percent", async () => {
  vi.stubGlobal(
    "fetch",
    vi.fn(async () => json(providers)),
  );
  render(<ProviderStrip />);
  fireEvent.click(screen.getByTestId("dashboard-providers-refresh"));
  await screen.findAllByTestId("dashboard-provider");
  expect(
    screen.getByTestId("dashboard-provider-window-acme-session"),
  ).toHaveTextContent("5h");
  expect(
    screen.getByTestId("dashboard-provider-window-acme-session"),
  ).toHaveTextContent("20%");
  expect(
    screen.getByTestId("dashboard-provider-window-acme-week"),
  ).toHaveTextContent("week");
  expect(
    screen.getByTestId("dashboard-provider-window-acme-week"),
  ).toHaveTextContent("75%");
  expect(screen.getByText("200 / 1K").parentElement).toHaveClass(
    "dashboard-provider-window-head",
  );
  expect(screen.getByText("1.5K / 2K")).toBeInTheDocument();
  expect(screen.getByRole("progressbar", { name: "acme, 5h" })).toHaveAttribute(
    "aria-valuenow",
    "20",
  );
  expect(
    screen.getByRole("progressbar", { name: "acme, week" }),
  ).toHaveAttribute("aria-valuenow", "75");
});

test("a provider that reports no limits is not shown at all", async () => {
  vi.stubGlobal(
    "fetch",
    vi.fn(async () => json(providers)),
  );
  render(<ProviderStrip />);
  fireEvent.click(screen.getByTestId("dashboard-providers-refresh"));
  await screen.findAllByTestId("dashboard-provider");
  expect(screen.getAllByTestId("dashboard-provider")).toHaveLength(1);
  for (const name of ["free", "cursor", "junie", "Unlimited", "No limits"]) {
    expect(screen.queryByText(name)).toBeNull();
  }
});

test("a strip where nobody reports limits says so", async () => {
  vi.stubGlobal(
    "fetch",
    vi.fn(async () =>
      json({
        providers: [
          { provider: "cursor", unsupported: true, windows: [] },
          { provider: "free", unlimited: true, windows: [] },
        ],
      }),
    ),
  );
  render(<ProviderStrip />);
  fireEvent.click(screen.getByTestId("dashboard-providers-refresh"));
  expect(
    await screen.findByText("No provider reports limits."),
  ).toBeInTheDocument();
  expect(screen.queryByTestId("dashboard-provider")).toBeNull();
});

test("the per-minute rate is a row too", async () => {
  vi.stubGlobal(
    "fetch",
    vi.fn(async () =>
      json({
        providers: [
          {
            provider: "tiny",
            providerType: "openai",
            windows: [],
            rate: { used: 5, limit: 10, remaining: 5, resetInSec: 30 },
          },
        ],
      }),
    ),
  );
  render(<ProviderStrip />);
  fireEvent.click(screen.getByTestId("dashboard-providers-refresh"));
  const meter = await screen.findByRole("progressbar", {
    name: "tiny, per minute",
  });
  expect(meter).toHaveAttribute("aria-valuenow", "50");
  expect(screen.getByText("5 / 10")).toBeInTheDocument();
});

test("a failed read says so", async () => {
  vi.stubGlobal(
    "fetch",
    vi.fn(async () => new Response("no", { status: 502 })),
  );
  render(<ProviderStrip />);
  fireEvent.click(screen.getByTestId("dashboard-providers-refresh"));
  expect(
    await screen.findByText("The limits could not be read"),
  ).toBeInTheDocument();
});

test("an OpenCode monthly window uses the reader's language", async () => {
  initLocale("ru");
  vi.stubGlobal(
    "fetch",
    vi.fn(async () =>
      json({
        providers: [
          {
            provider: "opencode",
            providerType: "opencode",
            windows: [{ id: "monthly", label: "month", usedPercent: 64 }],
          },
        ],
      }),
    ),
  );
  render(<ProviderStrip />);
  fireEvent.click(screen.getByTestId("dashboard-providers-refresh"));
  expect(await screen.findByText("месяц")).toBeInTheDocument();
});

test("limits start folded, load on first open and keep the result across folds", async () => {
  const fetchMock = vi.fn(async () => json(providers));
  vi.stubGlobal("fetch", fetchMock);
  render(<ProviderStrip />);
  const toggle = screen.getByRole("button", { name: "Provider limits" });
  expect(toggle).toHaveAttribute("aria-expanded", "false");
  expect(toggle.firstChild).toBe(toggle.querySelector(".coddy-chevron"));
  expect(toggle.querySelector(".coddy-chevron")).not.toHaveClass("is-open");
  expect(fetchMock).not.toHaveBeenCalled();
  fireEvent.click(toggle);
  const card = await screen.findByTestId("dashboard-provider");
  expect(toggle).toHaveAttribute("aria-expanded", "true");
  expect(toggle.querySelector(".coddy-chevron")).toHaveClass("is-open");
  expect(card).toBeVisible();
  fireEvent.click(toggle);
  expect(card).not.toBeVisible();
  fireEvent.click(toggle);
  expect(card).toBeVisible();
  expect(fetchMock).toHaveBeenCalledTimes(1);
  fireEvent.click(screen.getByTestId("dashboard-providers-refresh"));
  expect(toggle).toHaveAttribute("aria-expanded", "true");
  await screen.findByTestId("dashboard-provider");
  expect(fetchMock).toHaveBeenCalledTimes(2);
});
