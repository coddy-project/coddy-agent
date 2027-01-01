import { Fragment, memo, useEffect, useRef, useState } from "react";
import { highlightLines } from "../changes/highlightLine";
import { useT } from "../i18n/I18nProvider";
import { formatTurnTokens } from "../chat/turnProgress";
import { BellIcon } from "../components/BellIcon";
import { Chevron } from "../components/Chevron";
import { CodeBlockCopyButton } from "../messages/CodeBlockCopyButton";
import { sameTabInAppNavClick } from "../nav/sameTabInAppNav";
import { appNavHrefSession } from "../scheduler/hashRoute";
import type { BackgroundTask } from "./types";
import { getBackgroundTask } from "./api";
import {
  agentTranscriptSessionId,
  agentUsage,
  estimateProgress,
  isAgentTask,
  isOverdue,
  isServerTask,
  serverTaskUrl,
  taskErrorText,
  taskMetaLine,
  taskStatusLabel,
  taskCardHeading,
  taskTimesTitle,
  taskTone,
} from "./taskStatus";

function IconStop() {
  return (
    <span className="composer-send-glyph" aria-hidden="true">
      <span className="composer-stop-square" />
    </span>
  );
}

function TaskIdentity({ task }: { task: BackgroundTask }) {
  const { tag, title } = taskCardHeading(task);
  return (
    <>
      <span
        className={`bgtask-dot bgtask-dot--${taskTone(task.status)}`}
        data-part="dot"
        aria-hidden="true"
      />
      {tag && task.kind ? (
        <span
          className="bgtask-tag"
          data-part="tag"
          data-testid={`bgtask-tag-${task.id}`}
        >
          {tag}
        </span>
      ) : null}
      <span
        className="bgtask-card-label"
        data-part="title"
        data-testid={`bgtask-title-${task.id}`}
      >
        {title}
      </span>
    </>
  );
}

/**
 * One task of the panel, whatever it is - an automation, a shell command,
 * a subagent or a preview server - and whether it runs or has finished. Every card has the same parts in
 * the same place: the status dot, a tag that says what stands behind the task, the title
 * of the work, and a meta line under them.
 *
 * The card is one control. Its summary - everything but the Stop button and the way
 * into the task itself - is a single button stretched over the card, so a click
 * anywhere expands the card in place; the controls above that surface keep working on
 * their own. There is no second pane: the open card shows the command, the captured
 * output and how the run ended right where it stands in the list, and any number of
 * cards can be open at once.
 *
 * What a task costs and where it leads is read without opening anything: the model and
 * the tokens an agent run has spent, how long it has run, and the one way in the card
 * has - the address of a preview server, the transcript of a subagent - as plain text
 * on the folded card, and neither is repeated when the card opens.
 */
export function ReadonlyTaskCard(props: {
  task: BackgroundTask;
  nowMs?: number | undefined;
  /** A saved log belongs to this call, never replace it with a live read. */
  output?: string | undefined;
  startCollapsed?: boolean;
  detail?: string | undefined;
  showId?: boolean | undefined;
  commandMeta?: string | undefined;
}) {
  const { task, output } = props;
  const [expanded, setExpanded] = useState<boolean>();
  const hasContent = output !== undefined || !!task.automation;
  const canOpen = hasContent || !!task.session_id || !!task.command;
  const open = canOpen && (expanded ?? (hasContent && !props.startCollapsed));
  return (
    <TaskCard
      {...props}
      transcript
      nowMs={props.nowMs ?? Date.now()}
      open={open}
      onToggle={canOpen ? () => setExpanded(!open) : undefined}
      output={output}
    />
  );
}

