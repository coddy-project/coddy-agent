import { afterEach, describe, expect, it, vi } from "vitest";
import {
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from "@testing-library/react";
import type { ComponentProps } from "react";

import { DevinAuthField } from "./DevinAuthField";
import { I18nProvider } from "../i18n/I18nProvider";

const ENDPOINT = "/coddy/providers/devin/devin-auth";
const LOGIN_ID = "login-1";
const VERIFICATION_URL = "https://devin.example/login";
const CALLBACK_URL = "http://127.0.0.1:1234/callback?code=abc&state=xyz";

const json = (value: unknown, status = 200) =>
  new Response(JSON.stringify(value), { status });

type Props = ComponentProps<typeof DevinAuthField>;

function renderField(props: Partial<Props> = {}) {
  return render(
    <I18nProvider>
      <DevinAuthField
        providerName="devin"
        hasExplicitKey={false}
        texts={{ primary: "Devin account" }}
        {...props}
      />
    </I18nProvider>,
  );
}

// The Devin sign-in stand: a fake client for the provider's auth routes. No
// real request leaves the test; every response below is scripted. `account`
// is what GET /devin-auth reports - `connect()` flips it the way an
// approved browser sign-in would.
function devinStand(
  overrides: {
    status?: () => Response | Promise<Response>;
    start?: () => Response | Promise<Response>;
    poll?: () => Response | Promise<Response>;
    paste?: () => Response | Promise<Response>;
    signOut?: () => Response | Promise<Response>;
  } = {},
) {
  const account = { connected: false, email: "dev@example.com" };
  const calls = { status: 0, start: 0, poll: 0, paste: 0, signOut: 0 };
  const fetchMock = vi.fn(
    async (input: RequestInfo | URL, init?: RequestInit): Promise<Response> => {
      const url = String(input);
      const method = (init?.method || "GET").toUpperCase();
      if (url === `${ENDPOINT}/device` && method === "POST") {
        calls.start++;
        return (
          overrides.start?.() ??
          json({
            login_id: LOGIN_ID,
            verification_url: VERIFICATION_URL,
            status: "pending",
          })
        );
      }
      if (url === `${ENDPOINT}/device/${LOGIN_ID}/paste` && method === "POST") {
        calls.paste++;
        return overrides.paste?.() ?? json({ status: "pending" }, 202);
      }
      if (url === `${ENDPOINT}/device/${LOGIN_ID}` && method === "GET") {
        calls.poll++;
        return overrides.poll?.() ?? json({ status: "pending" });
      }
      if (url === ENDPOINT && method === "DELETE") {
        calls.signOut++;
        account.connected = false;
        return (
          overrides.signOut?.() ?? json({ connected: false, source: "none" })
        );
      }
      if (url === ENDPOINT && method === "GET") {
        calls.status++;
        return (
          overrides.status?.() ??
          json({
            connected: account.connected,
            source: account.connected ? "coddy" : "none",
            email: account.connected ? account.email : undefined,
          })
        );
      }
      return new Response("not found", { status: 404 });
    },
  );
  return {
    fetchMock,
    calls,
    connect: () => {
      account.connected = true;
    },
  };
}

// A sign-in in flight: the stand answered the start and the field is showing
// what that attempt needs. Poll answers stay "pending" unless the test drove
// them elsewhere.
async function beginSignIn() {
  const field = await screen.findByTestId("devin-auth-field");
  const action = within(field).getByRole("button", {
    name: /sign in/i,
  });
  fireEvent.click(action);
  const link = await within(field).findByRole("link");
  expect(link).toHaveAttribute("href", VERIFICATION_URL);
  return field;
}

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
});

