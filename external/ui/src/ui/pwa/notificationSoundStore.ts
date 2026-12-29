/**
 * Browser-local IndexedDB storage for custom notification sounds.
 * Each attention kind is keyed independently and holds an independent copy of the
 * validated audio bytes plus its sanitized display filename.
 */
import { ATTENTION_KINDS, type AttentionKind } from "./attentionState";

const DB_NAME = "coddy-ui-notification-sounds";
const DB_VERSION = 1;
const DB_STORE = "sounds";
const MAX_FILENAME_LENGTH = 80;

export const MAX_SOUND_BYTES = 1024 * 1024;
export const MAX_SOUND_DURATION_SEC = 10;

export type CustomSoundMeta = {
  readonly name: string;
  readonly durationSec: number;
};

export type StoredSoundRecord = {
  name: string;
  mimeType: string;
  bytes: ArrayBuffer;
  durationSec: number;
  updatedAt: number;
};

/** Keeps only a safe, bounded basename for plain-text display. */
export function sanitizeSoundFilename(raw: string, fallbackExt = ""): string {
  const leaf = raw.split(/[\\/]/).pop() ?? "";
  const cleaned = leaf
    .replace(/[\x00-\x1f\x7f]/g, "")
    .replace(/\s+/g, " ")
    .trim();
  if (!cleaned || cleaned === "." || cleaned === "..") {
    return fallbackExt ? `custom-sound${fallbackExt}` : "custom-sound";
  }
  if (cleaned.length <= MAX_FILENAME_LENGTH) {
    return cleaned;
  }
  const dot = cleaned.lastIndexOf(".");
  const ext = dot > 0 && cleaned.length - dot <= 8 ? cleaned.slice(dot) : "";
  const stemBudget = Math.max(1, MAX_FILENAME_LENGTH - ext.length - 1);
  return `${cleaned.slice(0, stemBudget).trimEnd()}…${ext}`;
}

function isStoredSoundRecord(value: unknown): value is StoredSoundRecord {
  if (!value || typeof value !== "object") return false;
  const candidate = value as Partial<StoredSoundRecord>;
  return (
    typeof candidate.name === "string" &&
    candidate.name.length > 0 &&
    typeof candidate.mimeType === "string" &&
    candidate.bytes instanceof ArrayBuffer &&
    candidate.bytes.byteLength > 0 &&
    candidate.bytes.byteLength <= MAX_SOUND_BYTES &&
    typeof candidate.durationSec === "number" &&
    Number.isFinite(candidate.durationSec) &&
    candidate.durationSec > 0 &&
    candidate.durationSec <= MAX_SOUND_DURATION_SEC
  );
}

function openDb(): Promise<IDBDatabase | null> {
  if (typeof indexedDB === "undefined") {
    return Promise.resolve(null);
  }
  return new Promise((resolve, reject) => {
    const req = indexedDB.open(DB_NAME, DB_VERSION);
    let failed = false;
    req.onupgradeneeded = () => {
      if (failed) {
        req.transaction?.abort();
        return;
      }
      if (!req.result.objectStoreNames.contains(DB_STORE)) {
        req.result.createObjectStore(DB_STORE);
      }
    };
    req.onsuccess = () => {
      if (failed) {
        req.result.close();
        return;
      }
      resolve(req.result);
    };
    req.onblocked = () => {
      failed = true;
      reject(new Error("Notification sound storage is blocked"));
    };
    req.onerror = () => {
      failed = true;
      reject(req.error ?? new Error("Could not open notification sound store"));
    };
  });
}

async function runTransaction<T>(
  mode: IDBTransactionMode,
  requireStorage: boolean,
  run: (store: IDBObjectStore) => () => T,
): Promise<T | null> {
  const db = await openDb();
  if (!db) {
    if (requireStorage) {
      throw new Error("IndexedDB is not available");
    }
    return null;
  }
  try {
    return await new Promise<T>((resolve, reject) => {
      const tx = db.transaction(DB_STORE, mode);
      let failure: DOMException | Error | null = null;
      const readResult = run(tx.objectStore(DB_STORE));
      tx.onabort = () => {
        reject(
          failure ??
            tx.error ??
            new Error("Notification sound transaction aborted"),
        );
      };
      tx.onerror = () => {
        failure ??=
          tx.error ?? new Error("Notification sound transaction failed");
      };
      tx.oncomplete = () => {
        if (failure) reject(failure);
        else resolve(readResult());
      };
    });
  } finally {
    db.close();
  }
}

/** Reads display metadata only; audio bytes stay in IndexedDB until playback. */
export async function readAllSoundMeta(): Promise<
  Partial<Record<AttentionKind, CustomSoundMeta>>
> {
  const result = await runTransaction("readonly", false, (store) => {
    const requests = ATTENTION_KINDS.map((kind) => ({
      kind,
      req: store.get(kind),
    }));
    return () => {
      const meta: Partial<Record<AttentionKind, CustomSoundMeta>> = {};
      for (const { kind, req } of requests) {
        if (isStoredSoundRecord(req.result)) {
          meta[kind] = {
            name: sanitizeSoundFilename(req.result.name),
            durationSec: req.result.durationSec,
          };
        }
      }
      return meta;
    };
  });
  return result ?? {};
}

/** IndexedDB deserializes a fresh record on each read; the caller owns its bytes. */
export async function readSoundRecord(
  kind: AttentionKind,
): Promise<StoredSoundRecord | null> {
  const result = await runTransaction("readonly", false, (store) => {
    const req = store.get(kind);
    return () => {
      if (!isStoredSoundRecord(req.result)) return null;
      return {
        ...req.result,
        name: sanitizeSoundFilename(req.result.name),
      };
    };
  });
  return result ?? null;
}

export async function putSoundRecord(
  kind: AttentionKind,
  record: StoredSoundRecord,
): Promise<void> {
  const clone: StoredSoundRecord = {
    name: sanitizeSoundFilename(record.name),
    mimeType: record.mimeType,
    bytes: record.bytes.slice(0),
    durationSec: record.durationSec,
    updatedAt: record.updatedAt,
  };
  await runTransaction("readwrite", true, (store) => {
    store.put(clone, kind);
    return () => undefined;
  });
}

export async function deleteSoundRecord(kind: AttentionKind): Promise<void> {
  await runTransaction("readwrite", true, (store) => {
    store.delete(kind);
    return () => undefined;
  });
}
