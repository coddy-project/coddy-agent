import {
  useId,
  useLayoutEffect,
  useRef,
  useState,
  type ReactNode,
} from "react";
import { BranchIcon } from "../chat/workspaceIcons";
import { useT } from "../i18n/I18nProvider";
import { SessionRowMenu } from "../sessions/SessionRowMenu";
import type { DashboardSession, DashboardStatus } from "./types";

/** A span of milliseconds in the reader's units: seconds, minutes, hours. */
export function formatDuration(ms: number, locale: string): string {
  const unit = (
    value: number,
    name: "second" | "minute" | "hour",
    digits = 0,
  ) =>
    new Intl.NumberFormat(locale, {
      style: "unit",
      unit: name,
      unitDisplay: "narrow",
      maximumFractionDigits: digits,
    }).format(value);
  const sec = Math.max(0, Math.round(ms / 1000));
  if (sec < 60) return unit(sec, "second");
  const min = Math.floor(sec / 60);
  if (min < 60) return unit(min, "minute");
  const hours = Math.floor(min / 60);
  const rest = min % 60;
  return rest
    ? `${unit(hours, "hour")} ${unit(rest, "minute")}`
    : unit(hours, "hour");
}

/** When a timestamp was, from now, as the reader's locale says it. */
export function formatAgo(iso: string, now: number, locale: string): string {
  const at = Date.parse(iso);
  if (!Number.isFinite(at)) return "";
  const rtf = new Intl.RelativeTimeFormat(locale, {
    numeric: "auto",
    style: "short",
  });
  const diff = Math.round((at - now) / 1000);
  const abs = Math.abs(diff);
  if (abs < 60) return rtf.format(diff, "second");
  if (abs < 3600) return rtf.format(Math.round(diff / 60), "minute");
  if (abs < 86400) return rtf.format(Math.round(diff / 3600), "hour");
  return rtf.format(Math.round(diff / 86400), "day");
}

const STATUSES: readonly DashboardStatus[] = [
  "waiting",
  "working",
  "background",
  "error",
  "idle",
];

/** A row's status as this page knows it; an unknown one reads as idle. */
export function knownStatus(status: string): DashboardStatus {
  return (STATUSES as readonly string[]).includes(status)
    ? (status as DashboardStatus)
    : "idle";
}

function PinIcon() {
  return (
    <svg
      width="13"
      height="13"
      viewBox="0 0 24 24"
      fill="none"
      stroke="currentColor"
      strokeWidth="2"
      strokeLinecap="round"
      strokeLinejoin="round"
      aria-hidden
    >
      <path d="M9 3h6l-1 6 3 3v2H7v-2l3-3z" />
      <path d="M12 14v7" />
    </svg>
  );
}

/** A 12px stroke mark that sits on the same line as the words it names. */
function CardIcon({ children }: { children: ReactNode }) {
  return (
    <svg
      className="dashboard-card-icon"
      width="12"
      height="12"
      viewBox="0 0 24 24"
      fill="none"
      stroke="currentColor"
      strokeWidth="2"
      strokeLinecap="round"
      strokeLinejoin="round"
      aria-hidden
    >
      {children}
    </svg>
  );
}

function FolderIcon() {
  return (
    <CardIcon>
      <path d="M3 7.5h5.2l1.7 1.8H20a1 1 0 0 1 1 1V18a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2z" />
    </CardIcon>
  );
}

function RobotIcon() {
  return (
    <CardIcon>
      <rect x="4" y="7" width="16" height="13" rx="3" />
      <path d="M12 7V3h-2M2 12v3M22 12v3M9 12v2M15 12v2" />
    </CardIcon>
  );
}

function ListIcon() {
  return (
    <CardIcon>
      <path d="M9 6h12M9 12h12M9 18h12" />
      <path d="M4 6h.01M4 12h.01M4 18h.01" />
    </CardIcon>
  );
}

