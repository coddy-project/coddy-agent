import { configuredBackendIds } from "./llmModelSelection";

/** A GET /v1/models row the child-session ring may measure. */
export type ContextModelRow = {
  id: string;
  ownedBy?: string;
  maxContextTokens?: number;
};

/**
 * Window a child session's ring measures against.
 *
 * Null when `model` is not a configured backend (agent/plan/ask profiles do
 * not count): the ring is not drawn, and neither the alphabetically first
 * backend nor 128000 stands in. Otherwise the session's stats window when it
 * names this model, else that model's own `maxContextTokens`. A listed model
 * whose row names no window uses 128000, the same fallback the composer uses
 * for a model it does list.
 */
export function contextLimitForSessionModel(opts: {
  model: string | undefined;
  models: readonly ContextModelRow[];
  sessionWindow?: { model: string; tokens: number } | null;
}): number | null {
  const model = opts.model?.trim() ?? "";
  const backends = configuredBackendIds(opts.models);
  if (!model || !backends.includes(model)) {
    return null;
  }
  const live = opts.sessionWindow;
  if (live && live.model.trim() === model && live.tokens > 0) {
    return live.tokens;
  }
  const listed = opts.models.find(
    (row) => row.id.trim() === model,
  )?.maxContextTokens;
  return listed && listed > 0 ? listed : 128000;
}

/** Matches session stats / Composer contextBreakdown. */
export type ContextBreakdownLike = {
  systemPrompt?: number;
  toolDefinitions?: number;
  rules?: number;
  skills?: number;
  mcp?: number;
  subagents?: number;
  conversation?: number;
  estimatedTotal?: number;
  windowUsage?: number;
};

/** Estimated tokens occupying the model context window (not cumulative API usage). */
export function contextUsedTokens(
  breakdown: ContextBreakdownLike | null | undefined,
): number {
  if (!breakdown) {
    return 0;
  }
  if (
    typeof breakdown.windowUsage === "number" &&
    Number.isFinite(breakdown.windowUsage)
  ) {
    return Math.max(0, breakdown.windowUsage);
  }
  if (
    typeof breakdown.estimatedTotal === "number" &&
    breakdown.estimatedTotal > 0
  ) {
    return breakdown.estimatedTotal;
  }
  return (
    Math.max(0, breakdown.systemPrompt || 0) +
    Math.max(0, breakdown.toolDefinitions || 0) +
    Math.max(0, breakdown.rules || 0) +
    Math.max(0, breakdown.skills || 0) +
    Math.max(0, breakdown.mcp || 0) +
    Math.max(0, breakdown.subagents || 0) +
    Math.max(0, breakdown.conversation || 0)
  );
}

/** Percent of max context window filled (0–100). */
export function contextUsagePercent(
  maxContextTokens: number,
  breakdown: ContextBreakdownLike | null | undefined,
): number {
  if (!maxContextTokens || maxContextTokens <= 0) {
    return 0;
  }
  const used = contextUsedTokens(breakdown);
  if (used <= 0) {
    return 0;
  }
  return Math.min(100, Math.max(0, (used / maxContextTokens) * 100));
}

/** Applies an ACP usage_update immediately while detailed HTTP stats refresh. */
export function withContextUsedTokens(
  breakdown: ContextBreakdownLike | null | undefined,
  usedTokens: number,
): Required<ContextBreakdownLike> {
  const used = Math.max(0, Math.trunc(usedTokens));
  const current = {
    systemPrompt: Math.max(0, breakdown?.systemPrompt || 0),
    toolDefinitions: Math.max(0, breakdown?.toolDefinitions || 0),
    rules: Math.max(0, breakdown?.rules || 0),
    skills: Math.max(0, breakdown?.skills || 0),
    mcp: Math.max(0, breakdown?.mcp || 0),
    subagents: Math.max(0, breakdown?.subagents || 0),
  };
  return {
    ...current,
    conversation: Math.max(0, breakdown?.conversation || 0),
    estimatedTotal: Math.max(0, breakdown?.estimatedTotal || 0),
    windowUsage: used,
  };
}
