import {
  type ReactNode,
  useCallback,
  useId,
  useLayoutEffect,
  useRef,
  useState,
} from "react";
import { createPortal } from "react-dom";
import { useConfirm } from "../components/useConfirm";
import { useEscapeCloses } from "../components/useEscapeCloses";
import { useT } from "../i18n/I18nProvider";
import { PanelHelp } from "../PanelHelp";
import { WorkspaceFolderModal } from "./WorkspaceFolderModal";
import { pathBasename, pathParent } from "./workspaceContext";
import {
  persistWorkspaceGroup,
  savedWorkspaceGroup,
  type FolderAccess,
  type FolderInstructions,
  type WorkspaceGroup,
  type WorkspaceGroupFolder,
} from "./workspaceGroup";
import { PlusIcon } from "./workspaceIcons";

type Props = {
  path: string;
  group: WorkspaceGroup | null;
  onChange: (group: WorkspaceGroup | null) => void;
};

function GroupIcon() {
  return (
    <svg
      className="workspace-bar-icon"
      viewBox="0 0 16 16"
      width="14"
      height="14"
      fill="none"
      stroke="currentColor"
      strokeWidth="1.3"
      aria-hidden="true"
    >
      <rect x="1.75" y="2.25" width="12.5" height="4.25" rx="1" />
      <rect x="1.75" y="9.5" width="12.5" height="4.25" rx="1" />
    </svg>
  );
}

export function WorkspaceGroupControl(props: Props) {
  const { t } = useT();
  const [open, setOpen] = useState(false);
  const trigger = useRef<HTMLButtonElement>(null);
  const close = () => {
    setOpen(false);
    trigger.current?.focus();
  };
  return (
    <>
      <button
        type="button"
        className="workspace-bar-item workspace-bar-pick workspace-group-pick"
        data-testid="workspace-group-control"
        aria-label={t("workspaceGroup.title")}
        aria-haspopup="dialog"
        aria-expanded={open}
        title={props.group?.name || t("workspaceGroup.title")}
        ref={trigger}
        onClick={() => setOpen(true)}
      >
        <GroupIcon />
        <span className="workspace-group-pick-text">
          {props.group?.name || t("workspaceGroup.pick")}
        </span>
      </button>
      {open ? <GroupEditor {...props} onClose={close} /> : null}
    </>
  );
}

function folderLabels(primary: string, folders: WorkspaceGroupFolder[]) {
  const labels = new Map([["main", pathBasename(primary) || primary]]);
  for (const { name, path } of folders)
    labels.set(name, pathBasename(path) || path);
  const counts = new Map<string, number>();
  for (const label of labels.values())
    counts.set(label, (counts.get(label) ?? 0) + 1);
  for (const { name, path } of [{ name: "main", path: primary }, ...folders]) {
    if ((counts.get(pathBasename(path)) ?? 0) > 1) labels.set(name, path);
  }
  return labels;
}

export function WorkspaceGroupSummary({
  group,
  path,
}: {
  group: WorkspaceGroup;
  path: string;
}) {
  const { t } = useT();
  const { folders = [] } = group;
  const labels = folderLabels(path, folders);
  const description = folders
    .map(
      (folder) =>
        `${labels.get(folder.name) || folder.path} (${t(`workspaceGroup.access.${folder.access}`)})`,
    )
    .join(", ");
  return (
    <span
      className="workspace-bar-item workspace-group-summary"
      title={description}
      data-testid="workspace-group-summary"
    >
      <GroupIcon />
      <span>{group.name || pathBasename(path)}</span>
      {folders.length > 0 ? (
        <span className="workspace-group-count">+{folders.length}</span>
      ) : null}
    </span>
  );
}

const storageActions = [
  {
    method: "GET",
    label: "workspaceGroup.load",
    icon: "M3 15v-12h6l2 3h10v3 M3 19l3-9h16l-3 9z",
  },
  {
    method: "PUT",
    label: "workspaceGroup.save",
    icon: "M3 3h14l4 4v14H3z M7 3v6h9V3 M7 21v-8h10v8",
  },
  {
    method: "DELETE",
    label: "workspaceGroup.forget",
    icon: "M3 6h18 M9 6V3h6v3 M5 6l1 15h12l1-15 M10 10v7 M14 10v7",
  },
] as const;

