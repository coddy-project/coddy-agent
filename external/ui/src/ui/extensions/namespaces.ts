import type { ExtensionAPI, ExtensionEntry } from "./runtime";

export type APIMethod = { name: string; uses?: readonly string[] };
export type NamespaceBinding =
  | { alias: string; wasm?: never }
  | { wasm: string; alias?: never };
type Bindings = Readonly<Record<string, NamespaceBinding>>;
type Lookup<T, P extends string> = string extends P
  ? (...args: unknown[]) => unknown
  : P extends `coddy.${infer Name}`
    ? Lookup<T, Name>
    : P extends `${infer K}.${infer Rest}`
      ? K extends keyof T
        ? Lookup<T[K], Rest>
        : never
      : P extends keyof T
        ? T[P]
        : never;
type Branch<P extends string, V> = P extends `${infer K}.${infer Rest}`
  ? { readonly [Key in K]: Branch<Rest, V> }
  : { readonly [Key in P]: V };
type Combine<T> = (T extends unknown ? (value: T) => void : never) extends (
  value: infer U,
) => void
  ? U
  : never;
/** Infer the nested SDK signatures of a literal registration. */
export type NamespaceOf<B extends Bindings> = Combine<
  {
    [K in keyof B & string]: Branch<
      K,
      B[K] extends { alias: infer P extends string }
        ? Lookup<ExtensionAPI, P>
        : (...args: unknown[]) => Promise<unknown>
    >;
  }[keyof B & string]
>;
type Pin = { owner?: string; sha256?: string };
export type NamespaceAPI = {
  register<const B extends Bindings>(
    name: string,
    bindings: B,
  ): { api: NamespaceOf<B>; remove(): void };
  get<T extends object = object>(name: string, pin?: Pin): T | undefined;
  waitFor<T extends object = object>(
    name: string,
    options?: Pin & { timeoutMs?: number },
  ): Promise<T>;
  list(): { name: string; owner: string; sha256: string; methods: string[] }[];
};

type Provider = {
  owner: string;
  sha256: string;
  bindings: Bindings;
  signal: AbortSignal;
};
const reserved = new Set([
  "constructor",
  "prototype",
  "then",
  "toJSON",
  ...Object.getOwnPropertyNames(Object.prototype),
]);
function segment(name: string) {
  if (
    typeof name !== "string" ||
    !/^[a-z][A-Za-z0-9_]{0,63}$/.test(name) ||
    reserved.has(name)
  )
    throw new Error("Invalid API name: " + name);
}
function namespace(name: string) {
  segment(name);
  if (name === "coddy") throw new Error("Reserved namespace: coddy");
}
function parts(path: string) {
  const keys = path.split(".");
  if (keys.length > 8) throw new Error("API path too deep");
  keys.forEach(segment);
  return keys;
}

// Resolve only own SDK methods. Resolve again for each consumer so an alias
// never captures another extension's assets, permissions or lifetime.
function sdkMethod(api: ExtensionAPI, path: string) {
  const keys = parts(path.replace(/^coddy\./, ""));
  if (keys.length < 2 || ["namespaces", "signal"].includes(keys[0]!))
    throw new Error("Invalid SDK alias: " + path);
  let value: unknown = api;
  let parent: unknown;
  for (const key of keys) {
    if (!value || typeof value !== "object" || Array.isArray(value))
      throw new Error("Invalid SDK alias: " + path);
    parent = value;
    value = Object.getOwnPropertyDescriptor(value, key)?.value;
  }
  if (typeof value !== "function")
    throw new Error("Unknown SDK alias: " + path);
  return value.bind(parent) as (...args: unknown[]) => unknown;
}

async function invoke(
  provider: Provider,
  caller: AbortSignal,
  method: string,
  args: unknown[],
) {
  const controller = new AbortController();
  const stop = () => controller.abort();
  const signals = [provider.signal, caller];
  for (const signal of signals)
    signal.addEventListener("abort", stop, { once: true });
  try {
    const response = await fetch(
      "/coddy/extensions/" +
        encodeURIComponent(provider.owner) +
        "/methods/call",
      {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ sha256: provider.sha256, method, args }),
        signal: controller.signal,
      },
    );
    if (!response.ok)
      throw new Error("API method " + method + ": HTTP " + response.status);
    const body = await response.json();
    if (controller.signal.aborted) throw new Error("API namespace disposed");
    return body.result;
  } finally {
    for (const signal of signals) signal.removeEventListener("abort", stop);
  }
}

