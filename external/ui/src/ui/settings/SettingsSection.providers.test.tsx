import React from "react";
import { afterEach, expect, test, vi } from "vitest";
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { createModelCascadeState } from "./applyModelsChange";
import { SettingsSection } from "./SettingsSection";
import type { JsonSchema } from "./SchemaForm";
import type { SectionDescriptor } from "./settingsSections";

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

const providersSection: SectionDescriptor = {
  id: "providers",
  label: "LLM providers",
  kind: "array",
  schemaKey: "providers",
  labelField: "name",
};

const schema = {
  type: "object",
  properties: {
    providers: {
      type: "array",
      title: "LLM providers",
      items: {
        type: "object",
        properties: {
          name: { type: "string", title: "Provider name" },
          type: { type: "string", title: "Provider type" },
        },
        "x-coddy-property-order": ["name", "type"],
      },
    },
  },
} as unknown as JsonSchema;

const oldModel = "custom/deepseek/deepseek-v4.1-flash-1017";
const otherModel = "other/qwen3.8-27b";

function initialDocument(): Record<string, unknown> {
  return {
    providers: [
      { name: "custom", type: "openai" },
      { name: "other", type: "openai" },
    ],
    models: [{ model: oldModel }, { model: otherModel }],
    agent: { model: oldModel, max_turns: 20 },
    memory: { model: oldModel, fallback_models: [oldModel, otherModel] },
    compaction: {
      model: oldModel,
      fallback_models: [otherModel, oldModel],
    },
    supervisor: { model: oldModel },
    decisions: { model: "frida" },
  };
}

function ProvidersHarness() {
  const [doc, setDoc] =
    React.useState<Record<string, unknown>>(initialDocument());
  return (
    <>
      <pre data-testid="settings-document">{JSON.stringify(doc)}</pre>
      <SettingsSection
        section={providersSection}
        schema={schema}
        doc={doc}
        setDoc={setDoc}
      />
    </>
  );
}

function ProviderTabSwitchHarness() {
  const [doc, setDoc] =
    React.useState<Record<string, unknown>>(initialDocument());
  const [shown, setShown] = React.useState(true);
  const modelCascade = React.useRef(createModelCascadeState()).current;
  return (
    <>
      <pre data-testid="settings-document">{JSON.stringify(doc)}</pre>
      <button onClick={() => setShown((value) => !value)}>
        {shown ? "Other tab" : "Providers"}
      </button>
      {shown ? (
        <SettingsSection
          section={providersSection}
          schema={schema}
          doc={doc}
          setDoc={setDoc}
          modelCascade={modelCascade}
        />
      ) : (
        <div>Other settings</div>
      )}
    </>
  );
}

function documentOnScreen(): Record<string, unknown> {
  return JSON.parse(
    screen.getByTestId("settings-document").textContent ?? "{}",
  );
}

function stubProviderModels() {
  vi.stubGlobal(
    "fetch",
    vi.fn(async () => ({
      ok: true,
      json: async () => ({ ok: true, models: [] }),
    })),
  );
}

test("renaming a provider moves its models and every model reference", () => {
  stubProviderModels();
  render(<ProvidersHarness />);
  fireEvent.click(screen.getByTestId("settings-master-item-0"));
  fireEvent.change(screen.getByLabelText("Provider id"), {
    target: { value: "hub" },
  });

  const doc = documentOnScreen();
  expect(doc.providers).toEqual([
    { name: "hub", type: "openai" },
    { name: "other", type: "openai" },
  ]);
  expect(doc.models).toEqual([
    { model: "hub/deepseek/deepseek-v4.1-flash-1017" },
    { model: otherModel },
  ]);
  expect(doc.agent).toEqual({
    model: "hub/deepseek/deepseek-v4.1-flash-1017",
    max_turns: 20,
  });
  expect(doc.memory).toEqual({
    model: "hub/deepseek/deepseek-v4.1-flash-1017",
    fallback_models: ["hub/deepseek/deepseek-v4.1-flash-1017", otherModel],
  });
  expect(doc.compaction).toEqual({
    model: "hub/deepseek/deepseek-v4.1-flash-1017",
    fallback_models: [otherModel, "hub/deepseek/deepseek-v4.1-flash-1017"],
  });
  expect(doc.supervisor).toEqual({
    model: "hub/deepseek/deepseek-v4.1-flash-1017",
  });
  expect(doc.decisions).toEqual({ model: "frida" });
});

test("deleting a provider removes its models and clears their references", () => {
  render(<ProvidersHarness />);
  fireEvent.click(screen.getByLabelText(/Remove custom/));

  const doc = documentOnScreen();
  expect(doc.providers).toEqual([{ name: "other", type: "openai" }]);
  expect(doc.models).toEqual([{ model: otherModel }]);
  expect(doc.agent).toEqual({ model: "", max_turns: 20 });
  expect(doc.memory).toEqual({ model: "", fallback_models: [otherModel] });
  expect(doc.compaction).toEqual({
    model: "",
    fallback_models: [otherModel],
  });
  expect(doc.supervisor).toEqual({ model: "" });
  expect(doc.decisions).toEqual({ model: "frida" });
});

