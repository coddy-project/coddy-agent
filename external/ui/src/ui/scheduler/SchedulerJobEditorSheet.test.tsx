import React from "react";
import {
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
} from "@testing-library/react";
import { afterEach, expect, test, vi } from "vitest";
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

afterEach(() => cleanup());

test("body markdown wrap keeps editor spacing hook class for layout CSS", async () => {
  render(
    <ConfirmProvider>
      <SchedulerJobEditorSheet
        open
        mode="edit"
        jobId="demo"
        availableModels={["m"]}
        defaultModel="m"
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
        defaultModel="m"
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

test("an empty job model selects the explicit default option instead of the first model", async () => {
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
      mode: "agent",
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
        availableModels={["first/model", "bitrix/bitrixgpt-5.5"]}
        defaultModel="first/model"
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
  const select = screen.getByLabelText(/^model/) as HTMLSelectElement;
  expect(select.value).toBe("");
  expect(select.selectedOptions[0]?.textContent).toBe("Default (not set)");
  expect(Array.from(select.options).map((o) => o.value)).toEqual([
    "",
    "first/model",
    "bitrix/bitrixgpt-5.5",
  ]);
});

test("choosing an available model from the default saves it via PATCH", async () => {
  const api = await import("./api");
  const patch = vi.mocked(api.schedulerPatchJob);
  patch.mockClear();
  vi.mocked(api.schedulerGetJob).mockResolvedValueOnce({
    ok: true,
    data: {
      job_id: "demo",
      description: "Desc",
      schedule: "0 * * * *",
      body: "hello",
      cwd: "",
      model: "",
      mode: "agent",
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
        availableModels={["first/model", "bitrix/bitrixgpt-5.5"]}
        defaultModel="first/model"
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
  const select = screen.getByLabelText(/^model/) as HTMLSelectElement;
  fireEvent.change(select, { target: { value: "bitrix/bitrixgpt-5.5" } });
  expect(select.value).toBe("bitrix/bitrixgpt-5.5");
  await waitFor(
    () => {
      expect(patch).toHaveBeenCalled();
    },
    { timeout: 2000 },
  );
  const [, patchBody] = patch.mock.calls.at(-1) ?? [];
  expect(patchBody).toMatchObject({ model: "bitrix/bitrixgpt-5.5" });
});

test("a job model missing from availableModels is shown as unavailable", async () => {
  const api = await import("./api");
  vi.mocked(api.schedulerGetJob).mockResolvedValueOnce({
    ok: true,
    data: {
      job_id: "demo",
      description: "",
      schedule: "0 * * * *",
      body: "hello",
      cwd: "",
      model: "removed/model",
      mode: "agent",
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
        availableModels={["first/model", "bitrix/bitrixgpt-5.5"]}
        defaultModel="first/model"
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
  const select = screen.getByLabelText(/^model/) as HTMLSelectElement;
  expect(select.value).toBe("removed/model");
  expect(select.selectedOptions[0]?.textContent).toBe(
    "removed/model (unavailable)",
  );
});
