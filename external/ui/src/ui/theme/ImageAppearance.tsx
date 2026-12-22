import {
  type Ref,
  useImperativeHandle,
  useEffect,
  useRef,
  useState,
} from "react";
import type { WallpaperRequest } from "../chat/consumeComposerSse";
import { ConfirmDialog } from "../components/ConfirmDialog";
import { getEnv, onEnvironmentSwitch, subscribeEnv } from "../env/remoteEnv";
import { resourceRequest } from "../files/api";
import { RASTER_IMAGE_TYPE } from "../files/objectUrl";
import { useT } from "../i18n/I18nProvider";
import { BuiltInThemeSwatch } from "./ThemeSwatch";
import { extensionThemeRegistry } from "../extensions/themeRegistry";
import {
  captureBackdropChoice,
  restoreBackdropChoice,
  setWallpaper,
  setWallpaperDim,
  subscribeBackdrop,
  subscribeWallpaperChoice,
  WALLPAPER_DIM_DEFAULT,
  type BackdropChoice,
} from "./backdropPrefs";
import {
  galleryEnvironmentScope,
  uploadGalleryPhoto,
} from "./wallpaperGallery";
import {
  readAppliedUiTheme,
  subscribeUiThemeChoice,
  uiThemeRevision,
} from "./uiTheme";
import {
  isBuiltInUiThemeMode,
  readUiThemeCookie,
  CODDY_UI_THEME_COOKIE,
  type BuiltInUiThemeMode,
  type UiThemeMode,
} from "./themeCookie";

/** Only original session-owned routes; never normalize an untrusted URL. */
export function isAppearanceImagePath(path: string): boolean {
  const match =
    /^\/coddy\/sessions\/([A-Za-z0-9_-]+)\/(?:assets\/([A-Za-z0-9_.-]+)|artifacts\/([A-Za-z0-9_.-]+)\/preview)$/.exec(
      path,
    );
  const name = match?.[2] ?? match?.[3];
  return !!name && name !== "." && name !== "..";
}

/** A bounded canvas reads pixels locally; no image leaves the browser until Apply. */
async function suggest(
  blob: Blob,
): Promise<{ theme: BuiltInUiThemeMode; bright: boolean; dim: number }> {
  const current = readAppliedUiTheme();
  const fallback = {
    theme: isBuiltInUiThemeMode(current) ? current : ("coddy-system" as const),
    bright: false,
    dim: WALLPAPER_DIM_DEFAULT,
  };
  if (typeof createImageBitmap !== "function") return fallback;
  const bitmap = await createImageBitmap(blob, {
    resizeWidth: 24,
    resizeHeight: 24,
  });
  try {
    const canvas = document.createElement("canvas");
    canvas.width = canvas.height = 24;
    const ctx = canvas.getContext("2d");
    if (!ctx) return fallback;
    ctx.drawImage(bitmap, 0, 0, 24, 24);
    const data = ctx.getImageData(0, 0, 24, 24).data;
    let r = 0,
      g = 0,
      b = 0,
      weight = 0;
    for (let i = 0; i < data.length; i += 4) {
      const a = data[i + 3]! / 255;
      r += data[i]! * a;
      g += data[i + 1]! * a;
      b += data[i + 2]! * a;
      weight += a;
    }
    if (!weight) return fallback;
    r /= weight;
    g /= weight;
    b /= weight;
    const bright = 0.2126 * r + 0.7152 * g + 0.0722 * b > 175;
    const theme = bright
      ? "light"
      : g > r * 1.15 && g > b * 1.1
        ? "neuraldeep"
        : b > r * 1.15 && b > g * 1.05
          ? "nord"
          : r > b * 1.2 && r > g * 1.05
            ? "monokai"
            : "coddy-system";
    return { theme, bright, dim: bright ? 65 : WALLPAPER_DIM_DEFAULT };
  } finally {
    bitmap.close();
  }
}

interface Undo {
  src: string;
  before: BackdropChoice;
  guard: BackdropChoice;
  theme: UiThemeMode | null;
  themeRevision: number;
  inheritedTheme: boolean;
  env: ReturnType<typeof getEnv>;
}

