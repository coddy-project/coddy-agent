import { useCallback, useEffect, useRef, useState } from "react";
import {
  decisionsCapability,
  isDecisionOnly,
  observeDecisionsListing,
  supportsDecisions,
  type DecisionsCapability,
} from "./decisionsModels";

/** One model entry as the provider lists it. */
export interface FetchedModel {
  id: string;
  decisions?: DecisionsCapability;
  multimodal?: boolean;
  image_output?: boolean;
  text_output?: boolean;
  max_tokens?: number;
  reasoning_levels?: string[];
  reasoning_default?: string;
  kimi_protocol?: string;
  kimi_source?: {
    name: string;
    mode: string;
    region: string;
    identity: string;
  };
  kimi_image_input?: boolean;
  kimi_thinking_type?: string;
  kimi_reasoning_levels?: string[];
  kimi_default_reasoning?: string;
  name?: string;
  /** Context window the listing reports, absent when it reports none. */
  context_window?: number;
  /** Catalog modalities, plus the context and max-token pair when compatible
   * with the provider window. */
  catalog?: {
    context_window?: number;
    max_tokens?: number;
    multimodal?: boolean;
    image_output?: boolean;
  };
}

/** Values from the listing that can be saved on a new models[] row. */
export function modelConfigFromListing(model?: FetchedModel): {
  multimodal?: boolean;
  image_generation?: boolean;
  decisions?: DecisionsCapability;
} {
  const multimodal =
    model?.multimodal ?? model?.kimi_image_input ?? model?.catalog?.multimodal;
  const imageGeneration = model?.image_output ?? model?.catalog?.image_output;
  return {
    ...(multimodal === undefined ? {} : { multimodal }),
    ...(imageGeneration === undefined
      ? {}
      : { image_generation: imageGeneration }),
    ...(model?.decisions
      ? { decisions: { ...model.decisions, detected: true } }
      : {}),
  };
}

/** A plain chat listing often has no modality metadata at all. */
export function providerModelSupportsText(model: FetchedModel): boolean {
  return !isDecisionOnly(model.decisions) && model.text_output !== false;
}

/** A providers[] row as the settings form holds it. */
export type ProviderRow = Record<string, unknown>;

/** The fields POST /coddy/providers/models reads off a row. */
const REQUEST_FIELDS = [
  "name",
  "type",
  "api_base",
  "user_agent",
  "api_key",
  "api_key_command",
  "proxy",
] as const;

export type ProviderModelsRequest = Record<
  (typeof REQUEST_FIELDS)[number],
  string
> & { mode?: string; region?: string; kimi_identity?: string };

function str(v: unknown): string {
  return v === undefined || v === null ? "" : String(v);
}

/** A provider row can be listed once it has a name and a type. */
export function providerRowFetchable(row: ProviderRow): boolean {
  return str(row.name).trim() !== "" && str(row.type).trim() !== "";
}

/**
 * The request body for a row: its connection fields as strings, nothing else.
 * The route inherits what the body leaves empty from the saved provider of the
 * same name, so an unsaved row travels as typed and a saved one resolves its
 * stored credentials without them crossing the wire twice.
 *
 * The server runs a posted api_key_command. Only an explicit fetch (the
 * refresh icon) sends it: an automatic one leaves it out, so a command is
 * never run half-typed, and the route falls back to the saved credentials.
 */
export function providerModelsRequest(
  row: ProviderRow,
  runCommand = false,
): ProviderModelsRequest {
  const out = {} as ProviderModelsRequest;
  for (const key of REQUEST_FIELDS) {
    out[key] = str(row[key]);
  }
  if (str(row.type).trim() === "kimi") {
    out.mode = str(row.mode);
    out.region = str(row.region);
    out.kimi_identity = str(row.kimi_identity);
  }
  if (!runCommand) {
    out.api_key_command = "";
  }
  return out;
}

/** Keep an old list visible while editing the connection, but never import
 * defaults from a different OpenCode gateway or account. */
export function listingMatchesProvider(
  model: FetchedModel,
  row: ProviderRow,
  listed?: ProviderRow,
): boolean {
  const type = str(row.type).trim();
  if (type === "opencode" || str(listed?.type).trim() === "opencode")
    return REQUEST_FIELDS.every((key) => str(row[key]) === str(listed?.[key]));
  if (type === "kimi" || model.kimi_source)
    return kimiSourceMatches(model, row);
  return true;
}

/** Whether Kimi listing data belongs to this exact provider identity. */
export function kimiSourceMatches(
  model: FetchedModel,
  row: ProviderRow,
): boolean {
  const source = model.kimi_source;
  return (
    !!source &&
    str(row.type).trim() === "kimi" &&
    source.name === str(row.name).trim() &&
    source.mode === (str(row.mode).trim() || "subscription") &&
    source.region === (str(row.region).trim() || "global") &&
    source.identity === str(row.kimi_identity).trim()
  );
}

