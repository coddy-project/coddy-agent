/** The point past which a diff is too expensive to put into the DOM without
 *  the reader asking for it. The server caps a patch at 256 KiB, but even a
 *  capped JSON patch can hold tens of thousands of short lines. */
export const LARGE_DIFF_LINE_LIMIT = 1000;
export const LARGE_DIFF_PATCH_CHAR_LIMIT = 128 * 1024;

/** Whether a patch is too expensive to render without an explicit request.
 *  The character check comes first: the server writes a whole line before it
 *  applies its byte cap, so one minified line can be far larger than 256 KiB,
 *  and scanning it just to count newlines would itself scale with the input.
 *  Once either whole-file count is past the limit the exact patch line count
 *  is irrelevant. */
export function assessLargeDiff(patch: string, changedLines = 0): boolean {
  if (
    patch.length > LARGE_DIFF_PATCH_CHAR_LIMIT ||
    changedLines > LARGE_DIFF_LINE_LIMIT
  ) {
    return true;
  }
  if (!patch) {
    return false;
  }
  let lines = patch.endsWith("\n") ? 0 : 1;
  for (let index = 0; index < patch.length; index++) {
    if (patch.charCodeAt(index) === 10) {
      lines++;
      if (lines > LARGE_DIFF_LINE_LIMIT) {
        return true;
      }
    }
  }
  return false;
}
