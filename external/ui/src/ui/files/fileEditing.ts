/**
 * Editing sessions of workspace text files. One session holds the whole file
 * as canonical LF text, its original snapshot (the baseline the changed-line
 * markers are diffed against), the draft, and the strong edit ETag chain of
 * its writes.
 *
 * The store lives outside React: a file keeps editing while its tab, or the
 * whole Files window, is closed and opened again, and an autosave in flight
 * is not cancelled by an unmount. Saves of one file are strictly serialized -
 * a write starts only when the previous one settled, edits meanwhile are
 * pending dirty state, and every write goes out against the newest edit ETag.
 * A 409 conflict never discards the draft: autosave stops, the conflict is
 * marked, and only the explicit reload re-reads the file. A 422 is a
 * terminal encode error for the exact text it answered; it clears when the
 * text changes. On page unload, dirty sessions without a save in flight get best-effort
 * keepalive writes within one shared browser request-body budget.
 */

import { useSyncExternalStore } from "react";

import {
  HttpError,
  readWholeTextExact,
  writeTextFile,
  writeTextFileBody,
  writeTextFileKeepalive,
  workspaceTextWriteBodyBytes,
  WORKSPACE_TEXT_KEEPALIVE_BODY_BUDGET_BYTES,
  type WholeTextExact,
} from "./api";

export const FILE_EDIT_AUTOSAVE_MS = 800;

export interface FileEditingSnapshot {
  sessionId: string;
  path: string;
  /** loading: the pinned whole read is still on its way. */
  loading: boolean;
  /** The whole read failed; editing never started. Status is the HTTP one. */
  loadError: string;
  loadErrorStatus: number;
  ready: boolean;
  /** Canonical LF baseline: what the file held when editing started. */
  original: string;
  draft: string;
  charset: string;
  newline: "lf" | "crlf" | "cr";
  bom: boolean;
  finalNewline: boolean;
  dirty: boolean;
  saving: boolean;
  conflict: boolean;
  encodeError: boolean;
  saveError: string;
  /** Date.getTime() of the last write the server accepted, 0 before it. */
  savedAt: number;
}

interface Session extends FileEditingSnapshot {
  /** Content of the last write the server accepted (baseline at the start). */
  saved: string;
  editEtag: string;
  inFlight: boolean;
  flightDone: Promise<void> | null;
  closed: boolean;
  pendingDirty: boolean;
  /** The exact draft a terminal 422 answered; autosave is stopped for it. */
  encodeErrorFor: string;
  /** Bumped by a reload or an end, so a late answer lands nowhere. */
  gen: number;
  timer: ReturnType<typeof setTimeout> | null;
  /** Immutable snapshot handed to useSyncExternalStore. */
  snap: FileEditingSnapshot;
}

const sessions = new Map<string, Session>();
const pendingFinalWrites = new Map<string, Promise<boolean>>();
const mutationLocks: Array<{ sessionId: string; path: string }> = [];

/**
 * React subscribes before a session exists (the Edit click creates it), so
 * listeners attach to the store rather than to one session.
 */
const storeListeners = new Set<() => void>();

function emit() {
  for (const listener of storeListeners) listener();
}

export function fileEditingKey(sessionId: string, path: string): string {
  return JSON.stringify([sessionId, path]);
}

function snapshotOf(s: Session): FileEditingSnapshot {
  return {
    sessionId: s.sessionId,
    path: s.path,
    loading: s.loading,
    loadError: s.loadError,
    loadErrorStatus: s.loadErrorStatus,
    ready: s.ready,
    original: s.original,
    draft: s.draft,
    charset: s.charset,
    newline: s.newline,
    bom: s.bom,
    finalNewline: s.finalNewline,
    dirty: s.draft !== s.saved,
    saving: s.saving,
    conflict: s.conflict,
    encodeError: s.encodeError,
    saveError: s.saveError,
    savedAt: s.savedAt,
  };
}

function notify(s: Session) {
  s.snap = snapshotOf(s);
  emit();
}

function applyWhole(s: Session, whole: WholeTextExact) {
  s.loading = false;
  s.ready = true;
  s.loadError = "";
  s.loadErrorStatus = 0;
  s.original = whole.content;
  s.draft = whole.content;
  s.saved = whole.content;
  s.editEtag = whole.edit_etag;
  s.charset = whole.charset;
  s.newline = whole.newline;
  s.bom = whole.bom;
  s.finalNewline = whole.final_newline;
  s.conflict = false;
  s.encodeError = false;
  s.encodeErrorFor = "";
  s.saveError = "";
}

