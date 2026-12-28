import type { ExtensionEntry } from "./runtime";

type Owner = Pick<ExtensionEntry, "id" | "sha256" | "permissions" | "api">;
export type CatalogOptions = {
  strategy: "lazy" | "eager";
  alwaysInclude?: readonly string[];
  discoveryTool?: "tool_search";
};
export type ToolPresentation = {
  description?: string;
  compactSchema?: boolean;
};
export type PromptProfile = {
  id: string;
  system: string;
  inherit?: boolean;
  includeSkills?: boolean;
  includeToolInstructions?: boolean;
};
type Policy = {
  id: string;
  sha256: string;
  allowOnly?: string[];
  catalog?: CatalogOptions;
  descriptions?: Record<string, ToolPresentation>;
  profile?: PromptProfile;
};
type Registration = {
  owner: Owner;
  signal: AbortSignal;
  catalog: Map<string, CatalogOptions>;
  descriptions: Map<string, ToolPresentation>;
  profiles: Map<string, PromptProfile>;
};
const live = new Map<Owner, Registration>();
function manage(owner: Owner, signal: AbortSignal) {
  signal.throwIfAborted();
  if (
    ![4, 5].includes(owner.api) ||
    !owner.permissions?.includes("context.manage")
  )
    throw new Error("Requires API 4 or 5 and context.manage");
}
function copyCatalog(value: CatalogOptions) {
  return {
    ...value,
    ...(value.alwaysInclude ? { alwaysInclude: [...value.alwaysInclude] } : {}),
  };
}
function register<T extends object>(
  map: Map<string, T>,
  key: string,
  value: T,
) {
  map.set(key, value);
  return {
    remove: () => {
      if (map.get(key) === value) map.delete(key);
    },
  };
}
export function contextPolicyAPI(
  owner: Owner,
  signal: AbortSignal,
  current: () => string | null,
) {
  const registration = () => {
    manage(owner, signal);
    let r = live.get(owner);
    if (!r) {
      r = {
        owner,
        signal,
        catalog: new Map(),
        descriptions: new Map(),
        profiles: new Map(),
      };
      live.set(owner, r);
      signal.addEventListener("abort", () => live.delete(owner), {
        once: true,
      });
    }
    return r;
  };
  async function stats(sessionId?: string) {
    signal.throwIfAborted();
    if (
      ![4, 5].includes(owner.api) ||
      !owner.permissions?.includes("sessions.read")
    )
      throw new Error("Requires API 4 or 5 and sessions.read");
    const id = sessionId ?? current();
    if (!id) return null;
    const res = await fetch(
      "/coddy/sessions/" + encodeURIComponent(id) + "/stats",
      { signal },
    );
    if (!res.ok) throw new Error("Session stats: HTTP " + res.status);
    const data = (await res.json()) as {
      stats?: {
        contextBreakdown?: {
          systemPrompt: number;
          toolDefinitions: number;
          rules: number;
          skills: number;
          mcp: number;
          subagents: number;
          conversation: number;
          estimatedTotal: number;
          windowUsage?: number;
          providerInputTokens?: number;
        };
        tokenUsageTotal?: {
          inputTokens: number;
          outputTokens: number;
          cachedInputTokens?: number;
          totalTokens: number;
        };
      } | null;
      contextWindow?: { model: string; tokens: number };
    };
    signal.throwIfAborted();
    return data;
  }
  return {
    tools: {
      configureCatalog(options: CatalogOptions) {
        return register(
          registration().catalog,
          "catalog",
          copyCatalog(options),
        );
      },
      describe(name: string, options: ToolPresentation) {
        return register(registration().descriptions, name, { ...options });
      },
      async estimateTokens(sessionId?: string) {
        const b = (await stats(sessionId))?.stats?.contextBreakdown;
        return b ? b.toolDefinitions + b.mcp : null;
      },
    },
    prompts: {
      registerProfile(profile: PromptProfile) {
        return register(registration().profiles, profile.id, { ...profile });
      },
    },
    context: {
      async breakdown(sessionId?: string) {
        const data = await stats(sessionId);
        const b = data?.stats?.contextBreakdown;
        return b ? { ...b, contextWindow: data?.contextWindow } : null;
      },
      async cacheStats(sessionId?: string) {
        return (await stats(sessionId))?.stats?.tokenUsageTotal ?? null;
      },
      // Mirrors session.EstimateContextTokens, not a provider tokenizer.
      async estimate(text: string) {
        signal.throwIfAborted();
        if (![4, 5].includes(owner.api)) throw new Error("Requires API 4 or 5");
        let ascii = 0,
          other = 0;
        for (const c of text)
          if (c.charCodeAt(0) < 128) ascii++;
          else other++;
        return Math.ceil(ascii / 3) + other;
      },
    },
  };
}

export function snapshotPolicies() {
  const rows = new Map<Owner, Policy>();
  const row = (owner: Owner) => {
    let p = rows.get(owner);
    if (!p) {
      p = { id: owner.id, sha256: owner.sha256 };
      rows.set(owner, p);
    }
    return p;
  };
  const profiles = new Map<Owner, Map<string, PromptProfile>>();
  const registrations = [...live];
  for (const [owner, r] of registrations) {
    const catalog = r.catalog.get("catalog");
    if (catalog) row(owner).catalog = copyCatalog(catalog);
    if (r.descriptions.size)
      row(owner).descriptions = Object.fromEntries(r.descriptions);
    if (r.profiles.size) profiles.set(owner, new Map(r.profiles));
  }
  return {
    hasPolicies: rows.size > 0,
    bind(owner: Owner, signal: AbortSignal) {
      function allowOnly(names: readonly string[]) {
        manage(owner, signal);
        const p = row(owner);
        p.allowOnly = p.allowOnly?.filter((name) => names.includes(name)) ?? [
          ...new Set(names),
        ];
      }
      return {
        tools: {
          allowOnly,
          disableAll: () => allowOnly([]),
          configureCatalog(options: CatalogOptions) {
            manage(owner, signal);
            row(owner).catalog = copyCatalog(options);
          },
        },
        setPromptProfile(id: string) {
          manage(owner, signal);
          const profile = profiles.get(owner)?.get(id);
          if (!profile) throw new Error("Unknown prompt profile: " + id);
          row(owner).profile = profile;
        },
      };
    },
    finish() {
      for (const [owner, r] of registrations)
        if (rows.has(owner)) r.signal.throwIfAborted();
      return Array.from(rows.values(), (p) => ({ ...p }));
    },
  };
}
