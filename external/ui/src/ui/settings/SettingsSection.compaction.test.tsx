import React from "react";
import { afterEach, expect, test } from "vitest";
import {
  cleanup,
  fireEvent,
  render,
  screen,
  within,
} from "@testing-library/react";
import { SettingsSection } from "./SettingsSection";
import { AGENT_SCHEMA } from "./settingsServer.fakes";

afterEach(cleanup);

function renderCompaction(compaction: Record<string, unknown>) {
  function CompactionForm() {
    const [doc, setDoc] = React.useState<Record<string, unknown>>({
      compaction,
    });
    return (
      <>
        <SettingsSection
          section={{
            id: "compaction",
            label: "Context compaction",
            kind: "object",
            schemaKey: "compaction",
          }}
          schema={AGENT_SCHEMA}
          doc={doc}
          setDoc={setDoc}
        />
        <output data-testid="doc">{JSON.stringify(doc)}</output>
      </>
    );
  }
  render(<CompactionForm />);
  return {
    auto: within(screen.getByRole("group", { name: "Automatic compaction" })),
    eviction: within(
      screen.getByRole("group", { name: "Tool result eviction" }),
    ),
  };
}

test("compaction shows the runtime defaults for omitted settings", () => {
  const { auto, eviction } = renderCompaction({ result_eviction: {} });
  expect(auto.getByRole("switch").getAttribute("aria-checked")).toBe("true");
  expect(auto.getByRole<HTMLInputElement>("spinbutton").value).toBe("95");
  expect(
    eviction
      .getByRole("switch", { name: "Enabled" })
      .getAttribute("aria-checked"),
  ).toBe("true");
  for (const [name, value] of Object.entries({
    "Keep recent results": "2",
    "Min result bytes": "2000",
    "Start at (%)": "50",
  })) {
    expect(
      eviction.getByRole<HTMLInputElement>("spinbutton", { name }).value,
    ).toBe(value);
  }
});

test("compaction respects explicit false and zero settings", () => {
  const { auto, eviction } = renderCompaction({
    auto_enable: false,
    threshold_percent: 80,
    result_eviction: { enable: false, start_percent: 0 },
  });
  expect(auto.getByRole("switch").getAttribute("aria-checked")).toBe("false");
  expect(auto.getByRole<HTMLInputElement>("spinbutton").value).toBe("80");
  expect(
    eviction
      .getByRole("switch", { name: "Enabled" })
      .getAttribute("aria-checked"),
  ).toBe("false");
  expect(
    eviction.getByRole<HTMLInputElement>("spinbutton", { name: "Start at (%)" })
      .value,
  ).toBe("0");
});

test("command output preview and restoration are off by default", () => {
  const { eviction } = renderCompaction({ result_eviction: {} });
  for (const name of [
    "Preview command output",
    "Restore command output during compaction",
  ]) {
    expect(
      eviction.getByRole("switch", { name }).getAttribute("aria-checked"),
    ).toBe("false");
  }
});

test("command output preview and restoration can be edited independently", () => {
  const { eviction } = renderCompaction({ result_eviction: { enable: false } });
  const preview = eviction.getByRole("switch", {
    name: "Preview command output",
  });
  const restore = eviction.getByRole("switch", {
    name: "Restore command output during compaction",
  });
  fireEvent.click(restore);
  expect(preview.getAttribute("aria-checked")).toBe("false");
  expect(restore.getAttribute("aria-checked")).toBe("true");

  fireEvent.click(preview);
  fireEvent.click(restore);
  expect(preview.getAttribute("aria-checked")).toBe("true");
  expect(restore.getAttribute("aria-checked")).toBe("false");
  expect(
    JSON.parse(screen.getByTestId("doc").textContent!).compaction
      .result_eviction,
  ).toEqual({
    enable: false,
    command_preview: true,
    restore_on_compaction: false,
  });
});