export function TaskCard(props: {
  task: BackgroundTask;
  nowMs: number;
  open: boolean;
  /** Output of the open card; ignored while the card is folded. */
  output: string | undefined;
  transcript?: boolean;
  commandMeta?: string | undefined;
  onToggle?: ((taskId: string) => void) | undefined;
  detail?: string | undefined;
  showId?: boolean | undefined;
  /** Absent when the panel's tasks are stopped elsewhere: the card has no Stop. */
  onStop?: ((taskId: string) => void) | undefined;
  onOpenSession?: (sessionId: string) => void;
}) {
  const { t, tp, locale } = useT();
  const task = props.task;
  const readonly = props.transcript;
  const progress = estimateProgress(task, props.nowMs);
  const overdue = isOverdue(task, props.nowMs);
  const heading = taskCardHeading(task);
  const title = heading.title;
  const usage = agentUsage(task);
  // The level the way the composer's chip writes it.
  const reasoning = usage?.reasoning
    ? usage.reasoning.slice(0, 1).toUpperCase() + usage.reasoning.slice(1)
    : "";
  // Where the task leads, read off the card the operator already sees: a
  // subagent run is the conversation it holds, a preview server is the page it
  // answers with. A shell command is neither, so both come back empty for it.
  const agentSid = isAgentTask(task) ? agentTranscriptSessionId(task) : null;
  const serverUrl = serverTaskUrl(task);
  // A bell after the title: the running task will wake the agent when it ends,
  // or the finished one did - the one place the web UI says what woke it, since
  // the turn it started shows nothing of its own in the transcript.
  const wakeTitle = task.running
    ? task.notify_on_finish
      ? t("tasks.notifyTitle")
      : ""
    : task.woke_agent
      ? t("tasks.wokeTitle")
      : "";
  // The opener is stretched over the whole summary, so its title is the card's hover
  // text: the work, then for an agent run the full model id and the exact split of
  // the tokens the card shortens.
  const number = new Intl.NumberFormat(locale);
  const hover = [
    task.command || task.label,
    props.commandMeta,
    ...taskTimesTitle(task),
    serverUrl,
    [usage?.modelId || "", reasoning].filter(Boolean).join(" · "),
    usage && !usage.incomplete && usage.tokens > 0
      ? t("tasks.agentTokensTitle", {
          input: number.format(usage.inputTokens),
          output: number.format(usage.outputTokens),
        })
      : "",
  ]
    .filter(Boolean)
    .join("\n");

  const identity = (
    <>
      <TaskIdentity task={task} />
      {wakeTitle ? (
        <span
          className="bgtask-notify"
          role="img"
          aria-label={wakeTitle}
          title={wakeTitle}
          data-testid={`bgtask-notify-${task.id}`}
        >
          <BellIcon />
        </span>
      ) : null}
    </>
  );
  return (
    <div
      className={[
        "bgtask-card",
        readonly ? "is-readonly" : "",
        props.open ? "is-open" : "",
        overdue ? "is-overdue" : "",
        task.running ? "" : "is-finished",
      ]
        .filter(Boolean)
        .join(" ")}
      data-testid={
        readonly ? `bgtask-row-${task.id}` : `bgtask-card-${task.id}`
      }
      data-task-card={readonly ? undefined : task.id}
    >
      <div className="bgtask-card-summary">
        <div className="bgtask-card-head">
          {!props.onToggle ? (
            <div className="bgtask-card-readout" title={hover}>
              {identity}
            </div>
          ) : (
            <button
              type="button"
              className="bgtask-card-open"
              data-testid={
                readonly
                  ? `bgtask-row-open-${task.id}`
                  : `bgtask-open-${task.id}`
              }
              aria-expanded={props.open}
              title={hover}
              onClick={() => props.onToggle?.(task.id)}
            >
              {identity}
              {readonly ? (
                <Chevron open={props.open} className="bgtask-card-chevron" />
              ) : null}
            </button>
          )}
          {task.running && props.onStop ? (
            <button
              type="button"
              className="composer-icon composer-run-icon composer-send-stop composer-run-icon--stop bgtask-stop-icon"
              aria-label={t("tasks.stopAriaLabel", { label: title })}
              title={t("tasks.stopTitle")}
              data-testid={`bgtask-stop-${task.id}`}
              onClick={() => props.onStop?.(task.id)}
            >
              <IconStop />
            </button>
          ) : null}
        </div>
        <div
          className="bgtask-card-meta"
          data-part="meta"
          data-testid={`bgtask-meta-${task.id}`}
        >
          <span className="bgtask-card-meta-line">
            {props.showId ? (
              <>
                <span>{task.id}</span>
                {" · "}
              </>
            ) : null}
            {readonly && (!props.open || task.running) ? (
              <>
                <span>{taskStatusLabel(task.status)}</span>
                {props.detail !== "" ? " · " : null}
              </>
            ) : null}
            {props.detail !== "" ? (
              <span>{props.detail ?? taskMetaLine(task, props.nowMs)}</span>
            ) : null}
          </span>
          {usage ? (
            <span
              className="bgtask-card-usage"
              data-testid={`bgtask-usage-${task.id}`}
            >
              {usage.model ? (
                <span
                  className="bgtask-card-model"
                  data-testid={`bgtask-model-${task.id}`}
                >
                  {usage.model}
                </span>
              ) : null}
              {usage.model && reasoning ? (
                <>
                  <span className="bgtask-card-usage-sep" aria-hidden="true">
                    {" · "}
                  </span>
                  <span
                    className="bgtask-card-reasoning"
                    data-testid={`bgtask-reasoning-${task.id}`}
                    aria-label={`${t("composer.reasoningLevel")} ${reasoning}`}
                  >
                    {reasoning}
                  </span>
                </>
              ) : null}
              {usage.model && !usage.incomplete && usage.tokens > 0 ? (
                <span className="bgtask-card-usage-sep" aria-hidden="true">
                  {" · "}
                </span>
              ) : null}
              {!usage.incomplete && usage.tokens > 0 ? (
                <span className="bgtask-card-tokens">
                  {tp("status.turnTokens", usage.tokens, {
                    shown: formatTurnTokens(usage.tokens),
                  })}
                </span>
              ) : null}
            </span>
          ) : null}
          {!readonly && task.running && serverUrl ? (
            // A server that has stopped carries no address: the page is gone, and
            // a link to it would only lead to a refused connection.
            <span className="bgtask-card-address-row">
              <a
                className="bgtask-card-link"
                href={serverUrl}
                target="_blank"
                rel="noopener noreferrer"
                title={t("tasks.openServer")}
                data-testid={`bgtask-link-${task.id}`}
              >
                {serverUrl}
              </a>
            </span>
          ) : null}
          {isAgentTask(task) && (!readonly || agentSid) ? (
            <span className="bgtask-card-address-row">
              {agentSid === null ? (
                <span
                  className="bgtask-card-transcript"
                  data-testid={`bgtask-open-transcript-${task.id}`}
                  aria-disabled="true"
                  title={t("tasks.openTranscriptUnavailable")}
                >
                  {t("tasks.openTranscript")}
                </span>
              ) : (
                <a
                  className="bgtask-card-transcript"
                  href={appNavHrefSession(agentSid)}
                  data-testid={`bgtask-open-transcript-${task.id}`}
                  aria-label={t("tasks.openTranscriptAria", { label: title })}
                  onClick={(ev) => {
                    const open = props.onOpenSession;
                    if (open) sameTabInAppNavClick(ev, () => open(agentSid));
                  }}
                >
                  {t("tasks.openTranscript")}
                </a>
              )}
            </span>
          ) : null}
        </div>
        {progress !== null ? (
          <div
            className="bgtask-progress"
            role="progressbar"
            aria-valuemin={0}
            aria-valuemax={100}
            aria-valuenow={Math.round(progress * 100)}
            aria-label={t("tasks.progressAriaLabel", { label: title })}
          >
            <span
              className="bgtask-progress-fill"
              style={{ width: `${Math.round(progress * 100)}%` }}
            />
          </div>
        ) : null}
      </div>
      {props.open ? (
        task.automation ? (
          <TaskCardBody
            task={task}
            output={task.automation.output || undefined}
          />
        ) : props.output === undefined && task.session_id ? (
          <LiveTaskBody key={`${task.session_id}:${task.id}`} task={task} />
        ) : (
          <TaskCardBody task={task} output={props.output} />
        )
      ) : null}
    </div>
  );
}

