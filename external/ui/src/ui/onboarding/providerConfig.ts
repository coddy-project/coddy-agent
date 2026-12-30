import { translate } from "../i18n/i18n";
import { neuralDeepRegions } from "../settings/neuralDeepRegions";
import {
  kimiSourceMatches,
  modelConfigFromListing,
  providerModelSupportsText,
  type FetchedModel,
} from "../settings/useProviderModels";

export type ProviderPresetId =
  | "openai"
  | "anthropic"
  | "compatible"
  | "neuraldeep"
  | "codex"
  | "opencode"
  | "devin"
  | "kimi"
  | "cursor"
  | "acp";

export type ProviderPreset = {
  id: string;
  extension?: { owner: string; description: string };
  label: string;
  descriptionKey: string;
  providerName: string;
  providerType:
    | "openai"
    | "anthropic"
    | "neuraldeep"
    | "codex"
    | "opencode"
    | "devin"
    | "kimi"
    | "cursor"
    | "acp";
  apiBase?: string;
  // apiBaseExample is the placeholder of an endpoint the operator types: one
  // address of the many the preset covers.
  apiBaseExample?: string;
  // commandTyped marks the provider this machine runs rather than reaches:
  // the row carries acp.command instead of api_base and api_key, and the
  // agent behind it signs itself in.
  commandTyped?: boolean;
  commandExample?: string;
  // commandDefault prefills the ACP command for a known agent (Cursor).
  commandDefault?: string;
  multimodal: boolean;
  defaultModel: string;
  maxContextTokens?: number;
  envKey?: string;
};

export const OPENCODE_API_BASE_OPTIONS = [
  {
    value: "https://opencode.ai/inference/go/v1",
    labelKey: "openCodeApiBase.optionGo",
  },
  {
    value: "https://opencode.ai/inference/v1",
    labelKey: "openCodeApiBase.optionConsole",
  },
] as const;

// The order the picker offers the presets in, here and in the console's own
// picker (internal/providerpreset, held to this list by TestProviderPresets-
// MatchTheWebPicker): the sign-ins that need no key first, NeuralDeep at the
// head as the one a bare picker starts on, then the two big key providers, the
// two account sign-ins, and last the endpoints an operator brings themselves.
export const PROVIDER_PRESETS: [ProviderPreset, ...ProviderPreset[]] = [
  {
    id: "neuraldeep",
    label: "NeuralDeep",
    descriptionKey: "onboarding.provider.neuraldeep.description",
    providerName: "neuraldeep",
    providerType: "neuraldeep",
    apiBase: neuralDeepRegions[0].value,
    multimodal: false,
    defaultModel: "neuraldeep/qwen3.6-35b-a3b",
    maxContextTokens: 46112,
    envKey: "${NEURALDEEP_API_KEY}",
  },
  {
    id: "opencode",
    label: "OpenCode",
    descriptionKey: "onboarding.provider.opencode.description",
    providerName: "opencode",
    providerType: "opencode",
    apiBase: OPENCODE_API_BASE_OPTIONS[0].value,
    multimodal: false,
    defaultModel: "opencode/gpt-5.5",
    envKey: "${OPENCODE_API_KEY}",
  },
  {
    id: "openai",
    label: "OpenAI",
    descriptionKey: "onboarding.provider.openai.description",
    providerName: "openai",
    providerType: "openai",
    multimodal: true,
    defaultModel: "openai/gpt-5.6-terra",
    envKey: "${OPENAI_API_KEY}",
  },
  {
    id: "anthropic",
    label: "Anthropic",
    descriptionKey: "onboarding.provider.anthropic.description",
    providerName: "anthropic",
    providerType: "anthropic",
    multimodal: true,
    defaultModel: "anthropic/claude-sonnet-5",
    envKey: "${ANTHROPIC_API_KEY}",
  },
  {
    id: "codex",
    label: "Codex",
    descriptionKey: "onboarding.provider.codex.description",
    providerName: "codex",
    providerType: "codex",
    multimodal: false,
    defaultModel: "codex/gpt-5.6-sol",
  },
  {
    id: "devin",
    label: "Devin",
    descriptionKey: "onboarding.provider.devin.description",
    providerName: "devin",
    providerType: "devin",
    multimodal: true,
    defaultModel: "devin/claude-sonnet-5",
    envKey: "${DEVIN_API_KEY}",
  },
  {
    id: "kimi",
    label: "Kimi",
    descriptionKey: "onboarding.provider.kimi.description",
    providerName: "kimi",
    providerType: "kimi",
    multimodal: false,
    defaultModel: "kimi/kimi-for-coding",
  },
  {
    id: "compatible",
    label: "OpenAI-compatible",
    descriptionKey: "onboarding.provider.compatible.description",
    providerName: "custom",
    providerType: "openai",
    apiBaseExample: "http://127.0.0.1:11434/v1",
    multimodal: true,
    defaultModel: "custom/gpt-4o",
  },
  {
    id: "cursor",
    label: "Cursor",
    descriptionKey: "onboarding.provider.cursor.description",
    providerName: "cursor",
    providerType: "cursor",
    commandTyped: true,
    commandExample: "agent acp",
    commandDefault: "agent acp",
    multimodal: false,
    defaultModel: "cursor/default",
  },
  {
    id: "acp",
    label: "ACP agent",
    descriptionKey: "onboarding.provider.acp.description",
    providerName: "acp",
    providerType: "acp",
    commandTyped: true,
    commandExample: "claude-code-acp",
    multimodal: false,
    defaultModel: "acp/default",
  },
];

