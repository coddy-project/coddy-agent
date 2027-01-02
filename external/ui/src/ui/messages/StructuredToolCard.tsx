import { toolCallTargetText } from "../chat/permissionToolPreview";
import { openCanvas } from "../canvas/canvasBus";
import { Children, memo, useContext, type ReactNode, type Ref } from "react";
import { ToolSummary, toolFieldLabel } from "../chat/toolPreviewLabels";

import {
  backgroundView,
  docsContentsMarkdown,
  fieldRows,
  httpRequestView,
  looksLikeMarkdown,
  memoryEntries,
  memoryHits,
  modelSwitchView,
  parseDocsHits,
  parseDocsPage,
  parseHttpExchange,
  parseJsonDocument,
  parsePlanList,
  parseToolArgs,
  planFileView,
  previewServerView,
  sessionFilingView,
  type FieldValue,
  type HeaderView,
  type HttpRequestView,
  type TaskLine,
  type ToolArgs,
} from "../chat/structuredToolDisplay";
import { indentJson, type JsonNode } from "../chat/jsonSource";
import { useT } from "../i18n/I18nProvider";
import { Markdown } from "../markdown/Markdown";
import { docsHrefFromCoddyLink } from "../scheduler/hashRoute";
import { taskStatusLabel } from "../tasks/taskStatus";
import { ReadonlyTaskCard } from "../tasks/TaskCard";
import {
  transcriptTask,
  taskDescription,
  taskLineDetail,
  taskLineNote,
} from "../tasks/transcriptTask";
import type { BackgroundTask, BackgroundTaskStatus } from "../tasks/types";
import { formatUtcForLocalDisplay } from "./formatMessageTime";
import { parseMcpToolName, toolDisplayName } from "./toolDisplayName";
import { isSwarmTool, swarmToolNames } from "../chat/swarmToolPreview";
import { SwarmToolBody } from "./SwarmToolBody";

/**
 * Built-in tools whose call reads better as a card than as its JSON arguments over
 * the raw text the tool wrote for the model. The text is parsed by
 * `chat/structuredToolDisplay.ts`; anything it does not recognise is shown as it
 * was, inside the card, so a change of format loses no information.
 */
const structuredNames = new Set([
  "git_tool",
  "switch_model",
  "http_request",
  "background_list",
  "background_output",
  "background_wait",
  "background_stop",
  "background_reap",
  "preview_server",
  "canvas_show",
  "coddy_docs_search",
  "coddy_docs_read",
  "plan_list",
  "plan_read",
  "plan_write",
  "session_describe",
  "config_get",
  "config_set",
  "config_changes",
  "config_commit",
  "config_revert",
  "config_rollback",
  "keep_result",
  ...swarmToolNames,
  "compact_context",
  "coddy_memory_save",
  "coddy_memory_read",
  "coddy_memory_list",
  "coddy_memory_search",
  "coddy_memory_delete",
  "coddy_memory_mkdir",
]);

/**
 * Whether a call renders as a structured card: a known built-in tool or a tool an
 * MCP server serves, with arguments that parse, and a call that did not fail. A
 * failed or cancelled call keeps the raw panels, where the error reads as written.
 */
export function supportsStructuredToolCard(
  name: string,
  argsText: string | undefined,
  status: string,
): boolean {
  const lower = name.toLowerCase();
  return (
    (structuredNames.has(lower) || parseMcpToolName(name) !== null) &&
    parseToolArgs(argsText) !== null &&
    status !== "failed" &&
    status !== "cancelled"
  );
}

type Row = [string, ReactNode];

function str(value: unknown): string {
  return typeof value === "string" ? value.trim() : "";
}

function hasContent(children: ReactNode): boolean {
  return Children.toArray(children).length > 0;
}

function fields(candidates: Array<Row | null | false>): ReactNode {
  const rows = candidates.filter((row): row is Row => !!row);
  return rows.length > 0 ? (
    <dl className="scheduler-tool-fields">
      {rows.map(([label, value], i) => (
        <div className="scheduler-tool-field" key={`${label}-${i}`}>
          <dt>{label}</dt>
          <dd>{value}</dd>
        </div>
      ))}
    </dl>
  ) : null;
}

/** Text the tool returned as it was: a log, a response body. Monospace, like the raw panel. */
function output(text: string): ReactNode {
  return text ? <pre className="structured-tool-output">{text}</pre> : null;
}

function Muted(props: { children: ReactNode }) {
  return <div className="scheduler-tool-muted">{props.children}</div>;
}

function Mono(props: { children: ReactNode }) {
  return <code className="structured-tool-mono">{props.children}</code>;
}

function Chips(props: { items: string[] }) {
  return (
    <span className="structured-tool-chips">
      {props.items.map((item, i) => (
        <span className="structured-tool-chip" key={`${item}-${i}`}>
          {item}
        </span>
      ))}
    </span>
  );
}

