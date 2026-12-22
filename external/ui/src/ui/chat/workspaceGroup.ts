import { getEnv } from "../env/remoteEnv";
import { remoteHttpErrorMessage } from "../env/remoteErrors";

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
  name: string;
  description?: string;
  dependsOn?: string[];
  folders: WorkspaceGroupFolder[];
};

export type SavedProjectStart = { path: string; group: WorkspaceGroup };

export async function resolveSavedProject(
  id: string,
  paths: Iterable<string>,
  signal: AbortSignal,
): Promise<SavedProjectStart | null> {
  let failure: Error | undefined;
  for (const path of paths) {
    signal.throwIfAborted();
    const res = await fetch(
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
        return {
          path: body.path,
          group: { ...group, folders: group.folders ?? [] },
        };
      }
      continue;
    }
    const detail =
      typeof body?.error?.message === "string" ? body.error.message : "";
    // A row can point to an old checkout, or to the root of a project saved
    // in a subfolder. Only an identity-checked response selects a workspace.
    if (res.status === 400 || res.status === 404) {
      if (detail) failure = new Error(detail);
      continue;
    }
    throw new Error(remoteHttpErrorMessage(res.status, getEnv(), detail));
  }
  if (failure) throw failure;
  return null;
}

export async function savedWorkspaceGroup(
  path: string,
  method: "GET" | "PUT" | "DELETE",
  group?: WorkspaceGroup,
): Promise<WorkspaceGroup | null> {
  const res = await fetch(
    `/coddy/workspace/group?path=${encodeURIComponent(path)}`,
    {
      method,
      ...(group && {
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify(group),
      }),
    },
  );
  const result = await res.json();
  if (!res.ok) throw new Error(result?.error?.message || "");
  if (!result.folders?.length && !result.name && !result.description)
    return null;
  return { ...result, folders: result.folders ?? [] };
}
