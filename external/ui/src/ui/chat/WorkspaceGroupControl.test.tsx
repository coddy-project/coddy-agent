import {
  cleanup,
  fireEvent,
  render as renderUI,
  screen,
  waitFor,
} from "@testing-library/react";
import { afterEach, expect, test, vi } from "vitest";
import { ConfirmProvider } from "../components/useConfirm";
import { getLocale, initLocale } from "../i18n/i18n";
import type { WorkspaceGroup } from "./workspaceGroup";
import { WorkspaceGroupControl } from "./WorkspaceGroupControl";
import { WorkspaceBar } from "./WorkspaceBar";

const path = "/projects/Store.Front";
const extra = "/projects/api";
const endpoint = `/coddy/workspace/group?path=${encodeURIComponent(path)}`;
const render = (ui: React.ReactElement) =>
  renderUI(ui, { wrapper: ConfirmProvider });

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

test("the editor offers three storage icons and Apply for the current chat", ({
  onTestFinished,
}) => {
  const locale = getLocale();
  onTestFinished(() => initLocale(locale));
  initLocale("ru");
  const group: WorkspaceGroup = {
    name: "Product",
    folders: [
      { name: "api", path: extra, access: "workspace", instructions: "off" },
    ],
  };
  const onChange = vi.fn();
  render(
    <WorkspaceGroupControl path={path} group={group} onChange={onChange} />,
  );
  const open = screen.getByTestId("workspace-group-control");
  const fetchGroup = vi.fn();
  vi.stubGlobal("fetch", fetchGroup);
  fireEvent.click(open);
  expect(screen.getByLabelText("Название проекта")).toHaveAttribute(
    "placeholder",
    "Например, Витрина",
  );
  expect(screen.getByPlaceholderText("Каталог товаров и корзина")).toHaveValue(
    "",
  );
  const footer = screen
    .getByRole("button", { name: "Сохранить проект" })
    .closest("footer")!;
  expect(footer.querySelectorAll("button")).toHaveLength(4);
  expect(footer.querySelectorAll("svg")).toHaveLength(3);
  for (const button of footer.querySelectorAll(
    ".workspace-group-storage button",
  )) {
    expect(button.querySelector("svg")).not.toBeNull();
    expect(button).toHaveAccessibleName();
    expect(button.textContent).toBe("");
  }
  fireEvent.change(screen.getByDisplayValue("Product"), {
    target: { value: "Draft" },
  });
  fireEvent.click(screen.getByRole("button", { name: "Закрыть" }));
  expect(screen.queryByRole("dialog")).toBeNull();
  fireEvent.click(open);
  fireEvent.keyDown(document, { key: "Escape" });
  expect(screen.queryByRole("dialog")).toBeNull();
  expect(onChange).not.toHaveBeenCalled();
  fireEvent.click(open);
  fireEvent.change(screen.getByDisplayValue("Product"), {
    target: { value: "Release" },
  });
  fireEvent.click(screen.getByRole("button", { name: "Применить" }));
  expect(screen.queryByRole("dialog")).toBeNull();
  expect(onChange).toHaveBeenCalledWith({ ...group, name: "Release" });
  expect(fetchGroup).not.toHaveBeenCalled();
});

test("the project title links to the project guide without leaving the editor", () => {
  render(<WorkspaceGroupControl path={path} group={null} onChange={vi.fn()} />);
  fireEvent.click(screen.getByTestId("workspace-group-control"));
  const help = screen.getByRole("link", { name: "Open help for this panel" });
  expect(help.closest("header")).toHaveTextContent("Project");
  expect(help).toHaveAttribute("href", "#/docs/features/workspace-groups");
  expect(help).toHaveAttribute("target", "_blank");
  const name = screen.getByLabelText("Project name");
  fireEvent.change(name, { target: { value: "Unsaved draft" } });
  fireEvent.click(help);
  expect(screen.getByRole("dialog")).toBeVisible();
  expect(name).toHaveValue("Unsaved draft");
  const apply = screen.getByRole("button", { name: "Apply" });
  apply.focus();
  fireEvent.keyDown(apply, { key: "Tab" });
  expect(help).toHaveFocus();
});

