import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import {
  act,
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
} from "@testing-library/react";
import { stylesPartial } from "../../stylesSource";
import { I18nProvider } from "../i18n/I18nProvider";
import { initLocale } from "../i18n/i18n";

let respond: (url: string, init?: RequestInit) => Response = () =>
  ({ ok: true, status: 200, json: async () => ({}) }) as Response;
const seen: { url: string; body?: string }[] = [];
let envMode: "local" | "remote" = "local";
// hang makes the server answer never come, which is the state the gate has to
// render something for.
let hang = false;

vi.mock("../env/remoteEnv", async (importOriginal) => {
  const actual = await importOriginal<typeof import("../env/remoteEnv")>();
  return {
    ...actual,
    getEnv: () =>
      envMode === "local"
        ? { mode: "local" }
        : { mode: "remote", baseUrl: "http://box:12345", token: "t" },
    onLocalApiUnauthorized: () => () => {},
    localFetch: (input: RequestInfo | URL, init?: RequestInit) => {
      seen.push({ url: String(input), body: init?.body as string });
      if (hang) {
        return new Promise<Response>(() => {});
      }
      return Promise.resolve(respond(String(input), init));
    },
  };
});

const { AuthGate } = await import("./AuthGate");
const { resetAuthStateForTests } = await import("./authState");

function jsonResponse(status: number, body: unknown): Response {
  return {
    ok: status >= 200 && status < 300,
    status,
    json: async () => body,
  } as Response;
}

function renderGate() {
  return render(
    <I18nProvider>
      <AuthGate>
        <div data-testid="the-app">the app</div>
      </AuthGate>
    </I18nProvider>,
  );
}

beforeEach(() => {
  initLocale("en");
  document.documentElement.dataset.theme = "dark";
  vi.mocked(window.matchMedia).mockImplementation(
    (query: string) =>
      ({
        matches: false,
        media: query,
        onchange: null,
        addListener: vi.fn(),
        removeListener: vi.fn(),
        addEventListener: vi.fn(),
        removeEventListener: vi.fn(),
        dispatchEvent: vi.fn(),
      }) as MediaQueryList,
  );
  resetAuthStateForTests();
  seen.length = 0;
  envMode = "local";
  hang = false;
});

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
  vi.useRealTimers();
});

