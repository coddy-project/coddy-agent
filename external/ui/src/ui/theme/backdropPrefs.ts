/**
 * Browser-local wallpaper selection for Settings → Appearance. Gallery files
 * are managed on the server; the selected picture and its source identity stay
 * in IndexedDB, dimmed by `coddy_ui_wallpaper_dim`. Legacy private blobs stay local.
 * followBackdrop applies the picture and dimming to <html> through CSS.
 */
import orbit from "../../assets/orbit.webp";
import orbitThumb from "../../assets/orbit-thumb.webp";
import spaceportThumb from "../../assets/spaceport-thumb.webp";
import spaceport from "../../assets/spaceport.webp";
import { loadUiDefaults } from "./uiDefaults";
import { galleryEnvironmentScope, readGalleryPhoto } from "./wallpaperGallery";

const scenes = {
  orbit: { wallpaper: orbit, thumbnail: orbitThumb },
  spaceport: { wallpaper: spaceport, thumbnail: spaceportThumb },
};
export type SceneId = keyof typeof scenes;
export const WALLPAPER_SCENES = (Object.keys(scenes) as SceneId[]).map(
  (id) => ({ id, thumbnail: scenes[id].thumbnail }),
);

function isScene(value: unknown): value is SceneId {
  return typeof value === "string" && Object.hasOwn(scenes, value);
}

export const WALLPAPER_DIM_COOKIE = "coddy_ui_wallpaper_dim";
export const WALLPAPER_DIM_DEFAULT = 40;

const MAX_AGE_SECONDS = 60 * 60 * 24 * 365;
const DB_NAME = "coddy-ui";
const DB_STORE = "backdrop";
const DB_KEY = "wallpaper";

function readCookie(name: string): string | null {
  if (typeof document === "undefined") {
    return null;
  }
  for (const part of document.cookie.split(";")) {
    const s = part.trim();
    if (s.startsWith(`${name}=`)) {
      return decodeURIComponent(s.slice(name.length + 1).trim());
    }
  }
  return null;
}

function writeCookie(name: string, value: string | null): void {
  if (typeof document === "undefined") {
    return;
  }
  if (value === null) {
    document.cookie = `${name}=; Path=/; Max-Age=0; SameSite=Lax`;
    return;
  }
  const secure =
    typeof window !== "undefined" && window.location.protocol === "https:"
      ? "; Secure"
      : "";
  document.cookie = `${name}=${encodeURIComponent(value)}; Path=/; Max-Age=${MAX_AGE_SECONDS}; SameSite=Lax${secure}`;
}

export interface GalleryIdentity {
  scope: string;
  name: string;
}

/** Only a clean server address and a basename may accompany a stored picture. */
function galleryIdentity(value: unknown): GalleryIdentity | undefined {
  if (
    !value ||
    typeof value !== "object" ||
    !("scope" in value) ||
    !("name" in value) ||
    typeof value.scope !== "string" ||
    typeof value.name !== "string" ||
    !value.name ||
    value.name === "." ||
    value.name === ".." ||
    /[\\/\x00]/.test(value.name)
  )
    return undefined;
  try {
    const url = new URL(value.scope);
    if (url.protocol !== "http:" && url.protocol !== "https:") return undefined;
    return {
      scope: url.origin + url.pathname.replace(/\/+$/, ""),
      name: value.name,
    };
  } catch {
    return undefined;
  }
}

export interface BackdropState {
  /** Built-in or object URL of the wallpaper, or null when there is none. */
  wallpaper: string | null;
  /** 0..90, percent of the theme's canvas colour laid over the wallpaper. */
  dim: number;
  /** Last storage failure, including a failed startup read. */
  storageError?: Error;
  scene?: SceneId;
  /** Only server gallery images have a source identity. */
  gallery?: GalleryIdentity;
}

function readDim(): number {
  const v = Number(readCookie(WALLPAPER_DIM_COOKIE));
  if (readCookie(WALLPAPER_DIM_COOKIE) === null || !Number.isFinite(v)) {
    return WALLPAPER_DIM_DEFAULT;
  }
  return Math.min(90, Math.max(0, Math.round(v)));
}

let state: BackdropState = {
  wallpaper: null,
  dim: readDim(),
};
let dimRevision = 0;
const listeners = new Set<() => void>();

