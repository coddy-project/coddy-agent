import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, expect, test, vi } from "vitest";
import { useExtensionSlots } from "./ExtensionSlots";
import { slotItems, type SlotContribution, type SlotContext } from "./slots";
import { ExtensionRuntime, type ExtensionAPI } from "./runtime";
const { host } = vi.hoisted(() => ({
  host: {} as { runtime?: ExtensionRuntime },
}));
vi.mock("./ExtensionsProvider", () => ({ useExtensions: () => host }));
vi.mock("../files/FilePreview", () => ({
  FilePreview: ({ path }: { path: string }) => <span>{path}</span>,
}));
afterEach(() => {
  cleanup();
  host.runtime?.stop();
  vi.restoreAllMocks();
});
const ctx: SlotContext = {
  sessionId: "s",
  title: "Example",
  workspace: "/repo",
  branch: "main",
  generating: false,
  runningTasks: 1,
  changes: [{ path: "a.txt", status: "modified", additions: 3, deletions: 1 }],
};
const open = vi.fn();
function Stand() {
  const ui = useExtensionSlots(ctx, { session: open }, 1);
  return (
    <>
      {ui.region("workspace.left")}
      {ui.region("home.welcome", "Stock")}
      {ui.region("workspace.right")}
    </>
  );
}
test("a broken welcome falls back, workspace tabs and host actions use data only", () => {
  const runtime = (host.runtime = new ExtensionRuntime(vi.fn(), vi.fn()));
  const api = { signal: new AbortController().signal } as ExtensionAPI;
  const add = (
    slot: SlotContribution["slot"],
    id: string,
    view: SlotContribution["view"],
    readFiles = false,
  ) =>
    runtime.slots.register(
      "demo",
      api,
      { id, title: id, slot, view, readFiles },
      () => {},
    );
  vi.spyOn(console, "warn").mockImplementation(() => {});
  add("home.welcome", "bad", () => {
    throw Error();
  });
  add("workspace.left", "projects", (s) => [
    {
      type: "button",
      label: "Latest " + s.changes.length,
      action: { session: "other" },
    },
  ]);
  add("workspace.right", "tools", () => [
    { type: "button", label: "Inspect", action: { tab: "review" } },
  ]);
  add(
    "workspace.right",
    "review",
    (s) => [{ type: "file", path: s.changes[0]!.path }],
    true,
  );
  render(<Stand />);
  expect(screen.getByText("Stock")).toBeTruthy();
  fireEvent.click(screen.getByText("Latest 0"));
  expect(open).toHaveBeenCalledWith("other");
  fireEvent.click(screen.getByText("Inspect"));
  expect(screen.getByText("a.txt")).toBeTruthy();
});
test("slot trees enforce workspace scope, path boundaries and a depth limit", () => {
  const file = (path: string): SlotContribution => ({
    id: "test",
    title: "review",
    slot: "workspace.right",
    view: () => [{ type: "file", path }],
  });
  expect(() => slotItems(file("x"), ctx, false)).toThrow();
  expect(() => slotItems(file("../x"), ctx, true)).toThrow();
  expect(() =>
    slotItems(file("x"), { ...ctx, sessionId: null }, true),
  ).toThrow();
  for (const action of [{ session: "../other" }, { tab: "other/preview" }]) {
    expect(() =>
      slotItems(
        { ...file("x"), view: () => [{ type: "button", label: "Go", action }] },
        ctx,
        true,
      ),
    ).toThrow();
  }
  const tree: import("./slots").SlotItem[] = [];
  tree.push({ type: "group", title: "cyclic", items: tree });
  expect(() =>
    slotItems({ ...file("x"), view: () => tree }, ctx, true),
  ).toThrow();
});
