import {
  Fragment,
  useEffect,
  useLayoutEffect,
  useRef,
  useState,
  useSyncExternalStore,
} from "react";
import { TerminalIcon } from "../chat/ChatHeader";
import { useT } from "../i18n/I18nProvider";
import {
  LOGOUT_CONTINUE_HREF,
  signOut,
  snapshotAuth,
  subscribeAuth,
} from "../auth/authState";
import {
  appNavHrefDocs,
  appNavHrefDashboard,
  appNavHrefHistory,
  appNavHrefHome,
  appNavHrefScheduler,
  appNavHrefSettings,
  appNavHrefStatistics,
  appNavHrefSwarm,
} from "../scheduler/hashRoute";
import { sameTabInAppNavClick } from "./sameTabInAppNav";
import {
  serverSnapshotShellStack,
  snapshotShellStack,
  subscribeShellStack,
} from "../shellBreakpoint";
import { splitNavItems, type NavItemId } from "./navOverflow";
import { useUpdateControls } from "../update/UpdateProvider";
import { EnvironmentSwitcher } from "./EnvironmentSwitcher";
import { ExtensionMenu } from "../extensions/ExtensionMenu";
import { ExtensionAnchor } from "../extensions/ExtensionAnchor";
import { useExtensions } from "../extensions/ExtensionsProvider";
import { useEscapeCloses } from "../components/useEscapeCloses";
import { useCurrentCanvas } from "../canvas/useCurrentCanvas";
import { PhoneTitleToggle, usePhoneChatTools } from "./phoneChatTools";

function IconPlus(props: { className?: string }) {
  return (
    <svg
      className={props.className}
      width="18"
      height="18"
      viewBox="0 0 24 24"
      fill="none"
      stroke="currentColor"
      strokeWidth="1.75"
      aria-hidden
    >
      <path d="M12 5v14M5 12h14" strokeLinecap="round" />
    </svg>
  );
}

function IconBook(props: { className?: string }) {
  return (
    <svg
      className={props.className}
      width="18"
      height="18"
      viewBox="0 0 24 24"
      fill="none"
      stroke="currentColor"
      strokeWidth="1.75"
      aria-hidden
    >
      <path
        d="M4 19.5A2.5 2.5 0 016.5 17H20"
        strokeLinecap="round"
        strokeLinejoin="round"
      />
      <path
        d="M6.5 2H20v20H6.5A2.5 2.5 0 014 19.5v-15A2.5 2.5 0 016.5 2z"
        strokeLinecap="round"
        strokeLinejoin="round"
      />
      <path d="M8 7h8M8 11h6" strokeLinecap="round" />
    </svg>
  );
}

function IconScheduler(props: { className?: string }) {
  return (
    <svg
      className={props.className}
      width="18"
      height="18"
      viewBox="0 0 24 24"
      fill="none"
      stroke="currentColor"
      strokeWidth="1.75"
      strokeLinecap="round"
      strokeLinejoin="round"
      aria-hidden
    >
      <circle cx="12" cy="12" r="8" />
      <path d="M12 8v4l2.5 2.5" />
    </svg>
  );
}

/** A question in a circle: the documentation, the console's F1. */
function IconDocs(props: { className?: string }) {
  return (
    <svg
      className={props.className}
      width="18"
      height="18"
      viewBox="0 0 24 24"
      fill="none"
      stroke="currentColor"
      strokeWidth="1.75"
      strokeLinecap="round"
      strokeLinejoin="round"
      aria-hidden
    >
      <circle cx="12" cy="12" r="9" />
      <path d="M9.6 9.3a2.5 2.5 0 0 1 4.8.9c0 1.7-2.4 2.2-2.4 3.6" />
      <path d="M12 17.2h.01" />
    </svg>
  );
}

/** Nodes wired together: the swarm. */
function IconSwarm(props: { className?: string }) {
  return (
    <svg
      className={props.className}
      width="18"
      height="18"
      viewBox="0 0 24 24"
      fill="none"
      stroke="currentColor"
      strokeWidth="1.75"
      strokeLinecap="round"
      strokeLinejoin="round"
      aria-hidden
    >
      <circle cx="12" cy="5" r="2.5" />
      <circle cx="5" cy="18" r="2.5" />
      <circle cx="19" cy="18" r="2.5" />
      <path d="M12 7.5 6.5 15.8M12 7.5l5.5 8.3M7.5 18h9" />
    </svg>
  );
}

/** A door with an arrow leaving it: sign out. */
function IconSignOut(props: { className?: string }) {
  return (
    <svg
      className={props.className}
      width="18"
      height="18"
      viewBox="0 0 24 24"
      fill="none"
      stroke="currentColor"
      strokeWidth="1.75"
      strokeLinecap="round"
      strokeLinejoin="round"
      aria-hidden
    >
      <path d="M15 4h3a2 2 0 0 1 2 2v12a2 2 0 0 1-2 2h-3" />
      <path d="M10 17l-5-5 5-5M5 12h10" />
    </svg>
  );
}

