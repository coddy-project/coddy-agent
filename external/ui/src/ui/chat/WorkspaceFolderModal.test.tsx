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

  it("filters the listed folders by name as the operator types", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(() => jsonResponse(filterListing)),
    );
    renderModal();

    await screen.findByTestId("workspace-modal-row-comfy_api_nodes");
    const filter = screen.getByTestId("workspace-modal-filter");
    expect(filter).toHaveAttribute("placeholder", "Filter folders");
    expect(filter).toHaveAttribute("aria-label", "Filter folders");

    // Case-insensitive substring, the same semantics as the recent filter:
    // an upper-case query still finds the lower-case names.
    fireEvent.change(filter, { target: { value: "COMFY_API" } });
    expect(screen.getByTestId("workspace-modal-row-comfy_api")).not.toBeNull();
    expect(
      screen.getByTestId("workspace-modal-row-comfy_api_nodes"),
    ).not.toBeNull();
    expect(screen.queryByTestId("workspace-modal-row-ComfyUI")).toBeNull();
    expect(screen.queryByTestId("workspace-modal-row-other")).toBeNull();
    // Going up stays available under a filter.
    expect(screen.getByTestId("workspace-modal-up")).not.toBeNull();

    // Interior substring, not prefix: "PI_NODE" occurs only inside
    // comfy_api_nodes — never as the start of comfy_api — and the
    // upper-case query still matches the lower-case name.
    fireEvent.change(filter, { target: { value: "PI_NODE" } });
    expect(
      screen.queryByTestId("workspace-modal-row-comfy_api_nodes"),
    ).not.toBeNull();
    expect(screen.queryByTestId("workspace-modal-row-comfy_api")).toBeNull();
    expect(screen.queryByTestId("workspace-modal-row-ComfyUI")).toBeNull();
    expect(screen.queryByTestId("workspace-modal-row-other")).toBeNull();

    // The other case direction: a lower-case query finds the mixed-case name.
    fireEvent.change(filter, { target: { value: "comfy" } });
    expect(screen.getByTestId("workspace-modal-row-ComfyUI")).not.toBeNull();
    expect(screen.getByTestId("workspace-modal-row-comfy_api")).not.toBeNull();
    expect(screen.queryByTestId("workspace-modal-row-other")).toBeNull();

    // Matching is by folder name only: a query present in every path but in
    // no name shows the no-match line rather than the folders.
    fireEvent.change(filter, { target: { value: "workspace/comfy" } });
    expect(screen.getByTestId("workspace-modal-no-match")).toHaveTextContent(
      "No folders match",
    );
    expect(screen.queryByTestId("workspace-modal-row-comfy_api")).toBeNull();
    expect(screen.queryByTestId("workspace-modal-row-ComfyUI")).toBeNull();

    // A query with no match says so instead of leaving a blank list.
    fireEvent.change(filter, { target: { value: "zzz" } });
    expect(screen.getByTestId("workspace-modal-no-match")).toHaveTextContent(
      "No folders match",
    );
    expect(screen.queryByText("No subfolders")).toBeNull();

    // Clearing by deleting the text restores the full listing; there is no
    // clear button any more.
    expect(screen.queryByTestId("workspace-modal-filter-clear")).toBeNull();
    expect(screen.queryByRole("button", { name: "Clear filter" })).toBeNull();
    fireEvent.change(filter, { target: { value: "" } });
    expect(screen.getByTestId("workspace-modal-row-other")).not.toBeNull();
    expect(screen.getByTestId("workspace-modal-row-comfy_api")).not.toBeNull();
    expect(screen.getByTestId("workspace-modal-row-ComfyUI")).not.toBeNull();
    expect(filter).toHaveValue("");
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
    fireEvent.change(screen.getByTestId("workspace-modal-filter"), {
      target: { value: "comfy" },
    });
    fireEvent.click(screen.getByTestId("workspace-modal-row-comfy_api_nodes"));

    await screen.findByTestId("workspace-modal-row-inside");
    expect(screen.getByTestId("workspace-modal-filter")).toHaveValue("");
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
    const filter = screen.getByTestId("workspace-modal-filter");
    fireEvent.change(filter, { target: { value: "comfy" } });
    expect(screen.queryByTestId("workspace-modal-row-other")).toBeNull();

    // The toggle re-lists the directory the dialog already shows, so the
    // typed query stays and now also matches the hidden folder it reveals.
    fireEvent.click(screen.getByTestId("workspace-modal-show-hidden"));
    await screen.findByTestId("workspace-modal-row-comfy_hidden");
    expect(filter).toHaveValue("comfy");
    expect(screen.queryByTestId("workspace-modal-row-other")).toBeNull();
  });

  it("lets Escape clear the filter before it closes the dialog", async () => {
    const props = {
      open: true,
      startPath: "/workspace",
      onClose: vi.fn(),
      onPick: vi.fn(),
    };
    vi.stubGlobal(
      "fetch",
      vi.fn(() => jsonResponse(filterListing)),
    );
    render(<WorkspaceFolderModal {...props} />);

    await screen.findByTestId("workspace-modal-row-comfy_api_nodes");
    const filter = screen.getByTestId("workspace-modal-filter");
    fireEvent.change(filter, { target: { value: "zzz" } });
    expect(screen.getByTestId("workspace-modal-no-match")).not.toBeNull();

    fireEvent.keyDown(filter, { key: "Escape" });
    expect(filter).toHaveValue("");
    expect(screen.getByTestId("workspace-modal-row-other")).not.toBeNull();
    expect(props.onClose).not.toHaveBeenCalled();

    // A second Escape, with nothing left to clear, closes the dialog.
    fireEvent.keyDown(filter, { key: "Escape" });
    expect(props.onClose).toHaveBeenCalledTimes(1);
  });

  it("treats a whitespace-only query as empty and trims a padded query", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(() => jsonResponse(filterListing)),
    );
    const props = renderModal();
    await screen.findByTestId("workspace-modal-row-comfy_api_nodes");
    const filter = screen.getByTestId("workspace-modal-filter");

    // A padded query matches by its trimmed value.
    fireEvent.change(filter, { target: { value: " comfy " } });
    expect(screen.getByTestId("workspace-modal-row-ComfyUI")).not.toBeNull();
    expect(screen.queryByTestId("workspace-modal-row-other")).toBeNull();

    // Whitespace only: the full list stays, there is no clear button, and
    // Escape closes the dialog instead of being consumed by a step.
    fireEvent.change(filter, { target: { value: "   " } });
    expect(screen.getByTestId("workspace-modal-row-other")).not.toBeNull();
    expect(screen.getByTestId("workspace-modal-row-comfy_api")).not.toBeNull();
    expect(screen.getByTestId("workspace-modal-row-ComfyUI")).not.toBeNull();
    expect(screen.queryByTestId("workspace-modal-filter-clear")).toBeNull();
    expect(screen.queryByRole("button", { name: "Clear filter" })).toBeNull();

    fireEvent.keyDown(document.body, { key: "Escape" });
    expect(props.onClose).toHaveBeenCalledTimes(1);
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

  it("closes the new folder modal on Escape, then clears the filter, then closes the browser", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(() => jsonResponse(filterListing)),
    );
    const props = renderModal();
    await screen.findByTestId("workspace-modal-row-comfy_api_nodes");
    const filter = screen.getByTestId("workspace-modal-filter");
    fireEvent.change(filter, { target: { value: "comfy" } });
    expect(screen.queryByTestId("workspace-modal-row-other")).toBeNull();

    // Open the new-folder modal over the active filter.
    fireEvent.click(screen.getByTestId("workspace-modal-new-folder"));
    expect(
      screen.getByTestId("workspace-modal-new-folder-name"),
    ).not.toBeNull();

    // First Escape: GitDialog owns it and closes only the modal; the
    // filter and the browser stay.
    fireEvent.keyDown(document.body, { key: "Escape" });
    expect(screen.queryByTestId("workspace-modal-create-form")).toBeNull();
    expect(screen.queryByTestId("workspace-modal-new-folder-name")).toBeNull();
    expect(filter).toHaveValue("comfy");
    expect(screen.getByTestId("workspace-folder-modal")).not.toBeNull();
    expect(props.onClose).not.toHaveBeenCalled();

    // Second Escape clears the filter; the dialog still stays open.
    fireEvent.keyDown(document.body, { key: "Escape" });
    expect(filter).toHaveValue("");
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
    const filter = screen.getByTestId("workspace-modal-filter");
    for (const value of ["c", "co", "com", "comfy", "comfy_", "zzz", ""]) {
      fireEvent.change(filter, { target: { value } });
    }
    expect(fetch.mock.calls.length).toBe(callsAfterLoad);
  });

  // "/" puts the cursor in the filter from anywhere outside a text field,
  // and the "/" badge advertising it shows only while the field is empty
  // and unfocused. The keypress itself never lands in the filter value.
  it("focuses the folder filter on slash", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(() => jsonResponse(filterListing)),
    );
    renderModal();
    await screen.findByTestId("workspace-modal-row-other");
    const filter = screen.getByTestId("workspace-modal-filter");
    const badge = document.querySelector(".workspace-modal-filter-kbd");
    expect(badge).not.toBeNull();
    expect(badge?.textContent).toBe("/");
    expect(screen.queryByTestId("workspace-modal-filter-clear")).toBeNull();
    expect(screen.queryByRole("button", { name: "Clear filter" })).toBeNull();
    fireEvent.keyDown(document.body, { key: "/" });
    expect(filter).toHaveFocus();
    expect(filter).toHaveValue("");
    expect(document.querySelector(".workspace-modal-filter-kbd")).toBeNull();
  });

  it("does not steal slash from the path field", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(() => jsonResponse(filterListing)),
    );
    renderModal();
    await screen.findByTestId("workspace-modal-row-other");
    const path = screen.getByTestId("workspace-modal-path");
    const filter = screen.getByTestId("workspace-modal-filter");
    path.focus();
    expect(path).toHaveFocus();
    fireEvent.keyDown(document.body, { key: "/" });
    expect(filter).not.toHaveFocus();
    expect(path).toHaveFocus();
  });
});