function newSession(sessionId: string, path: string): Session {
  const snap: FileEditingSnapshot = {
    sessionId,
    path,
    loading: true,
    loadError: "",
    loadErrorStatus: 0,
    ready: false,
    original: "",
    draft: "",
    charset: "",
    newline: "lf",
    bom: false,
    finalNewline: true,
    dirty: false,
    saving: false,
    conflict: false,
    encodeError: false,
    saveError: "",
    savedAt: 0,
  };
  const s: Session = {
    ...snap,
    saved: "",
    editEtag: "",
    inFlight: false,
    flightDone: null,
    closed: false,
    pendingDirty: false,
    encodeErrorFor: "",
    gen: 0,
    timer: null,
    snap,
  };
  return s;
}

function clearTimer(s: Session) {
  if (s.timer !== null) {
    clearTimeout(s.timer);
    s.timer = null;
  }
}

function scheduleSave(s: Session, delay = FILE_EDIT_AUTOSAVE_MS) {
  clearTimer(s);
  s.timer = setTimeout(() => {
    s.timer = null;
    void performSave(s);
  }, delay);
}

/**
 * Strictly serialized write of the current draft. Never runs twice at once:
 * a trigger while one is in flight only marks the dirty state pending, and
 * the settling write starts the next one against the edit ETag it adopted.
 */
async function performSave(s: Session, bypassLock = false): Promise<void> {
  if (sessions.get(fileEditingKey(s.sessionId, s.path)) !== s) return;
  if (s.inFlight) {
    s.pendingDirty = true;
    return;
  }
  if (
    !s.ready ||
    s.conflict ||
    (!bypassLock &&
      mutationLocks.some(
        (lock) =>
          lock.sessionId === s.sessionId && pathWithin(s.path, lock.path),
      ))
  )
    return;
  if (s.draft === s.saved) return;
  // A terminal encode error holds until the text it answered changes.
  if (s.encodeError && s.draft === s.encodeErrorFor) return;
  const content = s.draft;
  const gen = s.gen;
  s.inFlight = true;
  let finishFlight!: () => void;
  s.flightDone = new Promise<void>((resolve) => {
    finishFlight = resolve;
  });
  s.saving = true;
  let succeeded = false;
  notify(s);
  try {
    const body = writeTextFileBody(s.path, content, {
      edit_etag: s.editEtag,
      newline: s.newline,
      bom: s.bom,
      final_newline: s.finalNewline,
    });
    const res = await writeTextFile(s.sessionId, body);
    if (s.gen !== gen) return;
    // `unchanged` answers an idempotent retry; it adopts the same way.
    if (res.edit_etag) s.editEtag = res.edit_etag;
    s.charset = res.charset;
    s.newline = res.newline;
    s.bom = res.bom;
    s.finalNewline = res.final_newline;
    s.saved = res.content ?? content;
    if (s.draft === content) s.draft = s.saved;
    succeeded = true;
    s.savedAt = Date.now();
    s.saveError = "";
    s.encodeError = false;
    s.encodeErrorFor = "";
  } catch (err) {
    if (s.gen !== gen) return;
    const status = err instanceof HttpError ? err.status : 0;
    if (status === 409) {
      // Version or format conflict: autosave stops here, the draft stays,
      // and only the explicit reload moves the baseline.
      s.conflict = true;
    } else if (status === 422) {
      s.encodeError = true;
      s.encodeErrorFor = content;
    } else {
      s.saveError =
        s.draft === content
          ? err instanceof Error
            ? err.message
            : String(err)
          : "";
    }
  } finally {
    s.inFlight = false;
    s.saving = false;
    s.flightDone = null;
    finishFlight();
    if (s.closed) {
      // endFileEditing owns the final flush chain and waits for this flight.
    } else if (s.gen === gen) {
      const more = s.pendingDirty || s.draft !== s.saved;
      s.pendingDirty = false;
      if (
        (succeeded || s.draft !== content) &&
        more &&
        !s.conflict &&
        !s.saveError &&
        s.draft !== s.saved &&
        !(s.encodeError && s.draft === s.encodeErrorFor)
      ) {
        scheduleSave(s, 0);
      }
      notify(s);
    } else {
      notify(s);
    }
  }
}

/**
 * Starts editing a file, or returns the session already held for it. The
 * first call reads the file whole and pinned (`whole=1`); until it answers,
 * the session is `loading`.
 */
export function beginFileEditing(sessionId: string, path: string): void {
  const key = fileEditingKey(sessionId, path);
  if (sessions.has(key)) return;
  const s = newSession(sessionId, path);
  sessions.set(key, s);
  emit();
  const gen = s.gen;
  void (pendingFinalWrites.get(key) ?? Promise.resolve())
    .then(() => readWholeTextExact(sessionId, path))
    .then((whole) => {
      if (s.gen !== gen || sessions.get(key) !== s) return;
      applyWhole(s, whole);
      notify(s);
    })
    .catch((err) => {
      if (s.gen !== gen || sessions.get(key) !== s) return;
      s.loading = false;
      s.loadError = err instanceof Error ? err.message : String(err);
      s.loadErrorStatus = err instanceof HttpError ? err.status : 0;
      notify(s);
    });
}

