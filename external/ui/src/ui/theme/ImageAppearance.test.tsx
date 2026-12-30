import { ApiImageLightbox, originalForMenu } from "../components/ApiImage";
import { afterEach, expect, test, vi } from "vitest";
import {
  act,
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
} from "@testing-library/react";
import { createRef } from "react";
import { extensionThemeRegistry } from "../extensions/themeRegistry";
import {
  AgentWallpaper,
  useImageAppearance,
  isAppearanceImagePath,
} from "./ImageAppearance";
import {
  backdropSnapshot,
  clearWallpaper,
  setWallpaper,
  setWallpaperDim,
} from "./backdropPrefs";
import { readUiThemeCookie, CODDY_UI_THEME_COOKIE } from "./themeCookie";
import { readAppliedUiTheme, setUiTheme } from "./uiTheme";

function ImageAppearance({ src, name }: { src: string; name: string }) {
  const appearance = useImageAppearance();
  return (
    <>
      {appearance.items(src, name, () => {})}
      {appearance.dialogs}
    </>
  );
}

afterEach(async () => {
  cleanup();
  await clearWallpaper();
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
});

test("accepts only original asset and verified artifact preview paths", () => {
  expect(isAppearanceImagePath("/coddy/sessions/sess_1/assets/a.png")).toBe(
    true,
  );
  expect(
    isAppearanceImagePath("/coddy/sessions/sess_1/artifacts/abc/preview"),
  ).toBe(true);
  for (const path of [
    "https://evil.test/coddy/sessions/s/assets/a.png",
    "//evil.test/a",
    "/coddy/sessions/s/assets/..",
    "/coddy/sessions/s/assets/%2e%2e",
    "/coddy/sessions/s/assets/a.png?x=1",
    "/coddy/sessions/s/assets/a.png/other",
    "/coddy/sessions/s/assets/a%2fb.png",
    "/coddy/sessions/s/assets/a\\b.png",
    "/coddy/sessions/s/artifacts/a",
  ])
    expect(isAppearanceImagePath(path)).toBe(false);
});

async function preview(
  alpha = 255,
  previous: "dark" | "ext:demo/missing" | null = "dark",
  agent = false,
) {
  vi.stubGlobal(
    "createImageBitmap",
    vi.fn(async () => ({ width: 32, height: 32, close() {} })),
  );
  vi.spyOn(HTMLCanvasElement.prototype, "getContext").mockReturnValue({
    drawImage() {},
    getImageData: () => ({
      data: new Uint8ClampedArray(
        Array.from({ length: 576 }, () => [240, 240, 240, alpha]).flat(),
      ),
    }),
  } as unknown as CanvasRenderingContext2D);
  vi.stubGlobal(
    "URL",
    class extends URL {
      static createObjectURL = vi.fn(() => "blob:preview");
      static revokeObjectURL = vi.fn();
    },
  );
  const fetcher = vi.fn(async (_url: RequestInfo | URL, init?: RequestInit) =>
    init?.method === "POST"
      ? new Response(
          JSON.stringify({ wallpaper: { name: "result.png" }, created: true }),
          { status: 201, headers: { "Content-Type": "application/json" } },
        )
      : Object.assign(
          new Response(null, { headers: { "Content-Type": "image/png" } }),
          {
            blob: async () => new Blob(["pixels"], { type: "image/png" }),
          },
        ),
  );
  vi.stubGlobal("fetch", fetcher);
  setUiTheme(previous ?? "dark");
  if (!previous)
    document.cookie = `${CODDY_UI_THEME_COOKIE}=; Path=/; Max-Age=0`;

  setWallpaperDim(30);
  await setWallpaper("orbit");
  const request = {
    src: "/coddy/sessions/s/assets/result.png",
    name: "result.png",
  };
  const propose = createRef<(value: typeof request) => void>();
  const view = render(
    agent ? <AgentWallpaper ref={propose} /> : <ImageAppearance {...request} />,
  );
  if (agent) act(() => propose.current!(request));
  else
    fireEvent.click(
      screen.getByRole("menuitem", { name: "Use result.png as wallpaper" }),
    );
  await waitFor(() =>
    expect(
      screen.getByRole("button", { name: "Apply wallpaper" }),
    ).toBeEnabled(),
  );
  expect(fetcher).toHaveBeenCalledTimes(1);
  return { fetcher, view };
}

test("a transparent picture can be previewed and dismissed without uploading", async () => {
  const { fetcher } = await preview(0);
  fireEvent.click(screen.getByRole("button", { name: "Cancel" }));
  expect(fetcher).toHaveBeenCalledTimes(1);
  expect(backdropSnapshot().scene).toBe("orbit");
  expect(readAppliedUiTheme()).toBe("dark");
});

