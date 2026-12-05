const maxBytesPerFile = 4 * 1024 * 1024;
const maxTotalBytes = 8 * 1024 * 1024;

// Keep in step with safeChildAttachmentName in the HTTP decoder.
function safeName(name: string): boolean {
  if (
    !name ||
    new TextEncoder().encode(name).length > 128 ||
    name.startsWith(".") ||
    name.endsWith(".") ||
    name.startsWith(" ") ||
    name.endsWith(" ") ||
    /[^\p{L}\p{M}\p{N}._ ()-]/u.test(name)
  )
    return false;
  const stem = name.split(".", 1)[0]?.trimEnd();
  return !/^(?:CON|PRN|AUX|NUL|(?:COM|LPT)[0-9¹²³])$/i.test(stem ?? "");
}

export function childAttachmentMime(file: File): string {
  if (file.type) return file.type.trim().toLowerCase();
  const ext = file.name.split(".").pop()?.toLowerCase();
  switch (ext) {
    case "svg":
      return "image/svg+xml";
    case "png":
      return "image/png";
    case "jpg":
    case "jpeg":
      return "image/jpeg";
    case "gif":
      return "image/gif";
    case "webp":
      return "image/webp";
    default:
      return "application/octet-stream";
  }
}

export function childAttachmentIsPicture(file: File): boolean {
  const mime = childAttachmentMime(file).split(";", 1)[0]?.trim();
  return !!mime?.startsWith("image/") && mime !== "image/svg+xml";
}

export function childAttachmentIssue(
  files: readonly File[],
  multimodal: boolean | undefined,
): { key: string; name?: string } | undefined {
  for (const file of files) {
    if (!safeName(file.name))
      return { key: "composer.childAttachmentName", name: file.name };
    if (!file.size)
      return { key: "composer.childAttachmentEmpty", name: file.name };
    if (!multimodal && childAttachmentIsPicture(file))
      return { key: "composer.childAttachmentVision", name: file.name };
  }
  if (
    files.length > 4 ||
    files.some((file) => file.size > maxBytesPerFile) ||
    files.reduce((total, file) => total + file.size, 0) > maxTotalBytes
  )
    return { key: "composer.childAttachmentLimit" };
}