function DependencyPicks(props: {
  names: string[];
  labels: Map<string, string>;
  chosen?: string[] | undefined;
  onChange: (names: string[]) => void;
}) {
  const { t } = useT();
  if (props.names.length === 0) return null;
  return (
    <fieldset className="workspace-group-dependencies">
      <legend>{t("workspaceGroup.dependsOn")}</legend>
      {props.names.map((name) => (
        <label key={name}>
          <input
            type="checkbox"
            checked={props.chosen?.includes(name) ?? false}
            onChange={(e) =>
              props.onChange(
                e.target.checked
                  ? [...(props.chosen ?? []), name]
                  : (props.chosen ?? []).filter((item) => item !== name),
              )
            }
          />
          {props.labels.get(name) ?? name}
        </label>
      ))}
    </fieldset>
  );
}

type FolderDraft = Omit<WorkspaceGroupFolder, "mcpTools"> & {
  mcpToolsText?: string;
};
type GroupDraft = Omit<WorkspaceGroup, "folders"> & { folders: FolderDraft[] };

function groupDraft(group: WorkspaceGroup): GroupDraft {
  const { folders = [] } = group;
  const names = new Map(folders.map(({ name }) => [name.toLowerCase(), name]));
  names.set("main", "main");
  const dependencies = (items?: string[]) =>
    items
      ? {
          dependsOn: items.map((item) => names.get(item.toLowerCase()) ?? item),
        }
      : {};
  return {
    ...group,
    ...dependencies(group.dependsOn),
    folders: folders.map(({ mcpTools, ...folder }) => ({
      ...folder,
      ...dependencies(folder.dependsOn),
      ...(folder.access === "workspace" && mcpTools?.length
        ? { mcpToolsText: mcpTools.join(", ") }
        : {}),
    })),
  };
}

function qualifiedTools(text = ""): string[] {
  return [
    ...new Set(
      text
        .split(",")
        .map((name) => name.trim())
        .filter(Boolean),
    ),
  ];
}

function hasInvalidTools(folder: FolderDraft): boolean {
  return (
    folder.access === "workspace" &&
    qualifiedTools(folder.mcpToolsText).some((name) => {
      const parts = name.split("__");
      return (
        parts.length !== 2 || parts.some((part) => !/^[\w.-]+$/.test(part))
      );
    })
  );
}

const accesses: FolderAccess[] = ["instructions", "workspace", "read_only"];
const instructionModes: FolderInstructions[] = ["on_demand", "startup", "off"];

function AdvancedSettings({
  children,
  collapsed,
}: {
  children: ReactNode;
  collapsed?: ReactNode;
}) {
  const { t } = useT();
  const [advanced, setAdvanced] = useState(false);
  return (
    <>
      <button
        type="button"
        className="workspace-group-advanced"
        aria-expanded={advanced}
        onClick={() => setAdvanced(!advanced)}
      >
        <svg
          width="14"
          height="14"
          viewBox="0 0 16 16"
          fill="none"
          stroke="currentColor"
          strokeWidth="1.5"
          aria-hidden="true"
        >
          <path d="m6 3 5 5-5 5" />
        </svg>
        {t("workspaceGroup.advanced")}
      </button>
      {advanced ? children : collapsed}
    </>
  );
}

