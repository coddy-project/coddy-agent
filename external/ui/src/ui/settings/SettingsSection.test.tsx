import React from "react";
import { afterEach, describe, expect, test, vi } from "vitest";
import {
  act,
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from "@testing-library/react";
import {
  SettingsRowAlterContext,
  renameSettingsRow,
} from "../extensions/settingsRowAlter";
import { SettingsSection, overrideTexts } from "./SettingsSection";
import type { JsonSchema } from "./SchemaForm";
import {
  buildSettingsSearchIndex,
  searchSettings,
  type SettingsSearchEntry,
} from "./settingsSearch";
import {
  AGENT_SCHEMA,
  RELAY_SCHEMA,
  applyPage,
  configFromSchema,
  openSettings,
  resetPage,
} from "./settingsServer.fakes";
import {
  drawingDifferences,
  drawnBoxes,
  drawnLegends,
  legendsOutsideTheIndex,
  type DrawnBox,
  type DrawnLegend,
} from "./settingsDrawing.fakes";
import {
  deriveSettingsSections,
  landmarkAnchor,
  type SectionDescriptor,
} from "./settingsSections";
import { fakeStatus } from "./systemStatus.fakes";
import { initLocale, setLocale, translate } from "../i18n/i18n";
import { messagesEn } from "../i18n/messages/en";
import { messagesRu } from "../i18n/messages/ru";

afterEach(() => {
  cleanup();
  initLocale("en");
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
  resetPage();
});

const providersSection: SectionDescriptor = {
  id: "providers",
  label: "LLM providers",
  kind: "array",
  schemaKey: "providers",
  labelField: "name",
};

const rootSchema: JsonSchema = {
  type: "object",
  properties: {
    providers: {
      type: "array",
      title: "LLM providers",
      items: {
        type: "object",
        properties: {
          name: { type: "string", title: "Provider name" },
          type: {
            type: "string",
            title: "Provider type",
            enum: [
              "openai",
              "anthropic",
              "neuraldeep",
              "opencode",
              "codex",
              "devin",
              "kimi",
              "acp",
            ],
          },
          acp: {
            type: "object",
            title: "ACP agent",
            properties: {
              command: { type: "string", title: "Command" },
              args: {
                type: "array",
                title: "Arguments",
                items: { type: "string" },
              },
              modes: {
                type: "object",
                title: "Agent modes",
                properties: {
                  plan: { type: "string", title: "In plan mode" },
                },
              },
            },
          },
          mode: {
            type: "string",
            title: "Kimi mode",
            enum: ["", "subscription", "platform"],
          },
          region: {
            type: "string",
            title: "Kimi region",
            enum: ["", "global", "china"],
          },
          api_base: { type: "string", title: "API base URL" },
          user_agent: {
            type: "string",
            title: "User-Agent",
            enum: ["", "openai", "anthropic", "coddy"],
            default: "",
          },
          cache_ttl: {
            type: "string",
            title: "Prompt cache TTL",
            enum: ["", "5m", "1h"],
            default: "",
          },
          api_key: { type: "string", title: "API key" },
          api_key_command: { type: "string", title: "API key command" },
          proxy: { type: "string", title: "Proxy URL" },
        },
        "x-coddy-property-order": [
          "name",
          "type",
          "region",
          "mode",
          "acp",
          "api_base",
          "user_agent",
          "cache_ttl",
          "api_key",
          "api_key_command",
          "proxy",
        ],
      },
    },
  },
};

function Harness(props: {
  provider?: Record<string, unknown>;
  /** Sees every document the section writes. */
  onDoc?: (doc: Record<string, unknown>) => void;
}) {
  const [doc, setDoc] = React.useState<Record<string, unknown>>({
    providers: [
      props.provider ?? {
        name: "neuraldeep",
        type: "neuraldeep",
        api_base: "",
        api_key: "",
      },
    ],
  });
  return (
    <SettingsSection
      section={providersSection}
      schema={rootSchema}
      doc={doc}
      setDoc={(next) => {
        props.onDoc?.(next);
        setDoc(next);
      }}
    />
  );
}

/** The proxy, the timeout and the credential command live in the folded
 * Advanced settings fieldset of a provider form; open it. */
function openAdvanced() {
  fireEvent.click(screen.getByTestId("settings-group-advanced-toggle"));
}

/** The proxy setting of the first provider row of a settings document. */
function firstProxy(doc: Record<string, unknown>): unknown {
  const rows = doc.providers as Record<string, unknown>[] | undefined;
  return rows?.[0]?.proxy;
}

test("Kimi subscription exposes account sign-in in Settings and hides it in platform mode", async () => {
  vi.stubGlobal(
    "fetch",
    vi.fn(
      async () =>
        new Response(JSON.stringify({ connected: false, source: "none" }), {
          status: 200,
        }),
    ),
  );
  const onDoc = vi.fn();
  render(
    <Harness
      onDoc={onDoc}
      provider={{
        name: "kimi",
        type: "kimi",
        mode: "subscription",
        region: "china",
      }}
    />,
  );
  fireEvent.click(screen.getByTestId("settings-master-item-0"));
  const account = await screen.findByTestId("kimi-auth-field");
  const mode = screen.getByRole("combobox", { name: "Kimi mode" });
  const region = screen.getByRole("combobox", { name: "Kimi region" });
  expect(mode).toHaveValue("Kimi Code");
  expect(region).toHaveValue("kimi.com");
  for (const input of [mode, region]) {
    const combo = input.closest(".settings-combobox");
    expect(combo).not.toBeNull();
    expect(
      combo?.querySelector(".settings-combobox-toggle svg"),
    ).not.toBeNull();
  }
  expect(
    region.compareDocumentPosition(mode) & Node.DOCUMENT_POSITION_FOLLOWING,
  ).toBeTruthy();
  const service = mode.closest(".settings-row");
  expect(service?.nextElementSibling).toBe(account);
  expect(screen.getByText("Sign in with Kimi")).toBeTruthy();
  fireEvent.click(screen.getByRole("combobox", { name: "Kimi mode" }));
  fireEvent.mouseDown(screen.getByRole("option", { name: "Kimi Platform" }));
  expect(screen.queryByTestId("kimi-auth-field")).toBeNull();
  expect(onDoc).toHaveBeenLastCalledWith(
    expect.objectContaining({
      providers: [
        expect.objectContaining({ mode: "platform", region: "china" }),
      ],
    }),
  );
});

test("OpenCode keeps its gateway picker and indexes its displayed description", async () => {
  const provider = {
    name: "opencode",
    type: "opencode",
    api_base: "",
    api_key: "",
  };
  const onDoc = vi.fn();
  render(<Harness provider={provider} onDoc={onDoc} />);
  fireEvent.click(screen.getByTestId("settings-master-item-0"));
  const base = screen.getByTestId("opencode-api-base") as HTMLSelectElement;
  expect(base.value).toBe("https://opencode.ai/inference/go/v1");
  expect([...base.options].map((option) => option.value)).toEqual([
    "https://opencode.ai/inference/go/v1",
    "https://opencode.ai/inference/v1",
  ]);
  fireEvent.change(base, {
    target: { value: "https://opencode.ai/inference/v1" },
  });
  expect(base.value).toBe("https://opencode.ai/inference/v1");
  expect(onDoc.mock.lastCall?.[0].providers[0].api_base).toBe(base.value);
  const index = buildSettingsSearchIndex({
    sections: [providersSection],
    schema: rootSchema,
    doc: { providers: [provider] },
  });
  const entry = index.find((entry) => entry.keyPath === "providers[].api_base");
  expect(entry?.descriptions).toContain(
    translate("openCodeApiBase.description"),
  );
});

test("OpenCode replaces a stored api_base that is not a gateway", async () => {
  // The select shows the gateway requests actually use, and the note says the
  // stored value is not it. Picking the gateway on display has to write it: an
  // option that is already selected fires no change event, so a select that
  // pretends the default is chosen leaves the stale value in the document.
  const onDoc = vi.fn();
  render(
    <Harness
      provider={{
        name: "opencode",
        type: "opencode",
        api_base: "https://example.invalid/v1",
        api_key: "",
      }}
      onDoc={onDoc}
    />,
  );
  fireEvent.click(screen.getByTestId("settings-master-item-0"));

  const base = screen.getByTestId("opencode-api-base") as HTMLSelectElement;
  await waitFor(() => {
    expect(base.value).toBe("");
  });
  expect(document.body.textContent).toContain(
    "The saved api_base https://example.invalid/v1 is not an OpenCode gateway",
  );

  fireEvent.change(base, {
    target: { value: "https://opencode.ai/inference/go/v1" },
  });
  await waitFor(() => {
    expect(onDoc.mock.lastCall?.[0].providers[0].api_base).toBe(
      "https://opencode.ai/inference/go/v1",
    );
  });
});

// The @ui scenario of features/opencode_login.feature. The login belongs to
// the account, as in the OpenCode client, so the request names the unsaved
// proxy and no gateway: the row's api_base alone decides where requests go.
test("OpenCode account sign-in uses the unsaved proxy", async () => {
  let approved = false;
  const fetchMock = vi.fn(
    async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input);
      if (url.endsWith("/opencode-auth/device") && init?.method === "POST") {
        return {
          ok: true,
          json: async () => ({
            login_id: "oc-login",
            user_code: "OPEN-CODE",
            verification_url: "https://opencode.ai/console/device",
            status: "pending",
          }),
        };
      }
      if (url.endsWith("/device/oc-login")) {
        approved = true;
        return {
          ok: true,
          json: async () => ({ status: "completed", connected: true }),
        };
      }
      if (init?.method === "DELETE") {
        approved = false;
      }
      return {
        ok: true,
        json: async () => ({
          connected: approved,
          organization: approved ? "Test Org" : "",
          source: approved ? "oauth" : "none",
        }),
      };
    },
  );
  vi.stubGlobal("fetch", fetchMock);
  const open = vi.spyOn(window, "open").mockImplementation(() => null);
  render(
    <Harness
      provider={{
        name: "opencode",
        type: "opencode",
        api_base: "https://opencode.ai/inference/v1",
        proxy: "http://proxy.example:8080",
      }}
    />,
  );
  fireEvent.click(screen.getByTestId("settings-master-item-0"));
  expect(screen.getByTestId("opencode-api-base")).toBeInTheDocument();
  fireEvent.click(await screen.findByTestId("opencode-auth-sign-in"));
  expect(await screen.findByText("OPEN-CODE")).toBeInTheDocument();
  expect(fetchMock).toHaveBeenCalledWith(
    "/coddy/providers/opencode/opencode-auth/device",
    expect.objectContaining({
      body: JSON.stringify({
        proxy: "http://proxy.example:8080",
      }),
    }),
  );
  // The code is what the operator compares with Console, so the confirmation
  // page is a link beside it and never takes the screen on its own.
  expect(open).not.toHaveBeenCalled();
  expect(
    screen.getByRole("link", { name: "Open sign-in page" }),
  ).toHaveAttribute("href", "https://opencode.ai/console/device");
  expect(
    await screen.findByText(
      /Signed in to OpenCode \(Test Org\)/,
      {},
      { timeout: 2000 },
    ),
  ).toBeInTheDocument();
  fireEvent.click(screen.getByRole("button", { name: "Sign Out" }));
  expect(
    await screen.findByTestId("opencode-auth-sign-in"),
  ).toBeInTheDocument();
});

test("Devin account sign-in uses the unsaved proxy and callback paste", async () => {
  let approved = false;
  const fetchMock = vi.fn(
    async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input);
      if (url.endsWith("/devin-auth/device") && init?.method === "POST") {
        return {
          ok: true,
          json: async () => ({
            login_id: "devin-login",
            verification_url: "https://devin.example/login",
            status: "pending",
          }),
        };
      }
      if (url.endsWith("/device/devin-login/paste")) {
        return { ok: true, json: async () => ({ status: "pending" }) };
      }
      if (url.endsWith("/device/devin-login")) {
        approved = true;
        return {
          ok: true,
          json: async () => ({ status: "completed", connected: true }),
        };
      }
      if (init?.method === "DELETE") {
        approved = false;
      }
      return {
        ok: true,
        json: async () => ({
          connected: approved,
          source: approved ? "coddy" : "none",
          email: approved ? "dev@example.com" : undefined,
        }),
      };
    },
  );
  vi.stubGlobal("fetch", fetchMock);
  const open = vi.spyOn(window, "open").mockImplementation(() => null);
  render(
    <Harness
      provider={{
        name: "devin",
        type: "devin",
        proxy: "http://proxy.example:8080",
      }}
    />,
  );
  fireEvent.click(screen.getByTestId("settings-master-item-0"));
  fireEvent.click(await screen.findByTestId("devin-auth-sign-in"));
  expect(await screen.findByTestId("devin-callback-paste")).toBeInTheDocument();
  expect(
    screen.getByText("Finish signing in on the Devin page."),
  ).toBeVisible();
  expect(screen.getAllByText(/waiting for confirmation/i)).toEqual([
    screen.getByText("Waiting for confirmation from Devin…"),
  ]);
  expect(fetchMock).toHaveBeenCalledWith(
    "/coddy/providers/devin/devin-auth/device",
    expect.objectContaining({
      body: JSON.stringify({ proxy: "http://proxy.example:8080" }),
    }),
  );
  expect(open).toHaveBeenCalledWith(
    "https://devin.example/login",
    "_blank",
    "noopener,noreferrer",
  );
  fireEvent.change(screen.getByTestId("devin-callback-paste"), {
    target: {
      value: "http://127.0.0.1:1234/callback?code=abc&state=xyz",
    },
  });
  fireEvent.click(screen.getByTestId("devin-paste-submit"));
  expect(
    await screen.findByText(
      "Signed in to Devin (dev@example.com).",
      {},
      { timeout: 3000 },
    ),
  ).toBeInTheDocument();
  fireEvent.click(screen.getByRole("button", { name: "Sign Out" }));
  expect(await screen.findByTestId("devin-auth-sign-in")).toBeInTheDocument();
});

// A failed attempt keeps the code beside its reason: the operator compares it
// with what Console showed before signing in again.
test("OpenCode keeps the code on screen when the login fails", async () => {
  const fetchMock = vi.fn(
    async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input);
      if (url.endsWith("/opencode-auth/device") && init?.method === "POST") {
        return {
          ok: true,
          json: async () => ({
            login_id: "oc-fail",
            user_code: "FAIL-CODE",
            verification_url: "https://opencode.ai/console/device",
            status: "pending",
          }),
        };
      }
      if (url.endsWith("/device/oc-fail")) {
        return {
          ok: true,
          json: async () => ({ status: "failed", error: "denied" }),
        };
      }
      return {
        ok: true,
        json: async () => ({ connected: false, source: "none" }),
      };
    },
  );
  vi.stubGlobal("fetch", fetchMock);
  render(
    <Harness
      provider={{
        name: "opencode",
        type: "opencode",
        api_base: "https://opencode.ai/inference/go/v1",
      }}
    />,
  );
  fireEvent.click(screen.getByTestId("settings-master-item-0"));
  fireEvent.click(await screen.findByTestId("opencode-auth-sign-in"));
  expect(await screen.findByText("FAIL-CODE")).toBeInTheDocument();
  expect(
    await screen.findByText("denied", {}, { timeout: 2000 }),
  ).toBeInTheDocument();
  expect(screen.getByText("FAIL-CODE")).toBeInTheDocument();
  // A failed attempt is not a pending one: the Sign In button comes back.
  expect(
    await screen.findByTestId("opencode-auth-sign-in"),
  ).toBeInTheDocument();
});

