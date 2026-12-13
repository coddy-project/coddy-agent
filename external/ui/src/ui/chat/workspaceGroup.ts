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
