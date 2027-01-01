import {
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
} from "@testing-library/react";
import { afterEach, expect, it, vi } from "vitest";
import { ProjectCopyControls } from "./ProjectCopyControls";

afterEach(cleanup);

it("does not show copy controls for an unavailable project", async () => {
  const request = vi
    .fn()
    .mockResolvedValue(new Response(null, { status: 404 }));
  render(
    <ProjectCopyControls id="p/q" request={request} onChanged={vi.fn()} />,
  );
  await waitFor(() =>
    expect(request).toHaveBeenCalledWith(
      "/coddy/projects/p%2Fq/copy",
      expect.objectContaining({ signal: expect.any(AbortSignal) }),
    ),
  );
  expect(screen.queryByText("Restored files on this device")).toBeNull();
});

it("forgets only after confirmation and sends the reviewed revision", async () => {
  const request = vi
    .fn()
    .mockResolvedValueOnce(
      Response.json({
        revision: "rev",
        location: "/copies/main",
        roots: 1,
        files: 2,
        bytes: 42,
        chats: 3,
        shared: 0,
      }),
    )
    .mockResolvedValueOnce(new Response(null, { status: 204 }));
  const onChanged = vi.fn();
  render(
    <ProjectCopyControls id="p" request={request} onChanged={onChanged} />,
  );
  const button = await screen.findByRole("button", {
    name: "Forget saved entry",
  });
  expect(button).toHaveClass("confirm-dialog-btn");
  fireEvent.click(button);
  expect(
    screen.getByRole("button", { name: "Confirm forgetting" }),
  ).toHaveClass("confirm-dialog-btn--danger");
  fireEvent.click(screen.getByRole("button", { name: "Cancel" }));
  expect(request).toHaveBeenCalledTimes(1);
  fireEvent.click(screen.getByRole("button", { name: "Forget saved entry" }));
  fireEvent.click(screen.getByRole("button", { name: "Confirm forgetting" }));
  await waitFor(() => expect(onChanged).toHaveBeenCalledTimes(1));
  expect(request).toHaveBeenLastCalledWith(
    "/coddy/projects/p/copy?revision=rev&confirm=forget",
    expect.objectContaining({ method: "DELETE" }),
  );
});

it("does not reset confirmation when History refreshes the same request scope", async () => {
  const request = vi.fn(async () =>
    Response.json({
      revision: "rev",
      location: "/copies/main",
      roots: 1,
      files: 1,
      bytes: 5,
      chats: 0,
      shared: 0,
    }),
  );
  const view = () => (
    <ProjectCopyControls id="p" request={() => request()} onChanged={vi.fn()} />
  );
  const { rerender } = render(view());
  fireEvent.click(
    await screen.findByRole("button", { name: "Forget saved entry" }),
  );
  rerender(view());
  expect(request).toHaveBeenCalledOnce();
  expect(
    screen.getByRole("button", { name: "Confirm forgetting" }),
  ).toBeVisible();
});