/** How long a changed provider id or type must stay still before the list is
 * fetched again: typing an id sends one request, not one per key. */
export const AUTO_FETCH_DEBOUNCE_MS = 600;

/**
 * The display name of a listed model when it says more than the id does:
 * a listing that repeats the id with different case or punctuation ("GPT-5.6-Sol"
 * for gpt-5.6-sol) adds nothing worth showing.
 */
export function modelDisplayName(m: FetchedModel): string | undefined {
  if (!m.name) {
    return undefined;
  }
  const fold = (s: string) => s.toLowerCase().replace(/[^a-z0-9]+/g, "");
  return fold(m.name) === fold(m.id) ? undefined : m.name;
}

type ModelsResponse = {
  ok?: boolean;
  error?: string;
  models?: {
    id?: string;
    decisions?: unknown;
    multimodal?: boolean;
    image_output?: boolean;
    text_output?: boolean;
    max_tokens?: number;
    reasoning_levels?: string[];
    reasoning_default?: string;
    kimi_protocol?: string;
    kimi_image_input?: boolean;
    kimi_thinking_type?: string;
    kimi_reasoning_levels?: string[];
    kimi_default_reasoning?: string;
    name?: string;
    context_window?: number;
    catalog?: {
      context_window?: number;
      max_tokens?: number;
      multimodal?: boolean;
      image_output?: boolean;
    };
  }[];
};

/** A count of tokens from the answer, undefined unless it is one. */
function tokens(v: unknown): number | undefined {
  return typeof v === "number" && Number.isFinite(v) && v > 0
    ? Math.floor(v)
    : undefined;
}

function normalize(
  rows: ModelsResponse["models"],
  providerType: string,
  source?: FetchedModel["kimi_source"],
): FetchedModel[] {
  const seen = new Set<string>();
  const list: FetchedModel[] = [];
  for (const m of rows ?? []) {
    if (!m.id || seen.has(m.id)) {
      continue;
    }
    seen.add(m.id);
    const item: FetchedModel = { id: m.id };
    const decisions = decisionsCapability(m.decisions);
    if (decisions) item.decisions = decisions;
    for (const key of ["multimodal", "image_output", "text_output"] as const) {
      const value = m[key];
      if (typeof value === "boolean") item[key] = value;
    }
    if (providerType === "opencode") {
      const budget = tokens(m.max_tokens);
      if (budget) item.max_tokens = budget;
      if (
        Array.isArray(m.reasoning_levels) &&
        m.reasoning_levels.every((level) => typeof level === "string")
      ) {
        item.reasoning_levels = m.reasoning_levels;
        if (
          m.reasoning_default &&
          m.reasoning_levels.includes(m.reasoning_default)
        )
          item.reasoning_default = m.reasoning_default;
      }
    }
    if (source) {
      item.kimi_source = source;
      if (m.kimi_protocol) item.kimi_protocol = m.kimi_protocol;
      if (typeof m.kimi_image_input === "boolean")
        item.kimi_image_input = m.kimi_image_input;
      if (m.kimi_thinking_type) item.kimi_thinking_type = m.kimi_thinking_type;
      if (
        Array.isArray(m.kimi_reasoning_levels) &&
        m.kimi_reasoning_levels.every((v) => typeof v === "string")
      )
        item.kimi_reasoning_levels = m.kimi_reasoning_levels;
      if (m.kimi_default_reasoning)
        item.kimi_default_reasoning = m.kimi_default_reasoning;
    }
    if (m.name) {
      item.name = m.name;
    }
    const contextWindow = tokens(m.context_window);
    if (contextWindow) {
      item.context_window = contextWindow;
    }
    const catalogWindow = tokens(m.catalog?.context_window);
    if (
      catalogWindow ||
      typeof m.catalog?.multimodal === "boolean" ||
      typeof m.catalog?.image_output === "boolean"
    ) {
      item.catalog = {};
      if (catalogWindow) item.catalog.context_window = catalogWindow;
      const maxTokens = tokens(m.catalog?.max_tokens);
      if (catalogWindow && maxTokens) {
        item.catalog.max_tokens = maxTokens;
      }
      if (typeof m.catalog?.image_output === "boolean") {
        item.catalog.image_output = m.catalog.image_output;
      }
      if (typeof m.catalog?.multimodal === "boolean") {
        item.catalog.multimodal = m.catalog.multimodal;
      }
    }
    list.push(item);
  }
  return list;
}

