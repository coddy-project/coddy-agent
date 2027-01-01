import { formatDiffBytes } from "../changes/richDiff";
import React, { useEffect, useId, useRef, useState } from "react";
import { createPortal } from "react-dom";
import { useT } from "../i18n/I18nProvider";
import { CollapsibleFieldset } from "../settings/SchemaForm";
import { formatRowTimestampFull } from "./sessionManagerRows";
import {
  archiveFilename,
  archiveRequest,
  type ArchiveRequest,
  type ArchiveSummary,
} from "./sessionArchive";
import { ProjectFolderSelect } from "./ProjectFolderSelect";
import type { HistoryProject } from "./projectFilter";

export type ArchiveIntent =
  | { kind: "export"; id: string }
  | { kind: "import"; cwd: string; projectId?: string; file?: File };
const MAX_BUFFERED_ARCHIVE_BYTES = 64 * 1024 * 1024;

// The preview excludes the manifest and ZIP framing. Leave the same 32 MiB
// allowance as the server's wire limit when choosing a small, automatic download.
const AUTO_DOWNLOAD_BYTES = MAX_BUFFERED_ARCHIVE_BYTES - 32 * 1024 * 1024;

function downloadArchive(blob: Blob, filename: string) {
  const link = document.createElement("a");
  const url = URL.createObjectURL(blob);
  link.href = url;
  link.download = filename;
  document.body.append(link);
  try {
    link.click();
  } finally {
    link.remove();
    // The browser may not have opened the URL yet when the dialog unmounts.
    window.setTimeout(() => URL.revokeObjectURL(url), 10_000);
  }
}

type ArchiveAction = ArchiveIntent["kind"] | "preview" | "share";

type DestinationFile = {
  createWritable(): Promise<WritableStream<Uint8Array>>;
};

function ArchivePreview({
  summary,
  node,
  importing,
}: {
  summary: ArchiveSummary;
  node: string;
  importing: boolean;
}) {
  const { t, locale } = useT();
  const stamp = summary.updatedAt || summary.createdAt;
  const date = formatRowTimestampFull(stamp);
  const facts = [
    [t("sessions.archive.node"), node],
    [t("sessions.archive.sourceModel"), summary.model],
    [t("sessions.archive.files"), summary.files.toLocaleString(locale)],
    [t("sessions.archive.size"), formatDiffBytes(summary.bytes, locale)],
    [t("sessions.archive.source"), summary.cwd, "archive-paths"],
    [
      t("sessions.archive.excluded"),
      summary.excluded?.join("\n"),
      "archive-paths",
    ],
    [
      t("sessions.archive.dependencies"),
      summary.dependencies?.join("\n"),
      "archive-paths",
    ],
  ] as const;
  return (
    <section
      aria-label={t("sessions.archive.preview")}
      data-testid="session-archive-preview"
    >
      <h2 className="confirm-dialog-title">
        {summary.title || t("dashboard.card.noTitle")}
      </h2>
      {!!summary.tags?.length && (
        <div className="session-row-tags">
          {summary.tags.map((tag) => (
            <span className="session-tag" key={tag}>
              {tag}
            </span>
          ))}
        </div>
      )}
      {date && <time dateTime={stamp}>{date}</time>}
      <CollapsibleFieldset legend={t("sessions.archive.details")}>
        <dl className="session-archive-facts">
          {facts.map(
            ([label, value, className]) =>
              value && (
                <React.Fragment key={label}>
                  <dt className={className}>{label}</dt>
                  <dd className={className}>{value}</dd>
                </React.Fragment>
              ),
          )}
        </dl>
        <p>
          {t(
            importing
              ? "sessions.archive.importScope"
              : "sessions.archive.exportScope",
          )}
        </p>
      </CollapsibleFieldset>
    </section>
  );
}