// A poll that does not reach the server says nothing about the sign-in: the
// attempt is still waiting on the server and may yet store the login, so the
// form keeps polling. A completed attempt whose status read fails still shows
// the provider signed in.
test("OpenCode keeps polling through a failed poll request", async () => {
  let polls = 0;
  const fetchMock = vi.fn(
    async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input);
      if (url.endsWith("/opencode-auth/device") && init?.method === "POST") {
        return {
          ok: true,
          json: async () => ({
            login_id: "oc-flaky",
            user_code: "FLAKY-CODE",
            verification_url: "https://opencode.ai/console/device",
            status: "pending",
          }),
        };
      }
      if (url.endsWith("/device/oc-flaky")) {
        polls++;
        if (polls === 1) throw new TypeError("Failed to fetch");
        return {
          ok: true,
          json: async () => ({ status: "completed", connected: true }),
        };
      }
      if (polls > 0) throw new TypeError("Failed to fetch");
      return {
        ok: true,
        json: async () => ({ connected: false, source: "none" }),
      };
    },
  );
  vi.stubGlobal("fetch", fetchMock);
  render(
    <Harness
      provider={{
        name: "opencode",
        type: "opencode",
        api_base: "https://opencode.ai/inference/go/v1",
      }}
    />,
  );
  fireEvent.click(screen.getByTestId("settings-master-item-0"));
  fireEvent.click(await screen.findByTestId("opencode-auth-sign-in"));
  expect(await screen.findByText("FLAKY-CODE")).toBeInTheDocument();
  expect(
    await screen.findByText(/Signed in to OpenCode/, {}, { timeout: 5000 }),
  ).toBeInTheDocument();
  expect(polls).toBe(2);
  expect(screen.queryByText("Failed to fetch")).not.toBeInTheDocument();
  expect(screen.getByRole("button", { name: "Sign Out" })).toBeInTheDocument();
});

// A proxy or a server that is gone answers with a page, not JSON: the form
// names the HTTP status instead of the parser's complaint.
test("OpenCode names the status of an answer that is not JSON", async () => {
  const fetchMock = vi.fn(
    async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input);
      if (url.endsWith("/opencode-auth/device") && init?.method === "POST") {
        return {
          ok: false,
          status: 502,
          json: async () => {
            throw new SyntaxError("Unexpected token '<'");
          },
        };
      }
      return {
        ok: true,
        json: async () => ({ connected: false, source: "none" }),
      };
    },
  );
  vi.stubGlobal("fetch", fetchMock);
  render(
    <Harness
      provider={{
        name: "opencode",
        type: "opencode",
        api_base: "https://opencode.ai/inference/go/v1",
      }}
    />,
  );
  fireEvent.click(screen.getByTestId("settings-master-item-0"));
  fireEvent.click(await screen.findByTestId("opencode-auth-sign-in"));
  expect(await screen.findByText("HTTP 502")).toBeInTheDocument();
  expect(screen.queryByText(/Unexpected token/)).not.toBeInTheDocument();
});

function pickInternationalRegion() {
  fireEvent.click(screen.getByRole("combobox", { name: "Region" }));
  fireEvent.mouseDown(screen.getByRole("option", { name: "International" }));
}

test.each([
  ["en", "Region", "Russia", "International", "NeuralDeep account"],
  ["ru", "Регион", "Россия", "Международный", "Аккаунт NeuralDeep"],
] as const)(
  "NeuralDeep shows a fixed region choice before the account (%s)",
  async (locale, label, russia, international, account) => {
    initLocale(locale);
    const onDoc = vi.fn();
    render(<Harness onDoc={onDoc} />);
    fireEvent.click(screen.getByTestId("settings-master-item-0"));
    const region = screen.getByRole("combobox", { name: label });
    expect(region).toHaveValue(russia);
    const type = screen.getByLabelText(
      translate("settings.schema.providers.type.label"),
    );
    expect(
      type.compareDocumentPosition(region) & Node.DOCUMENT_POSITION_FOLLOWING,
    ).toBeTruthy();
    expect(
      region.compareDocumentPosition(screen.getByText(account)) &
        Node.DOCUMENT_POSITION_FOLLOWING,
    ).toBeTruthy();
    fireEvent.click(region);
    expect(
      screen
        .getAllByRole("option")
        .filter((option) => option.closest('[role="listbox"]'))
        .map((option) => option.textContent),
    ).toEqual([russia, international]);
    fireEvent.mouseDown(screen.getByRole("option", { name: international }));
    expect(region).toHaveValue(international);
    expect(onDoc).toHaveBeenLastCalledWith({
      providers: [
        expect.objectContaining({ api_base: "https://api.neuraldeep.tech/v1" }),
      ],
    });
  },
);

test("NeuralDeep region uses the same Settings row override in the form and search", () => {
  const provider = { name: "neuraldeep", type: "neuraldeep" };
  const alters = [renameSettingsRow("providers", "api_base", "Deployment")];
  render(
    <SettingsRowAlterContext.Provider value={{ alters, texts: overrideTexts }}>
      <Harness provider={provider} />
    </SettingsRowAlterContext.Provider>,
  );
  fireEvent.click(screen.getByTestId("settings-master-item-0"));
  expect(screen.getByRole("combobox", { name: "Deployment" })).toHaveValue(
    "Russia",
  );
  expect(screen.getByText("NeuralDeep account")).toBeVisible();
  const index = buildSettingsSearchIndex({
    sections: [providersSection],
    schema: rootSchema,
    doc: { providers: [provider] },
    rowAlters: alters,
  });
  expect(
    index.find((entry) => entry.anchor === "providers:api_base")?.names,
  ).toEqual(["Deployment", "NeuralDeep account"]);
});

test("NeuralDeep provider flags a stored api_base that is not a NeuralDeep endpoint", async () => {
  render(
    <Harness
      provider={{
        name: "neuraldeep",
        type: "neuraldeep",
        api_base: "https://custom.example/v1",
        api_key: "",
      }}
    />,
  );
  fireEvent.click(screen.getByTestId("settings-master-item-0"));

  // The select shows the endpoint requests actually use, and the note explains
  // why the stored value is not it.
  expect(screen.getByRole("combobox", { name: "Region" })).toHaveValue(
    "Russia",
  );
  expect(document.body.textContent).toContain(
    "The saved api_base https://custom.example/v1 is not a NeuralDeep endpoint, so requests go to https://api.neuraldeep.ru/v1",
  );
});

test("ACP provider shows its agent in place of API credentials", async () => {
  render(
    <Harness
      provider={{
        name: "claude",
        type: "acp",
        api_base: "https://must-not-be-shown.example",
        api_key: "must-not-be-shown",
        acp: { command: "claude-agent-acp", modes: { plan: "plan" } },
      }}
    />,
  );
  fireEvent.click(screen.getByTestId("settings-master-item-0"));

  const command = (await screen.findByLabelText("Command")) as HTMLInputElement;
  expect(command.value).toBe("claude-agent-acp");
  expect(
    (screen.getByLabelText("In plan mode") as HTMLInputElement).value,
  ).toBe("plan");
  expect(screen.queryByLabelText("API base URL")).toBeNull();
  expect(screen.queryByLabelText("API key")).toBeNull();
  expect(screen.queryByLabelText("API key command")).toBeNull();
});

test("Other provider types do not show the ACP agent block", async () => {
  render(
    <Harness
      provider={{ name: "openai", type: "openai", api_key: "sk-test" }}
    />,
  );
  fireEvent.click(screen.getByTestId("settings-master-item-0"));

  expect(await screen.findByLabelText("API key")).toBeInTheDocument();
  expect(screen.queryByLabelText("Command")).toBeNull();
  expect(screen.queryByText("ACP agent")).toBeNull();
});

test("Cursor provider does not show the generic ACP agent block", async () => {
  render(
    <Harness
      provider={{
        name: "cursor",
        type: "cursor",
        acp: { command: "agent", args: ["acp"] },
      }}
    />,
  );
  fireEvent.click(screen.getByTestId("settings-master-item-0"));

  expect(await screen.findByText("Cursor account")).toBeInTheDocument();
  expect(screen.queryByLabelText("Command")).toBeNull();
  expect(screen.queryByText("ACP agent")).toBeNull();
});

test("Cursor account sign-in uses the current unsaved proxy in Settings", async () => {
  const fetchMock = vi.fn(
    async (input: RequestInfo | URL, init?: RequestInit) => {
      if (String(input).endsWith("/cursor-auth/device")) {
        return Response.json({
          login_id: "attempt",
          status: "pending",
          verification_url:
            "https://cursor.com/loginDeepControl?challenge=test",
        });
      }
      return Response.json({ connected: false, ok: true, models: [] });
    },
  );
  vi.stubGlobal("fetch", fetchMock);
  render(<Harness provider={{ name: "work", type: "cursor", proxy: "" }} />);
  fireEvent.click(screen.getByTestId("settings-master-item-0"));
  openAdvanced();
  fireEvent.change(screen.getByTestId("proxy-setting-url"), {
    target: { value: "http://draft.invalid:8080" },
  });
  fireEvent.click(screen.getByRole("button", { name: "Sign in with Cursor" }));
  await screen.findByRole("link", { name: "Open sign-in page" });
  const call = fetchMock.mock.calls.find(([url]) =>
    String(url).endsWith("/cursor-auth/device"),
  );
  expect(JSON.parse(String(call?.[1]?.body))).toEqual({
    proxy: "http://draft.invalid:8080",
  });
  expect(screen.queryByLabelText("API key")).toBeNull();
});

test("Codex provider replaces API credentials with ChatGPT sign in", async () => {
  const fetchMock = vi.fn(async () => ({
    ok: true,
    json: async () => ({ connected: false, source: "" }),
  }));
  vi.stubGlobal("fetch", fetchMock);

  render(
    <Harness
      provider={{
        name: "codex",
        type: "codex",
        api_base: "https://must-not-be-shown.example",
        api_key: "must-not-be-shown",
        api_key_command: "must-not-be-shown",
      }}
    />,
  );
  fireEvent.click(screen.getByTestId("settings-master-item-0"));

  expect(await screen.findByTestId("codex-auth-sign-in")).toHaveTextContent(
    "Sign In with ChatGPT",
  );
  expect(screen.queryByLabelText("API base URL")).toBeNull();
  expect(screen.queryByLabelText("API key")).toBeNull();
  expect(screen.queryByLabelText("API key command")).toBeNull();
  expect(fetchMock).toHaveBeenCalledWith(
    "/coddy/providers/codex/codex-auth",
    expect.anything(),
  );
});

test("Codex row that may not use the Codex CLI login names the row it serves", async () => {
  // Two ChatGPT profiles: the Codex CLI login on the server serves the row
  // named codex, so this one is not signed in and the field says why.
  const fetchMock = vi.fn(async () => ({
    ok: true,
    json: async () => ({ connected: false, cli_login_row: "codex" }),
  }));
  vi.stubGlobal("fetch", fetchMock);

  render(<Harness provider={{ name: "codex-work", type: "codex" }} />);
  fireEvent.click(screen.getByTestId("settings-master-item-0"));

  const note = await screen.findByTestId("codex-auth-cli-other-row");
  expect(note).toHaveTextContent("Codex CLI login");
  expect(note).toHaveTextContent("codex");
  expect(screen.getByTestId("codex-auth-sign-in")).toBeInTheDocument();
});

test("Codex Sign In opens ChatGPT and completes device authorization", async () => {
  const fetchMock = vi.fn(
    async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input);
      if (init?.method === "POST") {
        return {
          ok: true,
          json: async () => ({
            login_id: "login-1",
            verification_url: "https://auth.openai.com/codex/device",
            user_code: "ABCD-EFGH",
            status: "pending",
          }),
        };
      }
      if (url.endsWith("/device/login-1")) {
        return {
          ok: true,
          json: async () => ({ status: "completed", connected: true }),
        };
      }
      return {
        ok: true,
        json: async () => ({ connected: false, source: "" }),
      };
    },
  );
  vi.stubGlobal("fetch", fetchMock);
  const openMock = vi.spyOn(window, "open").mockImplementation(() => null);

  render(<Harness provider={{ name: "codex", type: "codex" }} />);
  fireEvent.click(screen.getByTestId("settings-master-item-0"));
  fireEvent.click(await screen.findByTestId("codex-auth-sign-in"));

  expect(
    await screen.findByRole("textbox", { name: "Device code" }),
  ).toHaveValue("ABCD-EFGH");
  expect(openMock).toHaveBeenCalledWith(
    "https://auth.openai.com/codex/device",
    "_blank",
    "noopener,noreferrer",
  );
  expect(
    await screen.findByText("Connected with ChatGPT.", {}, { timeout: 2000 }),
  ).toBeInTheDocument();
  // The server refuses a device start that is not JSON (a cross-site page can
  // only send the simple content types without a preflight).
  const start = fetchMock.mock.calls.find(
    ([input, init]) =>
      init?.method === "POST" && String(input).endsWith("codex-auth/device"),
  );
  expect(
    new Headers((start?.[1] as RequestInit | undefined)?.headers).get(
      "Content-Type",
    ),
  ).toBe("application/json");
});

test("NeuralDeep provider keeps the manual api_key and offers hub sign in", async () => {
  const fetchMock = vi.fn(async () => ({
    ok: true,
    json: async () => ({ connected: false, source: "none" }),
  }));
  vi.stubGlobal("fetch", fetchMock);

  render(<Harness />);
  fireEvent.click(screen.getByTestId("settings-master-item-0"));

  // The manual key entry stays available; sign-in is an alternative, not a
  // replacement (an explicit key would win over the login).
  expect(screen.getByLabelText("API key")).toBeInTheDocument();
  expect(
    await screen.findByTestId("neuraldeep-auth-sign-in"),
  ).toHaveTextContent("Sign In with NeuralDeep");
  // The endpoint picker keeps its slot above the sign-in block, and the
  // status is read for the endpoint it shows (the default when none is stored).
  expect(screen.getByRole("combobox", { name: "Region" })).toHaveAttribute(
    "readonly",
  );
  expect(fetchMock).toHaveBeenCalledWith(
    "/coddy/providers/neuraldeep/neuraldeep-auth?api_base=" +
      encodeURIComponent("https://api.neuraldeep.ru/v1"),
    expect.anything(),
  );
});

test("NeuralDeep Sign In opens the hub and completes device authorization", async () => {
  let approved = false;
  const fetchMock = vi.fn(
    async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input);
      if (url.endsWith("/models")) {
        return Response.json({
          ok: true,
          models: approved
            ? ["frida-decisions", "clef-flash"].map((id) => ({
                id,
                decisions: { api: "systemone", only: true, enable: true },
              }))
            : [],
        });
      }
      if (init?.method === "POST") {
        return {
          ok: true,
          json: async () => ({
            login_id: "login-nd",
            verification_url:
              "https://hub.neuraldeep.ru/app/device?code=BCDF-2345",
            user_code: "BCDF-2345",
            status: "pending",
          }),
        };
      }
      if (url.endsWith("/device/login-nd")) {
        approved = true;
        return {
          ok: true,
          json: async () => ({ status: "completed", connected: true }),
        };
      }
      // The widget re-reads the stored status after completion so the masked
      // key is real, not a locally invented placeholder.
      return {
        ok: true,
        json: async () =>
          approved
            ? { connected: true, masked: "sk-nd…4321", source: "oauth" }
            : { connected: false, source: "none" },
      };
    },
  );
  vi.stubGlobal("fetch", fetchMock);
  const openMock = vi.spyOn(window, "open").mockImplementation(() => null);

  render(<Harness />);
  fireEvent.click(screen.getByTestId("settings-master-item-0"));
  fireEvent.click(await screen.findByTestId("neuraldeep-auth-sign-in"));

  expect(await screen.findByDisplayValue("BCDF-2345")).toBeInTheDocument();
  expect(openMock).toHaveBeenCalledWith(
    "https://hub.neuraldeep.ru/app/device?code=BCDF-2345",
    "_blank",
    "noopener,noreferrer",
  );
  expect(
    await screen.findByText(
      /Signed in to NeuralDeep \(sk-nd…4321\)/,
      {},
      { timeout: 2000 },
    ),
  ).toBeInTheDocument();
  for (const id of ["frida-decisions", "clef-flash"]) {
    expect(
      await screen.findByTestId(`provider-model-${id}`),
    ).toBeInTheDocument();
  }
});