test("applying just the wallpaper keeps the active extension theme and cookie through undo", async () => {
  await preview(255, "ext:demo/missing");
  const before = readUiThemeCookie();
  fireEvent.click(screen.getByRole("button", { name: "Apply wallpaper" }));
  const undo = await screen.findByRole("menuitem", { name: "Undo wallpaper" });
  expect(readAppliedUiTheme()).toBe("ext:demo/missing");
  expect(readUiThemeCookie()).toBe(before);
  fireEvent.click(undo);
  await waitFor(() => expect(backdropSnapshot().scene).toBe("orbit"));
  expect(readAppliedUiTheme()).toBe("ext:demo/missing");
  expect(screen.queryByRole("alert")).toBeNull();
});

test("the suggested swatch toggles the preview only and starts unselected", async () => {
  await preview();
  const dialog = screen.getByRole("dialog");
  expect(
    dialog.querySelector("header.sessions-head .sessions-close"),
  ).toHaveAccessibleName("Close");
  const caption = dialog.querySelector(".wallpaper-theme-choice")!.textContent;
  const tile = screen.getByTestId("theme-swatch-light");
  expect(tile).toHaveAttribute("aria-pressed", "false");
  fireEvent.click(tile);
  expect(tile).toHaveAttribute("aria-pressed", "true");
  expect(dialog.querySelector(".wallpaper-theme-choice")!.textContent).toBe(
    caption,
  );
  expect(readAppliedUiTheme()).toBe("dark");
  fireEvent.click(tile);
  expect(tile).toHaveAttribute("aria-pressed", "false");
  await applyAndUndo();
  expect(readAppliedUiTheme()).toBe("dark");
});

test.each(["dark", "light"] as const)(
  "choosing %s after applying a wallpaper retires undo, even for the same theme",
  async (theme) => {
    await preview();
    // Finish the apply commit and its theme subscription before the next choice.
    await act(async () => {
      fireEvent.click(screen.getByRole("button", { name: "Apply wallpaper" }));
    });
    const undo = await screen.findByRole("menuitem", {
      name: "Undo wallpaper",
    });
    expect(readAppliedUiTheme()).toBe("dark");
    act(() => setUiTheme(theme));
    expect(undo).not.toBeInTheDocument();
  },
);

test("previews without uploading, then applies the combined choice and undoes it", async () => {
  const { fetcher } = await preview();
  fireEvent.click(screen.getByTestId("theme-swatch-light"));
  expect(screen.getByText(/This picture is bright/)).toBeVisible();
  expect(screen.getByRole("slider", { name: "Dimming" })).toHaveAttribute(
    "aria-valuetext",
    "65%",
  );
  expect(screen.getByRole("slider")).toHaveValue("65");
  fireEvent.change(screen.getByRole("slider"), { target: { value: "57" } });
  fireEvent.click(screen.getByRole("button", { name: "Apply wallpaper" }));
  await screen.findByRole("menuitem", { name: "Undo wallpaper" });
  expect(fetcher).toHaveBeenCalledTimes(2);
  expect(backdropSnapshot().gallery?.name).toBe("result.png");
  expect(backdropSnapshot().dim).toBe(57);
  const [url, init] = fetcher.mock.calls[1]!;
  expect(url).toBe("/coddy/wallpapers/result.png");
  expect(init?.method).toBe("POST");
  expect(init?.body).toMatchObject({ name: "result.png", type: "image/png" });
  const reader = new FileReader();
  reader.readAsText(init?.body as File);
  await waitFor(() => expect(reader.result).toBe("pixels"));
  expect(readAppliedUiTheme()).toBe("light");
  fireEvent.click(screen.getByRole("menuitem", { name: "Undo wallpaper" }));
  await waitFor(() => expect(backdropSnapshot().scene).toBe("orbit"));
  expect(backdropSnapshot().dim).toBe(30);
  expect(readAppliedUiTheme()).toBe("dark");
});

test("an invalid replacement source is never fetched while previewing", async () => {
  const { fetcher, view } = await preview();
  view.rerender(
    <ImageAppearance src="https://example.invalid/a.png" name="a.png" />,
  );
  expect(fetcher).toHaveBeenCalledTimes(1);
});

async function applyAndUndo() {
  fireEvent.click(screen.getByRole("button", { name: "Apply wallpaper" }));
  fireEvent.click(
    await screen.findByRole("menuitem", { name: "Undo wallpaper" }),
  );
}

test("undo restores the absence of an explicit theme", async () => {
  await preview(255, null);
  fireEvent.click(screen.getByTestId("theme-swatch-light"));
  await applyAndUndo();
  await waitFor(() => expect(readAppliedUiTheme()).toBe("dark"));
  expect(readUiThemeCookie()).toBeNull();
});