function documentNode(markdown: string): ReactNode {
  return markdown.trim() ? (
    <div className="structured-tool-document">
      <Markdown text={markdown} />
    </div>
  ) : null;
}

function FieldValueView(props: { value: FieldValue }) {
  const { value } = props;
  switch (value.kind) {
    case "text":
      return <span className="structured-tool-text">{value.text}</span>;
    case "literal":
      return <Mono>{value.text}</Mono>;
    case "list":
      return <Chips items={value.items} />;
    case "json":
      return <pre className="structured-tool-output">{value.text}</pre>;
  }
}

type ObjectNode = Extract<JsonNode, { kind: "object" }>;

const EMPTY_OBJECT: ObjectNode = { kind: "object", source: "{}", entries: [] };

/**
 * The arguments of a call as the model wrote them: an object node, whose values
 * keep their own text, so a field shows an id past 2^53 as it was sent.
 */
function argumentsNode(argsText: string | undefined): ObjectNode {
  const node = parseJsonDocument(argsText || "");
  return node?.kind === "object" ? node : EMPTY_OBJECT;
}

/** The same object without one of its keys. */
function withoutKey(node: ObjectNode, key: string): ObjectNode {
  return { ...node, entries: node.entries.filter((e) => e.key !== key) };
}

// Translate Coddy's own field names, never the keys of an MCP server or nested user data.
function objectFields(
  node: ObjectNode,
  label: (key: string) => string = (key) => key,
): ReactNode {
  return fields(
    fieldRows(node).map(
      (row): Row => [label(row.key), <FieldValueView value={row.value} />],
    ),
  );
}

function argumentFields(node: ObjectNode): ReactNode {
  return objectFields(node, toolFieldLabel);
}

/**
 * What a card's bar names when the arguments gave it nothing: the call itself,
 * so the bar is never blank. A specific argument - a path, a query, a pattern -
 * always wins over this.
 */
function headingOrToolName(heading: string, name: string): string {
  return heading || toolDisplayName(name);
}

/** The answer under the request, set apart from the arguments above it by a rule. */
function answerSection(node: ReactNode): ReactNode {
  return node ? <div className="structured-tool-answer">{node}</div> : null;
}

/**
 * What a tool answered when there is no dedicated reading of it: an object as
 * fields, other JSON indented, Markdown as a document, anything else as the text
 * it is. JSON is shown from its own text, never printed back from a parsed value.
 */
function resultNode(text: string, label?: (key: string) => string): ReactNode {
  if (!text.trim()) return null;
  const json = parseJsonDocument(text);
  if (json !== undefined) {
    if (json.kind === "object" && json.entries.length <= 30) {
      return objectFields(json, label);
    }
    return output(indentJson(json.source));
  }
  if (looksLikeMarkdown(text)) return documentNode(text);
  return output(text);
}

type BodyProps = {
  bodyRef?: Ref<HTMLDivElement> | undefined;
  bodyClassName?: string | undefined;
};

function Card(
  props: BodyProps & {
    heading: ReactNode;
    children?: ReactNode;
  },
) {
  const { t } = useT();
  const summary = useContext(ToolSummary);
  const showHeading =
    typeof props.heading !== "string" ||
    (!!props.heading &&
      (!summary.includes(props.heading) || !hasContent(props.children)));
  return (
    <div
      className="permission-preview structured-tool-card"
      data-testid="structured-tool-card"
      role="group"
      aria-label={t("messages.toolResultAriaLabel")}
    >
      {showHeading ? (
        <div className="permission-preview-bar">
          <span className="permission-preview-location">{props.heading}</span>
        </div>
      ) : null}
      {hasContent(props.children) ? (
        <div
          ref={props.bodyRef}
          className={["scheduler-tool-body", props.bodyClassName]
            .filter(Boolean)
            .join(" ")}
        >
          {props.children}
        </div>
      ) : null}
    </div>
  );
}

function headerText(header: HeaderView, removed: string): string {
  if (header.masked) return `${header.name}: •••`;
  if (header.removed) return `${header.name}: (${removed})`;
  return `${header.name}: ${header.value}`;
}

function requestBodyText(
  view: HttpRequestView,
  t: (key: string) => string,
  tp: (key: string, count: number) => string,
): string {
  const body = view.body;
  if (!body) return "";
  const kind = {
    json: "JSON",
    text: t("structuredTool.text"),
    base64: "base64",
    file: t("structuredTool.file"),
    form: "x-www-form-urlencoded",
    multipart: "multipart/form-data",
  }[body.kind];
  return [
    kind,
    body.detail,
    body.bytes === null ? "" : tp("structuredTool.bytes", body.bytes),
  ]
    .filter(Boolean)
    .join(" · ");
}

