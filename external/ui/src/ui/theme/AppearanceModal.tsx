import { useCallback, useState, useSyncExternalStore } from "react";
import { useT } from "../i18n/I18nProvider";
import { BuiltInThemeSwatch, ThemeSwatch } from "./ThemeSwatch";
import { setLocale } from "../i18n/i18n";
import {
  readUiLocaleCookie,
  writeUiLocaleCookie,
  clearUiLocaleCookie,
  mapSystemLocaleToSupported,
  readNavigatorLanguage,
  type UiLocale,
} from "../i18n/localeCookie";
import { isUiLocale, UI_LOCALES, UI_LOCALE_IDS } from "../i18n/locales";
import { UI_THEME_IDS, type UiThemeMode } from "./themeCookie";
import {
  readAppliedUiTheme,
  subscribeAppliedUiTheme,
  UI_THEME_DEFAULT,
} from "./uiTheme";
import { SimpleModeSetting } from "./SimpleModeSetting";
import { extensionThemeRegistry } from "../extensions/themeRegistry";
import { NotificationsSetting } from "../pwa/NotificationsSetting";
import { BackdropSettings } from "./BackdropSettings";
import { SETTINGS_TEXTS, landmarkAnchor } from "../settings/settingsSections";
import {
  SpecialRows,
  useSpecialRowLabel,
} from "../settings/SettingsSpecialRows";
import type { Owned, SettingsBlock } from "../extensions/contributions";

type LocaleChoice = "auto" | UiLocale;

function readLocaleChoice(): LocaleChoice {
  const stored = readUiLocaleCookie();
  return stored === null ? "auto" : stored;
}

/** AppearanceLanguagePicker — language select under the switch of the simplified mode.
 * "Auto" resolves from navigator.language and stores no cookie; registered
 * locale choices persist `coddy_ui_lang`. Purely client-side (no config save). */
export function AppearanceLanguagePicker() {
  const { t } = useT();
  // `choice` (Auto vs explicit locale) is cookie-derived. Local state keeps the
  // controlled select accurate even when Auto resolves to the active locale and
  // the locale store therefore has no change to publish.
  const [choice, setChoice] = useState<LocaleChoice>(() => readLocaleChoice());

  const pick = useCallback((c: string) => {
    if (c === "auto") {
      clearUiLocaleCookie();
      setLocale(mapSystemLocaleToSupported(readNavigatorLanguage()));
      setChoice(c);
      return;
    }

    if (!isUiLocale(c)) {
      return;
    }

    writeUiLocaleCookie(c);
    setLocale(c);
    setChoice(c);
  }, []);

  const options: { id: LocaleChoice; label: string }[] = [
    { id: "auto", label: t("appearance.locale.auto") },
    ...UI_LOCALE_IDS.map((id) => ({
      id,
      label: t(UI_LOCALES[id].labelKey),
    })),
  ];

  const label = useSpecialRowLabel(
    "language",
    t(SETTINGS_TEXTS.appearanceLanguage.label),
  );

  return (
    <div
      className="appearance-lang-block"
      data-testid="appearance-language-picker"
      data-settings-anchor={landmarkAnchor("appearance", "language")}
    >
      <label
        className="appearance-section-label"
        htmlFor="appearance-language-select"
      >
        {label}
      </label>
      <div className="appearance-language-select-wrap">
        <select
          id="appearance-language-select"
          className="appearance-language-select"
          value={choice}
          data-testid="appearance-language-select"
          onChange={(event) => pick(event.currentTarget.value)}
        >
          {options.map((opt) => (
            <option key={opt.id} value={opt.id}>
              {opt.label}
            </option>
          ))}
        </select>
      </div>
    </div>
  );
}

/** AppearanceThemePicker renders just the theme swatch grid (no panel chrome) so it
 * can be embedded as a Settings tab. Theme selection applies immediately and is
 * client-side only (no config save). Below the grid: the simplified mode,
 * wallpaper, language, system notifications, then the restart of the first-run
 * onboarding. */
const NO_DYNAMIC_THEMES = extensionThemeRegistry.list();

export function AppearanceThemePicker(props: {
  onRestartOnboarding?: (() => void) | undefined;
  doc?: Record<string, unknown>;
  settingsBlocks?: readonly Owned<SettingsBlock>[];
}) {
  const { t } = useT();
  const current = useSyncExternalStore(
    subscribeAppliedUiTheme,
    readAppliedUiTheme,
    () => UI_THEME_DEFAULT,
  );
  const dynamicThemes = useSyncExternalStore(
    extensionThemeRegistry.subscribe,
    extensionThemeRegistry.list,
    () => NO_DYNAMIC_THEMES,
  );

  const pick = useCallback((id: UiThemeMode) => {
    void extensionThemeRegistry.apply(id);
  }, []);
  const themeHeading = useSpecialRowLabel(
    "theme",
    t(SETTINGS_TEXTS.appearanceTheme.label),
  );

  const nodes = {
    theme: (
      <div data-settings-anchor={landmarkAnchor("appearance", "theme")}>
        <p className="appearance-section-label">{themeHeading}</p>
        <div
          className="appearance-swatch-grid"
          role="group"
          aria-label={t("appearance.themeGroupAria")}
        >
          {UI_THEME_IDS.map((id) => (
            <BuiltInThemeSwatch
              key={id}
              id={id}
              active={current === id}
              onClick={() => pick(id)}
            />
          ))}
          {dynamicThemes.map((theme) => (
            <ThemeSwatch
              key={theme.id}
              id={theme.id}
              label={theme.title}
              colors={theme.swatch}
              mode={theme.mode}
              active={current === theme.id}
              onClick={() => pick(theme.id)}
            />
          ))}
        </div>
      </div>
    ),
    simple: <SimpleModeSetting />,
    wallpaper: <BackdropSettings />,
    language: <AppearanceLanguagePicker />,
    notifications: <NotificationsSetting />,
  };

  return (
    <div
      className="appearance-sheet-body"
      data-testid="appearance-theme-picker"
    >
      <SpecialRows
        section="appearance"
        doc={props.doc ?? {}}
        nodes={nodes}
        {...(props.settingsBlocks === undefined
          ? {}
          : { blocks: props.settingsBlocks })}
      />
      {props.onRestartOnboarding ? (
        <div className="appearance-onboarding">
          <p className="settings-field-desc">{t("onboarding.restartHint")}</p>
          <button
            type="button"
            className="settings-btn"
            data-testid="settings-restart-onboarding"
            onClick={props.onRestartOnboarding}
          >
            {t("onboarding.restart")}
          </button>
        </div>
      ) : null}
    </div>
  );
}
