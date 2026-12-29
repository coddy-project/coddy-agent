import { afterEach, expect, test, vi } from "vitest";
import {
  act,
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
} from "@testing-library/react";
import { ExtensionsProvider, useExtensions } from "./ExtensionsProvider";
import { ExtensionsSection } from "./ExtensionsSection";
import { ConfirmProvider } from "../components/useConfirm";
import { ExtensionRuntime } from "./runtime";
import { extensionThemeRegistry } from "./themeRegistry";
import { I18nProvider } from "../i18n/I18nProvider";
import { initLocale } from "../i18n/i18n";
import { EnvHealthBanner } from "../env/EnvHealthBanner";
import { setEnv } from "../env/remoteEnv";
import { EnvironmentSwitcher } from "../nav/EnvironmentSwitcher";

vi.mock("../env/activeHealth", () => ({
  useActiveEnvHealth: () => "down",
  useActiveEnvProbe: () => ({
    health: "down",
    probe: { reach: "down", relay: false },
  }),
}));

afterEach(() => {
  cleanup();
  setEnv({ mode: "local" });
  extensionThemeRegistry.clear();
  document.cookie = "coddy_ui_theme=dark";
  document.documentElement.dataset.theme = "dark";
  vi.useRealTimers();
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
});

const installed = {
  api: 1,
  id: "demo",
  name: "Demo",
  version: "1.0.0",
  sha256: "a".repeat(64),
  entry_sha256: "b".repeat(64),
  enabled: false,
  ui: { entry: "main.js" },
};

test("Settings explains unsupported local and remote APIs before enabling a package", async () => {
  initLocale("ru");
  const request = vi
    .spyOn(globalThis, "fetch")
    .mockResolvedValueOnce(Response.json({ items: [{ ...installed, api: 6 }] }))
    .mockResolvedValueOnce(
      Response.json(
        {
          error: {
            message:
              "invalid extension: extension api 7 is not supported; this Coddy supports api 1 to 5",
          },
        },
        { status: 400 },
      ),
    );
  render(
    <I18nProvider>
      <ConfirmProvider>
        <ExtensionsProvider>
          <ExtensionsSection />
        </ExtensionsProvider>
      </ConfirmProvider>
    </I18nProvider>,
  );
  expect((await screen.findByRole("alert")).textContent).toMatch(
    /Расширение не поддерживается.*API 6.*от 1 до 5/,
  );
  expect((screen.getByRole("switch") as HTMLButtonElement).disabled).toBe(true);
  fireEvent.change(screen.getByLabelText("Установить ZIP"), {
    target: { files: [new File(["zip"], "future.zip")] },
  });
  await screen.findByText(/Расширение не поддерживается.*API 7.*от 1 до 5/);
  expect(request).toHaveBeenCalledTimes(2);
  initLocale("en");
});

test("a poll that finds the same packages does not re-render the context", async () => {
  const fetchSpy = vi.spyOn(globalThis, "fetch").mockImplementation(
    async () =>
      new Response(JSON.stringify({ items: [installed] }), {
        status: 200,
        headers: { "Content-Type": "application/json" },
      }),
  );
  let renders = 0;
  function Consumer() {
    useExtensions();
    renders += 1;
    return null;
  }
  render(
    <ExtensionsProvider>
      <Consumer />
    </ExtensionsProvider>,
  );
  // The first answer mounts the subtree once its style gate opens.
  await waitFor(() => expect(fetchSpy).toHaveBeenCalledTimes(1));
  await waitFor(() => expect(renders).toBeGreaterThanOrEqual(1));
  await act(async () => {});
  const settled = renders;

  // Focus polls the list again; the packages are unchanged.
  for (let i = 0; i < 2; i++) {
    await act(async () => {
      window.dispatchEvent(new Event("focus"));
    });
    await waitFor(() => expect(fetchSpy).toHaveBeenCalledTimes(2 + i));
    await act(async () => {});
  }
  expect(renders).toBe(settled);
});

test("an unsupported package never installs its styles or module", async () => {
  const unsupported = {
    ...installed,
    enabled: true,
    required_features: ["future.feature"],
    ui: { entry: "main.js", styles: ["main.css"] },
  };
  const fetchSpy = vi
    .spyOn(globalThis, "fetch")
    .mockImplementation(async (input) => {
      const url = String(input);
      if (url.includes("/coddy/info")) {
        return Response.json({ version: "1.4.23" });
      }
      if (url === "/coddy/extensions") {
        return Response.json({ items: [unsupported] });
      }
      return new Response("export function activate() {}");
    });
  let runtime!: ExtensionRuntime;
  function Consumer() {
    runtime = useExtensions()!.runtime;
    return null;
  }
  render(
    <ExtensionsProvider>
      <Consumer />
    </ExtensionsProvider>,
  );
  await waitFor(() =>
    expect(runtime.snapshot().errors.demo).toMatch(/future\.feature/),
  );
  expect(document.querySelector("style[data-ext=demo]")).toBeNull();
  expect(
    fetchSpy.mock.calls.some(([url]) => String(url).includes("main.")),
  ).toBe(false);
});