/** Types into the draft and arms the autosave debounce. */
export function updateFileDraft(
  sessionId: string,
  path: string,
  text: string,
): void {
  const s = sessions.get(fileEditingKey(sessionId, path));
  if (!s || !s.ready) return;
  if (text !== s.draft) s.saveError = "";
  s.draft = text;
  if (s.encodeError && text !== s.encodeErrorFor) {
    // The text the terminal error answered is gone; saving may retry.
    s.encodeError = false;
    s.encodeErrorFor = "";
  }
  if (!s.conflict && s.draft !== s.saved) scheduleSave(s);
  notify(s);
}

/** Manual save (Ctrl/Cmd+S, the Save button): skips the debounce. */
export function saveFileNow(sessionId: string, path: string): void {
  const s = sessions.get(fileEditingKey(sessionId, path));
  if (!s || !s.ready) return;
  clearTimer(s);
  void performSave(s);
}

/**
 * The conflict's explicit resolution: reads the file whole again, moves the
 * baseline and the draft to it (the conflicting draft is discarded - that is
 * what the button says), and re-arms editing. A save in flight is not
 * cancelled; the fresh read waits for it, and its answer cannot change the
 * new baseline.
 */
export function reloadFileEditing(sessionId: string, path: string): void {
  const s = sessions.get(fileEditingKey(sessionId, path));
  if (!s) return;
  const gen = ++s.gen;
  clearTimer(s);
  s.pendingDirty = false;
  s.loading = true;
  s.ready = false;
  s.saveError = "";
  notify(s);
  void (s.flightDone ?? Promise.resolve())
    .then(() => readWholeTextExact(sessionId, path))
    .then((whole) => {
      if (s.gen !== gen || sessions.get(fileEditingKey(sessionId, path)) !== s)
        return;
      applyWhole(s, whole);
      notify(s);
    })
    .catch((err) => {
      if (s.gen !== gen || sessions.get(fileEditingKey(sessionId, path)) !== s)
        return;
      s.loading = false;
      s.ready = true;
      s.saveError = err instanceof Error ? err.message : String(err);
      notify(s);
    });
}

/**
 * Leaves edit mode. A dirty draft is flushed best-effort after any successful
 * in-flight write; the session drops out of the UI immediately.
 */
export function endFileEditing(
  sessionId: string,
  path: string,
  beforeClose?: () => void,
): Promise<boolean> {
  const key = fileEditingKey(sessionId, path);
  const existing = pendingFinalWrites.get(key);
  if (existing) return existing;
  const s = sessions.get(key);
  if (!s) return Promise.resolve(true);
  const pending = flushOneEditingSession(s).then((success) => {
    if (success && sessions.get(key) === s) {
      beforeClose?.();
      clearTimer(s);
      sessions.delete(key);
      emit();
    }
    return success;
  });
  pendingFinalWrites.set(key, pending);
  void pending.then(() => {
    if (pendingFinalWrites.get(key) === pending) pendingFinalWrites.delete(key);
  });
  return pending;
}

/** True when `path` is `root` or one of its descendants; the root covers all. */
function pathWithin(path: string, root: string): boolean {
  return root === "" || path === root || path.startsWith(`${root}/`);
}

async function flushOneEditingSession(
  s: {
    sessionId: string;
    path: string;
  },
  bypassLock = false,
): Promise<boolean> {
  const key = fileEditingKey(s.sessionId, s.path);
  const live = sessions.get(key);
  if (!live) return true;
  clearTimer(live);
  void performSave(live, bypassLock);
  // A write settling with edits made meanwhile schedules the next one for the
  // same task turn. Follow that chain until the file is clean or reaches a
  // terminal save state; the chain is strictly serialized by performSave.
  for (;;) {
    if (sessions.get(key) !== live) return true;
    if (!live.ready) return false;
    if (!live.inFlight && live.draft === live.saved) return true;
    if (live.conflict) return false;
    if (live.encodeError && live.draft === live.encodeErrorFor) return false;
    const flight = live.flightDone;
    if (flight) {
      await flight;
      continue;
    }
    if (!live.inFlight && live.draft !== live.saved) {
      if (live.saveError) return false;
      clearTimer(live);
      void performSave(live, bypassLock);
    }
    if (!live.inFlight) return false;
  }
}