function publish(next: BackdropState): void {
  state = next;
  for (const listener of [...listeners]) listener();
}

/** For useSyncExternalStore. */
export function subscribeBackdrop(onChange: () => void): () => void {
  listeners.add(onChange);
  return () => listeners.delete(onChange);
}

export function backdropSnapshot(): BackdropState {
  return state;
}

export function setWallpaperDim(dim: number): void {
  dimRevision++;
  const v = Number.isFinite(dim)
    ? Math.min(90, Math.max(0, Math.round(dim)))
    : WALLPAPER_DIM_DEFAULT;
  writeCookie(WALLPAPER_DIM_COOKIE, String(v));
  publish({ ...state, dim: v });
}

function openDb(): Promise<IDBDatabase | null> {
  if (typeof indexedDB === "undefined") {
    return Promise.resolve(null);
  }
  return new Promise((resolve, reject) => {
    const req = indexedDB.open(DB_NAME, 1);
    let failed = false;
    req.onupgradeneeded = () => {
      if (failed) req.transaction?.abort();
      else req.result.createObjectStore(DB_STORE);
    };
    req.onsuccess = () => {
      // A blocked open cannot be cancelled; close it if it eventually succeeds.
      if (failed) req.result.close();
      else resolve(req.result);
    };
    req.onblocked = () => {
      failed = true;
      reject(new Error("Wallpaper storage is blocked by another page"));
    };
    req.onerror = () => {
      failed = true;
      reject(req.error ?? new Error("Could not open wallpaper storage"));
    };
  });
}

async function dbRequest<T>(
  mode: IDBTransactionMode,
  run: (store: IDBObjectStore) => IDBRequest<T>,
  signal?: AbortSignal,
): Promise<T | null> {
  const db = await openDb();
  if (!db) return null;
  let cleanup: (() => void) | undefined;
  try {
    signal?.throwIfAborted();
    return await new Promise<T>((resolve, reject) => {
      const tx = db.transaction(DB_STORE, mode);
      let failure: DOMException | Error | null = null;
      const abort = () => {
        try {
          tx.abort();
        } catch (error) {
          reject(error);
        }
      };
      tx.onabort = () => {
        reject(
          failure ?? tx.error ?? new Error("Wallpaper transaction aborted"),
        );
      };
      tx.onerror = () => {
        failure ??= tx.error ?? new Error("Wallpaper transaction failed");
      };
      const req = run(tx.objectStore(DB_STORE));
      req.onerror = () => {
        failure = req.error ?? new Error("Wallpaper storage request failed");
      };
      // Request success is not durable: the transaction can still abort.
      tx.oncomplete = () => {
        if (failure) reject(failure);
        else resolve(req.result);
      };
      signal?.addEventListener("abort", abort, { once: true });
      cleanup = () => signal?.removeEventListener("abort", abort);
      if (signal?.aborted) abort();
    });
  } finally {
    cleanup?.();
    db.close();
  }
}

// Store the built-in id, not a build-specific URL or another copy of the image.
type Wallpaper = Blob | SceneId;
let displayedPicture: Wallpaper | null = null;

function showWallpaper(
  picture: Wallpaper | null,
  gallery?: GalleryIdentity,
): void {
  displayedPicture = picture;
  if (state.wallpaper?.startsWith("blob:"))
    URL.revokeObjectURL(state.wallpaper);
  if (isScene(picture)) {
    publish({
      wallpaper: scenes[picture].wallpaper,
      dim: state.dim,
      scene: picture,
    });
    return;
  }
  const wallpaper = picture ? URL.createObjectURL(picture) : null;
  publish({ wallpaper, dim: state.dim, ...(gallery ? { gallery } : {}) });
}

let generation = 0;
let committedRevision = 0;
const choiceListeners = new Set<() => void>();

export function subscribeWallpaperChoice(listener: () => void): () => void {
  choiceListeners.add(listener);
  return () => {
    choiceListeners.delete(listener);
  };
}

function notifyWallpaperChoice(): void {
  for (const listener of [...choiceListeners]) listener();
}

export interface BackdropChoice {
  picture: Wallpaper | null;
  serverDefault: string | null;
  clearedDefault: string | null;
  gallery?: GalleryIdentity;
  dim: number;
  generation: number;
  dimRevision: number;
}