function HttpCard(
  props: BodyProps & { args: ToolArgs; argsNode: ObjectNode; result: string },
) {
  const { t, tp } = useT();
  const view = httpRequestView(props.args, props.argsNode);
  const removed = t("structuredTool.headerRemoved");
  const exchange = parseHttpExchange(props.result);
  return (
    <Card
      heading={`${view.method} ${view.url}`}
      bodyRef={props.bodyRef}
      bodyClassName={props.bodyClassName}
    >
      {fields([
        view.rationale ? [t("structuredTool.rationale"), view.rationale] : null,
        view.headers.length > 0
          ? [
              t("structuredTool.requestHeaders"),
              view.headers.map((h) => headerText(h, removed)).join(" · "),
            ]
          : null,
        view.body
          ? [t("structuredTool.requestBody"), requestBodyText(view, t, tp)]
          : null,
        view.proxy
          ? [
              t("structuredTool.proxy"),
              view.proxy === "direct" ? (
                t("structuredTool.proxyDirect")
              ) : (
                <Mono>{view.proxy}</Mono>
              ),
            ]
          : null,
        view.insecureTls
          ? [
              t("structuredTool.tls"),
              <span className="structured-tool-warning">
                {t("structuredTool.tlsNotVerified")}
              </span>,
            ]
          : null,
        view.followRedirects
          ? [
              t("structuredTool.redirects"),
              t("structuredTool.redirectsFollowed"),
            ]
          : null,
        view.timeoutSeconds !== null
          ? [t("structuredTool.timeout"), `${view.timeoutSeconds}s`]
          : null,
        view.outputFile
          ? [t("structuredTool.outputFile"), <Mono>{view.outputFile}</Mono>]
          : null,
      ])}
      {output(view.body?.content ?? "")}
      {exchange
        ? answerSection(
            <>
              {fields([
                [t("structuredTool.status"), exchange.status],
                exchange.headers.length > 0
                  ? [
                      t("structuredTool.responseHeaders"),
                      exchange.headers
                        .map((h) => headerText(h, removed))
                        .join(" · "),
                    ]
                  : null,
              ])}
              {output(exchange.body)}
              {exchange.notes.map((note, i) => (
                <Muted key={i}>{note}</Muted>
              ))}
            </>,
          )
        : answerSection(output(props.result))}
    </Card>
  );
}

function StatusLabel(props: { status: string }) {
  return (
    <span className="structured-tool-status" data-status={props.status}>
      {taskStatusLabel(props.status as BackgroundTaskStatus)}
    </span>
  );
}

function TaskRow(props: {
  task: TaskLine;
  showId: boolean;
  current?: BackgroundTask | undefined;
  historical?: boolean;
  log?: string | undefined;
  nowMs?: number | undefined;
}) {
  const { task } = props;
  const { t } = useT();
  const url = task.url && /^https?:\/\//.test(task.url) ? task.url : "";
  // A list records the states at the time of the call. A lookup can also
  // use the panel clock, even when the tool rounded its elapsed time differently.
  const current = props.current?.id === task.id ? props.current : undefined;
  const useCurrent =
    current &&
    (props.historical !== undefined ||
      (!current.running && current.status === task.status));
  const snapshot = transcriptTask(task, current);
  if (snapshot) {
    return (
      <>
        <ReadonlyTaskCard
          task={useCurrent ? current : snapshot}
          nowMs={props.nowMs}
          output={props.log}
          detail={useCurrent ? undefined : taskLineDetail(task.detail)}
          showId={props.showId}
        />
        {props.historical ? (
          <div className="scheduler-tool-row">
            <Muted>{t("structuredTool.atTimeOfResponse")}</Muted>
            <StatusLabel status={task.status} />
            {task.detail ? <Muted>{taskLineDetail(task.detail)}</Muted> : null}
          </div>
        ) : null}
        {url ? (
          <a href={url} target="_blank" rel="noopener noreferrer">
            {url}
          </a>
        ) : null}
        {task.note ? <Muted>{taskLineNote(task.note)}</Muted> : null}
      </>
    );
  }
  return (
    <div className="scheduler-tool-row">
      {props.showId ? (
        <span className="scheduler-tool-row-id">{task.id}</span>
      ) : null}
      {props.historical ? (
        <span className="scheduler-tool-muted">
          {t("structuredTool.atTimeOfResponse")}
        </span>
      ) : null}
      <StatusLabel status={task.status} />
      <span className="scheduler-tool-row-text">{task.label}</span>
      {url ? (
        <a href={url} target="_blank" rel="noopener noreferrer">
          {url}
        </a>
      ) : null}
      {task.detail ? (
        <span className="scheduler-tool-muted">{task.detail}</span>
      ) : null}
      {task.note ? (
        <span className="scheduler-tool-muted">{task.note}</span>
      ) : null}
      {output(props.log ?? "")}
    </div>
  );
}