describe("AuthGate", () => {
  it("renders the app when the server asks for no sign-in", async () => {
    respond = () => jsonResponse(200, { login_required: false });
    renderGate();
    expect(await screen.findByTestId("the-app")).toBeInTheDocument();
  });

  it("renders the sign-in screen instead of the app for an anonymous browser", async () => {
    respond = () =>
      jsonResponse(200, { login_required: true, authenticated: false });
    renderGate();
    expect(await screen.findByTestId("sign-in-screen")).toBeInTheDocument();
    expect(screen.queryByTestId("the-app")).not.toBeInTheDocument();
  });

  it.each([
    [undefined, true],
    [true, true],
    [false, false],
  ])(
    "shows the remember checkbox when allowed (%s)",
    async (available, visible) => {
      respond = () =>
        jsonResponse(200, {
          login_required: true,
          authenticated: false,
          remember_available: available,
        });
      renderGate();
      await screen.findByTestId("sign-in-screen");
      expect(
        screen.queryByRole("checkbox", { name: "Keep me signed in" }) !== null,
      ).toBe(visible);
    },
  );

  it("leaves just the form gap on either side of the remember row", async () => {
    respond = () => jsonResponse(200, { login_required: true });
    const style = document.createElement("style");
    style.textContent = stylesPartial("screens/auth");
    document.head.append(style);
    try {
      renderGate();
      const checkbox = await screen.findByRole("checkbox");
      const row = checkbox.closest("label")!;
      const submit = screen.getByRole("button", { name: "Sign in" });
      expect(row.previousElementSibling).toContainElement(
        screen.getByLabelText("Password"),
      );
      expect(row.nextElementSibling).toBe(submit);
      expect(getComputedStyle(row).marginTop).toBe("0px");
      expect(getComputedStyle(row).marginBottom).toBe("0px");
      expect(getComputedStyle(submit).marginTop).toBe("0px");
    } finally {
      style.remove();
    }
  });

  it("renders the app once the browser is signed in", async () => {
    respond = () =>
      jsonResponse(200, {
        login_required: true,
        authenticated: true,
        user: "operator",
      });
    renderGate();
    expect(await screen.findByTestId("the-app")).toBeInTheDocument();
  });

  it("shows nothing of the app before the server has answered", async () => {
    // Rendering the transcript and then yanking it away to a sign-in form
    // reads as a glitch, so the gate waits out the one round trip.
    hang = true;
    const { container } = renderGate();
    expect(container.querySelector(".auth-boot")).not.toBeNull();
    expect(screen.queryByTestId("the-app")).not.toBeInTheDocument();
    expect(screen.queryByTestId("sign-in-screen")).not.toBeInTheDocument();
  });

  it("leaves a remote environment alone, which authenticates with a token", async () => {
    // Cookies from this origin never travel to a remote, so gating it here
    // would only hide an app that works.
    envMode = "remote";
    renderGate();
    expect(await screen.findByTestId("the-app")).toBeInTheDocument();
    expect(seen).toHaveLength(0);
  });

  it("treats a server that cannot answer as one that wants no sign-in", async () => {
    respond = () => {
      throw new Error("connection refused");
    };
    renderGate();
    expect(await screen.findByTestId("the-app")).toBeInTheDocument();
  });

  it("shows the external sign-in when the server reports OIDC", async () => {
    respond = () =>
      jsonResponse(200, {
        login_required: true,
        authenticated: false,
        oidc_enabled: true,
      });
    renderGate();
    expect(await screen.findByTestId("sign-in-screen")).toBeInTheDocument();
    expect(screen.getByTestId("oidc-start")).toBeInTheDocument();
    expect(screen.queryByTestId("the-app")).not.toBeInTheDocument();
  });

  it("lets the app through once the external sign-in has happened", async () => {
    respond = () =>
      jsonResponse(200, {
        login_required: true,
        authenticated: true,
        oidc_enabled: true,
        user: "operator",
      });
    renderGate();
    expect(await screen.findByTestId("the-app")).toBeInTheDocument();
    expect(screen.queryByTestId("sign-in-screen")).not.toBeInTheDocument();
  });
});

describe("SignInScreen under external sign-in", () => {
  it("shows one link to the issuer and none of the local credential routes", async () => {
    respond = () =>
      jsonResponse(200, {
        login_required: true,
        authenticated: false,
        oidc_enabled: true,
        second_factor: "totp",
        telegram_login: true,
        browser_login: true,
      });
    renderGate();
    await screen.findByTestId("sign-in-screen");
    const start = screen.getByTestId("oidc-start");
    expect(start.tagName).toBe("A");
    expect(start).toHaveAttribute("href", "/coddy/auth/oidc/start");
    expect(document.querySelector("form")).toBeNull();
    expect(screen.queryByLabelText("Password")).not.toBeInTheDocument();
    expect(screen.queryByLabelText("User")).not.toBeInTheDocument();
    expect(screen.queryByLabelText("One-time code")).not.toBeInTheDocument();
    expect(screen.queryByLabelText("Backup code")).not.toBeInTheDocument();
    expect(screen.queryByTestId("telegram-note")).not.toBeInTheDocument();
    expect(document.querySelector(".auth-enrollment-qr")).toBeNull();
    expect(screen.getByTestId("auth-wordmark")).toHaveTextContent(
      "Coddy agent",
    );
    expect(screen.queryByRole("img")).not.toBeInTheDocument();
    // The only call a screen like this may make is the state read itself.
    expect(seen).toEqual([{ url: "/coddy/auth/me", body: undefined }]);
  });
});

