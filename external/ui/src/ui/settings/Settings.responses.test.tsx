import { afterEach, describe, expect, test, vi } from "vitest";
import {
  cleanup,
  fireEvent,
  screen,
  waitFor,
  within,
} from "@testing-library/react";
import { mountSettings, resetPage } from "./settingsServer.fakes";

const model = "demo/example";
const config = {
  revision: "rev-1",
  providers: [{ name: "demo", type: "openai" }],
  models: [{ model, responses: { use_api: true } }],
};

const status = () => screen.getByTestId("settings-save-status");
const save = () => screen.getByTestId("settings-save");

function mountModel() {
  return mountSettings({ section: "models", item: model, config });
}

afterEach(() => {
  cleanup();
  resetPage();
  vi.unstubAllGlobals();
});

describe("Responses settings", () => {
  test("capability overrides save as booleans and return to missing keys independently", async () => {
    const { fetch, server } = mountModel();
    await screen.findByRole("combobox", {
      name: "Dynamic instructions",
    });
    const dynamic = () =>
      screen.getByRole("combobox", { name: "Dynamic instructions" });
    const lossless = () =>
      screen.getByRole("combobox", { name: "Lossless replay" });
    const useAPI = screen.getByRole("switch", { name: "Use Responses API" });
    const modelGroup = screen.getByRole("group", { name: "Model" });
    const responsesGroup = screen.getByRole("group", { name: "Responses API" });
    for (const name of ["Multimodal", "Image generation"]) {
      expect(modelGroup).toContainElement(screen.getByRole("switch", { name }));
    }
    for (const control of [useAPI, dynamic(), lossless()]) {
      expect(responsesGroup).toContainElement(control);
    }
    expect(useAPI).toHaveAttribute("aria-checked", "true");
    for (const control of [dynamic(), lossless()]) {
      expect(
        within(control)
          .getAllByRole("option")
          .map((option) => option.textContent),
      ).toEqual(["Inherit", "On", "Off"]);
      expect(control).toHaveDisplayValue("Inherit");
    }
    expect(status()).toBeEmptyDOMElement();

    const select = (control: HTMLElement, value: string) =>
      fireEvent.change(control, { target: { value } });
    for (const control of [dynamic(), lossless()]) {
      select(control, "off");
      expect(status()).toHaveTextContent("Unsaved changes");
      select(control, "inherit");
      expect(status()).toBeEmptyDOMElement();
    }

    async function saveResponses(responses: Record<string, boolean>) {
      fetch.mockClear();
      fireEvent.click(save());
      await waitFor(() => expect(save()).toHaveClass("is-saved"));
      expect(status()).toBeEmptyDOMElement();
      const expected = { ...config, models: [{ model, responses }] };
      const writes = fetch.mock.calls
        .filter(([, init]) => init?.method === "POST" || init?.method === "PUT")
        .map(([url, init]) => [
          url,
          init!.method,
          JSON.parse(String(init!.body)),
        ]);
      expect(writes).toEqual([
        ["/coddy/config/validate", "POST", expected],
        ["/coddy/config", "PUT", expected],
      ]);
      expect(server.config).toEqual(expected);
    }

    select(dynamic(), "off");
    select(lossless(), "on");
    await saveResponses({
      use_api: true,
      dynamic_instructions: false,
      lossless_replay: true,
    });
    // Re-read the stored document and distinguish explicit Off from Inherit.
    select(dynamic(), "inherit");
    fireEvent.click(screen.getByTestId("settings-reload"));
    await waitFor(() => expect(dynamic()).toHaveDisplayValue("Off"));
    expect(lossless()).toHaveDisplayValue("On");
    expect(status()).toBeEmptyDOMElement();

    select(dynamic(), "inherit");
    expect(status()).toHaveTextContent("Unsaved changes");
    await saveResponses({ use_api: true, lossless_replay: true });
    select(lossless(), "inherit");
    expect(status()).toHaveTextContent("Unsaved changes");
    await saveResponses({ use_api: true });
  });

  test("a new logical model inherits both localized capabilities and does not seed overrides", async () => {
    const { server } = mountSettings({ section: "models", lang: "ru", config });
    fireEvent.click(await screen.findByTestId("settings-master-add"));
    fireEvent.change(screen.getByTestId("model-field-model"), {
      target: { value: "new" },
    });
    fireEvent.change(screen.getByTestId("model-field-provider"), {
      target: { value: "demo" },
    });
    for (const name of [
      "Динамические инструкции",
      "Воспроизведение без потерь",
    ]) {
      const control = await screen.findByRole("combobox", { name });
      expect(control).toHaveDisplayValue("Наследовать");
      expect(
        within(control)
          .getAllByRole("option")
          .map((option) => option.textContent),
      ).toEqual(["Наследовать", "Вкл.", "Выкл."]);
    }
    const useAPI = screen.getByRole("switch", {
      name: "Использовать Responses API",
    });
    expect(useAPI).toHaveAttribute("aria-checked", "false");
    fireEvent.click(useAPI);
    fireEvent.click(save());
    await waitFor(() => expect(save()).toHaveClass("is-saved"));
    expect(server.config.models).toEqual([
      config.models[0],
      expect.objectContaining({
        model: "demo/new",
        responses: { use_api: true },
      }),
    ]);
  });
});