test("NeuralDeep Sign In carries the endpoint picked in the form", async () => {
  const fetchMock = vi.fn(
    async (input: RequestInfo | URL, init?: RequestInit) => {
      if (init?.method === "POST") {
        return {
          ok: true,
          json: async () => ({
            login_id: "login-mirror",
            verification_url:
              "https://hub.neuraldeep.tech/app/device?code=MRRR-0001",
            user_code: "MRRR-0001",
            status: "pending",
          }),
        };
      }
      if (String(input).includes("/device/")) {
        return {
          ok: true,
          json: async () => ({ status: "pending", connected: false }),
        };
      }
      return {
        ok: true,
        json: async () => ({ connected: false, source: "none" }),
      };
    },
  );
  vi.stubGlobal("fetch", fetchMock);
  vi.spyOn(window, "open").mockImplementation(() => null);

  render(<Harness />);
  fireEvent.click(screen.getByTestId("settings-master-item-0"));
  pickInternationalRegion();
  fireEvent.click(await screen.findByTestId("neuraldeep-auth-sign-in"));
  expect(await screen.findByDisplayValue("MRRR-0001")).toBeInTheDocument();

  // The pick has not been saved, so the device start must carry it: the hub
  // that mints the key is decided by the endpoint, not by the saved row.
  // The provider form also posts the row to list its models, so pick the
  // device start by its URL.
  const start = fetchMock.mock.calls.find(
    ([input, init]) =>
      (init as RequestInit | undefined)?.method === "POST" &&
      String(input).includes("neuraldeep-auth/device"),
  );
  expect(start?.[0]).toBe("/coddy/providers/neuraldeep/neuraldeep-auth/device");
  expect(JSON.parse(String((start?.[1] as RequestInit).body))).toEqual({
    api_base: "https://api.neuraldeep.tech/v1",
  });
  expect(
    new Headers((start?.[1] as RequestInit).headers).get("Content-Type"),
  ).toBe("application/json");
});

test("NeuralDeep flags a stored login issued by the other deployment's hub", async () => {
  const fetchMock = vi.fn(async (input: RequestInfo | URL) => {
    const url = String(input);
    const forMirror = url.includes(
      encodeURIComponent("https://api.neuraldeep.tech/v1"),
    );
    return {
      ok: true,
      json: async () => ({
        connected: true,
        masked: "sk-nd…4321",
        source: "oauth",
        hub: "https://hub.neuraldeep.ru",
        endpoint_hub: forMirror
          ? "https://hub.neuraldeep.tech"
          : "https://hub.neuraldeep.ru",
      }),
    };
  });
  vi.stubGlobal("fetch", fetchMock);

  render(<Harness />);
  fireEvent.click(screen.getByTestId("settings-master-item-0"));
  expect(
    await screen.findByText(/Signed in to NeuralDeep \(sk-nd…4321\)/),
  ).toBeInTheDocument();
  // Login and endpoint agree: no complaint.
  expect(screen.queryByTestId("neuraldeep-auth-hub-mismatch")).toBeNull();

  // Picking the mirror re-reads the status for that endpoint and, since the
  // stored key came from the default hub, says the login will not be honored.
  pickInternationalRegion();
  const note = await screen.findByTestId("neuraldeep-auth-hub-mismatch");
  expect(note).toHaveTextContent("https://hub.neuraldeep.ru");
  expect(note).toHaveTextContent("https://api.neuraldeep.tech/v1");
  expect(fetchMock).toHaveBeenCalledWith(
    "/coddy/providers/neuraldeep/neuraldeep-auth?api_base=" +
      encodeURIComponent("https://api.neuraldeep.tech/v1"),
    expect.anything(),
  );
});

test("NeuralDeep explicit api_key reports that it shadows the login", async () => {
  const fetchMock = vi.fn(async () => ({
    ok: true,
    json: async () => ({
      connected: true,
      masked: "sk-ab…1234",
      source: "api_key",
    }),
  }));
  vi.stubGlobal("fetch", fetchMock);

  render(
    <Harness
      provider={{
        name: "neuraldeep",
        type: "neuraldeep",
        api_base: "",
        api_key: "sk-manual",
      }}
    />,
  );
  fireEvent.click(screen.getByTestId("settings-master-item-0"));

  expect(
    await screen.findByTestId("neuraldeep-auth-shadowed"),
  ).toHaveTextContent("requests use it instead of this login");
  // The stored login is still displayed, masked.
  expect(screen.getByText(/sk-ab…1234/)).toBeInTheDocument();
});

test("NeuralDeep login shadowed by the NAME_API_KEY variable names that variable", async () => {
  // A row named "openai" (the one config.example.yaml ships, switched to
  // neuraldeep) reads OPENAI_API_KEY before the login. The api_key field is
  // empty, so advice to clear it would send the operator nowhere.
  const fetchMock = vi.fn(async () => ({
    ok: true,
    json: async () => ({
      connected: true,
      masked: "sk-ab…1234",
      source: "env",
    }),
  }));
  vi.stubGlobal("fetch", fetchMock);

  render(
    <Harness
      provider={{
        name: "openai",
        type: "neuraldeep",
        api_base: "",
        api_key: "",
      }}
    />,
  );
  fireEvent.click(screen.getByTestId("settings-master-item-0"));

  const note = await screen.findByTestId("neuraldeep-auth-shadowed");
  expect(note).toHaveTextContent("OPENAI_API_KEY");
  expect(note).not.toHaveTextContent("api_key field");
});

const modelsSection: SectionDescriptor = {
  id: "models",
  label: "Logical models",
  kind: "array",
  schemaKey: "models",
  labelField: "model",
};

const modelsSchema: JsonSchema = {
  type: "object",
  properties: {
    models: {
      type: "array",
      title: "Logical models",
      items: {
        type: "object",
        properties: {
          model: { type: "string", title: "Model id" },
        },
        "x-coddy-property-order": ["model"],
      },
    },
  },
};

const kimiMetadataSchema: JsonSchema = {
  type: "object",
  properties: {
    models: {
      type: "array",
      title: "Logical models",
      items: {
        type: "object",
        properties: {
          model: { type: "string", title: "Model id" },
          kimi_metadata: {
            type: "object",
            title: "Kimi catalog metadata",
            description: "Protocol and provider settings from the catalog.",
            properties: {
              model: { type: "string", title: "Model reference" },
              protocol: { type: "string", title: "Protocol" },
              mode: { type: "string", title: "Mode" },
              region: { type: "string", title: "Region" },
            },
          },
          max_tokens: { type: "integer", title: "Max tokens" },
        },
        "x-coddy-property-order": ["model", "kimi_metadata", "max_tokens"],
      },
    },
  },
};

function KimiMetadataHarness(props: {
  providerName: string;
  providerType: string;
  modelId: string;
  setDoc?: (next: Record<string, unknown>) => void;
}) {
  return (
    <SettingsSection
      section={modelsSection}
      schema={kimiMetadataSchema}
      doc={{
        providers: [{ name: props.providerName, type: props.providerType }],
        models: [
          {
            model: props.modelId,
            kimi_metadata: {
              model: props.modelId,
              protocol: "kimi",
              mode: "subscription",
              region: "global",
            },
            max_tokens: 256,
          },
        ],
      }}
      setDoc={props.setDoc ?? vi.fn()}
    />
  );
}

test("Kimi catalog metadata is hidden for Codex models", () => {
  render(
    <KimiMetadataHarness
      providerName="codex"
      providerType="codex"
      modelId="codex/gpt-5.6-sol"
    />,
  );
  fireEvent.click(screen.getByTestId("settings-master-item-0"));

  expect(screen.queryByText("Kimi catalog metadata")).toBeNull();
});

test("Kimi catalog metadata stays visible for a Kimi provider with a custom name", () => {
  render(
    <KimiMetadataHarness
      providerName="kimi-enterprise"
      providerType="kimi"
      modelId="kimi-enterprise/kimi-for-coding"
    />,
  );
  fireEvent.click(screen.getByTestId("settings-master-item-0"));

  expect(screen.getByText("Kimi catalog metadata")).toBeInTheDocument();
});

test("editing a Codex model preserves hidden Kimi metadata", () => {
  const setDoc = vi.fn();
  render(
    <KimiMetadataHarness
      providerName="codex"
      providerType="codex"
      modelId="codex/gpt-5.6-sol"
      setDoc={setDoc}
    />,
  );
  fireEvent.click(screen.getByTestId("settings-master-item-0"));
  fireEvent.change(screen.getByRole("spinbutton", { name: "Max tokens" }), {
    target: { value: "512" },
  });

  expect(setDoc).toHaveBeenCalledWith(
    expect.objectContaining({
      models: [
        expect.objectContaining({
          model: "codex/gpt-5.6-sol",
          max_tokens: 512,
          kimi_metadata: {
            model: "codex/gpt-5.6-sol",
            protocol: "kimi",
            mode: "subscription",
            region: "global",
          },
        }),
      ],
    }),
  );
});

const reasoningModelsSchema: JsonSchema = {
  type: "object",
  properties: {
    models: {
      type: "array",
      title: "Logical models",
      items: {
        type: "object",
        properties: {
          model: { type: "string", title: "Model id" },
          reasoning_levels: {
            type: "array",
            title: "Reasoning levels",
            items: { type: "string" },
          },
          // stream is the one model key whose absence means true, so it is seeded
          // from the schema default. Keeping it here pins that the item factory
          // omits reasoning_levels only, rather than everything it does not know.
          stream: { type: "boolean", title: "Stream responses", default: true },
        },
        "x-coddy-property-order": ["model", "reasoning_levels", "stream"],
      },
    },
  },
};

// stubModelsAndLevels answers both fetches the logical-model form makes, routed
// by URL: the provider model list behind "Fetch models" and the detected
// reasoning levels behind "Fetch reasoning levels".
function stubModelsAndLevels(levels: string[]) {
  const fetchMock = vi.fn(async (input: unknown) => {
    const url = String(input);
    if (url.startsWith("/coddy/config/reasoning-levels")) {
      return {
        ok: true,
        json: async () => ({
          ok: true,
          levels,
          detected: levels.length > 0,
        }),
      };
    }
    return {
      ok: true,
      json: async () => ({ ok: true, models: [{ id: "qwen3.8-27b" }] }),
    };
  });
  vi.stubGlobal("fetch", fetchMock);
  return fetchMock;
}

function ReasoningModelsHarness() {
  const [doc, setDoc] = React.useState<Record<string, unknown>>({
    providers: [{ name: "valera", type: "openai" }],
    models: [],
  });
  return (
    <>
      <output data-testid="settings-doc">{JSON.stringify(doc)}</output>
      <SettingsSection
        section={modelsSection}
        schema={reasoningModelsSchema}
        doc={doc}
        setDoc={setDoc}
      />
    </>
  );
}

// addFetchedModel walks the form the way an operator does: Add, pick the
// provider, then type the id its API expects.
async function addFetchedModel() {
  fireEvent.click(screen.getByTestId("settings-master-add"));
  fireEvent.focus(screen.getByTestId("model-field-provider"));
  fireEvent.mouseDown(screen.getByText("valera"));
  fireEvent.change(screen.getByTestId("model-field-model"), {
    target: { value: "qwen3.8-27b" },
  });
}

function savedModels(): unknown {
  return JSON.parse(screen.getByTestId("settings-doc").textContent || "{}")
    .models;
}

test("adding a fetched model leaves reasoning auto-detection enabled", async () => {
  stubModelsAndLevels(["low", "medium", "high"]);

  render(<ReasoningModelsHarness />);
  await addFetchedModel();

  // reasoning_levels is absent (auto-detect), while stream keeps its schema
  // default: the item factory omits the one key whose empty value means
  // something, not every key it was not told about.
  expect(savedModels()).toEqual([
    { model: "valera/qwen3.8-27b", stream: true },
  ]);
});

test("fetch reasoning levels fills the field for the model being edited", async () => {
  const fetchMock = stubModelsAndLevels(["low", "medium", "high"]);

  render(<ReasoningModelsHarness />);
  await addFetchedModel();

  fireEvent.click(screen.getByTestId("reasoning-levels-fetch"));
  await waitFor(() =>
    expect(savedModels()).toEqual([
      {
        model: "valera/qwen3.8-27b",
        stream: true,
        reasoning_levels: ["low", "medium", "high"],
      },
    ]),
  );

  // The id typed into the form is what gets resolved, not a saved models[] row,
  // together with the type of the provider row it points at.
  expect(fetchMock).toHaveBeenCalledWith(
    "/coddy/config/reasoning-levels?model=valera%2Fqwen3.8-27b&provider_type=openai",
  );

  // And the operator can hand the decision back to the backend.
  fireEvent.click(screen.getByTestId("reasoning-levels-auto"));
  expect(savedModels()).toEqual([
    { model: "valera/qwen3.8-27b", stream: true },
  ]);
});

test("fetch reasoning levels sends the type of the provider row in the form", async () => {
  const fetchMock = stubModelsAndLevels(["low", "medium", "high"]);

  render(<ReasoningModelsHarness />);
  await addFetchedModel();
  fireEvent.click(screen.getByTestId("reasoning-levels-fetch"));

  // valera is an openai provider in the (unsaved) settings document, and that
  // is what decides the Codex remap server-side, not the config on disk.
  await waitFor(() =>
    expect(fetchMock).toHaveBeenCalledWith(
      "/coddy/config/reasoning-levels?model=valera%2Fqwen3.8-27b&provider_type=openai",
    ),
  );
});

test("a fetch that answers after the model row was removed does not bring it back", async () => {
  let settle: () => void = () => {};
  const fetchMock = vi.fn(async (input: unknown) => {
    const url = String(input);
    if (url.startsWith("/coddy/config/reasoning-levels")) {
      await new Promise<void>((r) => {
        settle = r;
      });
      return {
        ok: true,
        json: async () => ({
          ok: true,
          levels: ["low", "medium", "high"],
          detected: true,
        }),
      };
    }
    return {
      ok: true,
      json: async () => ({ ok: true, models: [{ id: "qwen3.8-27b" }] }),
    };
  });
  vi.stubGlobal("fetch", fetchMock);

  render(<ReasoningModelsHarness />);
  await addFetchedModel();
  fireEvent.click(screen.getByTestId("reasoning-levels-fetch"));

  // Back to the list, delete the row while the request is still in flight.
  fireEvent.click(screen.getByTestId("settings-detail-back"));
  fireEvent.click(
    screen.getByRole("button", { name: /Remove valera\/qwen3\.8-27b/ }),
  );
  expect(savedModels()).toEqual([]);

  settle();
  await new Promise((r) => setTimeout(r, 0));
  // The stale answer must not re-create the deleted entry through the
  // captured array callback.
  expect(savedModels()).toEqual([]);
});

