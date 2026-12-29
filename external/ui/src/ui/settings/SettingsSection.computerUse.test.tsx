import {
  cleanup,
  fireEvent,
  screen,
  waitFor,
  within,
} from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { resetSettingsConfigForTests } from "./settingsConfigStore";
import {
  AGENT_SCHEMA,
  schemaWithout,
  openSettings,
  resetPage,
} from "./settingsServer.fakes";

afterEach(() => {
  cleanup();
  resetSettingsConfigForTests();
  resetPage();
  vi.unstubAllGlobals();
});

const section = "computer_use";

// The backend field of a Windows or macOS server: read-only native driver.
function nativeSchema(native: string) {
  const schema = structuredClone(AGENT_SCHEMA);
  const computer = schemaWithout(schema.properties!.computer_use!, "wayland");
  schema.properties!.computer_use = computer;
  computer.properties!.backend = {
    type: "string",
    readOnly: true,
    "x-coddy-native-backend": native,
  };
  return schema;
}

function field(path: string) {
  return within(
    document.querySelector<HTMLElement>(
      `[data-settings-anchor="computer_use:${path}"]`,
    )!,
  );
}

describe("Computer use settings", () => {
  it.each([
    ["ru", "Управление компьютером", "Драйвер"],
    ["en", "Computer use", "Backend"],
  ] as const)(
    "localizes the mobile heading and backend in %s",
    async (lang, heading, backend) => {
      await openSettings({ section, lang, width: 390, touch: true });
      expect(
        document.querySelector(".settings-head-titlegroup"),
      ).toHaveTextContent(heading);
      expect(
        field("backend").getByRole("combobox", { name: backend }),
      ).toBeInTheDocument();
    },
  );

  it("keeps consent above the fieldsets and shows defaults as hints, not edits", async () => {
    await openSettings({ section });
    const toggle = screen.getByRole("switch", { name: "Enable computer use" });
    expect(toggle).toHaveAttribute("aria-checked", "false");
    expect(toggle.closest("fieldset")).toBeNull();
    const legends = [...document.querySelectorAll("fieldset > legend")];
    expect(legends.map((el) => el.textContent)).toEqual([
      "Desktop",
      "Screenshots",
      "Input",
      "Safety",
      "Scripts",
    ]);
    expect(
      toggle.compareDocumentPosition(legends[0]!) &
        Node.DOCUMENT_POSITION_FOLLOWING,
    ).toBeTruthy();
    for (const legend of legends) {
      expect(legend.querySelector('[data-testid="field-hint"]')).not.toBeNull();
    }
    fireEvent.click(field("enable").getByTestId("field-hint"));
    expect(
      screen.getByText(/desktop screenshots to the model provider/),
    ).toBeInTheDocument();
    expect(field("backend").getByRole("combobox")).toHaveAttribute(
      "placeholder",
      "auto",
    );
    for (const [path, placeholder] of Object.entries({
      "screenshot.jpeg_quality": "88",
      "screenshot.settle_timeout_ms": "450",
      "safety.action_timeout_seconds": "60",
      "scripts.max_actions": "10",
      "scripts.default_actions": "1",
    })) {
      const input = field(path).getByRole("spinbutton");
      expect(input).toHaveValue(null);
      expect(input).toHaveAttribute("placeholder", placeholder);
      expect(field(path).getByTestId("field-hint")).toBeInTheDocument();
    }
  });

  it("shows Wayland only when selected and saves hidden edits", async () => {
    const { server } = await openSettings({ section });
    const choose = (name: string) => {
      fireEvent.click(field("backend").getByRole("combobox"));
      expect(
        field("backend")
          .getAllByRole("option")
          .map((option) => option.textContent),
      ).toEqual(["auto", "wayland", "xorg"]);
      fireEvent.mouseDown(field("backend").getByRole("option", { name }));
    };
    expect(screen.queryByText("Wayland")).toBeNull();
    choose("wayland");
    expect(
      [...document.querySelectorAll("fieldset > legend")]
        .map((el) => el.textContent)
        .slice(0, 3),
    ).toEqual(["Desktop", "Wayland", "Screenshots"]);
    const timeout = field("wayland.idle_timeout_seconds");
    const input = timeout.getByRole("spinbutton");
    expect(input).toHaveAttribute("placeholder", "300");
    expect(input).toHaveAttribute("min", "10");
    expect(input).toHaveAttribute("max", "3600");
    fireEvent.click(timeout.getByTestId("field-hint"));
    expect(screen.getByTestId("field-hint-tip")).toHaveTextContent(
      /current chat.*calls.*replies/,
    );
    fireEvent.change(input, { target: { value: "145" } });
    choose("auto");
    expect(screen.queryByText("Wayland")).toBeNull();
    choose("wayland");
    expect(
      field("wayland.idle_timeout_seconds").getByRole("spinbutton"),
    ).toHaveValue(145);
    choose("xorg");
    expect(screen.queryByText("Wayland")).toBeNull();
    fireEvent.click(screen.getByTestId("settings-save"));
    await waitFor(() =>
      expect(server.config.computer_use).toMatchObject({
        backend: "xorg",
        wayland: { idle_timeout_seconds: 145 },
      }),
    );
  });

  it("updates Russian Wayland search results as the backend changes", async () => {
    await openSettings({ section, lang: "ru" });
    const search = document.querySelector<HTMLInputElement>(
      ".settings-search-input",
    )!;
    const query = (value: string) =>
      fireEvent.change(search, { target: { value } });
    const result = () =>
      document.querySelector(
        '[data-settings-target="computer_use:wayland.idle_timeout_seconds"]',
      );
    query("computer_use.wayland");
    expect(result()).toBeNull();
    query("");
    fireEvent.click(field("backend").getByRole("combobox"));
    fireEvent.mouseDown(
      field("backend").getByRole("option", { name: "wayland" }),
    );
    query("computer_use.wayland");
    await waitFor(() =>
      expect(result()).toHaveTextContent("Время бездействия"),
    );
    query("");
    fireEvent.click(field("backend").getByRole("combobox"));
    fireEvent.mouseDown(field("backend").getByRole("option", { name: "xorg" }));
    query("computer_use.wayland");
    expect(result()).toBeNull();
  });

  it.each([undefined, "auto", "native"])(
    "keeps the native driver read-only for a compatible saved backend %s",
    async (saved) => {
      const config =
        saved === undefined ? {} : { computer_use: { backend: saved } };
      await openSettings({ section, schema: nativeSchema("Win32"), config });
      expect(field("backend").queryByRole("combobox")).toBeNull();
      expect(field("backend").getByDisplayValue("Win32")).toHaveAttribute(
        "readonly",
      );
    },
  );

  it.each(["Win32", "CoreGraphics"])(
    "shows a saved Linux backend on %s and switches it back to auto",
    async (native) => {
      const config = {
        computer_use: {
          backend: "wayland",
          wayland: { idle_timeout_seconds: 90 },
        },
      };
      const { server } = await openSettings({
        section,
        schema: nativeSchema(native),
        config,
      });
      const input = field("backend").getByRole("combobox");
      expect(input).toHaveValue("wayland");
      expect(input).toHaveAttribute("aria-invalid", "true");
      expect(field("backend").getByRole("alert")).toHaveTextContent(
        /unavailable.*auto/i,
      );
      fireEvent.click(input);
      expect(
        field("backend")
          .getAllByRole("option")
          .map((option) => option.textContent),
      ).toEqual(["auto"]);
      expect(screen.queryByText("Wayland")).toBeNull();
      fireEvent.click(field("enable").getByRole("switch"));
      fireEvent.click(screen.getByTestId("settings-save"));
      await waitFor(() =>
        expect(server.config.computer_use).toMatchObject({
          ...config.computer_use,
          enable: true,
        }),
      );
      fireEvent.click(field("backend").getByRole("combobox"));
      fireEvent.mouseDown(
        field("backend").getByRole("option", { name: "auto" }),
      );
      expect(field("backend").queryByRole("combobox")).toBeNull();
      expect(field("backend").getByDisplayValue(native)).toHaveAttribute(
        "readonly",
      );
      fireEvent.click(screen.getByTestId("settings-save"));
      await waitFor(() =>
        expect(server.config.computer_use).toMatchObject({ backend: "auto" }),
      );
    },
  );

  it("flags a saved native backend on Linux and switches it back to auto", async () => {
    const { server } = await openSettings({
      section,
      config: { computer_use: { backend: "native" } },
    });
    const input = field("backend").getByRole("combobox");
    expect(input).toHaveValue("native");
    expect(input).toHaveAttribute("aria-invalid", "true");
    expect(field("backend").getByRole("alert")).toHaveTextContent(
      /unavailable.*auto/i,
    );
    fireEvent.click(input);
    expect(
      field("backend")
        .getAllByRole("option")
        .map((option) => option.textContent),
    ).toEqual(["auto", "wayland", "xorg"]);
    fireEvent.mouseDown(field("backend").getByRole("option", { name: "auto" }));
    expect(input).toHaveValue("");
    expect(input).toHaveAttribute("placeholder", "auto");
    fireEvent.click(screen.getByTestId("settings-save"));
    await waitFor(() =>
      expect(server.config.computer_use).toMatchObject({ backend: "auto" }),
    );
  });

  it("offers editable resolution presets and saves a selection as ASCII", async () => {
    const { server } = await openSettings({ section });
    const box = field("screenshot.resolution");
    const input = box.getByRole("combobox");
    expect(input).toHaveValue("");
    expect(input).toHaveAttribute("placeholder", "Native size");
    expect(input).not.toHaveAttribute("readonly");
    fireEvent.click(box.getByTestId("field-hint"));
    expect(screen.getByText(/lossless PNG/)).toBeInTheDocument();
    fireEvent.focus(input);
    expect(box.getAllByRole("option").map((o) => o.textContent)).toEqual([
      "Native size",
      "640×480",
      "800×600",
      "1024×768",
      "1280×720",
      "1280×800",
      "1366×768",
      "1600×900",
      "1920×1080",
      "1920×1200",
      "2560×1440",
      "3840×2160",
    ]);
    fireEvent.mouseDown(box.getByRole("option", { name: "1920×1080" }));
    fireEvent.click(screen.getByTestId("settings-save"));
    await waitFor(() =>
      expect(server.config.computer_use).toMatchObject({
        screenshot: { resolution: "1920x1080" },
      }),
    );
  });

  it("edits one side of a Russian preset in place and clears it back to source", async () => {
    const { server } = await openSettings({
      section,
      lang: "ru",
      config: { computer_use: { screenshot: { resolution: "800x600" } } },
    });
    const box = field("screenshot.resolution");
    const input = box.getByRole("combobox");
    fireEvent.focus(input);
    expect(box.getAllByRole("option")[0]).toHaveTextContent("Исходный размер");
    fireEvent.click(box.getByTestId("field-hint"));
    expect(screen.getByTestId("field-hint-tip")).toHaveTextContent(
      /PNG без потерь/,
    );
    fireEvent.mouseDown(box.getByRole("option", { name: "1280×720" }));
    expect(input).toHaveValue("1280×720");
    fireEvent.change(input, { target: { value: "1280×" } });
    expect(input).toHaveValue("1280×");
    fireEvent.change(input, { target: { value: "1280×960" } });
    fireEvent.click(screen.getByTestId("settings-save"));
    await waitFor(() =>
      expect(server.config.computer_use).toMatchObject({
        screenshot: { resolution: "1280x960" },
      }),
    );
    fireEvent.change(input, { target: { value: "" } });
    expect(input).toHaveValue("");
    expect(input).toHaveAttribute("placeholder", "Исходный размер");
    fireEvent.click(screen.getByTestId("settings-save"));
    await waitFor(() =>
      expect(server.config.computer_use).toMatchObject({
        screenshot: { resolution: "source" },
      }),
    );
  });

  it.each([
    ["en", " 900 × 1600 ", "900x1600"],
    ["ru", "1080 х 1920", "1080x1920"],
    ["en", "4096x2160", "4096x2160"],
    ["ru", "240x240", "240x240"],
  ] as const)(
    "keeps incomplete edits and saves custom %s resolution %s",
    async (lang, value, expected) => {
      const { server } = await openSettings({ section, lang });
      const input = field("screenshot.resolution").getByRole("combobox");
      for (const draft of ["1", "1600x", "1600x900", value]) {
        fireEvent.change(input, { target: { value: draft } });
        expect(input).toHaveValue(draft);
      }
      fireEvent.click(screen.getByTestId("settings-save"));
      await waitFor(() =>
        expect(server.config.computer_use).toMatchObject({
          screenshot: { resolution: expected },
        }),
      );
    },
  );

  it("flags invalid sides and total pixels without reverting the draft", async () => {
    const { fetch } = await openSettings({ section });
    const input = field("screenshot.resolution").getByRole("combobox");
    for (const value of [
      "auto",
      "original",
      "raw",
      "239x300",
      "300x239",
      "4097x300",
      "300x4097",
      "2161x4096",
      "1920x",
      "640.1x480",
    ]) {
      fireEvent.change(input, { target: { value } });
      expect(input).toHaveAttribute("aria-invalid", "true");
      expect(input).toHaveValue(value);
    }
    fireEvent.click(screen.getByTestId("settings-save"));
    expect(await screen.findByText(/8,847,360/)).toBeInTheDocument();
    expect(fetch.mock.calls.some(([, init]) => init?.method === "PUT")).toBe(
      false,
    );
  });

  it("keeps a typed default visible until the user finishes entering a number", async () => {
    await openSettings({ section });
    const input = field("scripts.default_actions").getByRole("spinbutton");
    fireEvent.change(input, { target: { value: "1" } });
    expect(input).toHaveValue(1);
    fireEvent.change(input, { target: { value: "10" } });
    fireEvent.blur(input);
    expect(input).toHaveValue(10);
    fireEvent.change(input, { target: { value: "" } });
    expect(input).toHaveValue(null);
    expect(input).toHaveAttribute("placeholder", "1");
  });

  it("saves nested overrides, preserves zero and resets a cleared number to its default", async () => {
    const { server } = await openSettings({
      section,
      config: {
        computer_use: {
          enable: false,
          screenshot: { jpeg_quality: 75, resolution: "960x540" },
        },
      },
    });
    for (const path of [
      "enable",
      "input.allow_mouse",
      "input.allow_keyboard",
      "scripts.allow_scripts",
    ]) {
      fireEvent.click(field(path).getByRole("switch"));
    }
    fireEvent.click(field("backend").getByRole("combobox"));
    fireEvent.mouseDown(screen.getByRole("option", { name: "wayland" }));
    for (const [path, value] of Object.entries({
      "screenshot.settle_timeout_ms": "0",
      "screenshot.jpeg_quality": "",
      "safety.action_timeout_seconds": "90",
      "scripts.max_actions": "5",
      "scripts.default_actions": "3",
    })) {
      fireEvent.change(field(path).getByRole("spinbutton"), {
        target: { value },
      });
    }
    expect(
      field("scripts.default_actions").getByRole("spinbutton"),
    ).toHaveAttribute("max", "5");
    fireEvent.click(screen.getByTestId("settings-save"));
    await waitFor(() =>
      expect(server.config.computer_use).toEqual({
        enable: true,
        backend: "wayland",
        screenshot: {
          resolution: "960x540",
          jpeg_quality: 88,
          settle_timeout_ms: 0,
        },
        input: { allow_mouse: false, allow_keyboard: false },
        safety: { action_timeout_seconds: 90 },
        scripts: { allow_scripts: false, max_actions: 5, default_actions: 3 },
      }),
    );
  });

  it.each([
    ["en", "Screenshot scaling"],
    ["ru", "Масштабирование скриншота"],
  ] as const)(
    "finds a nested field by label and YAML path in %s",
    async (lang, label) => {
      await openSettings({ lang, section: "agent" });
      const input = document.querySelector<HTMLInputElement>(
        ".settings-search-input",
      )!;
      for (const query of [
        label,
        "resolution",
        "computer_use.screenshot.resolution",
      ]) {
        fireEvent.change(input, { target: { value: query } });
        await waitFor(() =>
          expect(
            document.querySelector(
              '[data-settings-target="computer_use:screenshot.resolution"]',
            ),
          ).toHaveTextContent(label),
        );
      }
      fireEvent.click(
        document.querySelector(
          '[data-settings-target="computer_use:screenshot.resolution"]',
        )!,
      );
      expect(
        await screen.findByRole("combobox", { name: label }),
      ).toBeInTheDocument();
      if (lang === "ru") {
        fireEvent.click(field("enable").getByTestId("field-hint"));
        expect(
          screen.getByText(/скриншоты рабочего стола провайдеру модели/),
        ).toBeInTheDocument();
      }
    },
  );
});
