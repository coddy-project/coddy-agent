import { useEffect, useRef, useState } from "react";
import { ExtensionAnchor } from "../extensions/ExtensionAnchor";
import { useT } from "../i18n/I18nProvider";
import { countTasks } from "../tasks/taskStatus";
import type { BackgroundTask } from "../tasks/types";
import { filesShortcutLabel } from "../files/filesHotkey";
import { GitDialog } from "./GitDialog";

export function ChatHeader(props: {
  title: string;
  displayTitle?: string;
  subagentName?: string;
  /**
   * The name is still being worked out (the describe call of a new chat): a
   * shimmering bar stands where the title will be.
   */
  titlePending?: boolean;
  editable?: boolean;
  onTitleSave?: (title: string) => void;
  /** Background tasks of this chat, counted on the control `onOpenTasks` puts at the right edge. */
  tasks?: BackgroundTask[];
  /** Opens the background tasks beside the chat, or puts them away when they show. */
  onOpenTasks?: () => void;
  /** The Tasks panel is showing. */
  tasksOpen?: boolean;
  /** Opens the window of the session's files. */
  onOpenFiles?: () => void;
  hideEmptyTasks?: boolean;
  /** The files window is open. */
  filesOpen?: boolean;
  /** Opens the terminal under the chat. */
  onOpenTerminal?: () => void;
  terminalOpen?: boolean;
  terminalReason?: string | undefined;
  onRetryTerminalCapabilities?: (() => void) | undefined;
}) {
  const { t } = useT();
  const [editing, setEditing] = useState(false);
  const [value, setValue] = useState(props.title || "");
  const inputRef = useRef<HTMLInputElement | null>(null);

  useEffect(() => {
    if (!editing) {
      setValue(props.title || "");
    }
  }, [props.title, editing]);

  useEffect(() => {
    if (editing) {
      inputRef.current?.focus();
      inputRef.current?.select();
    }
  }, [editing]);

  const canEdit = !!props.editable && !!props.onTitleSave;

  return (
    <header className="chat-header">
      {props.subagentName !== undefined && (
        <span className="chat-child-badge" title={props.subagentName}>
          <span>{props.subagentName || t("chat.subagentBadge")}</span>
        </span>
      )}
      <div className="chat-title" id="chat-title">
        {canEdit && editing ? (
          <input
            ref={inputRef}
            className="chat-title-input"
            value={value}
            onChange={(e) => setValue(e.target.value)}
            onBlur={() => {
              setEditing(false);
              const t = value.trim();
              if (t && t !== (props.title || "").trim()) {
                props.onTitleSave?.(t);
              }
            }}
            onKeyDown={(e) => {
              if (e.key === "Enter") {
                (e.target as HTMLInputElement).blur();
              }
              if (e.key === "Escape") {
                // Leaving the title is this Escape's step: a drawer open
                // beside the chat stays (nav/railEscape.ts).
                e.preventDefault();
                setValue(props.title || "");
                setEditing(false);
              }
            }}
          />
        ) : (
          <button
            type="button"
            className={`chat-title-btn ${canEdit ? "is-editable" : ""}`}
            onClick={() => {
              if (canEdit) {
                setEditing(true);
              }
            }}
            aria-label={
              props.titlePending
                ? t("chat.namingChat")
                : t("chat.chatTitleAriaLabel")
            }
            aria-busy={props.titlePending ? true : undefined}
          >
            {props.titlePending ? (
              <span
                className="chat-title-skeleton naming-skeleton-bar"
                data-testid="chat-title-pending"
                aria-hidden="true"
              />
            ) : (
              (props.displayTitle ?? (props.title || t("chat.newChat")))
            )}
          </button>
        )}
      </div>
      {props.onOpenTasks ? (
        <HeaderViews
          hideEmptyTasks={props.hideEmptyTasks === true}
          tasks={props.tasks ?? []}
          onOpenTasks={props.onOpenTasks}
          tasksOpen={props.tasksOpen === true}
          {...(props.onOpenFiles ? { onOpenFiles: props.onOpenFiles } : {})}
          filesOpen={props.filesOpen === true}
          {...(props.onOpenTerminal
            ? { onOpenTerminal: props.onOpenTerminal }
            : {})}
          terminalOpen={props.terminalOpen === true}
          terminalReason={props.terminalReason}
          onRetryTerminalCapabilities={props.onRetryTerminalCapabilities}
        />
      ) : null}
    </header>
  );
}

type ViewId = "tasks" | "files" | "terminal";

