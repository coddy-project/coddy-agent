import { themeLabel } from "../i18n/i18n";
import {
  LIGHT_THEMES,
  type BuiltInUiThemeMode,
  type UiThemeMode,
} from "./themeCookie";

/** Accent colours shown in each built-in theme's swatch. */
const SWATCH_COLORS: Record<
  BuiltInUiThemeMode,
  { bg: string; accent: string; text: string }
> = {
  "coddy-system": { bg: "#09091c", accent: "#ffba83", text: "#faf9ff" },
  dark: { bg: "#121212", accent: "#9333ea", text: "#ffffff" },
  light: { bg: "#f8f8fa", accent: "#7c3aed", text: "#18181b" },
  midnight: { bg: "#0d1117", accent: "#5865f2", text: "#e6edf3" },
  "solarized-dark": { bg: "#002b36", accent: "#268bd2", text: "#839496" },
  monokai: { bg: "#272822", accent: "#fd971f", text: "#f8f8f2" },
  nord: { bg: "#2e3440", accent: "#88c0d0", text: "#eceff4" },
  "rose-pine": { bg: "#191724", accent: "#c4a7e7", text: "#e0def4" },
  neuraldeep: { bg: "#08090c", accent: "#00ff88", text: "#f8fafc" },
};

export function ThemeSwatch(props: {
  id: UiThemeMode;
  label: string;
  colors: { bg: string; accent: string; text: string };
  mode: "light" | "dark";
  active: boolean;
  disabled?: boolean;
  onClick: () => void;
}) {
  const { id, label, colors, mode, active, onClick } = props;

  return (
    <button
      type="button"
      className={`appearance-swatch${active ? " is-active" : ""}`}
      disabled={props.disabled}
      aria-pressed={active}
      aria-label={label}
      data-testid={`theme-swatch-${id}`}
      onClick={onClick}
    >
      <span
        className="appearance-swatch-preview"
        style={{ background: colors.bg }}
        aria-hidden
      >
        <span
          className="appearance-swatch-bar"
          style={{
            background:
              mode === "light" ? "rgba(0,0,0,0.06)" : "rgba(255,255,255,0.06)",
          }}
        />
        <span
          className="appearance-swatch-dot"
          style={{ background: colors.accent }}
        />
        <span className="appearance-swatch-lines" aria-hidden>
          <span
            style={{ background: colors.text, opacity: 0.45, width: "60%" }}
          />
          <span
            style={{ background: colors.text, opacity: 0.25, width: "40%" }}
          />
          <span
            style={{ background: colors.accent, opacity: 0.55, width: "50%" }}
          />
        </span>
      </span>
      <span
        className="appearance-swatch-label"
        style={{ color: colors.text, background: colors.bg }}
      >
        {label}
      </span>
    </button>
  );
}

export function BuiltInThemeSwatch(props: {
  id: BuiltInUiThemeMode;
  active: boolean;
  disabled?: boolean;
  onClick: () => void;
}) {
  return (
    <ThemeSwatch
      {...props}
      label={themeLabel(props.id)}
      colors={SWATCH_COLORS[props.id]}
      mode={LIGHT_THEMES.has(props.id) ? "light" : "dark"}
    />
  );
}
