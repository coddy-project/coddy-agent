import { useEffect, useId, useRef, useState } from "react";
import { createPortal } from "react-dom";
import { formatDiffBytes } from "../changes/richDiff";
import { useT } from "../i18n/I18nProvider";
import type { WorkspaceGroup } from "../chat/workspaceGroup";
import { archiveFilename, type ArchiveRequest } from "./sessionArchive";
import { ProjectCopyControls } from "./ProjectCopyControls";
import { savedProjectsChanged } from "../chat/workspaceGroup";
import type { HistoryProject } from "./projectFilter";

export type ProjectArchiveIntent =
  | { kind: "import"; file?: File }
  | { kind: "export"; id: string }
  | { kind: "export"; projects: HistoryProject[] };

export type ProjectArchiveInfo = {
  kind: "project" | "source";
  id: string;
  name: string;
  cwd: string;
  roots: { name: string; path: string; access: string }[];
  files: number;
  bytes: number;
  chats: number;
  archived: number;
  requiredBytes: number;
  excluded?: string[];
  sensitive?: string[];
  warnings?: string[];
  blocked?: string[];
  models?: string[];
  conflict?: boolean;
  sessionIds?: string[];
  review?: string;
  group?: WorkspaceGroup;
};

function archiveRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === "object" && value !== null && !Array.isArray(value);
}
function validInfo(
  value: unknown,
  reviewedExport: boolean,
): value is ProjectArchiveInfo {
  if (
    !archiveRecord(value) ||
    (value.kind !== "project" && value.kind !== "source")
  )
    return false;
  const strings = (row: Record<string, unknown>, keys: string[]) =>
    keys.every((key) => typeof row[key] === "string");
  return (
    strings(value, ["name", "cwd"]) &&
    ["id", "review"].every(
      (key) => value[key] === undefined || typeof value[key] === "string",
    ) &&
    ["files", "bytes", "chats", "archived", "requiredBytes"].every((key) => {
      const n = value[key];
      return typeof n === "number" && Number.isSafeInteger(n) && n >= 0;
    }) &&
    Array.isArray(value.roots) &&
    value.roots.every(
      (root) =>
        archiveRecord(root) && strings(root, ["name", "path", "access"]),
    ) &&
    [
      "excluded",
      "sensitive",
      "warnings",
      "blocked",
      "models",
      "sessionIds",
    ].every((key) => {
      const list = value[key];
      return (
        list === undefined ||
        (Array.isArray(list) && list.every((item) => typeof item === "string"))
      );
    }) &&
    (value.conflict === undefined || typeof value.conflict === "boolean") &&
    (!reviewedExport ||
      Boolean(value.review) ||
      (Array.isArray(value.blocked) && value.blocked.length > 0)) &&
    (value.group === undefined ||
      (archiveRecord(value.group) &&
        strings(value.group, ["id", "name"]) &&
        (value.group.folders === undefined ||
          (Array.isArray(value.group.folders) &&
            value.group.folders.every(
              (folder) =>
                archiveRecord(folder) &&
                strings(folder, ["name", "path", "access", "instructions"]),
            )))))
  );
}

type DestinationFile = {
  createWritable(): Promise<WritableStream<Uint8Array>>;
};
const MAX_BUFFERED = 64 * 1024 * 1024;

