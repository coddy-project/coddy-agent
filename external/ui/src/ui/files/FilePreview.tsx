import {
  useEffect,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
  type KeyboardEvent as ReactKeyboardEvent,
} from "react";
import { useT } from "../i18n/I18nProvider";
import { languageForPath } from "../changes/diffLanguage";
import { highlightLines } from "../changes/highlightLine";
import { LargeFileEditor } from "./LargeFileEditor";
import { MarkdownLineEditor } from "../markdown/MarkdownLineEditor";
import { FileContentPlaceholder } from "./FileContentPlaceholder";
import { FileHtml } from "./FileHtml";
import { FileImage } from "./FileImage";
import { FilePdf, pdfViewerAvailable } from "./FilePdf";
import { previewKindOf } from "./previewPrefs";
import { HttpError, mediaUrl, readMeta, readText } from "./api";
import type { FileMeta, TextPage } from "./api";
import {
  beginFileEditing,
  reloadFileEditing,
  saveFileNow,
  updateFileDraft,
  useFileEditing,
} from "./fileEditing";
import { changedLineIndexes } from "./lineDiff";

/** How many lines one read brings. */
const PAGE_LINES = 300;

/** How near an end of the lines on screen the next ones are read, in pixels. */
const READ_AHEAD_PX = 600;

/** A signed media address lives an hour; a check after this long signs a new one. */
const MEDIA_RENEW_MS = 50 * 60 * 1000;

/** Past this many characters on screen, text is shown without colour. */
const HIGHLIGHT_CHARS = 200000;

const EDITOR_LINE_LIMIT = 3000;

function exceedsWrappedEditorBudget(text: string): boolean {
  if (text.length > HIGHLIGHT_CHARS) return true;
  let newlines = 0;
  for (let i = 0; i < text.length; i++) {
    if (text.charCodeAt(i) === 10 && ++newlines >= EDITOR_LINE_LIMIT)
      return true;
  }
  return false;
}

type Kind = "image" | "audio" | "video" | "pdf" | "svg" | "html" | "text";

/**
 * How a file is shown: by the type the node serves it as, then, for a file
 * the node serves as a download or as text, by its extension when the window
 * shows that kind as what it draws (`preview`); otherwise as text.
 */
function renderer(type: string, path: string, preview: boolean): Kind {
  if (type.startsWith("image/")) return "image";
  if (type.startsWith("audio/")) return "audio";
  if (type.startsWith("video/")) return "video";
  if (type === "application/pdf") return "pdf";
  // A .canvas file's board is the Files window's (CanvasBoard), never here.
  const kind = preview ? previewKindOf(path) : null;
  return kind === "svg" || kind === "html" ? kind : "text";
}

function pageOf(line: number): number {
  return Math.floor((Math.max(1, line) - 1) / PAGE_LINES) * PAGE_LINES;
}

/** The folder part of a path with its trailing slash, empty at the root. */
export function folderOf(path: string): string {
  const cut = path.lastIndexOf("/");
  return cut < 0 ? "" : path.slice(0, cut + 1);
}

/** The last segment of a path. */
export function nameOf(path: string): string {
  return path.slice(path.lastIndexOf("/") + 1) || path;
}

/**
 * One open file of the Files window, with nothing over it: the tab already
 * names the file. A text file - Markdown included, shown as its source - is
 * read 300 lines at a time and scrolls through: the next lines are read as the
 * reader nears the end of those on screen, the ones before as they near the
 * top (a file opened at a line starts there); a picture comes through the authenticated
 * reader; audio and video play from a short-lived signed address, which a
 * swarm relay carries to the node as it is (docs/operate/swarm.md).
 *
 * The preview checks the file again when the page comes back into view and
 * when a tool call of the turn finishes (`activity`), with its ETag: a file that
 * did not change is not read again, so the text stays where the reader is and a
 * sound or a film keeps playing from the address it has. A file rewritten under
 * it says so and starts over at its top, rather than splicing lines of two
 * versions together. Reload (`epoch`) reads it again whatever the ETag says and
 * signs a new media address; so does a media element that fails, once, which is
 * what an address past its hour does.
 *
 * The lines on screen are coloured as one text, so a comment or a string that
 * spans lines keeps its colour on each. A PDF opens in the browser's own viewer
 * where the browser has one (`FilePdf`), else it is a download. An SVG and an
 * HTML file are shown as what they draw while `preview` is on (`FileImage`,
 * `FileHtml`) and as their source otherwise; the window's menu decides.
 */
