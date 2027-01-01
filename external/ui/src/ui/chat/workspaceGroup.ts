import { getEnv } from "../env/remoteEnv";
import { remoteHttpErrorMessage } from "../env/remoteErrors";
import { t } from "../i18n/i18n";

export type FolderAccess = "instructions" | "workspace" | "read_only";
export type FolderInstructions = "startup" | "on_demand" | "off";

export type WorkspaceGroupFolder = {
  name: string;
  path: string;
  description?: string;
  dependsOn?: string[];
  access: FolderAccess;
  instructions: FolderInstructions;
  branch?: string;
  mcpTools?: string[];
};

export type WorkspaceGroup = {
  id?: string;
  revision?: string;
  name: string;
  description?: string;
  dependsOn?: string[];
  folders?: WorkspaceGroupFolder[];
};

export const savedProjectsChanged = "coddy:saved-projects-changed";

export type SavedProjectStart = { path: string; group: WorkspaceGroup };

export async function resolveSavedProject(
  id: string,
  paths: Iterable<string>,
  signal: AbortSignal,
  request: typeof fetch = fetch,
): Promise<SavedProjectStart | null> {
  let failure: Error | undefined;
  for (const path of paths) {
    signal.throwIfAborted();
    const res = await request(
      `/coddy/workspace/group?path=${encodeURIComponent(path)}&projectId=${encodeURIComponent(id)}`,
      { signal },
    );
    const body = await res.json().catch(() => null);
    if (res.ok) {
      const group = body?.group;
      if (
        body?.projectId === id &&
        typeof body.path === "string" &&
        body.path.trim() &&
        typeof group?.name === "string" &&
        group.name &&
        (group.folders === undefined || Array.isArray(group.folders))
      ) {
        return { path: body.path, group: storedGroup(group, id) };
      }
      continue;
    }
    const detail =
      typeof body?.error?.message === "string" ? body.error.message : "";
    // A row can point to an old checkout, or to the root of a project saved
    // in a subfolder. Only an identity-checked response selects a workspace.
    if (res.status === 400 || res.status === 404) {
      if (res.status === 404 && detail === "workspace project not found")
        failure = new Error(t("workspaceGroup.conflict"));
      else if (detail) failure = new Error(detail);
      continue;
    }
    throw new Error(remoteHttpErrorMessage(res.status, getEnv(), detail));
  }
  if (failure) throw failure;
  return null;
}

function hasVersion(
  group: Pick<WorkspaceGroup, "id" | "revision"> | null | undefined,
): boolean {
  return (
    typeof group?.id === "string" &&
    !!group.id.trim() &&
    typeof group.revision === "string" &&
    !!group.revision.trim()
  );
}

function storedGroup(
  group: WorkspaceGroup,
  expectedID?: string,
): WorkspaceGroup {
  if (!hasVersion(group) || (expectedID && group.id !== expectedID)) {
    throw new Error(t("workspaceGroup.versionError"));
  }
  if (
    (group.folders !== undefined && !Array.isArray(group.folders)) ||
    (group.name !== undefined && typeof group.name !== "string")
  )
    throw new Error(t("workspaceGroup.storageError"));
  return { ...group, folders: group.folders ?? [] };
}

export async function savedWorkspaceGroup(
  path: string,
  method: "GET" | "DELETE",
): Promise<WorkspaceGroup | null> {
  const res = await fetch(
    `/coddy/workspace/group?path=${encodeURIComponent(path)}`,
    { method },
  );
  const result = await res.json().catch(() => null);
  if (!res.ok)
    throw new Error(result?.error?.message || t("workspaceGroup.storageError"));
  if (method === "DELETE") {
    window.dispatchEvent(new Event(savedProjectsChanged));
    return null;
  }
  if (!result) throw new Error(t("workspaceGroup.storageError"));
  if (
    Array.isArray(result.folders) &&
    !result.folders.length &&
    !result.name &&
    !result.description &&
    !result.id &&
    !result.revision &&
    !result.dependsOn?.length
  )
    return null;
  return storedGroup(result);
}

export async function persistWorkspaceGroup(
  path: string,
  group: WorkspaceGroup,
  confirmReplace?: (name: string) => Promise<boolean>,
): Promise<WorkspaceGroup | null> {
  if (
    (group.id !== undefined || group.revision !== undefined) &&
    !hasVersion(group)
  ) {
    throw new Error(t("workspaceGroup.versionError"));
  }
  // Legacy servers ignore expectedRevision. Refuse an unversioned record
  // before submitting a draft; only the guarded PUT can authorize a write.
  if (!group.id) await savedWorkspaceGroup(path, "GET");
  const endpoint = `/coddy/workspace/group?path=${encodeURIComponent(path)}&expectedRevision=`;
  const put = async (
    value: WorkspaceGroup,
    revision: string,
    replace: boolean,
  ) => {
    const res = await fetch(
      `${endpoint}${encodeURIComponent(revision)}${replace ? "&replace=true" : ""}`,
      {
        method: "PUT",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify(value),
      },
    );
    const body = await res.json().catch(() => null);
    return { res, body };
  };
  let { res, body } = await put(group, group.revision ?? "", false);
  let expectedID = group.id;
  if (res.status === 409) {
    const current = body?.current;
    if (
      !confirmReplace ||
      !hasVersion(current) ||
      typeof current.name !== "string" ||
      !current.name.trim()
    )
      throw new Error(t("workspaceGroup.conflict"));
    if (!(await confirmReplace(current.name))) return null;
    // Consent covers only this revision, never a later change or deletion.
    const replace = current.id !== group.id;
    const { id, revision, ...draft } = group;
    expectedID = replace ? undefined : id;
    ({ res, body } = await put(
      replace ? draft : { ...group, revision: current.revision },
      current.revision,
      replace,
    ));
  }
  if (res.status === 409) throw new Error(t("workspaceGroup.conflict"));
  if (!res.ok)
    throw new Error(body?.error?.message || t("workspaceGroup.storageError"));
  if (!body?.name) throw new Error(t("workspaceGroup.storageError"));
  const saved = storedGroup(body, expectedID);
  window.dispatchEvent(new Event(savedProjectsChanged));
  return saved;
}
