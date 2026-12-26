import type { ExtensionEntry } from "./runtime";

// Presets name a native transport. Only Coddy handles credentials and network calls.
export type CustomProvider = {
  id: string;
  label: string;
  description: string;
  type: "openai" | "anthropic";
  apiBase: string;
  model: string;
  multimodal?: boolean;
  maxContextTokens?: number;
};

export type ProviderList = {
  id: string;
  order?: string[];
  hide?: string[];
  only?: string[];
};
type Field = {
  label?: string;
  placeholder?: string;
  required?: boolean;
  hidden?: boolean;
};
export type ProviderFields = {
  apiKey?: Field;
  apiBase?: Pick<Field, "label" | "placeholder">;
  proxy?: Field;
  model?: Field;
};
export type OnboardingOptions = ProviderList & {
  fields?: Record<string, ProviderFields>;
};
export type OnboardingField = {
  id: string;
  provider?: string;
  label: string;
} & (
  | { type: "text"; placeholder?: string; required?: boolean; default?: string }
  | { type: "select"; options: string[]; default?: string }
  | { type: "boolean"; default?: boolean }
);
type Contributions = {
  preset: CustomProvider;
  list: ProviderList;
  onboarding: OnboardingOptions;
  field: OnboardingField;
};
type Item<K extends keyof Contributions> = {
  owner: string;
  value: Contributions[K];
};
type Catalog = { [K in keyof Contributions]: Item<K>[] } & { revision: number };
export const initialCatalog: Catalog = {
  preset: [],
  list: [],
  onboarding: [],
  field: [],
  revision: 0,
};

export function ordered<T>(
  items: readonly T[],
  name: (item: T) => string,
  policies: readonly { value: ProviderList }[],
) {
  let result = [...items];
  for (const {
    value: { order, only, hide },
  } of policies) {
    result = result.filter(
      (item) =>
        (!only || only.includes(name(item))) && !hide?.includes(name(item)),
    );
    if (order) {
      const rank = (item: T) => {
        const i = order.indexOf(name(item));
        return i < 0 ? order.length : i;
      };
      result.sort((a, b) => rank(a) - rank(b));
    }
  }
  return result;
}

const reserved = new Set([
  "openai",
  "anthropic",
  "compatible",
  "custom",
  "opencode",
  "neuraldeep",
  "codex",
  "kimi",
  "devin",
  "grok",
  "cursor",
  "acp",
]);
const idPattern = /^[a-z][a-z0-9-]{0,63}$/;
const text = (value: unknown): value is string =>
  typeof value === "string" && !!value.trim() && value.length <= 256;
const strings = (list: unknown): list is string[] =>
  Array.isArray(list) &&
  list.length <= 128 &&
  list.every(text) &&
  new Set(list).size === list.length;
function validateList(options: OnboardingOptions) {
  for (const list of [options.order, options.hide, options.only]) {
    if (
      list !== undefined &&
      (!strings(list) ||
        list.some((id) => !/^[A-Za-z][A-Za-z0-9_-]*$/.test(id)))
    )
      throw new Error("Invalid provider list");
  }
  for (const [id, fields] of Object.entries(options.fields ?? {})) {
    if (!idPattern.test(id)) throw new Error("Invalid provider ID");
    for (const [key, spec] of Object.entries(fields)) {
      if (
        !["apiKey", "apiBase", "proxy", "model"].includes(key) ||
        !spec ||
        typeof spec !== "object" ||
        Object.entries(spec).some(([k, v]) =>
          k === "label" || k === "placeholder"
            ? !text(v)
            : key === "apiBase" ||
              !["required", "hidden"].includes(k) ||
              typeof v !== "boolean",
        ) ||
        ("hidden" in spec && spec.hidden && spec.required)
      )
        throw new Error("Invalid onboarding field override");
    }
  }
}

function validateField(field: OnboardingField) {
  if (
    !text(field.label) ||
    (field.provider !== undefined && !idPattern.test(field.provider))
  )
    throw new Error("Invalid field label or provider");
  switch (field.type) {
    case "text":
      if (
        (field.default !== undefined && typeof field.default !== "string") ||
        (field.placeholder !== undefined && !text(field.placeholder)) ||
        (field.required !== undefined && typeof field.required !== "boolean")
      )
        break;
      return;
    case "boolean":
      if (field.default === undefined || typeof field.default === "boolean")
        return;
      break;
    case "select":
      if (
        strings(field.options) &&
        field.options.length &&
        (field.default === undefined || field.options.includes(field.default))
      )
        return;
  }
  throw new Error("Invalid onboarding field");
}

export class ProviderCatalog {
  private state = initialCatalog;
  snapshot = () => this.state;
  constructor(private notify: () => void) {}
  bind(
    entry: Pick<ExtensionEntry, "id" | "permissions" | "api">,
    signal: AbortSignal,
  ) {
    const add = <K extends keyof Contributions>(
      key: K,
      input: Contributions[K],
      validate: (item: Contributions[K]) => void,
    ) => {
      signal.throwIfAborted();
      if (
        ![4, 5].includes(entry.api) ||
        !entry.permissions?.includes("ui.alter") ||
        ((key === "preset" || key === "field") &&
          !entry.permissions.includes("config.write"))
      )
        throw new Error(
          "Provider UI requires API 4 and ui.alter, and config.write for provider or field registration",
        );
      const value = structuredClone(input);
      const owner = entry.id;
      if (
        typeof value.id !== "string" ||
        !idPattern.test(value.id) ||
        this.state[key].some(
          (row) =>
            row.value.id === value.id &&
            (key === "preset" || row.owner === owner),
        )
      )
        throw new Error("Invalid or duplicate provider contribution");
      validate(value);
      const row = { owner, value };
      const current = () => this.state[key] as Item<K>[];
      const publish = (rows: Item<K>[]) => {
        this.state = {
          ...this.state,
          [key]: rows,
          revision: this.state.revision + 1,
        };
        this.notify();
      };
      const remove = () => {
        signal.removeEventListener("abort", remove);
        const rows = current();
        if (rows.includes(row)) publish(rows.filter((r) => r !== row));
      };
      signal.addEventListener("abort", remove, { once: true });
      publish([...current(), row]);
      return { remove };
    };
    return {
      providers: {
        register: (spec: CustomProvider) =>
          add("preset", spec, (p) => {
            if (
              reserved.has(p.id) ||
              !text(p.label) ||
              !text(p.description) ||
              !text(p.model) ||
              !["openai", "anthropic"].includes(p.type) ||
              !text(p.apiBase) ||
              (p.multimodal !== undefined &&
                typeof p.multimodal !== "boolean") ||
              (p.maxContextTokens !== undefined &&
                (!Number.isSafeInteger(p.maxContextTokens) ||
                  p.maxContextTokens <= 0))
            )
              throw new Error("Invalid or reserved provider");
            const url = new URL(p.apiBase);
            if (
              !["https:", "http:"].includes(url.protocol) ||
              url.username ||
              url.password ||
              url.search ||
              url.hash
            )
              throw new Error(
                "Expected an HTTP(S) provider endpoint without credentials, query or fragment",
              );
          }),
        configureList: (options: ProviderList) =>
          add("list", options, validateList),
      },
      onboarding: {
        configure: (options: OnboardingOptions) =>
          add("onboarding", options, validateList),
        registerField: (field: OnboardingField) =>
          add("field", field, validateField),
      },
    };
  }
}
export type ProviderUI = ReturnType<ProviderCatalog["bind"]>;
