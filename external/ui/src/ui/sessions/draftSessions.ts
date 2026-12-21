import { envStorageSuffix } from "../env/remoteEnv";
import type { SessionRow } from "./types";
import { t } from "../i18n/i18n";

const STORAGE_KEY = "coddy_draft_sessions_v1";
function storageKey() {
  const env = envStorageSuffix();
  return env === "local" ? STORAGE_KEY : `${STORAGE_KEY}:${env}`;
}

const DRAFT_ID_PREFIX = "draft_";

export type ClientDraftSession = {
  localId: string;
  draftText: string;
  cwd?: string;
  workspaceTab?: string;
  files?: File[];
  updatedAt: string;
};

export function isClientDraftSessionId(id: string): boolean {
  return id.trim().startsWith(DRAFT_ID_PREFIX);
}

export function randomSessionHex(bytes: number): string {
  return [...crypto.getRandomValues(new Uint8Array(bytes))]
    .map((byte) => byte.toString(16).padStart(2, "0"))
    .join("");
}

export function newClientDraftId(): string {
  return `${DRAFT_ID_PREFIX}${randomSessionHex(8)}`;
}

export function draftSessionTitle(draftText: string): string {
  const first = draftText.trim().split(/\r?\n/)[0]?.trim() || "";
  const preview = first.slice(0, 48);
  if (!preview) {
    return t("sessions.draftEmpty");
  }
  return t("sessions.draftPrefix", { title: preview });
}

export function readClientDraftSessions(): ClientDraftSession[] {
  try {
    const raw = localStorage.getItem(storageKey());
    if (!raw) return [];
    const parsed = JSON.parse(raw) as unknown;
    if (!Array.isArray(parsed)) return [];
    const out: ClientDraftSession[] = [];
    for (const row of parsed) {
      if (!row || typeof row !== "object") continue;
      const r = row as Record<string, unknown>;
      const localId = typeof r.localId === "string" ? r.localId.trim() : "";
      const draftText = typeof r.draftText === "string" ? r.draftText : "";
      const updatedAt = typeof r.updatedAt === "string" ? r.updatedAt : "";
      if (!localId || !isClientDraftSessionId(localId)) continue;
      out.push({
        localId,
        draftText,
        ...(typeof r.workspaceTab === "string"
          ? { workspaceTab: r.workspaceTab }
          : {}),
        ...(typeof r.cwd === "string" ? { cwd: r.cwd.trim() } : {}),
        updatedAt: updatedAt || new Date().toISOString(),
      });
    }
    return out.sort((a, b) => b.updatedAt.localeCompare(a.updatedAt));
  } catch {
    return [];
  }
}

export function writeClientDraftSessions(rows: ClientDraftSession[]): void {
  try {
    // Files live only in this tab. An attachment-only row would reopen empty.
    const stored = rows.filter((row) => row.draftText.trim());
    localStorage.setItem(
      storageKey(),
      JSON.stringify(stored, [
        "localId",
        "draftText",
        "updatedAt",
        "cwd",
        "workspaceTab",
      ]),
    );
  } catch {
    // ignore quota
  }
}

// Update only this id on disk: a different tab may have saved another draft.
// Keep the tab's own rows in memory even if storage is unavailable or full.
export function upsertClientDraftSession(
  draft: ClientDraftSession,
  held?: ClientDraftSession[],
): ClientDraftSession[] {
  const update = (rows: ClientDraftSession[]) => [
    draft,
    ...rows.filter((r) => r.localId !== draft.localId),
  ];
  const stored = update(readClientDraftSessions());
  writeClientDraftSessions(stored);
  return held ? update(held) : stored;
}

export function removeClientDraftSession(
  localId: string,
  held?: ClientDraftSession[],
): ClientDraftSession[] {
  const keep = (row: ClientDraftSession) => row.localId !== localId;
  const stored = readClientDraftSessions().filter(keep);
  writeClientDraftSessions(stored);
  return held ? held.filter(keep) : stored;
}

export function mergeSessionsWithDrafts(
  serverRows: SessionRow[],
  drafts: ClientDraftSession[],
): SessionRow[] {
  const serverIds = new Set(serverRows.map((s) => s.id));
  const draftRows: SessionRow[] = drafts
    .filter((d) => !serverIds.has(d.localId))
    .map((d) => ({
      id: d.localId,
      title: draftSessionTitle(d.draftText || d.files?.[0]?.name || ""),
      ...(d.workspaceTab ? { workspaceTab: d.workspaceTab } : {}),
      ...(d.cwd ? { cwd: d.cwd } : {}),
      updatedAt: d.updatedAt,
    }));
  return [...draftRows, ...serverRows];
}