test("provider rename survives clearing and retyping the id", () => {
  stubProviderModels();
  render(<ProvidersHarness />);
  fireEvent.click(screen.getByTestId("settings-master-item-0"));
  for (const value of ["", "hub"]) {
    fireEvent.change(screen.getByLabelText("Provider id"), {
      target: { value },
    });
  }

  const doc = documentOnScreen();
  expect(doc.models).toEqual([
    { model: "hub/deepseek/deepseek-v4.1-flash-1017" },
    { model: otherModel },
  ]);
  expect(doc.agent).toEqual({
    model: "hub/deepseek/deepseek-v4.1-flash-1017",
    max_turns: 20,
  });
  expect(doc.memory).toEqual({
    model: "hub/deepseek/deepseek-v4.1-flash-1017",
    fallback_models: ["hub/deepseek/deepseek-v4.1-flash-1017", otherModel],
  });
  expect(doc.compaction).toEqual({
    model: "hub/deepseek/deepseek-v4.1-flash-1017",
    fallback_models: [otherModel, "hub/deepseek/deepseek-v4.1-flash-1017"],
  });
  expect(doc.supervisor).toEqual({
    model: "hub/deepseek/deepseek-v4.1-flash-1017",
  });
});

test("provider rename survives a transient duplicate id", () => {
  stubProviderModels();
  render(<ProvidersHarness />);
  fireEvent.click(screen.getByTestId("settings-master-item-0"));
  for (const value of ["oth", "other", "other2"]) {
    fireEvent.change(screen.getByLabelText("Provider id"), {
      target: { value },
    });
  }

  const doc = documentOnScreen();
  expect(doc.providers).toEqual([
    { name: "other2", type: "openai" },
    { name: "other", type: "openai" },
  ]);
  expect(doc.models).toEqual([
    { model: "other2/deepseek/deepseek-v4.1-flash-1017" },
    { model: otherModel },
  ]);
  expect(doc.agent).toEqual({
    model: "other2/deepseek/deepseek-v4.1-flash-1017",
    max_turns: 20,
  });
  expect(doc.memory).toEqual({
    model: "other2/deepseek/deepseek-v4.1-flash-1017",
    fallback_models: ["other2/deepseek/deepseek-v4.1-flash-1017", otherModel],
  });
});

test("provider rename survives a settings tab switch", () => {
  stubProviderModels();
  render(<ProviderTabSwitchHarness />);
  fireEvent.click(screen.getByTestId("settings-master-item-0"));
  fireEvent.change(screen.getByLabelText("Provider id"), {
    target: { value: "" },
  });
  fireEvent.click(screen.getByRole("button", { name: "Other tab" }));
  fireEvent.click(screen.getByRole("button", { name: "Providers" }));
  fireEvent.click(screen.getByTestId("settings-master-item-0"));
  fireEvent.change(screen.getByLabelText("Provider id"), {
    target: { value: "hub" },
  });

  const doc = documentOnScreen();
  expect(doc.models).toEqual([
    { model: "hub/deepseek/deepseek-v4.1-flash-1017" },
    { model: otherModel },
  ]);
  expect(doc.agent).toEqual({
    model: "hub/deepseek/deepseek-v4.1-flash-1017",
    max_turns: 20,
  });
});

test("provider key visibility survives remount and stays with its provider", () => {
  const keySchema = {
    ...schema,
    properties: {
      providers: {
        ...schema.properties!.providers!,
        items: {
          ...schema.properties!.providers!.items!,
          properties: {
            ...schema.properties!.providers!.items!.properties!,
            api_key: { type: "string", title: "API key" },
          },
        },
      },
    },
  } as JsonSchema;
  const doc = {
    providers: [
      { name: "visibility-first", type: "openai", api_key: "dummy-one" },
      { name: "visibility-second", type: "openai", api_key: "dummy-two" },
    ],
  };
  const view = () => (
    <SettingsSection
      section={providersSection}
      schema={keySchema}
      doc={doc}
      setDoc={vi.fn()}
    />
  );
  stubProviderModels();
  const first = render(view());
  fireEvent.click(screen.getByTestId("settings-master-item-0"));
  expect(screen.getByLabelText("API key")).toHaveAttribute("type", "password");
  fireEvent.click(screen.getByRole("button", { name: "Show API key" }));
  expect(screen.getByLabelText("API key")).toHaveAttribute("type", "text");
  first.unmount();
  render(view());
  fireEvent.click(screen.getByTestId("settings-master-item-1"));
  expect(screen.getByLabelText("API key")).toHaveAttribute("type", "password");
  fireEvent.click(screen.getByTestId("settings-detail-back"));
  fireEvent.click(screen.getByTestId("settings-master-item-0"));
  expect(screen.getByLabelText("API key")).toHaveAttribute("type", "text");
  fireEvent.click(screen.getByRole("button", { name: "Hide API key" }));
});

