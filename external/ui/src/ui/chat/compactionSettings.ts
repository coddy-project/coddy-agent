/**
 * The chat's auto-compaction default when the server names no threshold.
 * Explicit values (80 included) always win over it; this is only the
 * fallback of a missing or out-of-range `threshold_percent`.
 */
export const DEFAULT_COMPACT_THRESHOLD_PERCENT = 95;

export type CompactionSettings = {
  enabled: boolean;
  autoEnabled: boolean;
  threshold: number;
};

/**
 * Reads the compaction block of GET /coddy/config the way the server does:
 * the master switch gates the automatic trigger too, so `enable: false`
 * turns auto-compaction off however `auto_enable` is set. (Manual
 * compaction being unavailable in an archive or a subagent transcript is a
 * different flag and stays out of this.)
 */
export function compactionSettingsFromConfig(
  compaction: Record<string, unknown> | undefined,
): CompactionSettings {
  const enabled = compaction?.enable !== false;
  const autoEnabled = enabled && compaction?.auto_enable !== false;
  const threshold = Number(compaction?.threshold_percent);
  return {
    enabled,
    autoEnabled,
    threshold:
      threshold >= 1 && threshold <= 100
        ? threshold
        : DEFAULT_COMPACT_THRESHOLD_PERCENT,
  };
}