function FolderFields(props: {
  folder: FolderDraft;
  dependencies: string[];
  labels: Map<string, string>;
  onChange: (patch: Partial<FolderDraft>) => void;
}) {
  const { t } = useT();
  const { folder, onChange } = props;
  const toolsHint = useId();
  const invalidTools = hasInvalidTools(folder);
  return (
    <>
      <AdvancedSettings
        collapsed={
          invalidTools ? (
            <p role="alert" className="workspace-group-warning">
              {t("workspaceGroup.mcpToolsInvalid")}
            </p>
          ) : null
        }
      >
        <div className="workspace-group-grid">
          <label>
            {t("workspaceGroup.access")}
            <select
              value={folder.access}
              onChange={(e) => {
                const access = e.target.value as FolderAccess;
                onChange({
                  access,
                  ...(access !== "workspace"
                    ? { branch: "", mcpToolsText: "" }
                    : {}),
                });
              }}
            >
              {accesses.map((access) => (
                <option value={access} key={access}>
                  {t(`workspaceGroup.access.${access}`)}
                </option>
              ))}
            </select>
          </label>
          <label>
            {t("workspaceGroup.instructions")}
            <select
              value={folder.instructions}
              onChange={(e) =>
                onChange({
                  instructions: e.target.value as FolderInstructions,
                })
              }
            >
              {instructionModes.map((instructions) => (
                <option value={instructions} key={instructions}>
                  {t(`workspaceGroup.instructions.${instructions}`)}
                </option>
              ))}
            </select>
          </label>
        </div>
        {folder.access === "workspace" ? (
          <>
            <label>
              {t("workspaceGroup.branch")}
              <input
                value={folder.branch ?? ""}
                onChange={(e) => onChange({ branch: e.target.value })}
              />
            </label>
            <label>
              {t("workspaceGroup.mcpTools")}
              <input
                value={folder.mcpToolsText ?? ""}
                onChange={(e) => onChange({ mcpToolsText: e.target.value })}
                aria-describedby={toolsHint}
                aria-invalid={invalidTools || undefined}
                spellCheck={false}
                autoCapitalize="none"
              />
            </label>
            <p className="workspace-group-hint" id={toolsHint}>
              {t(
                invalidTools
                  ? "workspaceGroup.mcpToolsInvalid"
                  : "workspaceGroup.mcpToolsHint",
              )}
            </p>
          </>
        ) : null}
        <DependencyPicks
          names={props.dependencies}
          labels={props.labels}
          chosen={folder.dependsOn}
          onChange={(dependsOn) => onChange({ dependsOn })}
        />
      </AdvancedSettings>
      {folder.access === "read_only" ? (
        <p className="workspace-group-warning">
          {t("workspaceGroup.warning.read_only")}
        </p>
      ) : null}
    </>
  );
}

export function useConfirmProjectReplacement() {
  const confirm = useConfirm();
  const { t } = useT();
  return useCallback(
    (name: string) =>
      confirm({
        title: t("workspaceGroup.replaceTitle", { name }),
        message: t("workspaceGroup.replaceMessage"),
        confirmLabel: t("workspaceGroup.replace"),
        variant: "danger",
      }),
    [confirm, t],
  );
}

