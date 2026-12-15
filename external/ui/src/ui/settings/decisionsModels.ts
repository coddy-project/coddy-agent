import { useSyncExternalStore } from "react";

export type DecisionsAPI = "systemone" | "decisions";
export type DecisionsCapability = {
  enable: boolean;
  detected?: boolean;
  api?: DecisionsAPI;
  only?: boolean;
};

export const LEGACY_DECISIONS_MODELS = ["frida-decisions", "clef-flash"];

export function supportsDecisions(row?: Record<string, unknown>): boolean {
  return (
    row?.type === "neuraldeep" ||
    row?.type === "opencode" ||
    (row?.type === "openai" &&
      (row.name === "openai" || !!String(row.api_base ?? "").trim()))
  );
}

export function decisionProvider(
  doc: Record<string, unknown> | undefined,
  model: unknown,
): Record<string, unknown> | undefined {
  const ref = qualifiedModel(model);
  return ref && Array.isArray(doc?.providers)
    ? doc.providers.find((row) => row?.name === ref[0])
    : undefined;
}

export function qualifiedModel(value: unknown): [string, string] | undefined {
  if (typeof value !== "string") return undefined;
  const id = value.trim();
  const slash = id.indexOf("/");
  if (slash <= 0 || slash === id.length - 1) return undefined;
  return [id.slice(0, slash), id.slice(slash + 1)];
}

export function decisionsCapability(
  value: unknown,
): DecisionsCapability | undefined {
  if (!value || typeof value !== "object") return undefined;
  const { enable, api, only, detected } = value as Record<string, unknown>;
  if (typeof enable !== "boolean") return undefined;
  return {
    enable,
    ...(detected === true ? { detected: true } : {}),
    ...(api === "systemone" || api === "decisions" ? { api } : {}),
    ...(typeof only === "boolean" ? { only } : {}),
  };
}

function providerFingerprint(provider: Record<string, unknown>): string {
  return JSON.stringify([
    provider.name,
    provider.type,
    provider.api_base ?? "",
  ]);
}

const metadataProviders = new WeakMap<object, Map<unknown, string>>();

// Keep the provider identities from the GET that supplied the map. Config
// drafts and the immediate post-save copy may pair it with edited providers.
export function bindDecisionsMetadata(doc: Record<string, unknown>): void {
  const metadata = doc.decisions_model_capabilities;
  if (!metadata || typeof metadata !== "object") return;
  const providers = new Map<unknown, string>();
  for (const row of Array.isArray(doc.providers) ? doc.providers : []) {
    if (row && typeof row === "object") {
      providers.set(row.name, providerFingerprint(row));
    }
  }
  metadataProviders.set(metadata, providers);
}

export function modelDecisions(
  doc: Record<string, unknown>,
  row: Record<string, unknown>,
): DecisionsCapability | undefined {
  const ref = qualifiedModel(row.model);
  if (!ref) return undefined;
  const provider = decisionProvider(doc, row.model);
  const saved = decisionsCapability(row.decisions);
  const explicit = saved?.detected ? undefined : saved;
  if (!provider || !supportsDecisions(provider)) {
    return saved?.only ? { ...saved, enable: false } : undefined;
  }
  const inferred = doc.decisions_model_capabilities as
    | Record<string, unknown>
    | undefined;
  const sameProvider =
    inferred &&
    metadataProviders.get(inferred)?.get(ref[0]) ===
      providerFingerprint(provider);
  const detected =
    observed.get(provider)?.get(ref[1]) ??
    (saved?.detected ? saved : undefined) ??
    (sameProvider
      ? decisionsCapability(inferred[String(row.model)])
      : undefined);
  return explicit
    ? {
        ...detected,
        ...explicit,
        only: explicit.only || detected?.only || false,
      }
    : detected;
}

/** The server's inference is read-only and never part of a config write. */
export function withoutDecisionsMetadata(
  doc: Record<string, unknown>,
): Record<string, unknown> {
  const { decisions_model_capabilities: _, ...config } = doc;
  return config;
}

export function isDecisionOnly(
  value: DecisionsCapability | undefined,
): boolean {
  return value?.only === true;
}

// A listing belongs to the exact provider form row that made the request.
const observed = new WeakMap<object, Map<string, DecisionsCapability>>();
const observers = new Set<() => void>();
let listingVersion = 0;

export function observeDecisionsListing(
  provider: object,
  models: readonly { id: string; decisions?: DecisionsCapability }[],
): void {
  const previous = observed.get(provider);
  const capabilities = new Map<string, DecisionsCapability>();
  for (const model of models) {
    if (model.decisions) capabilities.set(model.id, model.decisions);
  }
  if (!capabilities.size && !previous?.size) return;
  observed.set(provider, capabilities);
  listingVersion++;
  observers.forEach((notify) => notify());
}

function subscribeToListings(notify: () => void): () => void {
  observers.add(notify);
  return () => observers.delete(notify);
}

export function useDecisionsListings(): void {
  useSyncExternalStore(
    subscribeToListings,
    () => listingVersion,
    () => listingVersion,
  );
}
