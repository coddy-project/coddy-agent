import { useLayoutEffect, useRef, useState, useSyncExternalStore } from "react";
import { useT } from "../i18n/I18nProvider";
import { sameTabInAppNavClick } from "../nav/sameTabInAppNav";
import {
  appNavHrefSchedulerJobRuns,
  appNavHrefSession,
} from "../scheduler/hashRoute";
import type { SubagentTranscriptMeta } from "./subagentTranscript";
import { subagentModelLabel } from "./subagentTranscript";
import { schedulerJobRef } from "../scheduler/types";
import {
  serverSnapshotShellStack,
  snapshotShellStack,
  subscribeShellStack,
} from "../shellBreakpoint";
import {
  contextLimitForSessionModel,
  contextUsagePercent,
  contextUsedTokens,
  type ContextModelRow,
} from "./contextUsage";
import { formatTurnTokens } from "./turnProgress";
import { ContextUsageRing } from "./ContextUsageRing";
import {
  ContextBreakdownPopover,
  type ContextBreakdown,
} from "./ContextBreakdownPopover";
import type { TokenUsage } from "./types";

/**
 * The model as the notice names it: its effective reasoning level follows in
 * parentheses, capitalized as the composer's selector shows it. A model that
 * offers levels and has none chosen leaves the choice to its provider, which the
 * notice says rather than naming a level; a model without levels has none.
 */
function modelWithReasoning(
  meta: SubagentTranscriptMeta,
  offered: readonly string[] | undefined,
  providerDefault: string,
): string {
  const model = meta.model?.trim() ?? "";
  const level = meta.reasoning?.trim() ?? "";
  if (!model) return "";
  if (level) {
    return `${model} (${level.slice(0, 1).toUpperCase()}${level.slice(1)})`;
  }
  return offered && offered.length > 0
    ? `${model} (${providerDefault})`
    : model;
}

/**
 * Stands in for the composer on a read-only transcript the server takes no
 * text for: a scheduled run or the session of a scheduler job (the delegated
 * child a message can reach gets SubagentMessageBox instead). A run the
 * scheduler started points at the job's runs, the session of a scheduler job
 * points there too, and any other read-only child points at its parent chat.
 * The composer's context ring stands on the same plaque, measured against
 * this session's own model.
 */
