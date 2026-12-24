import React from "react";
import {
  act,
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
} from "@testing-library/react";
import { afterEach, expect, test, vi } from "vitest";
import { schedulerCreateJob, schedulerGetJob, schedulerPatchJob } from "./api";
import { ConfirmProvider } from "../components/useConfirm";
import { SchedulerJobEditorSheet } from "./SchedulerJobEditorSheet";

vi.mock("./api", () => ({
  schedulerGetJob: vi.fn(() =>
    Promise.resolve({
      ok: true,
      data: {
        job_id: "demo",
        description: "",
        schedule: "0 * * * *",
        body: "hello",
        cwd: "",
        model: "",
        mode: "agent",
        paused: false,
        running: false,
      },
    }),
  ),
  schedulerPatchJob: vi.fn(() => Promise.resolve({ ok: true })),
  schedulerCreateJob: vi.fn(() => Promise.resolve({ ok: true, job_id: "new" })),
  schedulerDeleteJob: vi.fn(() => Promise.resolve({ ok: true })),
  schedulerPauseJob: vi.fn(() => Promise.resolve({ ok: true })),
  schedulerResumeJob: vi.fn(() => Promise.resolve({ ok: true })),
}));

afterEach(() => {
  cleanup();
  vi.useRealTimers();
  vi.clearAllMocks();
});

test("body markdown wrap keeps editor spacing hook class for layout CSS", async () => {
  render(
    <ConfirmProvider>
      <SchedulerJobEditorSheet
        open
        mode="edit"
        jobId="demo"
        availableModels={["m"]}
        currentCwd="/tmp"
        onClose={() => {}}
        onSaved={() => {}}
        onDeleted={() => {}}
      />
    </ConfirmProvider>,
  );
  await waitFor(() => {
    expect(screen.queryByText("Loading…")).not.toBeInTheDocument();
  });
  const wrap = document.querySelector(".scheduler-body-editor-wrap");
  expect(wrap).not.toBeNull();
  expect(
    document.querySelector(".scheduler-editor-scroll-inner"),
  ).not.toBeNull();
});

test("edit form keeps a job's ask mode instead of collapsing it to agent", async () => {
  const api = await import("./api");
  vi.mocked(api.schedulerGetJob).mockResolvedValueOnce({
    ok: true,
    data: {
      job_id: "demo",
      description: "",
      schedule: "0 * * * *",
      body: "hello",
      cwd: "",
      model: "",
      mode: "ask",
      paused: false,
      running: false,
    },
  } as never);
  render(
    <ConfirmProvider>
      <SchedulerJobEditorSheet
        open
        mode="edit"
        jobId="demo"
        availableModels={["m"]}
        currentCwd="/tmp"
        onClose={() => {}}
        onSaved={() => {}}
        onDeleted={() => {}}
      />
    </ConfirmProvider>,
  );
  await waitFor(() => {
    expect(screen.queryByText("Loading…")).not.toBeInTheDocument();
  });
  const select = screen.getByLabelText("mode") as HTMLSelectElement;
  expect(select.value).toBe("ask");
  expect(Array.from(select.options).map((o) => o.value)).toEqual([
    "agent",
    "plan",
    "ask",
  ]);
});

function renderModelEditor(
  saved?: string,
  availableModels = ["first/model", "other/model"],
) {
  if (saved !== undefined) {
    vi.mocked(schedulerGetJob).mockResolvedValueOnce({
      ok: true,
      data: {
        job_id: "demo",
        description: "Daily check",
        schedule: "0 * * * *",
        body: "Check the build",
        model: saved,
        paused: false,
        running: false,
      },
    });
  }
  render(
    <ConfirmProvider>
      <SchedulerJobEditorSheet
        open
        mode={saved === undefined ? "create" : "edit"}
        jobId={saved === undefined ? null : "demo"}
        availableModels={availableModels}
        currentCwd="/tmp"
        onClose={() => {}}
        onSaved={() => {}}
        onDeleted={() => {}}
      />
    </ConfirmProvider>,
  );
}

async function flushAutosave() {
  await act(async () => {
    await vi.advanceTimersByTimeAsync(1000);
  });
}

test.each([
  ["", "Default (not set)"],
  ["removed/model", "removed/model (unavailable)"],
  ["other/model", "other/model"],
])("editing the description preserves model '%s'", async (model, label) => {
  renderModelEditor(model);
  const select = await screen.findByLabelText<HTMLSelectElement>(/^model/);
  expect(select).toHaveValue(model);
  expect(select.selectedOptions[0]?.textContent).toBe(label);
  expect(schedulerPatchJob).not.toHaveBeenCalled();
  vi.useFakeTimers();
  fireEvent.change(screen.getByLabelText("description"), {
    target: { value: "New description" },
  });
  await flushAutosave();
  expect(schedulerPatchJob).toHaveBeenCalledWith(
    "demo",
    expect.objectContaining({ model, description: "New description" }),
  );
});

test.each([
  ["", "other/model"],
  ["removed/model", ""],
  ["other/model", ""],
])("changing model '%s' to '%s' saves the selection", async (saved, model) => {
  renderModelEditor(saved);
  const select = await screen.findByLabelText<HTMLSelectElement>(/^model/);
  expect(select).toHaveAccessibleName("model");
  expect(select).toHaveAccessibleDescription(/agent\.model/);
  vi.useFakeTimers();
  fireEvent.change(select, { target: { value: model } });
  expect(select).toHaveValue(model);
  expect(Array.from(select.options, (o) => o.value)).toEqual([
    "",
    "first/model",
    "other/model",
  ]);
  await flushAutosave();
  expect(schedulerPatchJob).toHaveBeenCalledWith(
    "demo",
    expect.objectContaining({ model }),
  );
});

test("new jobs omit the model override", async () => {
  vi.useFakeTimers();
  renderModelEditor();
  expect(screen.getByLabelText(/^model/)).toHaveValue("");
  fireEvent.change(screen.getByLabelText(/^job_id/), {
    target: { value: "fresh-job" },
  });
  fireEvent.change(screen.getByLabelText("description"), {
    target: { value: "Fresh job" },
  });
  fireEvent.change(screen.getByRole("textbox", { name: "Job body markdown" }), {
    target: { value: "Run check" },
  });
  await flushAutosave();
  expect(schedulerCreateJob).toHaveBeenCalledOnce();
  const payload = vi.mocked(schedulerCreateJob).mock.calls[0]?.[0];
  expect(payload).toMatchObject({ job_id: "fresh-job", body: "Run check" });
  expect(payload).not.toHaveProperty("model");
});

test("the free-text fallback does not suggest the chat model", () => {
  renderModelEditor(undefined, []);
  const input = screen.getByLabelText(/^model/);
  expect(input).toHaveAttribute("placeholder", "Default (not set)");
  expect(input).toHaveAccessibleName("model");
  expect(input).toHaveAccessibleDescription(/agent\.model/);
});
