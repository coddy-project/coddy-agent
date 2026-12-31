// First: it reads Telegram's launch parameters out of the address before
// anything else can see or rewrite the fragment (ui/telegram/launch.ts).
import "./ui/telegram/capture";
import "./ui/browserPanel/capture";
import React from "react";
import ReactDOM from "react-dom/client";
import "./styles.scss";
import { PhoneChatToolsProvider } from "./ui/nav/phoneChatTools";
import { App } from "./ui/App";
import { ConfirmProvider } from "./ui/components/useConfirm";
import { ImageMenuHost } from "./ui/components/ImageMenu";
import { bootstrapUiSimpleFromCookie } from "./ui/theme/uiSimple";
import { bootstrapUiThemeFromCookie } from "./ui/theme/uiTheme";
import { bootstrapUiLocaleFromUrlOrCookie } from "./ui/i18n/uiLocale";
import { initLocale } from "./ui/i18n/i18n";
import { I18nProvider } from "./ui/i18n/I18nProvider";
import { getEnv, installRemoteFetchShim } from "./ui/env/remoteEnv";
import { AuthGate } from "./ui/auth/AuthGate";
import { EnvScope } from "./ui/env/EnvScope";
import { ExtensionsProvider } from "./ui/extensions/ExtensionsProvider";
import { startActiveHealthMonitor } from "./ui/env/activeHealth";
import { bootstrapEngineTier } from "./ui/extensions/compat";
import { initTelegramMiniApp } from "./ui/telegram/miniApp";
import { telegramLaunch } from "./ui/telegram/launch";
import { registerServiceWorker } from "./ui/pwa/serviceWorker";
import { installNotificationAudioActivation } from "./ui/pwa/notificationSounds";
import { followThemeColor } from "./ui/pwa/themeColor";
import {
  applyServerThemeDefaults,
  loadUiDefaults,
} from "./ui/theme/uiDefaults";
import { followBackdrop } from "./ui/theme/backdropPrefs";
import {
  startPanelNavigation,
  startPanelTheme,
} from "./ui/browserPanel/bridge";
import { installSessionScopeBridge } from "./ui/chat/sharedServerEvents";

// Route API calls to the selected remote environment (no-op in local mode). Must run before the
// app issues any fetch so remote sessions/config/streaming all target the chosen backend.
installRemoteFetchShim();
// The desktop shell reads no session state before the environment-aware fetch
// and its live credential scope are both available on the iframe window.
installSessionScopeBridge();
// A detached frame starts without a session or workspace. Its same-origin
// strip can now set the route synchronously, before React reads the URL.
window.frameElement?.dispatchEvent(new Event("coddy:session-scope-ready"));
// Begin probing the active environment's reachability (issue #60) so a dead remote is visible.
startActiveHealthMonitor();
bootstrapUiThemeFromCookie();
bootstrapUiSimpleFromCookie();
// The deployment's defaults (CODDY_UI_THEME / CODDY_UI_WALLPAPER, read off
// GET /coddy/info) apply while the browser has made no pick of its own.
// Inside Telegram the theme follows Telegram's, so no server default is
// applied there (initTelegramMiniApp runs synchronously below and the
// resolved default would otherwise overwrite it).
void loadUiDefaults().then((defaults) => {
  if (!telegramLaunch()) applyServerThemeDefaults(defaults);
});
// The engine tier (legacy Chromium in the JCEF panels of older IDEs) decides
// which compatibility stylesheet layer applies, before the first paint.
bootstrapEngineTier();
// After the theme: inside Telegram the theme follows Telegram's until the user
// picks one. Outside Telegram this does nothing.
initTelegramMiniApp();
initLocale(bootstrapUiLocaleFromUrlOrCookie());
// The installed app's title bar takes the theme's colour (ui/pwa/themeColor.ts).
followThemeColor();
// The browser-local wallpaper chosen in Settings → Appearance
// (ui/theme/backdropPrefs.ts).
followBackdrop();
// In the side panel of Coddy for Browser the panel's strip takes the theme's
// colours too (ui/browserPanel/bridge.ts), and the panel may open the chat that
// holds the person's tab. Outside the panel this does nothing.
startPanelTheme();
startPanelNavigation(() => getEnv().mode === "local");

ReactDOM.createRoot(document.getElementById("root")!).render(
  <React.StrictMode>
    <I18nProvider>
      <ConfirmProvider>
        <AuthGate>
          <EnvScope>
            <ExtensionsProvider>
              <PhoneChatToolsProvider>
                <App />
              </PhoneChatToolsProvider>
            </ExtensionsProvider>
          </EnvScope>
        </AuthGate>
        <ImageMenuHost />
      </ConfirmProvider>
    </I18nProvider>
  </React.StrictMode>,
);

// Installable app and notifications (ui/pwa/): the service worker caches
// nothing, so it is registered once the page is up and never stands between
// the page and the server. Trusted gestures unlock Web Audio only when
// notification sounds are turned on.
registerServiceWorker();
installNotificationAudioActivation();
