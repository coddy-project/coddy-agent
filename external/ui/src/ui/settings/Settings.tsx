import { motionIsReduced } from "../theme/uiSimple";
import {
  useCallback,
  useEffect,
  useId,
  useMemo,
  useRef,
  useState,
  useSyncExternalStore,
} from "react";
import { type JsonSchema } from "./SchemaForm";
import { withSavedResolution } from "./ComputerUseField";
import { withoutDecisionsMetadata } from "./decisionsModels";
import { createModelCascadeState } from "./applyModelsChange";
import {
  deriveSettingsSections,
  knownSectionLabel,
  type SectionDescriptor,
} from "./settingsSections";
import { SettingsNav } from "./SettingsNav";
import { BugReport } from "./BugReport";
import { PrivacyPolicyLink } from "./PrivacyPolicyLink";
import { ExtensionAnchor } from "../extensions/ExtensionAnchor";
import {
  extensionSectionId,
  useExtensionSettingsSections,
  useSettingsSectionAlters,
} from "../extensions/ExtensionSections";
import type { SettingsSectionDescriptor } from "../extensions/settings";
import {
  createSettingsSearch,
  SettingsSearchField,
  SettingsSearchResults,
  useResultsShowing,
} from "./SettingsSearchView";
import {
  buildSettingsSearchIndex,
  settingsIndexRowsKey,
  type SettingsSearchEntry,
} from "./settingsSearch";
import { revealWhenReady } from "./settingsReveal";
import { overrideTexts, SettingsSection } from "./SettingsSection";
import { useSettingsBlocks } from "./SettingsSpecialRows";
import {
  SettingsRowAlterContext,
  useSettingsRowAlters,
} from "../extensions/settingsRowAlter";
import { SettingsSkeleton } from "./SettingsSkeleton";
import { SettingsTileGrid } from "./SettingsTileGrid";
import { RestartNotice } from "./RestartNotice";
import {
  pendingAddresses,
  readSystemStatus,
  useSystemStatus,
} from "./systemStatusApi";
import {
  ensureSettingsConfig,
  afterSettingsConfigSaved,
  noteSettingsConfigSaved,
  refreshSettingsConfig,
  snapshotSettingsConfig,
  subscribeSettingsConfig,
} from "./settingsConfigStore";
import {
  serverSnapshotShellStack,
  snapshotShellStack,
  snapshotTouchOnly,
  subscribeShellStack,
} from "../shellBreakpoint";
import {
  parseAppHash,
  setSettingsHash,
  setSettingsSectionHash,
} from "../scheduler/hashRoute";
import { useT } from "../i18n/I18nProvider";
import { PanelHelp } from "../PanelHelp";
import { hasTranslation, translate } from "../i18n/i18n";
import { useRailCloseGuard, useRailEscapeStep } from "../nav/railEscape";
import { ConfirmDialog } from "../components/ConfirmDialog";
import { PaneHidden } from "../components/PanePortal";
import { environmentKey, getEnv } from "../env/remoteEnv";
import {
  flushStatisticsSettings,
  serverStatisticsSettingsDirty,
  statisticsSettingsDirty,
  subscribeStatisticsSettings,
} from "../statistics/statisticsSettingsStore";
import { settingsFormDirty } from "./settingsDirty";

const SETTINGS_HELP_PAGE = "surfaces/web-ui#settings-opening-and-saving";
const SETTINGS_SECTION_HELP = new Map([
  ["appearance", "surfaces/web-ui#appearance-theme--language"],
  ["extensions", "features/extensions#install-and-enable"],
  ["sessions_manager", "surfaces/web-ui#settings-session-management"],
  ["status", "surfaces/web-ui#system-settings-tab"],
  ["statistics", "features/statistics#switching-the-collection-off"],
  ["providers", "surfaces/web-ui#settings-provider-models"],
  ["models", "reference/config#models"],
  ["toolsets", "reference/config#toolsets"],
  ["agent", "reference/config#agent"],
  ["supervisor", "features/session-supervisor"],
  ["tools", "reference/config#tools"],
  ["mcp_servers", "features/mcp"],
  ["skills", "surfaces/web-ui#skill-marketplaces-settings-tab"],
  ["memory", "features/memory"],
  ["decisions", "features/decisions"],
  ["system", "reference/config#prompts"],
  ["compaction", "features/compaction"],
  ["subagents", "features/subagents"],
  ["hooks", "features/hooks"],
  ["scheduler", "operate/scheduler#enabling"],
  ["logger", "reference/config#logger"],
  ["metrics", "operate/monitoring"],
  ["browser", "features/browser"],
  ["httpserver", "surfaces/web-ui#settings-authentication"],
  ["gateways", "reference/config#gateways"],
  ["swarm", "operate/swarm#where-the-settings-live"],
  ["dashboard", "surfaces/dashboard#settings"],
]);

type ValidateResponse = { ok: boolean; error?: string };

/** How long a save that went through lights the Save button green. */
export const SAVE_SUCCESS_MS = 2000;

/**
 * Grey rows the section rail and the tile grid show in place of the tabs the
 * schema will bring, while the first read of the page is on its way.
 */
const PLACEHOLDER_TABS = 12;