test("one inline icon clears a protected key and undoes the pending removal", () => {
  const keySchema = {
    ...schema,
    properties: {
      providers: {
        ...schema.properties!.providers!,
        items: {
          ...schema.properties!.providers!.items!,
          properties: {
            ...schema.properties!.providers!.items!.properties!,
            api_key: { type: "string", title: "API key" },
            api_key_command: { type: "string", title: "API key command" },
          },
        },
      },
    },
  } as JsonSchema;
  function HostSettings() {
    const [doc, setDoc] = React.useState<Record<string, unknown>>({
      host_credentials: true,
      providers: [{ name: "host", type: "openai", api_key_configured: true }],
    });
    return (
      <SettingsSection
        section={providersSection}
        schema={keySchema}
        doc={doc}
        setDoc={setDoc}
      />
    );
  }
  stubProviderModels();
  render(<HostSettings />);
  fireEvent.click(screen.getByTestId("settings-master-item-0"));
  const input = screen.getByLabelText("API key");
  expect(input).toHaveAttribute("placeholder", "Set. Leave empty to keep it");
  expect(screen.queryByLabelText("API key command")).toBeNull();
  const button = screen.getByRole("button", { name: "Clear" });
  expect(input.parentElement).toHaveClass("settings-secret-input");
  expect(input.parentElement?.querySelectorAll("button")).toHaveLength(1);
  expect(button.parentElement).toBe(input.parentElement);
  expect(button).toHaveClass("settings-btn-icon");
  expect(button.querySelector("svg")).not.toBeNull();
  expect(button.textContent).toBe("");
  fireEvent.click(button);
  expect(screen.getByRole("button", { name: "Undo" })).toBe(button);
  expect(input).toHaveAttribute("placeholder", "Will be removed on save");
  fireEvent.click(button);
  expect(screen.getByRole("button", { name: "Clear" })).toBe(button);
  expect(input).toHaveAttribute("placeholder", "Set. Leave empty to keep it");
  expect(input).toHaveValue("");
});

test.each(["codex", "acp", "cursor"])(
  "protected %s provider does not show a key",
  (type) => {
    const keySchema = structuredClone(schema);
    keySchema.properties!.providers!.items!.properties!.api_key = {
      type: "string",
      title: "API key",
      description: "Use an environment variable or command",
    };
    stubProviderModels();
    render(
      <SettingsSection
        section={providersSection}
        schema={keySchema}
        doc={{ host_credentials: true, providers: [{ name: "host", type }] }}
        setDoc={vi.fn()}
      />,
    );
    fireEvent.click(screen.getByTestId("settings-master-item-0"));
    expect(screen.queryByLabelText("API key")).toBeNull();
  },
);

test("protected key description does not suggest environment or command credentials", () => {
  const keySchema = structuredClone(schema);
  keySchema.properties!.providers!.items!.properties!.api_key = {
    type: "string",
    title: "API key",
    description: "Use an environment variable or command",
  };
  stubProviderModels();
  render(
    <SettingsSection
      section={providersSection}
      schema={keySchema}
      doc={{
        host_credentials: true,
        providers: [{ name: "host", type: "openai" }],
      }}
      setDoc={vi.fn()}
    />,
  );
  fireEvent.click(screen.getByTestId("settings-master-item-0"));
  expect(screen.queryByText(/environment variable or command/i)).toBeNull();
  expect(document.body.innerHTML).not.toContain(
    "Use an environment variable or command",
  );
});

function VisibilityLifecycleHarness({ name }: { name: string }) {
  const [doc, setDoc] = React.useState<Record<string, unknown>>({
    providers: [{ name, type: "openai", api_key: "dummy-old" }],
  });
  const keySchema = {
    ...schema,
    properties: {
      providers: {
        ...schema.properties!.providers!,
        items: {
          ...schema.properties!.providers!.items!,
          properties: {
            ...schema.properties!.providers!.items!.properties!,
            api_key: { type: "string", title: "API key" },
          },
        },
      },
    },
  } as JsonSchema;
  return (
    <SettingsSection
      section={providersSection}
      schema={keySchema}
      doc={doc}
      setDoc={setDoc}
    />
  );
}

test.each(["rename", "delete"])(
  "reusing a provider name after %s starts masked",
  (action) => {
    stubProviderModels();
    const oldName = `visibility-lifecycle-${action}`;
    render(<VisibilityLifecycleHarness name={oldName} />);
    fireEvent.click(screen.getByTestId("settings-master-item-0"));
    fireEvent.click(screen.getByRole("button", { name: "Show API key" }));
    expect(screen.getByLabelText("API key")).toHaveAttribute("type", "text");
    if (action === "rename") {
      fireEvent.change(screen.getByLabelText("Provider id"), {
        target: { value: `${oldName}-renamed` },
      });
    }
    fireEvent.click(screen.getByTestId("settings-detail-back"));
    if (action === "delete")
      fireEvent.click(screen.getByLabelText(`Remove ${oldName}`));
    fireEvent.click(screen.getByTestId("settings-master-add"));
    fireEvent.change(screen.getByLabelText("Provider id"), {
      target: { value: oldName },
    });
    expect(screen.getByLabelText("API key")).toHaveAttribute(
      "type",
      "password",
    );
  },
);