describe("DevinAuthField", () => {
  it("names the provider in a heading while it offers the way in", async () => {
    const { fetchMock } = devinStand();
    vi.stubGlobal("fetch", fetchMock);
    renderField();

    const field = await screen.findByTestId("devin-auth-field");
    // The row reads as a named place, not a bare button: the provider the
    // sign-in belongs to is in its heading.
    within(field).getByRole("heading", { name: /devin/i });

    // The action says what it does, not only "sign in".
    const action = within(field).getByRole("button", { name: /sign in/i });
    expect(action).toHaveAccessibleName(/devin/i);
    expect(action).toBeEnabled();
  });

  it("keeps one external action while the sign-in is pending and never starts a second", async () => {
    const { fetchMock, calls } = devinStand();
    vi.stubGlobal("fetch", fetchMock);
    vi.spyOn(window, "open").mockImplementation(() => null);
    renderField();
    const field = await beginSignIn();

    // The page Devin sent back is the one way out of the field: the link,
    // opened on its own tab. Nothing else starts the flow again - a second
    // sign-in button next to the first's wait would start a second login.
    const links = within(field).getAllByRole("link");
    expect(links).toHaveLength(1);
    expect(links[0]).toHaveAttribute("target", "_blank");
    expect(
      within(field).queryByRole("button", { name: /sign in/i }),
    ).toBeNull();
    expect(calls.start).toBe(1);
  });

  it("asks for the remote callback with a labelled input it will not submit blank", async () => {
    const { fetchMock, calls } = devinStand();
    vi.stubGlobal("fetch", fetchMock);
    vi.spyOn(window, "open").mockImplementation(() => null);
    renderField();
    const field = await beginSignIn();

    // A browser on another machine ends on a page coddy cannot see, so the
    // field asks for the address it ended on - under a name a screen reader
    // can say. The query is by role: the label also carries the field's own
    // (i), a button named "About Callback address", and a plain label query
    // cannot tell the two apart.
    const input = within(field).getByRole("textbox", {
      name: /callback|address|paste/i,
    });
    const submit = within(field).getByRole("button", {
      name: /complete|submit|finish|send|apply/i,
    });
    expect(submit).toBeDisabled();

    fireEvent.change(input, { target: { value: "   " } });
    expect(submit).toBeDisabled();

    fireEvent.change(input, { target: { value: CALLBACK_URL } });
    expect(submit).toBeEnabled();
    fireEvent.click(submit);
    await waitFor(() => expect(calls.paste).toBe(1));
    const [, init] = fetchMock.mock.calls.find(
      ([url, requestInit]) =>
        String(url).includes("/paste") && requestInit?.method === "POST",
    )!;
    expect(JSON.parse(String(init?.body))).toEqual({ url: CALLBACK_URL });
  });

  it("keeps the callback help inside the label's (i), shown on hover, focus or tap", async () => {
    const { fetchMock } = devinStand();
    vi.stubGlobal("fetch", fetchMock);
    vi.spyOn(window, "open").mockImplementation(() => null);
    renderField();
    const field = await beginSignIn();

    // The remote-browser explanation is the (i) of the callback label: the
    // row reads as a name and a control, and the help waits behind the shared
    // hint instead of sitting under the input as a caption.
    expect(field).not.toHaveTextContent(/another computer|redirected/i);
    expect(screen.queryByRole("tooltip")).toBeNull();
    const hint = within(field).getByRole("button", {
      name: /about.*callback|about this field/i,
    });

    // The mouse, the keyboard and a tap all reach the same tip.
    fireEvent.mouseEnter(hint);
    expect(screen.getByRole("tooltip").textContent).toMatch(
      /another computer|redirected/i,
    );
    fireEvent.mouseLeave(hint);
    expect(screen.queryByRole("tooltip")).toBeNull();

    fireEvent.focus(hint);
    expect(screen.getByRole("tooltip").textContent).toMatch(
      /another computer|redirected/i,
    );
    fireEvent.blur(hint);
    expect(screen.queryByRole("tooltip")).toBeNull();

    fireEvent.click(hint);
    expect(screen.getByRole("tooltip").textContent).toMatch(
      /another computer|redirected/i,
    );
  });

  it("keeps Complete sign-in an icon with a title and a spoken name", async () => {
    const { fetchMock } = devinStand();
    vi.stubGlobal("fetch", fetchMock);
    vi.spyOn(window, "open").mockImplementation(() => null);
    renderField();
    const field = await beginSignIn();

    // The row is tight enough for a glyph: the button draws the check, and
    // its title is what the hover text and the accessible name come from -
    // no visible label beside it.
    const submit = within(field).getByRole("button", {
      name: /complete sign-in/i,
    });
    expect(submit).toHaveAttribute(
      "title",
      expect.stringMatching(/complete sign-in/i),
    );
    expect(submit).toHaveAccessibleName(/complete sign-in/i);
    expect(submit.textContent).toBe("");

    // The textbox the button completes still carries its own name.
    within(field).getByRole("textbox", { name: /callback|address|paste/i });
  });

  it("collapses the flow once the account is connected", async () => {
    let finishPoll!: (response: Response) => void;
    const stand = devinStand({
      poll: () =>
        new Promise<Response>((resolve) => {
          finishPoll = resolve;
        }),
    });
    vi.stubGlobal("fetch", stand.fetchMock);
    vi.spyOn(window, "open").mockImplementation(() => null);
    renderField();
    const field = await beginSignIn();
    await waitFor(() => expect(finishPoll).toBeDefined(), { timeout: 3000 });

    stand.connect();
    finishPoll(json({ status: "completed", connected: true }));

    // The connected line is what is left: the link, the code and the paste
    // belong to a sign-in that is over.
    await within(field).findByText(/signed in|connected/i, undefined, {
      timeout: 3000,
    });
    expect(within(field).queryByRole("link")).toBeNull();
    expect(within(field).queryByRole("textbox")).toBeNull();
    expect(
      within(field).queryByRole("button", { name: /sign in/i }),
    ).toBeNull();
    // What is left is the way out of the account.
    within(field).getByRole("button", {
      name: /sign out|log out|disconnect/i,
    });
    expect(stand.calls.start).toBe(1);
  });

  it("keeps a first-run dialog to the account and the one action it published", async () => {
    const published: Array<{
      label: string;
      disabled: boolean;
      pending: boolean;
      run: () => void;
    } | null> = [];
    const onConnectedChange = vi.fn();
    const { fetchMock, calls } = devinStand();
    vi.stubGlobal("fetch", fetchMock);
    vi.spyOn(window, "open").mockImplementation(() => null);
    renderField({
      accountOnly: true,
      hideAction: true,
      texts: { primary: "", second: "" },
      onConnectedChange,
      action: (state) => published.push(state),
    });

    // One primary action belongs to the dialog's own row: the field
    // publishes what its sign-in would do and draws nothing until the
    // account exists.
    await waitFor(() =>
      expect(published.at(-1)).toMatchObject({
        disabled: false,
        pending: false,
      }),
    );
    expect(published.at(-1)!.label).toMatch(/devin/i);
    expect(screen.queryByTestId("devin-auth-field")).toBeNull();
    expect(screen.queryByRole("button")).toBeNull();

    published.at(-1)!.run();
    await waitFor(() => expect(calls.start).toBe(1));
    const field = await screen.findByTestId("devin-auth-field");
    // While it runs the field still draws no start of its own, and what it
    // published is a wait, not a second invitation: running the action again
    // must be able to start nothing.
    expect(
      within(field).queryByRole("button", { name: /sign in/i }),
    ).toBeNull();
    await waitFor(() =>
      expect(published.at(-1)).toMatchObject({
        pending: true,
        disabled: true,
      }),
    );
  });

  it("reports a failed start and offers the sign-in again", async () => {
    let attempts = 0;
    const { fetchMock, calls } = devinStand({
      start: () =>
        ++attempts === 1
          ? new Response("upstream refused", { status: 500 })
          : json({
              login_id: LOGIN_ID,
              verification_url: VERIFICATION_URL,
              status: "pending",
            }),
    });
    vi.stubGlobal("fetch", fetchMock);
    vi.spyOn(window, "open").mockImplementation(() => null);
    renderField();
    const field = await screen.findByTestId("devin-auth-field");

    fireEvent.click(within(field).getByRole("button", { name: /sign in/i }));
    await within(field).findByText(/500|refused|fail/i);
    expect(calls.start).toBe(1);

    // A refused start is not the end of the row: the way in is offered again
    // and starts a fresh login.
    fireEvent.click(within(field).getByRole("button", { name: /sign in/i }));
    await waitFor(() => expect(calls.start).toBe(2));
    await within(field).findByRole("link");
  });

  it.each([200, 404])(
    "offers sign-in again when the attempt expires (HTTP %i)",
    async (status) => {
      const { fetchMock, calls } = devinStand({
        poll: () =>
          json({ status: "failed", error: "device login expired" }, status),
      });
      vi.stubGlobal("fetch", fetchMock);
      vi.spyOn(window, "open").mockImplementation(() => null);
      renderField();
      const field = await beginSignIn();

      await within(field).findByText("device login expired", undefined, {
        timeout: 3000,
      });
      // The attempt is over: what the field offers again is a way in, not a
      // dead wait, and using it starts a fresh login.
      expect(within(field).queryByRole("link")).toBeNull();
      expect(within(field).queryByRole("textbox")).toBeNull();
      const retry = within(field).getByRole("button", { name: /sign in/i });
      expect(retry).toBeEnabled();
      fireEvent.click(retry);
      await waitFor(() => expect(calls.start).toBe(2));
      await within(field).findByRole("link");
    },
  );

  it.each([
    ["api_key_command", /api key command/i],
    ["api_key", /api key(?! command)/i],
    ["env", /environment variable/i],
    ["devin_cli", /devin cli/i],
  ])(
    "names the credential source %s in the caption and offers no sign out",
    async (source, caption) => {
      const { fetchMock, calls } = devinStand({
        status: () => json({ connected: true, source }),
      });
      vi.stubGlobal("fetch", fetchMock);
      renderField();
      const field = await screen.findByTestId("devin-auth-field");

      // Another credential answers for this row: the caption says which, and
      // there is no coddy session to revoke, so the row offers neither a way
      // out nor a way in.
      await within(field).findByText(caption);
      expect(
        within(field).queryByRole("button", { name: /sign out|log out/i }),
      ).toBeNull();
      expect(
        within(field).queryByRole("button", { name: /sign in/i }),
      ).toBeNull();
      expect(calls.signOut).toBe(0);
    },
  );

  it("revokes a coddy login with one DELETE and returns to the way in", async () => {
    const { fetchMock, calls } = devinStand({
      status: () =>
        json({ connected: true, source: "coddy", email: "dev@example.com" }),
    });
    vi.stubGlobal("fetch", fetchMock);
    renderField();
    const field = await screen.findByTestId("devin-auth-field");
    await within(field).findByText(/signed in|connected/i);

    fireEvent.click(
      within(field).getByRole("button", { name: /sign out|log out/i }),
    );
    await waitFor(() => expect(calls.signOut).toBe(1));
    expect(calls.signOut).toBe(1);

    // The row is back where a sign-in starts: the account is gone and the
    // one action is the way in.
    await within(field).findByRole("button", { name: /sign in/i });
    expect(within(field).queryByText(/signed in to devin/i)).toBeNull();
  });

  it("reports a rejected callback and lets the same attempt be tried again", async () => {
    let pastes = 0;
    const { fetchMock, calls } = devinStand({
      paste: () =>
        ++pastes === 1
          ? new Response("bad callback address", { status: 400 })
          : json({ status: "pending" }, 202),
    });
    vi.stubGlobal("fetch", fetchMock);
    vi.spyOn(window, "open").mockImplementation(() => null);
    renderField();
    const field = await beginSignIn();

    const input = within(field).getByRole("textbox", {
      name: /callback|address|paste/i,
    });
    const submit = within(field).getByRole("button", {
      name: /complete|submit|finish|send|apply/i,
    });
    fireEvent.change(input, { target: { value: CALLBACK_URL } });
    fireEvent.click(submit);
    await within(field).findByText(/bad callback|400/i);
    expect(calls.paste).toBe(1);

    // A refused address ends the paste, not the sign-in: the same attempt
    // keeps its link and its input and no new login is started.
    expect(calls.start).toBe(1);
    expect(within(field).getByRole("link")).toHaveAttribute(
      "href",
      VERIFICATION_URL,
    );
    const again = within(field).getByRole("button", {
      name: /complete|submit|finish|send|apply/i,
    });
    expect(again).toBeEnabled();
    fireEvent.click(again);
    await waitFor(() => expect(calls.paste).toBe(2));
  });
});