/** Bars of a chart: the statistics. */
function IconStatistics(props: { className?: string }) {
  return (
    <svg
      className={props.className}
      width="18"
      height="18"
      viewBox="0 0 24 24"
      fill="none"
      stroke="currentColor"
      strokeWidth="1.75"
      strokeLinecap="round"
      strokeLinejoin="round"
      aria-hidden
    >
      <path d="M4 20h16" />
      <path d="M7 20v-6M12 20V7M17 20v-9" />
    </svg>
  );
}

/** Panels of a board: the dashboard. */
function IconDashboard(props: { className?: string }) {
  return (
    <svg
      className={props.className}
      width="18"
      height="18"
      viewBox="0 0 24 24"
      fill="none"
      stroke="currentColor"
      strokeWidth="1.75"
      strokeLinecap="round"
      strokeLinejoin="round"
      aria-hidden
    >
      <rect x="3.5" y="4" width="7" height="7" rx="1.5" />
      <rect x="13.5" y="4" width="7" height="7" rx="1.5" />
      <rect x="3.5" y="14" width="7" height="6" rx="1.5" />
      <rect x="13.5" y="14" width="7" height="6" rx="1.5" />
    </svg>
  );
}

function IconSettings(props: { className?: string }) {
  return (
    <svg
      className={props.className}
      width="18"
      height="18"
      viewBox="0 0 24 24"
      fill="none"
      stroke="currentColor"
      strokeWidth="1.5"
      strokeLinecap="round"
      strokeLinejoin="round"
      aria-hidden
    >
      <path d="M9.594 3.94c.09-.542.56-.94 1.11-.94h2.593c.55 0 1.02.398 1.11.94l.213 1.281c.063.374.313.686.645.87.074.04.147.083.22.127.324.196.72.257 1.075.124l1.217-.456a1.125 1.125 0 011.37.49l1.296 2.247a1.125 1.125 0 01-.26 1.431l-1.003.827c-.293.24-.438.613-.431.992a6.759 6.759 0 010 .255c-.007.378.138.75.43.99l1.005.828c.424.35.534.954.26 1.43l-1.298 2.247a1.125 1.125 0 01-1.369.491l-1.217-.456c-.355-.133-.75-.072-1.076.124a6.57 6.57 0 01-.22.128c-.331.183-.581.495-.644.869l-.213 1.28c-.09.543-.56.941-1.11.941h-2.594c-.55 0-1.02-.398-1.11-.94l-.213-1.281c-.062-.374-.312-.686-.644-.87a6.52 6.52 0 01-.22-.127c-.325-.196-.72-.257-1.076-.124l-1.217.456a1.125 1.125 0 01-1.369-.49l-1.297-2.247a1.125 1.125 0 01.26-1.431l1.004-.827c.292-.24.437-.613.43-.992a6.932 6.932 0 010-.255c.007-.378-.138-.75-.43-.99l-1.004-.828a1.125 1.125 0 01-.26-1.43l1.297-2.247a1.125 1.125 0 011.37-.491l1.216.456c.356.133.751.072 1.076-.124.072-.044.146-.087.22-.128.332-.183.582-.495.644-.869l.214-1.281z" />
      <path d="M15 12a3 3 0 11-6 0 3 3 0 016 0z" />
    </svg>
  );
}

/** Three equal-width lines (symmetric hamburger) for collapse wide rail; not a global app drawer. */
function IconSidebarCollapse(props: { className?: string }) {
  return (
    <svg
      className={props.className}
      width="18"
      height="18"
      viewBox="0 0 20 20"
      fill="none"
      aria-hidden
    >
      <path
        d="M3.5 5.5h13M3.5 10h13M3.5 14.5h13"
        stroke="currentColor"
        strokeWidth="1.5"
        strokeLinecap="round"
      />
    </svg>
  );
}

/** Open wide rail again (narrow column at xl). */
function IconSidebarExpand(props: { className?: string }) {
  return (
    <svg
      className={props.className}
      width="18"
      height="18"
      viewBox="0 0 24 24"
      fill="none"
      stroke="currentColor"
      strokeWidth="1.75"
      strokeLinecap="round"
      strokeLinejoin="round"
      aria-hidden
    >
      <path d="M11 7l5 5-5 5M6 7l5 5-5 5" />
    </svg>
  );
}

function IconMore(props: { className?: string }) {
  return (
    <svg
      className={props.className}
      width="18"
      height="18"
      viewBox="0 0 24 24"
      fill="currentColor"
      aria-hidden
    >
      <circle cx="5" cy="12" r="1.8" />
      <circle cx="12" cy="12" r="1.8" />
      <circle cx="19" cy="12" r="1.8" />
    </svg>
  );
}

