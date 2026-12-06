import { afterEach, expect, test, vi } from "vitest";
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { CursorTeamUsage } from "./CursorTeamUsage";

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

test.each([
  [
    { ok: false, unsupported: true },
    "Team spending is unavailable for this row. Save a Cursor row with an Admin key to enable it.",
  ],
  [
    { ok: true, spending: { spendCents: 0 } },
    "Cursor did not report complete spending-limit information. Missing fields are not evidence of unlimited spending.",
  ],
])(
  "explicit spending check distinguishes unsupported and no reported limit",
  async (body, expected) => {
    const fetcher = vi.fn(
      async () => new Response(JSON.stringify(body), { status: 200 }),
    );
    vi.stubGlobal("fetch", fetcher);
    render(
      <CursorTeamUsage
        endpoint="/coddy/providers/work/cursor-auth"
        email="dev@example.test"
        proxy="none"
      />,
    );
    expect(fetcher).not.toHaveBeenCalled();
    fireEvent.click(
      screen.getByRole("button", { name: "Check team spending" }),
    );
    expect(await screen.findByText(expected)).toBeInTheDocument();
    expect(fetcher).toHaveBeenCalledWith(
      "/coddy/providers/work/cursor-auth/usage",
      expect.objectContaining({
        method: "POST",
        body: JSON.stringify({ email: "dev@example.test", proxy: "none" }),
      }),
    );
  },
);

test("a missing limit field is called out when another limit is present", async () => {
  vi.stubGlobal(
    "fetch",
    vi.fn(
      async () =>
        new Response(
          JSON.stringify({
            ok: true,
            spending: { monthlyLimitDollars: 100 },
          }),
          { status: 200 },
        ),
    ),
  );
  render(
    <CursorTeamUsage
      endpoint="/coddy/providers/work/cursor-auth"
      email="dev@example.test"
    />,
  );
  fireEvent.click(screen.getByRole("button", { name: "Check team spending" }));
  expect(
    await screen.findByText(
      "Cursor did not report complete spending-limit information. Missing fields are not evidence of unlimited spending.",
    ),
  ).toBeInTheDocument();
});
