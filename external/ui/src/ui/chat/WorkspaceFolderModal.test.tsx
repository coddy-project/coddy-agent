import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import {
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
} from "@testing-library/react";
import React from "react";
import { WorkspaceFolderModal } from "./WorkspaceFolderModal";
import { setLocale } from "../i18n/i18n";

const rootListing = {
  path: "/workspace",
  parent: "/",
  folders: [
    { name: "visible", path: "/workspace/visible" },
    {
      name: "directory-link",
      path: "/workspace/directory-link",
      symlink: true,
      target: "/targets/project",
    },
  ],
};

const filterListing = {
  path: "/workspace",
  parent: "/",
  folders: [
    { name: "comfy_api", path: "/workspace/comfy_api" },
    { name: "comfy_api_nodes", path: "/workspace/comfy_api_nodes" },
    { name: "ComfyUI", path: "/workspace/ComfyUI" },
    { name: "other", path: "/workspace/other" },
  ],
};

function jsonResponse(body: unknown) {
  return Promise.resolve(new Response(JSON.stringify(body), { status: 200 }));
}

function renderModal() {
  const props = {
    open: true,
    startPath: "/workspace",
    onClose: vi.fn(),
    onPick: vi.fn(),
  };
  render(<WorkspaceFolderModal {...props} />);
  return props;
}

function renderFilterModal() {
  vi.stubGlobal(
    "fetch",
    vi.fn(() => jsonResponse(filterListing)),
  );
  return renderModal();
}

function openFilter() {
  fireEvent.click(screen.getByTestId("workspace-modal-filter-toggle"));
  return screen.getByTestId("workspace-modal-filter");
}

beforeEach(() => {
  setLocale("en");
});

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
  setLocale("en");
});

