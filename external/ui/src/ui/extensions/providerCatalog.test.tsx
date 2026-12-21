import { afterEach, expect, test, vi } from "vitest";
import {
  act,
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
} from "@testing-library/react";
import { ProviderCatalog, type CustomProvider } from "./providerCatalog";
import { PROVIDER_PRESETS } from "../onboarding/providerConfig";
import { ProviderPickerDialog } from "../onboarding/ProviderPickerDialog";
import { SettingsArraySection } from "../settings/SettingsArraySection";
import { I18nProvider } from "../i18n/I18nProvider";
import { initLocale } from "../i18n/i18n";

const state = vi.hoisted(() => ({
  runtime: {} as {
    providerCatalog?: ProviderCatalog;
    subscribe?: (fn: () => void) => () => void;
  },
}));
vi.mock("./ExtensionsProvider", () => ({ useExtensions: () => state }));
afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
  state.runtime = {};
});
const entry = { id: "lab", api: 4, permissions: ["ui.alter", "config.write"] };
const spec: CustomProvider = {
  id: "gateway",
  type: "openai",
  apiBase: "https://studio.example/v1",
  model: "first",
  label: "Studio",
  description: "My gateway",
};
function setup() {
  initLocale("en");
  const listeners = new Set<() => void>();
  const registry = new ProviderCatalog(() =>
    listeners.forEach((notify) => notify()),
  );
  state.runtime.providerCatalog = registry;
  state.runtime.subscribe = (fn) => {
    listeners.add(fn);
    return () => {
      listeners.delete(fn);
    };
  };
  const controller = new AbortController();
  const api = registry.bind(entry, controller.signal);
  return { registry, controller, ...api };
}

test("registrations are isolated by lifetime, scopes and provider name", () => {
  const { registry, providers, onboarding, controller } = setup();
  for (const preset of PROVIDER_PRESETS)
    expect(() => providers.register({ ...spec, id: preset.id })).toThrow();
  for (const apiBase of [
    "file:///tmp/foo",
    "https://key@studio.example",
    "https://studio.example?key=secret",
  ])
    expect(() => providers.register({ ...spec, apiBase })).toThrow();
  for (const opts of [
    { ...entry, api: 3 },
    { ...entry, permissions: ["ui.alter"] },
    { ...entry, permissions: ["config.write"] },
  ])
    expect(() =>
      registry.bind(opts, controller.signal).providers.register(spec),
    ).toThrow();
  const copy = { ...spec };
  const handle = providers.register(copy);
  copy.apiBase = "https://other.invalid";
  expect(registry.snapshot().preset[0]?.value.apiBase).toBe(spec.apiBase);
  expect(() =>
    registry
      .bind({ ...entry, id: "another" }, controller.signal)
      .providers.register(spec),
  ).toThrow();
  expect(() =>
    onboarding.configure({
      id: "bad",
      fields: { gateway: { apiKey: { hidden: true, required: true } } },
    }),
  ).toThrow();
  expect(() =>
    onboarding.registerField({
      id: "x",
      type: "select",
      label: "X",
      options: [],
    }),
  ).toThrow();
  handle.remove();
  providers.register({ ...spec, type: "anthropic" });
  controller.abort();
  expect(registry.snapshot().preset).toHaveLength(0);
  expect(() => providers.configureList({ id: "x" })).toThrow();
});

test("Settings edits the original row index and adds an unsaved preset without deleting hidden rows", () => {
  const { providers } = setup();
  providers.register(spec);
  providers.configureList({ id: "list", order: ["third"], hide: ["second"] });
  const onChange = vi.fn();
  const rows = ["first", "second", "third"].map((name) => ({
    name,
    type: "openai",
  }));
  render(
    <I18nProvider>
      <SettingsArraySection
        i18nDomain="providers"
        schema={{
          type: "array",
          items: { type: "object", properties: { name: { type: "string" } } },
        }}
        value={rows}
        onChange={onChange}
        labelField="name"
      />
    </I18nProvider>,
  );
  expect(
    screen.getAllByTestId(/^settings-master-item-/).map((el) => el.textContent),
  ).toEqual(["third", "first"]);
  fireEvent.click(
    screen.getByTestId("settings-master-item-2").nextElementSibling!,
  );
  expect(onChange).toHaveBeenLastCalledWith(rows.slice(0, 2));
  fireEvent.click(screen.getByTestId("provider-template-gateway"));
  expect(onChange).toHaveBeenLastCalledWith([
    ...rows,
    { name: "gateway", type: "openai", api_base: spec.apiBase },
  ]);
});

function picker(providers: unknown[]) {
  const saved = vi.fn();
  const request = vi.fn(async (url: string, init?: RequestInit) => {
    if (url === "/coddy/config" && !init?.method)
      return Response.json({
        providers,
        models: [{ model: "existing/main" }],
        extension_values: { other: { keep: true }, lab: { kept: "yes" } },
      });
    if (url === "/coddy/providers/models")
      return Response.json({ ok: true, models: [{ id: "listed" }] });
    return Response.json({ ok: true });
  });
  vi.stubGlobal("fetch", request);
  vi.stubGlobal(
    "ResizeObserver",
    class {
      observe() {}
      disconnect() {}
    },
  );
  render(
    <I18nProvider>
      <ProviderPickerDialog open onSaved={saved} onSkip={() => {}} />
    </I18nProvider>,
  );
  return { request, saved };
}