/** A blob remains usable after its displayed object URL is revoked. */
export function captureBackdropChoice(): BackdropChoice {
  return {
    picture: displayedPicture,
    serverDefault: appliedServerDefault,
    clearedDefault,
    ...(state.gallery ? { gallery: state.gallery } : {}),
    dim: state.dim,
    generation,
    dimRevision,
  };
}

/** Restore only while both wallpaper and dimming still belong to the caller. */
export async function restoreBackdropChoice(
  before: BackdropChoice,
  guard: BackdropChoice,
  signal?: AbortSignal,
): Promise<"restored" | "stale" | "failed"> {
  if (
    signal?.aborted ||
    generation !== guard.generation ||
    dimRevision !== guard.dimRevision
  )
    return "stale";
  const abort = new AbortController();
  const cancel = () => abort.abort();
  signal?.addEventListener("abort", cancel, { once: true });
  const stop = subscribeBackdrop(() => {
    if (dimRevision !== guard.dimRevision) abort.abort();
  });
  const mutation = beginMutation(abort.signal);
  try {
    // These are the already displayed bytes, not a new untrusted selection.
    const result = await persistWallpaper(
      before.picture,
      mutation,
      before.gallery,
      before.serverDefault,
      before.clearedDefault,
    );
    if (!mutation.current()) return "stale";
    if (result.refusal) return "failed";
    stop();
    setWallpaperDim(before.dim);
    return "restored";
  } finally {
    mutation.finish();
    signal?.removeEventListener("abort", cancel);
    stop();
  }
}

/** Mark the beginning of an explicit selection, including its download. */
export function beginWallpaperChoice(): void {
  ++generation;
  notifyWallpaperChoice();
  activeMutation?.abort();
}
/** Capture the current choice intent before a confirmed server deletion. */
export function wallpaperChoiceRevision(): number {
  return generation;
}

/** Clear only the deleted selection, unless a newer choice has started. */
export async function clearDeletedWallpaper(
  gallery: GalleryIdentity,
  revision: number,
): Promise<WallpaperResult> {
  await loadWallpaper();
  if (
    generation !== revision ||
    state.gallery?.scope !== gallery.scope ||
    state.gallery.name !== gallery.name
  )
    return { refusal: null };
  return clearWallpaper();
}

let activeMutation: AbortController | null = null;
let writes: Promise<WallpaperResult> = Promise.resolve({ refusal: null });

/** The name of the deployment wallpaper currently shown, if it is the
 * server default rather than a pick of the person's own. */
let appliedServerDefault: string | null = null;
let clearedDefault: string | null = null;

interface StoredClear {
  clearedDefault: string;
}

function isStoredClear(v: unknown): v is StoredClear {
  return (
    typeof v === "object" &&
    v !== null &&
    typeof (v as StoredClear).clearedDefault === "string"
  );
}

function beginMutation(signal?: AbortSignal) {
  const ownGeneration = ++generation;
  notifyWallpaperChoice();
  activeMutation?.abort();
  const controller = new AbortController();
  activeMutation = controller;
  const abort = () => controller.abort();
  signal?.addEventListener("abort", abort, { once: true });
  if (signal?.aborted) abort();
  return {
    signal: controller.signal,
    current: () => generation === ownGeneration && !controller.signal.aborted,
    finish: () => {
      signal?.removeEventListener("abort", abort);
      if (activeMutation === controller) activeMutation = null;
    },
  };
}

function storageFailure(error: unknown): WallpaperResult {
  publish({
    ...state,
    storageError: error instanceof Error ? error : new Error(String(error)),
  });
  return { refusal: "storage" };
}