/**
 * Flushes every dirty editing session of an entry and, for a directory, of
 * everything under it, without closing edit mode. Resolves false when one
 * cannot be written (a conflict, an encode error or another save failure);
 * the caller must not mutate the entry then.
 */
export async function flushFileEditingIn(
  sessionId: string,
  path: string,
): Promise<boolean> {
  const affected = [...sessions.values()].filter(
    (s) => s.sessionId === sessionId && pathWithin(s.path, path),
  );
  const results = await Promise.all(
    affected.map((s) => flushOneEditingSession(s, true)),
  );
  return results.every(Boolean);
}

/** Holds editor writes until the entry mutation and path updates finish. */
export async function mutateWithFileEditing<T>(
  sessionId: string,
  path: string,
  mutate: () => Promise<T>,
): Promise<T | undefined> {
  if (
    mutationLocks.some(
      (lock) =>
        lock.sessionId === sessionId &&
        (pathWithin(path, lock.path) || pathWithin(lock.path, path)),
    )
  )
    return undefined;
  const lock = { sessionId, path };
  mutationLocks.push(lock);
  try {
    if (!(await flushFileEditingIn(sessionId, path))) return undefined;
    return await mutate();
  } finally {
    mutationLocks.splice(mutationLocks.indexOf(lock), 1);
    for (const s of sessions.values()) {
      if (
        s.sessionId === sessionId &&
        s.ready &&
        !s.conflict &&
        !s.saveError &&
        !(s.encodeError && s.draft === s.encodeErrorFor) &&
        s.draft !== s.saved
      )
        scheduleSave(s, 0);
    }
  }
}

/**
 * Moves live editing sessions after a rename, including every descendant of a
 * renamed directory. The sessions are clean by then (flushFileEditingIn is a
 * mutation prerequisite), so their edit ETag chain remains valid for the same
 * content at the new path.
 */
export function moveFileEditingIn(
  sessionId: string,
  from: string,
  to: string,
): void {
  const moved: Array<{
    oldKey: string;
    newKey: string;
    session: Session;
    path: string;
  }> = [];
  for (const [key, s] of sessions) {
    if (s.sessionId !== sessionId || !pathWithin(s.path, from)) continue;
    const suffix = s.path === from ? "" : s.path.slice(from.length);
    const path = `${to}${suffix}`;
    moved.push({
      oldKey: key,
      newKey: fileEditingKey(sessionId, path),
      session: s,
      path,
    });
  }
  for (const move of moved) {
    sessions.delete(move.oldKey);
    move.session.path = move.path;
    sessions.set(move.newKey, move.session);
    notify(move.session);
  }
}

/** Drops editing sessions of a deleted entry and its descendants. */
export function discardFileEditingIn(sessionId: string, path: string): void {
  let changed = false;
  for (const [key, s] of sessions) {
    if (s.sessionId !== sessionId || !pathWithin(s.path, path)) continue;
    clearTimer(s);
    s.gen += 1;
    sessions.delete(key);
    changed = true;
  }
  if (changed) emit();
}

/** Test hook: drops every session. */
export function clearFileEditingSessions(): void {
  for (const s of sessions.values()) clearTimer(s);
  sessions.clear();
  pendingFinalWrites.clear();
  mutationLocks.length = 0;
}

function subscribe() {
  return (listener: () => void) => {
    storeListeners.add(listener);
    return () => {
      storeListeners.delete(listener);
    };
  };
}

const subscribeStore = subscribe();

/**
 * React binding of a file's editing session: the immutable snapshot of the
 * session keyed by session id and path, or null while no session exists.
 */
export function useFileEditing(
  sessionId: string,
  path: string,
): FileEditingSnapshot | null {
  return useSyncExternalStore(
    subscribeStore,
    () => sessions.get(fileEditingKey(sessionId, path))?.snap ?? null,
    () => null,
  );
}

/** One keepalive flush of every dirty session, wired once per page. */
function flushOnUnload() {
  let remaining = WORKSPACE_TEXT_KEEPALIVE_BODY_BUDGET_BYTES;
  for (const s of sessions.values()) {
    if (!s.ready || s.conflict || s.inFlight) continue;
    if (s.draft === s.saved) continue;
    const body = writeTextFileBody(s.path, s.draft, {
      edit_etag: s.editEtag,
      newline: s.newline,
      bom: s.bom,
      final_newline: s.finalNewline,
    });
    const size = workspaceTextWriteBodyBytes(body);
    if (size > remaining) continue;
    if (writeTextFileKeepalive(s.sessionId, body)) remaining -= size;
  }
}

if (typeof window !== "undefined") {
  window.addEventListener("pagehide", flushOnUnload);
}
