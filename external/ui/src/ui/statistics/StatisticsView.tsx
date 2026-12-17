import { useCallback, useEffect, useRef, useState } from "react";
import { ProviderLimits } from "./ProviderLimits";
import { StatisticsSheet } from "./StatisticsSheet";
import { useT } from "../i18n/I18nProvider";
import { PanelHelp } from "../PanelHelp";
import { CoddyWorkIndicator } from "../messages/CoddyWorkIndicator";
import { ActivityCalendar } from "./ActivityCalendar";
import {
  browserTimezone,
  exportStatistics,
  statisticsRelay,
  statisticsRequest,
  type Breakdown,
  type StatisticsCurrency,
  type StatisticsData,
  type StatisticsSettings,
} from "./api";

/** Sliders, as the conversation list draws its filters. */
function IconFilters() {
  return (
    <svg
      width="16"
      height="16"
      viewBox="0 0 24 24"
      fill="none"
      stroke="currentColor"
      strokeWidth="1.9"
      strokeLinecap="round"
      aria-hidden
    >
      <path d="M4 7h10" />
      <path d="M18 7h2" />
      <path d="M4 17h4" />
      <path d="M12 17h8" />
      <circle cx="16" cy="7" r="2" />
      <circle cx="10" cy="17" r="2" />
    </svg>
  );
}