function BackgroundCard(
  props: BodyProps & {
    name: string;
    args: ToolArgs;
    result: string;
    task?: BackgroundTask | undefined;
    nowMs?: number | undefined;
    tasks?: BackgroundTask[] | undefined;
  },
) {
  const { t } = useT();
  const summary = useContext(ToolSummary);
  const taskId = str(props.args.task_id);
  const view = backgroundView(props.name, props.result);
  const currentTask = props.task?.id === taskId ? props.task : undefined;
  const historical =
    view.kind === "task" &&
    currentTask &&
    view.task.id === currentTask.id &&
    view.task.status !== currentTask.status;
  const timeout =
    typeof props.args.timeout_seconds === "number" &&
    props.args.timeout_seconds > 0
      ? props.args.timeout_seconds
      : null;
  let body: ReactNode = null;
  switch (view.kind) {
    case "tasks":
      body =
        view.tasks.length === 0 ? (
          <Muted>{t("structuredTool.noTasks")}</Muted>
        ) : (
          <ul className="scheduler-tool-rows">
            {view.tasks.map((task, i) => (
              <li key={`${task.id}-${i}`}>
                <TaskRow
                  task={task}
                  current={props.tasks?.find(
                    (current) => current.id === task.id,
                  )}
                  showId
                />
              </li>
            ))}
          </ul>
        );
      break;
    case "task":
      body = (
        <>
          <TaskRow
            task={view.task}
            showId={!summary.includes(view.task.id)}
            current={currentTask}
            nowMs={props.nowMs}
            log={
              props.name === "background_stop" && !view.output
                ? undefined
                : view.output
            }
            historical={!!historical}
          />
          {view.waitedSeconds !== null ? (
            <Muted>
              {t(
                historical
                  ? "structuredTool.wasStillRunning"
                  : "structuredTool.stillRunning",
                {
                  seconds: view.waitedSeconds,
                },
              )}
            </Muted>
          ) : null}
          {view.earlierDropped ? (
            <Muted>{t("structuredTool.earlierDropped")}</Muted>
          ) : null}
        </>
      );
      break;
    case "reaped":
      body =
        view.tasks.length === 0 ? (
          <Muted>{t("structuredTool.noLeftovers")}</Muted>
        ) : (
          <ul className="scheduler-tool-rows">
            {view.tasks.map((task, i) => (
              <li className="scheduler-tool-row" key={`${task.id}-${i}`}>
                <span className="scheduler-tool-row-id">{task.id}</span>
                <span className="scheduler-tool-row-text">{task.label}</span>
                <span className="scheduler-tool-muted">pid {task.pid}</span>
              </li>
            ))}
          </ul>
        );
      break;
    case "raw":
      body = output(view.text);
      break;
    case "pending":
      break;
  }
  const timeoutField =
    timeout !== null
      ? fields([[t("structuredTool.timeout"), `${timeout}s`]])
      : null;
  if (
    view.kind === "task" ||
    (view.kind === "tasks" && view.tasks.length) ||
    (view.kind === "pending" && currentTask)
  ) {
    return (
      <div
        role="group"
        aria-label={t("messages.toolResultAriaLabel")}
        data-testid="structured-tool-card"
      >
        {view.kind === "pending" && currentTask ? (
          <ReadonlyTaskCard
            task={currentTask}
            nowMs={props.nowMs}
            showId={!summary.includes(taskId)}
          />
        ) : null}
        {body}
        {timeoutField}
      </div>
    );
  }
  return (
    <Card
      heading={taskId || toolDisplayName(props.name)}
      bodyRef={props.bodyRef}
      bodyClassName={props.bodyClassName}
    >
      {timeoutField}
      {body}
    </Card>
  );
}

function PreviewServerCard(
  props: BodyProps & {
    args: ToolArgs;
    result: string;
    tasks?: BackgroundTask[] | undefined;
  },
) {
  const { t } = useT();
  const view = previewServerView(props.result);
  const currentTask = view?.taskId
    ? props.tasks?.find((entry) => entry.id === view.taskId)
    : undefined;
  const task =
    currentTask ??
    (view?.taskId
      ? transcriptTask({
          id: view.taskId,
          label:
            (!view.reused && taskDescription(props.args.description)) ||
            view.directory,
          url: view.url,
          status: "running",
          detail: "",
          note: "",
        })
      : null);
  return (
    <Card
      heading={
        str(props.args.path) || view?.directory || t("structuredTool.workspace")
      }
      bodyRef={props.bodyRef}
      bodyClassName={props.bodyClassName}
    >
      {view ? (
        <>
          {task ? (
            <ReadonlyTaskCard
              task={task}
              detail={
                currentTask ? undefined : t("structuredTool.atTimeOfResponse")
              }
            />
          ) : null}
          <a
            className="structured-tool-link"
            href={view.url}
            target="_blank"
            rel="noopener noreferrer"
          >
            {view.url}
          </a>
          {fields([
            view.taskId
              ? [t("structuredTool.task"), <Mono>{view.taskId}</Mono>]
              : null,
            [
              t("structuredTool.stops"),
              view.stopsAfterSeconds !== null
                ? t("structuredTool.stopsAfter", {
                    seconds: view.stopsAfterSeconds,
                  })
                : t("structuredTool.stopsManually"),
            ],
          ])}
          {view.reused ? (
            <Muted>{t("structuredTool.alreadyRunning")}</Muted>
          ) : null}
        </>
      ) : (
        output(props.result)
      )}
    </Card>
  );
}

