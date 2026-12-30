export type ArchiveSummary = {
  id: string;
  title: string;
  tags?: string[];
  cwd: string;
  model: string;
  createdAt: string;
  updatedAt: string;
  files: number;
  bytes: number;
  excluded?: string[];
  dependencies?: string[];
  modelAvailable?: boolean;
};

export type ArchiveRequest = (
  path: string,
  init?: RequestInit,
) => Promise<Response>;
type Transfer =
  | { kind: "export"; id: string }
  | {
      kind: "import";
      file: File;
      cwd?: string;
      projectId?: string;
      model?: string;
    };

export function archiveRequest(
  request: ArchiveRequest,
  transfer: Transfer,
  preview: boolean,
  signal: AbortSignal,
) {
  const query = new URLSearchParams();
  if (preview) query.set("preview", "1");
  if (!preview && transfer.kind === "import") {
    if (transfer.cwd) query.set("cwd", transfer.cwd);
    if (transfer.projectId) query.set("projectId", transfer.projectId);
    if (transfer.model) query.set("model", transfer.model);
  }
  const path =
    transfer.kind === "import"
      ? "import"
      : `${encodeURIComponent(transfer.id)}/export`;
  const search = query.toString();
  return request(
    `/coddy/sessions/${path}${search ? `?${search}` : ""}`,
    transfer.kind === "import"
      ? {
          method: "POST",
          headers: { "Content-Type": "application/zip" },
          body: transfer.file,
          signal,
        }
      : { signal },
  );
}

export function archiveFilename(
  disposition: string | null,
  fallback: string,
): string {
  const encoded = /filename\*=UTF-8''([^;]+)/i.exec(disposition ?? "")?.[1];
  const filename = /filename="([^"]+)"|filename=([^;]+)/i.exec(
    disposition ?? "",
  );
  if (encoded) {
    try {
      return decodeURIComponent(encoded).replace(/[\\/\x00-\x1f]/g, "_");
    } catch {
      /* use the plain filename */
    }
  }
  return (filename?.[1] ?? filename?.[2] ?? fallback)
    .trim()
    .replace(/[\\/\x00-\x1f]/g, "_");
}