function IconUpdate(props: { className?: string }) {
  return (
    <svg
      className={props.className}
      width="18"
      height="18"
      viewBox="0 0 24 24"
      fill="none"
      stroke="currentColor"
      strokeWidth="1.7"
      strokeLinecap="round"
      strokeLinejoin="round"
      aria-hidden="true"
    >
      <path d="M12 16V4m-5 5 5-5 5 5M5 15v4a1 1 0 0 0 1 1h12a1 1 0 0 0 1-1v-4" />
    </svg>
  );
}

export function NavRail(props: {
  product?: import("../product").Product | undefined;
  /** The host name of the page's own server, for the environment item. */
  localHost?: string;
  onNewChat: () => void;
  /** Statistics stands between the documentation and the settings. */
  onOpenStatistics?: () => void;
  statisticsOpen?: boolean;
  /** The session dashboard; absent hides the entry (dashboard.enable off). */
  onOpenDashboard?: () => void;
  dashboardOpen?: boolean;
  onOpenHistory: () => void;
  historyOpen: boolean;
  /** Currently active sessions across History's normal eligible listing. */
  historyActiveCount?: number;
  /** When false, hide History: a relay holds no sessions of its own. */
  showHistory?: boolean;
  /** When false, hide Scheduler (binary built without scheduler HTTP routes). Default true for tests. */
  showScheduler?: boolean;
  onOpenScheduler: () => void;
  schedulerOpen: boolean;
  /** Currently active scheduler runs from the scheduler jobs aggregate. */
  schedulerActiveCount?: number;
  /** A relay has no System tab from which to open a manual update check. */
  showUpdateFallback?: boolean;
  /** When false, hide Swarm (the environment is not a relay). */
  showSwarm?: boolean;
  onOpenSwarm?: () => void;
  swarmOpen?: boolean;
  /** The documentation reader; absent hides the entry. */
  onOpenDocs?: () => void;
  docsOpen?: boolean;
  onOpenSettings: () => void;
  settingsOpen: boolean;
  canWidenRail: boolean;
  railLabelsWide: boolean;
  onToggleRailLabels: () => void;
}) {
  const { t, tp } = useT();
  const extensions = useExtensions();
  const update = useUpdateControls();
  const updateLabel =
    update?.label ||
    (props.showUpdateFallback && update?.supported ? t("update.title") : "");
  const brand = props.product;
  const brandMark = brand?.branding.logo ? (
    <img
      src={brand.branding.logo}
      alt={brand.name}
      title={brand.name}
      style={{ width: 32, height: 32, objectFit: "contain" }}
    />
  ) : (
    brand?.name
  );

  // The sign-in state is read here rather than threaded down from the gate: the
  // rail is the one place in the app that is always on screen, which is where a
  // "you are signed in as ..., and here is the way out" belongs.
  const auth = useSyncExternalStore(subscribeAuth, snapshotAuth, snapshotAuth);
  const railRef = useRef<HTMLElement | null>(null);
  useLayoutEffect(() => {
    const el = railRef.current;
    const shell = el?.closest(".shell");
    if (!el || !(shell instanceof HTMLElement)) {
      return undefined;
    }
    const syncTrack = () => {
      shell.style.setProperty(
        "--rail-shell-track-width",
        `${el.offsetWidth}px`,
      );
    };
    syncTrack();
    const ro = new ResizeObserver(syncTrack);
    ro.observe(el);
    return () => {
      ro.disconnect();
      shell.style.removeProperty("--rail-shell-track-width");
    };
  }, [props.canWidenRail, props.railLabelsWide]);

  const showScheduler = props.showScheduler !== false;
  const showSwarm = props.showSwarm === true;
  const showHistory = props.showHistory !== false;
  const historyActiveCount = Math.max(0, props.historyActiveCount ?? 0);
  const schedulerActiveCount = Math.max(0, props.schedulerActiveCount ?? 0);
  const historyAriaLabel =
    historyActiveCount > 0
      ? `${t("nav.history")}, ${tp("nav.activeSessions", historyActiveCount)}`
      : t("nav.history");
  const schedulerAriaLabel =
    schedulerActiveCount > 0
      ? `${t("nav.schedulerAriaLabel")}, ${tp("nav.activeRuns", schedulerActiveCount)}`
      : t("nav.schedulerAriaLabel");
  const pillWide = props.canWidenRail && props.railLabelsWide;
  const signedIn =
    auth.authenticated && (auth.loginRequired || auth.oidcEnabled);
  // Below 1200px the rail is a top bar; there it folds what does not fit behind
  // More, and settings and extensions whatever the room (navOverflow.ts). The
  // desktop rail never folds.
  const stacked = useSyncExternalStore(
    subscribeShellStack,
    snapshotShellStack,
    serverSnapshotShellStack,
  );
  const moreHostRef = useRef<HTMLDivElement | null>(null);
  const moreBtnRef = useRef<HTMLButtonElement | null>(null);
  const [moreOpen, setMoreOpen] = useState(false);

  const present: NavItemId[] = [];
  if (showHistory) present.push("history");
  if (showScheduler) present.push("scheduler");
  if (showSwarm) present.push("swarm");
  if (props.onOpenDocs) present.push("docs");
  if (showHistory && extensions?.entries.some((entry) => entry.enabled))
    present.push("extensions");
  if (props.onOpenStatistics) present.push("statistics");
  if (props.onOpenDashboard) present.push("dashboard");
  present.push("settings");
  present.push("environment");
  if (updateLabel) present.push("update");
  if (signedIn) present.push("signOut");
  const phone = usePhoneChatTools();
  const canvas = useCurrentCanvas(phone?.canvas);
  // The desktop rail never folds: it is a column with room for every item.
  const { bar, menu } = stacked
    ? splitNavItems(present, { directScheduler: !!phone })
    : { bar: present, menu: [] as NavItemId[] };
  const inBar = (id: NavItemId) => bar.includes(id);
  const moreActive = menu.some(
    (id) =>
      (id === "scheduler" && props.schedulerOpen) ||
      (id === "docs" && props.docsOpen === true) ||
      (id === "statistics" && props.statisticsOpen === true) ||
      (id === "dashboard" && props.dashboardOpen === true) ||
      (id === "settings" && props.settingsOpen),
  );

  useEffect(() => {
    if (menu.length === 0 && moreOpen) {
      setMoreOpen(false);
    }
  }, [menu.length, moreOpen]);

  // Escape folds the menu, and the focus goes back to its button; the screen
  // open under it stays for the next Escape (railEscape.ts).
  useEscapeCloses(moreOpen, () => {
    setMoreOpen(false);
    moreBtnRef.current?.focus();
  });

  useEffect(() => {
    if (!moreOpen) {
      return undefined;
    }
    const onDown = (ev: Event) => {
      const host = moreHostRef.current;
      if (host && ev.target instanceof Node && host.contains(ev.target)) {
        return;
      }
      setMoreOpen(false);
    };
    document.addEventListener("pointerdown", onDown);
    return () => {
      document.removeEventListener("pointerdown", onDown);
    };
  }, [moreOpen]);

  // Only a server that actually dropped the session is worth reloading for:
  // the cookie is HttpOnly, so reloading after a refusal would sign the
  // browser straight back in and the button would look broken instead of
  // refused. A logout that the server marked for continuation leaves the page
  // instead: the same-origin GET spends the ticket and sends the browser to
  // the configured destination, or back here.
  const doSignOut = () => {
    void signOut().then((res) => {
      if (!res.ok) {
        return;
      }
      if (res.logoutContinue) {
        window.location.assign(LOGOUT_CONTINUE_HREF);
      } else {
        window.location.reload();
      }
    });
  };
  const navBtnCls = pillWide
    ? "rail-hit rail-nav-hit rail-nav-hit-wide"
    : "rail-hit rail-hit-icon rail-nav-hit rail-nav-hit-narrow";
  // Where the rail has labels it is a row like the others; elsewhere an icon
  // beside the name, which leads to the same place and says nothing about it.
  const newChat = (
    <div className="rail-tip-host rail-new-chat-host">
      <a
        href={appNavHrefHome()}
        className={`${navBtnCls} rail-new-chat`}
        aria-label={t("nav.newChatTooltip")}
        data-testid="nav-new-chat"
        onClick={(ev) => sameTabInAppNavClick(ev, props.onNewChat)}
      >
        <span className="rail-nav-icon">
          <IconPlus className="rail-svg rail-nav-hit-svg" />
        </span>
        {pillWide ? (
          <span className="rail-nav-label">{t("nav.newChatTooltip")}</span>
        ) : null}
      </a>
      {pillWide ? null : (
        <span className="rail-tip" role="tooltip">
          {t("nav.newChatTooltip")}
        </span>
      )}
    </div>
  );

  const navLinkCls = pillWide
    ? "rail-hit rail-nav-hit rail-nav-hit-wide rail-link"
    : "rail-hit rail-hit-link rail-nav-hit rail-nav-hit-narrow rail-link";

  return (
    <aside
      ref={railRef}
      className={`rail-column ${pillWide ? "rail-column-wide" : ""}`}
      aria-label={t("nav.ariaLabel")}
    >
      <div className={`rail-pill ${pillWide ? "is-wide" : ""}`}>
        {props.canWidenRail ? (
          pillWide ? (
            <div className="rail-header rail-header-wide">
              <button
                type="button"
                className="rail-toggle-width"
                onClick={props.onToggleRailLabels}
                aria-label={t("nav.useNarrowSidebar")}
              >
                <IconSidebarCollapse className="rail-toggle-svg" />
              </button>
              <a
                href={appNavHrefHome()}
                className="rail-brand rail-brand-header"
                aria-label={t("nav.homeAriaLabel")}
                data-testid="nav-home"
                onClick={(ev) => sameTabInAppNavClick(ev, props.onNewChat)}
              >
                <span className="rail-brand-text-header-single">
                  {brand?.name ?? t("nav.brandTitle")}{" "}
                  <span className="rail-brand-header-agent">
                    {brand ? "" : t("nav.brandSub")}
                  </span>
                </span>
              </a>
            </div>
          ) : (
            <>
              <div className="rail-row rail-row-toggle rail-tip-host">
                <button
                  type="button"
                  className="rail-toggle-width"
                  onClick={props.onToggleRailLabels}
                  aria-label={t("nav.useWideSidebar")}
                >
                  <IconSidebarExpand className="rail-toggle-svg" />
                </button>
                <span className="rail-tip" role="tooltip">
                  {t("nav.wideSidebarTooltip")}
                </span>
              </div>
              <div className="rail-tip-host rail-brand-tip-host">
                <a
                  href={appNavHrefHome()}
                  className="rail-brand"
                  aria-label={t("nav.homeAriaLabel")}
                  data-testid="nav-home"
                  onClick={(ev) => sameTabInAppNavClick(ev, props.onNewChat)}
                >
                  <span className="rail-brand-text">
                    <span className="rail-brand-title">
                      {brandMark ?? t("nav.brandTitle")}
                    </span>
                    <span className="rail-brand-sub">
                      {brand ? "" : t("nav.brandSub")}
                    </span>
                  </span>
                </a>
              </div>
              {newChat}
            </>
          )
        ) : (
          <div className="rail-tip-host rail-brand-tip-host">
            <a
              href={appNavHrefHome()}
              className="rail-brand"
              aria-label={t("nav.homeAriaLabel")}
              data-testid="nav-home"
              onClick={(ev) => sameTabInAppNavClick(ev, props.onNewChat)}
            >
              <span className="rail-brand-text">
                <span className="rail-brand-title">
                  {brandMark ?? t("nav.brandTitle")}
                </span>
                <span className="rail-brand-sub">
                  {brand ? "" : t("nav.brandSub")}
                </span>
              </span>
            </a>
          </div>
        )}
        {props.canWidenRail ? null : newChat}

        <div className="rail-middle">
          {pillWide ? newChat : null}
          {inBar("history") ? (
            <div className="rail-tip-host">
              <a
                href={appNavHrefHistory()}
                className={`${navBtnCls} ${props.historyOpen ? "is-active" : ""}`}
                aria-label={historyAriaLabel}
                aria-pressed={props.historyOpen}
                data-testid="nav-history"
                onClick={(ev) => sameTabInAppNavClick(ev, props.onOpenHistory)}
              >
                <span className="rail-nav-icon">
                  <IconBook className="rail-svg rail-nav-hit-svg" />
                  {historyActiveCount > 0 ? (
                    <span
                      className="rail-active-count"
                      data-testid="nav-history-active-count"
                      aria-hidden
                    >
                      {historyActiveCount}
                    </span>
                  ) : null}
                </span>
                {pillWide ? (
                  <span className="rail-nav-label">{t("nav.history")}</span>
                ) : null}
              </a>
              {!pillWide && !props.historyOpen ? (
                <span className="rail-tip" role="tooltip">
                  {t("nav.history")}
                </span>
              ) : null}
            </div>
          ) : null}

          {inBar("scheduler") ? (
            <div className="rail-tip-host">
              <a
                href={appNavHrefScheduler()}
                className={`${navBtnCls} ${props.schedulerOpen ? "is-active" : ""}`}
                aria-label={schedulerAriaLabel}
                aria-pressed={props.schedulerOpen}
                data-testid="nav-scheduler"
                onClick={(ev) =>
                  sameTabInAppNavClick(ev, props.onOpenScheduler)
                }
              >
                <span className="rail-nav-icon">
                  <IconScheduler className="rail-svg rail-nav-hit-svg" />
                  {schedulerActiveCount > 0 ? (
                    <span
                      className="rail-active-count"
                      data-testid="nav-scheduler-active-count"
                      aria-hidden
                    >
                      {schedulerActiveCount}
                    </span>
                  ) : null}
                </span>
                {pillWide ? (
                  <span className="rail-nav-label">{t("nav.scheduler")}</span>
                ) : null}
              </a>
              {!pillWide && !props.schedulerOpen ? (
                <span className="rail-tip" role="tooltip">
                  {t("nav.scheduler")}
                </span>
              ) : null}
            </div>
          ) : null}

          <div className="rail-spacer rail-spacer-between" aria-hidden />

          {/* Below the spacer, next to Settings: History and Scheduler are
              about the session in front of you, while the swarm is the fleet
              this session happens to live in. */}
          {inBar("swarm") ? (
            <div className="rail-tip-host">
              <a
                href={appNavHrefSwarm()}
                className={`${navBtnCls} ${props.swarmOpen ? "is-active" : ""}`}
                aria-label={t("nav.swarm")}
                aria-pressed={props.swarmOpen}
                data-testid="nav-swarm"
                onClick={(ev) =>
                  sameTabInAppNavClick(ev, props.onOpenSwarm ?? (() => {}))
                }
              >
                <IconSwarm className="rail-svg rail-nav-hit-svg" />
                {pillWide ? (
                  <span className="rail-nav-label">{t("nav.swarm")}</span>
                ) : null}
              </a>
              {!pillWide && !props.swarmOpen ? (
                <span className="rail-tip" role="tooltip">
                  {t("nav.swarm")}
                </span>
              ) : null}
            </div>
          ) : null}

          {props.onOpenDocs && inBar("docs") ? (
            <div className="rail-tip-host">
              <a
                href={appNavHrefDocs()}
                className={`${navBtnCls} ${props.docsOpen ? "is-active" : ""}`}
                aria-label={t("nav.docs")}
                aria-pressed={props.docsOpen}
                data-testid="nav-docs"
                onClick={(ev) =>
                  sameTabInAppNavClick(ev, props.onOpenDocs ?? (() => {}))
                }
              >
                <IconDocs className="rail-svg rail-nav-hit-svg" />
                {pillWide ? (
                  <span className="rail-nav-label">{t("nav.docs")}</span>
                ) : null}
              </a>
              {!pillWide && !props.docsOpen ? (
                <span className="rail-tip" role="tooltip">
                  {t("nav.docs")}
                </span>
              ) : null}
            </div>
          ) : null}

          <ExtensionAnchor name="nav.rail" />
          {inBar("dashboard") ? (
            <div className="rail-tip-host">
              <a
                href={appNavHrefDashboard()}
                className={`${navBtnCls} ${props.dashboardOpen ? "is-active" : ""}`}
                aria-label={t("nav.dashboard")}
                aria-pressed={props.dashboardOpen}
                data-testid="nav-dashboard"
                onClick={(ev) =>
                  sameTabInAppNavClick(ev, props.onOpenDashboard ?? (() => {}))
                }
              >
                <IconDashboard className="rail-svg rail-nav-hit-svg" />
                {pillWide ? (
                  <span className="rail-nav-label">{t("nav.dashboard")}</span>
                ) : null}
              </a>
              {!pillWide && !props.dashboardOpen ? (
                <span className="rail-tip" role="tooltip">
                  {t("nav.dashboard")}
                </span>
              ) : null}
            </div>
          ) : null}

          {inBar("statistics") ? (
            <div className="rail-tip-host">
              <a
                href={appNavHrefStatistics()}
                className={`${navBtnCls} ${props.statisticsOpen ? "is-active" : ""}`}
                aria-label={t("nav.statistics")}
                aria-pressed={props.statisticsOpen}
                data-testid="nav-statistics"
                onClick={(ev) =>
                  sameTabInAppNavClick(ev, props.onOpenStatistics ?? (() => {}))
                }
              >
                <IconStatistics className="rail-svg rail-nav-hit-svg" />
                {pillWide ? (
                  <span className="rail-nav-label">{t("nav.statistics")}</span>
                ) : null}
              </a>
              {!pillWide && !props.statisticsOpen ? (
                <span className="rail-tip" role="tooltip">
                  {t("nav.statistics")}
                </span>
              ) : null}
            </div>
          ) : null}

          {inBar("extensions") ? (
            <ExtensionMenu className={navBtnCls} wide={pillWide} />
          ) : null}

          {inBar("settings") ? (
            <div className="rail-tip-host">
              <a
                href={appNavHrefSettings()}
                className={`${navBtnCls} ${props.settingsOpen ? "is-active" : ""}`}
                aria-label={t("nav.settings")}
                aria-pressed={props.settingsOpen}
                data-testid="nav-settings"
                onClick={(ev) => sameTabInAppNavClick(ev, props.onOpenSettings)}
              >
                <IconSettings className="rail-svg rail-nav-hit-svg" />
                {pillWide ? (
                  <span className="rail-nav-label">{t("nav.settings")}</span>
                ) : null}
              </a>
              {!pillWide && !props.settingsOpen ? (
                <span className="rail-tip" role="tooltip">
                  {t("nav.settings")}
                </span>
              ) : null}
            </div>
          ) : null}

          {inBar("update") && update && updateLabel ? (
            <div className="rail-tip-host">
              <button
                type="button"
                className={`${navBtnCls} rail-update`}
                aria-label={updateLabel}
                data-testid="nav-update"
                onClick={update.open}
              >
                <IconUpdate className="rail-svg rail-nav-hit-svg" />
                {pillWide ? (
                  <span className="rail-nav-label">{updateLabel}</span>
                ) : null}
              </button>
              {!pillWide ? (
                <span role="tooltip" className="rail-tip">
                  {updateLabel}
                </span>
              ) : null}
            </div>
          ) : null}

          {/* The environment the page drives, at the foot of the rail and
              above the way out: never folded behind More. */}
          {inBar("environment") ? (
            <EnvironmentSwitcher
              className={navBtnCls}
              wide={pillWide}
              {...(props.localHost ? { localHost: props.localHost } : {})}
            />
          ) : null}

          {inBar("signOut") ? (
            <div className="rail-tip-host">
              <button
                type="button"
                className={navBtnCls}
                aria-label={t("auth.signOut.action")}
                data-testid="nav-sign-out"
                onClick={doSignOut}
              >
                <IconSignOut className="rail-svg rail-nav-hit-svg" />
                {pillWide ? (
                  <span className="rail-nav-label">
                    {t("auth.signOut.action")}
                  </span>
                ) : null}
              </button>
              {!pillWide ? (
                <span className="rail-tip" role="tooltip">
                  {auth.user
                    ? t("auth.signOut.tooltipUser", { user: auth.user })
                    : t("auth.signOut.action")}
                </span>
              ) : null}
            </div>
          ) : null}

          {phone?.restore && (
            <PhoneTitleToggle expanded={false} toggle={phone.restore} />
          )}
          {canvas.notice && (
            <div role="status" className="phone-canvas-notice">
              {canvas.notice}
            </div>
          )}

          {menu.length > 0 ? (
            <div className="rail-tip-host rail-more-host" ref={moreHostRef}>
              <button
                type="button"
                ref={moreBtnRef}
                className={`${navBtnCls} rail-more-btn ${moreActive ? "is-active" : ""}`}
                aria-label={t("nav.more")}
                aria-haspopup="menu"
                aria-expanded={moreOpen}
                data-testid="nav-more"
                onClick={() => setMoreOpen((open) => !open)}
              >
                <IconMore className="rail-svg rail-nav-hit-svg" />
              </button>
              {moreOpen ? (
                <div
                  className="rail-more-menu"
                  role="menu"
                  aria-label={t("nav.more")}
                >
                  {phone?.terminal && (
                    <button
                      type="button"
                      role="menuitem"
                      className="rail-more-item"
                      data-testid="nav-chat-terminal"
                      aria-disabled={!!phone.terminalReason}
                      aria-describedby={
                        phone.terminalReason
                          ? "phone-terminal-reason"
                          : undefined
                      }
                      onClick={() => {
                        if (phone.terminalReason) return;
                        setMoreOpen(false);
                        phone.terminal?.();
                      }}
                    >
                      <TerminalIcon />
                      {t("terminal.open")}
                    </button>
                  )}
                  {phone?.terminal && phone.terminalReason ? (
                    <p
                      id="phone-terminal-reason"
                      role="status"
                      className="rail-more-reason"
                    >
                      {phone.terminalReason}
                    </p>
                  ) : null}
                  {phone?.terminal && phone.terminalRetry ? (
                    <button
                      type="button"
                      role="menuitem"
                      className="rail-more-item"
                      data-testid="nav-terminal-retry"
                      onClick={phone.terminalRetry}
                    >
                      {t("capability.retry")}
                    </button>
                  ) : null}
                  {phone?.canvas && (
                    <button
                      type="button"
                      role="menuitem"
                      className="rail-more-item"
                      data-testid="nav-chat-canvas"
                      onClick={() => {
                        setMoreOpen(false);
                        void canvas.show();
                      }}
                    >
                      <svg
                        width="18"
                        height="18"
                        viewBox="0 0 18 18"
                        fill="none"
                        stroke="currentColor"
                        strokeWidth="1.4"
                        aria-hidden
                      >
                        <rect x="2" y="2" width="6" height="8" rx="1.5" />
                        <rect x="10" y="8" width="6" height="8" rx="1.5" />
                        <path d="M5 10v2a1 1 0 0 0 1 1h4m3-5V6a1 1 0 0 0-1-1H8" />
                      </svg>
                      {t("canvas.openCurrent")}
                    </button>
                  )}
                  {phone?.tasks && (
                    <button
                      type="button"
                      role="menuitem"
                      className="rail-more-item"
                      data-testid="nav-chat-tasks"
                      onClick={() => {
                        setMoreOpen(false);
                        phone.tasks?.();
                      }}
                    >
                      <span
                        className="bgtask-dot bgtask-dot--muted"
                        aria-hidden
                      />
                      {t("tasks.panelTitle")}
                    </button>
                  )}
                  {menu.map((id, i) => {
                    if (id === "extensions")
                      return (
                        <ExtensionMenu
                          key={id}
                          className="rail-more-item"
                          wide
                          onUse={() => setMoreOpen(false)}
                        />
                      );
                    if (id === "docs") {
                      return (
                        <a
                          key="docs"
                          role="menuitem"
                          href={appNavHrefDocs()}
                          className={`rail-more-item ${props.docsOpen ? "is-active" : ""}`}
                          data-testid="nav-more-docs"
                          onClick={(ev) => {
                            setMoreOpen(false);
                            sameTabInAppNavClick(
                              ev,
                              props.onOpenDocs ?? (() => {}),
                            );
                          }}
                        >
                          <IconDocs className="rail-svg" />
                          <span>{t("nav.docs")}</span>
                        </a>
                      );
                    }
                    if (id === "dashboard") {
                      return (
                        <a
                          key="dashboard"
                          role="menuitem"
                          href={appNavHrefDashboard()}
                          className={`rail-more-item ${props.dashboardOpen ? "is-active" : ""}`}
                          data-testid="nav-more-dashboard"
                          onClick={(ev) => {
                            setMoreOpen(false);
                            sameTabInAppNavClick(
                              ev,
                              props.onOpenDashboard ?? (() => {}),
                            );
                          }}
                        >
                          <IconDashboard className="rail-svg" />
                          <span>{t("nav.dashboard")}</span>
                        </a>
                      );
                    }
                    if (id === "scheduler") {
                      return (
                        <a
                          key="scheduler"
                          role="menuitem"
                          href={appNavHrefScheduler()}
                          className={`rail-more-item ${props.schedulerOpen ? "is-active" : ""}`}
                          data-testid="nav-more-scheduler"
                          aria-label={schedulerAriaLabel}
                          onClick={(ev) => {
                            setMoreOpen(false);
                            sameTabInAppNavClick(ev, props.onOpenScheduler);
                          }}
                        >
                          <span className="rail-nav-icon">
                            <IconScheduler className="rail-svg" />
                            {schedulerActiveCount > 0 ? (
                              <span
                                className="rail-active-count"
                                data-testid="nav-more-scheduler-active-count"
                                aria-hidden
                              >
                                {schedulerActiveCount}
                              </span>
                            ) : null}
                          </span>
                          <span>{t("nav.scheduler")}</span>
                        </a>
                      );
                    }
                    if (id === "statistics") {
                      return (
                        <a
                          key="statistics"
                          role="menuitem"
                          href={appNavHrefStatistics()}
                          className={`rail-more-item ${props.statisticsOpen ? "is-active" : ""}`}
                          data-testid="nav-more-statistics"
                          onClick={(ev) => {
                            setMoreOpen(false);
                            sameTabInAppNavClick(
                              ev,
                              props.onOpenStatistics ?? (() => {}),
                            );
                          }}
                        >
                          <IconStatistics className="rail-svg" />
                          <span>{t("nav.statistics")}</span>
                        </a>
                      );
                    }
                    if (id === "settings") {
                      return (
                        <a
                          key="settings"
                          role="menuitem"
                          href={appNavHrefSettings()}
                          className={`rail-more-item ${props.settingsOpen ? "is-active" : ""}`}
                          data-testid="nav-more-settings"
                          onClick={(ev) => {
                            setMoreOpen(false);
                            sameTabInAppNavClick(ev, props.onOpenSettings);
                          }}
                        >
                          <IconSettings className="rail-svg" />
                          <span>{t("nav.settings")}</span>
                        </a>
                      );
                    }
                    if (id === "update" && update && updateLabel) {
                      return (
                        <button
                          key={id}
                          type="button"
                          role="menuitem"
                          className="rail-more-item rail-update"
                          onClick={() => {
                            setMoreOpen(false);
                            update.open();
                          }}
                        >
                          <IconUpdate className="rail-svg rail-nav-hit-svg" />
                          {updateLabel}
                        </button>
                      );
                    }
                    if (id === "signOut") {
                      return (
                        <Fragment key="signOut">
                          {i > 0 ? (
                            <div role="separator" className="rail-more-sep" />
                          ) : null}
                          <button
                            type="button"
                            role="menuitem"
                            className="rail-more-item"
                            data-testid="nav-more-sign-out"
                            onClick={() => {
                              setMoreOpen(false);
                              doSignOut();
                            }}
                          >
                            <IconSignOut className="rail-svg" />
                            <span>
                              {auth.user
                                ? t("auth.signOut.tooltipUser", {
                                    user: auth.user,
                                  })
                                : t("auth.signOut.action")}
                            </span>
                          </button>
                        </Fragment>
                      );
                    }
                    return null;
                  })}
                </div>
              ) : null}
            </div>
          ) : null}
        </div>
      </div>
    </aside>
  );
}