/** The frame canvas_show reports on its first line, which is fixed:
 *  "Canvas frame <id> of <file>: <path> (<size>), <reason>." */
export function canvasShowView(result: string): {
  frameId: string;
  file: string;
  path: string;
  size: string;
  reason: string;
} | null {
  const m =
    /^Canvas frame ([A-Za-z0-9_-]+) of (.+?\.canvas): (.+) \(([^)]*)\), (added|shown|updated)\./.exec(
      result.trim(),
    );
  if (!m) return null;
  return {
    frameId: m[1]!,
    file: m[2]!,
    path: m[3]!,
    size: m[4]!,
    reason: m[5]!,
  };
}

/** The .canvas file a canvas_show opened as the chat's canvas, when it did. */
export function canvasOpenedFile(result: string): string | null {
  const m = /^The canvas of this chat is now (.+?\.canvas): /.exec(
    result.trim().split("\n", 1)[0] ?? "",
  );
  return m ? m[1]! : null;
}

function CanvasShowCard(props: BodyProps & { args: ToolArgs; result: string }) {
  const { t } = useT();
  const view = canvasShowView(props.result);
  const opened = view ? null : canvasOpenedFile(props.result);
  const title = str(props.args.title);
  return (
    <Card
      heading={title || view?.path || opened || str(props.args.path)}
      bodyRef={props.bodyRef}
      bodyClassName={props.bodyClassName}
    >
      {opened ? (
        <>
          {fields([[t("canvas.card.file"), <Mono>{opened}</Mono>]])}
          <button
            type="button"
            className="structured-tool-action canvas-card-open"
            data-testid="canvas-card-open"
            onClick={() => openCanvas(opened)}
          >
            {t("canvas.card.open")}
          </button>
        </>
      ) : view ? (
        <>
          {fields([
            title ? [t("structuredTool.file"), <Mono>{view.path}</Mono>] : null,
            [t("canvas.card.file"), <Mono>{view.file}</Mono>],
            [t("structuredTool.size"), view.size],
          ])}
          <button
            type="button"
            className="structured-tool-action canvas-card-open"
            data-testid="canvas-card-open"
            onClick={() => openCanvas(view.file, view.frameId)}
          >
            {t("canvas.card.open")}
          </button>
        </>
      ) : (
        output(props.result)
      )}
    </Card>
  );
}

function DocsLink(props: { reference: string; children: ReactNode }) {
  const href = docsHrefFromCoddyLink(`coddy:${props.reference}`);
  return href ? (
    <a className="md-docs-link" href={href}>
      {props.children}
    </a>
  ) : (
    <>{props.children}</>
  );
}

function DocsSearchCard(props: BodyProps & { args: ToolArgs; result: string }) {
  const { t } = useT();
  const hits = parseDocsHits(props.result);
  return (
    <Card
      heading={str(props.args.query)}
      bodyRef={props.bodyRef}
      bodyClassName={props.bodyClassName}
    >
      {hits === null ? (
        output(props.result)
      ) : hits.length === 0 ? (
        <Muted>{t("structuredTool.noDocsHits")}</Muted>
      ) : (
        <ul className="scheduler-tool-rows">
          {hits.map((hit, i) => (
            <li className="structured-tool-hit" key={`${hit.ref}-${i}`}>
              <span className="scheduler-tool-row">
                <DocsLink reference={hit.ref}>{hit.title}</DocsLink>
                <span className="scheduler-tool-muted">{hit.ref}</span>
              </span>
              {hit.snippet ? (
                <span className="scheduler-tool-row-text">{hit.snippet}</span>
              ) : null}
            </li>
          ))}
        </ul>
      )}
    </Card>
  );
}