test("folder browsing starts with safe defaults and storage does not select a group", async () => {
  const fetchGroup = vi.fn(async (url: string, init?: RequestInit) => {
    if (url.startsWith("/coddy/workspace/folders?")) {
      return Response.json({ path: extra, parent: "/projects", folders: [] });
    }
    if (init?.method === "PUT")
      return Response.json({
        ...JSON.parse(String(init.body)),
        id: "p1",
        revision: "r1",
      });
    return Response.json({ folders: [] });
  });
  vi.stubGlobal("fetch", fetchGroup);
  const onChange = vi.fn();
  render(
    <WorkspaceGroupControl path={path} group={null} onChange={onChange} />,
  );
  expect(screen.getByTestId("workspace-group-control")).toHaveTextContent(
    "Project",
  );
  fireEvent.click(screen.getByTestId("workspace-group-control"));
  expect(screen.getByRole("dialog", { name: "Project" })).toBeVisible();
  for (const name of [
    "Load saved project",
    "Save project",
    "Forget saved project",
  ]) {
    const button = screen.getByRole("button", { name });
    expect(button.querySelector("svg")).not.toBeNull();
    expect(button.closest("footer")).not.toBeNull();
    expect(button.textContent).toBe("");
    expect(
      button.parentElement?.querySelector('[role="tooltip"]'),
    ).toHaveTextContent(name);
  }
  fireEvent.click(screen.getByRole("button", { name: "Add folder" }));
  const open = await screen.findByTestId("workspace-modal-open");
  await waitFor(() => expect(open).not.toBeDisabled());
  fireEvent.click(open);
  expect(screen.queryByText(/Primary folder/)).toBeNull();
  expect(screen.queryByLabelText("Folder name")).toBeNull();
  expect(screen.getAllByLabelText("Description (optional)")).toHaveLength(1);
  expect(screen.queryByText("Depends on")).toBeNull();
  const sections = screen.getAllByRole("button", { name: "Advanced settings" });
  expect(sections).toHaveLength(2);
  fireEvent.click(sections[0]!);
  expect(screen.getByRole("checkbox", { name: "api" })).toBeVisible();
  expect(screen.queryByLabelText("Folder access")).toBeNull();
  fireEvent.click(screen.getByRole("checkbox", { name: "api" }));
  fireEvent.click(sections[0]!);
  expect(screen.queryByRole("checkbox")).toBeNull();
  fireEvent.click(sections[1]!);
  expect(screen.getByRole("checkbox", { name: "Store.Front" })).toBeVisible();
  expect(screen.queryByText("main")).toBeNull();
  const access = screen.getByLabelText("Folder access");
  expect(access).toHaveValue("instructions");
  expect(screen.getByLabelText("Load instructions")).toHaveValue("on_demand");
  fireEvent.change(access, { target: { value: "read_only" } });
  expect(
    screen.getByText(/whole session uses read-only tools/),
  ).toBeInTheDocument();
  expect(
    screen.queryByLabelText(/Git worktree branch/),
  ).not.toBeInTheDocument();
  fireEvent.change(access, { target: { value: "workspace" } });
  expect(screen.queryByText(/In Accept edits mode/)).toBeNull();
  fireEvent.change(screen.getByLabelText(/Git worktree branch/), {
    target: { value: "release" },
  });
  fireEvent.click(screen.getByRole("button", { name: "Save project" }));
  await screen.findByText("Project saved for this folder.");
  expect(fetchGroup).toHaveBeenLastCalledWith(
    `${endpoint}&expectedRevision=`,
    expect.objectContaining({ method: "PUT" }),
  );
  const group = {
    name: "Store.Front",
    dependsOn: ["api"],
    folders: [
      {
        name: "api",
        path: extra,
        access: "workspace",
        instructions: "on_demand",
        branch: "release",
      },
    ],
  };
  expect(JSON.parse(String(fetchGroup.mock.lastCall?.[1]?.body))).toEqual(
    group,
  );
  fireEvent.click(screen.getByRole("button", { name: "Forget saved project" }));
  await screen.findByText("Saved project removed.");
  expect(fetchGroup).toHaveBeenLastCalledWith(
    `/coddy/workspace/group?path=${encodeURIComponent(path)}`,
    { method: "DELETE" },
  );
  expect(onChange).not.toHaveBeenCalled();
  fireEvent.click(screen.getByRole("button", { name: "Apply" }));
  expect(onChange).toHaveBeenCalledWith(group);
});