function ClockIcon() {
  return (
    <CardIcon>
      <circle cx="12" cy="12" r="8" />
      <path d="M12 8v4.5l2.5 1.5" />
    </CardIcon>
  );
}

/** A stopwatch, so a duration is not the same mark as a moment. */
function StopwatchIcon() {
  return (
    <CardIcon>
      <circle cx="12" cy="14" r="7" />
      <path d="M12 14V11" />
      <path d="M10 3.5h4" />
      <path d="M12 3.5V6" />
    </CardIcon>
  );
}

/** One session of a column: what it is doing, where, and what waits on it. */
export function SessionCard({
  session,
  now,
  onOpen,
  onRename,
  onDelete,
  onArchive,
  onStop,
  onPin,
  selected = false,
  selecting = false,
  onSelectToggle,
  onSelectRange,
}: {
  session: DashboardSession;
  now: number;
  onOpen: (id: string) => void;
  onRename: (id: string, title: string) => void;
  onDelete: (id: string) => void;
  onArchive: (id: string) => void;
  /**
   * Ends the session's own turn. Offered while that turn is active,
   * prompt-waiting included.
   */
  onStop?: (id: string) => void;
  /** Keeps the session at the top of its column, or lets it back into the order. */
  onPin?: (id: string, pinned: boolean) => void;
  /** Whether this card is part of the board's selection. */
  selected?: boolean;
  /** Whether any card is selected: a shift-click extends a range only then. */
  selecting?: boolean;
  onSelectToggle?: (id: string) => void;
  onSelectRange?: (id: string) => void;
}) {
  const { t, locale } = useT();
  const status = knownStatus(session.status);
  const descriptionId = useId();
  const name = session.title?.trim() || t("dashboard.card.noTitle");
  const where = session.cwd || session.repoRoot || "";
  const whereName = where
    ? where
        .replace(/[\\/]+$/, "")
        .split(/[\\/]/)
        .pop() || where
    : "";
  const updated = session.updatedAt
    ? formatAgo(session.updatedAt, now, locale)
    : "";
  // A length, never a moment: the clocks of this session's own turns.
  const work =
    session.workMs !== undefined && session.workMs > 0
      ? formatDuration(session.workMs, locale)
      : "";
  const tasksTotal = session.tasksTotal ?? 0;
  const tasksRunning = session.tasksRunning ?? 0;
  const todos = session.todoTotal ?? 0;
  const todoDone = session.todoDone ?? 0;
  const badges: {
    key: string;
    label: string;
    title?: string;
    dot?: "running" | "muted";
  }[] = [];
  if (status === "background") {
    badges.push({ key: "background", label: t("dashboard.column.background") });
  }
  const waitingReason = [
    session.permissionPending && t("dashboard.card.permission"),
    session.questionPending && t("dashboard.card.question"),
  ]
    .filter(Boolean)
    .join(" · ");
  if (tasksTotal > 0) {
    badges.push({
      key: "tasks",
      label: t("tasks.header.counts", {
        running: tasksRunning,
        total: tasksTotal,
      }),
      title: t("tasks.header.aria", {
        running: tasksRunning,
        total: tasksTotal,
      }),
      dot: tasksRunning > 0 ? "running" : "muted",
    });
  }
  const progress =
    todos > todoDone
      ? t("dashboard.card.todos", { done: todoDone, total: todos })
      : "";
  const description = [
    waitingReason,
    status === "background" && t("dashboard.column.background"),
    progress,
  ]
    .filter(Boolean)
    .join(" · ");
  // A waiting permission or question prompt keeps the turn active even though
  // the row sits in Waiting, so Stop follows the turn itself, not the column.
  const turnRunning = session.turnActive === true;
  const cardRef = useRef<HTMLElement>(null);
  const titleRef = useRef<HTMLSpanElement>(null);
  const editorRef = useRef<HTMLInputElement>(null);
  const renameSettled = useRef(false);
  const [menuAt, setMenuAt] = useState<{ x: number; y: number } | null>(null);
  const [editing, setEditing] = useState(false);
  const [titleBox, setTitleBox] = useState<{
    top: number;
    left: number;
    width: number;
    height: number;
  } | null>(null);

  useLayoutEffect(() => {
    if (!editing) {
      setTitleBox(null);
      return;
    }
    const card = cardRef.current;
    const title = titleRef.current;
    if (!card || !title) return;
    // offset* is already the card's padding edge. A border-box delta sits the
    // field one border-width off the title.
    if (title.offsetParent === card) {
      setTitleBox({
        top: title.offsetTop,
        left: title.offsetLeft,
        width: title.offsetWidth,
        height: title.offsetHeight,
      });
      return;
    }
    const cardBox = card.getBoundingClientRect();
    const box = title.getBoundingClientRect();
    const border = getComputedStyle(card);
    setTitleBox({
      top: box.top - cardBox.top - (parseFloat(border.borderTopWidth) || 0),
      left: box.left - cardBox.left - (parseFloat(border.borderLeftWidth) || 0),
      width: box.width,
      height: box.height,
    });
  }, [editing]);

  useLayoutEffect(() => {
    if (!editing || !titleBox) return;
    const field = editorRef.current;
    if (!field) return;
    field.focus({ preventScroll: true });
    field.select();
  }, [editing, titleBox]);

  function beginRename() {
    renameSettled.current = false;
    setEditing(true);
  }

  function finishRename(save: boolean) {
    if (renameSettled.current) return;
    renameSettled.current = true;
    const typed = editorRef.current?.value ?? "";
    setEditing(false);
    if (!save) return;
    const next = typed.trim();
    const previous = (session.title ?? "").trim();
    if (next && next !== previous) onRename(session.id, next);
  }

  return (
    <article
      ref={cardRef}
      className={`dashboard-card${session.unread ? " is-unread" : ""}${
        selected ? " is-selected" : ""
      }`}
      onContextMenu={(ev) => {
        ev.preventDefault();
        setMenuAt({ x: ev.clientX, y: ev.clientY });
      }}
    >
      <button
        type="button"
        className="dashboard-card-hit"
        title={waitingReason || undefined}
        onClick={(ev) => {
          if ((ev.ctrlKey || ev.metaKey) && onSelectToggle) {
            ev.preventDefault();
            onSelectToggle(session.id);
            return;
          }
          if (ev.shiftKey && onSelectRange && (selecting || onSelectToggle)) {
            ev.preventDefault();
            onSelectRange(session.id);
            return;
          }
          onOpen(session.id);
        }}
        aria-label={
          session.unread
            ? t("dashboard.card.openUnread", { title: name })
            : t("dashboard.card.open", { title: name })
        }
        aria-describedby={description ? descriptionId : undefined}
        data-testid="dashboard-card"
        data-status={status}
      >
        <span className="dashboard-card-title-row">
          {session.pinned ? (
            <span
              className="dashboard-card-pin"
              role="img"
              aria-label={t("dashboard.card.pinned")}
            >
              <PinIcon />
            </span>
          ) : null}
          <span
            ref={titleRef}
            className={`dashboard-card-title${editing ? " is-editing" : ""}`}
            title={name}
          >
            {name}
          </span>
        </span>
        <span className="dashboard-card-meta">
          {whereName || session.gitBranch ? (
            <span className="dashboard-card-workspace">
              {whereName ? (
                <span className="dashboard-card-repo" title={where}>
                  <FolderIcon />
                  <span className="dashboard-card-repo-name">{whereName}</span>
                </span>
              ) : null}
              {session.gitBranch ? (
                <span
                  className="dashboard-card-branch"
                  title={session.gitBranch}
                >
                  <BranchIcon className="dashboard-card-icon" />
                  <span className="dashboard-card-branch-name">
                    {session.gitBranch}
                  </span>
                </span>
              ) : null}
            </span>
          ) : null}
          {session.model ? (
            <span className="dashboard-card-model" title={session.model}>
              <RobotIcon />
              <span className="dashboard-card-model-name">{session.model}</span>
            </span>
          ) : null}
          {work || updated || progress ? (
            <span className="dashboard-card-times">
              {work ? (
                <span
                  className="dashboard-card-time dashboard-card-work"
                  title={t("dashboard.card.work", { time: work })}
                  data-testid="dashboard-card-work"
                >
                  <StopwatchIcon />
                  <span>{work}</span>
                </span>
              ) : null}
              {updated ? (
                <span
                  className="dashboard-card-time dashboard-card-changed"
                  title={t("dashboard.card.changed", { time: updated })}
                  data-testid="dashboard-card-changed"
                >
                  <ClockIcon />
                  <span>{updated}</span>
                </span>
              ) : null}
              {progress ? (
                <span className="dashboard-card-todos" title={progress}>
                  <ListIcon />
                  {todoDone}/{todos}
                </span>
              ) : null}
            </span>
          ) : null}
        </span>
        {badges.length > 0 ? (
          <span className="dashboard-card-badges">
            {badges.map((badge) => (
              <span
                className={`dashboard-badge${
                  badge.key === "tasks"
                    ? " dashboard-card-tasks"
                    : badge.key === "background"
                      ? " dashboard-card-background"
                      : ""
                }`}
                key={badge.key}
                {...(badge.title ? { title: badge.title } : {})}
                {...(badge.key === "tasks"
                  ? { "data-testid": "dashboard-card-tasks" }
                  : {})}
              >
                {badge.dot ? (
                  <span
                    className={`bgtask-dot bgtask-dot--${badge.dot}`}
                    aria-hidden
                  />
                ) : null}
                {badge.label}
              </span>
            ))}
          </span>
        ) : null}
      </button>
      {description ? (
        <span id={descriptionId} hidden>
          {description}
        </span>
      ) : null}
      {editing && titleBox ? (
        <input
          ref={editorRef}
          className="dashboard-card-title dashboard-card-title-input"
          style={titleBox}
          type="text"
          defaultValue={session.title ?? ""}
          aria-label={t("sessions.rename")}
          spellCheck={false}
          data-testid={`dashboard-card-rename-${session.id}`}
          onKeyDown={(ev) => {
            if (ev.nativeEvent.isComposing) return;
            if (ev.key === "Enter") {
              ev.preventDefault();
              finishRename(true);
            } else if (ev.key === "Escape") {
              ev.preventDefault();
              finishRename(false);
            }
          }}
          onBlur={() => finishRename(false)}
        />
      ) : null}
      <SessionRowMenu
        open={menuAt !== null}
        onClose={() => setMenuAt(null)}
        anchor={null}
        point={menuAt}
        ariaLabel={t("dashboard.card.menu", { title: name })}
        items={[
          ...(turnRunning && onStop
            ? [
                {
                  key: "stop",
                  label: t("dashboard.card.stop"),
                  testId: `dashboard-menu-stop-${session.id}`,
                  onPick: () => onStop(session.id),
                },
              ]
            : []),
          {
            key: "rename",
            label: t("sessions.rename"),
            testId: `dashboard-menu-rename-${session.id}`,
            startsGroup: turnRunning && !!onStop,
            onPick: beginRename,
          },
          ...(onPin
            ? [
                {
                  key: "pin",
                  label: session.pinned
                    ? t("sessions.unpin")
                    : t("sessions.pin"),
                  testId: `dashboard-menu-pin-${session.id}`,
                  onPick: () => onPin(session.id, !session.pinned),
                },
              ]
            : []),
          {
            key: "archive",
            label: t("sessions.archive"),
            testId: `dashboard-menu-archive-${session.id}`,
            startsGroup: true,
            onPick: () => onArchive(session.id),
          },
          {
            key: "delete",
            label: t("sessions.delete"),
            testId: `dashboard-menu-delete-${session.id}`,
            danger: true,
            onPick: () => onDelete(session.id),
          },
        ]}
      />
    </article>
  );
}