describe("SignInScreen", () => {
  it("sends the credentials and opens the app on success", async () => {
    const reload = vi.fn();
    Object.defineProperty(window, "location", {
      configurable: true,
      value: { ...window.location, reload },
    });
    let signedIn = false;
    respond = (url) => {
      if (url === "/coddy/auth/login") {
        signedIn = true;
        return jsonResponse(200, { ok: true, user: "operator" });
      }
      return jsonResponse(200, {
        login_required: true,
        authenticated: signedIn,
      });
    };
    renderGate();
    await screen.findByTestId("sign-in-screen");

    fireEvent.change(screen.getByLabelText("User"), {
      target: { value: "operator" },
    });
    fireEvent.change(screen.getByLabelText("Password"), {
      target: { value: "correct-horse" },
    });
    fireEvent.click(screen.getByRole("button", { name: "Sign in" }));

    await waitFor(() => expect(reload).toHaveBeenCalled());
    const post = seen.find((s) => s.url === "/coddy/auth/login");
    expect(post?.body).toBe(
      JSON.stringify({ user: "operator", password: "correct-horse" }),
    );
  });

  it("issues only one login request for a rapid double submit", async () => {
    respond = () =>
      jsonResponse(200, { login_required: true, authenticated: false });
    renderGate();
    await screen.findByTestId("sign-in-screen");
    fireEvent.change(screen.getByLabelText("User"), {
      target: { value: "operator" },
    });
    fireEvent.change(screen.getByLabelText("Password"), {
      target: { value: "correct-horse" },
    });
    hang = true;
    const form = document.querySelector("form")!;

    act(() => {
      fireEvent.submit(form);
      fireEvent.submit(form);
    });

    expect(seen.filter((s) => s.url === "/coddy/auth/login")).toHaveLength(1);
    expect(screen.getByRole("button", { name: "Signing in…" })).toBeDisabled();
  });

  it("asks for a 24-hour cookie only when remember me is checked", async () => {
    respond = () =>
      jsonResponse(200, { login_required: true, authenticated: false });
    renderGate();
    await screen.findByTestId("sign-in-screen");
    fireEvent.change(screen.getByLabelText("User"), {
      target: { value: "operator" },
    });
    fireEvent.change(screen.getByLabelText("Password"), {
      target: { value: "correct-horse" },
    });
    fireEvent.click(screen.getByLabelText("Keep me signed in"));
    fireEvent.click(screen.getByRole("button", { name: "Sign in" }));
    await waitFor(() =>
      expect(seen.find((s) => s.url === "/coddy/auth/login")?.body).toBe(
        JSON.stringify({
          user: "operator",
          password: "correct-horse",
          remember: true,
        }),
      ),
    );
  });

  // A page embedded in another site (Telegram Web runs a Mini App in an
  // iframe) gets the cookie of a sign-in the server accepted, and the browser
  // does not send it back. A reload would only bring the form back with no
  // word of why; the screen says what happened and offers a tab of its own.
  it("says the browser did not keep the sign-in when the session does not come back", async () => {
    const reload = vi.fn();
    Object.defineProperty(window, "location", {
      configurable: true,
      value: {
        ...window.location,
        reload,
        href: "https://coddy.example.com/#/s/sess_1",
      },
    });
    respond = (url) => {
      if (url === "/coddy/auth/login") {
        return jsonResponse(200, { ok: true, user: "operator" });
      }
      return jsonResponse(200, { login_required: true, authenticated: false });
    };
    renderGate();
    await screen.findByTestId("sign-in-screen");
    fireEvent.change(screen.getByLabelText("User"), {
      target: { value: "operator" },
    });
    fireEvent.change(screen.getByLabelText("Password"), {
      target: { value: "correct-horse" },
    });
    fireEvent.click(screen.getByRole("button", { name: "Sign in" }));

    const alert = await screen.findByRole("alert");
    expect(alert).toHaveTextContent("did not keep it");
    const link = screen.getByRole("link", {
      name: "Open Coddy in a tab of its own",
    });
    expect(link).toHaveAttribute(
      "href",
      "https://coddy.example.com/#/s/sess_1",
    );
    expect(link).toHaveAttribute("target", "_blank");
    expect(reload).not.toHaveBeenCalled();
  });

  it("says the credentials were wrong and clears the password", async () => {
    respond = (url) => {
      if (url === "/coddy/auth/login") {
        return jsonResponse(401, { error: "invalid credentials" });
      }
      return jsonResponse(200, { login_required: true, authenticated: false });
    };
    renderGate();
    await screen.findByTestId("sign-in-screen");

    fireEvent.change(screen.getByLabelText("User"), {
      target: { value: "operator" },
    });
    const password = screen.getByLabelText("Password");
    fireEvent.change(password, { target: { value: "wrong" } });
    fireEvent.click(screen.getByRole("button", { name: "Sign in" }));

    expect(await screen.findByRole("alert")).toHaveTextContent(
      "Wrong user or password.",
    );
    expect(password).toHaveValue("");
    // ...and the app is still not rendered.
    expect(screen.queryByTestId("the-app")).not.toBeInTheDocument();
  });

  it("keeps the code field and enrollment material off the password step", async () => {
    respond = () =>
      jsonResponse(200, {
        login_required: true,
        second_factor: "totp",
        authenticated: false,
      });
    renderGate();
    await screen.findByTestId("sign-in-screen");
    expect(screen.queryByTestId("sign-in-code")).not.toBeInTheDocument();
    expect(screen.queryByLabelText("One-time code")).not.toBeInTheDocument();
    expect(document.querySelector(".auth-enrollment-qr")).toBeNull();
    expect(screen.queryByText(/secret|qr code/i)).not.toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Sign in" })).toBeDisabled();
  });

  it("shows the second step only after a password challenge and verifies the code", async () => {
    const reload = vi.fn();
    Object.defineProperty(window, "location", {
      configurable: true,
      value: { ...window.location, reload },
    });
    let signedIn = false;
    respond = (url) => {
      if (url === "/coddy/auth/login") {
        return jsonResponse(200, {
          second_factor: "totp",
          challenge: "challenge-1",
        });
      }
      if (url === "/coddy/auth/login/verify") {
        signedIn = true;
        return jsonResponse(200, { ok: true, user: "operator" });
      }
      return jsonResponse(200, {
        login_required: true,
        second_factor: "totp",
        authenticated: signedIn,
      });
    };
    renderGate();
    await screen.findByTestId("sign-in-screen");

    fireEvent.change(screen.getByLabelText("User"), {
      target: { value: "operator" },
    });
    fireEvent.change(screen.getByLabelText("Password"), {
      target: { value: "correct-horse" },
    });
    fireEvent.click(screen.getByRole("button", { name: "Sign in" }));

    expect(
      await screen.findByRole("heading", { name: "Two-step verification" }),
    ).toBeInTheDocument();
    expect(screen.getByText("Step 2 of 2")).toBeInTheDocument();
    expect(screen.queryByLabelText("Password")).not.toBeInTheDocument();
    const code = screen.getByLabelText("One-time code");
    expect(code).toHaveAttribute("autocomplete", "one-time-code");
    expect(code).toHaveAttribute("inputmode", "numeric");
    expect(code).toHaveAttribute("maxlength", "6");
    expect(screen.getByTestId("sign-in-period")).toBeInTheDocument();
    expect(document.querySelector(".auth-enrollment-qr")).toBeNull();
    fireEvent.change(code, { target: { value: "123456" } });
    fireEvent.click(screen.getByRole("button", { name: "Verify and sign in" }));

    await waitFor(() => expect(reload).toHaveBeenCalled());
    const post = seen.find((s) => s.url === "/coddy/auth/login/verify");
    expect(post?.body).toBe(
      JSON.stringify({
        challenge: "challenge-1",
        code: "123456",
      }),
    );
  });

  it("clears a refused code and returns to the password step without retrying", async () => {
    respond = (url) => {
      if (url === "/coddy/auth/login") {
        return jsonResponse(200, {
          second_factor: "totp",
          challenge: "challenge-1",
        });
      }
      if (url === "/coddy/auth/login/verify") {
        return jsonResponse(401, { error: "invalid or used challenge" });
      }
      return jsonResponse(200, {
        login_required: true,
        second_factor: "totp",
        authenticated: false,
      });
    };
    renderGate();
    await screen.findByTestId("sign-in-screen");
    fireEvent.change(screen.getByLabelText("User"), {
      target: { value: "operator" },
    });
    fireEvent.change(screen.getByLabelText("Password"), {
      target: { value: "correct-horse" },
    });
    fireEvent.click(screen.getByRole("button", { name: "Sign in" }));
    fireEvent.change(await screen.findByLabelText("One-time code"), {
      target: { value: "000000" },
    });
    fireEvent.click(screen.getByRole("button", { name: "Verify and sign in" }));

    expect(await screen.findByRole("alert")).toHaveTextContent(
      "The code was not accepted. Enter your password to try again.",
    );
    expect(screen.getByLabelText("Password")).toHaveValue("");
    expect(screen.queryByLabelText("One-time code")).not.toBeInTheDocument();
    expect(
      seen.filter((s) => s.url === "/coddy/auth/login/verify"),
    ).toHaveLength(1);
  });

  it("accepts a formatted backup code and offers a way back to the authenticator", async () => {
    const reload = vi.fn();
    Object.defineProperty(window, "location", {
      configurable: true,
      value: { ...window.location, reload },
    });
    let signedIn = false;
    respond = (url) => {
      if (url === "/coddy/auth/login") {
        return jsonResponse(200, {
          second_factor: "totp",
          challenge: "challenge-1",
        });
      }
      if (url === "/coddy/auth/login/verify") {
        signedIn = true;
        return jsonResponse(200, { ok: true, user: "operator" });
      }
      return jsonResponse(200, {
        login_required: true,
        authenticated: signedIn,
      });
    };
    renderGate();
    await screen.findByTestId("sign-in-screen");
    fireEvent.change(screen.getByLabelText("User"), {
      target: { value: "operator" },
    });
    fireEvent.change(screen.getByLabelText("Password"), {
      target: { value: "correct-horse" },
    });
    fireEvent.click(screen.getByRole("button", { name: "Sign in" }));
    fireEvent.click(
      await screen.findByRole("button", { name: "Use a backup code" }),
    );

    const backup = screen.getByLabelText("Backup code");
    expect(backup).toHaveAttribute("autocomplete", "one-time-code");
    expect(
      screen.getByRole("button", { name: "Use an authenticator code" }),
    ).toBeInTheDocument();
    fireEvent.click(
      screen.getByRole("button", { name: "Use an authenticator code" }),
    );
    expect(screen.getByLabelText("One-time code")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Use a backup code" }));
    fireEvent.change(screen.getByLabelText("Backup code"), {
      target: { value: "8F3K-92M Q7X" },
    });
    fireEvent.click(screen.getByRole("button", { name: "Verify and sign in" }));
    await waitFor(() => expect(reload).toHaveBeenCalled());
    expect(seen.find((s) => s.url === "/coddy/auth/login/verify")?.body).toBe(
      JSON.stringify({ challenge: "challenge-1", code: "8F3K-92M Q7X" }),
    );
  });

  it("back returns to the password step without preserving the challenge", async () => {
    let challenge = 0;
    respond = (url) => {
      if (url === "/coddy/auth/login") {
        challenge += 1;
        return jsonResponse(200, {
          second_factor: "totp",
          challenge: `challenge-${challenge}`,
        });
      }
      return jsonResponse(200, {
        login_required: true,
        authenticated: false,
      });
    };
    renderGate();
    await screen.findByTestId("sign-in-screen");
    fireEvent.change(screen.getByLabelText("User"), {
      target: { value: "operator" },
    });
    fireEvent.change(screen.getByLabelText("Password"), {
      target: { value: "correct-horse" },
    });
    fireEvent.click(screen.getByRole("button", { name: "Sign in" }));
    await screen.findByLabelText("One-time code");

    fireEvent.click(screen.getByRole("button", { name: "Back to login" }));
    expect(screen.getByLabelText("Password")).toHaveValue("");
    expect(screen.queryByLabelText("One-time code")).not.toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Sign in" })).toBeDisabled();
    fireEvent.change(screen.getByLabelText("Password"), {
      target: { value: "fresh-password" },
    });
    fireEvent.click(screen.getByRole("button", { name: "Sign in" }));
    expect(await screen.findByLabelText("One-time code")).toBeInTheDocument();
    expect(seen.filter((s) => s.url === "/coddy/auth/login")).toHaveLength(2);
    expect(
      seen.filter((s) => s.url === "/coddy/auth/login/verify"),
    ).toHaveLength(0);
  });

  it("keeps a challenge after status 0 so the reader can retry intentionally", async () => {
    const reload = vi.fn();
    Object.defineProperty(window, "location", {
      configurable: true,
      value: { ...window.location, reload },
    });
    let offline = true;
    let signedIn = false;
    respond = (url) => {
      if (url === "/coddy/auth/login") {
        return jsonResponse(200, {
          second_factor: "totp",
          challenge: "challenge-1",
        });
      }
      if (url === "/coddy/auth/login/verify") {
        if (offline) throw new Error("network down");
        signedIn = true;
        return jsonResponse(200, { ok: true, user: "operator" });
      }
      return jsonResponse(200, {
        login_required: true,
        authenticated: signedIn,
      });
    };
    renderGate();
    await screen.findByTestId("sign-in-screen");
    fireEvent.change(screen.getByLabelText("User"), {
      target: { value: "operator" },
    });
    fireEvent.change(screen.getByLabelText("Password"), {
      target: { value: "correct-horse" },
    });
    fireEvent.click(screen.getByRole("button", { name: "Sign in" }));
    fireEvent.change(await screen.findByLabelText("One-time code"), {
      target: { value: "123456" },
    });
    fireEvent.click(screen.getByRole("button", { name: "Verify and sign in" }));

    expect(await screen.findByRole("alert")).toHaveTextContent(
      "The server did not answer",
    );
    expect(screen.getByLabelText("One-time code")).toHaveValue("");
    expect(screen.queryByLabelText("Password")).not.toBeInTheDocument();
    expect(
      seen.filter((s) => s.url === "/coddy/auth/login/verify"),
    ).toHaveLength(1);

    offline = false;
    fireEvent.change(screen.getByLabelText("One-time code"), {
      target: { value: "654321" },
    });
    fireEvent.click(screen.getByRole("button", { name: "Verify and sign in" }));
    await waitFor(() => expect(reload).toHaveBeenCalled());
    const attempts = seen.filter((s) => s.url === "/coddy/auth/login/verify");
    expect(attempts).toHaveLength(2);
    expect(attempts[1]?.body).toBe(
      JSON.stringify({ challenge: "challenge-1", code: "654321" }),
    );
  });

  it("shrinks the authenticator period with its seconds label", async () => {
    const now = vi.spyOn(Date, "now").mockReturnValue(5000);
    respond = (url) => {
      if (url === "/coddy/auth/login") {
        return jsonResponse(200, {
          second_factor: "totp",
          challenge: "challenge-1",
        });
      }
      return jsonResponse(200, {
        login_required: true,
        authenticated: false,
      });
    };
    renderGate();
    await screen.findByTestId("sign-in-screen");
    fireEvent.change(screen.getByLabelText("User"), {
      target: { value: "operator" },
    });
    fireEvent.change(screen.getByLabelText("Password"), {
      target: { value: "correct-horse" },
    });
    fireEvent.click(screen.getByRole("button", { name: "Sign in" }));
    await screen.findByTestId("sign-in-period");

    const fill = document.querySelector<HTMLElement>(".auth-period-fill")!;
    expect(fill.style.width).toBe(`${(25 / 30) * 100}%`);
    expect(screen.getByTestId("sign-in-period")).toHaveTextContent("25");
    now.mockReturnValue(6000);
    await waitFor(() => {
      expect(parseFloat(fill.style.width)).toBeLessThan((25 / 30) * 100);
      expect(screen.getByTestId("sign-in-period")).toHaveTextContent("24");
    });
  });

  it("names the misconfiguration when the form has no account behind it", async () => {
    respond = (url) => {
      if (url === "/coddy/auth/login") {
        return jsonResponse(503, { error: "no account" });
      }
      return jsonResponse(200, { login_required: true, authenticated: false });
    };
    renderGate();
    await screen.findByTestId("sign-in-screen");
    fireEvent.change(screen.getByLabelText("User"), {
      target: { value: "operator" },
    });
    fireEvent.change(screen.getByLabelText("Password"), {
      target: { value: "whatever" },
    });
    fireEvent.click(screen.getByRole("button", { name: "Sign in" }));
    expect(await screen.findByRole("alert")).toHaveTextContent("set-password");
  });

  it("shows the product name as plain text instead of an image", async () => {
    respond = () =>
      jsonResponse(200, { login_required: true, authenticated: false });
    renderGate();
    await screen.findByTestId("sign-in-screen");
    const wordmark = screen.getByTestId("auth-wordmark");
    expect(wordmark.tagName).toBe("DIV");
    expect(wordmark).toHaveTextContent("Coddy agent");
    expect(screen.queryByRole("img")).not.toBeInTheDocument();
  });

  it("will not submit an empty form", async () => {
    respond = () =>
      jsonResponse(200, { login_required: true, authenticated: false });
    renderGate();
    await screen.findByTestId("sign-in-screen");
    expect(screen.getByRole("button", { name: "Sign in" })).toBeDisabled();
  });
});

describe("SignInScreen after a Telegram Mini App sign-in", () => {
  afterEach(() => {
    cleanup();
    resetAuthStateForTests();
  });

  async function renderWith(state: Partial<import("./authState").AuthState>) {
    const { setAuthState, snapshotAuth } = await import("./authState");
    const { SignInScreen } = await import("./SignInScreen");
    setAuthState({ ...snapshotAuth(), loaded: true, ...state });
    initLocale("en");
    render(
      <I18nProvider>
        <SignInScreen />
      </I18nProvider>,
    );
  }

  it("asks to reopen the Mini App above the password form", async () => {
    await renderWith({ loginRequired: true, telegramProblem: "retry" });
    expect(screen.getByTestId("telegram-note").textContent).toMatch(
      /open it again/,
    );
    expect(document.querySelector("form")).not.toBeNull();
  });

  it("offers a tab of its own instead of a useless form when the session was not kept", async () => {
    await renderWith({ loginRequired: false, telegramProblem: "not_kept" });
    expect(document.querySelector("form")).toBeNull();
    expect(screen.getByRole("link").getAttribute("target")).toBe("_blank");
  });
});

it("keeps login password visibility across remounts", async () => {
  respond = () =>
    jsonResponse(200, { login_required: true, authenticated: false });
  const first = renderGate();
  await screen.findByTestId("sign-in-screen");
  expect(screen.getByLabelText("Password")).toHaveAttribute("type", "password");
  fireEvent.click(screen.getByRole("button", { name: "Show password" }));
  expect(screen.getByLabelText("Password")).toHaveAttribute("type", "text");
  first.unmount();
  renderGate();
  await screen.findByTestId("sign-in-screen");
  expect(screen.getByLabelText("Password")).toHaveAttribute("type", "text");
  fireEvent.click(screen.getByRole("button", { name: "Hide password" }));
});

it("binds the sign-in wordmark color to the theme text token", () => {
  const css = stylesPartial("screens/auth");
  expect(css.match(/\.auth-wordmark\s*\{[^}]*\}/)?.[0]).toMatch(
    /color:\s*var\(--text\)/,
  );
});