function openChatProject() {
  render(
    <WorkspaceBar
      context={{
        path: "/linked/Store.Front",
        name: "Store.Front",
        is_git_repo: true,
        is_worktree: true,
        group: { ...loadedGroup, revision: "old" },
      }}
    />,
  );
  const project = screen.getByTestId("workspace-group-summary");
  expect(project).toHaveTextContent(/^Product$/);
  expect(project).toHaveRole("button");
  fireEvent.click(project);
  return project;
}

test("the project button edits saved folder permissions from an existing chat", async () => {
  const current = { ...loadedGroup, name: "Current", revision: "r2" };
  const request = vi.fn(async (_url: string, init?: RequestInit) =>
    Response.json(
      init?.method === "PUT"
        ? { ...JSON.parse(String(init.body)), revision: "r3" }
        : { projectId: current.id, path, group: current },
    ),
  );
  vi.stubGlobal("fetch", request);
  const project = openChatProject();
  await screen.findByDisplayValue("Current");
  expect(screen.getByText(/all chats in this project/)).toBeVisible();
  expect(screen.getByText(path)).toBeVisible();
  expect(
    screen.queryByRole("button", { name: /Apply|Forget|Load saved/ }),
  ).toBeNull();
  fireEvent.click(
    screen.getAllByRole("button", { name: "Advanced settings" })[1]!,
  );
  fireEvent.change(screen.getByLabelText("Folder access"), {
    target: { value: "instructions" },
  });
  fireEvent.click(screen.getByRole("button", { name: "Save project" }));
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  expect(project).toHaveFocus();
  expect(project).toHaveTextContent(/^Current$/);
  expect(request.mock.calls.map(([url]) => url)).toEqual([
    "/coddy/workspace/group?path=%2Flinked%2FStore.Front&projectId=p1",
    `${endpoint}&expectedRevision=r2`,
  ]);
  expect(JSON.parse(String(request.mock.lastCall?.[1]?.body))).toMatchObject({
    id: current.id,
    revision: "r2",
    folders: [{ path: extra, access: "instructions" }],
  });
});

test("refreshing the chat keeps the project draft until the project changes", async () => {
  const group = { id: "p1", name: "Catalog", revision: "r2" };
  const request = vi.fn(async () =>
    Response.json({ projectId: group.id, path, group }),
  );
  vi.stubGlobal("fetch", request);
  const plate = (snapshot: WorkspaceGroup, cwd = path) => (
    <WorkspaceBar
      context={{
        path: cwd,
        name: "Store.Front",
        is_git_repo: true,
        is_worktree: cwd !== path,
        group: snapshot,
      }}
    />
  );
  const { rerender } = render(plate({ ...group, revision: "r1" }));
  fireEvent.click(screen.getByTestId("workspace-group-summary"));
  fireEvent.change(await screen.findByDisplayValue("Catalog"), {
    target: { value: "Edited" },
  });
  rerender(plate(group));
  expect(screen.getByDisplayValue("Edited")).toBeVisible();
  rerender(plate(group, "/linked/Store.Front"));
  expect(screen.getByDisplayValue("Edited")).toBeVisible();
  expect(request).toHaveBeenCalledOnce();
  rerender(plate({ ...group, id: "p2" }));
  expect(screen.queryByRole("dialog")).toBeNull();
});

