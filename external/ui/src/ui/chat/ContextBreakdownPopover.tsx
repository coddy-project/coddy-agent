import {
  useEffect,
  useLayoutEffect,
  useRef,
  useState,
  type CSSProperties,
  type RefObject,
} from "react";
import { createPortal } from "react-dom";
import { PanelHelp } from "../PanelHelp";
import { useT } from "../i18n/I18nProvider";
import { DEFAULT_COMPACT_THRESHOLD_PERCENT } from "./compactionSettings";
import { UsageSection } from "./UsageSection";
import { useEscapeCloses } from "../components/useEscapeCloses";
import type { ProviderUsage } from "./providerUsage";
import type { TokenUsage } from "./types";
import { contextUsedTokens } from "./contextUsage";

export type ContextBreakdown = {
  systemPrompt: number;
  toolDefinitions: number;
  rules: number;
  skills: number;
  mcp: number;
  subagents: number;
  conversation: number;
  estimatedTotal: number;
  windowUsage?: number;
};

type SegmentKey = keyof Omit<
  ContextBreakdown,
  "estimatedTotal" | "windowUsage"
>;

const SEGMENTS: {
  key: SegmentKey;
  labelKey: string;
  cssVar: string;
}[] = [
  {
    key: "systemPrompt",
    labelKey: "chat.contextSegment.systemPrompt",
    cssVar: "--ctx-seg-system",
  },
  {
    key: "toolDefinitions",
    labelKey: "chat.contextSegment.toolDefinitions",
    cssVar: "--ctx-seg-tools",
  },
  {
    key: "rules",
    labelKey: "chat.contextSegment.rules",
    cssVar: "--ctx-seg-rules",
  },
  {
    key: "skills",
    labelKey: "chat.contextSegment.skills",
    cssVar: "--ctx-seg-skills",
  },
  { key: "mcp", labelKey: "chat.contextSegment.mcp", cssVar: "--ctx-seg-mcp" },
  {
    key: "subagents",
    labelKey: "chat.contextSegment.subagents",
    cssVar: "--ctx-seg-subagents",
  },
  {
    key: "conversation",
    labelKey: "chat.contextSegment.conversation",
    cssVar: "--ctx-seg-conversation",
  },
];

function fmtInt(n: number | undefined): string {
  if (typeof n !== "number" || !Number.isFinite(n)) return "0";
  return Math.max(0, Math.trunc(n)).toLocaleString("en-US");
}

/**
 * Tokens as the row over the bar and the foot show them: 540.6k, 131k, 1M. Like
 * every shortened count of the transcript it never rounds up; the exact numbers
 * are in the row's tooltip and the legend.
 */
export function formatContextTokens(tokens: number): string {
  const n = Number.isFinite(tokens) ? Math.max(0, Math.trunc(tokens)) : 0;
  if (n < 1000) return String(n);
  if (n < 1_000_000) return `${Math.floor(n / 100) / 10}k`;
  return `${Math.floor(n / 100_000) / 10}M`;
}

export type ContextPopoverFloatRect = {
  left: number;
  width: number;
  bottom: number;
};

