import {
  useCallback,
  useEffect,
  useId,
  useMemo,
  useRef,
  useState,
} from "react";
import { useT } from "../i18n/I18nProvider";
import { Chevron } from "../components/Chevron";
import { IconSync } from "../settings/icons";
import {
  USAGE_WARN_PERCENT,
  usagePercent,
  usageProviderTitle,
  usageWindowLabelKey,
  type ProviderUsage,
} from "../chat/providerUsage";
import { fetchProviderUsageList } from "./api";

/** One limit line of a provider: a quota window, or its per-minute rate. */
export type ProviderLimitRow = {
  id: string;
  /** The server's label, or the name of the kind when it has none. */
  label: string;
  /** The i18n key naming the row, when the label is a plain English word. */
  labelKey?: string;
  percent: number;
  used?: number;
  limit?: number;
  exhausted?: boolean;
};

/**
 * Every limit a provider reports, in the server's order: each quota window
 * (5-hour, weekly, month total, ...) and, when the account has one, the
 * per-minute rate. A provider with no row here reports no limits at all.
 */
export function providerLimitRows(u: ProviderUsage): ProviderLimitRow[] {
  const rows: ProviderLimitRow[] = (u.windows ?? []).map((w) => {
    const labelKey = usageWindowLabelKey(w, u.providerType);
    return {
      id: w.id,
      label: w.label || w.id,
      ...(labelKey ? { labelKey } : {}),
      percent: usagePercent(w.usedPercent),
      ...(w.used !== undefined ? { used: w.used } : {}),
      ...(w.limit !== undefined ? { limit: w.limit } : {}),
      ...(w.exhausted ? { exhausted: true } : {}),
    };
  });
  if (u.rate && u.rate.limit > 0) {
    rows.push({
      id: "rate",
      label: "rate",
      labelKey: "dashboard.providers.rate",
      percent: usagePercent((u.rate.used / u.rate.limit) * 100),
      used: u.rate.used,
      limit: u.rate.limit,
    });
  }
  return rows;
}

/**
 * Whether a provider has anything to say in the limits strip. One that
 * reports no limits - unsupported, switched off, failed, or plainly
 * unlimited - is left out rather than drawn as an empty "No limits" card.
 */
export function providerHasLimits(u: ProviderUsage): boolean {
  return providerLimitRows(u).length > 0 || u.blocked === true;
}

/**
 * Provider limits over the board: every window each provider reports, one
 * meter a row, and no card for a provider that reports none. Nothing is read
 * on its own: the quotas move on the providers' clock, not on the page's, so
 * the first expansion loads the strip and only Refresh reads it again.
 */
export function ProviderStrip() {
  const { t, locale } = useT();
  const bodyId = useId();
  const [open, setOpen] = useState(false);
  const [providers, setProviders] = useState<ProviderUsage[] | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const request = useRef<AbortController | null>(null);

  useEffect(() => () => request.current?.abort(), []);

  const read = useCallback(async () => {
    setOpen(true);
    request.current?.abort();
    const controller = new AbortController();
    request.current = controller;
    setBusy(true);
    try {
      const next = await fetchProviderUsageList(true, controller.signal);
      if (controller.signal.aborted) return;
      setProviders(next);
      setError("");
    } catch (e) {
      if (controller.signal.aborted) return;
      setError(e instanceof Error ? e.message : String(e));
    } finally {
      if (request.current === controller) request.current = null;
      if (!controller.signal.aborted) setBusy(false);
    }
  }, []);

  const nf = useMemo(
    () =>
      new Intl.NumberFormat(locale, {
        notation: "compact",
        maximumFractionDigits: 1,
      }),
    [locale],
  );

  // Only the providers that report a limit: a row that would only say
  // "no limits" is noise over the board.
  const shown = useMemo(
    () => (providers ?? []).filter(providerHasLimits),
    [providers],
  );

  return (
    <section
      className={`dashboard-providers${open ? " is-open" : ""}`}
      aria-label={t("dashboard.providers.title")}
    >
      <div className="dashboard-providers-head">
        <h3 className="dashboard-providers-title">
          <button
            type="button"
            className="settings-fieldset-toggle"
            aria-expanded={open}
            aria-controls={bodyId}
            onClick={() => {
              if (!open && providers === null && !busy) void read();
              else setOpen(!open);
            }}
          >
            <Chevron open={open} />
            {t("dashboard.providers.title")}
          </button>
        </h3>
        <button
          type="button"
          className="settings-legend-action"
          onClick={() => void read()}
          disabled={busy}
          aria-busy={busy}
          title={t("dashboard.providers.refresh")}
          aria-label={t("dashboard.providers.refresh")}
          data-testid="dashboard-providers-refresh"
        >
          <IconSync className={busy ? "settings-icon-spin" : undefined} />
        </button>
      </div>
      <div id={bodyId} hidden={!open} className="dashboard-providers-body">
        {error ? (
          <p className="dashboard-providers-note is-error" role="alert">
            {t("dashboard.providers.error")}
          </p>
        ) : providers === null ? (
          <p className="dashboard-providers-note">
            {t("dashboard.providers.loading")}
          </p>
        ) : shown.length === 0 ? (
          <p className="dashboard-providers-note">
            {t("dashboard.providers.none")}
          </p>
        ) : (
          <ul className="dashboard-provider-list">
            {shown.map((u) => {
              const rows = providerLimitRows(u);
              const name = usageProviderTitle(u);
              return (
                <li
                  className="dashboard-provider"
                  key={u.provider}
                  data-testid="dashboard-provider"
                  data-provider={u.provider}
                >
                  <span className="dashboard-provider-head">
                    <span className="dashboard-provider-name">{name}</span>
                    {u.blocked ? (
                      <span className="dashboard-provider-badge is-warn">
                        {t("dashboard.providers.blocked")}
                      </span>
                    ) : null}
                  </span>
                  {rows.length > 0 ? (
                    <ul className="dashboard-provider-windows">
                      {rows.map((row) => {
                        const label = row.labelKey
                          ? t(row.labelKey)
                          : row.label;
                        const warn =
                          row.exhausted === true ||
                          row.percent >= USAGE_WARN_PERCENT;
                        return (
                          <li
                            className="dashboard-provider-window"
                            key={row.id}
                            data-testid={`dashboard-provider-window-${u.provider}-${row.id}`}
                          >
                            <span className="dashboard-provider-window-head">
                              <span className="dashboard-provider-window-label">
                                {label}
                              </span>
                              {row.used !== undefined &&
                              row.limit !== undefined ? (
                                <span className="dashboard-provider-numbers">
                                  {nf.format(row.used)} / {nf.format(row.limit)}
                                </span>
                              ) : null}
                              <span className="dashboard-provider-pct">
                                {row.percent}%
                              </span>
                            </span>
                            <span
                              className={`dashboard-provider-meter${warn ? " is-warn" : ""}`}
                              role="progressbar"
                              aria-label={t("dashboard.providers.window", {
                                provider: name,
                                window: label,
                              })}
                              aria-valuemin={0}
                              aria-valuemax={100}
                              aria-valuenow={row.percent}
                            >
                              <span
                                className="dashboard-provider-fill"
                                style={{ width: `${row.percent}%` }}
                              />
                            </span>
                          </li>
                        );
                      })}
                    </ul>
                  ) : null}
                </li>
              );
            })}
          </ul>
        )}
      </div>
    </section>
  );
}