test("a missing project shows a localized error and no save action", async ({
  onTestFinished,
}) => {
  const locale = getLocale();
  onTestFinished(() => initLocale(locale));
  initLocale("ru");
  const request = vi.fn(async () =>
    Response.json(
      { error: { message: "workspace project not found" } },
      { status: 404 },
    ),
  );
  vi.stubGlobal("fetch", request);
  openChatProject();
  expect(await screen.findByRole("alert")).toHaveTextContent(
    "Проект на сервере изменили или удалили",
  );
  expect(screen.queryByRole("textbox")).toBeNull();
  expect(screen.queryByRole("button", { name: "Сохранить проект" })).toBeNull();
  expect(request).toHaveBeenCalledOnce();
});

test("a replaced project cannot be edited from a previous chat", async () => {
  const request = vi.fn(async () =>
    Response.json({
      projectId: "another",
      path,
      group: { ...loadedGroup, id: "another" },
    }),
  );
  vi.stubGlobal("fetch", request);
  openChatProject();
  expect(await screen.findByRole("alert")).toBeVisible();
  expect(screen.queryByRole("textbox", { name: "Project name" })).toBeNull();
  expect(screen.queryByRole("button", { name: "Save project" })).toBeNull();
  expect(request).toHaveBeenCalledOnce();
});

test("a project changed during editing cannot be overwritten from a chat", async () => {
  const group = { id: "p1", name: "Catalog", revision: "r1" };
  const request = vi
    .fn()
    .mockResolvedValueOnce(Response.json({ projectId: group.id, path, group }))
    .mockResolvedValueOnce(
      Response.json(
        { current: { ...group, id: "other", revision: "r2" } },
        { status: 409 },
      ),
    );
  vi.stubGlobal("fetch", request);
  openChatProject();
  fireEvent.change(await screen.findByDisplayValue("Catalog"), {
    target: { value: "Edited" },
  });
  fireEvent.click(screen.getByRole("button", { name: "Save project" }));
  expect(await screen.findByRole("alert")).toHaveTextContent(
    "The saved project changed",
  );
  expect(screen.getByDisplayValue("Edited")).toBeVisible();
  expect(screen.queryByRole("button", { name: "Replace" })).toBeNull();
  expect(request).toHaveBeenCalledTimes(2);
});

const groupWithMcpTools = {
  id: "p1",
  revision: "r1",
  name: "Product",
  folders: [
    {
      name: "api",
      path: extra,
      access: "workspace",
      instructions: "on_demand",
      mcpTools: ["catalog__lookup", "tickets__read"],
    },
  ],
};

async function loadGroupWithMcpTools() {
  const fetchGroup = vi.fn(async (_url: string, init?: RequestInit) =>
    Response.json(
      init?.method === "PUT"
        ? { ...JSON.parse(String(init.body)), revision: "r2" }
        : groupWithMcpTools,
    ),
  );
  vi.stubGlobal("fetch", fetchGroup);
  const onChange = vi.fn();
  render(
    <WorkspaceGroupControl path={path} group={null} onChange={onChange} />,
  );
  fireEvent.click(screen.getByTestId("workspace-group-control"));
  fireEvent.click(screen.getByRole("button", { name: "Load saved project" }));
  await screen.findByDisplayValue("Product");
  expect(screen.queryByRole("status")).toBeNull();
  fireEvent.click(
    screen.getAllByRole("button", { name: "Advanced settings" })[1]!,
  );
  return { fetchGroup, onChange };
}