test("undo reports a missing extension instead of claiming full restoration", async () => {
  await preview(255, "ext:demo/missing");
  fireEvent.click(screen.getByTestId("theme-swatch-light"));
  await applyAndUndo();
  expect(await screen.findByRole("alert")).toHaveTextContent(/previous theme/);
  expect(backdropSnapshot().scene).toBe("orbit");
});

test("failed undo stays retryable after a storage error", async () => {
  await preview();
  fireEvent.click(screen.getByRole("button", { name: "Apply wallpaper" }));
  const undo = await screen.findByRole("menuitem", { name: "Undo wallpaper" });
  vi.stubGlobal("indexedDB", {
    open() {
      throw new Error("denied");
    },
  });
  fireEvent.click(undo);
  expect(await screen.findByRole("alert")).toHaveTextContent(/restore/);
  expect(readAppliedUiTheme()).toBe("dark");
  fireEvent.click(screen.getByRole("button", { name: "Close" }));
  vi.stubGlobal("indexedDB", undefined);
  fireEvent.click(screen.getByRole("menuitem", { name: "Undo wallpaper" }));
  await waitFor(() => expect(readAppliedUiTheme()).toBe("dark"));
  expect(backdropSnapshot().scene).toBe("orbit");
});

test("an agent proposal waits for confirmation and offers undo in the initiating chat", async () => {
  const { fetcher } = await preview(255, "dark", true);
  expect(backdropSnapshot().scene).toBe("orbit");
  fireEvent.click(screen.getByRole("button", { name: "Apply wallpaper" }));
  const undo = await screen.findByRole("button", { name: "Undo wallpaper" });
  expect(fetcher).toHaveBeenCalledTimes(2);
  expect(backdropSnapshot().gallery?.name).toBe("result.png");
  expect(readAppliedUiTheme()).toBe("dark");
  fireEvent.click(undo);
  await waitFor(() => expect(backdropSnapshot().scene).toBe("orbit"));
});

test("a hidden tab defers the proposal until the initiating chat is visible", async () => {
  const hidden = vi.spyOn(document, "hidden", "get").mockReturnValue(true);
  const fetcher = vi.fn(async () => new Response(null, { status: 404 }));
  vi.stubGlobal("fetch", fetcher);
  const request = {
    src: "/coddy/sessions/s/assets/result.png",
    name: "result.png",
  };
  const propose = createRef<(value: typeof request) => void>();
  render(<AgentWallpaper ref={propose} />);
  act(() => propose.current!(request));
  expect(fetcher).not.toHaveBeenCalled();
  expect(screen.queryByRole("dialog")).toBeNull();
  hidden.mockReturnValue(false);
  fireEvent(document, new Event("visibilitychange"));
  expect(await screen.findByRole("alert")).toBeVisible();
  expect(fetcher).toHaveBeenCalledTimes(1);
});

test("the viewer drops its menu original when the replacement has none", () => {
  const src = "/coddy/sessions/s/assets/result.png";
  const view = render(
    <ApiImageLightbox
      src={src}
      alt="result"
      wallpaperSource={src}
      onClose={() => {}}
    />,
  );
  expect(
    originalForMenu(screen.getByRole("img") as HTMLImageElement)?.src,
  ).toBe(src);
  view.rerender(
    <ApiImageLightbox src="/new.png" alt="other" onClose={() => {}} />,
  );
  expect(
    originalForMenu(screen.getByRole("img") as HTMLImageElement),
  ).toBeUndefined();
});

test("a second preview cannot interrupt an extension theme restore", async () => {
  await preview(255, "ext:demo/missing");
  fireEvent.click(screen.getByTestId("theme-swatch-light"));
  fireEvent.click(screen.getByRole("button", { name: "Apply wallpaper" }));
  const undo = await screen.findByRole("menuitem", { name: "Undo wallpaper" });
  let finish!: () => void;
  const loading = new Promise<void>((resolve) => {
    finish = resolve;
  });
  const apply = vi
    .spyOn(extensionThemeRegistry, "apply")
    .mockImplementation(async (id, signal) => {
      await loading;
      if (!signal?.aborted) setUiTheme(id);
      return readAppliedUiTheme();
    });
  fireEvent.click(undo);
  await waitFor(() => expect(apply).toHaveBeenCalledOnce());
  const previewButton = screen.getByRole("menuitem", { name: /Use result/ });
  fireEvent.click(previewButton);
  await act(async () => finish());
  expect(readAppliedUiTheme()).toBe("ext:demo/missing");
  expect(previewButton).toBeEnabled();
});
