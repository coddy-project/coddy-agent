const internalOpen =
  /<(coddy_attachment|coddy_session_assets|coddy_ext_context)(?:[\s/>]|$)|\[Uploaded files saved to session assets \(read-only\):/i;
const internalToken =
  /<!\[CDATA\[|<(coddy_attachment|coddy_session_assets|coddy_ext_context)(?:[\s/>]|$)|<\/(coddy_attachment|coddy_session_assets|coddy_ext_context)\s*>/i;
const legacyEnd =
  "You can read these files directly or copy them to the workspace as needed.]";

function stripInternals(raw: string): string {
  let result = "";
  let text = raw;
  while (true) {
    const open = internalOpen.exec(text);
    if (!open) return result + text;
    result += text.slice(0, open.index) + " ";
    text = text.slice(open.index + open[0].length);
    if (!open[1]) {
      const end = text.indexOf(legacyEnd);
      if (end < 0) return result;
      text = text.slice(end + legacyEnd.length);
      continue;
    }
    const stack = [open[1].toLowerCase()];
    while (stack.length) {
      const token = internalToken.exec(text);
      if (!token) return result;
      text = text.slice(token.index + token[0].length);
      if (token[1]) stack.push(token[1].toLowerCase());
      else if (token[2]) {
        if (stack.pop() !== token[2].toLowerCase()) return result;
      } else {
        const end = text.indexOf("]]>");
        if (end < 0) return result;
        text = text.slice(end + 3);
      }
    }
  }
}

export function promptLabel(raw: string): string {
  const line = stripInternals(raw)
    .split("\n")
    .map((part) => part.trim())
    .find(Boolean);
  if (!line) return "";
  const chars = Array.from(line.slice(0, 322));
  return chars.length > 160 ? chars.slice(0, 159).join("") + "…" : line;
}