describe("WorkspaceFolderModal", () => {
  it("reloads with show_hidden and mutes hidden folders when requested", async () => {
    const fetch = vi.fn((url: string) => {
      if (url.includes("show_hidden=true")) {
        return jsonResponse({
          ...rootListing,
          folders: [
            ...rootListing.folders,
            { name: ".private", path: "/workspace/.private", hidden: true },
          ],
        });
      }
      return jsonResponse(rootListing);
    });
    vi.stubGlobal("fetch", fetch);
    renderModal();

    await screen.findByTestId("workspace-modal-row-visible");
    const toggle = screen.getByTestId("workspace-modal-show-hidden");
    const actions = screen.getByTestId("workspace-modal-actions");
    expect(actions).toContainElement(toggle.closest("label"));
    expect(actions.firstElementChild).toBe(
      screen.getByTestId("workspace-modal-new-folder"),
    );
    expect(actions.children[1]).toBe(toggle.closest("label"));
    expect(toggle).toHaveAttribute("role", "switch");
    expect(toggle).toHaveAttribute("aria-checked", "false");
    // The scheduler's plus glyph on its colours (shared CSS rules), not a "+"
    // typed into a text button.
    expect(
      screen.getByTestId("workspace-modal-new-folder").querySelector("svg"),
    ).not.toBeNull();
    expect(screen.getByTestId("workspace-modal-new-folder")).toHaveClass(
      "workspace-modal-btn--add",
    );
    expect(screen.getByTestId("workspace-modal-new-folder")).toHaveAttribute(
      "title",
      "New folder",
    );
    fireEvent.click(toggle);

    await screen.findByTestId("workspace-modal-row-.private");
    expect(fetch).toHaveBeenLastCalledWith(
      "/coddy/workspace/folders?path=%2Fworkspace&show_hidden=true",
    );
    expect(
      screen.getByTestId("workspace-modal-row-.private").className,
    ).toContain("workspace-modal-row--hidden");
  });

  it("labels a directory symlink with its target and follows its path", async () => {
    const fetch = vi.fn((url: string) => {
      if (url.includes("directory-link")) {
        return jsonResponse({
          path: "/targets/project",
          parent: "/targets",
          folders: [],
        });
      }
      return jsonResponse(rootListing);
    });
    vi.stubGlobal("fetch", fetch);
    renderModal();

    const row = await screen.findByTestId("workspace-modal-row-directory-link");
    expect(row).toHaveTextContent("directory-link");
    expect(row).toHaveTextContent("→ /targets/project");
    // A link wears the folder glyph with an arrow cut out of it; a plain folder
    // does not.
    expect(
      row.querySelector(".workspace-modal-symlink-icon svg"),
    ).not.toBeNull();
    expect(
      screen
        .getByTestId("workspace-modal-row-visible")
        .querySelector(".workspace-modal-symlink-icon"),
    ).toBeNull();
    fireEvent.click(row);

    await waitFor(() =>
      expect(fetch).toHaveBeenLastCalledWith(
        "/coddy/workspace/folders?path=%2Fworkspace%2Fdirectory-link",
      ),
    );
    await waitFor(() =>
      expect(screen.getByTestId("workspace-modal-path")).toHaveValue(
        "/targets/project",
      ),
    );
  });

  it("toggles the folder filter next to the path", async () => {
    renderFilterModal();
    await screen.findByTestId("workspace-modal-row-other");
    const toggle = screen.getByRole("button", { name: "Filter folders" });
    expect(toggle).toHaveAttribute("aria-expanded", "false");
    expect(screen.getByRole("textbox")).toHaveValue("/workspace");
    const filter = openFilter();
    expect(toggle).toHaveAttribute("aria-expanded", "true");
    expect(filter).toHaveFocus();
    fireEvent.change(filter, { target: { value: "comfy" } });
    expect(screen.queryByTestId("workspace-modal-row-other")).toBeNull();
    toggle.focus();
    fireEvent.keyDown(toggle, { key: "/" });
    expect(filter).toHaveFocus();
    expect(filter).toHaveValue("comfy");
    fireEvent.click(toggle);
    expect(toggle).toHaveAttribute("aria-expanded", "false");
    expect(filter).not.toBeInTheDocument();
    expect(screen.getByTestId("workspace-modal-row-other")).toBeInTheDocument();
    expect(openFilter()).toHaveValue("");
  });

  it("filters the listed folders by name as the operator types", async () => {
    renderFilterModal();

    await screen.findByTestId("workspace-modal-row-comfy_api_nodes");
    const filter = openFilter();
    expect(filter).toHaveAttribute("placeholder", "Filter folders");
    expect(filter).toHaveAttribute("aria-label", "Filter folders");

    const namesAfter = (value: string) => {
      fireEvent.change(filter, { target: { value } });
      return screen
        .queryAllByTestId(/^workspace-modal-row-/)
        .map((row) => row.textContent);
    };
    expect(namesAfter("COMFY_API")).toEqual(["comfy_api", "comfy_api_nodes"]);
    expect(namesAfter("PI_NODE")).toEqual(["comfy_api_nodes"]);
    expect(namesAfter(" comfy ")).toEqual([
      "comfy_api",
      "comfy_api_nodes",
      "ComfyUI",
    ]);
    expect(screen.queryByRole("button", { name: "Clear filter" })).toBeNull();
    // Match the name only, not the common path prefix.
    expect(namesAfter("workspace/comfy")).toEqual([]);
    expect(screen.getByRole("status")).toHaveTextContent("No folders match");
    expect(screen.getByTestId("workspace-modal-up")).toBeInTheDocument();
    expect(screen.getByTestId("workspace-modal-path")).toHaveValue(
      "/workspace",
    );
    expect(namesAfter("")).toEqual(filterListing.folders.map((f) => f.name));
    expect(screen.getByRole("status")).toBeEmptyDOMElement();
  });

  it("resets the filter when the browsed directory changes", async () => {
    const fetch = vi.fn((url: string) => {
      if (url.includes("comfy_api_nodes")) {
        return jsonResponse({
          path: "/workspace/comfy_api_nodes",
          parent: "/workspace",
          folders: [
            { name: "inside", path: "/workspace/comfy_api_nodes/inside" },
          ],
        });
      }
      return jsonResponse(filterListing);
    });
    vi.stubGlobal("fetch", fetch);
    renderModal();

    await screen.findByTestId("workspace-modal-row-comfy_api_nodes");
    fireEvent.change(openFilter(), {
      target: { value: "comfy" },
    });
    fireEvent.click(screen.getByTestId("workspace-modal-row-comfy_api_nodes"));

    await screen.findByTestId("workspace-modal-row-inside");
    expect(screen.queryByTestId("workspace-modal-filter")).toBeNull();
    expect(screen.getByTestId("workspace-modal-path")).toHaveValue(
      "/workspace/comfy_api_nodes",
    );
  });

  it("keeps the filter when Show hidden re-lists the same directory", async () => {
    const fetch = vi.fn((url: string) => {
      if (url.includes("show_hidden=true")) {
        return jsonResponse({
          ...filterListing,
          folders: [
            ...filterListing.folders,
            {
              name: "comfy_hidden",
              path: "/workspace/comfy_hidden",
              hidden: true,
            },
          ],
        });
      }
      return jsonResponse(filterListing);
    });
    vi.stubGlobal("fetch", fetch);
    renderModal();

    await screen.findByTestId("workspace-modal-row-comfy_api_nodes");
    const filter = openFilter();
    fireEvent.change(filter, { target: { value: "comfy" } });
    expect(screen.queryByTestId("workspace-modal-row-other")).toBeNull();

    // The toggle re-lists the directory the dialog already shows, so the
    // typed query stays and now also matches the hidden folder it reveals.
    fireEvent.click(screen.getByTestId("workspace-modal-show-hidden"));
    await screen.findByTestId("workspace-modal-row-comfy_hidden");
    expect(filter).toHaveValue("comfy");
    expect(screen.queryByTestId("workspace-modal-row-other")).toBeNull();
  });

  it("shows all folders for whitespace and folds the empty field on Escape", async () => {
    const props = renderFilterModal();
    await screen.findByTestId("workspace-modal-row-other");
    const filter = openFilter();
    fireEvent.change(filter, { target: { value: "   " } });
    expect(screen.getAllByTestId(/^workspace-modal-row-/)).toHaveLength(
      filterListing.folders.length,
    );
    fireEvent.keyDown(filter, { key: "Escape" });
    expect(props.onClose).not.toHaveBeenCalled();
    expect(filter).not.toBeInTheDocument();
  });

  it("shows drive rows without a filter on the drives level", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(() =>
        jsonResponse({
          path: ":drives:",
          parent: ":drives:",
          drives: true,
          folders: [
            { name: "C:", path: "C:\\" },
            { name: "H:", path: "H:\\" },
          ],
        }),
      ),
    );
    renderModal();

    expect(await screen.findByTestId("workspace-modal-row-C:")).not.toBeNull();
    expect(screen.getByTestId("workspace-modal-row-H:")).not.toBeNull();
    expect(screen.queryByTestId("workspace-modal-filter-toggle")).toBeNull();
    expect(fireEvent.keyDown(screen.getByRole("dialog"), { key: "/" })).toBe(
      true,
    );
    expect(screen.queryByTestId("workspace-modal-filter")).toBeNull();
  });

  it("says No drives rather than No folders match on an empty drives level", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(() =>
        jsonResponse({
          path: ":drives:",
          parent: ":drives:",
          drives: true,
          folders: [],
        }),
      ),
    );
    renderModal();

    await waitFor(() =>
      expect(screen.getByTestId("workspace-modal-no-match")).toHaveTextContent(
        "No drives",
      ),
    );
    expect(screen.queryByTestId("workspace-modal-filter")).toBeNull();
  });

  it("folds the new folder row on Escape, then clears the filter, then closes the browser", async () => {
    const props = renderFilterModal();
    await screen.findByTestId("workspace-modal-row-comfy_api_nodes");
    const filter = openFilter();
    fireEvent.change(filter, { target: { value: "comfy" } });
    expect(screen.queryByTestId("workspace-modal-row-other")).toBeNull();

    // Open the new-folder row over the active filter.
    fireEvent.click(screen.getByTestId("workspace-modal-new-folder"));
    expect(
      screen.getByTestId("workspace-modal-new-folder-name"),
    ).not.toBeNull();

    // First Escape (the global capture listener): only the row folds; the
    // filter and the dialog stay.
    fireEvent.keyDown(document.body, { key: "Escape" });
    expect(screen.queryByTestId("workspace-modal-new-folder-name")).toBeNull();
    expect(filter).toHaveValue("comfy");
    expect(screen.getByTestId("workspace-folder-modal")).not.toBeNull();
    expect(props.onClose).not.toHaveBeenCalled();

    // Second Escape clears the filter; the dialog still stays open.
    filter.focus();
    fireEvent.keyDown(filter, { key: "Escape" });
    expect(filter).not.toBeInTheDocument();
    expect(screen.getByTestId("workspace-modal-filter-toggle")).toHaveFocus();
    expect(screen.getByTestId("workspace-modal-row-other")).not.toBeNull();
    expect(screen.getByTestId("workspace-folder-modal")).not.toBeNull();
    expect(props.onClose).not.toHaveBeenCalled();

    // Third Escape closes the dialog, exactly once.
    fireEvent.keyDown(document.body, { key: "Escape" });
    expect(props.onClose).toHaveBeenCalledTimes(1);
  });

  it("does not fetch per keystroke while filtering", async () => {
    const fetch = vi.fn(() => jsonResponse(filterListing));
    vi.stubGlobal("fetch", fetch);
    renderModal();

    await screen.findByTestId("workspace-modal-row-comfy_api_nodes");
    const callsAfterLoad = fetch.mock.calls.length;
    const filter = openFilter();
    for (const value of ["c", "co", "com", "comfy", "comfy_", "zzz", ""]) {
      fireEvent.change(filter, { target: { value } });
    }
    expect(fetch.mock.calls.length).toBe(callsAfterLoad);
  });

  it("keeps text typed before the first listing arrives", async () => {
    renderFilterModal();
    const filter = openFilter();
    fireEvent.change(filter, { target: { value: "comfy" } });
    await screen.findByTestId("workspace-modal-row-ComfyUI");
    expect(filter).toHaveValue("comfy");
    expect(screen.queryByTestId("workspace-modal-row-other")).toBeNull();
  });

  it("clears the query when a typed path supersedes the initial request", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn((url: string) =>
        jsonResponse(
          url.includes("empty")
            ? { path: "/empty", parent: "/", folders: [] }
            : filterListing,
        ),
      ),
    );
    renderModal();
    const filter = openFilter();
    fireEvent.change(filter, { target: { value: "comfy" } });
    const path = screen.getByTestId("workspace-modal-path");
    fireEvent.change(path, { target: { value: "/empty" } });
    fireEvent.keyDown(path, { key: "Enter" });
    await screen.findByText("No subfolders");
    expect(filter).not.toBeInTheDocument();
    expect(path).toHaveValue("/empty");
  });

  it("honours Show hidden even before the first listing arrives", async () => {
    const fetch = vi.fn(() => jsonResponse(filterListing));
    vi.stubGlobal("fetch", fetch);
    renderModal();
    fireEvent.click(screen.getByTestId("workspace-modal-show-hidden"));
    await screen.findByTestId("workspace-modal-row-other");
    expect(fetch).toHaveBeenLastCalledWith(
      "/coddy/workspace/folders?path=%2Fworkspace&show_hidden=true",
    );
  });

  it("focuses the folder filter on slash", async () => {
    renderFilterModal();
    await screen.findByTestId("workspace-modal-row-other");
    expect(fireEvent.keyDown(document.body, { key: "/" })).toBe(true);
    const dialog = screen.getByRole("dialog");
    for (const modifier of [
      { ctrlKey: true },
      { metaKey: true },
      { altKey: true },
      { isComposing: true },
      { keyCode: 229 },
    ]) {
      expect(fireEvent.keyDown(dialog, { key: "/", ...modifier })).toBe(true);
    }
    expect(screen.queryByTestId("workspace-modal-filter")).toBeNull();
    expect(fireEvent.keyDown(dialog, { key: "/" })).toBe(false);
    const filter = screen.getByTestId("workspace-modal-filter");
    expect(filter).toHaveFocus();
    expect(filter).toHaveValue("");
  });

  it("leaves slash in the path, filter and new-folder name fields", async () => {
    renderFilterModal();
    await screen.findByTestId("workspace-modal-row-other");
    fireEvent.click(screen.getByTestId("workspace-modal-new-folder"));
    openFilter();
    const fields = screen.getAllByRole("textbox");
    expect(fields).toHaveLength(3);
    for (const field of fields) {
      field.focus();
      expect(fireEvent.keyDown(field, { key: "/" })).toBe(true);
      expect(field).toHaveFocus();
    }
  });

  it("reopens with the filter collapsed after closing with focus in the filter", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(() => jsonResponse(filterListing)),
    );
    const modal = (open: boolean) => (
      <WorkspaceFolderModal
        open={open}
        startPath="/workspace"
        onClose={vi.fn()}
        onPick={vi.fn()}
      />
    );
    const view = render(modal(true));
    await screen.findByTestId("workspace-modal-row-other");
    const filter = openFilter();
    filter.focus();
    fireEvent.change(filter, { target: { value: "zzz" } });
    view.rerender(modal(false));
    view.rerender(modal(true));
    await screen.findByTestId("workspace-modal-row-other");
    expect(screen.queryByTestId("workspace-modal-filter")).toBeNull();
    expect(openFilter()).toHaveValue("");
    expect(screen.getByText("/")).toBeInTheDocument();
  });
});
