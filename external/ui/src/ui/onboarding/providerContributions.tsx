import {
  ordered,
  type ProviderFields,
  type initialCatalog,
  type OnboardingField,
} from "../extensions/providerCatalog";
import { ownerValues, setOwnerValues } from "../extensions/settings";
import { PROVIDER_PRESETS, type ProviderPreset } from "./providerConfig";

type Catalog = typeof initialCatalog;
export function providerCards(catalog: Catalog) {
  const extra: ProviderPreset[] = catalog.preset.map(({ owner, value: p }) => ({
    id: p.id,
    label: p.label,
    descriptionKey: "",
    extension: { owner, description: p.description },
    providerName: p.id,
    providerType: p.type,
    apiBase: p.apiBase,
    defaultModel: p.id + "/" + p.model,
    multimodal: p.multimodal ?? false,
    ...(p.maxContextTokens ? { maxContextTokens: p.maxContextTokens } : {}),
  }));
  const cards = ordered(
    [...PROVIDER_PRESETS, ...extra],
    (p) => p.id,
    catalog.onboarding,
  );
  return cards.length ? cards : PROVIDER_PRESETS;
}

export function fieldOptions(catalog: Catalog, id: string): ProviderFields {
  const options: ProviderFields = {};
  for (const { value } of catalog.onboarding) {
    if (value.fields && Object.hasOwn(value.fields, id))
      Object.assign(options, value.fields[id]);
  }
  return options;
}

type Row = Catalog["field"][number];
type Value = string | boolean;
export type Answers = Record<string, Value>;

function initial(field: OnboardingField, saved: unknown): Value {
  switch (field.type) {
    case "boolean":
      return typeof saved === "boolean" ? saved : (field.default ?? false);
    case "text":
      return typeof saved === "string" ? saved : (field.default ?? "");
    case "select":
      return typeof saved === "string" && field.options.includes(saved)
        ? saved
        : (field.default ?? field.options[0]!);
  }
}

export function extraFields(
  catalog: Catalog,
  id: string,
  doc: Record<string, unknown> | null,
  answers: Answers,
) {
  return catalog.field
    .filter(({ value }) => !value.provider || value.provider === id)
    .map((row) => {
      const { value: field, owner } = row;
      const key = owner + "/" + field.id;
      const answer =
        answers[key] ?? initial(field, ownerValues(doc ?? {}, owner)[field.id]);
      return { ...row, key, answer };
    });
}
type Resolved = Row & { key: string; answer: Value };

export function withAnswers(doc: Record<string, unknown>, fields: Resolved[]) {
  for (const { owner, value, answer } of fields) {
    doc = setOwnerValues(doc, owner, {
      ...ownerValues(doc, owner),
      [value.id]: answer,
    });
  }
  return doc;
}

export function ExtraField({
  row,
  onChange,
}: {
  row: Resolved;
  onChange: (value: Value) => void;
}) {
  const field = row.value;
  return (
    <label className="provider-picker-field">
      <span>
        {field.label} · {row.owner}
      </span>
      {field.type === "boolean" ? (
        <input
          type="checkbox"
          checked={row.answer === true}
          onChange={(event) => onChange(event.target.checked)}
        />
      ) : field.type === "select" ? (
        <select
          className="provider-picker-input"
          value={String(row.answer)}
          onChange={(event) => onChange(event.target.value)}
        >
          {field.options.map((option) => (
            <option key={option} value={option}>
              {option}
            </option>
          ))}
        </select>
      ) : (
        <input
          className="provider-picker-input"
          value={String(row.answer)}
          autoComplete="off"
          required={field.required}
          maxLength={1024}
          placeholder={field.placeholder}
          onChange={(event) => onChange(event.target.value)}
        />
      )}
    </label>
  );
}