test("a fetch that answers after a sibling field changed keeps that change", async () => {
  let settle: () => void = () => {};
  const fetchMock = vi.fn(async (input: unknown) => {
    const url = String(input);
    if (url.startsWith("/coddy/config/reasoning-levels")) {
      await new Promise<void>((r) => {
        settle = r;
      });
      return {
        ok: true,
        json: async () => ({
          ok: true,
          levels: ["low", "medium", "high"],
          detected: true,
        }),
      };
    }
    return {
      ok: true,
      json: async () => ({ ok: true, models: [{ id: "qwen3.8-27b" }] }),
    };
  });
  vi.stubGlobal("fetch", fetchMock);

  render(<ReasoningModelsHarness />);
  await addFetchedModel();
  fireEvent.click(screen.getByTestId("reasoning-levels-fetch"));

  // While the request is in flight the operator turns streaming off.
  fireEvent.click(screen.getByRole("switch", { name: /Stream responses/ }));
  expect(savedModels()).toEqual([
    { model: "valera/qwen3.8-27b", stream: false },
  ]);

  settle();
  await waitFor(() =>
    expect(
      (savedModels() as Array<Record<string, unknown>>)[0]?.[
        "reasoning_levels"
      ],
    ).toEqual(["low", "medium", "high"]),
  );
  // The answer must land on the entry as it is now, not on the snapshot the
  // form held when Fetch was pressed - that snapshot still has stream: true.
  expect(savedModels()).toEqual([
    {
      model: "valera/qwen3.8-27b",
      stream: false,
      reasoning_levels: ["low", "medium", "high"],
    },
  ]);
});

test("a model id with no reasoning family is left without an override", async () => {
  stubModelsAndLevels([]);

  render(<ReasoningModelsHarness />);
  await addFetchedModel();

  fireEvent.click(screen.getByTestId("reasoning-levels-fetch"));
  await waitFor(() =>
    expect(screen.getByTestId("reasoning-levels-status").textContent).toContain(
      "no auto-detected reasoning levels",
    ),
  );
  // An empty list here would hide the composer's reasoning selector for good.
  expect(savedModels()).toEqual([
    { model: "valera/qwen3.8-27b", stream: true },
  ]);
});

test("renaming the sole model id follows through to agent.model", async () => {
  function ModelsHarness() {
    const [doc, setDoc] = React.useState<Record<string, unknown>>({
      providers: [{ name: "neuraldeep", type: "neuraldeep" }],
      models: [{ model: "neuraldeep/gpt-120b-oss" }],
      agent: { model: "neuraldeep/gpt-120b-oss", max_turns: 20 },
    });
    return (
      <>
        <span data-testid="agent-model">
          {String((doc.agent as Record<string, unknown>).model)}
        </span>
        <SettingsSection
          section={modelsSection}
          schema={modelsSchema}
          doc={doc}
          setDoc={setDoc}
        />
      </>
    );
  }

  render(<ModelsHarness />);
  fireEvent.click(screen.getByTestId("settings-master-item-0"));

  // The id field holds the part after the provider; retyping it recomposes
  // provider/id.
  const model = screen.getByTestId("model-field-model") as HTMLInputElement;
  expect(model.value).toBe("gpt-120b-oss");
  fireEvent.change(model, { target: { value: "qwen-3.6" } });

  // The ReAct default-model reference tracked the rename automatically.
  await waitFor(() => {
    expect(screen.getByTestId("agent-model").textContent).toBe(
      "neuraldeep/qwen-3.6",
    );
  });
});

test("switching type away from NeuralDeep restores the previously entered API base", async () => {
  render(
    <Harness
      provider={{
        name: "custom",
        type: "openai",
        api_base: "https://custom.example/v1",
        api_key: "",
      }}
    />,
  );
  fireEvent.click(screen.getByTestId("settings-master-item-0"));

  // openai: the field is editable and shows the entered value.
  let base = screen.getByLabelText("API base URL") as HTMLInputElement;
  expect(base.readOnly).toBe(false);
  expect(base.value).toBe("https://custom.example/v1");

  // Switch to neuraldeep: the field becomes the endpoint picker showing the
  // endpoint requests use, and the stored value is not overwritten.
  const type = screen.getByLabelText("Provider type") as HTMLInputElement;
  fireEvent.change(type, { target: { value: "neuraldeep" } });
  expect(screen.getByRole("combobox", { name: "Region" })).toHaveValue(
    "Russia",
  );

  // Switch back to openai: the original value is restored.
  fireEvent.change(type, { target: { value: "openai" } });
  base = screen.getByLabelText("API base URL") as HTMLInputElement;
  await waitFor(() => {
    expect(base.readOnly).toBe(false);
  });
  expect(base.value).toBe("https://custom.example/v1");
});

// The Subagents tab is hybrid: the form edits the config document, and the
// catalog below it is asked about the workspace of the session on screen.
test("the subagents tab keeps its form and asks the catalog about the session workspace", async () => {
  const calls: string[] = [];
  vi.stubGlobal(
    "fetch",
    vi.fn().mockImplementation((url: string) => {
      calls.push(String(url));
      return Promise.resolve({
        ok: true,
        json: async () => ({
          workspace: "/work/repo",
          policy: "ask",
          items: [],
        }),
      });
    }),
  );
  const setDoc = vi.fn();
  render(
    <SettingsSection
      section={{
        id: "subagents",
        label: "Subagents",
        kind: "subagents",
        schemaKey: "subagents",
      }}
      schema={{
        type: "object",
        properties: {
          subagents: {
            type: "object",
            title: "Subagents",
            properties: { max_depth: { type: "integer", title: "Max depth" } },
          },
        },
      }}
      doc={{ subagents: { max_depth: 1 } }}
      setDoc={setDoc}
      workspacePath="/work/repo"
    />,
  );

  expect(await screen.findByTestId("subagents-catalog")).toBeInTheDocument();
  expect(calls).toEqual(["/coddy/subagents?cwd=%2Fwork%2Frepo"]);
  fireEvent.change(screen.getByLabelText("Max depth"), {
    target: { value: "2" },
  });
  expect(setDoc).toHaveBeenCalledWith({ subagents: { max_depth: 2 } });
});

test("the Ignore system proxy switch saves none and brings the URL back when turned off", () => {
  let doc: Record<string, unknown> = {};
  render(
    <Harness
      provider={{
        name: "corp",
        type: "openai",
        proxy: "http://127.0.0.1:3128",
      }}
      onDoc={(next) => {
        doc = next;
      }}
    />,
  );
  fireEvent.click(screen.getByTestId("settings-master-item-0"));
  openAdvanced();

  const direct = screen.getByRole("switch", { name: "Ignore system proxy" });
  const url = screen.getByLabelText("Proxy URL") as HTMLInputElement;
  expect(direct).toHaveAttribute("aria-checked", "false");
  expect(url.value).toBe("http://127.0.0.1:3128");

  fireEvent.click(direct);
  expect(firstProxy(doc)).toBe("none");
  expect(direct).toHaveAttribute("aria-checked", "true");
  expect(url).toBeDisabled();
  expect(url.placeholder).toBe("Direct connection");

  fireEvent.click(direct);
  expect(firstProxy(doc)).toBe("http://127.0.0.1:3128");
  expect(url).not.toBeDisabled();
  expect(url.value).toBe("http://127.0.0.1:3128");
});

test("a provider saved as none shows the switch on and follows the system proxy once it is off", () => {
  let doc: Record<string, unknown> = {};
  render(
    <Harness
      provider={{ name: "local", type: "openai", proxy: "none" }}
      onDoc={(next) => {
        doc = next;
      }}
    />,
  );
  fireEvent.click(screen.getByTestId("settings-master-item-0"));
  openAdvanced();

  const direct = screen.getByRole("switch", { name: "Ignore system proxy" });
  const url = screen.getByLabelText("Proxy URL") as HTMLInputElement;
  expect(direct).toHaveAttribute("aria-checked", "true");
  expect(url).toBeDisabled();
  expect(url.value).toBe("");

  fireEvent.click(direct);
  expect(firstProxy(doc)).toBe("");
  expect(url.placeholder).toBe("Follows the system proxy");
});

test("a typed proxy URL replaces the system proxy and clearing it follows the system proxy again", () => {
  let doc: Record<string, unknown> = {};
  render(
    <Harness
      provider={{ name: "corp", type: "anthropic" }}
      onDoc={(next) => {
        doc = next;
      }}
    />,
  );
  fireEvent.click(screen.getByTestId("settings-master-item-0"));
  openAdvanced();

  const url = screen.getByLabelText("Proxy URL") as HTMLInputElement;
  expect(url.value).toBe("");
  expect(url.placeholder).toBe("Follows the system proxy");

  fireEvent.change(url, { target: { value: "socks5h://127.0.0.1:1080" } });
  expect(firstProxy(doc)).toBe("socks5h://127.0.0.1:1080");
  expect(
    screen.getByRole("switch", { name: "Ignore system proxy" }),
  ).toHaveAttribute("aria-checked", "false");

  fireEvent.change(url, { target: { value: "" } });
  expect(firstProxy(doc)).toBe("");
});

test("an explicit inherit reads as the system proxy and survives a round trip through the switch", () => {
  let doc: Record<string, unknown> = {};
  render(
    <Harness
      provider={{ name: "corp", type: "openai", proxy: "Inherit" }}
      onDoc={(next) => {
        doc = next;
      }}
    />,
  );
  fireEvent.click(screen.getByTestId("settings-master-item-0"));
  openAdvanced();

  const direct = screen.getByRole("switch", { name: "Ignore system proxy" });
  const url = screen.getByLabelText("Proxy URL") as HTMLInputElement;
  expect(direct).toHaveAttribute("aria-checked", "false");
  expect(url.value).toBe("");

  fireEvent.click(direct);
  expect(firstProxy(doc)).toBe("none");
  fireEvent.click(direct);
  expect(firstProxy(doc)).toBe("Inherit");
});

test("a Codex provider keeps the proxy setting next to its ChatGPT sign in", async () => {
  vi.stubGlobal(
    "fetch",
    vi.fn(async () => ({
      ok: true,
      json: async () => ({ connected: false, source: "" }),
    })),
  );
  render(
    <Harness provider={{ name: "codex", type: "codex", proxy: "none" }} />,
  );
  fireEvent.click(screen.getByTestId("settings-master-item-0"));
  openAdvanced();

  expect(await screen.findByTestId("codex-auth-sign-in")).toBeInTheDocument();
  expect(
    screen.getByRole("switch", { name: "Ignore system proxy" }),
  ).toHaveAttribute("aria-checked", "true");
});

test("turning the switch off after none was pasted into the field brings back the URL typed before it", () => {
  let doc: Record<string, unknown> = {};
  render(
    <Harness
      provider={{ name: "corp", type: "openai", proxy: "http://a:3128" }}
      onDoc={(next) => {
        doc = next;
      }}
    />,
  );
  fireEvent.click(screen.getByTestId("settings-master-item-0"));
  openAdvanced();

  const url = screen.getByLabelText("Proxy URL") as HTMLInputElement;
  fireEvent.change(url, { target: { value: "http://b:3128" } });
  fireEvent.change(url, { target: { value: "none" } });
  const direct = screen.getByRole("switch", { name: "Ignore system proxy" });
  expect(direct).toHaveAttribute("aria-checked", "true");

  fireEvent.click(direct);
  expect(firstProxy(doc)).toBe("http://b:3128");
});

test("renaming the provider while it connects directly keeps the URL the switch brings back", () => {
  let doc: Record<string, unknown> = {};
  render(
    <Harness
      provider={{ name: "corp", type: "openai", proxy: "http://a:3128" }}
      onDoc={(next) => {
        doc = next;
      }}
    />,
  );
  fireEvent.click(screen.getByTestId("settings-master-item-0"));
  openAdvanced();

  fireEvent.click(screen.getByRole("switch", { name: "Ignore system proxy" }));
  expect(firstProxy(doc)).toBe("none");
  fireEvent.change(screen.getByLabelText("Provider id"), {
    target: { value: "corp2" },
  });
  fireEvent.click(screen.getByRole("switch", { name: "Ignore system proxy" }));
  expect(firstProxy(doc)).toBe("http://a:3128");
});

const gatewaysSection: SectionDescriptor = {
  id: "gateways",
  label: "Gateways",
  kind: "object",
  schemaKey: "gateways",
};

const gatewaysRootSchema: JsonSchema = {
  type: "object",
  properties: {
    gateways: {
      type: "object",
      title: "Messenger gateways",
      properties: {
        telegram: {
          type: "object",
          title: "Telegram",
          properties: {
            enable: { type: "boolean", title: "Enabled" },
            token: { type: "string", title: "Bot token" },
            proxy: { type: "string", title: "Proxy" },
          },
          "x-coddy-property-order": ["enable", "token", "proxy"],
        },
      },
    },
  },
} as unknown as JsonSchema;

function GatewaysHarness(props: {
  proxy?: string;
  onDoc: (doc: Record<string, unknown>) => void;
}) {
  const [doc, setDoc] = React.useState<Record<string, unknown>>({
    gateways: {
      telegram: {
        enable: true,
        token: "123:abc",
        ...(props.proxy === undefined ? {} : { proxy: props.proxy }),
      },
    },
  });
  return (
    <SettingsSection
      section={gatewaysSection}
      schema={gatewaysRootSchema}
      doc={doc}
      setDoc={(next) => {
        props.onDoc(next);
        setDoc(next);
      }}
    />
  );
}

function telegramProxy(doc: Record<string, unknown>): unknown {
  const gateways = doc.gateways as Record<string, unknown> | undefined;
  const telegram = gateways?.telegram as Record<string, unknown> | undefined;
  return telegram?.proxy;
}

test("the Telegram proxy has the Ignore system proxy switch too", () => {
  let doc: Record<string, unknown> = {};
  render(
    <GatewaysHarness
      proxy="socks5h://127.0.0.1:1080"
      onDoc={(next) => {
        doc = next;
      }}
    />,
  );

  const direct = screen.getByRole("switch", { name: "Ignore system proxy" });
  const url = screen.getByLabelText("Proxy URL") as HTMLInputElement;
  expect(url.value).toBe("socks5h://127.0.0.1:1080");

  fireEvent.click(direct);
  expect(telegramProxy(doc)).toBe("none");
  expect(url).toBeDisabled();
  // The switch's description names whose requests go direct; it is the (i)
  // beside the switch label.
  const hint = direct
    .closest(".settings-switch-field")!
    .querySelector(".field-hint")!;
  fireEvent.mouseEnter(hint);
  expect(screen.getByRole("tooltip").textContent).toContain(
    "the bot's requests ignore",
  );
  fireEvent.mouseLeave(hint);

  fireEvent.click(direct);
  expect(telegramProxy(doc)).toBe("socks5h://127.0.0.1:1080");
});

test("the proxy copy says an empty value follows the system proxy, in every language", () => {
  // Sentence by sentence: the one about an empty field names HTTPS_PROXY
  // and never promises a direct connection.
  for (const [messages, empty, direct] of [
    [messagesEn, /empty/i, /direct/i],
    [messagesRu, /пуст/i, /прям/i],
  ] as const) {
    for (const key of [
      "settings.schema.providers.proxy.desc",
      "settings.schema.gateways.telegram.proxy.desc",
    ]) {
      const sentences = (messages[key] ?? "").split(/[.;]/);
      const aboutEmpty = sentences.filter((s) => empty.test(s));
      expect(aboutEmpty.length, key).toBeGreaterThan(0);
      for (const sentence of aboutEmpty) {
        expect(sentence, key).toContain("HTTPS_PROXY");
        expect(sentence, key).not.toMatch(direct);
      }
    }
  }
});