/**
 * The form's document: the operator's edits (doc) over the config it started
 * from (base, null before the first read lands). While doc is base itself
 * nothing was edited, and a newer copy of the config may take its place. seen
 * is the last copy the draft was measured against, so a copy is taken or passed
 * over once. replaced counts the times a copy took the place of the document,
 * which an open row form re-reads its row by (SettingsArraySection).
 */
type Draft = {
  seen: Record<string, unknown> | null;
  base: Record<string, unknown> | null;
  doc: Record<string, unknown>;
  replaced: number;
};

function IconSave(props: { className?: string }) {
  return (
    <svg
      className={props.className}
      width="20"
      height="20"
      viewBox="0 0 24 24"
      fill="none"
      stroke="currentColor"
      strokeWidth="1.75"
      strokeLinecap="round"
      strokeLinejoin="round"
      aria-hidden
    >
      <path d="M19 21H5a2 2 0 0 1-2-2V5a2 2 0 0 1 2-2h11l5 5v11a2 2 0 0 1-2 2z" />
      <polyline points="17 21 17 13 7 13 7 21" />
      <polyline points="7 3 7 8 15 8" />
    </svg>
  );
}

function IconRefresh(props: { className?: string }) {
  return (
    <svg
      className={props.className}
      width="20"
      height="20"
      viewBox="0 0 24 24"
      fill="none"
      stroke="currentColor"
      strokeWidth="1.75"
      strokeLinecap="round"
      strokeLinejoin="round"
      aria-hidden
    >
      <polyline points="23 4 23 10 17 10" />
      <polyline points="1 20 1 14 7 14" />
      <path d="M3.51 9a9 9 0 0 1 14.85-3.36L23 10M1 14l4.64 4.36A9 9 0 0 0 20.49 15" />
    </svg>
  );
}

/** Back arrow (lucide arrow-left) for the mobile section-detail header. */
function IconArrowLeft(props: { className?: string }) {
  return (
    <svg
      className={props.className}
      width="18"
      height="18"
      viewBox="0 0 24 24"
      fill="none"
      stroke="currentColor"
      strokeWidth="1.9"
      strokeLinecap="round"
      strokeLinejoin="round"
      aria-hidden
    >
      <path d="M19 12H5" />
      <path d="M12 19l-7-7 7-7" />
    </svg>
  );
}

/** The drawer's title while a row of a list section is open: the form it
 * shows ("Provider settings"), the section's own name for a list without one. */
function itemFormTitle(section: SectionDescriptor): string {
  const key = `settings.item.${section.id}`;
  return hasTranslation(key) ? translate(key) : section.label;
}

/** Whether a node takes typed text, so a "/" typed there is a character. */
function takesTypedText(node: Element | null): boolean {
  if (
    node instanceof HTMLTextAreaElement ||
    node instanceof HTMLSelectElement
  ) {
    return true;
  }
  if (node instanceof HTMLInputElement) {
    return !/^(checkbox|radio|button|submit|reset|range|color|file|image)$/.test(
      node.type,
    );
  }
  return node instanceof HTMLElement && node.isContentEditable;
}

/** Whether the address keeps the history sidebar open (`?history=1`). */
function historyOpenInAddress(): boolean {
  const route = parseAppHash();
  return "historyOpen" in route && route.historyOpen;
}

/** Names a setting the address can take the operator to: tab, list row, box anchor. */
function settingKey(
  section: string | null,
  row: string | null,
  anchor: string,
): string {
  return JSON.stringify([section ?? "", row ?? "", anchor]);
}