type Tree = Record<string, unknown>;
function build(provider: Provider, caller: AbortSignal, api: ExtensionAPI) {
  const root: Tree = Object.create(null);
  const groups = [root];
  for (const [path, binding] of Object.entries(provider.bindings)) {
    const keys = parts(path);
    const leaf = keys.pop()!;
    let group = root;
    for (const key of keys) {
      if (!group[key]) {
        group[key] = Object.create(null);
        groups.push(group[key] as Tree);
      }
      if (typeof group[key] !== "object")
        throw new Error("Conflicting API paths: " + path);
      group = group[key] as Tree;
    }
    if (leaf in group) throw new Error("Conflicting API paths: " + path);
    const alias =
      binding.alias === undefined ? undefined : sdkMethod(api, binding.alias);
    group[leaf] = (...args: unknown[]) => {
      if (provider.signal.aborted || caller.aborted)
        throw new Error("API namespace disposed");
      return alias
        ? alias(...args)
        : invoke(provider, caller, binding.wasm!, args);
    };
  }
  groups.forEach(Object.freeze);
  return root;
}

export class NamespaceRegistry {
  private providers = new Map<string, Provider>();
  private waiting = new Set<() => void>();

  bind(
    entry: ExtensionEntry,
    signal: AbortSignal,
    sdk: () => ExtensionAPI,
  ): NamespaceAPI {
    const check = () => {
      if (![4, 5].includes(entry.api))
        throw new Error("Namespaces require API 4");
      if (signal.aborted) throw new Error("Extension disposed");
    };
    const get = <T extends object>(
      name: string,
      pin: Pin = {},
    ): T | undefined => {
      check();
      namespace(name);
      const provider = this.providers.get(name);
      if (!provider) return;
      if (
        (pin.owner !== undefined && pin.owner !== provider.owner) ||
        (pin.sha256 !== undefined && pin.sha256 !== provider.sha256)
      )
        throw new Error("Unexpected API provider: " + name);
      return build(provider, signal, sdk()) as T;
    };
    return {
      get,
      list: () => {
        check();
        return Array.from(this.providers, ([name, p]) => ({
          name,
          owner: p.owner,
          sha256: p.sha256,
          methods: Object.keys(p.bindings),
        }));
      },
      register: <const B extends Bindings>(name: string, bindings: B) => {
        check();
        namespace(name);
        const rows = Object.entries(bindings);
        if (!rows.length || rows.length > 128)
          throw new Error("Expected 1-128 API methods");
        const copy: Record<string, NamespaceBinding> = Object.create(null);
        for (const [key, row] of rows) {
          const { alias, wasm } = row;
          if (typeof alias === "string" && wasm === undefined)
            copy[key] = { alias };
          else if (
            typeof wasm === "string" &&
            alias === undefined &&
            entry.permissions?.includes("api.publish") &&
            entry.contributes?.api_methods?.some((m) => m.name === wasm)
          )
            copy[key] = { wasm };
          else
            throw new Error("Invalid alias or unpublished WASM method: " + key);
        }
        const lifetime = new AbortController();
        const provider = {
          owner: entry.id,
          sha256: entry.sha256,
          bindings: copy,
          signal: lifetime.signal,
        };
        const api = build(provider, signal, sdk()) as NamespaceOf<B>;
        check();
        if (this.providers.has(name))
          throw new Error("Duplicate namespace: " + name);
        this.providers.set(name, provider);
        const remove = () => {
          if (this.providers.get(name) !== provider) return;
          this.providers.delete(name);
          signal.removeEventListener("abort", remove);
          lifetime.abort();
        };
        signal.addEventListener("abort", remove, { once: true });
        for (const notify of this.waiting) notify();
        return { api, remove };
      },
      waitFor: <T extends object>(
        name: string,
        options: Pin & { timeoutMs?: number } = {},
      ) =>
        new Promise<T>((resolve, reject) => {
          const { timeoutMs = 3000, ...pin } = options;
          if (!Number.isFinite(timeoutMs) || timeoutMs < 1 || timeoutMs > 60000)
            throw new Error("Invalid namespace timeout");
          const cleanup = () => {
            clearTimeout(timer);
            this.waiting.delete(probe);
            signal.removeEventListener("abort", probe);
          };
          const probe = () => {
            try {
              const result = get<T>(name, pin);
              if (!result) return;
              cleanup();
              resolve(result);
            } catch (error) {
              cleanup();
              reject(error);
            }
          };
          const timer = setTimeout(() => {
            cleanup();
            reject(new Error("Timed out waiting for namespace: " + name));
          }, timeoutMs);
          this.waiting.add(probe);
          signal.addEventListener("abort", probe, { once: true });
          probe();
        }),
    };
  }
}