// The provider form closes with the list of models the provider advertises,
// fetched with the row as the form holds it; one click files an id under
// Logical models in the same unsaved document, seeded like the Add button
// seeds a row there.
test("the provider form lists the advertised models and adds one to Logical models", async () => {
  const fetchMock = vi.fn(async (_input: unknown, _init?: RequestInit) => ({
    ok: true,
    json: async () => ({
      ok: true,
      models: [{ id: "m1", context_window: 131072 }, { id: "m2" }],
    }),
  }));
  vi.stubGlobal("fetch", fetchMock);
  let latest: Record<string, unknown> = {};
  render(
    <Harness
      provider={{ name: "demo", type: "openai", api_key: "sk-unsaved" }}
      onDoc={(next) => {
        latest = next;
      }}
    />,
  );

  fireEvent.click(screen.getByTestId("settings-master-item-0"));
  fireEvent.click(await screen.findByTestId("provider-model-toggle-m1"));

  const post = fetchMock.mock.calls.find(
    ([input, init]) =>
      String(input) === "/coddy/providers/models" &&
      (init as RequestInit | undefined)?.method === "POST",
  );
  expect(JSON.parse(String((post?.[1] as RequestInit).body))).toMatchObject({
    name: "demo",
    type: "openai",
    api_key: "sk-unsaved",
  });
  // The harness schema has no max_context_tokens, so only the id is seeded;
  // the real schema also receives the reported window (next test).
  const models = latest.models as { model: string }[] | undefined;
  expect(models?.[0]?.model).toBe("demo/m1");
  // The row the list added is checked on the next render, and unchecking it
  // takes the model out of the document again.
  await waitFor(() =>
    expect(
      screen
        .getByTestId("provider-model-toggle-m1")
        .getAttribute("aria-pressed"),
    ).toBe("true"),
  );
  fireEvent.click(screen.getByTestId("provider-model-toggle-m1"));
  expect(latest.models).toEqual([]);
});

test("the usage panel switch shows only for a provider type with a usage source", async () => {
  vi.stubGlobal(
    "fetch",
    vi.fn(async () => ({
      ok: true,
      json: async () => ({
        connected: false,
        source: "",
        ok: true,
        models: [],
      }),
    })),
  );
  const schema: JsonSchema = {
    type: "object",
    properties: {
      providers: {
        type: "array",
        title: "LLM providers",
        items: {
          type: "object",
          properties: {
            name: { type: "string", title: "Provider name" },
            type: {
              type: "string",
              title: "Provider type",
              enum: ["anthropic", "codex", "opencode"],
            },
            usage_limits_panel: {
              type: "boolean",
              title: "Usage limits panel",
              default: true,
            },
          },
          "x-coddy-property-order": ["name", "type", "usage_limits_panel"],
        },
      },
    },
  };
  function TypedHarness(props: { type: string; base?: string }) {
    const [doc, setDoc] = React.useState<Record<string, unknown>>({
      providers: [{ name: "p", type: props.type, api_base: props.base }],
    });
    return (
      <SettingsSection
        section={providersSection}
        schema={schema}
        doc={doc}
        setDoc={setDoc}
      />
    );
  }

  const { unmount } = render(<TypedHarness type="anthropic" />);
  fireEvent.click(screen.getByTestId("settings-master-item-0"));
  expect(
    screen.queryByRole("switch", { name: "Usage limits panel" }),
  ).toBeNull();
  unmount();

  const consoleRow = render(
    <TypedHarness type="opencode" base="https://opencode.ai/inference/v1/" />,
  );
  fireEvent.click(screen.getByTestId("settings-master-item-0"));
  expect(
    screen.queryByRole("switch", { name: "Usage limits panel" }),
  ).toBeNull();
  consoleRow.unmount();

  const goRow = render(<TypedHarness type="opencode" />);
  fireEvent.click(screen.getByTestId("settings-master-item-0"));
  expect(
    screen.getByRole("switch", { name: "Usage limits panel" }),
  ).toBeTruthy();
  goRow.unmount();

  render(<TypedHarness type="codex" />);
  fireEvent.click(screen.getByTestId("settings-master-item-0"));
  expect(
    await screen.findByRole("switch", { name: "Usage limits panel" }),
  ).toBeTruthy();
});

// The list and the row form are one component for every array tab. Without a
// key per section, a row form opened under LLM providers stayed on screen
// when the operator switched to Logical models, showing the first model's
// form instead of the model list.
test("a row form open under LLM providers does not survive switching to Logical models", () => {
  vi.stubGlobal(
    "fetch",
    vi.fn(async () => ({
      ok: true,
      json: async () => ({ ok: true, models: [] }),
    })),
  );
  const schema: JsonSchema = {
    type: "object",
    properties: {
      providers: rootSchema.properties!.providers!,
      models: {
        type: "array",
        title: "Logical models",
        items: {
          type: "object",
          properties: { model: { type: "string", title: "Model id" } },
        },
      },
    },
  };
  const modelsDescriptor: SectionDescriptor = {
    id: "models",
    label: "Logical models",
    kind: "array",
    schemaKey: "models",
    labelField: "model",
  };
  function TabsHarness(props: { section: SectionDescriptor }) {
    const [doc, setDoc] = React.useState<Record<string, unknown>>({
      providers: [{ name: "demo", type: "openai" }],
      models: [{ model: "demo/m1" }],
    });
    return (
      <SettingsSection
        section={props.section}
        schema={schema}
        doc={doc}
        setDoc={setDoc}
      />
    );
  }

  const { rerender } = render(<TabsHarness section={providersSection} />);
  fireEvent.click(screen.getByTestId("settings-master-item-0"));
  expect(screen.getByTestId("settings-detail-back")).toBeTruthy();

  rerender(<TabsHarness section={modelsDescriptor} />);
  expect(screen.queryByTestId("settings-detail-back")).toBeNull();
  expect(screen.getByTestId("settings-master-item-0").textContent).toBe(
    "demo/m1",
  );
});

// A model added from the provider's list arrives with the context window the
// provider reported for it, written into max_context_tokens.
test("a model added from the provider list carries the context window the provider reports", async () => {
  vi.stubGlobal(
    "fetch",
    vi.fn(async () => ({
      ok: true,
      json: async () => ({
        ok: true,
        models: [{ id: "m1", context_window: 131072 }],
      }),
    })),
  );
  const schema: JsonSchema = {
    type: "object",
    properties: {
      providers: rootSchema.properties!.providers!,
      models: {
        type: "array",
        title: "Logical models",
        items: {
          type: "object",
          properties: {
            model: { type: "string", title: "Model id" },
            max_context_tokens: {
              type: "integer",
              title: "Context window (tokens)",
            },
            reasoning_levels: {
              type: "array",
              title: "Reasoning levels",
              items: { type: "string" },
            },
          },
          "x-coddy-property-order": [
            "model",
            "max_context_tokens",
            "reasoning_levels",
          ],
        },
      },
    },
  };
  let latest: Record<string, unknown> = {};
  function Seeded() {
    const [doc, setDoc] = React.useState<Record<string, unknown>>({
      providers: [{ name: "demo", type: "openai" }],
      models: [],
    });
    return (
      <SettingsSection
        section={providersSection}
        schema={schema}
        doc={doc}
        setDoc={(next) => {
          latest = next;
          setDoc(next);
        }}
      />
    );
  }

  render(<Seeded />);
  fireEvent.click(screen.getByTestId("settings-master-item-0"));
  fireEvent.click(await screen.findByTestId("provider-model-toggle-m1"));

  expect(latest.models).toEqual([
    { model: "demo/m1", max_context_tokens: 131072 },
  ]);
});

// For a model the provider reports no window for, the models catalog's window,
// max_tokens and image support arrive together, written into
// max_context_tokens, max_tokens and multimodal.
test("a model added from the provider list carries the catalog's window, max_tokens and image support", async () => {
  vi.stubGlobal(
    "fetch",
    vi.fn(async () => ({
      ok: true,
      json: async () => ({
        ok: true,
        models: [
          {
            id: "m1",
            catalog: {
              context_window: 200000,
              max_tokens: 40000,
              multimodal: true,
              image_output: true,
            },
          },
          {
            id: "hybrid",
            multimodal: false,
            image_output: true,
            decisions: { enable: true, api: "systemone" },
            catalog: { multimodal: true, image_output: false },
          },
        ],
      }),
    })),
  );
  const schema: JsonSchema = {
    type: "object",
    properties: {
      providers: rootSchema.properties!.providers!,
      models: {
        type: "array",
        title: "Logical models",
        items: {
          type: "object",
          properties: {
            model: { type: "string", title: "Model id" },
            max_context_tokens: {
              type: "integer",
              title: "Context window (tokens)",
            },
            max_tokens: { type: "integer", title: "Max tokens" },
            multimodal: { type: "boolean", title: "Multimodal" },
            image_generation: { type: "boolean", title: "Image generation" },
            decisions: { type: "object" },
            reasoning_levels: {
              type: "array",
              title: "Reasoning levels",
              items: { type: "string" },
            },
          },
          "x-coddy-property-order": [
            "model",
            "max_context_tokens",
            "max_tokens",
            "multimodal",
            "image_generation",
            "decisions",
            "reasoning_levels",
          ],
        },
      },
    },
  };
  let latest: Record<string, unknown> = {};
  function Seeded() {
    const [doc, setDoc] = React.useState<Record<string, unknown>>({
      providers: [
        { name: "demo", type: "openai", api_base: "http://localhost:8000/v1" },
      ],
      models: [],
    });
    return (
      <SettingsSection
        section={providersSection}
        schema={schema}
        doc={doc}
        setDoc={(next) => {
          latest = next;
          setDoc(next);
        }}
      />
    );
  }

  render(<Seeded />);
  fireEvent.click(screen.getByTestId("settings-master-item-0"));
  fireEvent.click(await screen.findByTestId("provider-model-toggle-m1"));

  expect(latest.models).toEqual([
    {
      model: "demo/m1",
      max_context_tokens: 200000,
      max_tokens: 40000,
      multimodal: true,
      image_generation: true,
    },
  ]);
  fireEvent.click(await screen.findByTestId("provider-model-toggle-hybrid"));
  expect(latest.models).toContainEqual({
    model: "demo/hybrid",
    max_context_tokens: 0,
    max_tokens: 0,
    multimodal: false,
    image_generation: true,
    decisions: { enable: true, api: "systemone", detected: true },
  });
});

// The provider form is three blocks: Provider settings, Advanced settings
// (folded until its legend is clicked: the credential command, the proxy and
// the timeout) and the Models list.
test("the provider form groups its fields: provider settings, folded advanced settings, models", () => {
  vi.stubGlobal(
    "fetch",
    vi.fn(async () => ({
      ok: true,
      json: async () => ({ ok: true, models: [] }),
    })),
  );
  render(<Harness provider={{ name: "demo", type: "openai", api_key: "k" }} />);
  fireEvent.click(screen.getByTestId("settings-master-item-0"));

  const main = screen.getByTestId("settings-group-provider");
  const advanced = screen.getByTestId("settings-group-advanced");
  expect(main.querySelector("legend")?.textContent).toBe("Provider settings");
  expect(main.querySelector('[aria-label="Provider id"]')).not.toBeNull();
  expect(main.querySelector('[aria-label="API key"]')).not.toBeNull();
  expect(main.querySelector('[aria-label="API key command"]')).toBeNull();

  const toggle = screen.getByTestId("settings-group-advanced-toggle");
  expect(toggle.textContent).toBe("Advanced settings");
  expect(toggle.getAttribute("aria-expanded")).toBe("false");
  const body = advanced.querySelector(".settings-form-group-body")!;
  expect(body.hasAttribute("hidden")).toBe(true);
  expect(body.querySelector('[aria-label="API key command"]')).not.toBeNull();
  expect(
    body.querySelector('[data-testid="proxy-setting-url"]'),
  ).not.toBeNull();

  fireEvent.click(toggle);
  expect(toggle.getAttribute("aria-expanded")).toBe("true");
  expect(body.hasAttribute("hidden")).toBe(false);

  // Blocks in order, the models list last.
  const blocks = [
    ...document.querySelectorAll(
      '[data-testid="settings-group-provider"], [data-testid="settings-group-advanced"], [data-testid="provider-models"]',
    ),
  ].map((el) => el.getAttribute("data-testid"));
  expect(blocks).toEqual([
    "settings-group-provider",
    "settings-group-advanced",
    "provider-models",
  ]);
});

// A logical model's form reads in four blocks: which model it is and what it
// takes in, how it answers, how hard it thinks, and which toolset it is
// offered its tools by.
test("the logical model form groups its fields: model, generation, reasoning, tools", async () => {
  stubModelsAndLevels([]);
  const schema: JsonSchema = {
    type: "object",
    properties: {
      models: {
        type: "array",
        title: "Logical models",
        items: {
          type: "object",
          properties: {
            model: { type: "string", title: "Model id" },
            max_tokens: { type: "integer", title: "Max tokens" },
            temperature: { type: "number", title: "Temperature" },
            max_context_tokens: {
              type: "integer",
              title: "Context window (tokens)",
            },
            multimodal: { type: "boolean", title: "Multimodal" },
            stream: { type: "boolean", title: "Stream responses" },
            reasoning_levels: {
              type: "array",
              title: "Reasoning levels",
              items: { type: "string" },
            },
            reasoning_default: {
              type: "string",
              title: "Default reasoning level",
            },
            allow_reasoning_off: {
              type: "boolean",
              title: "Allow disabling reasoning",
              default: false,
            },
            toolset: { type: "string", title: "Toolset" },
          },
          "x-coddy-property-order": [
            "model",
            "max_tokens",
            "temperature",
            "max_context_tokens",
            "multimodal",
            "stream",
            "reasoning_levels",
            "reasoning_default",
            "allow_reasoning_off",
            "toolset",
          ],
        },
      },
    },
  } as JsonSchema;
  render(
    <SettingsSection
      section={modelsSection}
      schema={schema}
      doc={{ providers: [{ name: "demo" }], models: [{ model: "demo/m1" }] }}
      setDoc={() => {}}
    />,
  );
  fireEvent.click(screen.getByTestId("settings-master-item-0"));

  const legends = [
    ...document.querySelectorAll(".settings-schema-root > fieldset > legend"),
  ].map((l) => l.textContent);
  expect(legends).toEqual(["Model", "Generation", "Reasoning", "Tools"]);
  const model = screen.getByTestId("settings-group-model");
  expect(model.textContent).toContain("Model id");
  expect(model.textContent).toContain("Context window (tokens)");
  expect(model.textContent).toContain("Multimodal");
  const generation = screen.getByTestId("settings-group-generation");
  expect(generation.textContent).toContain("Max tokens");
  expect(generation.textContent).toContain("Temperature");
  expect(generation.textContent).toContain("Stream responses");
  const reasoning = screen.getByTestId("settings-group-reasoning");
  expect(reasoning.textContent).toContain("Reasoning levels");
  expect(reasoning.textContent).toContain("Default reasoning level");
  expect(reasoning.textContent).toContain("Allow disabling reasoning");
  const tools = screen.getByTestId("settings-group-tools");
  expect(within(tools).getByLabelText("Toolset")).toBeTruthy();
});