test("onboarding saves one provider and its active fields in the validated document", async () => {
  const { providers, onboarding } = setup();
  providers.register(spec);
  onboarding.configure({
    id: "setup",
    only: ["gateway", "openai"],
    order: ["gateway"],
    fields: {
      gateway: {
        apiKey: { hidden: true },
        proxy: { hidden: true },
        model: { label: "Deployment", required: true },
      },
    },
  });
  onboarding.registerField({
    id: "team",
    provider: "gateway",
    type: "text",
    label: "Team",
    required: true,
  });
  onboarding.registerField({
    id: "style",
    type: "select",
    label: "Style",
    options: ["One", "Two"],
  });
  onboarding.registerField({
    id: "feedback",
    type: "boolean",
    label: "Feedback",
  });
  onboarding.registerField({
    id: "inactive",
    provider: "openai",
    type: "text",
    label: "Inactive",
  });
  const original = {
    name: "gateway",
    type: "openai",
    api_base: spec.apiBase,
    proxy: "http://proxy.test",
  };
  const { request, saved } = picker([{ name: "existing" }, original]);
  expect(
    screen.getAllByTestId(/^provider-card-/).map((el) => el.dataset.testid),
  ).toEqual(["provider-card-gateway", "provider-card-openai"]);
  expect(screen.queryByTestId("provider-api-key")).toBeNull();
  const save = screen.getByTestId("provider-save") as HTMLButtonElement;
  expect(save.disabled).toBe(true);
  fireEvent.change(screen.getByLabelText(/Team/), {
    target: { value: "Core" },
  });
  fireEvent.change(screen.getByLabelText(/Style/), {
    target: { value: "Two" },
  });
  fireEvent.click(screen.getByLabelText(/Feedback/));
  fireEvent.change(screen.getByLabelText("Deployment"), {
    target: { value: "org/second" },
  });
  await waitFor(() => expect(save.disabled).toBe(false));
  fireEvent.click(save);
  await waitFor(() => expect(saved).toHaveBeenCalledOnce());
  const body = (path: string, method: string) =>
    JSON.parse(
      String(
        request.mock.calls.find(
          ([url, init]) => url === path && init?.method === method,
        )?.[1]?.body,
      ),
    );
  const doc = body("/coddy/config", "PUT");
  expect(body("/coddy/config/validate", "POST")).toEqual(doc);
  expect(body("/coddy/providers/models", "POST").proxy).toBe(original.proxy);
  expect(doc.providers).toEqual([{ name: "existing" }, original]);
  expect(doc.agent.model).toBe("gateway/org/second");
  expect(doc.extension_values).toEqual({
    other: { keep: true },
    lab: { kept: "yes", team: "Core", style: "Two", feedback: true },
  });
});

test("a conflicting preset cannot probe or replace the endpoint of a saved credential", async () => {
  const { providers, onboarding } = setup();
  providers.register(spec);
  onboarding.configure({ id: "custom", only: ["gateway"] });
  const { request } = picker([
    {
      name: "gateway",
      type: "openai",
      api_base: "https://original.test/v1",
      api_key: "saved",
    },
  ]);
  await screen.findByRole("alert");
  fireEvent.click(screen.getByTestId("provider-save"));
  expect(request.mock.calls.map(([url]) => url)).toEqual(["/coddy/config"]);
});

test("keeps the form being typed while the catalog changes around it", async () => {
  const { providers, onboarding } = setup();
  providers.register(spec);
  const { request } = picker([]);
  fireEvent.click(screen.getByTestId("provider-card-gateway"));
  fireEvent.change(await screen.findByTestId("provider-api-key"), {
    target: { value: "sk-typed" },
  });
  fireEvent.change(screen.getByTestId("provider-model"), {
    target: { value: "org/second" },
  });
  act(() => {
    // A provider nobody picked, a field owned by another card and a new
    // order all revise the catalog without touching the open form.
    providers.register({ ...spec, id: "other-gw", label: "Other" });
    onboarding.registerField({
      id: "mood",
      provider: "openai",
      type: "text",
      label: "Mood",
    });
    onboarding.configure({ id: "list", order: ["openai", "gateway"] });
  });
  expect(screen.getByTestId("provider-api-key")).toHaveValue("sk-typed");
  expect(screen.getByTestId("provider-model")).toHaveValue("org/second");
  expect(screen.getByTestId("provider-card-gateway").className).toContain(
    "provider-picker-card--active",
  );
  // No remount and no second configuration read: the form never reloaded.
  expect(
    request.mock.calls.filter(
      ([url, init]) => url === "/coddy/config" && !init?.method,
    ),
  ).toHaveLength(1);
});

test("clears the key when the selected provider's endpoint is replaced", async () => {
  const { providers } = setup();
  const handle = providers.register(spec);
  picker([]);
  fireEvent.click(screen.getByTestId("provider-card-gateway"));
  fireEvent.change(await screen.findByTestId("provider-api-key"), {
    target: { value: "sk-typed" },
  });
  act(() => {
    // The same id re-registered behind another endpoint is a new destination
    // for the key: the form starts over instead of carrying it across.
    handle.remove();
    providers.register({ ...spec, apiBase: "https://other.example/v1" });
  });
  expect(screen.getByTestId("provider-api-key")).toHaveValue("");
});

test("drops the form of a provider that left the catalog", async () => {
  const { providers } = setup();
  const handle = providers.register(spec);
  picker([]);
  fireEvent.click(screen.getByTestId("provider-card-gateway"));
  fireEvent.change(await screen.findByTestId("provider-api-key"), {
    target: { value: "sk-typed" },
  });
  act(() => handle.remove());
  expect(screen.queryByTestId("provider-card-gateway")).toBeNull();
  expect(screen.queryByDisplayValue("sk-typed")).toBeNull();
  expect(screen.getByTestId("provider-card-neuraldeep").className).toContain(
    "provider-picker-card--active",
  );
});