export function Settings(props: {
  onClose: () => void;
  /** Called after the config is successfully saved so the app can re-fetch model metadata. */
  onConfigSaved?: () => void;
  /** Section id from the `#/settings/<section>` deep link (null = default/grid). */
  initialSection?: string | null;
  /** The row a list section has open, from `?id=` of that deep link. */
  initialItem?: string | null;
  /** The setting the deep link names, from `?field=` (the anchor of its box). */
  initialField?: string | null;
  /** The conversation on screen; the session table keeps it out of "delete all". */
  activeSessionId?: string;
  /** Session ids the table removed, so the shell can drop them from History. */
  onSessionsDeleted?: (ids: string[]) => void;
  /**
   * Workspace of the viewed session. The Subagents tab lists the definitions of
   * that workspace, because spawn_agent resolves them against the session's own
   * cwd.
   */
  workspacePath?: string | undefined;
  onSessionTagsChanged?: (id: string, tags: string[]) => void;
  onRestartOnboarding?: () => void;
  /**
   * The page is on a swarm relay: its settings are the relay's deployment and
   * its log, and there is no Sessions tab (issue #401).
   */
  relay?: boolean;
}) {
  // The schema and the config the app keeps for every open of the drawer
  // (settingsConfigStore.ts): the first open reads them, later ones draw from
  // the copy at once, and a reload of the server's config refreshes it.
  const copy = useSyncExternalStore(
    subscribeSettingsConfig,
    snapshotSettingsConfig,
    snapshotSettingsConfig,
  );
  const schema = copy.schema;
  // An open after a failed first read reads again (ensureSettingsConfig below):
  // until that read starts, the error of the attempt before is not the state
  // of this one, and the requested tab shows as loading, not as Appearance.
  const [mountCopy] = useState(copy);
  const retrying = copy === mountCopy && copy.error !== null;
  const loading = schema === null && (copy.error === null || retrying);
  const [draft, setDraft] = useState<Draft>(() => ({
    seen: copy.config,
    base: copy.config,
    doc: copy.config ?? {},
    replaced: 0,
  }));
  const modelCascade = useRef(createModelCascadeState()).current;
  // A save is on its way (Save, or Save and close).
  const [busy, setBusy] = useState(false);
  // A newer copy - the first read landing, the server's config reloaded by
  // anyone - replaces a form that holds no edits of its own; unsaved edits
  // stay, and Reload is the deliberate way to drop them. It is taken while
  // rendering, not in an effect after it: a frame drawn from the older document
  // would show a list with no rows, and the list reads an address naming one of
  // its rows as a stale one and rewrites it.
  if (copy.config !== null && copy.config !== draft.seen) {
    // No edits of its own: compared by value, so a form whose edit was put
    // back follows the server again - once no save is on its way, which may
    // still answer for the value put back.
    const untouched =
      draft.base === null ||
      draft.doc === draft.base ||
      (!busy && !settingsFormDirty(draft.base, draft.doc, copy.schema));
    setDraft(
      untouched
        ? {
            seen: copy.config,
            base: copy.config,
            doc: copy.config,
            replaced: draft.replaced + 1,
          }
        : { ...draft, seen: copy.config },
    );
  }
  const doc = draft.doc;
  // Counts the operator's edits (a newer copy taking the place of an untouched
  // form is none), so a save knows whether the form changed while it ran.
  const edits = useRef(0);
  const setDoc = useCallback((next: Record<string, unknown>) => {
    edits.current++;
    setDraft((d) => ({ ...d, doc: next }));
  }, []);
  useEffect(() => {
    void ensureSettingsConfig();
  }, []);
  const [error, setError] = useState<string | null>(null);
  // Whether the form holds edits that are not saved: Save stands out while it
  // does, and closing over them asks first (issue #485).
  const statisticsDirty = useSyncExternalStore(
    subscribeStatisticsSettings,
    statisticsSettingsDirty,
    serverStatisticsSettingsDirty,
  );
  const dirty =
    settingsFormDirty(draft.base, draft.doc, schema) || statisticsDirty;
  const [askClose, setAskClose] = useState(false);
  // The server this form was read from. A switch to or from Local stores the
  // new server and then reloads the page; a page kept by a stopped reload
  // still shows this form while every request goes to the other server.
  const [formEnv] = useState(() => environmentKey(getEnv()));
  const onOtherServer = useCallback(
    () => environmentKey(getEnv()) !== formEnv,
    [formEnv],
  );
  const { locale, t } = useT();
  // The query lives in a store outside the render, so typing never re-renders
  // the tab under the results: this component hears only when the results
  // start or stop showing.
  const [search] = useState(createSettingsSearch);
  const showing = useResultsShowing(search);
  const inputRef = useRef<HTMLInputElement>(null);
  const rootRef = useRef<HTMLElement>(null);
  const resultsId = useId();
  const [activeTab, setActiveTab] = useState<string>(
    props.initialSection ?? "",
  );
  // Animation feedback: bump reloadKey to replay the form dissolve/reappear on
  // reload; reloading spins the refresh icon; justSaved turns the save button
  // green for SAVE_SUCCESS_MS.
  const [reloadKey, setReloadKey] = useState(0);
  const [reloading, setReloading] = useState(false);
  const [justSaved, setJustSaved] = useState(false);
  const savedTimer = useRef<number | null>(null);
  useEffect(
    () => () => {
      if (savedTimer.current !== null) {
        window.clearTimeout(savedTimer.current);
      }
    },
    [],
  );
  const clearSaved = useCallback(() => {
    if (savedTimer.current !== null) {
      window.clearTimeout(savedTimer.current);
      savedTimer.current = null;
    }
    setJustSaved(false);
  }, []);
  const flashSaved = useCallback(() => {
    setJustSaved(true);
    if (savedTimer.current !== null) {
      window.clearTimeout(savedTimer.current);
    }
    savedTimer.current = window.setTimeout(() => {
      savedTimer.current = null;
      setJustSaved(false);
    }, SAVE_SUCCESS_MS);
  }, []);

  // On narrow shells the section picker is a tile grid (master) that opens one
  // section at a time (detail); `mobileDetailId` null means the grid is showing.
  const isMobileShell = useSyncExternalStore(
    subscribeShellStack,
    snapshotShellStack,
    serverSnapshotShellStack,
  );
  const [mobileDetailId, setMobileDetailId] = useState<string | null>(
    props.initialSection ?? null,
  );

  const relay = props.relay === true;
  // Sections an extension registered stand after the host's own, in the
  // weight their manifest-like registration asked for.
  const extensionSections = useExtensionSettingsSections();
  const sectionAlters = useSettingsSectionAlters();
  const rowAlters = useSettingsRowAlters();
  const settingsBlocks = useSettingsBlocks();
  const rowAlterContext = useMemo(
    () => ({ alters: rowAlters, texts: overrideTexts }),
    [rowAlters],
  );
  const sections = useMemo(() => {
    const base: SectionDescriptor[] = [
      ...deriveSettingsSections(schema, { relay }),
      ...extensionSections.map((s) => ({
        id: extensionSectionId(s.owner, s.id),
        label: s.title,
        kind: "ext_section" as const,
      })),
    ];
    if (!sectionAlters.length) return base;
    // The declare-then-alter pipeline over the tab list: a pass may hide,
    // retitle or reorder any tab, and one that throws loses only its say.
    let descriptors: readonly SettingsSectionDescriptor[] = base.map((s) =>
      Object.freeze({ id: s.id, label: s.label, kind: s.kind }),
    );
    for (const row of sectionAlters) {
      try {
        const next = row.run(descriptors);
        if (Array.isArray(next)) descriptors = next;
      } catch {
        /* a pass that throws keeps the list as it was */
      }
    }
    return descriptors
      .map((descriptor) => {
        const found = base.find((section) => section.id === descriptor.id);
        return found ? { ...found, label: descriptor.label } : null;
      })
      .filter((section): section is SectionDescriptor => section !== null);
  }, [schema, locale, relay, extensionSections, sectionAlters]);
  // A tab the address names that is not among the tabs yet: the schema that
  // describes it is on its way. It shows as a skeleton rather than as another
  // tab first (Appearance, which needs no schema, used to stand in for it).
  const pendingTab = (id: string | null): string | null =>
    loading && id && !sections.some((s) => s.id === id) ? id : null;
  const activeSection =
    sections.find((s) => s.id === activeTab) ??
    (pendingTab(activeTab) ? null : (sections[0] ?? null));
  const mobileSection = mobileDetailId
    ? (sections.find((s) => s.id === mobileDetailId) ?? null)
    : null;
  const mobilePending = pendingTab(mobileDetailId);

  // The status the System tab shows is read once when the drawer opens, for the
  // number on its rail entry and tile, and then follows every read the tab or a
  // save makes (systemStatusApi.ts). A relay's home has no such tab and reads
  // nothing; nothing is read while the drawer is closed. The read waits for the
  // schema, which says whether the server is a relay: App learns it from the
  // relay itself and may open the drawer before it knows.
  const hasStatusTab = sections.some((s) => s.kind === "status");
  const schemaRead = schema !== null;
  useEffect(() => {
    if (hasStatusTab && schemaRead) {
      void readSystemStatus();
    }
  }, [hasStatusTab, schemaRead]);
  const attention = useSystemStatus((s) => s.doc?.attention?.length ?? 0);
  const badges = useMemo(
    (): Record<string, number> => (attention > 0 ? { status: attention } : {}),
    [attention],
  );
  // A restart the saved settings wait for: null when none does, the refusal
  // (empty when nothing refused) when one does.
  const restart = useSystemStatus((s) => {
    const d = s.doc;
    return d && (d.restartRequired === true || d.restartRefused)
      ? (d.restartRefused ?? "")
      : null;
  });
  const restartAddress = useSystemStatus((s) =>
    s.doc ? pendingAddresses(s.doc) : "",
  );
  // Said over the tabs once a save has been made, unless the System tab is on
  // screen and says it itself.
  const [savedOnce, setSavedOnce] = useState(false);
  const statusOpen =
    (isMobileShell ? mobileSection : activeSection)?.kind === "status";

  // Editing outside a list never rebuilds the index; row names and public row
  // metadata do, because a declarative block's match can depend on them.
  const rowsKey = settingsIndexRowsKey(doc);
  const index = useMemo(
    () =>
      buildSettingsSearchIndex({
        sections,
        schema,
        doc,
        rowAlters,
        blocks: settingsBlocks,
      }),
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [sections, schema, rowsKey, locale, rowAlters, settingsBlocks],
  );

  // A trip to a setting: a result opened or an address that names one. Each
  // request is a new object, so choosing the same result again goes again.
  // Opening a result opens its tab and row through the address, which also
  // names the setting; the effect below then takes the operator to it. A trip
  // outlives a second when its tab is a chunk still loading, so ordinary
  // navigation ends it (navigateTo, backToGrid, the address below): coming
  // back to the tab must not revive a reveal the operator walked away from.
  const [trip, setTrip] = useState<{ entry: SettingsSearchEntry } | null>(null);

  // Reflect the `#/settings/<section>` deep link (initial load and browser
  // back/forward) into local tab state; writing the hash below re-enters here
  // with the same value, so this is a no-op on self-initiated changes. An
  // address that names another section than the trip's ends the trip.
  const routeSection = props.initialSection ?? null;
  useEffect(() => {
    setActiveTab(routeSection ?? "");
    setMobileDetailId(routeSection);
    setTrip((t) => (t !== null && t.entry.section !== routeSection ? null : t));
  }, [routeSection]);

  // Selecting a section, a list row or a setting anchors it in the URL and puts
  // the search results away, keeping the query. A rail click or a tile names
  // neither a row nor a setting, so the address loses both.
  const selectSection = useCallback(
    (id: string, row?: string, field?: string) => {
      search.hide();
      setActiveTab(id);
      setMobileDetailId(id);
      if (row === undefined && field === undefined) {
        setSettingsSectionHash(id);
      } else {
        setSettingsSectionHash(id, {
          item: row ?? null,
          field: field ?? null,
          historySidebar: historyOpenInAddress(),
        });
      }
    },
    [search],
  );

  // A rail entry or a tile is ordinary navigation: it ends a trip still waiting
  // for its tab. selectSection itself must not, since openResult sets the trip
  // and then calls it.
  const navigateTo = useCallback(
    (id: string) => {
      setTrip(null);
      selectSection(id);
    },
    [selectSection],
  );

  // Mobile back to the tile grid drops the section anchor.
  const backToGrid = useCallback(() => {
    setTrip(null);
    setMobileDetailId(null);
    setSettingsHash();
  }, []);

  // The head is the way back, on every width. With a row of a list section
  // open (a provider, a model) it is titled after that form and its arrow
  // closes the form back onto the list; on the narrow shell, with no row open,
  // it names the section and its arrow goes back to the tiles.
  const [rowOpen, setRowOpen] = useState(false);
  const [closeRowSignal, setCloseRowSignal] = useState(0);
  const headSection = isMobileShell ? mobileSection : activeSection;
  const helpSection = !showing
    ? (headSection?.id ??
      (isMobileShell ? mobilePending : pendingTab(activeTab)))
    : null;
  const helpPage =
    SETTINGS_SECTION_HELP.get(helpSection ?? "") ?? SETTINGS_HELP_PAGE;
  // A row editor can still hold input that has not reached the settings draft.
  const openHelpInNewTab = dirty || rowOpen;
  const rowTitle = rowOpen && headSection ? itemFormTitle(headSection) : null;
  const closeRowForm = useCallback(() => setCloseRowSignal((n) => n + 1), []);

  // Closing over unsaved edits asks first: they would be gone with the drawer.
  const requestClose = useCallback(() => {
    if (dirty) {
      setAskClose(true);
      return;
    }
    props.onClose();
  }, [dirty, props]);

  // Escape clears the search while its results show, takes the step the head's
  // arrow takes while the head shows one, asks before it closes over unsaved
  // edits, and closes the drawer otherwise (nav/railEscape.ts).
  useRailEscapeStep(
    "settings",
    showing
      ? search.clear
      : rowTitle && headSection
        ? closeRowForm
        : isMobileShell && (mobileSection || mobilePending)
          ? backToGrid
          : dirty
            ? requestClose
            : null,
  );

  // The setting last taken to: the address read back after a choice names it
  // again and is no second trip.
  const takenTo = useRef<string | null>(null);
  const openResult = useCallback(
    (entry: SettingsSearchEntry) => {
      search.choose(entry.id);
      setTrip({ entry });
      takenTo.current =
        entry.anchor === null
          ? null
          : settingKey(entry.section, entry.row, entry.anchor);
      selectSection(
        entry.section,
        entry.row ?? undefined,
        entry.anchor ?? undefined,
      );
    },
    [search, selectSection],
  );
  useEffect(() => {
    const root = rootRef.current;
    if (trip === null || root === null) {
      return undefined;
    }
    return revealWhenReady(root, trip.entry, {
      touchOnly: snapshotTouchOnly(),
      reducedMotion: motionIsReduced(),
    });
  }, [trip, draft.replaced]);

  // An address that names a setting (a pasted link, a reload, the Mini App's
  // launch) is followed like a choice. The index may not hold it yet, so this
  // asks again when the index changes; an unknown setting leaves the tab open.
  const routeItem = props.initialItem ?? null;
  const routeField = props.initialField ?? null;
  const routeSetting =
    routeField === null
      ? null
      : settingKey(routeSection, routeItem, routeField);
  useEffect(() => {
    if (routeField === null || routeSetting === null) {
      takenTo.current = null;
      return;
    }
    if (takenTo.current === routeSetting) {
      return;
    }
    const entry = index.find(
      (e) =>
        e.anchor === routeField &&
        e.section === routeSection &&
        e.row === routeItem,
    );
    if (entry === undefined) {
      return;
    }
    takenTo.current = routeSetting;
    // A link followed while results show puts them away, as a choice does,
    // or the setting would wait under them until the reveal gives up.
    search.hide();
    setTrip({ entry });
  }, [routeSetting, routeField, routeSection, routeItem, index, search]);

  // "/" puts the cursor in the search unless a field has it or a dialog is
  // open. On the narrow shell with a tab open the field is not drawn: go back
  // to the tiles first and focus it once it is.
  const tabOpenOnStack = Boolean(
    isMobileShell && (mobileSection || mobilePending),
  );
  const focusSearchPending = useRef(false);
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (
        e.key !== "/" ||
        e.ctrlKey ||
        e.metaKey ||
        e.altKey ||
        e.defaultPrevented ||
        takesTypedText(document.activeElement) ||
        document.querySelector('[aria-modal="true"]') !== null
      ) {
        return;
      }
      if (tabOpenOnStack) {
        e.preventDefault();
        focusSearchPending.current = true;
        backToGrid();
        return;
      }
      const input = inputRef.current;
      if (input !== null && !input.disabled) {
        e.preventDefault();
        input.focus();
      }
    };
    document.addEventListener("keydown", onKey);
    return () => document.removeEventListener("keydown", onKey);
  }, [tabOpenOnStack, backToGrid]);
  useEffect(() => {
    if (!focusSearchPending.current) {
      return;
    }
    const input = inputRef.current;
    if (input !== null) {
      focusSearchPending.current = false;
      input.focus();
    }
  });

  // Results are drawn over the tiles only; a tab opened meanwhile puts them away.
  useEffect(() => {
    if (showing && tabOpenOnStack) {
      search.hide();
    }
  }, [showing, tabOpenOnStack, search]);

  // The backdrop beside the drawer closes it like its close button does.
  useRailCloseGuard("settings", dirty ? requestClose : null);

  // A page reloaded or closed over unsaved edits asks the browser first. The
  // reload of a switch to another server is not held up: the edits belong to
  // the server being left.
  useEffect(() => {
    if (!dirty) {
      return;
    }
    const onLeave = (e: BeforeUnloadEvent) => {
      if (onOtherServer()) {
        return;
      }
      e.preventDefault();
      e.returnValue = "";
    };
    window.addEventListener("beforeunload", onLeave);
    return () => window.removeEventListener("beforeunload", onLeave);
  }, [dirty, onOtherServer]);

  // Reload with visible feedback: spin the refresh icon and replay the form
  // dissolve/reappear animation (key bump remounts the content) while re-fetching.
  // It is the deliberate way back to what the server has, so the form takes the
  // new copy over the edits it held when Reload was pressed - not over any typed
  // while the read was on its way.
  const onReload = useCallback(async () => {
    const pressedOn = doc;
    setReloading(true);
    setReloadKey((k) => k + 1);
    setError(null);
    try {
      const [read] = await Promise.all([
        refreshSettingsConfig(),
        new Promise((r) => window.setTimeout(r, 500)),
      ]);
      if (read.ok && read.copy.config) {
        const fresh = read.copy.config;
        setDraft((d) =>
          d.doc === pressedOn
            ? { seen: fresh, base: fresh, doc: fresh, replaced: d.replaced + 1 }
            : { ...d, seen: fresh },
        );
      } else if (!read.ok) {
        setError(
          translate("settings.error.failedToLoad", { error: read.error }),
        );
      }
    } finally {
      setReloading(false);
    }
  }, [doc]);

  const onSave = useCallback(async (): Promise<boolean> => {
    if (onOtherServer()) {
      setError(translate("settings.error.otherServer"));
      return false;
    }
    if (Array.isArray(doc.models)) {
      const index = doc.models.findIndex((row) => {
        const ref = String(row?.model ?? "").trim();
        const slash = ref.indexOf("/");
        return slash <= 0 || slash === ref.length - 1;
      });
      if (index >= 0) {
        setError(translate("settings.error.incompleteModel", { n: index + 1 }));
        return false;
      }
    }
    const sent = withSavedResolution(doc);
    if (!sent) {
      setError(translate("settings.error.screenshotResolution"));
      return false;
    }
    const editsAtSend = edits.current;
    const replacedAtSend = draft.replaced;
    setBusy(true);
    setError(null);
    // The statistics tab writes its own route, not the configuration
    // document; this Save is the one the person presses for either.
    try {
      await flushStatisticsSettings();
    } catch (e) {
      setBusy(false);
      setError(
        e instanceof Error
          ? e.message
          : translate("settings.error.requestFailed"),
      );
      return false;
    }
    // The green of an earlier save says nothing about this one.
    clearSaved();
    try {
      const body = JSON.stringify(withoutDecisionsMetadata(sent));
      const v = await fetch("/coddy/config/validate", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body,
      });
      const vj = (await v.json()) as ValidateResponse;
      if (!vj.ok) {
        setError(vj.error || translate("settings.error.validationFailed"));
        return false;
      }
      // Every request goes to the server the page talks to now: a switch
      // while the validation ran must not take this form there.
      if (onOtherServer()) {
        setError(translate("settings.error.otherServer"));
        return false;
      }
      const p = await fetch("/coddy/config", {
        method: "PUT",
        headers: { "Content-Type": "application/json" },
        body,
      });
      const pj = (await p.json()) as ValidateResponse;
      if (!p.ok || !pj.ok) {
        setError(
          pj.error ||
            translate("settings.error.saveFailed", { status: p.status }),
        );
        return false;
      }
      // Green says the form on screen is saved. Edits typed while the request
      // was on its way are not in the file, so they leave the button as it is
      // and the form as holding unsaved edits.
      if (edits.current === editsAtSend) {
        flashSaved();
      }
      // Use the redacted copy even if refresh fails. A newer edit stays in the
      // form, but unchanged write-only inputs and consumed clear flags do not.
      if (onOtherServer()) {
        return false;
      }
      const saved = noteSettingsConfigSaved(sent);
      setDraft((d) =>
        d.replaced === replacedAtSend
          ? {
              ...d,
              seen: saved,
              base: saved,
              doc:
                d.doc === doc ? saved : afterSettingsConfigSaved(d.doc, sent),
            }
          : d,
      );
      props.onConfigSaved?.();
      setBusy(false);
      void refreshSettingsConfig();
      // A saved address or port waits for a restart: the tab says so, and a
      // server that does not know the route says nothing at all.
      if (hasStatusTab) {
        setSavedOnce(true);
        void readSystemStatus({ fresh: true });
      }
      // The form is saved as it stands only when nothing was typed meanwhile:
      // Save and close keeps the drawer open over edits the save did not take.
      return edits.current === editsAtSend;
    } catch (e) {
      setError(
        e instanceof Error
          ? e.message
          : translate("settings.error.requestFailed"),
      );
      return false;
    } finally {
      setBusy(false);
    }
  }, [
    doc,
    draft.replaced,
    clearSaved,
    flashSaved,
    props,
    onOtherServer,
    hasStatusTab,
  ]);

  const saveAndClose = useCallback(async () => {
    setAskClose(false);
    if (!dirty || (await onSave())) {
      props.onClose();
    }
  }, [dirty, onSave, props]);

  // A close asked for while a save was on its way: once that save leaves
  // nothing unsaved, the drawer closes as it was asked to.
  useEffect(() => {
    if (askClose && !dirty && !busy) {
      setAskClose(false);
      props.onClose();
    }
  }, [askClose, dirty, busy, props]);

  // Renders the content panel for a section, reusing the schema-present and
  // appearance-without-schema paths for both the desktop rail and the mobile
  // tile-grid detail view.
  const renderSectionBody = (section: SectionDescriptor, hidden = false) => {
    if (schema) {
      return (
        <div
          className="settings-scroll"
          data-settings-tab={section.id}
          hidden={hidden}
        >
          <div
            className={`settings-body${reloadKey > 0 ? " settings-form-anim" : ""}`}
            key={reloadKey}
          >
            <SettingsSection
              section={section}
              schema={schema}
              doc={doc}
              setDoc={setDoc}
              modelCascade={modelCascade}
              onRestartOnboarding={props.onRestartOnboarding}
              // The address names a row of one section. For the render in
              // which the tab has not caught up with a new address yet,
              // another section must not take that name for its own (it
              // would find no such row and rewrite the address to its list).
              routeItem={
                section.id === (props.initialSection ?? "")
                  ? (props.initialItem ?? null)
                  : null
              }
              // Only the section the address names writes it back: in the
              // render where the tab lags a new address, the old section
              // would otherwise report its closed form and undo the jump.
              onRouteItemChange={
                section.id === (props.initialSection ?? "")
                  ? (item) => {
                      // Only the row a search or link opened keeps the setting.
                      const at = parseAppHash();
                      setSettingsSectionHash(section.id, {
                        item,
                        field:
                          at.branch === "settings" &&
                          at.section === section.id &&
                          at.item === item
                            ? at.field
                            : null,
                        historySidebar: historyOpenInAddress(),
                      });
                    }
                  : undefined
              }
              hideBackLink
              onEditingChange={setRowOpen}
              closeSignal={closeRowSignal}
              replacedSignal={draft.replaced}
              {...(props.activeSessionId
                ? { activeSessionId: props.activeSessionId }
                : {})}
              {...(props.onSessionsDeleted
                ? { onSessionsDeleted: props.onSessionsDeleted }
                : {})}
              workspacePath={props.workspacePath}
              {...(props.onSessionTagsChanged
                ? { onSessionTagsChanged: props.onSessionTagsChanged }
                : {})}
            />
          </div>
        </div>
      );
    }
    // Appearance, Sessions and System are client-side content (the theme
    // picker, the session table, the status page), available before the config
    // schema loads, and they render in the normal scroll flow like any other tab.
    if (
      section.kind === "appearance" ||
      section.kind === "statistics" ||
      section.kind === "sessions" ||
      section.kind === "status"
    ) {
      return (
        <div
          className="settings-scroll"
          data-settings-tab={section.id}
          hidden={hidden}
        >
          <div className="settings-body">
            <SettingsSection
              section={section}
              schema={{ type: "object", properties: {} } as JsonSchema}
              doc={doc}
              setDoc={setDoc}
              modelCascade={modelCascade}
              onRestartOnboarding={props.onRestartOnboarding}
              {...(props.activeSessionId
                ? { activeSessionId: props.activeSessionId }
                : {})}
              {...(props.onSessionsDeleted
                ? { onSessionsDeleted: props.onSessionsDeleted }
                : {})}
              {...(props.onSessionTagsChanged
                ? { onSessionTagsChanged: props.onSessionTagsChanged }
                : {})}
            />
          </div>
        </div>
      );
    }
    return loading ? <SettingsSkeleton /> : null;
  };

  const searchField = () => (
    <SettingsSearchField
      search={search}
      index={index}
      inputRef={inputRef}
      resultsId={resultsId}
      disabled={loading}
      onOpen={openResult}
    />
  );

  return (
    <SettingsRowAlterContext.Provider value={rowAlterContext}>
      <aside
        ref={rootRef}
        className="sessions settings drawer"
        aria-label={t("settings.aria.panel")}
        data-testid="settings-screen"
        data-variant="drawer"
      >
        <div className="sessions-head">
          <span className="settings-head-titlegroup">
            {rowTitle && headSection && !showing ? (
              <>
                <button
                  type="button"
                  className="settings-head-back"
                  aria-label={t("settings.array.backTo", {
                    list: headSection.label,
                  })}
                  title={t("settings.array.backTo", {
                    list: headSection.label,
                  })}
                  data-testid="settings-head-back"
                  onClick={closeRowForm}
                >
                  <IconArrowLeft />
                </button>
                <span className="settings-head-section">{rowTitle}</span>
              </>
            ) : isMobileShell && (mobileSection || mobilePending) ? (
              <>
                <button
                  type="button"
                  className="settings-head-back"
                  aria-label={t("settings.backToSections")}
                  title={t("settings.backToSections")}
                  data-testid="settings-head-back"
                  onClick={backToGrid}
                >
                  <IconArrowLeft />
                </button>
                <span className="settings-head-section">
                  {mobileSection
                    ? mobileSection.label
                    : (knownSectionLabel(mobilePending ?? "") ?? "")}
                </span>
              </>
            ) : (
              <span>{t("settings.title")}</span>
            )}
            <PanelHelp page={helpPage} newTab={openHelpInNewTab} />
          </span>
          <button
            type="button"
            className="sessions-close"
            aria-label={t("settings.aria.close")}
            data-testid="settings-drawer-close"
            onClick={requestClose}
          >
            ×
          </button>
        </div>

        {/* The status band says what went wrong, in words; a save that went
          through says so on the Save button alone. */}
        {copy.error ||
        error ||
        (savedOnce && !statusOpen && restart !== null) ? (
          <div className="settings-lead-pane">
            {copy.error ? (
              <p className="settings-error">
                {t("settings.error.failedToLoad", { error: copy.error })}
              </p>
            ) : null}
            {error ? <p className="settings-error">{error}</p> : null}
            {savedOnce && !statusOpen && restart !== null ? (
              <RestartNotice refused={restart} address={restartAddress} />
            ) : null}
          </div>
        ) : null}

        <div className="settings-stack">
          {isMobileShell ? (
            mobileSection ? (
              <div className="settings-mobile-detail">
                {renderSectionBody(mobileSection)}
              </div>
            ) : mobilePending ? (
              <div className="settings-mobile-detail">
                <SettingsSkeleton />
              </div>
            ) : (
              <div className="settings-grid-view">
                <div className="settings-grid-search">{searchField()}</div>
                {showing ? (
                  <SettingsSearchResults
                    id={resultsId}
                    search={search}
                    index={index}
                    onOpen={openResult}
                  />
                ) : (
                  <SettingsTileGrid
                    sections={sections}
                    onSelect={navigateTo}
                    placeholders={loading ? PLACEHOLDER_TABS : 0}
                    badges={badges}
                  />
                )}
              </div>
            )
          ) : (
            <div className="settings-tabs-layout">
              <SettingsNav
                sections={sections}
                active={showing || !activeSection ? "" : activeSection.id}
                onSelect={navigateTo}
                placeholders={loading ? PLACEHOLDER_TABS : 0}
                search={searchField()}
                badges={badges}
              />
              {/* The tab stays mounted under the results, hidden and deaf
                (PaneHidden), so its edits survive a query cleared unchosen. */}
              <PaneHidden.Provider value={showing}>
                {activeSection ? (
                  renderSectionBody(activeSection, showing)
                ) : loading ? (
                  <SettingsSkeleton />
                ) : null}
              </PaneHidden.Provider>
              {showing ? (
                <SettingsSearchResults
                  id={resultsId}
                  search={search}
                  index={index}
                  onOpen={openResult}
                />
              ) : null}
            </div>
          )}

          <div className="scheduler-drawer-footer settings-footer-actions">
            <ExtensionAnchor name="settings.footer" />
            {!isMobileShell || (!mobileSection && !mobilePending) ? (
              <div className="settings-support-actions">
                <BugReport />
                <PrivacyPolicyLink />
              </div>
            ) : null}
            <span
              className="settings-save-status"
              data-testid="settings-save-status"
            >
              {dirty ? t("settings.status.unsaved") : ""}
            </span>
            <button
              type="button"
              className="settings-btn settings-btn-icon"
              data-testid="settings-reload"
              disabled={busy || reloading}
              title={t("settings.reload.title")}
              aria-label={t("settings.reload.aria")}
              onClick={() => void onReload()}
            >
              <IconRefresh
                className={`settings-footer-icon-svg${reloading ? " settings-icon-spin" : ""}`}
              />
            </button>
            <button
              type="button"
              className={`settings-btn settings-btn-primary settings-btn-icon${justSaved && !dirty ? " is-saved" : ""}${dirty ? " is-dirty" : ""}`}
              data-testid="settings-save"
              disabled={busy || !schema}
              title={
                dirty ? t("settings.save.dirtyTitle") : t("settings.save.title")
              }
              aria-label={
                dirty ? t("settings.save.dirtyAria") : t("settings.save.aria")
              }
              onClick={() => void onSave()}
            >
              <IconSave className="settings-footer-icon-svg" />
            </button>
            {/* The green button is the whole message on screen; a screen reader
              hears it here. */}
            <span className="sr-only" role="status">
              {justSaved && !dirty ? t("settings.save.saved") : ""}
            </span>
          </div>
        </div>
        <ConfirmDialog
          open={askClose}
          title={t("settings.close.title")}
          message={t("settings.close.message")}
          confirmLabel={t("settings.close.save")}
          cancelLabel={t("settings.close.keep")}
          variant="primary"
          ariaLabel={t("settings.close.title")}
          onConfirm={() => void saveAndClose()}
          onCancel={() => setAskClose(false)}
          confirming={busy}
          dataTestId="settings-close-dialog"
        />
      </aside>
    </SettingsRowAlterContext.Provider>
  );
}