test("workspace MCP tools survive other edits and save as a list of qualified names", async () => {
  const { fetchGroup, onChange } = await loadGroupWithMcpTools();
  const tools = screen.getByLabelText("Delegated MCP tools (optional)");
  expect(tools).toHaveValue("catalog__lookup, tickets__read");
  fireEvent.change(screen.getByLabelText("Project name"), {
    target: { value: "Catalog release" },
  });
  expect(tools).toHaveValue("catalog__lookup, tickets__read");
  fireEvent.change(tools, { target: { value: "catalog__lookup, " } });
  expect(tools).toHaveValue("catalog__lookup, ");
  fireEvent.change(tools, {
    target: { value: "catalog__lookup, unqualified" },
  });
  expect(screen.getByRole("button", { name: "Apply" })).toBeDisabled();
  fireEvent.change(tools, {
    target: { value: "catalog__lookup,  catalog__describe,  " },
  });
  fireEvent.click(screen.getByRole("button", { name: "Save project" }));
  await screen.findByText("Project saved for this folder.");
  const expected = {
    ...groupWithMcpTools,
    name: "Catalog release",
    folders: [
      {
        ...groupWithMcpTools.folders[0],
        mcpTools: ["catalog__lookup", "catalog__describe"],
      },
    ],
  };
  expect(JSON.parse(String(fetchGroup.mock.lastCall?.[1]?.body))).toEqual(
    expected,
  );
  fireEvent.click(screen.getByRole("button", { name: "Apply" }));
  await waitFor(() =>
    expect(onChange).toHaveBeenCalledWith({ ...expected, revision: "r2" }),
  );
  expect(fetchGroup.mock.calls.map(([url]) => url)).toEqual([
    endpoint,
    `${endpoint}&expectedRevision=r1`,
  ]);
});

test.each(["instructions", "read_only"])(
  "MCP tools are removed for %s access",
  async (access) => {
    const { onChange } = await loadGroupWithMcpTools();
    fireEvent.change(screen.getByLabelText("Folder access"), {
      target: { value: access },
    });
    expect(
      screen.queryByLabelText("Delegated MCP tools (optional)"),
    ).toBeNull();
    fireEvent.change(screen.getByLabelText("Folder access"), {
      target: { value: "workspace" },
    });
    expect(screen.getByLabelText("Delegated MCP tools (optional)")).toHaveValue(
      "",
    );
    fireEvent.change(screen.getByLabelText("Folder access"), {
      target: { value: access },
    });
    fireEvent.click(screen.getByRole("button", { name: "Apply" }));
    await waitFor(() => expect(onChange).toHaveBeenCalledOnce());
    const folder = onChange.mock.lastCall?.[0]?.folders[0];
    expect(folder).toMatchObject({ access });
    expect(folder).not.toHaveProperty("mcpTools");
  },
);

test("loaded dependencies match folder names regardless of case", () => {
  const onChange = vi.fn();
  render(
    <WorkspaceGroupControl
      path={path}
      group={{
        name: "Product",
        dependsOn: ["API"],
        folders: [
          {
            path: extra,
            name: "api",
            access: "instructions",
            instructions: "off",
          },
        ],
      }}
      onChange={onChange}
    />,
  );
  fireEvent.click(screen.getByTestId("workspace-group-control"));
  fireEvent.click(
    screen.getAllByRole("button", { name: "Advanced settings" })[0]!,
  );
  expect(screen.getByRole("checkbox", { name: "api" })).toBeChecked();
  fireEvent.click(screen.getByRole("button", { name: "Apply" }));
  expect(onChange.mock.lastCall?.[0].dependsOn).toEqual(["api"]);
});

test("a named project can be applied with just the primary folder", () => {
  const onChange = vi.fn();
  const request = vi.fn();
  vi.stubGlobal("fetch", request);
  render(
    <WorkspaceGroupControl path={path} group={null} onChange={onChange} />,
  );
  fireEvent.click(screen.getByTestId("workspace-group-control"));
  const name = screen.getByLabelText("Project name");
  expect(name).toHaveAttribute("placeholder", "e.g. Storefront");
  expect(name).toHaveValue("");
  expect(screen.getByPlaceholderText("Product catalog and cart")).toHaveValue(
    "",
  );
  const apply = screen.getByRole("button", { name: "Apply" });
  const save = screen.getByRole("button", { name: "Save project" });
  fireEvent.change(name, { target: { value: "   " } });
  expect(apply).toBeDisabled();
  expect(save).toBeDisabled();
  fireEvent.change(name, { target: { value: " Catalog " } });
  expect(save).toBeEnabled();
  fireEvent.click(apply);
  expect(onChange).toHaveBeenCalledWith({ name: "Catalog", folders: [] });
  expect(request).not.toHaveBeenCalled();
});

