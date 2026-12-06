import { useState } from "react";
import { useT } from "../i18n/I18nProvider";
import { responseError } from "./apiError";

type Spending = {
  spendCents?: number;
  overallSpendCents?: number;
  includedSpendCents?: number;
  monthlyLimitDollars?: number;
  hardLimitOverrideDollars?: number;
};
type Result = { unsupported?: boolean; spending?: Spending | null };

export function CursorTeamUsage({
  endpoint,
  email,
  proxy,
}: {
  endpoint: string;
  email: string;
  proxy?: string | undefined;
}) {
  const { t, locale } = useT();
  const [result, setResult] = useState<Result>();
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState("");
  const currency = new Intl.NumberFormat(locale, {
    style: "currency",
    currency: "USD",
  });
  async function check() {
    setLoading(true);
    setResult(undefined);
    setError("");
    try {
      const res = await fetch(`${endpoint}/usage`, {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ email, proxy }),
      });
      if (!res.ok) throw new Error(await responseError(res));
      setResult((await res.json()) as Result);
    } catch (err) {
      setError(err instanceof Error ? err.message : String(err));
    } finally {
      setLoading(false);
    }
  }
  const spend = result?.spending;
  const rows = spend
    ? ([
        [
          "cursorUsage.spend",
          spend.spendCents != null ? spend.spendCents / 100 : undefined,
        ],
        [
          "cursorUsage.included",
          spend.includedSpendCents != null
            ? spend.includedSpendCents / 100
            : undefined,
        ],
        [
          "cursorUsage.total",
          spend.overallSpendCents != null
            ? spend.overallSpendCents / 100
            : undefined,
        ],
        ["cursorUsage.monthly", spend.monthlyLimitDollars],
        ["cursorUsage.override", spend.hardLimitOverrideDollars],
      ] as const)
    : [];
  return (
    <div>
      <button
        type="button"
        className="settings-btn"
        disabled={loading}
        onClick={() => void check()}
      >
        {t("cursorUsage.check")}
      </button>
      <p className="settings-muted">{t("cursorUsage.description")}</p>
      {error ? (
        <p className="settings-error" role="alert">
          {error}
        </p>
      ) : null}
      {result ? (
        <div role="status" className="settings-muted">
          {result.unsupported ? (
            t("cursorUsage.unsupported")
          ) : !spend ? (
            t("cursorUsage.notFound")
          ) : (
            <>
              {rows.map(([key, value]) =>
                value != null ? (
                  <p key={key}>{t(key, { value: currency.format(value) })}</p>
                ) : null,
              )}
              {spend.monthlyLimitDollars == null &&
              spend.hardLimitOverrideDollars == null ? (
                <p>{t("cursorUsage.noLimits")}</p>
              ) : null}
            </>
          )}
        </div>
      ) : null}
    </div>
  );
}
