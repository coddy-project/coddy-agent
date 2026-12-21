import { cleanup, fireEvent, screen, waitFor } from "@testing-library/react";
import { afterEach, expect, test } from "vitest";
import { openSettings, resetPage } from "./settingsServer.fakes";

afterEach(() => {
  cleanup();
  resetPage();
});

test("MCP idle timeout distinguishes immediate shutdown from the default and keeps trust", async () => {
  const mcp = { project_trust: "ask", idle_timeout_seconds: 45 };
  const { server } = await openSettings({
    section: "mcp_servers",
    config: { mcp },
  });
  const field = screen.getByRole("spinbutton", {
    name: "Idle timeout (seconds)",
  });
  expect(field).toHaveValue(45);
  expect(field).toHaveAttribute("min", "0");
  fireEvent.change(field, { target: { value: "0" } });
  expect(field).toHaveValue(0);
  fireEvent.click(screen.getByTestId("settings-save"));
  await waitFor(() =>
    expect(server.config.mcp).toEqual({ ...mcp, idle_timeout_seconds: 0 }),
  );
  fireEvent.change(field, { target: { value: "" } });
  expect(field).toHaveAttribute("placeholder", "300");
  fireEvent.click(screen.getByTestId("settings-save"));
  await waitFor(() =>
    expect(server.config.mcp).toEqual({ project_trust: "ask" }),
  );
});

test("memory instructions preserve blank lines and the existing character cap", async () => {
  const memory = {
    additional_prompt: "First line\nSecond line",
    additional_prompt_max_chars: 250,
  };
  const { server } = await openSettings({
    section: "memory",
    config: { memory },
  });
  const field = screen.getByRole("textbox", {
    name: "Additional instructions",
  });
  expect(field.tagName).toBe("TEXTAREA");
  expect(field).toHaveValue(memory.additional_prompt);
  const edited = "Decisions\n\nPaths";
  fireEvent.change(field, { target: { value: edited } });
  fireEvent.click(screen.getByTestId("settings-save"));
  await waitFor(() =>
    expect(server.config.memory).toEqual({
      ...memory,
      additional_prompt: edited,
    }),
  );
});
