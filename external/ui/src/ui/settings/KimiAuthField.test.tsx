import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import {
  act,
  fireEvent,
  render,
  screen,
  waitFor,
  cleanup,
} from "@testing-library/react";
import { KimiAuthField as Field } from "./KimiAuthField";
import { pageWithoutClipboardApi, selectedOnce } from "../clipboardTestKit";
import * as clipboard from "../clipboard";
import { useState, type ComponentProps } from "react";
import { initLocale } from "../i18n/i18n";
function KimiAuthField(props: ComponentProps<typeof Field>) {
  const [identity, setIdentity] = useState("");
  return (
    <Field
      {...props}
      identity={props.identity ?? identity}
      onIdentity={
        props.onIdentity ??
        ((value) => {
          setIdentity(value);
          return true;
        })
      }
    />
  );
}

const json = (value: unknown) =>
  new Response(JSON.stringify(value), { status: 200 });

describe("KimiAuthField", () => {
  const fetchMock = vi.fn();
  beforeEach(() => {
    vi.stubGlobal("fetch", fetchMock);
    fetchMock.mockReset();
  });
  afterEach(() => {
    cleanup();
    vi.unstubAllGlobals();
  });
  it("shows a selectable code, a safe link, and a working copy action while pending", async () => {
    const page = pageWithoutClipboardApi();
    const open = vi.spyOn(window, "open").mockImplementation(() => null);
    fetchMock.mockImplementation(async (_url: string, init?: RequestInit) =>
      init?.method === "POST"
        ? json({
            login_id: "x",
            kimi_identity: "0123456789abcdef0123456789abcdef",
            mode: "subscription",
            region: "global",
            user_code: "1234",
            verification_url: "https://www.kimi.ai/code/authorize_device",
          })
        : json({ connected: false, source: "none", status: "pending" }),
    );
    render(
      <KimiAuthField providerName="kimi" mode="subscription" region="global" />,
    );
    fireEvent.click(screen.getByText("Sign in with Kimi"));
    const code = await screen.findByRole("textbox", { name: "Device code" });
    expect(code).toHaveValue("1234");
    expect(code).toHaveAttribute("readonly");
    const copy = screen.getByRole("button", { name: "Copy code" });
    expect(code.parentElement).toContainElement(copy);
    const link = screen.getByRole("link", { name: "Open verification page" });
    expect(link).toHaveAttribute(
      "href",
      "https://www.kimi.ai/code/authorize_device",
    );
    expect(link).toHaveAttribute("aria-label", "Open verification page");
    expect(link).toHaveAttribute("title", "Open verification page");
    expect(link.textContent?.trim()).toBe("");
    expect(link.querySelector("svg")).not.toBeNull();
    expect(screen.getAllByText(/waiting/i)).toEqual([
      screen.getByText("Waiting for confirmation from Kimi…"),
    ]);
    const cancel = screen.getByRole("button", { name: "Cancel sign-in" });
    expect(cancel).toHaveAttribute("aria-label", "Cancel sign-in");
    expect(cancel).toHaveAttribute("title", "Cancel sign-in");
    expect(cancel.textContent?.trim()).toBe("");
    expect(cancel.querySelector("svg")).not.toBeNull();
    expect(
      screen.queryByRole("button", { name: "Sign in with Kimi" }),
    ).toBeNull();
    expect(open).not.toHaveBeenCalled();
    fireEvent.click(screen.getByRole("button", { name: "Copy code" }));
    expect(page.copies).toEqual(selectedOnce("1234"));
    expect(await screen.findByText("Code copied")).toBeTruthy();
    open.mockRestore();
  });
  it("names the pending icon actions in Russian", async () => {
    initLocale("ru");
    fetchMock.mockImplementation(async (_url: string, init?: RequestInit) =>
      init?.method === "POST"
        ? json({
            login_id: "x",
            kimi_identity: "0123456789abcdef0123456789abcdef",
            mode: "subscription",
            region: "global",
            user_code: "1234",
            verification_url: "https://www.kimi.ai/code/authorize_device",
          })
        : json({ connected: false, status: "pending" }),
    );
    try {
      render(
        <KimiAuthField
          providerName="kimi"
          mode="subscription"
          region="global"
        />,
      );
      fireEvent.click(screen.getByRole("button", { name: "Войти через Kimi" }));
      const link = await screen.findByRole("link", {
        name: "Открыть страницу входа",
      });
      const cancel = screen.getByRole("button", { name: "Отменить вход" });
      for (const [element, label] of [
        [link, "Открыть страницу входа"],
        [cancel, "Отменить вход"],
      ] as const) {
        expect(element).toHaveAttribute("aria-label", label);
        expect(element).toHaveAttribute("title", label);
        expect(element.textContent?.trim()).toBe("");
        expect(element.querySelector("svg")).not.toBeNull();
      }
    } finally {
      cleanup();
      initLocale("en");
    }
  });
  describe("copy and keyboard focus", () => {
    const pending = {
      login_id: "x",
      kimi_identity: "0123456789abcdef0123456789abcdef",
      mode: "subscription",
      region: "global",
      user_code: "1234",
      verification_url: "https://www.kimi.ai/code/authorize_device",
    };
    const deferred = <T,>() => {
      let resolve!: (value: T) => void;
      const promise = new Promise<T>((done) => {
        resolve = done;
      });
      return { promise, resolve };
    };
    function setup() {
      fetchMock.mockImplementation(async (_url: string, init?: RequestInit) =>
        init?.method === "POST"
          ? json(pending)
          : json({ connected: false, status: "pending" }),
      );
    }
    beforeEach(() => {
      pending.region = "global";
      pending.verification_url = "https://www.kimi.ai/code/authorize_device";
    });
    afterEach(() => {
      cleanup();
      vi.restoreAllMocks();
    });

    it("announces refused copy and repeats identical successes in the same mounted status", async () => {
      setup();
      const copy = vi
        .spyOn(clipboard, "copyText")
        .mockResolvedValueOnce(false)
        .mockResolvedValue(true);
      render(
        <KimiAuthField
          providerName="kimi"
          mode="subscription"
          region="global"
        />,
      );
      const status = screen.getByRole("status");
      fireEvent.click(screen.getByText("Sign in with Kimi"));
      const button = await screen.findByRole("button", { name: "Copy code" });
      expect(screen.getByRole("status")).toBe(status);
      fireEvent.click(button);
      expect(await screen.findByText("Could not copy code")).toBeTruthy();
      fireEvent.click(button);
      expect(await screen.findByText("Code copied")).toBeTruthy();
      const next = deferred<boolean>();
      copy.mockReturnValueOnce(next.promise);
      fireEvent.click(button);
      expect(status).toBeEmptyDOMElement();
      await act(async () => next.resolve(true));
      await waitFor(() => expect(status).toHaveTextContent("Code copied"));
    });

    it("keeps the newest clipboard result when operations finish out of order", async () => {
      setup();
      const first = deferred<boolean>();
      const second = deferred<boolean>();
      vi.spyOn(clipboard, "copyText")
        .mockReturnValueOnce(first.promise)
        .mockReturnValueOnce(second.promise);
      render(
        <KimiAuthField
          providerName="kimi"
          mode="subscription"
          region="global"
        />,
      );
      fireEvent.click(screen.getByText("Sign in with Kimi"));
      const button = await screen.findByRole("button", { name: "Copy code" });
      fireEvent.click(button);
      fireEvent.click(button);
      await act(async () => second.resolve(true));
      await waitFor(() =>
        expect(screen.getByRole("status")).toHaveTextContent("Code copied"),
      );
      await act(async () => {
        first.resolve(false);
        await new Promise((resolve) => setTimeout(resolve, 20));
      });
      expect(screen.getByRole("status")).toHaveTextContent("Code copied");
    });

    it.each(["cancel", "region", "provider"])(
      "ignores old copy after %s and restart",
      async (change) => {
        setup();
        const old = deferred<boolean>();
        vi.spyOn(clipboard, "copyText")
          .mockReturnValueOnce(old.promise)
          .mockResolvedValue(true);
        const view = render(
          <KimiAuthField
            providerName="kimi"
            mode="subscription"
            region="global"
          />,
        );
        fireEvent.click(screen.getByText("Sign in with Kimi"));
        fireEvent.click(
          await screen.findByRole("button", { name: "Copy code" }),
        );
        if (change === "cancel") {
          fireEvent.click(
            screen.getByRole("button", { name: "Cancel sign-in" }),
          );
          await screen.findByText("Sign in with Kimi");
        } else {
          view.rerender(
            <KimiAuthField
              providerName={change === "provider" ? "other" : "kimi"}
              mode="subscription"
              region={change === "region" ? "china" : "global"}
            />,
          );
          await screen.findByText("Sign in with Kimi");
          if (change === "region")
            ((pending.region = "china"),
              (pending.verification_url =
                "https://www.kimi.com/code/authorize_device"));
        }
        fireEvent.click(screen.getByText("Sign in with Kimi"));
        fireEvent.click(
          await screen.findByRole("button", { name: "Copy code" }),
        );
        expect(await screen.findByText("Code copied")).toBeTruthy();
        await act(async () => {
          old.resolve(false);
          await new Promise((resolve) => setTimeout(resolve, 20));
        });
        expect(screen.getByRole("status")).toHaveTextContent("Code copied");
        pending.region = "global";
        pending.verification_url = "https://www.kimi.ai/code/authorize_device";
      },
    );

    it("moves keyboard focus from the local start to the copy control", async () => {
      setup();
      render(
        <KimiAuthField
          providerName="kimi"
          mode="subscription"
          region="global"
        />,
      );
      const start = screen.getByText("Sign in with Kimi");
      start.focus();
      fireEvent.click(start);
      expect(
        await screen.findByRole("button", { name: "Copy code" }),
      ).toHaveFocus();
    });

    it("does not reclaim focus after the person moves away", async () => {
      const startResponse = deferred<Response>();
      fetchMock.mockImplementation(async (_url: string, init?: RequestInit) =>
        init?.method === "POST"
          ? startResponse.promise
          : json({ connected: false, status: "pending" }),
      );
      render(
        <>
          <button>Elsewhere</button>
          <KimiAuthField
            providerName="kimi"
            mode="subscription"
            region="global"
          />
        </>,
      );
      const start = screen.getByText("Sign in with Kimi");
      start.focus();
      fireEvent.click(start);
      screen.getByText("Elsewhere").focus();
      await act(async () => startResponse.resolve(json(pending)));
      await screen.findByRole("button", { name: "Copy code" });
      expect(screen.getByText("Elsewhere")).toHaveFocus();
    });

    it("leaves the onboarding footer focused", async () => {
      setup();
      let action: Parameters<
        NonNullable<ComponentProps<typeof Field>["action"]>
      >[0] = null;
      render(
        <>
          <button onClick={() => action?.run()}>Footer</button>
          <KimiAuthField
            providerName="kimi"
            mode="subscription"
            region="global"
            hideAction
            accountOnly
            action={(next) => {
              action = next;
            }}
          />
        </>,
      );
      const footer = screen.getByText("Footer");
      footer.focus();
      fireEvent.click(footer);
      await screen.findByRole("button", { name: "Copy code" });
      expect(footer).toHaveFocus();
    });
  });
  it.each([
    ["en", "Sign out of Kimi account"],
    ["ru", "Выйти из аккаунта Kimi"],
  ] as const)(
    "names the account in the sign-out label in %s",
    async (locale, label) => {
      initLocale(locale);
      fetchMock.mockResolvedValue(json({ connected: true, source: "managed" }));
      try {
        render(
          <KimiAuthField
            providerName="kimi"
            mode="subscription"
            region="global"
          />,
        );
        expect(
          await screen.findByRole("button", { name: label }),
        ).toBeEnabled();
      } finally {
        initLocale("en");
      }
    },
  );
  it("disables sign out for CLI credentials without deleting them", async () => {
    fetchMock.mockResolvedValue(json({ connected: true, source: "cli" }));
    render(
      <KimiAuthField providerName="kimi" mode="subscription" region="global" />,
    );
    const button = await screen.findByRole("button", {
      name: "Sign out of Kimi account",
    });
    expect(button).toBeDisabled();
    expect(button.getAttribute("title")).toContain("CLI");
    fireEvent.click(button);
    expect(
      fetchMock.mock.calls.some(([, init]) => init?.method === "DELETE"),
    ).toBe(false);
  });
  it.each([
    { providerName: "other", mode: "subscription", region: "global" },
    { providerName: "kimi", mode: "platform", region: "global" },
    { providerName: "kimi", mode: "subscription", region: "china" },
    {
      providerName: "kimi",
      mode: "subscription",
      region: "global",
      identity: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
    },
  ])(
    "ignores an old start response after changing $providerName $mode $region",
    async (next) => {
      let finish!: (response: Response) => void;
      fetchMock.mockImplementation(async (_url: string, init?: RequestInit) =>
        init?.method === "POST"
          ? new Promise<Response>((resolve) => {
              finish = resolve;
            })
          : json({ connected: false, source: "none" }),
      );
      const view = render(
        <KimiAuthField
          providerName="kimi"
          mode="subscription"
          region="global"
        />,
      );
      fireEvent.click(screen.getByText("Sign in with Kimi"));
      view.rerender(<KimiAuthField {...next} />);
      finish(
        json({
          login_id: "old",
          kimi_identity: "0123456789abcdef0123456789abcdef",
          mode: "subscription",
          region: "global",
          user_code: "OLD-CODE",
          verification_url: "https://www.kimi.ai/code/authorize_device",
          status: "pending",
        }),
      );
      await waitFor(() =>
        expect(
          fetchMock.mock.calls.some(
            ([url, init]) =>
              String(url).includes("/device/old") && init?.method === "DELETE",
          ),
        ).toBe(true),
      );
      expect(screen.queryByDisplayValue("OLD-CODE")).toBeNull();
      expect(screen.queryByText("Signed in with Coddy")).toBeNull();
    },
  );
  it("delivers a generated identity to the live draft", async () => {
    const onIdentity = vi.fn(() => true);
    fetchMock.mockImplementation(async (_url: string, init?: RequestInit) =>
      init?.method === "POST"
        ? json({
            login_id: "x",
            user_code: "1234",
            verification_url: "https://www.kimi.ai/code/authorize_device",
            status: "pending",
            region: "global",
            mode: "subscription",
            kimi_identity: "0123456789abcdef0123456789abcdef",
          })
        : json({ connected: false, source: "none" }),
    );
    render(
      <KimiAuthField
        providerName="kimi"
        mode="subscription"
        region="global"
        onIdentity={onIdentity}
      />,
    );
    fireEvent.click(screen.getByText("Sign in with Kimi"));
    await waitFor(() =>
      expect(onIdentity).toHaveBeenCalledWith(
        "0123456789abcdef0123456789abcdef",
        "",
      ),
    );
  });
  it("uses the current identity for status, start and signout", async () => {
    const id = "0123456789abcdef0123456789abcdef";
    let connected = true;
    fetchMock.mockImplementation(async (url: string, init?: RequestInit) => {
      if (init?.method === "DELETE") {
        connected = false;
        return json({ connected: false, source: "none" });
      }
      if (init?.method === "POST")
        return json({
          login_id: "x",
          user_code: "1234",
          verification_url: "https://www.kimi.ai/code/authorize_device",
          mode: "subscription",
          region: "global",
          kimi_identity: id,
        });
      return json({ connected, source: connected ? "managed" : "none" });
    });
    render(
      <KimiAuthField
        providerName="kimi"
        mode="subscription"
        region="global"
        identity={id}
      />,
    );
    fireEvent.click(
      await screen.findByRole("button", { name: "Sign out of Kimi account" }),
    );
    fireEvent.click(await screen.findByText("Sign in with Kimi"));
    await screen.findByDisplayValue("1234");
    expect(
      fetchMock.mock.calls.some(
        ([url, init]) =>
          init?.method === "DELETE" &&
          String(url).includes(`kimi_identity=${id}`),
      ),
    ).toBe(true);
    expect(
      fetchMock.mock.calls.some(
        ([url, init]) =>
          !init?.method && String(url).includes(`kimi_identity=${id}`),
      ),
    ).toBe(true);
    expect(
      fetchMock.mock.calls.some(
        ([, init]) =>
          init?.method === "POST" &&
          JSON.parse(String(init.body)).kimi_identity === id,
      ),
    ).toBe(true);
  });
  it("cancels a start rejected by the row lifecycle guard", async () => {
    fetchMock.mockImplementation(async (_url: string, init?: RequestInit) =>
      init?.method === "POST"
        ? json({
            login_id: "x",
            user_code: "1234",
            verification_url: "https://www.kimi.ai/code/authorize_device",
            mode: "subscription",
            region: "global",
            kimi_identity: "0123456789abcdef0123456789abcdef",
          })
        : json({ connected: false, source: "none", cancelled: true }),
    );
    render(
      <KimiAuthField
        providerName="kimi"
        mode="subscription"
        region="global"
        onIdentity={() => false}
      />,
    );
    fireEvent.click(screen.getByText("Sign in with Kimi"));
    await waitFor(() =>
      expect(
        fetchMock.mock.calls.some(
          ([url, init]) =>
            String(url).includes("/device/x") && init?.method === "DELETE",
        ),
      ).toBe(true),
    );
    expect(screen.queryByDisplayValue("1234")).toBeNull();
    expect(
      await screen.findByText(
        "The provider changed during sign-in. Start again.",
      ),
    ).toBeTruthy();
  });
  it("abandons the old login locally when durable cancel fails", async () => {
    let finishPoll!: (response: Response) => void;
    fetchMock.mockImplementation(async (url: string, init?: RequestInit) => {
      if (init?.method === "POST")
        return json({
          login_id: "old",
          kimi_identity: "0123456789abcdef0123456789abcdef",
          mode: "subscription",
          region: "global",
          user_code: "1234",
          verification_url: "https://www.kimi.ai/code/authorize_device",
        });
      if (init?.method === "DELETE")
        return new Response("<html>private proxy body</html>", { status: 500 });
      if (String(url).includes("/device/old"))
        return new Promise<Response>((resolve) => {
          finishPoll = resolve;
        });
      return json({ connected: url.includes("region=china"), source: "cli" });
    });
    const view = render(
      <KimiAuthField providerName="kimi" mode="subscription" region="global" />,
    );
    fireEvent.click(screen.getByText("Sign in with Kimi"));
    await screen.findByDisplayValue("1234");
    await waitFor(() => expect(finishPoll).toBeDefined(), { timeout: 3000 });
    view.rerender(
      <KimiAuthField providerName="kimi" mode="subscription" region="china" />,
    );
    expect(await screen.findByText("Using Kimi CLI credentials")).toBeTruthy();
    expect(await screen.findByText(/HTTP 500/)).toBeTruthy();
    await act(async () =>
      finishPoll(
        json({ status: "completed", connected: false, save_required: true }),
      ),
    );
    expect(screen.queryByTestId("kimi-auth-save-required")).toBeNull();
    expect(document.body.textContent).not.toContain("private proxy body");
  });
  it("reports a failed cancellation of a late start response without hiding the new status", async () => {
    let finishStart!: (response: Response) => void;
    fetchMock.mockImplementation(async (url: string, init?: RequestInit) => {
      if (init?.method === "POST")
        return new Promise<Response>((resolve) => {
          finishStart = resolve;
        });
      if (init?.method === "DELETE")
        return new Response("<html>private proxy body</html>", { status: 500 });
      return json({
        connected: String(url).includes("region=china"),
        source: "cli",
      });
    });
    const view = render(
      <KimiAuthField providerName="kimi" mode="subscription" region="global" />,
    );
    fireEvent.click(screen.getByText("Sign in with Kimi"));
    view.rerender(
      <KimiAuthField providerName="kimi" mode="subscription" region="china" />,
    );
    expect(await screen.findByText("Using Kimi CLI credentials")).toBeTruthy();
    await act(async () =>
      finishStart(
        json({
          login_id: "old",
          kimi_identity: "0123456789abcdef0123456789abcdef",
          mode: "subscription",
          region: "global",
          user_code: "1234",
          verification_url: "https://www.kimi.ai/code/authorize_device",
        }),
      ),
    );
    expect(await screen.findByText(/HTTP 500/)).toBeTruthy();
    expect(screen.queryByDisplayValue("1234")).toBeNull();
    expect(document.body.textContent).not.toContain("private proxy body");
  });
  it("keeps the active login cancellable and forbids a second start after poll network failure", async () => {
    fetchMock.mockImplementation(async (url: string, init?: RequestInit) => {
      if (init?.method === "POST")
        return json({
          login_id: "x",
          kimi_identity: "0123456789abcdef0123456789abcdef",
          mode: "subscription",
          region: "global",
          user_code: "1234",
          verification_url: "https://www.kimi.ai/code/authorize_device",
        });
      if (String(url).includes("/device/x") && init?.method !== "DELETE")
        throw new Error("offline");
      return json({ connected: false, source: "none", cancelled: true });
    });
    render(
      <KimiAuthField providerName="kimi" mode="subscription" region="global" />,
    );
    fireEvent.click(screen.getByText("Sign in with Kimi"));
    await screen.findByText("offline", {}, { timeout: 3000 });
    expect(
      screen.getByRole("button", { name: "Cancel sign-in" }),
    ).toBeEnabled();
    expect(screen.queryByText("Sign in with Kimi")).toBeNull();
    expect(
      fetchMock.mock.calls.filter(([, init]) => init?.method === "POST"),
    ).toHaveLength(1);
  });
  it("does not accept an untrusted verification URL", async () => {
    fetchMock.mockImplementation(async (_url: string, init?: RequestInit) =>
      init?.method === "POST"
        ? json({
            login_id: "x",
            kimi_identity: "0123456789abcdef0123456789abcdef",
            mode: "subscription",
            region: "global",
            user_code: "1234",
            verification_url: "https://evil.example/code/authorize_device",
          })
        : json({ connected: false, source: "none" }),
    );
    render(
      <KimiAuthField providerName="kimi" mode="subscription" region="global" />,
    );
    fireEvent.click(screen.getByText("Sign in with Kimi"));
    expect(await screen.findByText(/invalid verification URL/)).toBeTruthy();
    expect(screen.queryByDisplayValue("1234")).toBeNull();
  });
  it("finishes a confirmed unsaved login without claiming it is connected", async () => {
    const ready = vi.fn();
    const connected = vi.fn();
    fetchMock.mockImplementation(async (url: string, init?: RequestInit) =>
      init?.method === "POST"
        ? json({
            login_id: "x",
            kimi_identity: "0123456789abcdef0123456789abcdef",
            mode: "subscription",
            region: "global",
            user_code: "1234",
            verification_url: "https://www.kimi.ai/code/authorize_device",
            status: "pending",
          })
        : url.includes("/device/x") && init?.method !== "DELETE"
          ? json({ status: "completed", connected: false, save_required: true })
          : json({ connected: false, source: "none", cancelled: true }),
    );
    render(
      <KimiAuthField
        providerName="kimi"
        mode="subscription"
        region="global"
        onReadyChange={ready}
        onConnectedChange={connected}
      />,
    );
    fireEvent.click(screen.getByText("Sign in with Kimi"));
    expect(
      await screen.findByText(
        "Sign-in confirmed. Save the provider settings to use it.",
        {},
        { timeout: 3000 },
      ),
    ).toBeTruthy();
    expect(screen.queryByDisplayValue("1234")).toBeNull();
    expect(screen.queryByText("Signed in with Coddy")).toBeNull();
    expect(ready).toHaveBeenLastCalledWith(true);
    expect(connected).not.toHaveBeenCalledWith(true);
  });
  it.each([
    { status: "completed", connected: false },
    { status: "completed", connected: true, save_required: true },
    { status: "unexpected" },
  ])("rejects an ambiguous polling response %#", async (poll) => {
    const ready = vi.fn();
    fetchMock.mockImplementation(async (url: string, init?: RequestInit) =>
      init?.method === "POST"
        ? json({
            login_id: "x",
            kimi_identity: "0123456789abcdef0123456789abcdef",
            mode: "subscription",
            region: "global",
            user_code: "1234",
            verification_url: "https://www.kimi.ai/code/authorize_device",
            status: "pending",
          })
        : url.includes("/device/x") && init?.method !== "DELETE"
          ? json(poll)
          : json({ connected: false, source: "none", cancelled: true }),
    );
    render(
      <KimiAuthField
        providerName="kimi"
        mode="subscription"
        region="global"
        onReadyChange={ready}
      />,
    );
    fireEvent.click(screen.getByText("Sign in with Kimi"));
    expect(
      await screen.findByText(
        "The sign-in response was incomplete or contradictory. Start again.",
        {},
        { timeout: 3000 },
      ),
    ).toBeTruthy();
    expect(ready).not.toHaveBeenCalledWith(true);
    expect(screen.queryByTestId("kimi-auth-save-required")).toBeNull();
  });
  it("ignores a late connected status after an ambiguous poll", async () => {
    let finishStatus!: (value: Response) => void;
    const ready = vi.fn();
    fetchMock.mockImplementation(async (url: string, init?: RequestInit) => {
      if (init?.method === "POST")
        return json({
          login_id: "x",
          kimi_identity: "0123456789abcdef0123456789abcdef",
          mode: "subscription",
          region: "global",
          user_code: "1234",
          verification_url: "https://www.kimi.ai/code/authorize_device",
          status: "pending",
        });
      if (String(url).includes("/device/x") && init?.method !== "DELETE")
        return json({ status: "completed", connected: false });
      if (
        String(url).includes(
          "kimi_identity=0123456789abcdef0123456789abcdef",
        ) &&
        !init?.method
      )
        return new Promise<Response>((resolve) => {
          finishStatus = resolve;
        });
      return json({ connected: false, source: "none", cancelled: true });
    });
    render(
      <KimiAuthField
        providerName="kimi"
        mode="subscription"
        region="global"
        onReadyChange={ready}
      />,
    );
    fireEvent.click(screen.getByText("Sign in with Kimi"));
    await screen.findByText(
      "The sign-in response was incomplete or contradictory. Start again.",
      {},
      { timeout: 3000 },
    );
    expect(finishStatus).toBeDefined();
    finishStatus(json({ connected: true, source: "managed" }));
    await waitFor(() => expect(ready).toHaveBeenLastCalledWith(false));
    expect(screen.queryByText("Signed in with Coddy")).toBeNull();
  });
  it("ignores confirmed polling from the previous region", async () => {
    let finish!: (value: Response) => void;
    const ready = vi.fn();
    fetchMock.mockImplementation(async (url: string, init?: RequestInit) =>
      init?.method === "POST"
        ? json({
            login_id: "x",
            kimi_identity: "0123456789abcdef0123456789abcdef",
            mode: "subscription",
            region: "global",
            user_code: "1234",
            verification_url: "https://www.kimi.ai/code/authorize_device",
            status: "pending",
          })
        : url.includes("/device/x") && init?.method !== "DELETE"
          ? new Promise<Response>((resolve) => {
              finish = resolve;
            })
          : json({ connected: false, source: "none", cancelled: true }),
    );
    const view = render(
      <KimiAuthField
        providerName="kimi"
        mode="subscription"
        region="global"
        onReadyChange={ready}
      />,
    );
    fireEvent.click(screen.getByText("Sign in with Kimi"));
    await waitFor(() => expect(finish).toBeDefined(), { timeout: 3000 });
    view.rerender(
      <KimiAuthField
        providerName="kimi"
        mode="subscription"
        region="china"
        onReadyChange={ready}
      />,
    );
    finish(
      json({ status: "completed", connected: false, save_required: true }),
    );
    await waitFor(() =>
      expect(
        fetchMock.mock.calls.some(
          ([url, init]) =>
            String(url).includes("/device/x") && init?.method === "DELETE",
        ),
      ).toBe(true),
    );
    expect(ready).not.toHaveBeenCalledWith(true);
    expect(screen.queryByTestId("kimi-auth-save-required")).toBeNull();
  });
  it("reports server failure instead of a successful login", async () => {
    fetchMock.mockImplementation(async (url: string, init?: RequestInit) =>
      init?.method === "POST"
        ? json({
            login_id: "x",
            kimi_identity: "0123456789abcdef0123456789abcdef",
            mode: "subscription",
            region: "global",
            user_code: "1234",
            verification_url: "https://www.kimi.ai/code/authorize_device",
            status: "pending",
          })
        : url.includes("/device/x")
          ? json({ status: "failed", error: "authorization failed" })
          : json({ connected: false, source: "none" }),
    );
    render(
      <KimiAuthField providerName="kimi" mode="subscription" region="global" />,
    );
    fireEvent.click(screen.getByText("Sign in with Kimi"));
    expect(
      await screen.findByText("authorization failed", {}, { timeout: 3000 }),
    ).toBeTruthy();
    expect(screen.queryByText("Signed in with Coddy")).toBeNull();
  });
  it("uses the returned CLI status after sign out", async () => {
    fetchMock.mockImplementation(async (_url: string, init?: RequestInit) =>
      init?.method === "DELETE"
        ? json({ connected: true, source: "cli" })
        : json({ connected: true, source: "managed" }),
    );
    render(
      <KimiAuthField providerName="kimi" mode="subscription" region="global" />,
    );
    fireEvent.click(
      await screen.findByRole("button", { name: "Sign out of Kimi account" }),
    );
    expect(await screen.findByText("Using Kimi CLI credentials")).toBeTruthy();
  });
  it("allows retrying cancellation after the server refuses it", async () => {
    let deletes = 0;
    fetchMock.mockImplementation(async (_url: string, init?: RequestInit) => {
      if (init?.method === "POST")
        return json({
          login_id: "x",
          kimi_identity: "0123456789abcdef0123456789abcdef",
          mode: "subscription",
          region: "global",
          user_code: "1234",
          verification_url: "https://www.kimi.ai/code/authorize_device",
          status: "pending",
        });
      if (init?.method === "DELETE")
        return ++deletes === 1
          ? new Response("cancel failed", { status: 500 })
          : json({ cancelled: true });
      return json({ connected: false, source: "none" });
    });
    render(
      <KimiAuthField providerName="kimi" mode="subscription" region="global" />,
    );
    fireEvent.click(screen.getByText("Sign in with Kimi"));
    await screen.findByDisplayValue("1234");
    fireEvent.click(screen.getByRole("button", { name: "Cancel sign-in" }));
    await screen.findByText(/HTTP 500|cancel failed/);
    fireEvent.click(screen.getByRole("button", { name: "Cancel sign-in" }));
    await waitFor(() => expect(deletes).toBe(2));
    expect(screen.queryByDisplayValue("1234")).toBeNull();
  });
  it("cancels a pending attempt on unmount", async () => {
    fetchMock.mockImplementation(async (_url: string, init?: RequestInit) =>
      init?.method === "POST"
        ? json({
            login_id: "x",
            kimi_identity: "0123456789abcdef0123456789abcdef",
            mode: "subscription",
            region: "global",
            user_code: "1234",
            verification_url: "https://www.kimi.ai/code/authorize_device",
            status: "pending",
          })
        : json({ connected: false, source: "none" }),
    );
    const view = render(
      <KimiAuthField providerName="kimi" mode="subscription" region="global" />,
    );
    fireEvent.click(screen.getByText("Sign in with Kimi"));
    await screen.findByDisplayValue("1234");
    view.unmount();
    await waitFor(() =>
      expect(
        fetchMock.mock.calls.some(
          ([url, init]) =>
            String(url).includes("/device/x") && init?.method === "DELETE",
        ),
      ).toBe(true),
    );
  });
});