/**
 * useProviderModels fetches the model list one provider row advertises through
 * POST /coddy/providers/models, posting the row as it stands in the settings
 * form: credentials typed but not yet saved, and a provider the document does
 * not have at all, resolve exactly as they would once stored.
 *
 * Every call takes a ticket; a newer call, `reset` and unmounting invalidate
 * the older ones, and an answer whose ticket is stale resolves to `null` and
 * touches no state. A failed request resolves to an empty list with the reason
 * as its `error`, alongside the hook state of the same name. That keeps a slow
 * answer for the provider the operator has since switched away from off the
 * list of the one they picked.
 */
export function useProviderModels() {
  const [loading, setLoading] = useState(false);
  const [listedProvider, setListedProvider] = useState<ProviderRow>();
  const [models, setModels] = useState<FetchedModel[]>([]);
  const [error, setError] = useState("");
  const [fetched, setFetched] = useState(false);
  const ticket = useRef(0);
  const mounted = useRef(true);

  useEffect(() => {
    mounted.current = true;
    return () => {
      mounted.current = false;
    };
  }, []);

  /** Forgets the last answer and abandons any request in flight. */
  const reset = useCallback(() => {
    ticket.current++;
    setLoading(false);
    setListedProvider(undefined);
    setModels([]);
    setError("");
    setFetched(false);
  }, []);

  const fetchModels = useCallback(
    async (
      row: ProviderRow,
      options?: { runCommand?: boolean },
    ): Promise<{ models: FetchedModel[]; error: string } | null> => {
      if (!providerRowFetchable(row)) {
        return null;
      }
      const mine = ++ticket.current;
      const live = () => mounted.current && ticket.current === mine;
      setLoading(true);
      setError("");

      let list: FetchedModel[] = [];
      let failure = "";
      try {
        const request = providerModelsRequest(
          row,
          options?.runCommand === true,
        );
        const source =
          str(row.type).trim() === "kimi"
            ? {
                name: str(row.name).trim(),
                mode: request.mode?.trim() || "subscription",
                region: request.region?.trim() || "global",
                identity: str(request.kimi_identity).trim(),
              }
            : undefined;
        const res = await fetch("/coddy/providers/models", {
          method: "POST",
          headers: { "Content-Type": "application/json" },
          body: JSON.stringify(request),
        });
        // A proxy or a load balancer in front can answer with an HTML page:
        // the status is the useful part then, not a JSON parse error.
        const data = (await res.json().catch(() => ({}))) as ModelsResponse;
        if (!res.ok || !data.ok) {
          failure = data.error ?? `HTTP ${res.status}`;
        } else {
          list = normalize(data.models, str(row.type).trim(), source);
        }
      } catch (e) {
        failure = e instanceof Error ? e.message : String(e);
      }
      if (!live()) {
        return null;
      }
      if (!failure && supportsDecisions(row))
        observeDecisionsListing(row, list);
      setListedProvider(failure ? undefined : row);
      setModels(list);
      setError(failure);
      setLoading(false);
      setFetched(true);
      return { models: list, error: failure };
    },
    [],
  );

  return {
    loading,
    models,
    error,
    fetched,
    fetchModels,
    reset,
    listedProvider,
  };
}

/**
 * useAutoProviderModels keeps the list of one provider row on its own: it
 * fetches as soon as the row can be listed, and again when the row becomes
 * another provider - its id or its type changed and stayed still for
 * AUTO_FETCH_DEBOUNCE_MS. Edits to the endpoint, the key or the proxy do not
 * fetch by themselves: a half-typed URL must not receive the key typed next
 * to it, so those wait for the caller's refresh control. Automatic fetches
 * never carry api_key_command (see providerModelsRequest); the refresh control
 * passes `{ runCommand: true }` to fetchModels for that.
 */
export function useAutoProviderModels(row: ProviderRow | undefined) {
  const api = useProviderModels();
  const { fetchModels, reset } = api;
  const identity =
    row && providerRowFetchable(row)
      ? `${str(row.type).trim()}\u0000${str(row.name).trim()}`
      : "";
  const rowRef = useRef(row);
  useEffect(() => {
    rowRef.current = row;
  });
  const settled = useRef(false);
  useEffect(() => {
    if (!identity) {
      settled.current = false;
      reset();
      return;
    }
    const delay = settled.current ? AUTO_FETCH_DEBOUNCE_MS : 0;
    settled.current = true;
    const timer = window.setTimeout(() => {
      const current = rowRef.current;
      if (current) {
        void fetchModels(current);
      }
    }, delay);
    return () => window.clearTimeout(timer);
  }, [identity, fetchModels, reset]);
  return api;
}