function HeaderViews(props: {
  tasks: BackgroundTask[];
  onOpenTasks: () => void;
  tasksOpen: boolean;
  onOpenFiles?: () => void;
  hideEmptyTasks?: boolean;
  filesOpen: boolean;
  onOpenTerminal?: () => void;
  terminalOpen: boolean;
  terminalReason?: string | undefined;
  onRetryTerminalCapabilities?: (() => void) | undefined;
}) {
  const { t } = useT();
  const [terminalNotice, setTerminalNotice] = useState(false);
  useEffect(() => setTerminalNotice(false), [props.terminalReason]);
  const { running, total } = countTasks(props.tasks);
  const live = running > 0;
  const tasksName =
    total === 0
      ? t("tasks.header.ariaEmpty")
      : t("tasks.header.aria", { running, total });

  const views: {
    id: ViewId;
    name: string;
    pressed: boolean;
    run: () => void;
  }[] = [];
  if (props.onOpenFiles) {
    views.push({
      id: "files",
      name: t("chat.views.filesTitle", { key: filesShortcutLabel() }),
      pressed: props.filesOpen,
      run: props.onOpenFiles,
    });
  }
  if (props.onOpenTerminal) {
    views.push({
      id: "terminal",
      name: t("terminal.open"),
      pressed: props.terminalOpen,
      run: props.onOpenTerminal,
    });
  }
  if (!props.hideEmptyTasks || total)
    views.push({
      id: "tasks",
      name: tasksName,
      pressed: props.tasksOpen,
      run: props.onOpenTasks,
    });

  return (
    <div
      className="chat-views"
      role="toolbar"
      aria-label={t("chat.views.label")}
      data-testid="chat-views"
    >
      <ExtensionAnchor name="chat.header" />
      {views.map((view) => (
        <span key={view.id} className="chat-view-tip-host">
          <button
            type="button"
            className={[
              "chat-view-btn",
              view.id === "tasks" ? "chat-view-btn--tasks" : "",
              view.id === "files" || total === 0 ? "chat-view-btn--icon" : "",
              view.pressed ? "is-active" : "",
              view.id === "tasks" && live ? "is-running" : "",
            ]
              .filter(Boolean)
              .join(" ")}
            data-testid={`chat-views-${view.id}`}
            aria-pressed={view.pressed}
            aria-label={view.name}
            aria-disabled={
              view.id === "terminal" && !!props.terminalReason
                ? true
                : undefined
            }
            onClick={() => {
              if (view.id === "terminal" && props.terminalReason) {
                setTerminalNotice((value) => !value);
                return;
              }
              view.run();
            }}
          >
            {/* A square with its icon or dot alone until there are counts, then
                one line of text: the dot sits on it with vertical-align:
                middle. The names are in the tooltip. */}
            <span className="chat-view-face">
              {view.id === "tasks" ? (
                <span
                  className={`bgtask-dot ${live ? "bgtask-dot--running" : "bgtask-dot--muted"}`}
                  aria-hidden="true"
                />
              ) : view.id === "files" ? (
                <FilesIcon />
              ) : (
                <TerminalIcon />
              )}
              {view.id === "tasks" && total > 0 ? (
                <span
                  className="chat-view-count"
                  data-testid="chat-views-tasks-count"
                  aria-hidden="true"
                >
                  {t("tasks.header.counts", { running, total })}
                </span>
              ) : null}
            </span>
          </button>
          <span className="chat-view-tip" role="tooltip">
            {view.name}
          </span>
        </span>
      ))}
      {terminalNotice && props.terminalReason ? (
        <GitDialog
          title={t("terminal.open")}
          onClose={() => setTerminalNotice(false)}
        >
          <div className="git-create-form">
            <p className="git-dialog-description" role="status">
              {props.terminalReason}
            </p>
            {props.onRetryTerminalCapabilities ? (
              <footer className="git-dialog-actions">
                <button
                  type="button"
                  className="workspace-modal-btn"
                  onClick={props.onRetryTerminalCapabilities}
                >
                  {t("capability.retry")}
                </button>
              </footer>
            ) : null}
          </div>
        </GitDialog>
      ) : null}
    </div>
  );
}

/** The Files view's 18px line icon, the size of the rail's, in the button's colour. */
function FilesIcon() {
  const common = {
    className: "chat-view-icon",
    width: 18,
    height: 18,
    viewBox: "0 0 16 16",
    fill: "none",
    stroke: "currentColor",
    strokeWidth: 1.3,
    strokeLinecap: "round" as const,
    strokeLinejoin: "round" as const,
    "aria-hidden": true,
  };
  return (
    <svg {...common}>
      <path d="M1.75 4.25c0-.83.67-1.5 1.5-1.5h3l1.5 1.75h5c.83 0 1.5.67 1.5 1.5v6.25c0 .83-.67 1.5-1.5 1.5h-9.5c-.83 0-1.5-.67-1.5-1.5z" />
    </svg>
  );
}

export function TerminalIcon() {
  return (
    <svg
      className="chat-view-icon"
      width="18"
      height="18"
      viewBox="0 0 16 16"
      fill="none"
      stroke="currentColor"
      strokeWidth="1.3"
      strokeLinecap="round"
      strokeLinejoin="round"
      aria-hidden
    >
      <rect x="1.75" y="2.25" width="12.5" height="11.5" rx="1.5" />
      <path d="m4.25 5 2.25 2-2.25 2M8 10h3.25" />
    </svg>
  );
}
