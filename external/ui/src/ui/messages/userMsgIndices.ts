import { isInterruptedTurnItemId } from "../chat/transcriptItemIds";
import type { TranscriptItem } from "../chat/types";

/**
 * userMsgIndices maps every user message to the 0-based index the server
 * knows it by. Wakes, goal turns and interruption notices count as turns of their own
 * (the server stores a user-role message for each), so a message typed after
 * one keeps the index an edit or a rewind names it with; none gets an
 * index itself, since none is a prompt anybody could edit. `base`
 * is the number of prompts before `items[0]` when the list holds only the end
 * of a long history (its window's `turnsBefore`).
 */
export function userMsgIndices(
  items: TranscriptItem[],
  base = 0,
): Map<string, number> {
  const m = new Map<string, number>();
  let idx = base;
  for (const it of items) {
    if (it.type === "user_message") {
      m.set(it.id, idx++);
    } else if (
      it.type === "background_wake" ||
      it.type === "goal_turn" ||
      (it.type === "system_notice" && isInterruptedTurnItemId(it.id))
    ) {
      idx++;
    }
  }
  return m;
}
