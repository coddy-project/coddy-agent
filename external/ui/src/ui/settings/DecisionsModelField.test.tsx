import {
  act,
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
} from "@testing-library/react";
import { afterEach, expect, test, vi } from "vitest";
import { DecisionsModelField } from "./DecisionsModelField";
import {
  ensureSettingsConfig,
  noteSettingsConfigSaved,
  resetSettingsConfigForTests,
} from "./settingsConfigStore";

const texts = {
  primary: "Supports decisions",
  second: "Decisions protocol",
  third: "Decisions only",
};

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
  resetSettingsConfigForTests();
});

test("detected decisions are shown without writing an override", () => {
  const onChange = vi.fn();
  render(
    <DecisionsModelField
      model={["hub", "vendor/judge"]}
      value={undefined}
      inferred={{ enable: true, api: "systemone", only: true }}
      onChange={onChange}
      texts={texts}
    />,
  );
  const group = screen.getByRole("group", { name: /Decisions API/ });
  expect(group.tagName).toBe("FIELDSET");
  expect(group).toHaveClass("settings-fieldset");
  for (const role of ["switch", "combobox", "button"]) {
    for (const element of screen.getAllByRole(role))
      expect(group).toContainElement(element);
  }
  expect(screen.getByText("Detected automatically · System One")).toBeTruthy();
  expect(screen.getByRole("switch", { name: texts.primary })).toBeChecked();
  expect(screen.getByRole("combobox", { name: texts.second })).toHaveValue("");
  expect(
    screen.getByRole("button", { name: "Test compatibility" }),
  ).toBeDisabled();
  expect(onChange).not.toHaveBeenCalled();
  fireEvent.change(screen.getByRole("combobox", { name: texts.second }), {
    target: { value: "decisions" },
  });
  expect(onChange).toHaveBeenLastCalledWith({
    enable: true,
    api: "decisions",
    only: true,
  });
  fireEvent.click(screen.getByRole("switch", { name: texts.primary }));
  expect(onChange).toHaveBeenLastCalledWith({ enable: false, only: true });
});

test("the probe sends only the saved provider name, bare model ID, and protocol", async () => {
  const fetch = vi.fn(async (path: string, _init?: RequestInit) => {
    if (path === "/coddy/config/schema") return Response.json({});
    if (path === "/coddy/config")
      return Response.json({
        providers: [
          { name: "hub", type: "openai", api_base: "http://localhost:8000/v1" },
        ],
      });
    if (path === "/coddy/providers/decisions/probe")
      return Response.json({ ok: true });
    throw new Error(`Unexpected fetch ${path}`);
  });
  vi.stubGlobal("fetch", fetch);
  await ensureSettingsConfig();
  const onChange = vi.fn();
  render(
    <DecisionsModelField
      model={["hub", "vendor/judge"]}
      value={{ enable: true, api: "decisions" }}
      inferred={undefined}
      onChange={onChange}
      texts={texts}
    />,
  );
  fireEvent.click(screen.getByRole("button", { name: "Test compatibility" }));
  await waitFor(() =>
    expect(screen.getByRole("status")).toHaveTextContent(
      "Compatibility confirmed.",
    ),
  );
  expect(fetch.mock.calls.slice(2)).toEqual([
    [
      "/coddy/providers/decisions/probe",
      {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({
          provider: "hub",
          model: "vendor/judge",
          api: "decisions",
        }),
      },
    ],
  ]);
  act(() => {
    noteSettingsConfigSaved({
      providers: [
        { name: "hub", type: "openai", api_base: "http://localhost:9000/v1" },
      ],
    });
  });
  expect(screen.getByRole("status")).toBeEmptyDOMElement();
  expect(onChange).not.toHaveBeenCalled();
});
