import { useState } from "react";
import { translate } from "../i18n/i18n";
import { useT } from "../i18n/I18nProvider";
import { Combobox } from "./Combobox";
import { FieldLabel } from "./FieldHint";
import type { FieldOverride } from "./SchemaForm";
import { schemaFieldDesc, schemaFieldLabel } from "./schemaI18n";

type Field = Parameters<FieldOverride>[0];

const resolutions = [
  "640×480",
  "800×600",
  "1024×768",
  "1280×720",
  "1280×800",
  "1366×768",
  "1600×900",
  "1920×1080",
  "1920×1200",
  "2560×1440",
  "3840×2160",
].map((value) => ({ value }));

function parseResolution(text: string): string | null {
  const trimmed = text.trim();
  if (!trimmed || trimmed === "source") return "source";
  const match = /^([1-9]\d{2,3})\s*[x×х]\s*([1-9]\d{2,3})$/i.exec(trimmed);
  if (!match) return null;
  const w = Number(match[1]);
  const h = Number(match[2]);
  return w >= 240 && w <= 4096 && h >= 240 && h <= 4096 && w * h <= 4096 * 2160
    ? `${w}x${h}`
    : null;
}

// Keep the exact edit in the drawer (including a half-entered dimension).
// Only the snapshot for validation and PUT needs the canonical ASCII form.
export function withSavedResolution(doc: Record<string, unknown>) {
  const computer = doc.computer_use as
    | { screenshot?: { resolution?: string } }
    | undefined;
  const screenshot = computer?.screenshot;
  if (typeof screenshot?.resolution !== "string") return doc;
  const resolution = parseResolution(screenshot.resolution);
  if (!resolution) return null;
  if (resolution === screenshot.resolution) return doc;
  return {
    ...doc,
    computer_use: { ...computer, screenshot: { ...screenshot, resolution } },
  };
}

function ResolutionField({
  value,
  onChange,
  label,
}: Field & { label: string }) {
  const { t } = useT();
  const nativeSize = t("settings.computerUse.nativeSize");
  const text = value === "source" ? "" : String(value ?? "");
  return (
    <Combobox
      ariaLabel={label}
      placeholder={nativeSize}
      value={text}
      options={[{ value: "", label: nativeSize }, ...resolutions]}
      invalid={parseResolution(text) === null}
      onChange={(next) => onChange(next === "" ? "source" : next)}
    />
  );
}

// The server returns effective defaults. Show them as placeholders, but keep
// a typed default visible while editing: 1 can be the first digit of 10.
function DefaultNumber({
  schema,
  value,
  onChange,
  parentObj,
  path,
  label,
}: Field & { label: string }) {
  const [typing, setTyping] = useState(false);
  const limit =
    path === "scripts.default_actions" ? parentObj?.max_actions : undefined;
  return (
    <input
      className="settings-input"
      type="number"
      aria-label={label}
      min={schema.minimum}
      max={typeof limit === "number" ? limit : schema.maximum}
      placeholder={String(schema.default)}
      value={
        typeof value === "number" && (typing || value !== schema.default)
          ? value
          : ""
      }
      onBlur={() => setTyping(false)}
      onChange={({ currentTarget }) => {
        const n = currentTarget.valueAsNumber;
        setTyping(Number.isFinite(n));
        onChange(Number.isFinite(n) ? n : schema.default);
      }}
    />
  );
}

export const computerUseFieldOverride: FieldOverride = (ctx) => {
  const { path, schema, value, onChange } = ctx;
  const resolution = path === "screenshot.resolution";
  const options = path === "backend" ? schema.enum : undefined;
  if (
    !resolution &&
    !options &&
    !(schema.type === "integer" && typeof schema.default === "number")
  ) {
    return null;
  }
  const invalid = !!options && !!value && !options.includes(String(value));
  const label = schemaFieldLabel("computer_use", path, schema.title, path);
  return (
    <div className="settings-row">
      <FieldLabel
        label={label}
        description={schemaFieldDesc("computer_use", path, schema.description)}
      />
      {resolution ? (
        <ResolutionField {...ctx} label={label} />
      ) : options ? (
        <Combobox
          selectOnly
          ariaLabel={label}
          placeholder={String(schema.default)}
          value={value === schema.default ? "" : String(value ?? "")}
          options={options.map((opt) => ({ value: String(opt) }))}
          invalid={invalid}
          describedBy={invalid ? "computer-use-backend-error" : undefined}
          onChange={onChange}
        />
      ) : (
        <DefaultNumber {...ctx} label={label} />
      )}
      {invalid && (
        <p
          id="computer-use-backend-error"
          className="settings-field-desc"
          role="alert"
        >
          {translate("settings.computerUse.backendUnavailable")}
        </p>
      )}
    </div>
  );
};
