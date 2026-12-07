export type MessagePatch = {
  op: "append" | "replace" | "clear";
  start?: number;
  end?: number;
  text?: string;
};

function replaceUnicodeRange(
  content: string,
  start: number,
  end: number,
  text: string,
): string {
  const chars = Array.from(content);
  if (end > chars.length)
    throw new Error("replace patch is outside the message");
  return chars.slice(0, start).join("") + text + chars.slice(end).join("");
}

export function applyMessagePatches(
  content: string,
  patches: readonly MessagePatch[],
): string {
  let current = content;
  for (const patch of patches) {
    const text = patch.text ?? "";
    switch (patch.op) {
      case "append":
        if (patch.start !== undefined || patch.end !== undefined)
          throw new Error("append patch cannot carry a range");
        current += text;
        break;
      case "clear":
        if (patch.start !== undefined || patch.end !== undefined)
          throw new Error("clear patch cannot carry a range");
        current = "";
        break;
      case "replace": {
        if (
          !Number.isInteger(patch.start) ||
          !Number.isInteger(patch.end) ||
          patch.start! < 0 ||
          patch.end! < patch.start!
        )
          throw new Error("replace patch is outside the message");
        current = replaceUnicodeRange(current, patch.start!, patch.end!, text);
        break;
      }
    }
  }
  return current;
}