/** The menu unmounts on selection. Its host keeps the preview and guarded undo. */
export function useImageAppearance() {
  const { t } = useT();
  const [selection, select] = useState<WallpaperRequest | null>(null);
  const src = selection?.src ?? "";
  const open = !!selection;
  const [blob, setBlob] = useState<Blob | null>(null);
  const [url, setUrl] = useState("");
  const [theme, setTheme] = useState<BuiltInUiThemeMode>("coddy-system");
  const [useSuggestion, setUseSuggestion] = useState(false);
  const [dim, setDim] = useState(WALLPAPER_DIM_DEFAULT);
  const [bright, setBright] = useState(false);
  const [error, setError] = useState(false);
  const [busy, setBusy] = useState(false);
  const [undo, setUndo] = useState<Undo | null>(null);
  const [undoError, setUndoError] = useState<"restore" | "theme" | null>(null);
  const operation = useRef<AbortController | null>(null);
  const source = useRef(getEnv());
  useEffect(() => {
    const stop = onEnvironmentSwitch(() => {
      operation.current?.abort();
      select(null);
      setUndoError(null);
      setUndo(null);
    });
    return () => {
      stop();
      operation.current?.abort();
    };
  }, []);
  useEffect(() => {
    if (!undo) return;
    const retire = () => setUndo(null);
    const stops = [
      subscribeWallpaperChoice(retire),
      subscribeUiThemeChoice(retire),
      subscribeBackdrop(retire),
    ];
    return () => stops.forEach((stop) => stop());
  }, [undo]);
  useEffect(() => {
    if (!open || !isAppearanceImagePath(src)) {
      setBlob(null);
      setUrl("");
      return;
    }
    const abort = new AbortController();
    operation.current?.abort();
    operation.current = abort;
    const env = getEnv();
    source.current = env;
    let objectUrl = "";
    setBlob(null);
    setUrl("");
    setError(false);
    setDim(WALLPAPER_DIM_DEFAULT);
    setBright(false);
    setUseSuggestion(false);
    void (async () => {
      try {
        const response = await resourceRequest(src, { signal: abort.signal });
        if (
          !response.ok ||
          !RASTER_IMAGE_TYPE.test(response.headers.get("Content-Type") || "")
        )
          throw new Error("Not a raster image");
        const image = await response.blob();
        const next = await suggest(image);
        if (abort.signal.aborted || getEnv() !== env) return;
        objectUrl = URL.createObjectURL(image);
        setBlob(image);
        setUrl(objectUrl);
        setTheme(next.theme);
        setBright(next.bright);
        setDim(next.dim);
      } catch {
        if (!abort.signal.aborted) setError(true);
      }
    })();
    return () => {
      abort.abort();
      if (objectUrl) URL.revokeObjectURL(objectUrl);
    };
  }, [open, src]);

  const apply = async () => {
    if (!selection || !blob || busy || getEnv() !== source.current) return;
    const env = source.current;
    const before = captureBackdropChoice();
    const previousTheme = readAppliedUiTheme();
    const inheritedTheme = readUiThemeCookie() === null;
    const themeBefore = uiThemeRevision();
    const controller = new AbortController();
    operation.current = controller;
    const unchanged = () => {
      const now = captureBackdropChoice();
      return (
        !controller.signal.aborted &&
        getEnv() === env &&
        now.generation === before.generation &&
        now.dimRevision === before.dimRevision &&
        uiThemeRevision() === themeBefore
      );
    };
    const watch = () => {
      if (!unchanged()) controller.abort();
    };
    const stopBackdrop = subscribeBackdrop(watch);
    const stopWallpaper = subscribeWallpaperChoice(watch);
    const stopTheme = subscribeUiThemeChoice(watch);
    const stopEnv = subscribeEnv(watch);
    setBusy(true);
    setError(false);
    try {
      const safeName = selection.name.split(/[\\/]/).pop() || "wallpaper.png";
      const result = await uploadGalleryPhoto(
        new File([blob], safeName, { type: blob.type }),
        controller.signal,
      );
      if (!unchanged()) return;
      stopBackdrop();
      stopWallpaper();
      const stopDim = subscribeBackdrop(() => {
        if (captureBackdropChoice().dimRevision !== before.dimRevision)
          controller.abort();
      });
      const selected = await setWallpaper(blob, controller.signal, {
        scope: galleryEnvironmentScope(),
        name: result.wallpaper.name,
      }).finally(stopDim);
      if (selected.refusal && !controller.signal.aborted) setError(true);
      if (
        controller.signal.aborted ||
        getEnv() !== env ||
        selected.refusal ||
        uiThemeRevision() !== themeBefore ||
        captureBackdropChoice().generation !== before.generation + 1 ||
        captureBackdropChoice().dimRevision !== before.dimRevision
      )
        return;
      stopTheme();
      if (useSuggestion) void extensionThemeRegistry.apply(theme);
      setWallpaperDim(dim);
      setUndo({
        src,
        before,
        guard: captureBackdropChoice(),
        theme: useSuggestion ? previousTheme : null,
        inheritedTheme,
        themeRevision: uiThemeRevision(),
        env,
      });
      select(null);
    } catch {
      if (!controller.signal.aborted) setError(true);
    } finally {
      stopBackdrop();
      stopWallpaper();
      stopTheme();
      stopEnv();
      setBusy(false);
    }
  };
  const revert = async () => {
    if (
      !undo ||
      getEnv() !== undo.env ||
      uiThemeRevision() !== undo.themeRevision
    ) {
      setUndo(null);
      return;
    }
    const controller = new AbortController();
    operation.current = controller;
    setBusy(true);
    setUndo(null);
    const stopEnv = onEnvironmentSwitch(() => controller.abort());
    const stopEnvChange = subscribeEnv(() => {
      if (getEnv() !== undo.env) controller.abort();
    });
    const stopTheme = subscribeUiThemeChoice(() => controller.abort());
    try {
      const result = await restoreBackdropChoice(
        undo.before,
        undo.guard,
        controller.signal,
      );
      if (
        controller.signal.aborted ||
        getEnv() !== undo.env ||
        uiThemeRevision() !== undo.themeRevision ||
        result === "stale"
      )
        return;
      const after = captureBackdropChoice();
      if (result === "failed") {
        if (
          after.generation === undo.guard.generation + 1 &&
          after.dimRevision === undo.guard.dimRevision
        ) {
          setUndo({ ...undo, guard: after });
          setUndoError("restore");
        }
        return;
      }
      if (!undo.theme) return;
      stopTheme();
      const stopChoices = subscribeBackdrop(() => controller.abort());
      const stopIntent = subscribeWallpaperChoice(() => controller.abort());
      try {
        const applied = await extensionThemeRegistry.apply(
          undo.theme,
          controller.signal,
        );
        if (controller.signal.aborted) return;
        if (applied !== undo.theme) setUndoError("theme");
        else if (undo.inheritedTheme)
          document.cookie = `${CODDY_UI_THEME_COOKIE}=; Path=/; Max-Age=0; SameSite=Lax`;
      } finally {
        stopChoices();
        stopIntent();
      }
    } finally {
      stopEnv();
      stopEnvChange();
      stopTheme();
      setBusy(false);
    }
  };
  const items = (
    path: string,
    name: string,
    close: () => void,
    className?: string,
  ) => {
    if (!isAppearanceImagePath(path)) return null;
    return (
      <>
        <button
          type="button"
          role="menuitem"
          className={className}
          disabled={busy}
          onClick={() => {
            close();
            select({ src: path, name });
          }}
          aria-label={t("appearance.image.action", { name })}
        >
          {t("appearance.image.actionShort")}
        </button>
        {undo?.src === path && (
          <button
            type="button"
            role="menuitem"
            className={className}
            onClick={() => {
              close();
              void revert();
            }}
          >
            {t("appearance.image.undo")}
          </button>
        )}
      </>
    );
  };
  const dialogs = (
    <>
      {undoError && (
        <ConfirmDialog
          open
          title={t("appearance.image.undo")}
          ariaLabel={t("appearance.image.undo")}
          hideConfirm
          confirmLabel={t("common.close")}
          cancelLabel={t("common.close")}
          onCancel={() => setUndoError(null)}
          onConfirm={() => setUndoError(null)}
        >
          <p role="alert">
            {t(
              undoError === "restore"
                ? "appearance.image.undoFailed"
                : "appearance.image.themeUnavailable",
            )}
          </p>
        </ConfirmDialog>
      )}
      <ConfirmDialog
        panel
        open={open}
        title={t("appearance.image.title")}
        ariaLabel={t("appearance.image.title")}
        cancelLabel={t("appearance.image.cancel")}
        confirmLabel={t("appearance.image.apply")}
        onCancel={() => {
          operation.current?.abort();
          select(null);
        }}
        onConfirm={() => void apply()}
        confirmDisabled={!blob || busy}
        dataTestId="image-appearance-dialog"
      >
        <div
          className="wallpaper-preview"
          data-theme={useSuggestion ? theme : undefined}
          style={
            url
              ? {
                  backgroundImage: `linear-gradient(color-mix(in srgb, var(--coddy-canvas-gradient-bottom) ${dim}%, transparent), color-mix(in srgb, var(--coddy-canvas-gradient-bottom) ${dim}%, transparent)), url(${JSON.stringify(url)})`,
                }
              : undefined
          }
        >
          {url && <span>{t("appearance.image.sample")}</span>}
        </div>
        <label className="wallpaper-preview-dim">
          {t("appearance.image.dim")}
          <input
            type="range"
            aria-valuetext={`${dim}%`}
            disabled={!blob || busy}
            min="0"
            max="90"
            value={dim}
            onChange={(e) => setDim(Number(e.target.value))}
          />
          <span aria-hidden="true">{dim}%</span>
        </label>
        {bright && <p>{t("appearance.image.bright")}</p>}
        <div className="wallpaper-theme-choice">
          {url && (
            <BuiltInThemeSwatch
              id={theme}
              active={useSuggestion}
              disabled={busy}
              onClick={() => setUseSuggestion((selected) => !selected)}
            />
          )}
          <div>
            <strong>{t("appearance.image.suggestion")}</strong>
            <p>{t("appearance.image.optional")}</p>
          </div>
        </div>
        <p>{t("appearance.image.galleryNotice")}</p>
        {error ? <p role="alert">{t("appearance.image.error")}</p> : null}
      </ConfirmDialog>
    </>
  );
  const propose = (request: WallpaperRequest) => {
    if (!open && !busy && !undoError && isAppearanceImagePath(request.src))
      select(request);
  };
  const undoNotice = undo && !open && (
    <div className="wallpaper-undo-notice" role="status">
      <button
        type="button"
        className="settings-btn"
        onClick={() => void revert()}
      >
        {t("appearance.image.undo")}
      </button>
      <button
        type="button"
        className="settings-btn"
        aria-label={t("common.close")}
        onClick={() => setUndo(null)}
      >
        ×
      </button>
    </div>
  );
  return { items, dialogs, propose, undoNotice };
}

/** The chat owns this preview and drops it when the viewed session changes. */
export function AgentWallpaper({
  ref,
}: {
  ref: Ref<(request: WallpaperRequest) => void>;
}) {
  const appearance = useImageAppearance();
  const [pending, setPending] = useState<WallpaperRequest | null>(null);
  useImperativeHandle(ref, () => setPending, []);
  useEffect(() => {
    if (!pending) return;
    const show = () => {
      if (document.hidden) return;
      setPending(null);
      appearance.propose(pending);
    };
    if (!document.hidden) return show();
    const cancel = onEnvironmentSwitch(() => setPending(null));
    document.addEventListener("visibilitychange", show);
    return () => {
      cancel();
      document.removeEventListener("visibilitychange", show);
    };
  }, [pending, appearance.propose]);
  return (
    <>
      {appearance.dialogs}
      {appearance.undoNotice}
    </>
  );
}