function object(value: unknown): Record<string, unknown> {
  return value && typeof value === "object" && !Array.isArray(value)
    ? (value as Record<string, unknown>)
    : {};
}

function rows(value: unknown): Record<string, unknown>[] {
  return Array.isArray(value)
    ? value.filter(
        (row): row is Record<string, unknown> =>
          !!row && typeof row === "object" && !Array.isArray(row),
      )
    : [];
}

export function catalogEntry(
  preset: ProviderPreset,
  modelId: string,
  catalog: FetchedModel[],
): FetchedModel | undefined {
  const raw = modelId.trim();
  if (!raw) return undefined;
  return catalog.find(
    (model) => model.id === raw || `${preset.providerName}/${model.id}` === raw,
  );
}

/**
 * startingModelId is the model a row starts on when no field asks for one:
 * the preset's own default where the provider lists it, else the first model
 * it does list, else "" - which providerModelRef reads as the default anyway.
 *
 * Both halves matter. An endpoint the operator brought (a local Ollama, a
 * gateway) does not serve "gpt-4o", so a preset default written blindly gives
 * a row that fails at the first turn; and a provider that does serve its
 * preset default should keep it, because llm.ListModels sorts a catalog
 * alphabetically and its first entry is nobody's recommendation.
 */
export function startingModelId(
  preset: ProviderPreset,
  catalog: FetchedModel[],
): string {
  catalog = catalog.filter(providerModelSupportsText);
  if (catalog.length === 0) return "";
  const prefix = `${preset.providerName}/`;
  const bare = preset.defaultModel.startsWith(prefix)
    ? preset.defaultModel.slice(prefix.length)
    : preset.defaultModel;
  const listed = catalog.find(
    (model) => model.id === bare || model.id === preset.defaultModel,
  );
  return listed ? listed.id : (catalog[0]?.id ?? "");
}

export function providerModelRef(
  preset: ProviderPreset,
  modelId: string,
): string {
  const raw = modelId.trim();
  if (!raw) return preset.defaultModel;
  // Only a ref that already names this provider is qualified; a slash in a
  // bare id ("openai/gpt-4o" on the compatible preset) is part of the model
  // id the provider lists, and SplitModelRef reads the first segment as the
  // provider, so the prefix must still be added.
  return raw.startsWith(`${preset.providerName}/`)
    ? raw
    : `${preset.providerName}/${raw}`;
}

