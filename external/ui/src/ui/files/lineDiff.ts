/**
 * Bounded line diff for the file editor's changed-line markers: the set of
 * line indexes (0-based) of `current` that do not come unchanged from
 * `baseline` - inserted or edited lines. A deletion has no line of its own
 * left to paint, so it marks the surviving line at the deletion point (the
 * last surviving line when the deletion is at the end).
 *
 * The exact pass is a longest-common-subsequence backtrack over the middle
 * that remains once the common prefix and suffix are trimmed, and it runs
 * only while the grid it would allocate stays under a cell budget: past it
 * (a rewrite of a long file) the comparison falls back to index-wise, which
 * is exact for in-place edits and merely wider for insertions, which can under-mark when shifted lines happen to match by index.
 */

/** Cells of the LCS grid the exact pass may allocate (4 bytes each). */
export const LINE_DIFF_CELL_BUDGET = 4_000_000;

function linesOf(text: string): string[] {
  return text === "" ? [""] : text.split("\n");
}

/**
 * Compares the lines of `baseline` and `current` (canonical LF text) and
 * returns the indexes of the lines of `current` that are new or edited.
 */
export function changedLineIndexes(
  baseline: string,
  current: string,
  cellBudget = LINE_DIFF_CELL_BUDGET,
): Set<number> {
  const a = linesOf(baseline);
  const b = linesOf(current);
  const changed = new Set<number>();

  // Common prefix and suffix drop out of the expensive middle unchanged.
  let lo = 0;
  while (lo < a.length && lo < b.length && a[lo] === b[lo]) lo++;
  let hiA = a.length;
  let hiB = b.length;
  while (hiA > lo && hiB > lo && a[hiA - 1] === b[hiB - 1]) {
    hiA--;
    hiB--;
  }

  const midA = a.slice(lo, hiA);
  const midB = b.slice(lo, hiB);
  const markDeletion = (currentIndex: number) => {
    if (b.length === 0) return;
    changed.add(Math.max(0, Math.min(currentIndex, b.length - 1)));
  };
  if (midB.length === 0) {
    if (midA.length > 0) markDeletion(lo);
    return changed;
  }
  if (midA.length === 0) {
    for (let i = 0; i < midB.length; i++) changed.add(lo + i);
    return changed;
  }

  const cells = (midA.length + 1) * (midB.length + 1);
  if (cells > cellBudget) {
    // Over budget: index-wise comparison of the middle. An inserted line
    // shifts everything after it into "changed", which can over-mark or under-mark; the common prefix and suffix stay exact either way.
    const n = Math.max(midA.length, midB.length);
    for (let i = 0; i < n; i++) {
      if (i >= midB.length) break;
      if (i >= midA.length || midA[i] !== midB[i]) changed.add(lo + i);
    }
    if (midA.length > midB.length) markDeletion(lo + midB.length);
    return changed;
  }

  // Full LCS table over the trimmed middle, Uint32 rows. Backtracking
  // collects the unchanged pairs; the gaps between them are the edited
  // hunks. Every unmatched current line in a hunk is marked. A hunk made
  // only of deletions has no current line to mark, so its deletion point
  // carries the mark; a hunk that already has an inserted or edited line
  // needs no extra deletion mark.
  const width = midB.length + 1;
  const table = new Uint32Array((midA.length + 1) * width);
  for (let i = 1; i <= midA.length; i++) {
    const row = i * width;
    const prev = (i - 1) * width;
    for (let j = 1; j <= midB.length; j++) {
      table[row + j] =
        midA[i - 1] === midB[j - 1]
          ? (table[prev + j - 1] ?? 0) + 1
          : Math.max(table[prev + j] ?? 0, table[row + j - 1] ?? 0);
    }
  }
  const matches: [number, number][] = [];
  let i = midA.length;
  let j = midB.length;
  while (i > 0 && j > 0) {
    if (midA[i - 1] === midB[j - 1]) {
      matches.push([i - 1, j - 1]);
      i--;
      j--;
    } else if (
      (table[(i - 1) * width + j] ?? 0) >= (table[i * width + j - 1] ?? 0)
    ) {
      i--;
    } else {
      j--;
    }
  }
  matches.reverse();
  let prevA = -1;
  let prevB = -1;
  const gaps: [number, number][] = [...matches, [midA.length, midB.length]];
  for (const [nextA, nextB] of gaps) {
    const removed = nextA - prevA - 1;
    const inserted = nextB - prevB - 1;
    for (let line = prevB + 1; line < nextB; line++) {
      changed.add(lo + line);
    }
    if (removed > 0 && inserted === 0) markDeletion(lo + nextB);
    prevA = nextA;
    prevB = nextB;
  }
  return changed;
}