function GroupEditor(props: Props & { onClose: () => void }) {
  const { t } = useT();
  const [draft, setDraft] = useState<GroupDraft>(() =>
    props.group ? groupDraft(props.group) : { name: "", folders: [] },
  );
  const confirmReplace = useConfirmProjectReplacement();
  const savedDraft = useRef(draft);
  const [browsing, setBrowsing] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [status, setStatus] = useState("");
  const dialog = useRef<HTMLDivElement>(null);
  useEscapeCloses(!browsing && !busy, props.onClose);
  useLayoutEffect(() => {
    if (!browsing) dialog.current?.focus();
  }, [browsing]);

  const names = draft.folders.map((folder) => folder.name.trim());
  const labels = folderLabels(props.path, draft.folders);
  const validNames =
    !!draft.name.trim() &&
    names.every(
      (name) =>
        name &&
        !/[\\/\0]/.test(name) &&
        name !== "." &&
        name !== ".." &&
        name.toLowerCase() !== "main",
    ) &&
    new Set(names.map((name) => name.toLowerCase())).size === names.length;
  const valid = validNames && !draft.folders.some(hasInvalidTools);
  const normalized = (): WorkspaceGroup => ({
    ...draft,
    name: draft.name.trim(),
    folders: draft.folders.map(({ mcpToolsText, ...folder }) => {
      const mcpTools =
        folder.access === "workspace" ? qualifiedTools(mcpToolsText) : [];
      return {
        ...folder,
        name: folder.name.trim(),
        ...(folder.branch ? { branch: folder.branch.trim() } : {}),
        ...(mcpTools.length > 0 ? { mcpTools } : {}),
      };
    }),
  });
  const updateFolder = (index: number, patch: Partial<FolderDraft> | null) => {
    const folder = draft.folders[index];
    if (!folder) return;
    const update = (values: string[]) =>
      patch ? values : values.filter((name) => name !== folder.name);
    setDraft({
      ...draft,
      ...(draft.dependsOn ? { dependsOn: update(draft.dependsOn) } : {}),
      folders: draft.folders.flatMap((item, i) => {
        if (i === index) return patch ? [{ ...item, ...patch }] : [];
        return [
          {
            ...item,
            ...(item.dependsOn ? { dependsOn: update(item.dependsOn) } : {}),
          },
        ];
      }),
    });
  };
  const load = (group: WorkspaceGroup) => {
    savedDraft.current = groupDraft(group);
    setDraft(savedDraft.current);
  };
  const store = async (method: "GET" | "PUT" | "DELETE" | "APPLY") => {
    setBusy(true);
    setError("");
    setStatus("");
    try {
      if (method === "GET") {
        const stored = await savedWorkspaceGroup(props.path, method);
        if (stored)
          load({ ...stored, name: stored.name || pathBasename(props.path) });
        else setStatus(t("workspaceGroup.noSaved"));
      } else if (method === "DELETE") {
        await savedWorkspaceGroup(props.path, method);
        const { id, revision, ...unsaved } = draft;
        setDraft(unsaved);
        if (props.group?.id) props.onChange(null);
        setStatus(t("workspaceGroup.forgotten"));
      } else {
        let group = normalized();
        const loaded = group.id !== undefined || group.revision !== undefined;
        if (
          method === "PUT" ||
          (loaded &&
            (draft !== savedDraft.current || !group.id || !group.revision))
        ) {
          const saved = await persistWorkspaceGroup(
            props.path,
            group,
            confirmReplace,
          );
          if (!saved) return;
          group = saved;
        }
        if (method === "APPLY") {
          props.onChange(group);
          props.onClose();
        } else {
          load(group);
          if (props.group) props.onChange(group);
          setStatus(t("workspaceGroup.saved"));
        }
      }
    } catch (reason) {
      setError(
        reason instanceof Error && reason.message
          ? reason.message
          : t("workspaceGroup.storageError"),
      );
    } finally {
      setBusy(false);
    }
  };
  const addFolder = (path: string) => {
    setBrowsing(false);
    setStatus("");
    if (
      path === props.path ||
      draft.folders.some((folder) => folder.path === path)
    ) {
      setError(t("workspaceGroup.duplicatePath"));
      return;
    }
    setError("");
    const base = pathBasename(path) || "folder";
    const keys = new Set(["main", ...names.map((name) => name.toLowerCase())]);
    let name = base;
    for (let suffix = 2; keys.has(name.toLowerCase()); suffix++)
      name = `${base}-${suffix}`;
    setDraft({
      ...draft,
      name: draft.name || pathBasename(props.path),
      folders: [
        ...draft.folders,
        { path, name, access: "instructions", instructions: "on_demand" },
      ],
    });
  };
  if (browsing)
    return (
      <WorkspaceFolderModal
        open
        startPath={pathParent(props.path)}
        onClose={() => setBrowsing(false)}
        onPick={addFolder}
      />
    );

  return createPortal(
    <div
      className="workspace-modal-backdrop"
      onMouseDown={(e) => {
        if (!busy && e.target === e.currentTarget) props.onClose();
      }}
    >
      <div
        className="workspace-modal workspace-group-modal"
        ref={dialog}
        tabIndex={-1}
        role="dialog"
        aria-modal="true"
        aria-label={t("workspaceGroup.title")}
        onKeyDown={(e) => {
          if (e.key !== "Tab") return;
          const stops = e.currentTarget.querySelectorAll<HTMLElement>(
            "a[href], button:enabled, input:enabled, select:enabled",
          );
          const focused = document.activeElement;
          if (
            e.shiftKey
              ? focused === stops[0] || focused === dialog.current
              : focused === stops[stops.length - 1]
          ) {
            e.preventDefault();
            (e.shiftKey ? stops[stops.length - 1] : stops[0])?.focus();
          }
        }}
      >
        <header className="sessions-head workspace-modal-head">
          <div className="panel-title-row">
            <span>{t("workspaceGroup.title")}</span>
            <PanelHelp page="features/workspace-groups" newTab />
          </div>
          <button
            type="button"
            className="sessions-close"
            aria-label={t("common.close")}
            disabled={busy}
            onClick={props.onClose}
          >
            ×
          </button>
        </header>
        <div className="workspace-group-body">
          <fieldset className="workspace-group-content" disabled={busy}>
            <div className="workspace-group-grid">
              <label>
                {t("workspaceGroup.name")}
                <input
                  value={draft.name}
                  onChange={(e) => setDraft({ ...draft, name: e.target.value })}
                />
              </label>
              <label>
                {t("workspaceGroup.description")}
                <input
                  value={draft.description ?? ""}
                  onChange={(e) =>
                    setDraft({ ...draft, description: e.target.value })
                  }
                />
              </label>
            </div>
            <section className="workspace-group-folder">
              <code>{props.path}</code>
              <AdvancedSettings>
                {names.length ? (
                  <DependencyPicks
                    names={names}
                    labels={labels}
                    chosen={draft.dependsOn}
                    onChange={(dependsOn) => setDraft({ ...draft, dependsOn })}
                  />
                ) : (
                  <p className="workspace-group-hint">
                    {t("workspaceGroup.noDependencies")}
                  </p>
                )}
              </AdvancedSettings>
            </section>
            {draft.folders.map((folder, i) => (
              <section className="workspace-group-folder" key={folder.path}>
                <div className="workspace-group-folder-head">
                  <code>{folder.path}</code>
                  <button
                    type="button"
                    className="sessions-close"
                    aria-label={t("workspaceGroup.removeFolder", {
                      name: labels.get(folder.name) || folder.path,
                    })}
                    onClick={() => updateFolder(i, null)}
                  >
                    ×
                  </button>
                </div>
                <FolderFields
                  folder={folder}
                  labels={labels}
                  dependencies={[
                    ...new Set([
                      "main",
                      ...names.filter(
                        (name) => name && name !== folder.name.trim(),
                      ),
                    ]),
                  ]}
                  onChange={(patch) => updateFolder(i, patch)}
                />
              </section>
            ))}
            <button
              type="button"
              className="workspace-modal-btn workspace-group-add"
              onClick={() => setBrowsing(true)}
            >
              <PlusIcon />
              {t("workspaceGroup.addFolder")}
            </button>
            {draft.folders.length > 0 && !validNames ? (
              <p className="workspace-group-hint">
                {t("workspaceGroup.invalidNames")}
              </p>
            ) : null}
          </fieldset>
        </div>
        {error ? (
          <p
            className="workspace-group-feedback workspace-group-warning"
            role="alert"
          >
            {error}
          </p>
        ) : null}
        {status ? (
          <p className="workspace-group-feedback" role="status">
            {status}
          </p>
        ) : null}
        <footer className="workspace-modal-actions workspace-group-actions">
          <div className="workspace-group-storage">
            {storageActions.map(({ method, label, icon }) => (
              <span key={method} className="chat-view-tip-host">
                <button
                  type="button"
                  className="workspace-modal-btn"
                  aria-label={t(label)}
                  disabled={busy || (method === "PUT" && !valid)}
                  onClick={() => void store(method)}
                >
                  <svg
                    width="18"
                    height="18"
                    viewBox="0 0 24 24"
                    stroke="currentColor"
                    fill="none"
                    strokeWidth="1.7"
                    strokeLinecap="round"
                    strokeLinejoin="round"
                    aria-hidden="true"
                  >
                    <path d={icon} />
                  </svg>
                </button>
                <span className="chat-view-tip" role="tooltip">
                  {t(label)}
                </span>
              </span>
            ))}
          </div>
          <button
            type="button"
            className="workspace-modal-btn workspace-modal-btn--primary"
            disabled={busy || !valid}
            onClick={() => void store("APPLY")}
          >
            {t("workspaceGroup.apply")}
          </button>
        </footer>
      </div>
    </div>,
    document.body,
  );
}
