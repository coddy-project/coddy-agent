import React from "react";
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, expect, test, vi } from "vitest";
import { initLocale } from "../i18n/i18n";
import { SettingsSection } from "./SettingsSection";
import type { JsonSchema } from "./SchemaForm";
import type { SectionDescriptor } from "./settingsSections";

const schema: JsonSchema = {
  type: "object",
  properties: {
    compaction: {
      type: "object",
      properties: {
        instructions: {
          type: "string",
          title: "Summary instructions",
          description: "Additional instructions for summaries.",
        },
      },
      "x-coddy-property-order": ["instructions"],
    },
  },
};
const section: SectionDescriptor = {
  id: "compaction",
  schemaKey: "compaction",
  label: "Context compaction",
  kind: "object",
};

afterEach(() => {
  cleanup();
  initLocale("en");
});

test.each([
  ["en", "Summary instructions"],
  ["ru", "Инструкции для сводки"],
] as const)(
  "%s compaction instructions preserve multiline edits",
  (locale, label) => {
    initLocale(locale);
    const onDoc = vi.fn();
    const initial = { compaction: { instructions: "First line\nSecond line" } };
    function Harness({ initialDoc }: { initialDoc: Record<string, unknown> }) {
      const [doc, setDoc] = React.useState(initialDoc);
      return (
        <SettingsSection
          section={section}
          schema={schema}
          doc={doc}
          setDoc={(next) => {
            onDoc(next);
            setDoc(next);
          }}
        />
      );
    }
    const view = render(<Harness initialDoc={initial} />);
    const field = screen.getByRole("textbox", { name: label });
    expect(field.tagName).toBe("TEXTAREA");
    expect(field).toHaveValue("First line\nSecond line");
    const edited = "Keep decisions\n\nKeep paths\nKeep dates\nKeep sources";
    fireEvent.change(field, { target: { value: edited } });
    expect(screen.getByText("5")).toBeVisible();
    const saved = onDoc.mock.lastCall?.[0];
    expect(saved).toEqual({ compaction: { instructions: edited } });
    view.unmount();
    render(<Harness initialDoc={saved} />);
    expect(screen.getByRole("textbox", { name: label })).toHaveValue(edited);
  },
);