test("a saved project with omitted folders can be applied without rewriting it", async () => {
  const group = { id: "p1", revision: "r1", name: "Next release" };
  const request = vi.fn(async () => Response.json(group));
  vi.stubGlobal("fetch", request);
  const onChange = vi.fn();
  render(
    <WorkspaceGroupControl path={path} group={null} onChange={onChange} />,
  );
  fireEvent.click(screen.getByTestId("workspace-group-control"));
  fireEvent.click(screen.getByRole("button", { name: "Load saved project" }));
  await screen.findByDisplayValue(group.name);
  fireEvent.click(screen.getByRole("button", { name: "Apply" }));
  expect(onChange).toHaveBeenCalledWith({ ...group, folders: [] });
  expect(request).toHaveBeenCalledOnce();
});

test.each([{ name: "Product" }, { name: "Product", folders: [] }])(
  "the locked workspace shows the project name without a zero badge for %j",
  (group) => {
    render(
      <WorkspaceBar
        context={{
          path,
          name: "Store.Front",
          is_git_repo: false,
          is_worktree: false,
          group,
        }}
      />,
    );
    expect(screen.getByTestId("workspace-group-summary")).toHaveTextContent(
      /^Product$/,
    );
  },
);

const loadedGroup: WorkspaceGroup = {
  id: "p1",
  revision: "r1",
  name: "Product",
  folders: [
    { name: "api", path: extra, access: "workspace", instructions: "off" },
  ],
};

test("Apply saves a renamed project from props before selecting the server result", async () => {
  const group = loadedGroup;
  const saved = { ...group, name: "Release", revision: "r2" };
  const fetchGroup = vi.fn(async () => Response.json(saved));
  vi.stubGlobal("fetch", fetchGroup);
  const onChange = vi.fn();
  render(
    <WorkspaceGroupControl path={path} group={group} onChange={onChange} />,
  );
  fireEvent.click(screen.getByTestId("workspace-group-control"));
  fireEvent.change(screen.getByLabelText("Project name"), {
    target: { value: " Release " },
  });
  fireEvent.click(screen.getByRole("button", { name: "Apply" }));
  expect(onChange).not.toHaveBeenCalled();
  expect(screen.getByRole("button", { name: "Apply" })).toBeDisabled();
  await waitFor(() => expect(onChange).toHaveBeenCalledWith(saved));
  expect(fetchGroup).toHaveBeenCalledWith(
    `${endpoint}&expectedRevision=r1`,
    expect.objectContaining({
      method: "PUT",
      body: JSON.stringify({ ...group, name: "Release" }),
    }),
  );
  expect(screen.queryByRole("dialog")).toBeNull();
});

test("refusing to replace another project leaves the draft in the editor", async () => {
  const fetchGroup = vi.fn(async () =>
    Response.json(
      {
        error: { message: "conflict" },
        current: { id: "p1", revision: "r1", name: "Other" },
      },
      { status: 409 },
    ),
  );
  fetchGroup.mockResolvedValueOnce(Response.json({ folders: [] }));
  vi.stubGlobal("fetch", fetchGroup);
  const onChange = vi.fn();
  render(
    <WorkspaceGroupControl
      path={path}
      group={{
        name: "New",
        folders: [
          {
            name: "api",
            path: extra,
            access: "workspace",
            instructions: "off",
          },
        ],
      }}
      onChange={onChange}
    />,
  );
  fireEvent.click(screen.getByTestId("workspace-group-control"));
  fireEvent.click(screen.getByRole("button", { name: "Save project" }));
  expect(await screen.findByText('Replace project "Other"?')).toBeVisible();
  fireEvent.click(screen.getByRole("button", { name: "Cancel" }));
  await waitFor(() =>
    expect(screen.getByRole("button", { name: "Apply" })).toBeEnabled(),
  );
  expect(screen.getByDisplayValue("New")).toBeVisible();
  expect(fetchGroup).toHaveBeenCalledTimes(2);
  expect(onChange).not.toHaveBeenCalled();
});

