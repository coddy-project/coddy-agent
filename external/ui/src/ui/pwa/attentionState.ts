/**
 * Shared attention kinds and page-attention state imported by both
 * notifications.ts and notificationSounds.ts without a circular dependency.
 */

export const ATTENTION_KINDS = [
  "turn_finished",
  "turn_failed",
  "permission",
  "question",
  "subagent_permission",
] as const;

export type AttentionKind = (typeof ATTENTION_KINDS)[number];

export function isAttentionKind(value: unknown): value is AttentionKind {
  return (
    typeof value === "string" &&
    (ATTENTION_KINDS as readonly string[]).includes(value)
  );
}

/** pageHasAttention: the person is looking at this page right now. */
export function pageHasAttention(): boolean {
  if (typeof document === "undefined") {
    return false;
  }
  return document.visibilityState === "visible" && document.hasFocus();
}