// A model names one of the presets of the Toolsets tab, or none: the form
// offers exactly those, and a toolset the presets no longer have stays on
// offer rather than being changed behind the operator's back.
const toolsetsSchema: JsonSchema = {
  type: "object",
  properties: {
    models: {
      type: "array",
      title: "Logical models",
      items: {
        type: "object",
        properties: {
          model: { type: "string", title: "Model id" },
          toolset: { type: "string", title: "Toolset" },
        },
        "x-coddy-property-order": ["model", "toolset"],
      },
    },
    toolsets: {
      type: "array",
      title: "Toolsets",
      items: {
        type: "object",
        properties: {
          name: { type: "string", title: "Name" },
          tools: {
            type: "array",
            title: "Allowed tools",
            items: { type: "string" },
          },
          disallowed_tools: {
            type: "array",
            title: "Disallowed tools",
            items: { type: "string" },
          },
        },
        "x-coddy-property-order": ["name", "tools", "disallowed_tools"],
      },
    },
  },
};

const toolsetsSection: SectionDescriptor = {
  id: "toolsets",
  label: "Toolsets",
  kind: "array",
  schemaKey: "toolsets",
  labelField: "name",
};

function ToolsetsHarness(props: {
  section: SectionDescriptor;
  model?: Record<string, unknown>;
  toolsets?: Record<string, unknown>[];
}) {
  const [doc, setDoc] = React.useState<Record<string, unknown>>({
    providers: [{ name: "demo", type: "openai" }],
    models: [props.model ?? { model: "demo/small" }],
    toolsets: props.toolsets ?? [
      { name: "coding", tools: ["read", "grep"] },
      { name: "no-net", disallowed_tools: ["webfetch"] },
    ],
  });
  return (
    <>
      <output data-testid="settings-doc">{JSON.stringify(doc)}</output>
      <SettingsSection
        section={props.section}
        schema={toolsetsSchema}
        doc={doc}
        setDoc={setDoc}
      />
    </>
  );
}

/** The document the harness holds. */
function savedDoc(): Record<string, unknown> {
  return JSON.parse(screen.getByTestId("settings-doc").textContent || "{}");
}

/** The first model row of the document the harness holds. */
function firstModel(): Record<string, unknown> {
  return (savedModels() as Record<string, unknown>[])[0]!;
}

/** The list a row form draws under that name, as a fieldset. */
function toolList(name: string): HTMLElement {
  const legend = screen.getByText(name, { selector: ".settings-legend-line" });
  return legend.closest("fieldset") as HTMLElement;
}

test("a model row picks its toolset from the presets, or none", () => {
  render(<ToolsetsHarness section={modelsSection} />);
  fireEvent.click(screen.getByTestId("settings-master-item-0"));

  const select = screen.getByTestId("model-toolset") as HTMLSelectElement;
  expect([...select.options].map((o) => o.textContent)).toEqual([
    "None: every tool",
    "coding",
    "no-net",
  ]);
  expect(select.value).toBe("");
  fireEvent.change(select, { target: { value: "coding" } });
  expect(firstModel()).toEqual({ model: "demo/small", toolset: "coding" });
  fireEvent.change(select, { target: { value: "" } });
  expect(firstModel()).toEqual({ model: "demo/small" });
});

test("a model naming a toolset the presets no longer have keeps it on offer", () => {
  render(
    <ToolsetsHarness
      section={modelsSection}
      model={{ model: "demo/small", toolset: "gone" }}
    />,
  );
  fireEvent.click(screen.getByTestId("settings-master-item-0"));
  const select = screen.getByTestId("model-toolset") as HTMLSelectElement;
  expect(select.value).toBe("gone");
  expect([...select.options].map((o) => o.value)).toContain("gone");
});

test("the Toolsets tab edits the lists of a preset in place", () => {
  render(<ToolsetsHarness section={toolsetsSection} />);
  expect(screen.getByTestId("settings-master-item-0").textContent).toContain(
    "coding",
  );
  fireEvent.click(screen.getByTestId("settings-master-item-0"));

  const allowed = screen.getByLabelText("Allowed tools 1") as HTMLInputElement;
  expect(allowed.value).toBe("read");
  fireEvent.change(allowed, { target: { value: "glob" } });
  fireEvent.click(within(toolList("Allowed tools")).getByText("Add"));
  fireEvent.change(screen.getByLabelText("Allowed tools 3"), {
    target: { value: "context7__*" },
  });
  fireEvent.click(within(toolList("Disallowed tools")).getByText("Add"));
  fireEvent.change(screen.getByLabelText("Disallowed tools 1"), {
    target: { value: "ssh_*" },
  });
  const presets = savedDoc().toolsets as Record<string, unknown>[];
  expect(presets[0]).toEqual({
    name: "coding",
    tools: ["glob", "grep", "context7__*"],
    disallowed_tools: ["ssh_*"],
  });
});

test("renaming a preset renames it on the models that name it", () => {
  render(
    <ToolsetsHarness
      section={toolsetsSection}
      model={{ model: "demo/small", toolset: "coding" }}
    />,
  );
  fireEvent.click(screen.getByTestId("settings-master-item-0"));
  fireEvent.change(screen.getByLabelText("Name"), {
    target: { value: "lean" },
  });
  expect(firstModel()).toEqual({ model: "demo/small", toolset: "lean" });
});

test("a toolset added in Settings starts with both lists empty", () => {
  render(<ToolsetsHarness section={toolsetsSection} />);
  fireEvent.click(screen.getByTestId("settings-master-add"));
  const presets = savedDoc().toolsets as Record<string, unknown>[];
  expect(presets).toHaveLength(3);
  expect(presets[2]).toEqual({ name: "", tools: [], disallowed_tools: [] });
});

test("the toolset of a model and the lists of a preset are named in Russian", () => {
  setLocale("ru");
  render(
    <ToolsetsHarness
      section={modelsSection}
      model={{ model: "demo/small", toolset: "coding" }}
    />,
  );
  fireEvent.click(screen.getByTestId("settings-master-item-0"));
  expect(screen.getByLabelText("Набор инструментов")).toBeTruthy();
  expect(
    (screen.getByTestId("model-toolset") as HTMLSelectElement).options[0]!
      .textContent,
  ).toBe("Нет: все инструменты");
  cleanup();

  render(<ToolsetsHarness section={toolsetsSection} />);
  fireEvent.click(screen.getByTestId("settings-master-item-0"));
  expect(screen.getByLabelText("Разрешённые инструменты 1")).toBeTruthy();
  expect(
    within(toolList("Запрещённые инструменты")).getByText("Добавить"),
  ).toBeTruthy();
});

// The queue mode answers what Enter does with a message written during a
// turn: it belongs with the model and the turn cap, never loose between the
// fieldsets of the tab.
test("the agent tab keeps the queue mode inside its model and turns fieldset", () => {
  const agentSection: SectionDescriptor = {
    id: "agent",
    label: "ReAct loop",
    kind: "object",
    schemaKey: "agent",
  };
  const schema = {
    type: "object",
    properties: {
      agent: {
        type: "object",
        properties: {
          model: { type: "string", title: "Default model" },
          queue_mode: {
            type: "string",
            title: "Queue mode",
            enum: ["steer", "after_turn"],
          },
          max_turns: { type: "integer", title: "Max turns" },
          llm_retry_max: { type: "integer", title: "LLM retry max" },
        },
        "x-coddy-property-order": [
          "model",
          "queue_mode",
          "max_turns",
          "llm_retry_max",
        ],
      },
    },
  } as JsonSchema;
  render(
    <SettingsSection
      section={agentSection}
      schema={schema}
      doc={{ agent: { queue_mode: "after_turn" } }}
      setDoc={() => {}}
    />,
  );
  const turn = screen.getByTestId("settings-group-turn");
  expect(turn.textContent).toContain("Queue mode");
  expect(
    screen.getByRole("combobox", { name: "Queue mode" }).closest("fieldset"),
  ).toBe(turn);
});