export default function StatisticsView({
  onClose,
  onSettings,
  swarm,
  relayHome,
  cwd,
}: {
  onClose: () => void;
  onSettings: () => void;
  swarm: boolean;
  relayHome: boolean;
  cwd: string;
}) {
  const { t, locale } = useT();
  const [tab, setTab] = useState<"overview" | "limits">("overview");
  const [data, setData] = useState<StatisticsData | null>(null);
  const [error, setError] = useState("");
  const [timezone, setTimezone] = useState(browserTimezone);
  const [period, setPeriod] = useState("year");
  const [from, setFrom] = useState("");
  const [to, setTo] = useState("");
  const [model, setModel] = useState("");
  const [provider, setProvider] = useState("");
  const [project, setProject] = useState("");
  const [source, setSource] = useState("");
  const [scope, setScope] = useState(relayHome ? "swarm" : "local");
  const [node, setNode] = useState("");
  const [mode, setMode] = useState<"days" | "weeks" | "cumulative">("days");
  const [working, setWorking] = useState(false);
  const [currencySaving, setCurrencySaving] = useState(false);
  const [filtersOpen, setFiltersOpen] = useState(false);
  const [importDismissed, setImportDismissed] = useState(false);
  const [actionsOpen, setActionsOpen] = useState(false);
  const actionsRef = useRef<HTMLDivElement>(null);
  const openSettings = () => {
    actionsRef.current?.querySelector("button")?.focus();
    setActionsOpen(false);
    onSettings();
  };
  useEffect(() => {
    if (!actionsOpen) return;
    const outside = (e: PointerEvent) => {
      if (!actionsRef.current?.contains(e.target as Node))
        setActionsOpen(false);
    };
    const key = (e: KeyboardEvent) => {
      if (e.key !== "Escape") return;
      e.preventDefault();
      e.stopImmediatePropagation();
      setActionsOpen(false);
      actionsRef.current?.querySelector("button")?.focus();
    };
    document.addEventListener("pointerdown", outside);
    window.addEventListener("keydown", key, true);
    return () => {
      document.removeEventListener("pointerdown", outside);
      window.removeEventListener("keydown", key, true);
    };
  }, [actionsOpen]);
  const request = useRef(0);
  const aggregate = scope === "swarm";
  const read = useCallback(async () => {
    const id = ++request.current;
    try {
      const q = new URLSearchParams({ timezone, cwd });
      if (period === "custom") {
        if (from) q.set("from", from);
        if (to) q.set("to", to);
      } else if (period !== "all") {
        const today = new Intl.DateTimeFormat("en-CA", {
          timeZone: timezone,
          year: "numeric",
          month: "2-digit",
          day: "2-digit",
        }).format(new Date());
        const first = new Date(today + "T12:00:00Z");
        first.setUTCDate(
          first.getUTCDate() -
            (period === "7" ? 6 : period === "30" ? 29 : 364),
        );
        q.set("from", first.toISOString().slice(0, 10));
        q.set("to", today);
      }
      for (const [key, value] of Object.entries({
        model,
        provider,
        project,
        source,
        node,
      }))
        if (value) q.set(key, value);
      const next = await statisticsRequest<StatisticsData>(
        `${aggregate ? "/swarm/statistics" : "/coddy/statistics"}?${q}`,
        undefined,
        aggregate ? statisticsRelay() : undefined,
      );
      if (request.current !== id) return;
      // The server lays its own screen out in the zone it was given, so the
      // zone saved on it has to be the one asked for. Taken from the settings
      // rather than from the answer's own zone, which is what was just sent.
      if (
        !aggregate &&
        next.settings?.timezone &&
        next.settings.timezone !== timezone
      )
        setTimezone(next.settings.timezone);
      setData(next);
      setError("");
    } catch (e) {
      if (request.current === id) setError(String(e));
    }
  }, [
    timezone,
    cwd,
    period,
    from,
    to,
    model,
    provider,
    project,
    source,
    aggregate,
    node,
  ]);
  // A report is a read of the whole journal on the server, so the screen asks
  // again often only while an import is moving; otherwise it keeps the last
  // answer on screen and refreshes on the slow beat.
  const importRunning =
    data?.settings?.import?.state === "running" ||
    (data?.nodes ?? []).some((n) => n.import.state === "running");
  useEffect(() => {
    void read();
    const timer = setInterval(
      () => {
        if (!document.hidden) void read();
      },
      importRunning ? 5000 : 30000,
    );
    return () => {
      request.current++;
      clearInterval(timer);
    };
  }, [read, importRunning]);
  const importHistory = async (action: "start" | "skip") => {
    setWorking(true);
    try {
      const targets = aggregate
        ? (data?.nodes ?? []).filter(
            (n) =>
              (!node || n.dataset === node) &&
              (action === "skip"
                ? n.import.state === "pending"
                : ["pending", "interrupted", "error"].includes(n.import.state)),
          )
        : [null];
      const outcomes = await Promise.allSettled(
        targets.map((n) =>
          statisticsRequest(
            `${n ? n.path.map((part) => "/swarm/nodes/" + encodeURIComponent(part)).join("") : ""}/coddy/statistics/import`,
            { method: "POST", body: JSON.stringify({ action }) },
            aggregate ? statisticsRelay() : undefined,
          ),
        ),
      );
      const failures = outcomes.filter(
        (v): v is PromiseRejectedResult => v.status === "rejected",
      );
      if (failures.length)
        throw new Error(failures.map((v) => String(v.reason)).join("; "));
      await read();
    } catch (e) {
      setError(String(e));
    } finally {
      setWorking(false);
    }
  };
  const nf = new Intl.NumberFormat(locale, {
    notation: "compact",
    maximumFractionDigits: 1,
  });
  const number = (v: number | null | undefined) =>
    v == null ? "—" : nf.format(v);
  const displayCurrency = data?.settings?.currency ?? "USD";
  const usdToRub =
    data?.settings?.usdToRub != null &&
    Number.isFinite(data.settings.usdToRub) &&
    data.settings.usdToRub > 0
      ? data.settings.usdToRub
      : 90;
  const cost = (value: number | null | undefined) =>
    value == null
      ? "—"
      : new Intl.NumberFormat(locale, {
          style: "currency",
          currency: displayCurrency,
          maximumFractionDigits: 2,
        }).format(displayCurrency === "RUB" ? value * usdToRub : value);
  const exchangeRate = new Intl.NumberFormat(locale, {
    maximumFractionDigits: 2,
  }).format(usdToRub);
  const duration = (v: number | null | undefined) =>
    v == null
      ? "—"
      : v < 60000
        ? t("stats.durationSeconds", { seconds: Math.floor(v / 1000) })
        : v < 3600000
          ? t("stats.durationMinutes", { minutes: Math.floor(v / 60000) })
          : t("stats.duration", {
              hours: Math.floor(v / 3600000),
              minutes: Math.floor(v / 60000) % 60,
            });
  const totals = data?.report.totals;
  const all = data?.allTime;
  const nodeImports = (data?.nodes ?? [])
    .filter((n) => !node || n.dataset === node)
    .map((n) => n.import);
  const imp =
    aggregate && nodeImports.length
      ? {
          state: nodeImports.some((s) => s.state === "pending")
            ? "pending"
            : nodeImports.some((s) => s.state === "running")
              ? "running"
              : nodeImports.some((s) =>
                    ["error", "interrupted"].includes(s.state),
                  )
                ? "interrupted"
                : "complete",
          done: nodeImports.reduce((n, s) => n + s.done, 0),
          total: nodeImports.reduce((n, s) => n + s.total, 0),
          failed: nodeImports.reduce((n, s) => n + s.failed, 0),
        }
      : data?.settings?.import;
  const sourceName = (name: string) =>
    (
      ({
        local: t("stats.source.local"),
        console: t("stats.source.console"),
        acp: t("stats.source.acp"),
        webui: t("stats.source.webui"),
        api: "HTTP API",
        subagent: t("stats.source.subagent"),
        memory: t("stats.source.memory"),
        scheduler: t("stats.source.scheduler"),
        background: t("stats.source.background"),
        followup: t("stats.source.followup"),
        print: t("stats.source.print"),
        "gateway:telegram": "Telegram",
        "gateway:pachca": "Pachca",
      }) as Record<string, string>
    )[name] ?? name;
  // A filter is a plain menu of the browser's: the list of a project or a
  // model is long, and an inline one pushed the sheet's own rows apart.
  const activeFilters = (
    tab === "overview" ? [project, provider, model, source, node] : [node]
  ).filter(Boolean).length;
  const clearFilters = () => {
    setProject("");
    setProvider("");
    setModel("");
    setSource("");
    setNode("");
  };
  const chooseDisplayCurrency = async (currency: StatisticsCurrency) => {
    if (!data || aggregate || currencySaving || currency === displayCurrency)
      return;
    setCurrencySaving(true);
    setError("");
    try {
      const saved = await statisticsRequest<StatisticsSettings>(
        "/coddy/statistics/settings",
        { method: "PUT", body: JSON.stringify({ currency }) },
      );
      request.current++;
      setData((current) =>
        current
          ? {
              ...current,
              settings: {
                ...(current.settings ?? {}),
                ...saved,
                currency: saved.currency ?? currency,
              },
            }
          : current,
      );
      void read();
    } catch (e) {
      setError(String(e));
    } finally {
      setCurrencySaving(false);
    }
  };
  const select = (
    label: string,
    value: string,
    change: (v: string) => void,
    rows: Breakdown[] = [],
  ) => (
    <label className="statistics-filter">
      <span>{t(label)}</span>
      <span className="appearance-language-select-wrap">
        <select
          className="appearance-language-select"
          aria-label={t(label)}
          value={value}
          onChange={(e) => change(e.target.value)}
        >
          <option value="">{t("stats.all")}</option>
          {rows.map((row) => (
            <option key={row.name} value={row.name}>
              {label === "stats.source" ? sourceName(row.name) : row.name}
            </option>
          ))}
        </select>
      </span>
    </label>
  );
  const breakdown = (
    title: string,
    rows: Breakdown[] = [],
    counts = true,
    name: (value: string) => string = (value) => value,
  ) => (
    <section className="statistics-breakdown">
      <h3>{t(title)}</h3>
      {rows.length ? (
        <div className="statistics-table-scroll">
          <table>
            <thead>
              <tr>
                <th>{t("stats.name")}</th>
                <th>{t(counts ? "stats.count" : "stats.calls")}</th>
                <th>{t("stats.tokens")}</th>
              </tr>
            </thead>
            <tbody>
              {rows.map((row) => (
                <tr key={row.name}>
                  <td title={name(row.name)}>{name(row.name)}</td>
                  <td>{number(row.count)}</td>
                  <td>{number(row.tokens)}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      ) : (
        <p className="statistics-muted">{t("stats.noData")}</p>
      )}
    </section>
  );
  return (
    <div
      className="docs-dock-cluster statistics-dock"
      data-testid="statistics-view"
    >
      <div className="docs-view statistics-view">
        <header className="sessions-head statistics-head">
          <div className="panel-title-row">
            <h2>{t("stats.title")}</h2>
            <PanelHelp page="features/statistics" />
          </div>
          <div className="statistics-actions">
            <div
              className="statistics-actions-anchor"
              ref={actionsRef}
              onBlur={(e) => {
                if (!e.currentTarget.contains(e.relatedTarget))
                  setActionsOpen(false);
              }}
            >
              <button
                className="sessions-close"
                aria-label={t("stats.actions")}
                aria-expanded={actionsOpen}
                onClick={() => setActionsOpen(!actionsOpen)}
              >
                <svg
                  width="16"
                  height="16"
                  viewBox="0 0 24 24"
                  fill="currentColor"
                  aria-hidden="true"
                >
                  <circle cx="5" cy="12" r="2" />
                  <circle cx="12" cy="12" r="2" />
                  <circle cx="19" cy="12" r="2" />
                </svg>
              </button>
              {actionsOpen && (
                <div className="statistics-actions-menu">
                  {data && (
                    <>
                      <button
                        className="settings-btn"
                        onClick={() => {
                          exportStatistics(data, "csv");
                          setActionsOpen(false);
                        }}
                      >
                        {t("stats.exportCsv")}
                      </button>
                      <button
                        className="settings-btn"
                        onClick={() => {
                          exportStatistics(data, "json");
                          setActionsOpen(false);
                        }}
                      >
                        {t("stats.exportJson")}
                      </button>
                    </>
                  )}
                  {!aggregate && (
                    <button className="settings-btn" onClick={openSettings}>
                      {t("stats.settings")}
                    </button>
                  )}
                </div>
              )}
            </div>
            <button
              className="sessions-close"
              aria-label={t("common.close")}
              onClick={onClose}
            >
              <svg
                width="16"
                height="16"
                viewBox="0 0 24 24"
                fill="none"
                stroke="currentColor"
                strokeWidth="2"
                aria-hidden="true"
              >
                <path d="m6 6 12 12M18 6 6 18" />
              </svg>
            </button>
          </div>
        </header>
        <div
          className="statistics-tabs"
          role="tablist"
          aria-label={t("stats.title")}
          onKeyDown={(e) => {
            if (!["ArrowLeft", "ArrowRight", "Home", "End"].includes(e.key))
              return;
            e.preventDefault();
            const next =
              e.key === "Home"
                ? "overview"
                : e.key === "End"
                  ? "limits"
                  : tab === "overview"
                    ? "limits"
                    : "overview";
            setTab(next);
            e.currentTarget
              .querySelector<HTMLButtonElement>(`[id="statistics-tab-${next}"]`)
              ?.focus();
          }}
        >
          {(["overview", "limits"] as const).map((value) => (
            <button
              key={value}
              id={`statistics-tab-${value}`}
              role="tab"
              aria-selected={tab === value}
              aria-controls={`statistics-panel-${value}`}
              tabIndex={tab === value ? 0 : -1}
              onClick={() => setTab(value)}
            >
              {t(`stats.${value}`)}
            </button>
          ))}
          <div className="statistics-tabs-trail">
            {tab === "overview" && (
              <label className="statistics-period">
                <span className="sr-only">{t("stats.period")}</span>
                <span className="appearance-language-select-wrap">
                  <select
                    className="appearance-language-select"
                    aria-label={t("stats.period")}
                    value={period}
                    onChange={(e) => setPeriod(e.target.value)}
                  >
                    {["7", "30", "year", "all", "custom"].map((v) => (
                      <option key={v} value={v}>
                        {t(`stats.period.${v}`)}
                      </option>
                    ))}
                  </select>
                </span>
              </label>
            )}
            {(tab === "overview" || swarm) && (
              <button
                type="button"
                className="sessions-close statistics-filter-trigger"
                aria-label={t("stats.filters")}
                title={t("stats.filters")}
                aria-expanded={filtersOpen}
                data-testid="statistics-filter-trigger"
                onClick={() => setFiltersOpen(true)}
              >
                <IconFilters />
                {activeFilters > 0 && (
                  <span
                    className="statistics-filter-count"
                    data-testid="statistics-filter-count"
                    aria-hidden
                  >
                    {activeFilters}
                  </span>
                )}
              </button>
            )}
          </div>
        </div>
        <div className="statistics-body">
          <div className="statistics-filters">
            {tab === "overview" && period === "custom" && (
              <>
                <label className="statistics-filter">
                  <span>{t("stats.from")}</span>
                  <input
                    className="settings-input"
                    type="date"
                    value={from}
                    onChange={(e) => setFrom(e.target.value)}
                  />
                </label>
                <label className="statistics-filter">
                  <span>{t("stats.to")}</span>
                  <input
                    className="settings-input"
                    type="date"
                    value={to}
                    onChange={(e) => setTo(e.target.value)}
                  />
                </label>
              </>
            )}
          </div>
          {/* The filters set are counted on the icon of the strip; naming
              each one again under the tabs said the same thing twice. */}
          <div className="statistics-filter-tags">
            {scope === "swarm" && (
              <button
                className="settings-btn"
                onClick={() => setFiltersOpen(true)}
              >
                {t("stats.swarm")}
              </button>
            )}
          </div>
          {filtersOpen && (
            <StatisticsSheet
              title={t("stats.filters")}
              onClose={() => setFiltersOpen(false)}
            >
              <div className="statistics-filters statistics-filter-fields">
                {tab === "overview" && !aggregate && (
                  <label className="statistics-filter statistics-currency-filter">
                    <span>{t("stats.currency.field")}</span>
                    <span className="appearance-language-select-wrap">
                      <select
                        className="appearance-language-select"
                        value={displayCurrency}
                        aria-label={t("stats.currency.field")}
                        data-testid="statistics-display-currency"
                        disabled={currencySaving}
                        onChange={(event) => {
                          const currency = event.currentTarget.value;
                          if (currency === "USD" || currency === "RUB") {
                            void chooseDisplayCurrency(currency);
                          }
                        }}
                      >
                        <option value="USD">{t("stats.currency.usd")}</option>
                        <option value="RUB">{t("stats.currency.rub")}</option>
                      </select>
                    </span>
                  </label>
                )}
                {swarm && (
                  <label className="statistics-filter">
                    <span>{t("stats.scope")}</span>
                    <span className="appearance-language-select-wrap">
                      <select
                        className="appearance-language-select"
                        value={scope}
                        onChange={(e) => {
                          setScope(e.target.value);
                          setNode("");
                          setModel("");
                          setProvider("");
                          setProject("");
                          setSource("");
                        }}
                      >
                        {!relayHome && (
                          <option value="local">{t("stats.thisServer")}</option>
                        )}
                        <option value="swarm">{t("stats.swarm")}</option>
                      </select>
                    </span>
                  </label>
                )}
                {aggregate && (
                  <label className="statistics-filter">
                    <span>{t("stats.node")}</span>
                    <span className="appearance-language-select-wrap">
                      <select
                        className="appearance-language-select"
                        value={node}
                        onChange={(e) => setNode(e.target.value)}
                      >
                        <option value="">{t("stats.all")}</option>
                        {data?.nodes?.map((n) => (
                          <option key={n.dataset} value={n.dataset}>
                            {n.path.join(" / ") || n.name}
                          </option>
                        ))}
                      </select>
                    </span>
                  </label>
                )}
                {tab === "overview" && (
                  <>
                    {select(
                      "stats.project",
                      project,
                      setProject,
                      all?.projects,
                    )}
                    {select(
                      "stats.provider",
                      provider,
                      setProvider,
                      all?.providers,
                    )}
                    {select("stats.model", model, setModel, all?.models)}
                    {select("stats.source", source, setSource, all?.sources)}
                  </>
                )}
              </div>
              <button
                className="settings-btn statistics-reset"
                data-testid="statistics-filter-clear"
                onClick={clearFilters}
              >
                {t("stats.resetFilters")}
              </button>
            </StatisticsSheet>
          )}
          {error && (
            <div role="alert" className="statistics-error">
              {error}
              <button className="settings-btn" onClick={() => void read()}>
                {t("stats.retry")}
              </button>
            </div>
          )}
          {data?.warnings?.map((w) => (
            <p role="status" className="statistics-warning" key={w}>
              {w}
            </p>
          ))}
          {aggregate && (
            <p className="statistics-muted">{t("stats.swarmHint")}</p>
          )}
          {!data && !error && (
            <p className="statistics-progress" role="status">
              <CoddyWorkIndicator />
              {t("stats.loading")}
            </p>
          )}
          <div
            id="statistics-panel-limits"
            role="tabpanel"
            aria-labelledby="statistics-tab-limits"
            hidden={tab !== "limits"}
            tabIndex={0}
          >
            {tab === "limits" && (
              <ProviderLimits
                aggregate={aggregate}
                nodes={data?.nodes}
                node={node}
                timezone={timezone}
              />
            )}
          </div>
          <div
            className="statistics-overview"
            id="statistics-panel-overview"
            role="tabpanel"
            aria-labelledby="statistics-tab-overview"
            hidden={tab !== "overview"}
            tabIndex={0}
          >
            {imp?.state === "running" && (
              <div className="statistics-import" role="status">
                <div className="statistics-progress">
                  <CoddyWorkIndicator />
                  {t("stats.import.running")}
                </div>
                <progress
                  max={Math.max(1, imp.total)}
                  value={imp.total ? imp.done : undefined}
                />
                <span>
                  {t("stats.import.progress", {
                    done: imp.done,
                    total: imp.total,
                  })}
                </span>
              </div>
            )}
            {imp && ["interrupted", "error"].includes(imp.state) && (
              <p className="statistics-warning">
                {t("stats.import.interrupted")}
                <button
                  className="settings-btn"
                  onClick={() => void importHistory("start")}
                >
                  {t("stats.retry")}
                </button>
              </p>
            )}
            {imp && imp.failed > 0 && (
              <p className="statistics-warning">
                {t("stats.import.failed", { count: imp.failed })}
              </p>
            )}
            {data && totals && (
              <>
                <div
                  className="statistics-cards"
                  aria-label={t("stats.overview")}
                >
                  {[
                    ["stats.tokensPeriod", number(totals.totalTokens)],
                    ["stats.activeTime", duration(totals.activeMs)],
                    ["stats.cost", cost(totals.costUsd)],
                    ["stats.currentStreak", number(totals.currentStreak)],
                  ].map(([key, value]) => (
                    <div className="statistics-card" key={key}>
                      <span>
                        {key === "stats.cost"
                          ? t(key, { currency: displayCurrency })
                          : t(key!)}
                      </span>
                      <strong
                        data-testid={
                          key === "stats.cost"
                            ? "statistics-cost-value"
                            : undefined
                        }
                      >
                        {value}
                      </strong>
                      {key === "stats.cost" && (
                        <small
                          className="statistics-cost-rate"
                          data-testid="statistics-cost-rate"
                        >
                          {t("stats.cost.rate", { rate: exchangeRate })}
                        </small>
                      )}
                    </div>
                  ))}
                </div>
                <section className="statistics-activity">
                  <div className="statistics-section-head">
                    <h3>{t("stats.activity")}</h3>
                    <div className="statistics-segments">
                      {(["days", "weeks", "cumulative"] as const).map((v) => (
                        <button
                          className="settings-btn"
                          key={v}
                          aria-pressed={mode === v}
                          onClick={() => setMode(v)}
                        >
                          {t(`stats.segment.${v}`)}
                        </button>
                      ))}
                    </div>
                  </div>
                  <ActivityCalendar
                    days={data.report.days ?? []}
                    timezone={data.report.timezone}
                    mode={mode}
                    period={period}
                    {...(period === "custom" && to ? { end: to } : {})}
                  />
                  <p className="statistics-muted">{data.report.timezone}</p>
                </section>
                <div className="statistics-detail-groups">
                  <section className="statistics-detail-group">
                    <h3>{t("stats.tokensHeading")}</h3>
                    <dl>
                      {[
                        [
                          "stats.tokensAllTime",
                          number(all?.totals.totalTokens),
                        ],
                        ["stats.input", number(totals.inputTokens)],
                        ["stats.output", number(totals.outputTokens)],
                        ["stats.cached", number(totals.cachedTokens)],
                        ["stats.maxDaily", number(totals.maxDailyTokens)],
                      ].map(([key, value]) => (
                        <div key={key}>
                          <dt>{t(key!)}</dt>
                          <dd>{value}</dd>
                        </div>
                      ))}
                    </dl>
                  </section>
                  <section className="statistics-detail-group">
                    <h3>{t("stats.activityDetails")}</h3>
                    <dl>
                      {[
                        ["stats.longest", duration(totals.longestMs)],
                        ["stats.longestStreak", number(totals.longestStreak)],
                        ["stats.chats", number(totals.chats)],
                        ["stats.requests", number(totals.requests)],
                        [
                          "stats.calls",
                          number(
                            totals.importedTurns > 0 && totals.calls === 0
                              ? null
                              : totals.calls,
                          ),
                        ],
                      ].map(([key, value]) => (
                        <div key={key}>
                          <dt>{t(key!)}</dt>
                          <dd>{value}</dd>
                        </div>
                      ))}
                    </dl>
                  </section>
                  <section className="statistics-detail-group">
                    <h3>{t("stats.skills")}</h3>
                    <dl>
                      {[
                        [
                          "stats.uniqueSkills",
                          number(
                            totals.importedTurns > 0 &&
                              totals.uniqueSkills === 0
                              ? null
                              : totals.uniqueSkills,
                          ),
                        ],
                        [
                          "stats.skillCalls",
                          number(
                            totals.importedTurns > 0 && totals.skillCalls === 0
                              ? null
                              : totals.skillCalls,
                          ),
                        ],
                        ["stats.installedSkills", number(data.installedSkills)],
                      ].map(([key, value]) => (
                        <div key={key}>
                          <dt>{t(key!)}</dt>
                          <dd>{value}</dd>
                        </div>
                      ))}
                    </dl>
                  </section>
                </div>
                <p className="statistics-muted">{t("stats.unknownHint")}</p>
                {totals.importedTurns > 0 && (
                  <p className="statistics-muted">
                    {t("stats.import.partial")}
                  </p>
                )}
                {totals.unpricedCalls > 0 && (
                  <p className="statistics-muted">
                    {t("stats.unpriced", { count: totals.unpricedCalls })}
                    {!aggregate && (
                      <button className="settings-btn" onClick={openSettings}>
                        {t("stats.prices.configure")}
                      </button>
                    )}
                  </p>
                )}
                <div className="statistics-summary-row">
                  <span>{t("stats.popularReasoning")}</span>
                  <strong>
                    {data.report.reasoning?.[0]
                      ? `${data.report.reasoning[0].name} · ${Math.round(
                          (data.report.reasoning[0].count /
                            Math.max(
                              1,
                              data.report.reasoning.reduce(
                                (n, r) => n + r.count,
                                0,
                              ),
                            )) *
                            100,
                        )}%`
                      : "—"}
                  </strong>
                </div>
                <div className="statistics-breakdowns">
                  {breakdown("stats.models", data.report.models, false)}
                  {breakdown("stats.providers", data.report.providers, false)}
                  {breakdown("stats.projects", data.report.projects)}
                  {breakdown(
                    "stats.sources",
                    data.report.sources,
                    true,
                    sourceName,
                  )}
                  {breakdown("stats.reasoning", data.report.reasoning, false)}
                  {breakdown("stats.skills", data.report.skills)}
                </div>
              </>
            )}
          </div>
        </div>
        {imp?.state === "pending" && tab === "overview" && !importDismissed && (
          <StatisticsSheet
            title={t("stats.import.title")}
            // Escape and the backdrop put the offer away for this visit;
            // only the Skip button records that answer on the server.
            onClose={() => setImportDismissed(true)}
            busy={working}
          >
            <p className="statistics-muted">{t("stats.import.message")}</p>
            {error && (
              <p role="alert" className="statistics-error">
                {error}
              </p>
            )}
            <div className="statistics-sheet-actions">
              <button
                className="confirm-dialog-btn confirm-dialog-btn--primary"
                disabled={working}
                onClick={() => void importHistory("start")}
              >
                {t("stats.import.start")}
              </button>
              <button
                className="settings-btn"
                disabled={working}
                onClick={() => void importHistory("skip")}
              >
                {t("stats.import.skip")}
              </button>
            </div>
          </StatisticsSheet>
        )}
      </div>
    </div>
  );
}