function persistWallpaper(
  picture: Wallpaper | null,
  mutation: ReturnType<typeof beginMutation>,
  gallery?: GalleryIdentity,
  serverDefault: string | null = null,
  blocked: string | null = null,
) {
  writes = writes.then(async () => {
    if (!mutation.current()) return { refusal: null };
    try {
      // A server default is displayed, never pinned. A clear only blocks the
      // named default and must survive an intervening choice followed by Undo.
      const stored =
        picture && !serverDefault
          ? gallery
            ? { blob: picture, gallery }
            : picture
          : blocked
            ? { clearedDefault: blocked }
            : null;
      if (stored) {
        const put = (value: unknown) =>
          dbRequest(
            "readwrite",
            (store) => store.put(value, DB_KEY),
            mutation.signal,
          );
        try {
          await put(stored);
        } catch (error) {
          // Private WebKit can store bytes but refuses a Blob in IndexedDB.
          if (
            !(error instanceof DOMException) ||
            error.name !== "UnknownError" ||
            !(picture instanceof Blob) ||
            !mutation.current()
          )
            throw error;
          await put({
            bytes: await picture.arrayBuffer(),
            type: picture.type,
            gallery,
          });
        }
      } else {
        await dbRequest(
          "readwrite",
          (store) => store.delete(DB_KEY),
          mutation.signal,
        );
      }
      if (mutation.current()) {
        committedRevision++;
        appliedServerDefault = serverDefault;
        clearedDefault = blocked;
        showWallpaper(picture, gallery);
      }
      return { refusal: null };
    } catch (error) {
      // Cancellation is intentional; a real failure remains visible and retryable.
      return mutation.current() ? storageFailure(error) : { refusal: null };
    }
  });
  return writes;
}

export type WallpaperRefusal = "not-image" | "unreadable" | "storage";

export interface WallpaperResult {
  refusal: WallpaperRefusal | null;
  /** The picture's size, when it was read. */
  width?: number;
  height?: number;
}

/** Decode using the browser, including engines without createImageBitmap. */
async function pictureSize(
  file: Blob,
  signal: AbortSignal,
): Promise<{ width: number; height: number } | null> {
  if (typeof createImageBitmap === "function") {
    try {
      const bitmap = await createImageBitmap(file);
      try {
        return { width: bitmap.width, height: bitmap.height };
      } finally {
        bitmap.close();
      }
    } catch {
      return null;
    }
  }
  if (typeof Image !== "function" || signal.aborted) return null;
  const url = URL.createObjectURL(file);
  try {
    return await new Promise((resolve) => {
      const image = new Image();
      const finish = (size: { width: number; height: number } | null) => {
        image.onload = image.onerror = null;
        signal.removeEventListener("abort", abort);
        image.src = "";
        resolve(size);
      };
      const abort = () => finish(null);
      image.onload = () =>
        finish({ width: image.naturalWidth, height: image.naturalHeight });
      image.onerror = () => finish(null);
      signal.addEventListener("abort", abort, { once: true });
      image.src = url;
      if (signal.aborted) abort();
    });
  } finally {
    URL.revokeObjectURL(url);
  }
}

async function validatePicture(
  file: Blob,
  signal: AbortSignal,
): Promise<WallpaperResult> {
  if (!file.type.startsWith("image/")) return { refusal: "not-image" };
  const size = await pictureSize(file, signal);
  if (!size) return { refusal: "unreadable" };
  return { refusal: null, ...size };
}

/** Validate before persisting; absent IndexedDB keeps a page-lifetime picture only. */
export async function setWallpaper(
  file: Wallpaper,
  signal?: AbortSignal,
  source?: GalleryIdentity,
): Promise<WallpaperResult> {
  const gallery = galleryIdentity(source);
  const mutation = beginMutation(signal);
  try {
    if (!mutation.current()) return { refusal: null };
    if (isScene(file)) return await persistWallpaper(file, mutation);
    const validated = await validatePicture(file, mutation.signal);
    if (!mutation.current()) return { refusal: null };
    if (validated.refusal) return validated;
    const persisted = await persistWallpaper(file, mutation, gallery);
    return persisted.refusal ? persisted : validated;
  } finally {
    mutation.finish();
  }
}

export async function clearWallpaper(
  signal?: AbortSignal,
): Promise<WallpaperResult> {
  const mutation = beginMutation(signal);
  try {
    return await persistWallpaper(
      null,
      mutation,
      undefined,
      null,
      appliedServerDefault ?? clearedDefault,
    );
  } finally {
    mutation.finish();
  }
}

let bootstrap: Promise<void> | undefined;

/** Share the startup read; a later user choice still supersedes its result. */
export function loadWallpaper(): Promise<void> {
  if (bootstrap) return bootstrap;
  if (committedRevision !== 0) return Promise.resolve();
  bootstrap = restoreWallpaper();
  return bootstrap;
}