export function SessionArchiveDialog({
  intent,
  projects,
  projectsFailed = false,
  models,
  defaultModel,
  node,
  request,
  resolveProject,
  onClose,
  onImported,
}: {
  intent: ArchiveIntent;
  projects: HistoryProject[] | undefined;
  projectsFailed?: boolean;
  models: string[];
  defaultModel?: string | undefined;
  node: string;
  request: ArchiveRequest;
  resolveProject: (
    id: string,
    signal: AbortSignal,
  ) => Promise<string | undefined>;
  onClose: () => void;
  onImported: (summary: ArchiveSummary, projectId: string) => void;
}) {
  const { t, locale } = useT();
  const heading = useId();
  const dialog = useRef<HTMLDialogElement>(null);
  const work = useRef<AbortController | null>(null);
  const [file, setFile] = useState<File | undefined>(
    intent.kind === "import" ? intent.file : undefined,
  );
  const [preview, setPreview] = useState<ArchiveSummary>();
  const [error, setError] = useState("");
  const [action, setAction] = useState<ArchiveAction>();
  const busy = !!action;
  const [projectId, setProjectId] = useState("");
  const [cwd, setCwd] = useState(intent.kind === "import" ? intent.cwd : "");
  const projectLookup = useRef<AbortController | null>(null);
  const folderInput = useRef<HTMLInputElement>(null);
  const [projectFolder, setProjectFolder] = useState<string>();
  const [projectError, setProjectError] = useState("");
  const [manualFolder, setManualFolder] = useState("");
  const [chosenModel, setChosenModel] = useState("");
  const shareFile = useRef<File | null>(null);
  const [progress, setProgress] = useState<{ bytes: number; total: number }>();
  const importing = intent.kind === "import";
  const projectUnresolved =
    !!projectId && !projects?.some(({ id }) => id === projectId);
  const folder = projectId ? projectFolder || manualFolder : cwd;
  const path = folder.trim();
  const absolute = !path || /^(\/|[a-z]:[\\/]|\\\\)/i.test(path);
  const model =
    [
      chosenModel,
      preview?.modelAvailable !== false && preview?.model,
      defaultModel,
    ].find((id): id is string => !!id && models.includes(id)) ??
    models[0] ??
    "";
  const modelMissing = preview?.modelAvailable === false && !model;
  const canImport =
    !projectUnresolved && (!projectId || !!path) && absolute && !modelMissing;

  async function selectProject(id: string) {
    projectLookup.current?.abort();
    setProjectId(id);
    setProjectError("");
    if (preview) setError("");
    setProjectFolder(undefined);
    setManualFolder("");
    if (!id) return;
    const controller = new AbortController();
    projectLookup.current = controller;
    // A project with no known chat path still accepts an explicit folder.
    try {
      const resolved = await resolveProject(id, controller.signal);
      if (!controller.signal.aborted) setProjectFolder(resolved?.trim() ?? "");
    } catch (reason) {
      if (controller.signal.aborted) return;
      setProjectFolder("");
      setProjectError(
        reason instanceof Error ? reason.message : String(reason),
      );
    }
  }

  useEffect(() => {
    const modal = dialog.current;
    modal?.showModal();
    return () => modal?.close();
  }, []);
  useEffect(
    () => () => {
      work.current?.abort();
      projectLookup.current?.abort();
    },
    [],
  );
  useEffect(() => {
    const input = folderInput.current;
    if (projectFolder && input) input.scrollLeft = input.scrollWidth;
  }, [projectFolder]);

  async function shareArchive(archive: File, signal: AbortSignal) {
    const data = { files: [archive] };
    if (!navigator.canShare?.(data)) {
      shareFile.current = null;
      throw new Error(t("sessions.archive.shareUnsupported"));
    }
    await navigator.share(data);
    signal.throwIfAborted();
    onClose();
  }

  async function transfer(operation: ArchiveAction, selected = file) {
    const isPreview = operation === "preview";
    if (importing && (!selected || (!isPreview && !canImport))) return;
    const controller = new AbortController();
    work.current?.abort();
    work.current = controller;
    const { signal } = controller;
    setAction(operation);
    setError("");
    setProgress(undefined);
    if (isPreview) {
      setPreview(undefined);
      setChosenModel("");
    }
    try {
      if (operation === "share" && shareFile.current) {
        await shareArchive(shareFile.current, signal);
        return;
      }
      let target: DestinationFile | undefined;
      const nativeSave = (
        window as Window & {
          coddyArchiveSave?: (
            response: Response,
            filename: string,
            signal: AbortSignal,
          ) => Promise<void>;
        }
      ).coddyArchiveSave;
      if (
        !nativeSave &&
        operation === "export" &&
        intent.kind === "export" &&
        (preview?.bytes ?? 0) > AUTO_DOWNLOAD_BYTES
      ) {
        const picker = (
          window as Window & {
            showSaveFilePicker?: (options: {
              suggestedName: string;
            }) => Promise<DestinationFile>;
          }
        ).showSaveFilePicker;
        if (picker) {
          try {
            target = await picker.call(window, {
              suggestedName: archiveFilename(
                null,
                `coddy-session-${intent.id}.zip`,
              ),
            });
          } catch (reason) {
            // Some browsers expose the picker but forbid it inside a frame.
            if (
              !(reason instanceof DOMException) ||
              reason.name !== "SecurityError"
            )
              throw reason;
          }
        }
      }
      signal.throwIfAborted();
      const response = await archiveRequest(
        request,
        intent.kind === "export"
          ? intent
          : {
              kind: "import",
              file: selected!,
              projectId,
              cwd: path,
              model,
            },
        isPreview,
        signal,
      );
      if (!response.ok) {
        const raw = await response.text();
        let reason = raw.slice(0, 500);
        try {
          const parsed = JSON.parse(raw);
          reason =
            parsed.error?.message ??
            parsed.message ??
            (typeof parsed.error === "string" ? parsed.error : reason);
        } catch {
          /* plain text error */
        }
        throw new Error(`${response.status} ${reason}`.trim());
      }
      if (isPreview || importing) {
        const summary = (await response.json()) as ArchiveSummary;
        signal.throwIfAborted();
        if (isPreview) setPreview(summary);
        else onImported(summary, projectId);
        return;
      }
      const mediaType = response.headers
        .get("Content-Type")
        ?.split(";", 1)[0]
        ?.trim()
        .toLowerCase();
      if (mediaType !== "application/zip")
        throw new Error(t("changes.invalidResponse"));
      const filename = archiveFilename(
        response.headers.get("Content-Disposition"),
        `coddy-session-${intent.kind === "export" ? intent.id : "archive"}.zip`,
      );
      if (nativeSave) {
        await nativeSave(response, filename, signal);
        signal.throwIfAborted();
        onClose();
        return;
      }
      const total = Number(response.headers.get("Content-Length")) || 0;
      const tooLarge = () => new Error(t("sessions.archive.bufferLimit"));
      // Without a readable stream the body cannot be bounded safely.
      if (!response.body || (!target && total > MAX_BUFFERED_ARCHIVE_BYTES))
        throw tooLarge();
      let bytes = 0;
      const meter = new TransformStream<Uint8Array, Uint8Array>({
        transform(chunk, output) {
          bytes += chunk.byteLength;
          if (!target && bytes > MAX_BUFFERED_ARCHIVE_BYTES) throw tooLarge();
          setProgress({ bytes, total });
          output.enqueue(chunk);
        },
      });
      const output = await target?.createWritable();
      const body = response.body.pipeThrough(meter, { signal });
      if (output) {
        await body.pipeTo(output, { signal });
        signal.throwIfAborted();
        onClose();
        return;
      }
      const blob = await new Response(body).blob();
      signal.throwIfAborted();
      if (operation === "share") {
        // A slow transfer may outlast user activation. A retry can open the
        // share sheet directly from the next gesture, without another fetch.
        shareFile.current = new File([blob], filename, {
          type: "application/zip",
        });
        await shareArchive(shareFile.current, signal);
        return;
      }
      downloadArchive(blob, filename);
      onClose();
    } catch (e) {
      if (
        !signal.aborted &&
        !(e instanceof DOMException && e.name === "AbortError")
      ) {
        setError(e instanceof Error ? e.message : String(e));
      }
    } finally {
      controller.abort();
      if (work.current === controller) {
        work.current = null;
        setAction(undefined);
      }
    }
  }

  useEffect(() => {
    if (importing && intent.projectId) void selectProject(intent.projectId);
    if (!importing || file) void transfer("preview", file);
    // The intent is fixed for this mounted dialog.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  const title = t(
    importing ? "sessions.archive.import" : "sessions.archive.export",
  );
  const canShare = React.useMemo(
    () =>
      !importing &&
      preview &&
      preview.bytes <= MAX_BUFFERED_ARCHIVE_BYTES &&
      !!navigator.share &&
      navigator.canShare?.({
        files: [new File([], "session.zip", { type: "application/zip" })],
      }),
    [importing, preview],
  );
  return createPortal(
    <dialog
      ref={dialog}
      className="confirm-dialog confirm-dialog--panel session-archive-dialog"
      aria-labelledby={heading}
      onKeyDown={(event) => {
        // The native modal takes Escape before the History drawer behind it.
        if (event.key === "Escape") event.stopPropagation();
      }}
      onCancel={(event) => {
        event.preventDefault();
        if (busy) work.current?.abort();
        else onClose();
      }}
    >
      <header className="sessions-head">
        <span id={heading}>{title}</span>
        <button
          type="button"
          className="sessions-close"
          aria-label={t("common.close")}
          disabled={busy}
          onClick={onClose}
        >
          ×
        </button>
      </header>
      <div className="confirm-dialog-content">
        {importing && !preview && (
          <p>
            {t("sessions.archive.node")} · <bdi>{node}</bdi>
          </p>
        )}
        {importing && (
          <label className="settings-field settings-label">
            {t("sessions.archive.file")}
            <input
              className="settings-input"
              type="file"
              accept=".zip,application/zip,application/x-zip-compressed"
              disabled={busy}
              onChange={(event) => {
                const selected = event.currentTarget.files?.[0];
                setFile(selected);
                if (selected) void transfer("preview", selected);
                else {
                  setPreview(undefined);
                  setError("");
                }
              }}
            />
          </label>
        )}
        {preview && (
          <ArchivePreview summary={preview} node={node} importing={importing} />
        )}
        {importing && (
          <fieldset
            className="settings-fieldset session-archive-destination"
            disabled={busy}
          >
            <legend>{t("sessions.archive.destination")}</legend>
            <ProjectFolderSelect
              projects={projects}
              value={projectId}
              onChange={(id) => void selectProject(id)}
              labelClassName="settings-field settings-label"
              inputClassName="settings-input"
            />
            {projectUnresolved &&
              (projectsFailed || projects ? (
                <p role="alert">
                  {t(
                    projectsFailed
                      ? "sessions.archive.projectsFailed"
                      : "sessions.archive.projectUnavailable",
                  )}
                </p>
              ) : (
                <p role="status">{t("sessions.archive.projectsLoading")}</p>
              ))}
            <label className="settings-field settings-label">
              {t("sessions.archive.folder")}
              <input
                className="settings-input"
                ref={folderInput}
                value={folder}
                readOnly={!!projectId && projectFolder !== ""}
                onChange={(event) =>
                  (projectId ? setManualFolder : setCwd)(event.target.value)
                }
                placeholder={t(
                  projectId
                    ? "sessions.archive.projectFolder"
                    : "sessions.archive.defaultFolder",
                )}
                aria-invalid={!absolute}
              />
            </label>
            {projectError && !path && <p role="alert">{projectError}</p>}
            {projectId && !projectUnresolved && !path && (
              <p role="status">
                {t(
                  projectFolder === undefined
                    ? "sessions.archive.projectsLoading"
                    : "sessions.archive.projectFolderRequired",
                )}
              </p>
            )}
            {!absolute && (
              <p role="alert">{t("sessions.archive.absoluteFolder")}</p>
            )}
            {preview?.modelAvailable === false &&
              (models.length ? (
                <p role="status">{t("sessions.archive.missingModel")}</p>
              ) : (
                <p role="alert">{t("sessions.archive.noModel")}</p>
              ))}
            <label className="settings-field settings-label">
              {t("sessions.archive.model")}
              <select
                className="settings-input"
                value={model}
                disabled={!preview || !models.length}
                onChange={(event) => setChosenModel(event.target.value)}
              >
                {models.map((id) => (
                  <option key={id} value={id}>
                    {id}
                  </option>
                ))}
              </select>
            </label>
          </fieldset>
        )}
        {busy && (importing || !preview || progress) && (
          <div role="status">
            {t("sessions.archive.working")}
            {progress && (
              <>
                {" "}
                {formatDiffBytes(progress.bytes, locale)}
                <progress
                  aria-label={t("sessions.archive.working")}
                  max={progress.total || undefined}
                  value={progress.total ? progress.bytes : undefined}
                />
              </>
            )}
          </div>
        )}
        {error && <p role="alert">{t("sessions.archive.error", { error })}</p>}
      </div>
      <div className="confirm-dialog-actions">
        <button
          type="button"
          className="confirm-dialog-btn confirm-dialog-btn--cancel"
          onClick={() => (busy ? work.current?.abort() : onClose())}
        >
          {t(busy ? "sessions.archive.cancelTransfer" : "common.cancel")}
        </button>
        {!busy && !preview && (!importing || file) && (
          <button
            type="button"
            className="confirm-dialog-btn"
            onClick={() => void transfer("preview")}
          >
            {t("sessions.archive.preview")}
          </button>
        )}
        {canShare && (
          <button
            type="button"
            className="confirm-dialog-btn"
            disabled={busy}
            aria-busy={action === "share"}
            onClick={() => void transfer("share")}
          >
            {t("sessions.archive.share")}
          </button>
        )}
        {preview && (
          <button
            type="button"
            className="confirm-dialog-btn confirm-dialog-btn--primary"
            aria-busy={action === intent.kind}
            disabled={busy || (importing && !canImport)}
            onClick={() => void transfer(intent.kind)}
          >
            {t(
              importing
                ? "sessions.archive.restore"
                : "sessions.archive.exportAction",
            )}
          </button>
        )}
      </div>
    </dialog>,
    document.body,
  );
}