// The settings search index and the drawing are held together here. The page
// is the served schema's own (internal/config/testdata) filled with a document
// from configFromSchema, and every tab and every row form of the two lists is
// drawn and read back (drawnBoxes), then compared with the index entries
// that stand for it, exactly and in both directions.
describe("settings search index matches the drawing", () => {
  type Scenario = {
    name: string;
    schema: JsonSchema;
    lang: "en" | "ru";
    telegram: boolean;
  };
  const AGENT_EN: Scenario = {
    name: "an agent in English",
    schema: AGENT_SCHEMA,
    lang: "en",
    telegram: false,
  };
  const AGENT_RU: Scenario = {
    name: "an agent in Russian",
    schema: AGENT_SCHEMA,
    lang: "ru",
    telegram: false,
  };
  const AGENT_TELEGRAM: Scenario = {
    name: "an agent inside Telegram",
    schema: AGENT_SCHEMA,
    lang: "en",
    telegram: true,
  };
  const RELAY_EN: Scenario = {
    name: "a relay in English",
    schema: RELAY_SCHEMA,
    lang: "en",
    telegram: false,
  };
  const RELAY_RU: Scenario = {
    name: "a relay in Russian",
    schema: RELAY_SCHEMA,
    lang: "ru",
    telegram: false,
  };
  const SCENARIOS = [AGENT_EN, AGENT_RU, AGENT_TELEGRAM, RELAY_EN, RELAY_RU];

  /** A tab, or one row form of a list tab, drawn once. */
  type Page = {
    section: string;
    row: string | null;
    /** The entries of the index that stand for this page. */
    expected: SettingsSearchEntry[];
    drawn: DrawnBox[];
    legends: DrawnLegend[];
  };

  const where = (sc: Scenario, page: Page) =>
    `${sc.name}, ${page.section}${page.row === null ? "" : ` / ${page.row}`}`;

  /** The index of the scenario's document, in its language and launch. */
  function indexFor(sc: Scenario): SettingsSearchEntry[] {
    applyPage(sc);
    return buildSettingsSearchIndex({
      sections: deriveSettingsSections(sc.schema),
      schema: sc.schema,
      doc: configFromSchema(sc.schema),
    });
  }

  /** Lets the requests a tab starts when it mounts answer. */
  const settled = () =>
    act(async () => {
      await new Promise((resolve) => setTimeout(resolve, 0));
    });

  const entriesOf = (
    index: readonly SettingsSearchEntry[],
    section: string,
    row: string | null,
  ) =>
    index.filter(
      (e) => e.section === section && e.row === row && e.kind !== "section",
    );

  async function readPage(
    sc: Scenario,
    index: readonly SettingsSearchEntry[],
    section: string,
    row: string | null,
  ): Promise<Page> {
    const view = await openSettings({
      schema: sc.schema,
      lang: sc.lang,
      telegram: sc.telegram,
      section,
      item: row,
    });
    await settled();
    // The System tab is a chunk loaded on demand: its page is read once drawn.
    await waitFor(
      () =>
        expect(document.querySelector("[data-settings-pending]")).toBeNull(),
      { timeout: 10_000 },
    );
    const page = {
      section,
      row,
      expected: entriesOf(index, section, row),
      drawn: drawnBoxes(document.body),
      legends: drawnLegends(document.body),
    };
    expect(view.fetch.unexpected, "requests the stub refused").toEqual([]);
    view.unmount();
    return page;
  }

  /** Every tab of the scenario, and every row form a list tab can open. */
  async function readPages(sc: Scenario): Promise<Page[]> {
    const index = indexFor(sc);
    const pages: Page[] = [];
    for (const section of deriveSettingsSections(sc.schema)) {
      pages.push(await readPage(sc, index, section.id, null));
      for (const e of index) {
        if (e.kind === "row" && e.section === section.id) {
          pages.push(await readPage(sc, index, section.id, e.row));
        }
      }
    }
    return pages;
  }

  // One reading per scenario, shared by the tests below.
  const readings = new Map<Scenario, Promise<Page[]>>();
  function pagesOf(sc: Scenario): Promise<Page[]> {
    let pages = readings.get(sc);
    if (pages === undefined) {
      pages = readPages(sc);
      readings.set(sc, pages);
    }
    return pages;
  }

  test("authentication fields are searchable by their displayed names in both languages", async () => {
    for (const [sc, names] of [
      [AGENT_EN, ["Enabled", "Login", "Password", "Session duration (hours)"]],
      [AGENT_RU, ["Включено", "Логин", "Пароль", "Длительность сеанса (часы)"]],
    ] as const) {
      const index = indexFor(sc);
      const page = await readPage(sc, index, "httpserver", null);
      for (const name of names) {
        const hit = searchSettings(index, name, index.length).hits.find(
          ({ entry }) =>
            entry.section === "httpserver" &&
            entry.kind === "field" &&
            entry.names.includes(name),
        );
        expect(hit, `${sc.name}: ${name}`).toBeDefined();
        expect(
          page.drawn.some(
            (box) =>
              box.anchor === hit!.entry.anchor && box.names.includes(name),
          ),
        ).toBe(true);
      }
    }
  });

  test("every drawn anchor is indexed and every indexed anchor is drawn, once or once per entry its list draws, tab by tab and row by row", async () => {
    for (const sc of SCENARIOS) {
      const pages = await pagesOf(sc);
      for (const page of pages) {
        expect(
          drawingDifferences(page.expected, page.drawn).anchors,
          where(sc, page),
        ).toEqual([]);
        // A page that has entries is not an empty drawing.
        expect(page.drawn.length > 0, where(sc, page)).toBe(
          page.expected.length > 0,
        );
      }
    }
    // The rows a name can open are drawn one by one; the unnamed row and the
    // two rows that share a name are not among them.
    const rows = (await pagesOf(AGENT_EN))
      .filter((p) => p.row !== null)
      .map((p) => `${p.section}/${p.row}`);
    expect(rows).toEqual([
      "providers/openai",
      "providers/anthropic",
      "providers/neuraldeep",
      "providers/codex",
      "providers/devin",
      "models/demo/qwen3-27b",
      "models/demo/llama-3",
    ]);
  }, 240_000);

  // The System tab draws four blocks whatever the server answers, and the
  // charts and the provider rows (which the build decides) have no anchor.
  test("the System tab draws exactly the anchors the index holds, with and without the metrics block and with no document at all", async () => {
    const index = indexFor(AGENT_EN);
    const expected = entriesOf(index, "status", null);
    expect(expected.map((e) => e.anchor)).toEqual(
      ["installation", "subsystems", "disk", "activity"].map((id) =>
        landmarkAnchor("status", id),
      ),
    );
    const answers = [
      ["with metrics", { status: 200, body: fakeStatus() }],
      [
        "without metrics",
        { status: 200, body: fakeStatus({ metrics: undefined }) },
      ],
      ["a server that does not report its status", { status: 404 }],
    ] as const;
    for (const [name, status] of answers) {
      const view = await openSettings({
        schema: AGENT_SCHEMA,
        section: "status",
        status,
      });
      await screen.findByTestId("system-section", {}, { timeout: 10_000 });
      await settled();
      const drawn = drawnBoxes(document.body);
      expect(drawingDifferences(expected, drawn), name).toEqual({
        anchors: [],
        fields: [],
        headings: [],
      });
      expect(
        drawn.map((d) => d.anchor),
        name,
      ).toEqual(expected.map((e) => e.anchor));
      expect(
        legendsOutsideTheIndex(expected, drawnLegends(document.body)),
        name,
      ).toEqual([]);
      expect(view.fetch.unexpected, name).toEqual([]);
      view.unmount();
    }
  }, 60_000);

  test("each field box draws the same names and descriptions as its entry, in any order", async () => {
    for (const sc of SCENARIOS) {
      for (const page of await pagesOf(sc)) {
        expect(
          drawingDifferences(page.expected, page.drawn).fields,
          where(sc, page),
        ).toEqual([]);
      }
    }
    // Two names in one box: the proxy's switch and its URL, a model's
    // provider and its id; the box that draws the other one's text with its
    // own (i) holds both descriptions.
    const pages = await pagesOf(AGENT_EN);
    const box = (section: string, row: string, anchor: string) =>
      pages
        .find((p) => p.section === section && p.row === row)!
        .drawn.find((d) => d.anchor === anchor)!;
    const proxy = box("providers", "openai", "providers:proxy");
    expect([...proxy.names].sort()).toEqual(
      [messagesEn["settings.providerProxy.ignoreSystem"], "Proxy URL"].sort(),
    );
    expect(proxy.descriptions).toHaveLength(2);
    const model = box("models", "demo/qwen3-27b", "models:model");
    expect([...model.names].sort()).toEqual(
      [messagesEn["settings.field.provider"], "Model id"].sort(),
    );
    expect(model.descriptions).toEqual([]);
    // Russian draws its own texts, not the English ones.
    const ru = (await pagesOf(AGENT_RU))
      .find((p) => p.section === "providers" && p.row === "openai")!
      .drawn.find((d) => d.anchor === "providers:proxy")!;
    expect(ru.names).toContain(
      messagesRu["settings.providerProxy.ignoreSystem"],
    );
  }, 240_000);

  test("a block or a landmark is its heading and the heading's (i), never what it holds", async () => {
    for (const sc of SCENARIOS) {
      for (const page of await pagesOf(sc)) {
        expect(
          drawingDifferences(page.expected, page.drawn).headings,
          where(sc, page),
        ).toEqual([]);
        for (const d of page.drawn) {
          if (d.kind === "group" || d.kind === "landmark") {
            expect(d.names, `${where(sc, page)}: ${d.anchor}`).toHaveLength(1);
            expect(d.descriptions.length).toBeLessThanOrEqual(1);
          }
        }
      }
    }
    // MCP discovery holds a second (i), on its select; the landmark does not.
    const discovery = (await pagesOf(AGENT_EN))
      .find((p) => p.section === "mcp_servers")!
      .drawn.find(
        (d) => d.anchor === landmarkAnchor("mcp_servers", "discovery"),
      )!;
    expect(discovery.hints).toBe(2);
    expect(discovery.descriptions).toEqual([
      messagesEn["mcp.discovery.description"],
    ]);
    expect(discovery.names).toEqual([messagesEn["mcp.discovery.legend"]]);
  }, 240_000);

  test("no legend and no section label a tab or a row form draws escapes the index: each is the heading of an indexed box", async () => {
    let seen = 0;
    for (const sc of SCENARIOS) {
      for (const page of await pagesOf(sc)) {
        expect(
          legendsOutsideTheIndex(page.expected, page.legends),
          where(sc, page),
        ).toEqual([]);
        seen += page.legends.length;
      }
    }
    expect(seen).toBeGreaterThan(100);

    // The kinds of heading the drawer has, each of them read: a block of the
    // schema's layout (folded or not), the fieldset of a nested object and of
    // a list, the fieldsets of a provider's and a model's form, a hand-drawn
    // block and the labels of the Appearance sheet.
    const agent = await pagesOf(AGENT_EN);
    const legends = (section: string, row: string | null) =>
      agent
        .find((p) => p.section === section && p.row === row)!
        .legends.map((l) => `${l.text} | ${l.anchor}`);
    expect(legends("agent", null)).toContain(
      `${messagesEn["settings.group.agent.turn"]} | group:agent:turn`,
    );
    expect(legends("providers", "openai")).toContain(
      `${messagesEn["settings.providers.group.advanced"]} | group:providers:advanced`,
    );
    expect(legends("models", "demo/qwen3-27b")).toContain(
      `${messagesEn["settings.models.group.generation"]} | group:models:generation`,
    );
    expect(legends("compaction", null)).toContain(
      "Tool result eviction | compaction:result_eviction",
    );
    expect(legends("logger", null)).toContain(
      "Component levels | logger:levels",
    );
    expect(legends("mcp_servers", null)).toContain(
      `${messagesEn["mcp.discovery.legend"]} | ${landmarkAnchor("mcp_servers", "discovery")}`,
    );
    const labels = legends("appearance", null);
    expect(labels).toContain(
      `${messagesEn["appearance.themeLabel"]} | ${landmarkAnchor("appearance", "theme")}`,
    );
    expect(labels).toHaveLength(4);
  }, 240_000);

  test("the legend check fails a heading whose box lost its anchor and a box whose entry is gone", async () => {
    const index = indexFor(AGENT_EN);
    const open = async () => {
      const view = await openSettings({
        schema: AGENT_SCHEMA,
        section: "agent",
      });
      await settled();
      return view;
    };
    const turn = () => screen.getByTestId("settings-group-turn");
    const check = () =>
      legendsOutsideTheIndex(
        entriesOf(index, "agent", null),
        drawnLegends(document.body),
      );

    const view = await open();
    expect(check()).toEqual([]);

    // The group's fieldset loses its anchor: its legend stands in no box.
    const anchor = turn().getAttribute("data-settings-anchor")!;
    turn().removeAttribute("data-settings-anchor");
    expect(check()).toEqual([
      `the legend "${messagesEn["settings.group.agent.turn"]}" is drawn in no box`,
    ]);
    turn().setAttribute("data-settings-anchor", anchor);
    expect(check()).toEqual([]);

    // The index loses the group: the legend stands in a box with no entry.
    const lost = legendsOutsideTheIndex(
      entriesOf(index, "agent", null).filter((e) => e.anchor !== anchor),
      drawnLegends(document.body),
    );
    expect(lost).toEqual([
      `the legend "${messagesEn["settings.group.agent.turn"]}" stands in ${anchor}, which has no entry`,
    ]);

    // The group is renamed in the drawing only: its entry no longer names it.
    turn().querySelector(
      "legend .settings-legend-line",
    )!.firstChild!.textContent = "Turns";
    expect(check()).toHaveLength(1);
    expect(check()[0]).toContain('the legend "Turns"');
    view.unmount();
  }, 120_000);

  test("an empty list, a list of two and a list edited after the index was built all agree with the index", async () => {
    const index = indexFor(AGENT_EN);
    const expected = entriesOf(index, "logger", null);
    const levelsWith = (count: number) => {
      const config = configFromSchema(AGENT_SCHEMA);
      (config["logger"] as Record<string, unknown>)["levels"] = Array.from(
        { length: count },
        (_, i) => ({ component: `component-${i}`, level: "debug" }),
      );
      return config;
    };
    const open = async (count: number) => {
      const view = await openSettings({
        schema: AGENT_SCHEMA,
        config: levelsWith(count),
        section: "logger",
      });
      await settled();
      return view;
    };
    /** The levels list of the page: its frames, and the differences. */
    const compare = (frames: number) => {
      const drawn = drawnBoxes(document.body);
      expect(drawn.find((d) => d.anchor === "logger:levels")!.frames).toBe(
        frames,
      );
      expect(
        drawn.filter((d) => d.anchor === "logger:levels.component"),
      ).toHaveLength(frames);
      expect(drawingDifferences(expected, drawn)).toEqual({
        anchors: [],
        fields: [],
        headings: [],
      });
    };

    // The list draws no entry: its fields are not drawn, and nothing is
    // missing for it.
    const empty = await open(0);
    compare(0);
    empty.unmount();

    const two = await open(2);
    compare(2);
    two.unmount();

    // Edited after the index was built: an entry added, then removed.
    const edited = await open(1);
    compare(1);
    const list = () =>
      document.querySelector<HTMLElement>(
        '[data-settings-anchor="logger:levels"]',
      )!;
    fireEvent.click(
      within(list()).getByRole("button", {
        name: translate("settings.array.add"),
      }),
    );
    compare(2);
    const removers = () =>
      within(list()).getAllByRole("button", {
        name: translate("settings.array.removeAria"),
      });
    fireEvent.click(removers()[0]!);
    compare(1);
    fireEvent.click(removers()[0]!);
    compare(0);
    edited.unmount();
  }, 120_000);

  test("inside Telegram the Appearance tab draws no Notifications block, and the index holds none", async () => {
    const anchor = landmarkAnchor("appearance", "notifications");
    const appearance = async (sc: Scenario) =>
      (await pagesOf(sc)).find((p) => p.section === "appearance")!;
    const outside = await appearance(AGENT_EN);
    expect(outside.drawn.map((d) => d.anchor)).toContain(anchor);
    expect(outside.expected.map((e) => e.anchor)).toContain(anchor);
    const inside = await appearance(AGENT_TELEGRAM);
    expect(inside.drawn.map((d) => d.anchor)).not.toContain(anchor);
    expect(inside.expected.map((e) => e.anchor)).not.toContain(anchor);
    // Theme, simplified mode, wallpaper and language remain in drawing order.
    expect(inside.drawn.map((d) => d.anchor)).toEqual([
      landmarkAnchor("appearance", "theme"),
      landmarkAnchor("appearance", "simple"),
      landmarkAnchor("appearance", "wallpaper"),
      landmarkAnchor("appearance", "language"),
    ]);
    expect(drawingDifferences(inside.expected, inside.drawn)).toEqual({
      anchors: [],
      fields: [],
      headings: [],
    });
  }, 240_000);

  test("the comparison reports a leaf the index lost, a stale entry and a changed name", async () => {
    const pages = await pagesOf(AGENT_EN);
    const page = pages.find((p) => p.section === "agent" && p.row === null)!;
    const leaf = page.expected.find((e) => e.anchor === "agent:max_turns")!;
    expect(leaf).toBeDefined();
    const none = { anchors: [], fields: [], headings: [] };
    expect(drawingDifferences(page.expected, page.drawn)).toEqual(none);

    // A leaf entry deleted: its box is drawn and nothing stands for it.
    const lost = drawingDifferences(
      page.expected.filter((e) => e !== leaf),
      page.drawn,
    );
    expect(lost.anchors).toEqual(["agent:max_turns is drawn and has no entry"]);

    // A stale entry: an anchor no box carries.
    const stale = drawingDifferences(
      [...page.expected, { ...leaf, anchor: "agent:ghost", id: "ghost" }],
      page.drawn,
    );
    expect(stale.anchors).toEqual([
      "agent:ghost is drawn 0 times, once expected",
    ]);

    // A primary name changed.
    const renamed = drawingDifferences(
      page.expected.map((e) =>
        e === leaf ? { ...e, names: ["Turn limit"] } : e,
      ),
      page.drawn,
    );
    expect(renamed.fields).toHaveLength(1);
    expect(renamed.fields[0]).toContain("agent:max_turns");
  }, 240_000);

  test("each entry is found by its primary name", () => {
    for (const sc of [AGENT_EN, AGENT_RU, RELAY_EN, RELAY_RU]) {
      const index = indexFor(sc);
      expect(index.length).toBeGreaterThan(0);
      for (const entry of index) {
        const name = entry.names[0]!;
        expect(name, `${sc.name}: ${entry.id}`).not.toBe("");
        const { hits } = searchSettings(index, name, index.length);
        expect(
          hits.some((h) => h.entry.id === entry.id),
          `${sc.name}: ${name}`,
        ).toBe(true);
      }
    }
  });
});

// The Metrics tab is drawn from the server's schema, whose text is English; the
// dictionary has to cover every label and hint, or the Russian form shows a
// mix.
test("the Metrics tab names its fields and their hints in Russian", () => {
  setLocale("ru");
  const metricsSection: SectionDescriptor = {
    id: "metrics",
    label: "Метрики",
    kind: "object",
    schemaKey: "metrics",
  };
  const english: Record<string, [string, string]> = {
    enable: ["Enabled", "Serve /metrics from this process."],
    host: ["Listen host", "Bind address."],
    port: ["Listen port", "Port to bind."],
    token: ["Token", "Bearer credential a scrape must present."],
  };
  const field = (type: string, name: string) => ({
    type,
    title: english[name]![0],
    description: english[name]![1],
  });
  const schema = {
    type: "object",
    properties: {
      metrics: {
        type: "object",
        title: "Metrics",
        description: "Prometheus exporter on a port of its own.",
        "x-coddy-property-order": ["enable", "host", "port", "token"],
        properties: {
          enable: field("boolean", "enable"),
          host: field("string", "host"),
          port: field("integer", "port"),
          token: {
            ...field("string", "token"),
            writeOnly: true,
            "x-coddy-configured": "token_configured",
          },
        },
      },
    },
  } as JsonSchema;
  render(
    <SettingsSection
      section={metricsSection}
      schema={schema}
      doc={{ metrics: { enable: false, token_configured: true } }}
      setDoc={() => {}}
    />,
  );

  expect(screen.getByLabelText("Адрес прослушивания")).toBeTruthy();
  expect(screen.getByLabelText("Порт")).toBeTruthy();
  expect(screen.getByLabelText("Токен")).toBeTruthy();
  const hints = screen.getAllByTestId("field-hint").map((hint) => {
    fireEvent.mouseEnter(hint);
    const tip = screen.getByTestId("field-hint-tip").textContent ?? "";
    fireEvent.mouseLeave(hint);
    return tip;
  });
  const shown = [document.body.textContent ?? "", ...hints].join("\n");
  for (const text of Object.values(english).flat()) {
    expect(shown).not.toContain(text);
  }
  expect(hints.length).toBeGreaterThanOrEqual(4);
  for (const hint of hints) {
    expect(hint).toMatch(/[а-яё]/i);
  }
});

test.each([
  ["openai", "OpenAI/Go", ""],
  ["anthropic", "Anthropic/Go", ""],
  ["anthropic", "Anthropic/Go", "openai"],
  ["openai", "OpenAI/Go", "anthropic"],
])(
  "%s provider defaults to its SDK and saves Coddy",
  (type, label, userAgent) => {
    let doc: Record<string, unknown> = {};
    render(
      <Harness
        provider={{ name: "test", type, user_agent: userAgent }}
        onDoc={(next) => {
          doc = next;
        }}
      />,
    );
    fireEvent.click(screen.getByTestId("settings-master-item-0"));
    fireEvent.click(screen.getByRole("button", { name: "Advanced settings" }));
    const field = screen.getByLabelText("User-Agent");
    expect(field).toHaveValue("");
    expect(
      within(field).getByRole("option", { name: `${label} (default)` }),
    ).toBeTruthy();
    fireEvent.change(field, { target: { value: "coddy" } });
    expect((doc.providers as Record<string, unknown>[])[0]?.user_agent).toBe(
      "coddy",
    );
  },
);

test("managed providers hide the compatible identity selector", () => {
  render(<Harness provider={{ name: "test", type: "neuraldeep" }} />);
  fireEvent.click(screen.getByTestId("settings-master-item-0"));
  fireEvent.click(screen.getByRole("button", { name: "Advanced settings" }));
  expect(screen.queryByLabelText("User-Agent")).toBeNull();
});

test("Anthropic prompt cache TTL can be set or reset in Advanced settings", () => {
  let doc: Record<string, unknown> = {};
  render(
    <Harness
      provider={{ name: "test", type: "anthropic" }}
      onDoc={(next) => (doc = next)}
    />,
  );
  fireEvent.click(screen.getByTestId("settings-master-item-0"));
  openAdvanced();
  const field = within(screen.getByTestId("settings-group-advanced")).getByRole(
    "combobox",
    { name: "Prompt cache TTL" },
  );
  expect(field).toHaveValue("");
  expect(
    within(field)
      .getAllByRole("option")
      .map((option) => option.textContent),
  ).toEqual(["5 minutes (default)", "1 hour"]);
  for (const value of ["1h", ""]) {
    fireEvent.change(field, { target: { value } });
    expect(doc.providers).toEqual([
      { name: "test", type: "anthropic", cache_ttl: value },
    ]);
  }
});