function Harness() {
  const [doc, setDoc] = React.useState<Record<string, unknown>>({
    models: [{ model: "openai/gpt-4o" }, { model: "anthropic/claude" }],
    compaction: { model: "", threshold: 0.8 },
  });
  return (
    <>
      <SettingsSection
        section={{
          id: "compaction",
          label: "Context compaction",
          kind: "object",
          schemaKey: "compaction",
        }}
        schema={{
          type: "object",
          properties: {
            compaction: {
              type: "object",
              properties: {
                model: { type: "string" },
                threshold: { type: "number" },
              },
            },
          },
        }}
        doc={doc}
        setDoc={setDoc}
      />
      <output data-testid="doc">{JSON.stringify(doc)}</output>
      {/* An edit of the Logical Models tab that is not saved yet. */}
      <button
        type="button"
        onClick={() =>
          setDoc((d) => ({
            ...d,
            models: [...(d.models as unknown[]), { model: "hub/qwen3-coder" }],
          }))
        }
      >
        add unsaved model
      </button>
    </>
  );
}

test("compaction offers configured models and preserves other settings when selecting", () => {
  render(<Harness />);
  fireEvent.focus(screen.getByRole("combobox"));
  fireEvent.mouseDown(screen.getByText("anthropic/claude"));
  expect(JSON.parse(screen.getByTestId("doc").textContent!).compaction).toEqual(
    { model: "anthropic/claude", threshold: 0.8 },
  );
});

test("compaction allows a custom model and clearing the override", () => {
  render(<Harness />);
  const input = screen.getByRole("combobox");
  for (const model of ["custom/model", ""]) {
    fireEvent.change(input, { target: { value: model } });
    expect(
      JSON.parse(screen.getByTestId("doc").textContent!).compaction.model,
    ).toBe(model);
  }
});

test("compaction offers a model added to the settings document before it is saved", () => {
  render(<Harness />);
  fireEvent.click(screen.getByText("add unsaved model"));
  fireEvent.focus(screen.getByRole("combobox"));
  fireEvent.mouseDown(screen.getByText("hub/qwen3-coder"));
  expect(
    JSON.parse(screen.getByTestId("doc").textContent!).compaction.model,
  ).toBe("hub/qwen3-coder");
});

// The section's own switch turns compaction off altogether, the automatic one
// only the trigger: it stands with its threshold in a group of its own, never
// beside the master switch, so the form shows which one depends on which.
test("compaction groups the automatic switch with its threshold under the master switch", () => {
  const { container } = render(
    <SettingsSection
      section={{
        id: "compaction",
        label: "Context compaction",
        kind: "object",
        schemaKey: "compaction",
      }}
      schema={{
        type: "object",
        properties: {
          compaction: {
            type: "object",
            properties: {
              enable: { type: "boolean" },
              auto_enable: { type: "boolean" },
              threshold_percent: { type: "integer" },
              keep_recent_turns: { type: "integer" },
              model: { type: "string" },
            },
          },
        },
      }}
      doc={{ compaction: { enable: true, auto_enable: true } }}
      setDoc={() => {}}
    />,
  );
  const fieldsets = Array.from(container.querySelectorAll("fieldset"));
  const byLegend = (name: string) =>
    fieldsets.find((f) =>
      f.querySelector("legend")?.textContent?.includes(name),
    );
  const auto = byLegend("Automatic compaction");
  expect(auto).toBeDefined();
  expect(auto!.textContent).toContain("Enabled");
  expect(auto!.textContent).toContain("Threshold (%)");
  expect(auto!.textContent).not.toContain("Keep recent turns");
  const summary = byLegend("Summarization");
  expect(summary!.textContent).toContain("Keep recent turns");
  expect(summary!.textContent).not.toContain("Threshold (%)");
  // The master switch opens the form outside every fieldset.
  const switches = Array.from(
    container.querySelectorAll('input[type="checkbox"], [role="switch"]'),
  );
  expect(switches.filter((s) => !s.closest("fieldset"))).toHaveLength(1);
  expect(switches.filter((s) => auto!.contains(s))).toHaveLength(1);
});
