export type MessagePatch = {
  op: "append" | "replace" | "clear";
  start?: number;
  end?: number;
  text?: string;
};

export function applyMessagePatches(
  content: string,
  patches: readonly MessagePatch[],
): string {
  let current = Array.from(content);
  for (const patch of patches) {
    const text = Array.from(patch.text ?? "");
    switch (patch.op) {
      case "append":
        if (patch.start !== undefined || patch.end !== undefined)
          throw new Error("append patch cannot carry a range");
        current.push(...text);
        break;
      case "clear":
        if (patch.start !== undefined || patch.end !== undefined)
          throw new Error("clear patch cannot carry a range");
        current = [];
        break;
      case "replace": {
        if (
          !Number.isInteger(patch.start) ||
          !Number.isInteger(patch.end) ||
          patch.start! < 0 ||
          patch.end! < patch.start! ||
          patch.end! > current.length
        )
          throw new Error("replace patch is outside the message");
        current.splice(patch.start!, patch.end! - patch.start!, ...text);
        break;
      }
    }
  }
  return current.join("");
}