test("an explicit Anthropic 5m TTL displays the default without changing the saved value", () => {
  let doc: Record<string, unknown> = {};
  render(
    <Harness
      provider={{ name: "test", type: "anthropic", cache_ttl: "5m" }}
      onDoc={(next) => (doc = next)}
    />,
  );
  fireEvent.click(screen.getByTestId("settings-master-item-0"));
  openAdvanced();
  expect(screen.getByLabelText("Prompt cache TTL")).toHaveValue("");
  fireEvent.change(screen.getByLabelText("API base URL"), {
    target: { value: "https://example.com" },
  });
  expect(doc.providers).toEqual([
    {
      name: "test",
      type: "anthropic",
      cache_ttl: "5m",
      api_base: "https://example.com",
    },
  ]);
});

test.each(["openai", "neuraldeep"])(
  "%s providers cannot edit prompt cache TTL",
  (type) => {
    render(<Harness provider={{ name: "test", type }} />);
    fireEvent.click(screen.getByTestId("settings-master-item-0"));
    openAdvanced();
    expect(screen.queryByLabelText("Prompt cache TTL")).toBeNull();
  },
);

test("switching provider types drops the configured prompt cache TTL", () => {
  let doc: Record<string, unknown> = {};
  render(
    <Harness
      provider={{ name: "test", type: "anthropic", cache_ttl: "1h" }}
      onDoc={(next) => (doc = next)}
    />,
  );
  fireEvent.click(screen.getByTestId("settings-master-item-0"));
  openAdvanced();
  const type = screen.getByLabelText("Provider type");
  fireEvent.change(type, { target: { value: "openai" } });
  expect(doc.providers).toEqual([{ name: "test", type: "openai" }]);
  expect(screen.queryByLabelText("Prompt cache TTL")).toBeNull();
  fireEvent.change(type, { target: { value: "anthropic" } });
  expect(screen.getByLabelText("Prompt cache TTL")).toHaveValue("");
});

test("a Kimi catalog selection stores its metadata in the settings document", async () => {
  vi.stubGlobal(
    "fetch",
    vi.fn(async () => ({
      ok: true,
      json: async () => ({
        ok: true,
        models: [{ id: "m1", kimi_protocol: "kimi" }],
      }),
    })),
  );
  const schema: JsonSchema = {
    type: "object",
    properties: {
      providers: rootSchema.properties!.providers!,
      models: {
        type: "array",
        items: {
          type: "object",
          properties: {
            model: { type: "string" },
            kimi_metadata: {
              type: "object",
              properties: {
                model: { type: "string" },
                protocol: { type: "string" },
                mode: { type: "string" },
                region: { type: "string" },
              },
            },
          },
        },
      },
    },
  };
  let latest: Record<string, unknown> = {};
  function SeededKimi() {
    const [doc, setDoc] = React.useState<Record<string, unknown>>({
      providers: [
        { name: "kimi", type: "kimi", mode: "platform", region: "china" },
      ],
      models: [],
    });
    return (
      <SettingsSection
        section={providersSection}
        schema={schema}
        doc={doc}
        setDoc={(next) => {
          latest = next;
          setDoc(next);
        }}
      />
    );
  }
  render(<SeededKimi />);
  fireEvent.click(screen.getByTestId("settings-master-item-0"));
  fireEvent.click(await screen.findByTestId("provider-model-toggle-m1"));
  expect(latest.models).toEqual([
    {
      model: "kimi/m1",
      kimi_metadata: {
        model: "kimi/m1",
        protocol: "kimi",
        mode: "platform",
        region: "china",
      },
    },
  ]);
});

test("Kimi drops a start response after the draft region changes", async () => {
  let finish!: (value: Response) => void;
  const fetcher = vi.fn(async (_url: string, init?: RequestInit) =>
    init?.method === "POST"
      ? new Promise<Response>((resolve) => {
          finish = resolve;
        })
      : new Response(
          JSON.stringify({ connected: false, source: "none", cancelled: true }),
          { status: 200 },
        ),
  );
  vi.stubGlobal("fetch", fetcher);
  const onDoc = vi.fn();
  render(
    <Harness
      provider={{
        name: "kimi",
        type: "kimi",
        mode: "subscription",
        region: "global",
      }}
      onDoc={onDoc}
    />,
  );
  fireEvent.click(screen.getByTestId("settings-master-item-0"));
  fireEvent.click(await screen.findByText("Sign in with Kimi"));
  fireEvent.click(screen.getByRole("combobox", { name: "Kimi region" }));
  fireEvent.mouseDown(screen.getByRole("option", { name: "kimi.com" }));
  await act(async () =>
    finish(
      new Response(
        JSON.stringify({
          login_id: "old",
          user_code: "1234",
          verification_url: "https://www.kimi.ai/code/authorize_device",
          status: "pending",
          mode: "subscription",
          region: "global",
          kimi_identity: "0123456789abcdef0123456789abcdef",
        }),
        { status: 200 },
      ),
    ),
  );
  await waitFor(() =>
    expect(
      fetcher.mock.calls.some(
        ([url, init]) =>
          String(url).includes("/device/old") && init?.method === "DELETE",
      ),
    ).toBe(true),
  );
  expect(screen.queryByDisplayValue("1234")).toBeNull();
  expect(onDoc.mock.calls.at(-1)?.[0].providers[0]).not.toHaveProperty(
    "kimi_identity",
  );
});

test("Kimi keeps accepted identity and sibling metadata across a row rename", async () => {
  const id = "0123456789abcdef0123456789abcdef";
  vi.stubGlobal(
    "fetch",
    vi.fn(
      async (url: string, init?: RequestInit) =>
        new Response(
          JSON.stringify(
            init?.method === "POST" && String(url).includes("/kimi-auth/device")
              ? {
                  login_id: "one",
                  user_code: "1234",
                  verification_url: "https://www.kimi.ai/code/authorize_device",
                  status: "pending",
                  mode: "subscription",
                  region: "global",
                  kimi_identity: id,
                }
              : { connected: false, source: "none", cancelled: true },
          ),
          { status: 200 },
        ),
    ),
  );
  const onDoc = vi.fn();
  render(
    <Harness
      provider={{
        name: "kimi",
        type: "kimi",
        mode: "subscription",
        region: "global",
        other_metadata: "keep",
      }}
      onDoc={onDoc}
    />,
  );
  fireEvent.click(screen.getByTestId("settings-master-item-0"));
  fireEvent.click(await screen.findByText("Sign in with Kimi"));
  await screen.findByDisplayValue("1234");
  fireEvent.change(screen.getByLabelText("Provider id"), {
    target: { value: "renamed" },
  });
  expect(onDoc.mock.calls.at(-1)?.[0].providers[0]).toMatchObject({
    name: "renamed",
    kimi_identity: id,
    other_metadata: "keep",
  });
});

test("a deleted and recreated Kimi row never receives the old login identity", async () => {
  let finish!: (value: Response) => void;
  const fetcher = vi.fn(async (url: string, init?: RequestInit) =>
    init?.method === "POST" && String(url).includes("/kimi-auth/device")
      ? new Promise<Response>((resolve) => {
          finish = resolve;
        })
      : new Response(
          JSON.stringify({
            connected: false,
            source: "none",
            cancelled: true,
            ok: true,
            models: [],
          }),
          { status: 200 },
        ),
  );
  vi.stubGlobal("fetch", fetcher);
  const onDoc = vi.fn();
  render(
    <Harness
      provider={{
        name: "kimi",
        type: "kimi",
        mode: "subscription",
        region: "global",
      }}
      onDoc={onDoc}
    />,
  );
  fireEvent.click(screen.getByTestId("settings-master-item-0"));
  fireEvent.click(await screen.findByText("Sign in with Kimi"));
  fireEvent.click(screen.getByTestId("settings-detail-back"));
  fireEvent.click(screen.getByRole("button", { name: /remove kimi/i }));
  fireEvent.click(screen.getByTestId("settings-master-add"));
  fireEvent.change(screen.getByLabelText("Provider id"), {
    target: { value: "kimi" },
  });
  fireEvent.change(screen.getByLabelText("Provider type"), {
    target: { value: "kimi" },
  });
  await act(async () =>
    finish(
      new Response(
        JSON.stringify({
          login_id: "old",
          user_code: "1234",
          verification_url: "https://www.kimi.ai/code/authorize_device",
          status: "pending",
          mode: "subscription",
          region: "global",
          kimi_identity: "0123456789abcdef0123456789abcdef",
        }),
        { status: 200 },
      ),
    ),
  );
  await waitFor(() =>
    expect(
      fetcher.mock.calls.some(
        ([url, init]) =>
          String(url).includes("/device/old") && init?.method === "DELETE",
      ),
    ).toBe(true),
  );
  expect(onDoc.mock.calls.at(-1)?.[0].providers[0]).not.toHaveProperty(
    "kimi_identity",
  );
  expect(screen.queryByDisplayValue("1234")).toBeNull();
});

test.each(["api_key", "api_key_command"])(
  "Kimi settings blocks mode and region changes without removing a stored %s",
  async (field) => {
    const fetchMock = vi.fn(
      async (_input: RequestInfo | URL, _init?: RequestInit) =>
        Response.json({ ok: true, connected: false, models: [] }),
    );
    const catalogRequests = () =>
      fetchMock.mock.calls.flatMap(([url, init]) =>
        url === "/coddy/providers/models"
          ? [JSON.parse(String(init?.body))]
          : [],
      );
    const refresh = async () => {
      const button = screen.getByTestId("provider-models-refresh");
      await waitFor(() => expect(button).toBeEnabled());
      const count = catalogRequests().length;
      fireEvent.click(button);
      expect(catalogRequests()).toHaveLength(count + 1);
      return catalogRequests().at(-1);
    };
    vi.stubGlobal("fetch", fetchMock);
    const onDoc = vi.fn();
    render(
      <Harness
        provider={{
          name: "kimi",
          type: "kimi",
          mode: "platform",
          region: "global",
          [field]: "saved",
        }}
        onDoc={onDoc}
      />,
    );
    fireEvent.click(screen.getByTestId("settings-master-item-0"));
    for (const [label, option, current] of [
      ["Kimi mode", "Kimi Code", "Kimi Platform"],
      ["Kimi region", "kimi.com", "kimi.ai"],
    ] as const) {
      const select = screen.getByRole("combobox", { name: label });
      fireEvent.click(select);
      fireEvent.mouseDown(screen.getByRole("option", { name: option }));
      expect(select).toHaveValue(current);
    }
    expect(
      screen.getByText(/clear the API key and key command/i),
    ).toBeVisible();
    expect(onDoc).not.toHaveBeenCalled();
    expect(await refresh()).toMatchObject({
      mode: "platform",
      region: "global",
      [field]: "saved",
    });
    openAdvanced();
    const fieldLabel = field === "api_key" ? "API key" : "API key command";
    expect(screen.getByLabelText(fieldLabel)).toHaveValue("saved");
    fireEvent.change(screen.getByLabelText(fieldLabel), {
      target: { value: "" },
    });
    fireEvent.click(screen.getByRole("combobox", { name: "Kimi region" }));
    fireEvent.mouseDown(screen.getByRole("option", { name: "kimi.com" }));
    expect(screen.getByRole("combobox", { name: "Kimi region" })).toHaveValue(
      "kimi.com",
    );
    expect(onDoc.mock.lastCall?.[0].providers[0]?.[field] || "").toBe("");
    expect(await refresh()).toMatchObject({
      mode: "platform",
      region: "china",
      api_key: "",
      api_key_command: "",
    });
    expect(
      catalogRequests()
        .filter(({ region }) => region === "china")
        .every((request) => !request.api_key && !request.api_key_command),
    ).toBe(true);
  },
);

test("Kimi credential search targets stay stable when switching mode and clearing secrets", () => {
  const fields = (provider: Record<string, unknown>) =>
    buildSettingsSearchIndex({
      sections: [providersSection],
      schema: rootSchema,
      doc: { providers: [provider] },
    })
      .filter(
        (e) =>
          e.keyPath === "providers[].api_key" ||
          e.keyPath === "providers[].api_key_command",
      )
      .map((e) => e.keyPath)
      .sort();
  const platform = {
    name: "kimi",
    type: "kimi",
    mode: "platform",
    api_key: "secret",
    api_key_command: "helper",
  };
  expect(
    fields({
      ...platform,
      mode: "subscription",
      api_key: "",
      api_key_command: "",
    }),
  ).toEqual(fields(platform));
});

test("Kimi provider list seeds image and reasoning capabilities into new logical models", async () => {
  vi.stubGlobal(
    "fetch",
    vi.fn(async () => ({
      ok: true,
      json: async () => ({
        ok: true,
        models: [
          {
            id: "vision",
            kimi_protocol: "kimi",
            kimi_image_input: true,
            context_window: 100000,
            kimi_reasoning_levels: ["low", "high"],
            kimi_default_reasoning: "high",
          },
          { id: "text", kimi_protocol: "kimi", kimi_image_input: false },
        ],
      }),
    })),
  );
  let latest: Record<string, unknown> = {};
  function Seeded() {
    const [doc, setDoc] = React.useState<Record<string, unknown>>({
      providers: [
        { name: "kimi", type: "kimi", mode: "subscription", region: "global" },
      ],
      models: [{ model: "other/existing", multimodal: true }],
    });
    return (
      <SettingsSection
        section={providersSection}
        schema={AGENT_SCHEMA as JsonSchema}
        doc={doc}
        setDoc={(next) => {
          latest = next;
          setDoc(next);
        }}
      />
    );
  }
  render(<Seeded />);
  fireEvent.click(screen.getByTestId("settings-master-item-0"));
  fireEvent.click(await screen.findByTestId("provider-model-toggle-vision"));
  expect(latest.models).toContainEqual(
    expect.objectContaining({
      model: "kimi/vision",
      multimodal: true,
      max_context_tokens: 100000,
      reasoning_levels: ["low", "high"],
      reasoning_default: "high",
      kimi_metadata: {
        model: "kimi/vision",
        protocol: "kimi",
        mode: "subscription",
        region: "global",
      },
    }),
  );
  fireEvent.click(screen.getByTestId("provider-model-toggle-text"));
  expect(latest.models).toContainEqual(
    expect.objectContaining({ model: "kimi/text", multimodal: false }),
  );
  expect(latest.models).toContainEqual({
    model: "other/existing",
    multimodal: true,
  });
});

test("OpenCode uses live budgets and effort tiers ahead of the embedded catalog", async () => {
  vi.stubGlobal(
    "fetch",
    vi.fn(async () => ({
      ok: true,
      json: async () => ({
        ok: true,
        models: [
          {
            id: "vision",
            context_window: 1000000,
            max_output_tokens: 32000,
            max_tokens: 32000,
            reasoning_levels: ["low", "high", "max"],
            reasoning_default: "max",
            multimodal: true,
            catalog: {
              context_window: 1000000,
              max_tokens: 50000,
              multimodal: false,
            },
          },
        ],
      }),
    })),
  );
  const setDoc = vi.fn();
  render(
    <SettingsSection
      section={providersSection}
      schema={AGENT_SCHEMA as JsonSchema}
      doc={{ providers: [{ name: "oc", type: "opencode" }], models: [] }}
      setDoc={setDoc}
    />,
  );
  fireEvent.click(screen.getByTestId("settings-master-item-0"));
  fireEvent.click(await screen.findByTestId("provider-model-toggle-vision"));
  expect(setDoc).toHaveBeenCalledWith(
    expect.objectContaining({
      models: [
        expect.objectContaining({
          model: "oc/vision",
          max_context_tokens: 1000000,
          max_tokens: 32000,
          multimodal: true,
          reasoning_levels: ["low", "high", "max"],
          reasoning_default: "max",
        }),
      ],
    }),
  );
});