export function FilePreview(props: {
  sessionId: string;
  path: string;
  line: number;
  wrap: boolean;
  previewOnly?: boolean;
  /** Show an SVG or an HTML file as what it draws rather than its source. */
  preview: boolean;
  epoch: number;
  activity: number;
  onError?: (message: string) => void;
}) {
  const { t } = useT();
  const { sessionId, path } = props;
  const [offset, setOffset] = useState(pageOf(props.line));
  const [meta, setMeta] = useState<FileMeta | null>(null);
  const metaRef = useRef<{ path: string; meta: FileMeta } | null>(null);
  const [text, setText] = useState<TextPage | null>(null);
  const textRef = useRef(text);
  textRef.current = text;
  const [error, setError] = useState("");
  // The failed read was of a file that is not text (415), not a network or
  // permission failure: only then does the notice offer the download.
  const [binary, setBinary] = useState(false);
  const [changed, setChanged] = useState(false);
  const [loading, setLoading] = useState(true);
  const [media, setMedia] = useState("");
  const [focusEpoch, setFocusEpoch] = useState(0);
  // Bumps when a media element failed: its signed address may have expired.
  // At most once a minute, so a file the browser cannot play does not loop.
  const [mediaRetry, setMediaRetry] = useState(0);
  const lastRetryRef = useRef(0);
  const retryMedia = () => {
    if (Date.now() - lastRetryRef.current < 60_000) return;
    lastRetryRef.current = Date.now();
    setMediaRetry((n) => n + 1);
  };
  const bodyRef = useRef<HTMLDivElement | null>(null);
  // The line to bring into view once it is on screen: the one an address or a
  // link asked for, the top of a file that changed. Lines read on as the
  // reader scrolls leave the view where it is.
  const lineToShowRef = useRef<number | null>(props.line);
  // What the body shows now: only text reads on as it scrolls.
  const kindOnShowRef = useRef<Kind | null>(null);
  // A read of more lines in flight, so a scroll does not ask twice.
  const readingOnRef = useRef(false);
  // The file changed under the lines on screen: nothing more is read on until
  // it is read again from its top.
  const staleRef = useRef(false);
  // Where the view stood before lines went in above it, to keep it there.
  const anchorRef = useRef<{ height: number; top: number } | null>(null);
  // What the last read showed: the file, its page, the Reload count and the
  // media retry it answered, and whether text or media came of it.
  const shownRef = useRef<{
    path: string;
    offset: number;
    epoch: number;
    retry: number;
    preview: boolean;
    content: boolean;
    /** When the media address on show was signed, 0 for anything else. */
    signedAt: number;
  } | null>(null);

  // A line asked for from outside (an address, a link) moves the window to it.
  useEffect(() => {
    lineToShowRef.current = props.line;
    setOffset(pageOf(props.line));
  }, [path, props.line]);

  // The notice that the file changed stays until another file or Reload.
  useEffect(() => {
    setChanged(false);
  }, [path, props.epoch]);

  useEffect(() => {
    const refresh = () => setFocusEpoch((n) => n + 1);
    window.addEventListener("focus", refresh);
    const visible = () => {
      if (document.visibilityState === "visible") refresh();
    };
    document.addEventListener("visibilitychange", visible);
    return () => {
      window.removeEventListener("focus", refresh);
      document.removeEventListener("visibilitychange", visible);
    };
  }, []);

  useEffect(() => {
    const shown = shownRef.current;
    const samePath = shown?.path === path;
    // Reload, another page of lines, a failed media element: read the content
    // again even when the file is the same. A plain check keeps what is shown.
    const previewEpoch = props.epoch;
    const reread =
      !samePath ||
      shown.offset !== offset ||
      shown.epoch !== previewEpoch ||
      shown.retry !== mediaRetry ||
      shown.preview !== props.preview ||
      !shown.content ||
      (shown.signedAt > 0 && Date.now() - shown.signedAt > MEDIA_RENEW_MS);
    if (!samePath) {
      setMedia("");
      setText(null);
      setMeta(null);
    }
    setError("");
    setBinary(false);
    const abort = new AbortController();
    setLoading(true);
    void (async () => {
      try {
        const previous =
          metaRef.current?.path === path ? metaRef.current.meta : null;
        const fresh = await readMeta(
          sessionId,
          path,
          previous?.etag,
          abort.signal,
        );
        if (abort.signal.aborted) return;
        const next = fresh || previous;
        if (!next) return;
        const moved = !!previous && !!fresh && previous.etag !== fresh.etag;
        if (moved) {
          setChanged(true);
          lineToShowRef.current = 1;
          if (editing?.ready && !editing.dirty && !editing.saving) {
            reloadFileEditing(sessionId, path);
          }
          if (offset !== 0) {
            metaRef.current = { path, meta: next };
            setOffset(0);
            return;
          }
        }
        metaRef.current = { path, meta: next };
        setMeta(next);
        if (!moved && !reread) return;
        const kind = renderer(next.type, path, props.preview);
        let content = false;
        let signedAt = 0;
        if (kind === "audio" || kind === "video") {
          const url = await mediaUrl(sessionId, path, false, abort.signal);
          if (abort.signal.aborted) return;
          setMedia(url);
          content = true;
          signedAt = Date.now();
        } else if (kind === "text") {
          const page = await readText(
            sessionId,
            path,
            offset,
            next.etag,
            abort.signal,
          );
          if (abort.signal.aborted) return;
          staleRef.current = false;
          setText(page);
          content = true;
        } else {
          content = true;
        }
        shownRef.current = {
          path,
          offset,
          epoch: previewEpoch,
          retry: mediaRetry,
          preview: props.preview,
          content,
          signedAt,
        };
      } catch (err) {
        if (!abort.signal.aborted) {
          const message = err instanceof Error ? err.message : String(err);
          setError(message);
          setBinary(err instanceof HttpError && err.status === 415);
          props.onError?.(message);
        }
      } finally {
        if (!abort.signal.aborted) setLoading(false);
      }
    })();
    return () => abort.abort();
    // props.onError is a report, not an input of the read.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [
    sessionId,
    path,
    offset,
    props.epoch,
    props.activity,
    props.preview,
    focusEpoch,
    mediaRetry,
  ]);

  // Lines read in above the view push it down by their height: it is put
  // back where the reader was.
  useLayoutEffect(() => {
    const anchor = anchorRef.current;
    const body = bodyRef.current;
    if (!anchor || !body) return;
    anchorRef.current = null;
    body.scrollTop = anchor.top + (body.scrollHeight - anchor.height);
  }, [text]);

  // Reads the lines after those on screen, or the ones before, and puts them
  // in. A file rewritten meanwhile answers 409: it is checked again, which
  // says so and starts it over at its top.
  const readOn = async (direction: "down" | "up") => {
    const shown = textRef.current;
    const version =
      metaRef.current?.path === path ? metaRef.current.meta.etag : "";
    if (!shown || !version || readingOnRef.current || staleRef.current) return;
    if (direction === "down" ? !shown.has_more : shown.offset === 0) return;
    readingOnRef.current = true;
    let failed = false;
    const from =
      direction === "down"
        ? shown.next_offset
        : Math.max(0, shown.offset - PAGE_LINES);
    try {
      const page = await readText(sessionId, path, from, version);
      // A read of the whole file meanwhile (Reload, a change) wins.
      if (textRef.current !== shown) return;
      if (direction === "down") {
        if (page.offset !== shown.next_offset) return;
        setText({
          ...shown,
          lines: [...shown.lines, ...page.lines],
          next_offset: page.next_offset,
          has_more: page.has_more,
        });
      } else {
        const body = bodyRef.current;
        if (body)
          anchorRef.current = {
            height: body.scrollHeight,
            top: body.scrollTop,
          };
        const before = page.lines.slice(0, shown.offset - page.offset);
        setText({
          ...shown,
          offset: page.offset,
          lines: [...before, ...shown.lines],
        });
      }
    } catch (err) {
      failed = true;
      if (err instanceof HttpError && err.status === 409) {
        staleRef.current = true;
        setFocusEpoch((n) => n + 1);
      } else {
        setError(err instanceof Error ? err.message : String(err));
      }
    } finally {
      readingOnRef.current = false;
      // The lines that went in may still leave the reader near an end, and a
      // read that lost to a fresher one put nothing in: look again, since no
      // scroll event comes for a view that stays where it is. A failed read
      // waits for the reader instead, so an error does not repeat every frame.
      if (!failed) requestAnimationFrame(() => nearEndsRef.current());
    }
  };

  // Reads on when the view stands near an end of the lines on screen. A body
  // with no height yet (not laid out) reads nothing.
  const nearEnds = () => {
    const body = bodyRef.current;
    if (!body || !textRef.current || body.clientHeight === 0) return;
    // A picture, a page or a viewer on show reads no lines behind it.
    if (kindOnShowRef.current !== "text") return;
    if (
      body.scrollHeight - body.scrollTop - body.clientHeight <
      READ_AHEAD_PX
    ) {
      void readOn("down");
    } else if (body.scrollTop < READ_AHEAD_PX) {
      void readOn("up");
    }
  };
  const nearEndsRef = useRef(nearEnds);
  nearEndsRef.current = nearEnds;

  const kind = meta ? renderer(meta.type, path, props.preview) : null;
  kindOnShowRef.current = kind;

  // Edit mode, textual renderers only. The session lives in the module
  // store, so switching tabs or closing the window loses neither the draft
  // nor a save in flight; Done ends it and the next Edit starts a new
  // baseline.
  const editing = useFileEditing(sessionId, path);
  const previewOnly = props.previewOnly;
  const editingActive = kind === "text" && editing != null;
  // Edit is a textual renderer's action, offered once the text itself read
  // cleanly: a file the node cannot decode as text is binary, whatever its
  // extension says.
  const canEdit = kind === "text" && text != null;
  useEffect(() => {
    if (canEdit && !previewOnly && !editing) beginFileEditing(sessionId, path);
  }, [canEdit, previewOnly, editing, sessionId, path]);
  // A clean baseline follows a revalidation; a dirty draft only changes on an
  // explicit reload. Never switch textarea implementations in native editing.
  const original = editing?.original ?? "";
  const draft = editing?.draft ?? "";
  const large = useMemo(() => exceedsWrappedEditorBudget(original), [original]);
  const plain = useMemo(() => exceedsWrappedEditorBudget(draft), [draft]);
  const changedLines = useMemo(() => {
    if (!editing?.ready || (!large && plain)) return null;
    return changedLineIndexes(original, draft);
  }, [editing?.ready, original, draft, large, plain]);

  const lineDecoration = useMemo(() => {
    if (!changedLines) return undefined;
    return (line: number) =>
      changedLines.has(line) ? "is-changed" : undefined;
  }, [changedLines]);

  const onKeyDownCapture = (event: ReactKeyboardEvent) => {
    if (
      editingActive &&
      (event.ctrlKey || event.metaKey) &&
      !event.altKey &&
      !event.shiftKey &&
      (event.code && event.code !== "Unidentified"
        ? event.code === "KeyS"
        : event.key.toLowerCase() === "s")
    ) {
      event.preventDefault();
      saveFileNow(sessionId, path);
    }
  };

  const language = languageForPath(path);
  const highlighted = useMemo(() => {
    if (!text || kind !== "text") return null;
    const size = text.lines.reduce((sum, value) => sum + value.length, 0);
    return size <= HIGHLIGHT_CHARS
      ? highlightLines(text.lines, language)
      : null;
  }, [text, language, kind]);
  // These show their own progress and their own failure.
  const drawsItself =
    kind === "image" || kind === "svg" || kind === "html" || kind === "pdf";
  const waitingForEditor =
    kind === "text" &&
    (canEdit || editing != null) &&
    !previewOnly &&
    !editing?.ready &&
    !editing?.loadError;
  const showPlaceholder =
    !error &&
    (waitingForEditor || (loading && !text && !media && !drawsItself));
  const hidePreview = showPlaceholder || (editingActive && !editing.loadError);

  useEffect(() => {
    const line = lineToShowRef.current;
    if (hidePreview || !text || line === null) return;
    const row = bodyRef.current?.querySelector(`[data-file-line="${line}"]`);
    if (!row) return;
    row.scrollIntoView({ block: line === 1 ? "start" : "center" });
    lineToShowRef.current = null;
  }, [text, path, props.line, hidePreview]);

  // Read ahead after the requested preview row has been brought into view.
  useEffect(() => {
    if (!hidePreview) nearEndsRef.current();
  }, [text, hidePreview]);

  const framed = kind === "html" || (kind === "pdf" && pdfViewerAvailable());

  // Save state of the head, as text first: never color alone. The encode
  // error is terminal for the exact text it answered; the conflict holds
  // until the explicit reload, and neither drops the draft.
  let saveState = "";
  if (editing?.conflict) saveState = t("files.edit.conflict");
  else if (editing?.encodeError) {
    saveState = t("files.edit.encodeError", { charset: editing.charset });
  } else if (editing?.saveError) {
    saveState = t("files.edit.saveError", { error: editing.saveError });
  } else if (editing?.saving) saveState = t("files.edit.saving");
  else if (editing?.dirty) saveState = t("files.edit.dirty");
  else if (editing && editing.savedAt > 0) {
    saveState = t("files.edit.savedAt", {
      time: new Date(editing.savedAt).toLocaleTimeString(),
    });
  }

  return (
    <div
      className="files-file"
      data-testid="files-file"
      onKeyDownCapture={onKeyDownCapture}
    >
      {editingActive && saveState ? (
        <div className="files-save-notice">
          <span
            className={
              "files-edit-state" +
              (editing.dirty ? " is-dirty" : "") +
              (editing.conflict || editing.encodeError ? " is-blocked" : "")
            }
            role="status"
          >
            {saveState}
            {editing.conflict && editing.saveError && (
              <>
                <br />
                <span>{editing.saveError}</span>
              </>
            )}
          </span>
          {editing.conflict && (
            <button
              type="button"
              className="files-edit-btn files-edit-reload"
              onClick={() => reloadFileEditing(sessionId, path)}
            >
              {t("files.edit.reloadLatest")}
            </button>
          )}
        </div>
      ) : null}
      {showPlaceholder ? <FileContentPlaceholder /> : null}
      {editingActive && !showPlaceholder ? (
        <div
          className={
            editing?.loadError ? "files-editor-notice" : "files-editor-wrap"
          }
          data-testid="files-editor"
        >
          {editing?.ready && large ? (
            <LargeFileEditor
              value={editing.draft}
              language={language}
              label={t("files.edit.editor")}
              changed={changedLines}
              scrollToLine={props.line}
              onChange={(v) => updateFileDraft(sessionId, path, v)}
            />
          ) : editing?.ready ? (
            <MarkdownLineEditor
              language={language}
              value={editing.draft}
              onChange={(text) => updateFileDraft(sessionId, path, text)}
              lineDecoration={lineDecoration}
              aria-label={t("files.edit.editor")}
              minRows={8}
              rootTestId="files-line-editor"
              plain={plain}
              scrollToLine={props.line}
            />
          ) : editing?.loadError ? (
            <p role="alert" className="files-note">
              {editing.loadErrorStatus === 413
                ? t("files.edit.tooLarge")
                : editing.loadErrorStatus === 422
                  ? t("files.edit.notUniform")
                  : editing.loadError}
            </p>
          ) : null}
        </div>
      ) : null}
      <div
        className={
          "files-file-body" +
          (framed ? " files-file-body--frame" : "") +
          (editingActive ? " files-file-body--editing" : "")
        }
        ref={bodyRef}
        onScroll={nearEnds}
        hidden={hidePreview}
      >
        {changed ? (
          <p role="status" className="files-changed">
            {t("files.changed")}
          </p>
        ) : null}
        {error ? (
          <p role="alert" className="files-note">
            {error}
            {binary ? (
              <>
                <br />
                {t("files.binary")}
              </>
            ) : null}
          </p>
        ) : null}
        {kind === "image" && meta ? (
          <FileImage
            sessionId={sessionId}
            path={path}
            version={meta.etag}
            epoch={props.epoch}
          />
        ) : null}
        {kind === "audio" && media ? (
          <audio src={media} controls preload="metadata" onError={retryMedia} />
        ) : null}
        {kind === "video" && media ? (
          <video
            src={media}
            controls
            preload="metadata"
            playsInline
            onError={retryMedia}
          />
        ) : null}
        {kind === "svg" && meta ? (
          <FileImage
            sessionId={sessionId}
            path={path}
            version={meta.etag}
            epoch={props.epoch}
            svg
          />
        ) : null}
        {kind === "html" && meta ? (
          <FileHtml
            sessionId={sessionId}
            path={path}
            version={meta.etag}
            epoch={props.epoch}
          />
        ) : null}
        {kind === "pdf" && meta ? (
          pdfViewerAvailable() ? (
            <FilePdf
              sessionId={sessionId}
              path={path}
              version={meta.etag}
              epoch={props.epoch}
            />
          ) : (
            <p className="files-note">{t("files.pdfDownload")}</p>
          )
        ) : null}
        {text && kind === "text" ? (
          <>
            <div
              className={"files-code" + (props.wrap ? " files-code--wrap" : "")}
            >
              {text.lines.map((value, i) => {
                const no = text.offset + i + 1;
                const spans = highlighted?.[i];
                return (
                  <div key={no} data-file-line={no}>
                    <span className="files-line-no">{no}</span>
                    <code>
                      {spans && spans.length > 0
                        ? spans.map((span, n) => (
                            <span
                              key={n}
                              className={span.className || undefined}
                            >
                              {span.text}
                            </span>
                          ))
                        : value || " "}
                    </code>
                  </div>
                );
              })}
            </div>
          </>
        ) : null}
      </div>
    </div>
  );
}