test("an explicit refresh is the one that asks for the failed again", async () => {
  vi.spyOn(globalThis, "fetch").mockImplementation(
    async () =>
      new Response(JSON.stringify({ items: [installed] }), {
        status: 200,
        headers: { "Content-Type": "application/json" },
      }),
  );
  const reconcile = vi
    .spyOn(ExtensionRuntime.prototype, "reconcile")
    .mockResolvedValue(undefined);
  let refresh!: (retryFailed?: boolean) => Promise<void>;
  function Consumer() {
    refresh = useExtensions()!.refresh;
    return null;
  }
  render(
    <ExtensionsProvider>
      <Consumer />
    </ExtensionsProvider>,
  );
  await waitFor(() => expect(reconcile).toHaveBeenCalled());
  expect(reconcile).toHaveBeenLastCalledWith([installed], false);
  await act(async () => {
    await refresh(true);
  });
  expect(reconcile).toHaveBeenLastCalledWith([installed], true);
});

test("surfaces coming and going arrive as events", async () => {
  vi.spyOn(globalThis, "fetch").mockImplementation(
    async () =>
      new Response(JSON.stringify({ items: [] }), {
        status: 200,
        headers: { "Content-Type": "application/json" },
      }),
  );
  let runtime!: ExtensionRuntime;
  function Consumer() {
    runtime = useExtensions()!.runtime;
    return null;
  }
  render(
    <ExtensionsProvider>
      <Consumer />
    </ExtensionsProvider>,
  );
  await waitFor(() => expect(runtime).toBeDefined());

  const surfaces: unknown[] = [];
  const overlaySets: unknown[] = [];
  const signal = new AbortController().signal;
  runtime.events.on("watcher", signal, "surfaceChanged", (event) =>
    surfaces.push(event),
  );
  runtime.events.on("watcher", signal, "overlaysChanged", (event) =>
    overlaySets.push(event),
  );
  // Mount alone is not a change: the diff starts from what is already open.
  await act(async () => {});
  expect(surfaces).toEqual([]);
  expect(overlaySets).toEqual([]);

  const publish = (patch: Record<string, unknown>) =>
    (
      runtime as unknown as {
        publish: (p: Record<string, unknown>) => void;
      }
    ).publish(patch);
  const shellRow = {
    key: "demo/big",
    owner: "demo",
    id: "big",
    mount: () => {},
    api: {},
  };
  await act(async () => {
    publish({ shell: shellRow });
  });
  expect(surfaces).toEqual([{ surface: "shell", id: "demo/big", open: true }]);

  await act(async () => {
    publish({
      shell: null,
      overlays: [{ ...shellRow, key: "demo/float", id: "float" }],
    });
  });
  expect(surfaces[1]).toEqual({ surface: "shell", id: null, open: false });
  expect(overlaySets).toEqual([{ ids: ["demo/float"] }]);

  await act(async () => {
    publish({ overlays: [] });
  });
  expect(overlaySets[1]).toEqual({ ids: [] });

  const panelRow = {
    ...shellRow,
    key: "demo/lab",
    id: "lab",
    title: "Lab",
    placement: "slide-over",
  };
  await act(async () => {
    publish({ panels: [panelRow] });
    (runtime as unknown as { openPanel: (panel: unknown) => void }).openPanel(
      panelRow,
    );
  });
  expect(surfaces[2]).toEqual({
    surface: "panel",
    id: "demo/lab",
    open: true,
  });
  // Losing the registration closes the visible panel even while the host's
  // open-panel state still points at its key.
  await act(async () => {
    publish({ panels: [] });
  });
  expect(surfaces[3]).toEqual({ surface: "panel", id: null, open: false });
});

test("focus, blur and unload reach lifecycle listeners", async () => {
  vi.spyOn(globalThis, "fetch").mockImplementation(
    async () =>
      new Response(JSON.stringify({ items: [] }), {
        status: 200,
        headers: { "Content-Type": "application/json" },
      }),
  );
  let runtime!: ExtensionRuntime;
  function Consumer() {
    runtime = useExtensions()!.runtime;
    return null;
  }
  render(
    <ExtensionsProvider>
      <Consumer />
    </ExtensionsProvider>,
  );
  await waitFor(() => expect(runtime).toBeDefined());
  const focused: unknown[] = [];
  const unloading: unknown[] = [];
  const signal = new AbortController().signal;
  runtime.events.on("watcher", signal, "focusChanged", (event) =>
    focused.push(event),
  );
  runtime.events.on("watcher", signal, "beforeUnload", (event) =>
    unloading.push(event),
  );
  await act(async () => {
    window.dispatchEvent(new Event("focus"));
    window.dispatchEvent(new Event("blur"));
    window.dispatchEvent(new Event("beforeunload"));
  });
  expect(focused).toEqual([{ focused: true }, { focused: false }]);
  expect(unloading).toEqual([{}]);
});