async function restoreWallpaper(): Promise<void> {
  const ownRevision = committedRevision;
  try {
    const stored = await dbRequest<unknown>("readonly", (store) =>
      store.get(DB_KEY),
    );
    if (committedRevision !== ownRevision) return;
    if (isScene(stored)) {
      showWallpaper(stored);
      return;
    }
    if (stored == null || isStoredClear(stored)) {
      // No pick of the person's own (or a tombstone of a cleared default):
      // the deployment's default gallery file (CODDY_UI_WALLPAPER, off
      // GET /coddy/info) applies if it names one the clear does not block.
      clearedDefault = isStoredClear(stored) ? stored.clearedDefault : null;
      await restoreServerDefaultWallpaper(ownRevision, clearedDefault);
      return;
    }
    const blob =
      typeof stored === "object" &&
      "bytes" in stored &&
      stored.bytes instanceof ArrayBuffer &&
      "type" in stored &&
      typeof stored.type === "string"
        ? new Blob([stored.bytes], { type: stored.type })
        : stored instanceof Blob
          ? stored
          : typeof stored === "object" && "blob" in stored
            ? stored.blob
            : null;
    const gallery =
      typeof stored === "object" && "gallery" in stored
        ? galleryIdentity(stored.gallery)
        : undefined;
    if (!(blob instanceof Blob)) throw new Error("Invalid saved wallpaper");
    const result = await validatePicture(blob, new AbortController().signal);
    if (committedRevision !== ownRevision) return;
    if (result.refusal)
      throw new Error(`Invalid saved wallpaper: ${result.refusal}`);
    showWallpaper(blob, gallery);
  } catch (error) {
    if (committedRevision === ownRevision) storageFailure(error);
  }
}

/**
 * Shows the deployment's default wallpaper while the browser keeps no pick
 * of its own. The file is read from the server's gallery and applied with
 * its gallery identity, so a later manual pick or clear replaces it as any
 * other selection would. It is never persisted as a pick: a Clear writes a
 * tombstone for it and a renamed CODDY_UI_WALLPAPER still supersedes it.
 * A name the gallery does not have, a name `blocked` tombstones, or a server
 * that answers no defaults leaves the plain theme background.
 */
async function restoreServerDefaultWallpaper(
  ownRevision: number,
  blocked: string | null,
): Promise<void> {
  const { wallpaper } = await loadUiDefaults();
  if (committedRevision !== ownRevision || !wallpaper) return;
  try {
    const name = wallpaper.trim();
    if (!name || name === "." || name === ".." || /[\\/\x00]/.test(name)) {
      return;
    }
    if (blocked === name) {
      showWallpaper(null);
      return;
    }
    const blob = await readGalleryPhoto({ name }, new AbortController().signal);
    // A pick, a clear or an environment switch made while the fetch was in
    // flight wins over the default that lands last.
    if (committedRevision !== ownRevision) return;
    showWallpaper(blob, {
      scope: galleryEnvironmentScope(),
      name,
    });
    appliedServerDefault = name;
  } catch {
    // The gallery file is missing, unreadable or refused: no wallpaper.
  }
}

/** Applies the wallpaper and dimming to <html> now and on every change. */
export function followBackdrop(doc: Document = document): () => void {
  const root = doc.documentElement;
  const apply = () => {
    const { wallpaper, dim } = state;
    if (state.scene) root.dataset.scene = state.scene;
    else delete root.dataset.scene;
    if (wallpaper) {
      root.dataset.wallpaper = "true";
      root.style.setProperty("--coddy-wallpaper", `url("${wallpaper}")`);
      root.style.setProperty("--coddy-wallpaper-dim", `${dim}%`);
    } else {
      delete root.dataset.wallpaper;
      root.style.removeProperty("--coddy-wallpaper");
      root.style.removeProperty("--coddy-wallpaper-dim");
    }
  };

  apply();
  const unsubscribe = subscribeBackdrop(apply);
  void loadWallpaper();
  return () => {
    unsubscribe();
    delete root.dataset.scene;
    delete root.dataset.wallpaper;
    root.style.removeProperty("--coddy-wallpaper");
    root.style.removeProperty("--coddy-wallpaper-dim");
  };
}
