import React from "react";
import { afterEach, expect, test } from "vitest";
import {
  cleanup,
  fireEvent,
  render,
  screen,
  within,
} from "@testing-library/react";
import {
  bindDecisionsMetadata,
  modelDecisions,
  observeDecisionsListing,
} from "./decisionsModels";
import { SettingsSection } from "./SettingsSection";

afterEach(cleanup);

function Harness(props: { initial?: Record<string, unknown> }) {
  const [doc, setDoc] = React.useState<Record<string, unknown>>(
    props.initial ?? {
      providers: [{ name: "hub", type: "neuraldeep" }],
      models: ["hub/frida-decisions", "hub/clef-flash"].map((model) => ({
        model,
        decisions: {
          enable: true,
          detected: true,
          api: "systemone",
          only: true,
        },
      })),
      decisions: {
        enable: false,
        model: "hub/frida-decisions",
        threshold: 0.5,
      },
    },
  );
  return (
    <>
      <SettingsSection
        section={{
          id: "decisions",
          label: "Command safety (decisions)",
          kind: "object",
          schemaKey: "decisions",
        }}
        schema={{
          type: "object",
          properties: {
            decisions: {
              type: "object",
              properties: {
                enable: { type: "boolean", default: false },
                model: {
                  type: "string",
                  default: "",
                },
                threshold: {
                  type: "number",
                  minimum: 0,
                  maximum: 1,
                  default: 0.5,
                },
              },
            },
          },
        }}
        doc={doc}
        setDoc={setDoc}
      />
      <output data-testid="doc">{JSON.stringify(doc)}</output>
    </>
  );
}

test("NeuralDeep lists only the configured provider-qualified IDs after import", () => {
  render(<Harness />);
  expect(screen.getByRole("switch", { name: /enabled/i })).toHaveAttribute(
    "aria-checked",
    "false",
  );
  fireEvent.focus(screen.getByRole("combobox"));
  expect(screen.getAllByRole("option").map((row) => row.textContent)).toEqual([
    "hub/frida-decisions",
    "hub/clef-flash",
  ]);
});

test("toggling the switch flips decisions.enable and keeps the model", () => {
  render(<Harness />);
  fireEvent.click(screen.getByRole("switch", { name: /enabled/i }));
  const doc = JSON.parse(screen.getByTestId("doc").textContent!);
  expect(doc.decisions).toEqual({
    enable: true,
    model: "hub/frida-decisions",
    threshold: 0.5,
  });
});

test("picking another decisions model writes it to the document", () => {
  render(<Harness />);
  fireEvent.focus(screen.getByRole("combobox"));
  fireEvent.mouseDown(screen.getByText("hub/clef-flash"));
  const doc = JSON.parse(screen.getByTestId("doc").textContent!);
  expect(doc.decisions).toEqual({
    enable: false,
    model: "hub/clef-flash",
    threshold: 0.5,
  });
});

test("raising the unsafe threshold writes it to the document", () => {
  render(<Harness />);
  const input = screen.getByRole("spinbutton", { name: /unsafe threshold/i });
  expect(input).toHaveAttribute("min", "0");
  expect(input).toHaveAttribute("max", "1");
  fireEvent.change(input, { target: { value: "0.9", valueAsNumber: 0.9 } });
  const doc = JSON.parse(screen.getByTestId("doc").textContent!);
  expect(doc.decisions.threshold).toBe(0.9);
});

// DESIGN.md "Section form layout": the section's switch opens the tab on its
// own, the fields sit in a fieldset by meaning, its description behind the
// (i) beside the legend.
test("the switch stands alone above one fieldset of the model and the threshold", () => {
  const { container } = render(<Harness />);
  const root = container.querySelector(".settings-schema-root")!;
  const [first, second] = [...root.children] as HTMLElement[];
  if (!first || !second) throw new Error("the form has fewer than two blocks");
  expect(first.tagName).not.toBe("FIELDSET");
  expect(first.querySelector("[role='switch']")).not.toBeNull();
  expect(second.tagName).toBe("FIELDSET");
  const legend = second.querySelector(":scope > legend")!;
  expect(legend.textContent).toContain("Model and threshold");
  expect(legend.querySelector("button")).not.toBeNull();
  expect(within(second).getByRole("combobox")).toBeTruthy();
  expect(
    within(second).getByRole("spinbutton", { name: /unsafe threshold/i }),
  ).toBeTruthy();
  expect(within(second).queryByRole("switch")).toBeNull();
});

test("a configuration without the section shows the check switched off", () => {
  render(<Harness initial={{}} />);
  expect(screen.getByRole("combobox")).toHaveValue("");
  fireEvent.focus(screen.getByRole("combobox"));
  expect(screen.queryAllByRole("option")).toHaveLength(0);
  expect(screen.getByRole("combobox")).not.toHaveAttribute(
    "aria-invalid",
    "true",
  );
  expect(screen.getByRole("switch", { name: /enabled/i })).toHaveAttribute(
    "aria-checked",
    "false",
  );
});

test("offers only configured decisions models and retains the threshold", () => {
  render(
    <Harness
      initial={{
        providers: [
          { name: "hub", type: "openai", api_base: "http://localhost:8000/v1" },
        ],
        models: [
          { model: "hub/chat" },
          {
            model: "hub/judge",
            decisions: { enable: true, api: "decisions", only: true },
          },
          { model: "hub/hybrid", decisions: { enable: true } },
        ],
        decisions: { model: "", threshold: 0.8 },
      }}
    />,
  );
  fireEvent.focus(screen.getByRole("combobox"));
  expect(screen.queryByText("hub/chat")).toBeNull();
  expect(screen.queryByText("frida-decisions")).toBeNull();
  expect(screen.queryByText("clef-flash")).toBeNull();
  expect(screen.getByText("hub/hybrid")).toBeTruthy();
  fireEvent.mouseDown(screen.getByText("hub/judge"));
  expect(JSON.parse(screen.getByTestId("doc").textContent!).decisions).toEqual({
    model: "hub/judge",
    threshold: 0.8,
  });
});