export function ContextBreakdownPopover(props: {
  open: boolean;
  onClose: () => void;
  /** Stacked-shell viewports use a bottom sheet above the composer. */
  useSheet?: boolean;
  /** When set (px from viewport bottom), sheet sits above docked composer instead of screen bottom. */
  sheetBottomPx?: number | null;
  /** Docked chat composer (not hero home). */
  composerDocked?: boolean;
  /** Anchor for desktop floating position (context ring host). */
  anchorRef?: RefObject<HTMLElement | null>;
  contextIdle?: boolean;
  contextPct?: number | null;
  maxContextTokens: number;
  breakdown?: ContextBreakdown | null | undefined;
  /** Totals of this session's model calls: input, output, cached input. */
  tokenUsage?: TokenUsage | null | undefined;
  /** Account usage of the selected model's provider, listed under the context window. */
  usage?: ProviderUsage | null;
  modelId?: string;
  sessionId?: string | undefined;
  compactAvailable?: boolean | undefined;
  compactAutoEnabled?: boolean | undefined;
  compactThreshold?: number | undefined;
  onCompacted?: (() => void) | undefined;
}) {
  const { t } = useT();
  const panelRef = useRef<HTMLDivElement | null>(null);
  const [floatRect, setFloatRect] = useState<ContextPopoverFloatRect | null>(
    null,
  );
  const useSheet = props.useSheet === true;
  const [barBottom, setBarBottom] = useState<number | null>(null);
  const [compacting, setCompacting] = useState(false);
  const [compactState, setCompactState] = useState<
    "idle" | "error" | "nothing"
  >("idle");

  const compactNow = async () => {
    const sid = props.sessionId?.trim();
    if (!sid || compacting) return;
    setCompacting(true);
    setCompactState("idle");
    try {
      const res = await fetch(
        `/coddy/sessions/${encodeURIComponent(sid)}/compact`,
        {
          method: "POST",
          headers: {
            "Content-Type": "application/json",
            "X-Coddy-Session-ID": sid,
          },
          body: "{}",
          // A summarization round can legitimately take a while; the bound
          // only keeps a dead request from pinning the button in
          // "Compacting…" forever.
          signal: AbortSignal.timeout(180_000),
        },
      );
      if (!res.ok) throw new Error(`compact: ${res.status}`);
      const payload = (await res.json().catch(() => null)) as {
        compacted?: boolean;
      } | null;
      if (payload && payload.compacted === false) {
        // The endpoint answers 200 with compacted:false when nothing
        // could be folded - report that instead of a fake success.
        setCompactState("nothing");
        return;
      }
      props.onCompacted?.();
    } catch {
      setCompactState("error");
    } finally {
      setCompacting(false);
    }
  };

  const measureFloat = () => {
    if (useSheet || !props.open) {
      setFloatRect(null);
      return;
    }
    const el = props.anchorRef?.current;
    if (!el) {
      setFloatRect(null);
      return;
    }
    const r = el.getBoundingClientRect();
    if (r.width < 4) {
      setFloatRect(null);
      return;
    }
    const width = Math.min(320, Math.max(240, window.innerWidth - 24));
    const left = Math.max(
      12,
      Math.min(r.right - width, window.innerWidth - width - 12),
    );
    setFloatRect({
      left,
      width,
      bottom: window.innerHeight - r.top + 10,
    });
  };

  useLayoutEffect(() => {
    if (!props.open) {
      setFloatRect(null);
      return;
    }
    measureFloat();
    if (useSheet) {
      return;
    }
    window.addEventListener("resize", measureFloat);
    window.addEventListener("scroll", measureFloat, { passive: true });
    return () => {
      window.removeEventListener("resize", measureFloat);
      window.removeEventListener("scroll", measureFloat);
    };
  }, [props.open, useSheet, props.anchorRef]);

  useLayoutEffect(() => {
    if (!props.open || !useSheet) {
      setBarBottom(null);
      return;
    }
    const bar = props.anchorRef?.current?.closest<HTMLElement>(".composer-bar");
    if (!bar) return;
    const measure = () => {
      setBarBottom(
        Math.max(0, window.innerHeight - bar.getBoundingClientRect().top),
      );
    };
    measure();
    window.addEventListener("resize", measure);
    window.addEventListener("scroll", measure, { passive: true });
    window.visualViewport?.addEventListener("resize", measure);
    window.visualViewport?.addEventListener("scroll", measure);
    const observer =
      typeof ResizeObserver === "undefined"
        ? null
        : new ResizeObserver(measure);
    const card = bar.closest<HTMLElement>(".composer-card");
    if (card) observer?.observe(card);
    observer?.observe(bar);
    return () => {
      window.removeEventListener("resize", measure);
      window.removeEventListener("scroll", measure);
      window.visualViewport?.removeEventListener("resize", measure);
      window.visualViewport?.removeEventListener("scroll", measure);
      observer?.disconnect();
    };
  }, [props.open, useSheet, props.anchorRef]);

  // The popover is on top of whatever else is open: its Escape comes first.
  useEscapeCloses(props.open, props.onClose);

  useEffect(() => {
    if (!props.open || useSheet) {
      return;
    }
    const onPointer = (ev: MouseEvent) => {
      const t = ev.target as Node | null;
      if (!t) {
        return;
      }
      if (panelRef.current?.contains(t)) {
        return;
      }
      const host = props.anchorRef?.current;
      if (host?.contains(t)) {
        return;
      }
      props.onClose();
    };
    window.addEventListener("mousedown", onPointer);
    return () => window.removeEventListener("mousedown", onPointer);
  }, [props.open, props.onClose, useSheet, props.anchorRef]);

  if (!props.open) {
    return null;
  }

  const idle = props.contextIdle === true;
  const maxCtx = props.maxContextTokens > 0 ? props.maxContextTokens : 128000;
  const b = props.breakdown;
  const contextUnavailable = !idle && b == null;
  const rows = SEGMENTS.map((s) => ({
    ...s,
    label: t(s.labelKey),
    tokens: b ? Math.max(0, b[s.key] || 0) : 0,
  })).filter((r) => r.key !== "subagents" || r.tokens > 0);
  const legendRows = SEGMENTS.filter((s) => s.key !== "subagents").map((s) => ({
    ...s,
    label: t(s.labelKey),
    tokens: b ? Math.max(0, b[s.key] || 0) : 0,
  }));
  const used = contextUsedTokens(b);
  const showEmptyState = idle || used === 0;
  const displayRows = showEmptyState ? legendRows : rows;
  const fillPct =
    maxCtx > 0 ? Math.min(100, Math.max(0, (used / maxCtx) * 100)) : 0;
  const usedRows = displayRows.filter((r) => r.tokens > 0);
  const percentUsed =
    idle || fillPct === 0
      ? "0"
      : fillPct < 1
        ? "<1"
        : String(Math.round(fillPct));
  const threshold = props.compactThreshold || DEFAULT_COMPACT_THRESHOLD_PERCENT;
  const tokenUsage = props.tokenUsage;
  const tokenRows = tokenUsage
    ? [
        {
          key: "input",
          label: t("chat.contextTokensInput"),
          value: tokenUsage.inputTokens,
        },
        {
          key: "output",
          label: t("chat.contextTokensOutput"),
          value: tokenUsage.outputTokens,
        },
        ...(tokenUsage.cachedInputTokens !== undefined
          ? [
              {
                key: "cached",
                label: t("chat.contextTokensCache"),
                value: tokenUsage.cachedInputTokens,
              },
            ]
          : []),
      ]
    : [];
  const sheetBottom = barBottom ?? (useSheet ? (props.sheetBottomPx ?? 0) : 0);

  const body = (
    <>
      <div
        className="sessions-head context-breakdown-head"
        data-testid="context-breakdown-head"
      >
        <span className="context-breakdown-title">
          {t("chat.contextTitle")}
        </span>
        <PanelHelp
          page="surfaces/web-ui#context-ring-and-breakdown"
          onNavigate={props.onClose}
        />
        <button
          type="button"
          className="sessions-close context-breakdown-close"
          aria-label={t("chat.contextClose")}
          data-testid="context-breakdown-close"
          onClick={() => props.onClose()}
        >
          ×
        </button>
      </div>
      {contextUnavailable ? (
        <p
          className="context-breakdown-empty"
          data-testid="context-breakdown-unavailable"
          role="status"
        >
          {t("composer.contextTipUnknown", {
            max: formatContextTokens(maxCtx),
          })}
        </p>
      ) : (
        <>
          <div
            className="context-breakdown-usage-row"
            data-testid="context-breakdown-usage-row"
          >
            <span className="context-breakdown-used">
              {t("chat.contextPercentUsed", { percent: percentUsed })}
            </span>
            <span
              className="context-breakdown-tokens"
              title={t("chat.contextTokensSummary", {
                used: fmtInt(used),
                max: fmtInt(maxCtx),
              })}
            >
              {formatContextTokens(used)} / {formatContextTokens(maxCtx)}
            </span>
          </div>
          <div
            className="context-meter-track"
            role="img"
            aria-label={t("chat.contextMeterAriaLabel", {
              percent: fillPct.toFixed(1),
            })}
            data-testid="context-breakdown-bar"
          >
            <div
              className="context-meter-fill"
              style={{ width: `${fillPct}%` }}
              data-testid="context-meter-fill"
            >
              {usedRows.length > 0
                ? usedRows.map((r) => (
                    <span
                      key={r.key}
                      className="context-meter-seg"
                      data-segment={r.key}
                      style={{
                        flexGrow: r.tokens,
                        background: `var(${r.cssVar})`,
                      }}
                      title={t("chat.contextSegmentTooltip", {
                        label: r.label,
                        count: fmtInt(r.tokens),
                      })}
                    />
                  ))
                : null}
            </div>
          </div>
          {showEmptyState ? (
            <p className="context-breakdown-empty">{t("chat.contextEmpty")}</p>
          ) : null}
          {!idle &&
          b &&
          b.estimatedTotal > 0 &&
          b.windowUsage !== undefined &&
          b.windowUsage > 0 &&
          b.estimatedTotal !== b.windowUsage ? (
            <div
              className="context-breakdown-usage-row"
              data-testid="context-local-estimates"
            >
              <span className="context-breakdown-label">
                {t("chat.contextLocalEstimates")}
              </span>
              <span className="context-breakdown-value">
                {fmtInt(b.estimatedTotal)}
              </span>
            </div>
          ) : null}
          <ul className="context-breakdown-legend">
            {displayRows.map((r) => (
              <li key={r.key} data-testid={`context-breakdown-row-${r.key}`}>
                <span
                  className="context-breakdown-swatch"
                  style={{ background: `var(${r.cssVar})` }}
                />
                <span className="context-breakdown-label">{r.label}</span>
                <span className="context-breakdown-value">
                  {fmtInt(r.tokens)}
                </span>
              </li>
            ))}
          </ul>
        </>
      )}
      {tokenRows.length > 0 ? (
        <dl
          className="context-breakdown-token-totals"
          data-testid="context-breakdown-token-totals"
        >
          {tokenRows.map((row) => (
            <div
              key={row.key}
              data-testid={`context-breakdown-token-${row.key}`}
            >
              <dt>{row.label}</dt>
              <dd>{fmtInt(row.value)}</dd>
            </div>
          ))}
        </dl>
      ) : null}
      <div
        className="context-breakdown-compaction"
        data-testid="context-breakdown-compaction"
      >
        <span className="context-breakdown-compact-at">
          {props.compactAutoEnabled === false
            ? t("chat.contextAutoCompactOff")
            : t("chat.contextAutoCompactAt", {
                percent: String(threshold),
                tokens: formatContextTokens((maxCtx * threshold) / 100),
              })}
        </span>
        <button
          type="button"
          className="context-breakdown-compact"
          onClick={() => void compactNow()}
          disabled={
            compacting || !props.sessionId || props.compactAvailable !== true
          }
          data-testid="context-breakdown-compact"
        >
          {compacting
            ? t("chat.contextCompacting")
            : t("chat.contextCompactNow")}
        </button>
      </div>
      {compactState === "error" ? (
        <p role="alert" className="context-breakdown-error">
          {t("chat.contextCompactError")}
        </p>
      ) : null}
      {compactState === "nothing" ? (
        <p className="context-breakdown-note">
          {t("chat.contextCompactNothing")}
        </p>
      ) : null}
      <UsageSection usage={props.usage} modelId={props.modelId ?? ""} />
    </>
  );

  // Follow the controls on both the start screen and a docked composer. If
  // the anchor is unavailable, retain the caller's sheet position.
  const menuStyle: CSSProperties | undefined = useSheet
    ? props.composerDocked || barBottom !== null
      ? {
          bottom: sheetBottom,
          ...(sheetBottom > 0
            ? { ["--context-sheet-bottom" as string]: `${sheetBottom}px` }
            : {}),
        }
      : undefined
    : floatRect
      ? {
          left: floatRect.left,
          width: floatRect.width,
          bottom: floatRect.bottom,
        }
      : undefined;

  const menu = (
    <div
      ref={panelRef}
      className={[
        "context-breakdown-menu",
        useSheet
          ? "context-breakdown-menu--sheet"
          : "context-breakdown-menu--portal",
        useSheet && props.composerDocked
          ? "context-breakdown-menu--above-composer"
          : "",
      ]
        .filter(Boolean)
        .join(" ")}
      role="dialog"
      aria-label={t("chat.contextTitle")}
      data-testid="context-breakdown-popover"
      style={menuStyle}
    >
      <div className="slash-menu-surface" aria-hidden />
      <div className="context-breakdown-menu-scroll">{body}</div>
    </div>
  );

  return createPortal(
    useSheet ? (
      <>
        <button
          type="button"
          className="slash-sheet-backdrop"
          aria-label={t("chat.contextCloseBreakdown")}
          tabIndex={-1}
          data-testid="context-breakdown-backdrop"
          onMouseDown={(e) => {
            e.preventDefault();
            props.onClose();
          }}
        />
        {menu}
      </>
    ) : (
      menu
    ),
    document.body,
  );
}