function DocsReadCard(props: BodyProps & { args: ToolArgs; result: string }) {
  const { t } = useT();
  const page = parseDocsPage(props.result);
  const contents = page ? null : docsContentsMarkdown(props.result);
  const requested = str(props.args.page);
  if (page) {
    return (
      <Card
        heading={page.title}
        bodyRef={props.bodyRef}
        bodyClassName={props.bodyClassName}
      >
        <div className="scheduler-tool-row">
          <DocsLink reference={page.ref}>{page.ref}</DocsLink>
          <span className="scheduler-tool-muted">
            {t("structuredTool.docsLines", {
              from: page.from,
              to: page.to,
              total: page.total,
            })}
          </span>
        </div>
        {documentNode(page.body)}
        {page.continuesAt !== null ? (
          <Muted>
            {t("structuredTool.docsContinues", { line: page.continuesAt })}
          </Muted>
        ) : null}
      </Card>
    );
  }
  return (
    <Card
      heading={requested || t("structuredTool.docsContents")}
      bodyRef={props.bodyRef}
      bodyClassName={props.bodyClassName}
    >
      {contents !== null ? documentNode(contents) : output(props.result)}
    </Card>
  );
}

function PlanCard(
  props: BodyProps & { name: string; args: ToolArgs; result: string },
) {
  const { t } = useT();
  const slug = str(props.args.slug);
  const body = { bodyRef: props.bodyRef, bodyClassName: props.bodyClassName };
  if (props.name === "plan_list") {
    const plans = props.result ? parsePlanList(props.result) : null;
    return (
      <Card heading={t("structuredTool.plans")} {...body}>
        {plans === null ? (
          output(props.result)
        ) : plans.length === 0 ? (
          <Muted>{t("structuredTool.noPlans")}</Muted>
        ) : (
          <ul className="scheduler-tool-rows">
            {plans.map((plan, i) => (
              <li className="scheduler-tool-row" key={`${plan.slug}-${i}`}>
                <span className="scheduler-tool-row-text">
                  {plan.name || plan.slug}
                </span>
                {plan.name ? (
                  <span className="scheduler-tool-muted">{plan.slug}</span>
                ) : null}
                {plan.overview ? (
                  <span className="scheduler-tool-row-text">
                    {plan.overview}
                  </span>
                ) : null}
                {plan.updatedAt ? (
                  <span className="scheduler-tool-muted">
                    {formatUtcForLocalDisplay(plan.updatedAt)}
                  </span>
                ) : null}
              </li>
            ))}
          </ul>
        )}
      </Card>
    );
  }
  if (props.name === "plan_write") {
    const plan = planFileView(str(props.args.content));
    return (
      <Card heading={plan.name || slug} {...body}>
        {fields([
          plan.name && slug
            ? [t("structuredTool.slug"), <Mono>{slug}</Mono>]
            : null,
          plan.overview ? [t("structuredTool.overview"), plan.overview] : null,
        ])}
        {/* What this write wrote: the plan card in the chat shows the latest
            version, the transcript keeps each one. */}
        {documentNode(plan.body)}
        {props.result ? <Muted>{props.result}</Muted> : null}
      </Card>
    );
  }
  const plan = planFileView(props.result);
  // A preview cut inside a long frontmatter has no closing delimiter yet: that is
  // YAML, not Markdown, until More brings the rest.
  if (
    /^\s*---/.test(props.result) &&
    !plan.name &&
    !plan.overview &&
    plan.body.startsWith("---")
  ) {
    return (
      <Card heading={slug} {...body}>
        {output(props.result)}
      </Card>
    );
  }
  return (
    <Card heading={slug} {...body}>
      {fields([
        plan.name ? [t("structuredTool.name"), plan.name] : null,
        plan.overview ? [t("structuredTool.overview"), plan.overview] : null,
      ])}
      {documentNode(plan.body)}
    </Card>
  );
}

function SessionFilingCard(
  props: BodyProps & { argsNode: ObjectNode; result: string },
) {
  const { t } = useT();
  const filing = sessionFilingView(props.result);
  const heading = t("structuredTool.sessionFiling");
  const body = { bodyRef: props.bodyRef, bodyClassName: props.bodyClassName };
  if (filing) {
    return (
      <Card heading={heading} {...body}>
        {fields([
          [t("structuredTool.title"), filing.title],
          filing.tags.length > 0
            ? [t("structuredTool.tags"), <Chips items={filing.tags} />]
            : null,
        ])}
        <Muted>
          {filing.changed.length > 0
            ? t("structuredTool.changed", { fields: filing.changed.join(", ") })
            : t("structuredTool.unchanged")}
        </Muted>
      </Card>
    );
  }
  return (
    <Card heading={heading} {...body}>
      {argumentFields(props.argsNode)}
      {resultNode(props.result)}
    </Card>
  );
}

