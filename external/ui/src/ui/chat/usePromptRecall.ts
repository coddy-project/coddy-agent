import { useLayoutEffect, useRef } from "react";
import { stripCoddyAttachmentsForPromptRecall } from "../skills/stripCoddyAttachments";
import type { TranscriptItem } from "./types";

const STOP_HOOK_PREFIX = "[Stop hook] ";

// Transcript rows are immutable. Let their cached text go with the page.
const recalled = new WeakMap<TranscriptItem, string | null>();

function recallableText(item: TranscriptItem): string | null {
  if (item.type !== "user_message" || item.optimistic) return null;
  if (item.content.startsWith(STOP_HOOK_PREFIX)) return null;
  const cached = recalled.get(item);
  if (cached !== undefined) return cached;
  const text = stripCoddyAttachmentsForPromptRecall(item.content);
  const result = text.trim() ? text : null;
  recalled.set(item, result);
  return result;
}

/** A row id survives page prepends and distinguishes consecutive identical prompts. */
export function usePromptRecall({
  sessionId,
  transcriptGeneration,
  sessionLoading,
  sessionFadingOut,
  editingUserMsgIdx,
  draft,
  items,
  userMsgIndexBase = 0,
  olderTranscriptLoad,
  onLoadOlderTranscript,
}: {
  sessionId: string;
  transcriptGeneration?: number;
  sessionLoading?: boolean;
  sessionFadingOut?: boolean;
  editingUserMsgIdx?: number | null;
  draft: string;
  items: readonly TranscriptItem[];
  userMsgIndexBase?: number;
  olderTranscriptLoad?: "idle" | "loading" | "error";
  onLoadOlderTranscript?: () => void;
}) {
  const cursor = useRef<{ id: string; index: number; text: string } | null>(
    null,
  );
  const disabled =
    !sessionId ||
    sessionLoading ||
    sessionFadingOut ||
    editingUserMsgIdx != null;
  function reset() {
    cursor.current = null;
  }
  function isRecalling() {
    return cursor.current !== null;
  }
  useLayoutEffect(reset, [sessionId, transcriptGeneration, disabled]);
  useLayoutEffect(() => {
    if (cursor.current?.text !== draft) cursor.current = null;
  }, [draft]);

  // null leaves the key to the editor. At the oldest row keep the caret in place.
  function step(direction: -1 | 1, repeat = false): string | null {
    const current = cursor.current;
    if (disabled || (!current && (draft !== "" || direction === 1)))
      return null;
    let start = items.length;
    if (current) {
      start = current.index;
      if (items[start]?.id !== current.id) {
        start = items.findIndex((item) => item.id === current.id);
      }
      if (start < 0 || recallableText(items[start]!) !== current.text) {
        reset();
        return null;
      }
      current.index = start;
    }
    for (
      let i = start + direction;
      i >= 0 && i < items.length;
      i += direction
    ) {
      const item = items[i]!;
      const text = recallableText(item);
      if (text === null) continue;
      cursor.current = { id: item.id, index: i, text };
      return text;
    }
    if (direction === 1) {
      reset();
      return "";
    }
    // A later keypress reads the new page. Never replace a draft from a load callback.
    if (
      userMsgIndexBase > 0 &&
      olderTranscriptLoad !== "loading" &&
      !(repeat && olderTranscriptLoad === "error")
    )
      onLoadOlderTranscript?.();
    return current ? draft : null;
  }
  return { step, reset, isRecalling };
}