test("the first App commit waits for extension CSS, not module activation", async () => {
  let releaseStyle!: () => void;
  const styleAnswer = new Promise<Response>((resolve) => {
    releaseStyle = () => resolve(new Response(".demo{}"));
  });
  const styled = {
    ...installed,
    enabled: true,
    ui: { entry: "main.js", styles: ["style.css"] },
  };
  const fetchSpy = vi
    .spyOn(globalThis, "fetch")
    .mockImplementation(async (input) => {
      const url = String(input);
      if (url.includes("/assets/style.css")) return styleAnswer;
      return new Response(JSON.stringify({ items: [styled] }), {
        status: 200,
        headers: { "Content-Type": "application/json" },
      });
    });
  const reconcile = vi
    .spyOn(ExtensionRuntime.prototype, "reconcile")
    .mockResolvedValue(undefined);
  render(
    <ExtensionsProvider>
      <span>application</span>
    </ExtensionsProvider>,
  );
  await waitFor(() =>
    expect(
      fetchSpy.mock.calls.some(([url]) =>
        String(url).includes("/assets/style.css"),
      ),
    ).toBe(true),
  );
  expect(document.querySelector("span")).toBeNull();
  releaseStyle();
  await waitFor(() => expect(document.querySelector("span")).not.toBeNull());
  expect(document.querySelector("style[data-ext='demo']")).not.toBeNull();
  expect(reconcile).toHaveBeenCalled();
});

test("mounts the remote shell and Local recovery action when extension discovery hangs", async () => {
  initLocale("en");
  setEnv({
    mode: "remote",
    baseUrl: "http://pasha-mb:12345",
    token: "token",
    name: "pasha-mb",
  });
  vi.stubGlobal(
    "matchMedia",
    vi.fn((query: string) => ({
      matches: query === "(max-width: 1199px)",
      media: query,
      onchange: null,
      addEventListener: vi.fn(),
      removeEventListener: vi.fn(),
      addListener: vi.fn(),
      removeListener: vi.fn(),
      dispatchEvent: vi.fn(),
    })),
  );
  vi.useFakeTimers();
  vi.spyOn(globalThis, "fetch").mockImplementation(
    () => new Promise<Response>(() => {}),
  );
  render(
    <I18nProvider>
      <ExtensionsProvider>
        <main data-testid="application-shell">
          <EnvHealthBanner />
          <EnvironmentSwitcher className="rail-hit" wide={false} />
        </main>
      </ExtensionsProvider>
    </I18nProvider>,
  );

  expect(screen.queryByTestId("application-shell")).toBeNull();
  await act(async () => {
    await vi.advanceTimersByTimeAsync(2_000);
  });

  expect(screen.getByTestId("nav-environment")).toBeInTheDocument();
  expect(
    screen.getByRole("button", { name: "Switch to Local" }),
  ).toBeInTheDocument();
});

test("a selected manifest theme paints before the first App commit", async () => {
  document.cookie = `coddy_ui_theme=${encodeURIComponent("ext:demo/ocean")}`;
  document.documentElement.dataset.theme = "ext:demo/ocean";
  let releaseTheme!: () => void;
  const themeAnswer = new Promise<Response>((resolve) => {
    releaseTheme = () => resolve(new Response(":root{--bg:navy}"));
  });
  const themed = {
    ...installed,
    enabled: true,
    themes: [
      {
        id: "ocean",
        name: "Ocean",
        mode: "dark",
        styles: ["ocean.css"],
      },
    ],
  };
  const fetchSpy = vi
    .spyOn(globalThis, "fetch")
    .mockImplementation(async (input) => {
      const url = String(input);
      if (url.includes("/assets/ocean.css")) return themeAnswer;
      if (url.includes("/assets/manifest.json"))
        return new Response(JSON.stringify({ themes: themed.themes }));
      return new Response(JSON.stringify({ items: [themed] }), {
        status: 200,
        headers: { "Content-Type": "application/json" },
      });
    });
  vi.spyOn(ExtensionRuntime.prototype, "reconcile").mockResolvedValue(
    undefined,
  );
  render(
    <ExtensionsProvider>
      <span>application</span>
    </ExtensionsProvider>,
  );
  await waitFor(() =>
    expect(
      fetchSpy.mock.calls.some(([url]) =>
        String(url).includes("/assets/ocean.css"),
      ),
    ).toBe(true),
  );
  expect(document.querySelector("span")).toBeNull();
  releaseTheme();
  await waitFor(() => expect(document.querySelector("span")).not.toBeNull());
  expect(
    document.querySelector('style[data-ext-theme="ext:demo/ocean"]'),
  ).not.toBeNull();
  expect(document.documentElement.dataset.theme).toBe("ext:demo/ocean");
});