function ConfigCard(
  props: BodyProps & {
    name: string;
    args: ToolArgs;
    argsNode: ObjectNode;
    result: string;
  },
) {
  const { t } = useT();
  // The result repeats what the call staged with secrets redacted, so once it is in
  // it replaces the arguments rather than sitting under them. A revert, a commit
  // or a rollback often addresses nothing: with no path to name, the bar says
  // what the call does rather than a bare "Configuration".
  const heading =
    str(props.args.path) ||
    (props.argsNode.entries.length > 0
      ? t("structuredTool.config")
      : toolDisplayName(props.name));
  return (
    <Card
      heading={heading}
      bodyRef={props.bodyRef}
      bodyClassName={props.bodyClassName}
    >
      {props.result.trim()
        ? resultNode(props.result, toolFieldLabel)
        : argumentFields(props.argsNode)}
    </Card>
  );
}

/**
 * A memory note: a `.md` file, or text with Markdown's own structure, is a
 * document; a `.txt` note stays the text it is, where `_` and `*` mean nothing.
 */
function noteNode(path: string, text: string): ReactNode {
  return /\.md$/i.test(path) || looksLikeMarkdown(text)
    ? documentNode(text)
    : output(text);
}

function MemoryCard(
  props: BodyProps & { name: string; args: ToolArgs; result: string },
) {
  const { t, tp } = useT();
  const body = { bodyRef: props.bodyRef, bodyClassName: props.bodyClassName };
  const path = str(props.args.path);
  switch (props.name) {
    case "coddy_memory_read":
      return (
        <Card heading={path} {...body}>
          {noteNode(path, props.result)}
        </Card>
      );
    case "coddy_memory_save": {
      const scope = str(props.args.scope);
      const relative = str(props.args.relative_path);
      return (
        <Card
          heading={relative ? `${scope}:${relative}` : str(props.args.title)}
          {...body}
        >
          {fields([
            relative && str(props.args.title)
              ? [t("structuredTool.title"), str(props.args.title)]
              : null,
            scope ? [t("structuredTool.memoryScope"), scope] : null,
          ])}
          {noteNode(relative, str(props.args.body))}
          {props.result ? <Muted>{props.result}</Muted> : null}
        </Card>
      );
    }
    case "coddy_memory_search": {
      const hits = props.result ? memoryHits(props.result) : null;
      return (
        <Card heading={str(props.args.query)} {...body}>
          {hits === null ? (
            output(props.result)
          ) : hits.length === 0 ? (
            <Muted>{t("structuredTool.noMemoryHits")}</Muted>
          ) : (
            <ul className="scheduler-tool-rows">
              {hits.map((hit, i) => (
                <li className="structured-tool-hit" key={`${hit.path}-${i}`}>
                  <span className="scheduler-tool-row">
                    <Mono>{hit.path}</Mono>
                    <span className="scheduler-tool-muted">
                      {t("structuredTool.score", { score: hit.score })}
                    </span>
                  </span>
                  {hit.snippet ? (
                    <span className="scheduler-tool-row-text">
                      {hit.snippet}
                    </span>
                  ) : null}
                </li>
              ))}
            </ul>
          )}
        </Card>
      );
    }
    case "coddy_memory_list": {
      const entries = props.result ? memoryEntries(props.result) : null;
      return (
        <Card heading={headingOrToolName(path, props.name)} {...body}>
          {entries === null ? (
            output(props.result)
          ) : entries.length === 0 ? (
            <Muted>{t("structuredTool.emptyDirectory")}</Muted>
          ) : (
            <ul className="scheduler-tool-rows">
              {entries.map((entry, i) => (
                <li className="scheduler-tool-row" key={`${entry.name}-${i}`}>
                  <Mono>{entry.name}</Mono>
                  <span className="scheduler-tool-muted">
                    {entry.kind === "dir"
                      ? t("structuredTool.kindDir")
                      : t("structuredTool.kindFile")}
                  </span>
                  {entry.size !== null ? (
                    <span className="scheduler-tool-muted">
                      {tp("structuredTool.bytes", entry.size)}
                    </span>
                  ) : null}
                </li>
              ))}
            </ul>
          )}
        </Card>
      );
    }
    default:
      return (
        <Card heading={headingOrToolName(path, props.name)} {...body}>
          {props.result ? <Muted>{props.result}</Muted> : null}
        </Card>
      );
  }
}

/** A small call described by its arguments, answered with a sentence. */
function ArgumentsCard(
  props: BodyProps & { heading: string; argsNode: ObjectNode; result: string },
) {
  return (
    <Card
      heading={props.heading}
      bodyRef={props.bodyRef}
      bodyClassName={props.bodyClassName}
    >
      {argumentFields(props.argsNode)}
      {props.result ? <Muted>{props.result}</Muted> : null}
    </Card>
  );
}