export function SubagentReadOnlyNotice(props: {
  meta: SubagentTranscriptMeta;
  /** Same-tab open of the parent chat; modifier clicks fall through to the href. */
  onOpenSession?: (sessionId: string) => void;
  /** The levels the child's model offers, where the model list is known. */
  reasoningLevels?: readonly string[] | undefined;
  /** GET /v1/models rows. Profiles are ignored; a model absent here draws no ring. */
  contextModels?: readonly ContextModelRow[];
  /** contextWindow from this session's stats. Used only when it names this model. */
  sessionContextWindow?: { model: string; tokens: number } | null;
  contextBreakdown?: ContextBreakdown | null;
  /** Totals of this session's model calls: input, output, cached input. */
  tokenUsage?: TokenUsage | null;
  compactionSettings?:
    | { enabled: boolean; autoEnabled: boolean; threshold: number }
    | undefined;
  /** Docked chat, not the empty hero: the breakdown sheet sits above the notice. */
  docked?: boolean;
  /** Refresh stats when the ring opens. Nothing is sent to the child session. */
  onContextRingOpen?: () => void;
}) {
  const { t } = useT();
  const noticeRef = useRef<HTMLDivElement>(null);
  const contextHostRef = useRef<HTMLDivElement | null>(null);
  const [contextPopoverOpen, setContextPopoverOpen] = useState(false);
  const [contextTipSuppressed, setContextTipSuppressed] = useState(false);
  const stackedShell = useSyncExternalStore(
    subscribeShellStack,
    snapshotShellStack,
    serverSnapshotShellStack,
  );
  const [sheetBottomPx, setSheetBottomPx] = useState<number | null>(null);
  const name = props.meta.name.trim();
  const parent = props.meta.parentSessionId.trim();
  const model = subagentModelLabel(
    props.meta,
    props.reasoningLevels,
    t("chat.subagentReadOnly.reasoningDefault"),
  );
  const onOpen = props.onOpenSession;
  const sched = props.meta.scheduler;
  const limit = contextLimitForSessionModel({
    model: props.meta.model,
    models: props.contextModels ?? [],
    sessionWindow: props.sessionContextWindow ?? null,
  });
  const breakdown = props.contextBreakdown ?? null;
  const pct =
    limit !== null && breakdown != null
      ? contextUsagePercent(limit, breakdown)
      : null;
  const pct01 = Math.min(
    1,
    Math.max(0, typeof pct === "number" ? pct / 100 : 0),
  );
  const used =
    limit !== null && breakdown != null ? contextUsedTokens(breakdown) : null;
  // The composer's one line: how much of the window is used, or that the
  // usage is unknown. A child session is never the idle home screen.
  const tip =
    limit === null
      ? ""
      : used === null
        ? t("composer.contextTipUnknown", { max: formatTurnTokens(limit) })
        : t("composer.contextTipShort", {
            percent: typeof pct === "number" ? pct.toFixed(1) : "0.0",
            used: formatTurnTokens(used),
            max: formatTurnTokens(limit),
          });

  const closeContextPopover = () => {
    setContextPopoverOpen(false);
    setContextTipSuppressed(true);
    contextHostRef.current?.blur();
  };
  const toggleContextPopover = () => {
    if (contextPopoverOpen) {
      closeContextPopover();
      return;
    }
    props.onContextRingOpen?.();
    setContextPopoverOpen(true);
  };

  useLayoutEffect(() => {
    if (!contextPopoverOpen || !stackedShell || !props.docked) {
      setSheetBottomPx(null);
      return;
    }
    const measure = () => {
      const el = noticeRef.current;
      if (!el) {
        return;
      }
      const r = el.getBoundingClientRect();
      setSheetBottomPx(Math.max(0, Math.round(window.innerHeight - r.top + 8)));
    };
    measure();
    window.addEventListener("resize", measure);
    window.addEventListener("scroll", measure, { passive: true });
    return () => {
      window.removeEventListener("resize", measure);
      window.removeEventListener("scroll", measure);
    };
  }, [contextPopoverOpen, stackedShell, props.docked]);

  // No session id is handed to the popover: Compact now stays disabled and
  // cannot POST /compact against a child the server would refuse.
  const contextControl =
    limit === null ? null : (
      <span className="subagent-readonly-context">
        <div
          className={[
            "composer-context-tip-host",
            contextTipSuppressed ? "composer-context-tip-suppressed" : "",
          ]
            .filter(Boolean)
            .join(" ")}
          ref={contextHostRef}
          tabIndex={0}
          aria-label={tip}
          aria-expanded={contextPopoverOpen}
          data-testid="composer-context-ring-host"
          onMouseLeave={() => setContextTipSuppressed(false)}
          onClick={toggleContextPopover}
          onKeyDown={(ev) => {
            if (ev.key === "Enter" || ev.key === " ") {
              ev.preventDefault();
              toggleContextPopover();
            }
          }}
        >
          <ContextUsageRing fill01={pct01} />
          {!contextPopoverOpen && !contextTipSuppressed ? (
            <span className="rail-tip composer-context-tip" role="tooltip">
              {tip}
            </span>
          ) : null}
        </div>
        {contextPopoverOpen ? (
          <ContextBreakdownPopover
            open
            onClose={closeContextPopover}
            useSheet={stackedShell}
            composerDocked={props.docked === true}
            sheetBottomPx={stackedShell ? sheetBottomPx : null}
            anchorRef={contextHostRef}
            contextIdle={false}
            contextPct={pct}
            maxContextTokens={limit}
            breakdown={breakdown}
            tokenUsage={props.tokenUsage}
            compactAvailable={props.compactionSettings?.enabled === true}
            compactAutoEnabled={props.compactionSettings?.autoEnabled}
            compactThreshold={props.compactionSettings?.threshold}
          />
        ) : null}
      </span>
    );

  const modelLine = model ? (
    <span className="subagent-readonly-model">
      {t("chat.subagentReadOnly.model", { model })}
    </span>
  ) : null;

  if (sched) {
    const jobId = sched.jobId;
    // A project job is addressed by its workspace too, so the link opens
    // that job and not a user job of the same id.
    const jobRef = schedulerJobRef({
      job_id: jobId,
      scope: sched.workspace ? "project" : "user",
      workspace: sched.workspace || "",
    });
    const runsHref = props.meta.jobSession
      ? appNavHrefSchedulerJobRuns(jobRef)
      : appNavHrefSchedulerJobRuns(jobRef, props.meta.taskId);
    return (
      <div
        ref={noticeRef}
        className="subagent-readonly-notice"
        role="note"
        data-testid="subagent-readonly-notice"
      >
        <span className="subagent-readonly-copy">
          <span className="subagent-readonly-text">
            {props.meta.jobSession
              ? t("chat.schedulerJobSession.notice", { jobId })
              : t("chat.scheduledRunReadOnly.notice", { jobId })}
          </span>
          {modelLine}
        </span>
        {contextControl}
        <a
          className="subagent-readonly-link"
          href={runsHref}
          data-testid="subagent-readonly-runs-link"
        >
          {t("chat.scheduledRunReadOnly.openRuns")}
        </a>
      </div>
    );
  }

  return (
    <div
      ref={noticeRef}
      className="subagent-readonly-notice"
      role="note"
      data-testid="subagent-readonly-notice"
    >
      <span className="subagent-readonly-copy">
        <span className="subagent-readonly-text">
          {name
            ? t("chat.subagentReadOnly.notice", { name })
            : t("chat.subagentReadOnly.noticeUnnamed")}
        </span>
        {modelLine}
      </span>
      {contextControl}
      {parent ? (
        <a
          className="subagent-readonly-link"
          href={appNavHrefSession(parent)}
          data-testid="subagent-readonly-parent-link"
          onClick={(ev) => {
            if (!onOpen) {
              return;
            }
            sameTabInAppNavClick(ev, () => onOpen(parent));
          }}
        >
          {t("chat.subagentReadOnly.openParent")}
        </a>
      ) : null}
    </div>
  );
}