test("a missing qualified reference is visibly invalid, not the default", () => {
  render(<Harness initial={{ decisions: { model: "gone/judge" } }} />);
  const picker = screen.getByRole("combobox");
  expect(picker).toHaveValue("gone/judge");
  expect(picker).toHaveAttribute("aria-invalid", "true");
});

test("live metadata wins over catalog, while explicit false opts out", () => {
  const provider = { name: "alias", type: "neuraldeep" };
  observeDecisionsListing(provider, [
    { id: "catalog-only", decisions: { enable: false } },
    { id: "detected", decisions: { enable: true, api: "decisions" } },
    { id: "disabled", decisions: { enable: true, api: "decisions" } },
  ]);
  const initial = {
    providers: [provider],
    decisions_model_capabilities: {
      "alias/catalog-only": { enable: true, api: "systemone" },
      "alias/offline": { enable: true, api: "systemone" },
    },
    models: [
      { model: "alias/catalog-only" },
      { model: "alias/offline" },
      { model: "alias/detected" },
      { model: "alias/disabled", decisions: { enable: false } },
    ],
  };
  bindDecisionsMetadata(initial);
  render(<Harness initial={initial} />);
  fireEvent.focus(screen.getByRole("combobox"));
  expect(
    screen.queryByRole("option", { name: "alias/catalog-only" }),
  ).toBeNull();
  expect(screen.queryByRole("option", { name: "alias/disabled" })).toBeNull();
  expect(screen.getByRole("option", { name: "alias/detected" })).toBeTruthy();
  expect(screen.getByRole("option", { name: "alias/offline" })).toBeTruthy();
});

test("ordinary model pickers exclude decisions-only and unresolved selected models but retain hybrids", () => {
  const doc = {
    decisions: { model: "hub/selected" },
    providers: [
      { name: "hub", type: "openai", api_base: "http://localhost:8000/v1" },
    ],
    models: [
      { model: "hub/selected" },
      { model: "hub/only", decisions: { enable: false, only: true } },
      { model: "hub/hybrid", decisions: { enable: true } },
      { model: "hub/chat" },
    ],
  };
  const renderAgent = (input: Record<string, unknown>) => (
    <SettingsSection
      section={{ id: "agent", label: "ReAct loop", kind: "object" }}
      schema={{
        type: "object",
        properties: {
          agent: { type: "object", properties: { model: { type: "string" } } },
        },
      }}
      doc={input}
      setDoc={() => {}}
    />
  );
  const { rerender } = render(renderAgent(doc));
  fireEvent.focus(screen.getByRole("combobox"));
  expect(screen.queryByRole("option", { name: "hub/selected" })).toBeNull();
  expect(screen.queryByRole("option", { name: "hub/only" })).toBeNull();
  expect(screen.getByRole("option", { name: "hub/hybrid" })).toBeTruthy();
  expect(screen.getByRole("option", { name: "hub/chat" })).toBeTruthy();
  rerender(
    renderAgent({
      ...doc,
      models: [
        { model: "hub/selected", decisions: { enable: true, only: false } },
        ...doc.models.slice(1),
      ],
    }),
  );
  expect(screen.getByRole("option", { name: "hub/selected" })).toBeTruthy();
});

test("metadata is ignored if the provider name, type, or endpoint differs from the saved copy", () => {
  const saved = {
    name: "hub",
    type: "openai",
    api_base: "https://example.test/v1",
  };
  const inferred = { enable: true, api: "decisions" };
  const doc = {
    providers: [saved],
    decisions_model_capabilities: {
      "hub/judge": inferred,
      "other/judge": inferred,
    },
  };
  const model = { model: "hub/judge" };
  bindDecisionsMetadata(doc);
  expect(modelDecisions(doc, model)).toEqual(inferred);
  expect(
    modelDecisions(
      {
        ...doc,
        providers: [{ ...saved, api_base: "https://different.test/v1" }],
      },
      model,
    ),
  ).toBeUndefined();
  expect(
    modelDecisions(
      { ...doc, providers: [{ ...saved, type: "opencode" }] },
      model,
    ),
  ).toBeUndefined();
  expect(
    modelDecisions(
      { ...doc, providers: [{ ...saved, name: "other" }] },
      { model: "other/judge" },
    ),
  ).toBeUndefined();
});

test("a non-default OpenAI row needs a base and fresh capabilities replace detected imports only", () => {
  const provider = {
    name: "alias",
    type: "openai",
    api_base: "http://localhost:1234/v1",
  };
  const row = {
    model: "alias/judge",
    decisions: { enable: false, only: true, detected: true },
  };
  const live = { enable: true, api: "systemone", only: false } as const;
  observeDecisionsListing(provider, [{ id: "judge", decisions: live }]);
  expect(modelDecisions({ providers: [provider] }, row)).toEqual(live);
  expect(
    modelDecisions(
      { providers: [provider] },
      { ...row, decisions: { enable: false } },
    )?.enable,
  ).toBe(false);
  expect(
    modelDecisions(
      { providers: [{ ...provider, api_base: "" }] },
      { ...row, decisions: live },
    )?.enable,
  ).not.toBe(true);
});