test("Save refreshes the pending project and Apply reuses that revision without writing twice", async () => {
  const group = loadedGroup;
  const saved = { ...group, name: "Release", revision: "r2" };
  const fetchGroup = vi.fn(async () => Response.json(saved));
  vi.stubGlobal("fetch", fetchGroup);
  const onChange = vi.fn();
  render(
    <WorkspaceGroupControl path={path} group={group} onChange={onChange} />,
  );
  fireEvent.click(screen.getByTestId("workspace-group-control"));
  fireEvent.change(screen.getByLabelText("Project name"), {
    target: { value: "Release" },
  });
  fireEvent.click(screen.getByRole("button", { name: "Save project" }));
  await screen.findByText("Project saved for this folder.");
  expect(onChange).toHaveBeenCalledWith(saved);
  fireEvent.click(screen.getByRole("button", { name: "Apply" }));
  expect(screen.queryByRole("dialog")).toBeNull();
  expect(fetchGroup).toHaveBeenCalledOnce();
  expect(onChange).toHaveBeenLastCalledWith(saved);
});

test("a failed Apply keeps the edited project available for retry", async () => {
  vi.stubGlobal("fetch", async () =>
    Response.json({ error: { message: "Write failed" } }, { status: 500 }),
  );
  const onChange = vi.fn();
  render(
    <WorkspaceGroupControl
      path={path}
      group={loadedGroup}
      onChange={onChange}
    />,
  );
  fireEvent.click(screen.getByTestId("workspace-group-control"));
  fireEvent.change(screen.getByLabelText("Project name"), {
    target: { value: "Release" },
  });
  fireEvent.click(screen.getByRole("button", { name: "Apply" }));
  expect(await screen.findByRole("alert")).toHaveTextContent("Write failed");
  expect(screen.getByDisplayValue("Release")).toBeEnabled();
  expect(onChange).not.toHaveBeenCalled();
});

test("removing the last extra folder saves the same project without dangling dependencies", async () => {
  const group = { ...loadedGroup, dependsOn: ["api"] };
  const saved = { id: group.id, name: group.name, revision: "r2" };
  const request = vi.fn(async () => Response.json(saved));
  vi.stubGlobal("fetch", request);
  const onChange = vi.fn();
  render(
    <WorkspaceGroupControl path={path} group={group} onChange={onChange} />,
  );
  fireEvent.click(screen.getByTestId("workspace-group-control"));
  fireEvent.click(screen.getByRole("button", { name: "Remove api" }));
  fireEvent.click(screen.getByRole("button", { name: "Save project" }));
  expect(request).toHaveBeenCalledWith(
    `${endpoint}&expectedRevision=r1`,
    expect.objectContaining({
      method: "PUT",
      body: JSON.stringify({ ...group, folders: [], dependsOn: [] }),
    }),
  );
  await waitFor(() =>
    expect(onChange).toHaveBeenCalledWith({ ...saved, folders: [] }),
  );
});

test("export from a saved project editor retains its unsaved edits", () => {
  const group: WorkspaceGroup = {
    id: "saved-id",
    name: "Product",
    folders: [],
  };
  const listener = vi.fn();
  window.addEventListener("coddy:export-project", listener);
  try {
    render(
      <WorkspaceGroupControl path={path} group={group} onChange={vi.fn()} />,
    );
    fireEvent.click(screen.getByTestId("workspace-group-control"));
    fireEvent.change(screen.getByLabelText("Project name"), {
      target: { value: "Unsaved" },
    });
    fireEvent.click(screen.getByRole("button", { name: "Export project" }));
    expect(listener).toHaveBeenCalledWith(
      expect.objectContaining({ detail: "saved-id" }),
    );
    expect(screen.getByLabelText("Project name")).toHaveValue("Unsaved");
  } finally {
    window.removeEventListener("coddy:export-project", listener);
  }
});