export function buildOnboardingConfig(input: {
  preset: ProviderPreset;
  apiKey: string;
  apiBase: string;
  // command is the program an ACP row runs, words separated by spaces: the
  // first is acp.command and the rest are acp.args.
  command?: string;
  proxy: string;
  modelId: string;
  baseDoc: Record<string, unknown>;
  catalog: FetchedModel[];
  managedLogin: boolean;
  kimiMode?: "subscription" | "platform";
  kimiRegion?: "global" | "china";
  kimiIdentity?: string;
}): Record<string, unknown> {
  const { preset, baseDoc } = input;
  const providers = rows(baseDoc.providers);
  const existingProvider = providers.find(
    (row) => String(row.name || "") === preset.providerName,
  );
  const provider: Record<string, unknown> = {
    ...existingProvider,
    name: preset.providerName,
    type: preset.providerType,
  };
  if (preset.providerType === "kimi") {
    provider.mode = input.kimiMode ?? "subscription";
    provider.region = input.kimiRegion ?? "global";
    const changedTarget =
      existingProvider &&
      (existingProvider.type !== "kimi" ||
        (existingProvider.mode || "subscription") !== provider.mode ||
        (existingProvider.region || "global") !== provider.region);
    if (changedTarget) {
      if (
        existingProvider.api_key ||
        existingProvider.api_key_command ||
        (baseDoc.host_credentials === true &&
          existingProvider.api_key_configured === true)
      ) {
        throw new Error(translate("onboarding.kimi.credentialTargetConflict"));
      }
      delete provider.kimi_identity;
    }
    if (input.kimiIdentity) provider.kimi_identity = input.kimiIdentity;
  }
  const keyless =
    preset.providerType === "codex" ||
    // An ACP agent is a program this machine runs and signs itself in; the
    // row carries its command, never a key.
    preset.commandTyped === true ||
    (input.managedLogin &&
      !input.apiKey.trim() &&
      ["neuraldeep", "opencode", "devin"].includes(preset.providerType));
  if (keyless) {
    delete provider.api_key;
    delete provider.api_key_command;
  } else {
    const typed = input.apiKey.trim();
    if (typed) {
      // An explicit key replaces a credential helper.
      provider.api_key = typed;
      delete provider.api_key_command;
    } else if (
      !existingProvider?.api_key &&
      !existingProvider?.api_key_command
    ) {
      // Nothing typed and nothing stored: leave the credential out so the
      // conventional NAME_API_KEY variable applies. Never save preset.envKey
      // ("${OPENAI_API_KEY}") as a literal key - the save escapes "$", so it
      // would come back as a placeholder string and every request would send
      // that string as the bearer token.
      delete provider.api_key;
      delete provider.api_key_command;
    }
    // Nothing typed and the row already carries a key or a helper: it keeps
    // what the spread above copied.
  }
  if (preset.commandTyped) {
    // The command is what the row is: without it the agent cannot be
    // started, so an empty answer falls back to the preset default (Cursor)
    // or keeps whatever the row already names.
    const words = String(input.command || preset.commandDefault || "")
      .trim()
      .split(/\s+/)
      .filter(Boolean);
    if (words.length > 0) {
      const acp: Record<string, unknown> = {
        ...object(existingProvider?.acp),
        command: words[0],
      };
      if (words.length > 1) acp.args = words.slice(1);
      else delete acp.args;
      provider.acp = acp;
    }
    delete provider.api_base;
  } else if (
    preset.providerType === "codex" ||
    preset.providerType === "devin" ||
    preset.providerType === "kimi"
  ) {
    delete provider.api_base;
  } else {
    const base = input.apiBase.trim() || preset.apiBase || "";
    if (base) provider.api_base = base;
    else delete provider.api_base;
  }
  if (input.proxy.trim()) provider.proxy = input.proxy.trim();
  else delete provider.proxy;
  const providerIndex = providers.findIndex(
    (row) => String(row.name || "") === preset.providerName,
  );
  if (providerIndex < 0) providers.push(provider);
  else providers[providerIndex] = provider;

  const model = providerModelRef(preset, input.modelId);
  const candidate = catalogEntry(preset, input.modelId, input.catalog);
  const listed =
    preset.providerType === "kimi" &&
    candidate &&
    !kimiSourceMatches(candidate, provider)
      ? undefined
      : candidate;
  const models = rows(baseDoc.models);
  const existingModelIds = new Set(
    models.map((row) => String(row.model || "")),
  );
  const addModel = (model: string, listed?: FetchedModel) => {
    if (existingModelIds.has(model)) return;
    existingModelIds.add(model);
    const capability = modelConfigFromListing(listed);
    const modelRow: Record<string, unknown> = { model, ...capability };
    const catalog =
      listed?.catalog &&
      (!listed.context_window ||
        listed.context_window === listed.catalog.context_window)
        ? listed.catalog
        : undefined;
    modelRow.max_tokens = listed?.max_tokens ?? catalog?.max_tokens ?? 8192;
    const contextWindow =
      listed?.context_window ||
      listed?.catalog?.context_window ||
      preset.maxContextTokens;
    if (contextWindow) modelRow.max_context_tokens = contextWindow;
    if (capability.multimodal === undefined && preset.providerType !== "kimi") {
      modelRow.multimodal = catalog ? false : preset.multimodal;
    }
    if (listed?.kimi_protocol && listed.kimi_source)
      modelRow.kimi_metadata = {
        model,
        protocol: listed.kimi_protocol,
        mode: listed.kimi_source.mode,
        region: listed.kimi_source.region,
      };
    const levels = listed?.reasoning_levels ?? listed?.kimi_reasoning_levels;
    const defaultLevel =
      listed?.reasoning_default ?? listed?.kimi_default_reasoning;
    if (levels !== undefined) modelRow.reasoning_levels = levels;
    if (defaultLevel) modelRow.reasoning_default = defaultLevel;
    if (["openai", "codex", "devin"].includes(preset.id))
      modelRow.reasoning_default ??= "medium";
    else modelRow.temperature = 0.2;
    models.push(modelRow);
  };
  addModel(model, listed);
  for (const candidate of input.catalog) {
    if (candidate.decisions?.enable) {
      addModel(providerModelRef(preset, candidate.id), candidate);
    }
  }

  return {
    ...baseDoc,
    providers,
    models,
    agent: {
      ...object(baseDoc.agent),
      model,
      // The served document always carries max_turns; the fallback follows
      // AgentDefaultMaxTurns so a document without the field keeps the cap
      // every other path defaults to.
      max_turns: object(baseDoc.agent).max_turns ?? 165,
    },
  };
}
