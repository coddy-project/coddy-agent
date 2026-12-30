import { formatDiffBytes } from "../changes/richDiff";
import React, { useEffect, useId, useRef, useState } from "react";
import { createPortal } from "react-dom";
import { useT } from "../i18n/I18nProvider";
import {
  archiveFilename,
  archiveRequest,
  type ArchiveRequest,
  type ArchiveSummary,
} from "./sessionArchive";
import type { HistoryProject } from "./projectFilter";

export type ArchiveIntent =
  | { kind: "export"; id: string }
  | { kind: "import"; projectId?: string };
const MAX_BUFFERED_ARCHIVE_BYTES = 64 * 1024 * 1024;

type DestinationFile = {
  createWritable(): Promise<WritableStream<Uint8Array>>;
};

export function SessionArchiveDialog({
  intent,
  projects,
  projectsFailed = false,
  models,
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
  const [file, setFile] = useState<File>();
  const [preview, setPreview] = useState<ArchiveSummary>();
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const [projectId, setProjectId] = useState(
    intent.kind === "import" ? (intent.projectId ?? "") : "",
  );
  const [cwd, setCwd] = useState("");
  const [model, setModel] = useState("");
  const [download, setDownload] = useState<{ file: File; url: string }>();
  const [progress, setProgress] = useState<{ bytes: number; total: number }>();
  const importing = intent.kind === "import";
  const projectUnresolved =
    !!projectId && !projects?.some(({ id }) => id === projectId);
  const modelRequired = preview?.modelAvailable === false;
  const modelMissing = modelRequired && !models.includes(model);
  const absolute = !cwd.trim() || /^(\/|[a-z]:[\\/]|\\\\)/i.test(cwd.trim());

  useEffect(() => {
    const modal = dialog.current;
    modal?.showModal();
    return () => modal?.close();
  }, []);
  useEffect(() => () => work.current?.abort(), []);
  useEffect(
    () => () => {
      if (download) URL.revokeObjectURL(download.url);
    },
    [download],
  );

  async function transfer(isPreview: boolean, selected = file) {
    if (
      importing &&
      (!selected ||
        (!isPreview && (projectUnresolved || modelMissing || !absolute)))
    )
      return;
    const controller = new AbortController();
    work.current?.abort();
    work.current = controller;
    const { signal } = controller;
    setBusy(true);
    setError("");
    setProgress(undefined);
    if (isPreview) setPreview(undefined);
    try {
      let target: DestinationFile | undefined;
      if (!isPreview && intent.kind === "export") {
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
      let path = cwd.trim();
      if (!isPreview && importing && projectId && !path) {
        path = (await resolveProject(projectId, signal)) ?? "";
        if (!path) throw new Error(t("sessions.archive.projectFolderRequired"));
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
      const saved = new File([blob], filename, { type: "application/zip" });
      setDownload({ file: saved, url: URL.createObjectURL(saved) });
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
        setBusy(false);
      }
    }
  }

  useEffect(() => {
    if (!importing) void transfer(true);
    // The intent is fixed for this mounted dialog.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  const title = t(
    importing ? "sessions.archive.import" : "sessions.archive.export",
  );
  const canShare = download && navigator.canShare?.({ files: [download.file] });
  return createPortal(
    <dialog
      ref={dialog}
      className="confirm-dialog confirm-dialog--opaque session-archive-dialog"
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
      <h2 className="confirm-dialog-title" id={heading}>
        {title}
      </h2>
      <div className="session-archive-body">
        <p>
          {t(
            importing
              ? "sessions.archive.importScope"
              : "sessions.archive.exportScope",
          )}
        </p>
        <p>{t("sessions.archive.node", { node })}</p>
        {importing && (
          <label>
            {t("sessions.archive.file")}
            <input
              type="file"
              accept=".zip,application/zip"
              disabled={busy}
              onChange={(event) => {
                const selected = event.currentTarget.files?.[0];
                setFile(selected);
                if (selected) void transfer(true, selected);
                else {
                  setPreview(undefined);
                  setError("");
                }
              }}
            />
          </label>
        )}
        {preview && (
          <section
            aria-label={t("sessions.archive.preview")}
            data-testid="session-archive-preview"
          >
            <p>
              <strong>{preview.title || preview.id}</strong>
            </p>
            <p>
              {new Date(
                preview.updatedAt || preview.createdAt,
              ).toLocaleString()}{" "}
              ·{" "}
              {t("sessions.archive.size", {
                files: preview.files.toLocaleString(),
                bytes: formatDiffBytes(preview.bytes, locale),
              })}
            </p>
            <p>
              {t("sessions.archive.source", {
                cwd: preview.cwd || "—",
                model: preview.model || "—",
              })}
            </p>
            {!!preview.excluded?.length && (
              <p>
                {t("sessions.archive.excluded", {
                  items: preview.excluded.join(", "),
                })}
              </p>
            )}
            {!!preview.dependencies?.length && (
              <p>
                {t("sessions.archive.dependencies", {
                  items: preview.dependencies.join(", "),
                })}
              </p>
            )}
            {importing &&
              modelRequired &&
              (models.length ? (
                <p role="status">{t("sessions.archive.missingModel")}</p>
              ) : (
                <p role="alert">{t("sessions.archive.noModel")}</p>
              ))}
          </section>
        )}
        {importing && (
          <fieldset disabled={busy}>
            <legend>{t("sessions.archive.destination")}</legend>
            <label>
              {t("sessions.archive.project")}
              <select
                value={projectId}
                onChange={(event) => setProjectId(event.target.value)}
              >
                <option value="">{t("sessions.archive.noProject")}</option>
                {projectUnresolved && (
                  <option value={projectId}>{projectId}</option>
                )}
                {projects?.map(({ id, name }) => (
                  <option key={id} value={id}>
                    {name}
                  </option>
                ))}
              </select>
            </label>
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
            <label>
              {t("sessions.archive.folder")}
              <input
                value={cwd}
                onChange={(event) => setCwd(event.target.value)}
                placeholder={t(
                  projectId
                    ? "sessions.archive.projectFolder"
                    : "sessions.archive.defaultFolder",
                )}
                aria-invalid={!absolute}
              />
            </label>
            {!absolute && (
              <p role="alert">{t("sessions.archive.absoluteFolder")}</p>
            )}
            <label>
              {t("sessions.archive.model")}
              <select
                value={model}
                onChange={(event) => setModel(event.target.value)}
              >
                <option value="">{t("sessions.archive.defaultModel")}</option>
                {models.map((id) => (
                  <option key={id} value={id}>
                    {id}
                  </option>
                ))}
              </select>
            </label>
          </fieldset>
        )}
        {busy && (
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
          {t(busy ? "sessions.archive.cancelTransfer" : "common.close")}
        </button>
        {!busy && !preview && (!importing || file) && (
          <button
            type="button"
            className="confirm-dialog-btn"
            onClick={() => void transfer(true)}
          >
            {t("sessions.archive.preview")}
          </button>
        )}
        {preview && !download && (
          <button
            type="button"
            className="confirm-dialog-btn confirm-dialog-btn--primary"
            disabled={
              busy ||
              (importing && (!absolute || modelMissing || projectUnresolved))
            }
            onClick={() => void transfer(false)}
          >
            {t(
              importing
                ? "sessions.archive.restore"
                : "sessions.archive.download",
            )}
          </button>
        )}
        {download && (
          <a
            className="confirm-dialog-btn confirm-dialog-btn--primary"
            href={download.url}
            download={download.file.name}
          >
            {t("sessions.archive.save")}
          </a>
        )}
        {download && canShare && (
          <button
            type="button"
            className="confirm-dialog-btn"
            onClick={() => {
              void navigator
                .share({ files: [download.file] })
                .catch((e: unknown) => {
                  if (!(e instanceof DOMException && e.name === "AbortError"))
                    setError(String(e));
                });
            }}
          >
            {t("sessions.archive.share")}
          </button>
        )}
      </div>
    </dialog>,
    document.body,
  );
}
