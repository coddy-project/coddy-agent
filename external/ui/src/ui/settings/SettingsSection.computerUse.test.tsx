import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import type { ReactNode } from "react";
import { afterEach, describe, expect, it } from "vitest";
import { I18nProvider } from "../i18n/I18nProvider";
import { setLocale } from "../i18n/i18n";
import type { UiLocale } from "../i18n/locales";
import { SettingsSection } from "./SettingsSection";
import {
  deriveSettingsSections,
  type SectionDescriptor,
} from "./settingsSections";
import type { JsonSchema } from "./SchemaForm";

const schema: JsonSchema = {
  type: "object",
  properties: {
    computer_use: {
      type: "object",
      properties: {
        enable: {
          type: "boolean",
          default: false,
        },
      },
    },
  },
};

function sectionOf(): SectionDescriptor {
  const section = deriveSettingsSections(schema, {}).find(
    (candidate) => candidate.id === "computer_use",
  );
  if (!section) throw new Error("computer_use section is missing");
  return section;
}

function localized(locale: UiLocale, node: ReactNode) {
  setLocale(locale);
  return render(<I18nProvider>{node}</I18nProvider>);
}

afterEach(() => {
  cleanup();
  setLocale("en");
});

describe("Computer use settings", () => {
  it("uses the standard fieldset and updates only computer_use.enable", () => {
    const section = sectionOf();
    let doc: Record<string, unknown> = { computer_use: { enable: false } };
    localized(
      "en",
      <SettingsSection
        section={section}
        schema={schema}
        doc={doc}
        setDoc={(next) => {
          doc = next;
        }}
      />,
    );

    const fieldset = document.querySelector("fieldset.settings-fieldset");
    expect(fieldset).not.toBeNull();
    expect(fieldset).toHaveAttribute(
      "data-testid",
      "settings-group-computer-use",
    );
    fireEvent.click(screen.getByTestId("field-hint"));
    expect(
      screen.getByText(
        "Send desktop screenshots to the model provider and let the model control keyboard and mouse input on this host. Enable only when you consent to both.",
      ),
    ).toBeInTheDocument();
    fireEvent.click(screen.getByTestId("field-hint"));

    const toggle = screen.getByRole("switch", {
      name: "Enable computer use",
    });
    expect(toggle).toHaveAttribute("aria-checked", "false");
    fireEvent.click(toggle);
    expect(doc).toEqual({ computer_use: { enable: true } });
  });

  it("shows the consent warning in Russian", () => {
    localized(
      "ru",
      <SettingsSection
        section={sectionOf()}
        schema={schema}
        doc={{ computer_use: { enable: false } }}
        setDoc={() => {}}
      />,
    );

    expect(
      screen.getByRole("group", { name: "Управление компьютером" }),
    ).toBeInTheDocument();
    fireEvent.click(screen.getByTestId("field-hint"));
    expect(
      screen.getByText(
        "Отправлять скриншоты рабочего стола провайдеру модели и разрешить модели управлять клавиатурой и мышью на этом хосте. Включайте, только если согласны на оба действия.",
      ),
    ).toBeInTheDocument();
  });
});