function McpCard(
  props: BodyProps & {
    server: string;
    tool: string;
    argsNode: ObjectNode;
    result: string;
  },
) {
  return (
    <Card
      heading={
        <>
          <span className="structured-tool-mcp-server">{props.server}</span>
          <span className="structured-tool-mcp-separator"> · </span>
          <span className="structured-tool-mcp-tool">{props.tool}</span>
        </>
      }
      bodyRef={props.bodyRef}
      bodyClassName={props.bodyClassName}
    >
      {objectFields(props.argsNode)}
      {answerSection(resultNode(props.result))}
    </Card>
  );
}

function ModelSwitchCard(
  props: BodyProps & { args: ToolArgs; result: string },
) {
  const { t } = useT();
  const view = modelSwitchView(props.args, props.result);
  return (
    <Card
      heading={t("structuredTool.modelChange")}
      bodyRef={props.bodyRef}
      bodyClassName={props.bodyClassName}
    >
      {fields([
        view.model
          ? [t("structuredTool.model"), <Mono>{view.model}</Mono>]
          : null,
        view.reasoning ? [t("structuredTool.reasoning"), view.reasoning] : null,
        [
          t("structuredTool.scope"),
          view.scope === "session"
            ? t("structuredTool.session")
            : t("structuredTool.turn"),
        ],
      ])}
      {!view.applied && props.result ? <Muted>{props.result}</Muted> : null}
    </Card>
  );
}

export const StructuredToolCard = memo(function StructuredToolCard(
  props: BodyProps & {
    name: string;
    argsText?: string | undefined;
    resultText: string;
    status: string;
    task?: BackgroundTask | undefined;
    nowMs?: number | undefined;
    tasks?: BackgroundTask[] | undefined;
  },
) {
  const { t } = useT();
  const args = parseToolArgs(props.argsText);
  if (!args || props.status === "failed" || props.status === "cancelled")
    return null;
  const name = props.name.toLowerCase();
  const result = props.resultText;
  const body = { bodyRef: props.bodyRef, bodyClassName: props.bodyClassName };
  const argsNode = argumentsNode(props.argsText);
  if (name === "git_tool")
    return (
      <Card
        heading={
          toolCallTargetText({ title: name, argsText: props.argsText }) ||
          toolDisplayName(name)
        }
        {...body}
      >
        {argumentFields(argsNode)}
        {output(result)}
      </Card>
    );
  if (name === "switch_model")
    return <ModelSwitchCard args={args} result={result} {...body} />;
  if (name === "http_request")
    return (
      <HttpCard args={args} argsNode={argsNode} result={result} {...body} />
    );
  if (name === "preview_server")
    return (
      <PreviewServerCard
        args={args}
        result={result}
        tasks={props.tasks}
        {...body}
      />
    );
  if (name === "canvas_show")
    return <CanvasShowCard args={args} result={result} {...body} />;
  if (name.startsWith("background_"))
    return (
      <BackgroundCard
        name={name}
        args={args}
        result={result}
        task={props.task}
        nowMs={props.nowMs}
        tasks={props.tasks}
        {...body}
      />
    );
  if (name === "coddy_docs_search")
    return <DocsSearchCard args={args} result={result} {...body} />;
  if (name === "coddy_docs_read")
    return <DocsReadCard args={args} result={result} {...body} />;
  if (name.startsWith("plan_"))
    return <PlanCard name={name} args={args} result={result} {...body} />;
  if (name === "session_describe")
    return <SessionFilingCard argsNode={argsNode} result={result} {...body} />;
  if (name.startsWith("config_"))
    return (
      <ConfigCard
        name={name}
        args={args}
        argsNode={argsNode}
        result={result}
        {...body}
      />
    );
  if (name.startsWith("coddy_memory_"))
    return <MemoryCard name={name} args={args} result={result} {...body} />;
  if (name === "keep_result") {
    // A pin of a grep result names its pattern, a pin of a page its file, a
    // command pin its reference: the heading is whichever the call carries,
    // never blank when there is no path at all.
    const headingKey = ["pattern", "path", "command_id"].find(
      (key) => str(args[key]) !== "",
    );
    return (
      <ArgumentsCard
        heading={
          headingKey ? str(args[headingKey]) : toolDisplayName("keep_result")
        }
        argsNode={headingKey ? withoutKey(argsNode, headingKey) : argsNode}
        result={result}
        {...body}
      />
    );
  }
  if (name === "compact_context")
    return (
      <ArgumentsCard
        heading={t("structuredTool.compaction")}
        argsNode={argsNode}
        result={result}
        {...body}
      />
    );
  if (isSwarmTool(name)) {
    return (
      <Card heading={toolDisplayName(name)} {...body}>
        <SwarmToolBody name={name} args={args} result={result} />
      </Card>
    );
  }
  const mcp = parseMcpToolName(props.name);
  if (mcp)
    return (
      <McpCard
        server={mcp.server}
        tool={mcp.tool}
        argsNode={argsNode}
        result={result}
        {...body}
      />
    );
  return null;
});