// A launch or list entry has no saved log. Read it on expansion and once
// more when the task ends. Only the Tasks panel polls continuously.
function LiveTaskBody({ task }: { task: BackgroundTask }) {
  const { t } = useT();
  const [log, setLog] = useState<string>();
  useEffect(() => {
    let stale = false;
    void getBackgroundTask(task.session_id, task.id).then(
      (result) => {
        if (!stale) setLog(result.ok ? result.data.output : result.message);
      },
      (err: unknown) => {
        if (!stale)
          setLog(err instanceof Error ? err.message : t("tasks.notReachable"));
      },
    );
    return () => {
      stale = true;
    };
  }, [task.session_id, task.id, task.running, t]);
  return <TaskCardBody task={task} output={log ?? t("tasks.loading")} />;
}

// Highlight the source once, not on every tick of a running card's clock.
const AutomationSource = memo(function AutomationSource({
  code,
}: {
  code: string;
}) {
  const lines = code.split("\n");
  const colored = highlightLines(lines, "javascript");
  return (
    <code className="md-code language-javascript">
      {lines.map((line, i) => (
        <Fragment key={i}>
          {i > 0 ? "\n" : null}
          {colored[i]?.map((span, j) => (
            <span className={span.className || undefined} key={j}>
              {span.text}
            </span>
          )) ?? line}
        </Fragment>
      ))}
    </code>
  );
});