export function ProjectArchiveDialog({
  intent,
  node,
  models,
  request,
  onClose,
  onSession,
  onImported,
  projectOpenBlocked = false,
  localCopy = false,
}: {
  intent: ProjectArchiveIntent;
  node: string;
  models: string[];
  request: ArchiveRequest;
  onClose: () => void;
  onSession: (file: File) => void;
  onImported: (info: ProjectArchiveInfo, open: boolean) => void;
  projectOpenBlocked?: boolean;
  localCopy?: boolean;
}) {
  const { t, locale } = useT();
  const titleId = useId();
  const dialog = useRef<HTMLDialogElement>(null);
  const active = useRef<AbortController | null>(null);
  const [file, setFile] = useState(
    intent.kind === "import" ? intent.file : undefined,
  );
  const [id, setId] = useState("id" in intent ? intent.id : "");
  const [source, setSource] = useState(false);
  const [dotfiles, setDotfiles] = useState(false);
  const [preview, setPreview] = useState<ProjectArchiveInfo>();
  const [result, setResult] = useState<ProjectArchiveInfo>();
  const [name, setName] = useState("");
  const [model, setModel] = useState("");
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const [progress, setProgress] = useState(0);
  const [deleting, setDeleting] = useState(false);
  const importing = intent.kind === "import";

  useEffect(() => {
    dialog.current?.showModal();
    return () => {
      active.current?.abort();
      dialog.current?.close();
    };
  }, []);

  async function run(isPreview: boolean) {
    if (active.current || deleting || (importing ? !file : !id)) return;
    const controller = new AbortController();
    active.current = controller;
    const { signal } = controller;
    setBusy(true);
    setError("");
    setProgress(0);
    if (isPreview) setPreview(undefined);
    try {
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
        !isPreview &&
        !importing &&
        !nativeSave &&
        (preview?.bytes ?? 0) > 32 * 1024 * 1024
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
            target = await picker({ suggestedName: `coddy-project-${id}.zip` });
          } catch (e) {
            if (!(e instanceof DOMException) || e.name !== "SecurityError")
              throw e;
          }
        }
      }
      signal.throwIfAborted();
      const query = new URLSearchParams();
      if (isPreview) query.set("preview", "1");
      if (!importing) {
        if (source) query.set("source", "1");
        if (source && dotfiles) query.set("dotfiles", "1");
        if (!isPreview && preview?.review) query.set("review", preview.review);
      } else if (!isPreview) {
        if (name.trim()) query.set("name", name.trim());
        if (model) query.set("model", model);
      }
      const path = importing
        ? "/coddy/projects/import"
        : `/coddy/projects/${encodeURIComponent(id)}/export`;
      const response = await request(
        `${path}${query.size ? `?${query}` : ""}`,
        importing
          ? {
              method: "POST",
              headers: { "Content-Type": "application/zip" },
              body: file!,
              signal,
            }
          : { signal },
      );
      if (!response.ok) {
        if (
          !isPreview &&
          !importing &&
          response.status === 409 &&
          !signal.aborted
        )
          invalidate();
        const raw = await response.text();
        let reason = raw.slice(0, 500);
        try {
          const body = JSON.parse(raw);
          reason =
            body.error?.message ??
            body.message ??
            (typeof body.error === "string" ? body.error : reason);
        } catch {
          /* plain text */
        }
        throw new Error(`${response.status} ${reason}`.trim());
      }
      if (isPreview || importing) {
        const value: unknown = await response.json();
        signal.throwIfAborted();
        if (
          isPreview &&
          importing &&
          archiveRecord(value) &&
          value.kind === "session"
        ) {
          onSession(file!);
          return;
        }
        if (
          !validInfo(value, isPreview && !importing) ||
          (!isPreview && response.status !== 201)
        )
          throw new Error(t("changes.invalidResponse"));
        setPreview(value);
        if (isPreview) setName(value.name ?? "");
        else setResult(value);
        return;
      }
      if (
        response.headers
          .get("Content-Type")
          ?.split(";", 1)[0]
          ?.trim()
          .toLowerCase() !== "application/zip"
      )
        throw new Error(t("changes.invalidResponse"));
      const filename = archiveFilename(
        response.headers.get("Content-Disposition"),
        `coddy-project-${id}.zip`,
      );
      if (nativeSave) {
        await nativeSave(response, filename, signal);
        signal.throwIfAborted();
        onClose();
        return;
      }
      const total = Number(response.headers.get("Content-Length")) || 0;
      const tooLarge = () => new Error(t("sessions.archive.bufferLimit"));
      if (!response.body || (!target && total > MAX_BUFFERED)) throw tooLarge();
      let bytes = 0;
      const meter = new TransformStream<Uint8Array, Uint8Array>({
        transform(chunk, output) {
          bytes += chunk.byteLength;
          if (!target && bytes > MAX_BUFFERED) throw tooLarge();
          setProgress(bytes);
          output.enqueue(chunk);
        },
      });
      const body = response.body.pipeThrough(meter, { signal });
      if (target) {
        await body.pipeTo(await target.createWritable(), { signal });
      } else {
        const blob = await new Response(body).blob();
        signal.throwIfAborted();
        const url = URL.createObjectURL(blob);
        const link = document.createElement("a");
        link.href = url;
        link.download = filename;
        document.body.append(link);
        link.click();
        link.remove();
        window.setTimeout(() => URL.revokeObjectURL(url), 10_000);
      }
      signal.throwIfAborted();
      onClose();
    } catch (e) {
      if (
        !signal.aborted &&
        !(e instanceof DOMException && e.name === "AbortError")
      )
        setError(e instanceof Error ? e.message : String(e));
    } finally {
      controller.abort();
      if (active.current === controller) {
        active.current = null;
        setBusy(false);
      }
    }
  }
  useEffect(() => {
    if (!importing && id) void run(true); /* Initial preview only. */ // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);
  function closeDialog() {
    if (result) onImported(result, false);
    else onClose();
  }
  function invalidate() {
    setPreview(undefined);
    setModel("");
    setError("");
  }
  return createPortal(
    <dialog
      ref={dialog}
      className="confirm-dialog confirm-dialog--panel session-archive-dialog"
      aria-labelledby={titleId}
      onKeyDown={(e) => {
        if (e.key === "Escape") e.stopPropagation();
      }}
      onCancel={(e) => {
        e.preventDefault();
        if (deleting) return;
        if (busy) active.current?.abort();
        else closeDialog();
      }}
    >
      <header className="sessions-head">
        <span id={titleId}>
          {t(importing ? "projectArchive.import" : "projectArchive.export")}
        </span>
        <button
          type="button"
          className="sessions-close"
          aria-label={t("common.close")}
          disabled={busy || deleting}
          onClick={closeDialog}
        >
          ×
        </button>
      </header>
      <div className="confirm-dialog-content">
        <p>
          {t("sessions.archive.node")} · <bdi>{node}</bdi>
        </p>
        <p>{t("projectArchive.private")}</p>
        {importing && !result && (
          <label className="settings-field settings-label">
            {t("sessions.archive.file")}
            <input
              className="settings-input"
              type="file"
              accept=".zip,application/zip,application/x-zip-compressed"
              disabled={busy || deleting}
              onChange={(e) => {
                setFile(e.target.files?.[0]);
                invalidate();
              }}
            />
          </label>
        )}
        {file && importing && !result && (
          <p>
            {file.name} · {formatDiffBytes(file.size, locale)}
          </p>
        )}
        {!importing && (
          <>
            {"projects" in intent && (
              <label className="settings-field settings-label">
                {t("projectArchive.project")}
                <select
                  className="settings-input"
                  value={id}
                  disabled={busy || deleting}
                  onChange={(e) => {
                    setId(e.target.value);
                    invalidate();
                  }}
                >
                  <option value="">{t("projectArchive.selectProject")}</option>
                  {intent.projects.map((p) => (
                    <option key={p.id} value={p.id}>
                      {p.name}
                    </option>
                  ))}
                </select>
              </label>
            )}
            <label>
              <input
                type="checkbox"
                checked={source}
                disabled={busy || deleting}
                onChange={(e) => {
                  setSource(e.target.checked);
                  setDotfiles(false);
                  invalidate();
                }}
              />{" "}
              {t("projectArchive.sourceOnly")}
            </label>
            {source && (
              <label>
                <input
                  type="checkbox"
                  checked={dotfiles}
                  disabled={busy || deleting}
                  onChange={(e) => {
                    setDotfiles(e.target.checked);
                    invalidate();
                  }}
                />{" "}
                {t("projectArchive.dotfiles")}
              </label>
            )}
          </>
        )}
        {preview && (
          <section
            data-testid="project-archive-preview"
            aria-label={t("sessions.archive.preview")}
          >
            <h2 className="confirm-dialog-title">{preview.name}</h2>
            <p>{preview.cwd}</p>
            <p>
              {t("projectArchive.counts", {
                files: preview.files,
                chats: preview.chats,
                archived: preview.archived,
              })}{" "}
              · {formatDiffBytes(preview.bytes, locale)}
            </p>
            <p>
              {t("projectArchive.required")} ·{" "}
              {formatDiffBytes(preview.requiredBytes, locale)}
            </p>
            {preview.roots?.map((root, index) => (
              <p key={`${root.path}-${index}`}>
                <bdi>
                  {root.name} · {root.path} · {root.access}
                </bdi>
              </p>
            ))}
            {(
              [
                "warnings",
                "excluded",
                "sensitive",
                "blocked",
                "models",
              ] as const
            ).map(
              (field) =>
                !!preview[field]?.length && (
                  <div key={field}>
                    <strong>{t(`projectArchive.${field}`)}</strong>
                    <ul>
                      {preview[field]!.map((item, index) => (
                        <li key={`${item}-${index}`}>{item}</li>
                      ))}
                    </ul>
                  </div>
                ),
            )}
            {preview.conflict && !result && name.trim() === preview.name && (
              <p role="alert">{t("projectArchive.conflict")}</p>
            )}
          </section>
        )}
        {localCopy && !importing && !busy && id && preview?.id === id && (
          <ProjectCopyControls
            id={id}
            request={request}
            onBusyChange={setDeleting}
            onUncertain={() =>
              window.dispatchEvent(new Event(savedProjectsChanged))
            }
            onChanged={() => {
              window.dispatchEvent(new Event(savedProjectsChanged));
              onClose();
            }}
          />
        )}
        {importing && preview && !result && (
          <>
            <label className="settings-field settings-label">
              {t("projectArchive.name")}
              <input
                className="settings-input"
                value={name}
                disabled={busy || deleting}
                onChange={(e) => setName(e.target.value)}
              />
            </label>
            <label className="settings-field settings-label">
              {t("sessions.archive.model")}
              <select
                className="settings-input"
                value={model}
                disabled={busy || deleting}
                onChange={(e) => setModel(e.target.value)}
              >
                <option value="">{t("projectArchive.keepModels")}</option>
                {models.map((m) => (
                  <option key={m} value={m}>
                    {m}
                  </option>
                ))}
              </select>
            </label>
          </>
        )}
        {result && (
          <p role="status">
            {t("projectArchive.imported", { name: result.name })}
          </p>
        )}
        {busy && (
          <p role="status">
            {t("sessions.archive.working")}{" "}
            {progress ? formatDiffBytes(progress, locale) : ""}
          </p>
        )}
        {result && !result.sessionIds?.length && projectOpenBlocked && (
          <p role="status">{t("projectArchive.locked")}</p>
        )}
        {error && <p role="alert">{t("sessions.archive.error", { error })}</p>}
      </div>
      <div className="confirm-dialog-actions">
        <button
          type="button"
          className="confirm-dialog-btn confirm-dialog-btn--cancel"
          disabled={deleting}
          onClick={() =>
            busy
              ? active.current?.abort()
              : result
                ? onImported(result, false)
                : onClose()
          }
        >
          {t(
            busy
              ? "sessions.archive.cancelTransfer"
              : result
                ? "common.close"
                : "common.cancel",
          )}
        </button>
        {result ? (
          <button
            type="button"
            className="confirm-dialog-btn confirm-dialog-btn--primary"
            disabled={!result.sessionIds?.length && projectOpenBlocked}
            onClick={() => onImported(result, true)}
          >
            {t(
              result.sessionIds?.length
                ? "projectArchive.openChat"
                : "projectArchive.openProject",
            )}
          </button>
        ) : (
          <>
            {!preview && (
              <button
                type="button"
                className="confirm-dialog-btn"
                disabled={busy || deleting || (importing ? !file : !id)}
                onClick={() => void run(true)}
              >
                {t("sessions.archive.preview")}
              </button>
            )}
            {preview && (
              <button
                type="button"
                className="confirm-dialog-btn confirm-dialog-btn--primary"
                disabled={
                  busy ||
                  deleting ||
                  !!preview.blocked?.length ||
                  (importing &&
                    (!name.trim() ||
                      (!!preview.conflict && name.trim() === preview.name)))
                }
                onClick={() => void run(false)}
              >
                {t(
                  importing
                    ? "sessions.archive.restore"
                    : "sessions.archive.exportAction",
                )}
              </button>
            )}
          </>
        )}
      </div>
    </dialog>,
    document.body,
  );
}
