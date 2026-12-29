import { productOfInfo, type Product } from "../product";

export const LATEST_EXTENSION_API = 5;

export function supportsExtensionAPI(api: number): boolean {
  return Number.isInteger(api) && api >= 1 && api <= LATEST_EXTENSION_API;
}

// The ZIP endpoint reports the server's own limit, which can differ from
// the web client's when connected to a remote environment.
export function unsupportedAPIFromError(message: string) {
  const match =
    /^invalid extension: extension api (\d+) is not supported; this Coddy supports api 1 to (\d+)$/.exec(
      message,
    );
  return match ? { requested: match[1]!, max: match[2]! } : null;
}

export const EXTENSION_FEATURES = Object.freeze([
  "views.wasm.v1",
  "views.draw.v1",
  "views.virtuallist.v1",
  "changes.steps.v1",
  "api.namespaces.v1",
  "ui.slots.v1",
  "ui.navigation.v1",
  "workspace.api",
  "composer.submit",
  "context.policy.v1",
  "ide.editor",
  "hooks.run",
  "permissions.decide",
  "tools.execute",
  "ui.pages",
  "dashboard.toolbar",
  "composer.controls",
  "composer.reset",
  "settings.fields",
  "settings.blocks",
  "settings.rename.row",
  "stream.raw",
  "stream.text",
  "sessions.normalized",
  "providers.read",
  "providers.upsert",
  "providers.register.v1",
  "onboarding.providers.v1",
  "config.write",
  "theme.tokens",
  "theme.color",
  "experimental.alter",
  "hooks.invoke",
  "network.proxy",
] as const);

export type ExtensionHostInfo = Readonly<{
  product?: Product;
  sdk_version: 1;
  coddy_version: string;
  features: readonly string[];
}>;

export type ExtensionCompatibilityDeclaration = Readonly<{
  required_features?: readonly string[];
  engines?: Readonly<{ coddy?: string }>;
}>;

export async function fetchExtensionHostInfo(
  request: (input: string, init?: RequestInit) => Promise<Response> = fetch,
): Promise<ExtensionHostInfo> {
  const response = await request("/coddy/info");
  if (!response.ok)
    throw new Error(`Host compatibility: HTTP ${response.status}`);
  const body = (await response.json()) as {
    version?: unknown;
    extension_features?: unknown;
  };
  if (typeof body.version !== "string" || !body.version.trim()) {
    throw new Error("Host compatibility: the server reported no version");
  }
  const serverFeatures = Array.isArray(body.extension_features)
    ? body.extension_features.filter(
        (feature): feature is string => typeof feature === "string",
      )
    : [];
  const product = productOfInfo(body);
  return Object.freeze({
    ...(product ? { product } : {}),
    sdk_version: 1 as const,
    coddy_version: body.version,
    features: Object.freeze([
      ...new Set([...EXTENSION_FEATURES, ...serverFeatures]),
    ]),
  });
}

export function validateExtensionCompatibility(
  declaration: ExtensionCompatibilityDeclaration,
  host: ExtensionHostInfo,
): void {
  const missing = (declaration.required_features ?? []).filter(
    (feature) => !host.features.includes(feature),
  );
  if (missing.length) {
    throw new Error(
      `Host lacks required extension features: ${missing.join(", ")}`,
    );
  }
  const range = declaration.engines?.coddy;
  if (range !== undefined && !versionInRange(host.coddy_version, range)) {
    throw new Error(
      `Extension requires Coddy ${range}; this host is ${host.coddy_version}`,
    );
  }
}

export function versionInRange(version: string, range: string): boolean {
  const terms = range.trim().split(/\s+/).filter(Boolean);
  if (!terms.length) throw new Error("Invalid engines.coddy range");
  for (const term of terms) {
    const match = /^(>=|<=|>|<|=)?(v?\d+\.\d+\.\d+(?:-[0-9A-Za-z.-]+)?)$/.exec(
      term,
    );
    if (!match) throw new Error(`Invalid engines.coddy range: ${range}`);
    const operator = match[1] ?? "=";
    const comparison = compareVersions(version, match[2]!);
    if (
      (operator === ">=" && comparison < 0) ||
      (operator === "<=" && comparison > 0) ||
      (operator === ">" && comparison <= 0) ||
      (operator === "<" && comparison >= 0) ||
      (operator === "=" && comparison !== 0)
    ) {
      return false;
    }
  }
  return true;
}

export function compareVersions(left: string, right: string): number {
  const a = parseVersion(left);
  const b = parseVersion(right);
  for (let i = 0; i < 3; i++) {
    if (a.core[i] !== b.core[i]) return a.core[i]! < b.core[i]! ? -1 : 1;
  }
  if (a.pre === b.pre) return 0;
  if (!a.pre) return 1;
  if (!b.pre) return -1;
  const aa = a.pre.split(".");
  const bb = b.pre.split(".");
  for (let i = 0; i < Math.max(aa.length, bb.length); i++) {
    if (aa[i] === undefined) return -1;
    if (bb[i] === undefined) return 1;
    if (aa[i] === bb[i]) continue;
    const an = /^\d+$/.test(aa[i]!);
    const bn = /^\d+$/.test(bb[i]!);
    if (an && bn) return Number(aa[i]) < Number(bb[i]) ? -1 : 1;
    if (an !== bn) return an ? -1 : 1;
    return aa[i]! < bb[i]! ? -1 : 1;
  }
  return 0;
}

function parseVersion(value: string) {
  const match =
    /^v?(\d+)\.(\d+)\.(\d+)(?:-([0-9A-Za-z.-]+))?(?:\+[0-9A-Za-z.-]+)?$/.exec(
      value.trim(),
    );
  if (!match) throw new Error(`Invalid Coddy version: ${value}`);
  return {
    core: [Number(match[1]), Number(match[2]), Number(match[3])],
    pre: match[4] ?? "",
  };
}