/**
 * An open card adds the command or script with a copy control, captured output
 * and any error that does not repeat the exit code. The footer gives the outcome
 * and, for a shell command, the process exit code. Timing stays in the summary.
 */
function TaskCardBody(props: {
  task: BackgroundTask;
  output: string | undefined;
}) {
  const { t } = useT();
  const task = props.task;
  const preRef = useRef<HTMLPreElement | null>(null);
  const [follow, setFollow] = useState(true);
  const agent = isAgentTask(task);
  const server = isServerTask(task);
  const script = task.automation;
  const source = script?.code ?? task.command;

  useEffect(() => {
    const el = preRef.current;
    if (!el || !follow) {
      return;
    }
    // A saved call can mount in closed details, where scrollHeight is zero.
    const disclosure = el.closest("details");
    const showTail = () => {
      if (!disclosure || disclosure.open) el.scrollTop = el.scrollHeight;
    };
    showTail();
    disclosure?.addEventListener("toggle", showTail);
    return () => disclosure?.removeEventListener("toggle", showTail);
  }, [props.output, follow]);

  const errorText = taskErrorText(task);
  const footParts: string[] = [];
  if (!task.running) {
    // How the task ended leads the foot: a folded card leaves it to the dot.
    footParts.push(taskStatusLabel(task.status));
    // Only a shell command has a real process exit code.
    if (
      !agent &&
      !server &&
      task.kind !== "automation" &&
      typeof task.exit_code === "number"
    ) {
      footParts.push(t("tasks.footExitCode", { code: task.exit_code }));
    }
    // How long the task ran is not repeated here: the summary above says it,
    // and it says it whether this card is open or folded.
  }

  return (
    <div className="bgtask-card-body" data-testid={`bgtask-body-${task.id}`}>
      {script?.computerUse !== undefined || script?.maxActions !== undefined ? (
        <div className="bgtask-card-foot">
          {[
            script.computerUse !== undefined &&
              `${t("toolField.computer_use")} ${t(script.computerUse ? "toolPreview.yes" : "toolPreview.no")}`,
            script.maxActions !== undefined &&
              `${t("toolField.max_actions")} ${script.maxActions}`,
          ]
            .filter(Boolean)
            .join(" · ")}
        </div>
      ) : null}
      {!agent && !server && source ? (
        <div className="bgtask-card-command">
          <pre
            className="bgtask-card-command-text"
            data-testid={`bgtask-command-${task.id}`}
          >
            {task.kind === "automation" ? (
              <AutomationSource code={source} />
            ) : (
              source
            )}
          </pre>
          <CodeBlockCopyButton
            textToCopy={source}
            dataTestId={`bgtask-copy-command-${task.id}`}
          />
        </div>
      ) : null}

      {errorText ? <div className="bgtask-card-error">{errorText}</div> : null}

      {props.output !== undefined ? (
        <>
          <div className="bgtask-card-output-head">
            <span>{t("tasks.outputHeading")}</span>
            {task.output_truncated ? (
              <span
                className="bgtask-card-truncated"
                title={t("tasks.truncatedTitle")}
              >
                {t("tasks.truncated")}
              </span>
            ) : null}
          </div>
          <pre
            ref={preRef}
            className="bgtask-card-output"
            data-testid={`bgtask-output-${task.id}`}
            onScroll={(ev) => {
              const el = ev.currentTarget;
              setFollow(el.scrollHeight - el.scrollTop - el.clientHeight < 24);
            }}
          >
            {props.output.trim() ? props.output : t("tasks.noOutput")}
          </pre>
        </>
      ) : null}

      {footParts.length > 0 ? (
        <div
          className="bgtask-card-foot"
          data-testid={`bgtask-foot-${task.id}`}
        >
          {footParts.join(" · ")}
        </div>
      ) : null}
    </div>
  );
}
