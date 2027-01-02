import type { ReactNode } from "react";
import { ToolRecord } from "../chat/ToolPreviewFields";
import type { ToolArgs } from "../chat/structuredToolDisplay";
import {
  swarmPreviewArguments,
  swarmPreviewResult,
} from "../chat/swarmToolPreview";
import { parseJsonSource } from "../chat/jsonSource";
import { t } from "../i18n/i18n";

function text(value: unknown) {
  return typeof value === "string" ? value : "";
}

function PeerList({
  label,
  children,
}: {
  label: string;
  children: ReactNode[];
}) {
  return children.length ? (
    <ul className="tool-field-list" aria-label={label}>
      {children}
    </ul>
  ) : (
    <span className="scheduler-tool-muted">{t("toolPreview.empty")}</span>
  );
}

function PeerRow({
  name,
  meta,
  children,
}: {
  name: string;
  meta?: ReactNode;
  children?: ReactNode;
}) {
  return (
    <li className="peer-row">
      <div className="peer-identity">
        <span className="bgtask-tag">{name}</span>
        {meta}
      </div>
      {children}
    </li>
  );
}

function nodeRow(node: ToolArgs, index: number) {
  return (
    <PeerRow
      key={index}
      name={text(node.node) || text(node.name)}
      meta={
        <>
          {node.kind === "relay" && <span>{t("swarm.state.relay")}</span>}
          {node.kind === "agent" && <span>{t("swarm.state.agent")}</span>}
          {typeof node.online === "boolean" && (
            <span>
              {t(node.online ? "toolField.online" : "swarm.state.offline")}
            </span>
          )}
        </>
      }
    />
  );
}

function DispatchRows({
  tasks,
  results,
}: {
  tasks: ToolArgs[];
  results: ToolArgs[] | undefined;
}) {
  // Replies follow submission order. A batch can address one node more than once.
  return (
    <PeerList label={t(results ? "toolField.results" : "toolField.tasks")}>
      {Array.from(
        { length: Math.max(tasks.length, results?.length ?? 0) },
        (_, index) => {
          const task = tasks[index];
          const row = results?.[index];
          const node =
            text(row?.node) || text(task?.node) || t("toolField.relay");
          const session = text(row?.session_id) || text(task?.session_id);
          const taskID = text(row?.task_id);
          const response = text(row?.text);
          const error = text(row?.error);
          return (
            <PeerRow
              key={index}
              name={node}
              meta={
                <>
                  {typeof task?.timeout_seconds === "number" && (
                    <span>
                      {t("structuredTool.timeout")} {task.timeout_seconds}s
                    </span>
                  )}
                  {session && (
                    <span className="structured-tool-mono">{session}</span>
                  )}
                  {taskID && (
                    <span className="structured-tool-mono">
                      {t("toolField.task_id")} {taskID}
                    </span>
                  )}
                  {typeof row?.notify_on_finish === "boolean" && (
                    <span>
                      {t("toolField.notify_on_finish")}{" "}
                      {t(
                        row.notify_on_finish
                          ? "toolPreview.yes"
                          : "toolPreview.no",
                      )}
                    </span>
                  )}
                </>
              }
            >
              {response && (
                <div className="structured-tool-text">{response}</div>
              )}
              {error && (
                <span className="structured-tool-warning">
                  {t("toolField.error")}: {error}
                </span>
              )}
            </PeerRow>
          );
        },
      )}
    </PeerList>
  );
}

export function SwarmToolBody({
  name,
  args,
  result,
}: {
  name: string;
  args: ToolArgs;
  result: string;
}) {
  const { tasks, ...meta } = swarmPreviewArguments(name, args);
  const answer = swarmPreviewResult(name, result, args);
  if (answer && "sent" in answer) meta.sent = answer.sent;
  if (answer && "can_target_relay" in answer)
    meta.can_target_relay = answer.can_target_relay;
  const header = parseJsonSource(JSON.stringify(meta));
  return (
    <div className="tool-record peer-inbox">
      {header?.kind === "object" && header.entries.length > 0 && (
        <ToolRecord name={name} node={header} />
      )}
      {name === "swarm_dispatch" && (
        <DispatchRows
          tasks={Array.isArray(tasks) ? tasks : []}
          results={answer?.results}
        />
      )}
      {answer?.nodes && (
        <>
          <strong>{t("toolField.nodes")}</strong>
          <PeerList label={t("toolField.nodes")}>
            {answer.nodes.map(nodeRow)}
          </PeerList>
          {answer.warnings?.map((warning, index) => (
            <span className="structured-tool-warning" key={index}>
              {warning}
            </span>
          ))}
        </>
      )}
      {answer?.joins && (
        <>
          <strong>{t("toolField.joins")}</strong>
          <PeerList label={t("toolField.joins")}>
            {answer.joins.map((join, index) => (
              <PeerRow
                key={index}
                name={text(join.relay) || text(join.join)}
                meta={
                  <>
                    {text(join.relay) && (
                      <span className="structured-tool-mono">
                        {text(join.join)}
                      </span>
                    )}
                    {join.truncated === true && (
                      <span className="structured-tool-warning">
                        {t("toolField.truncated")}
                      </span>
                    )}
                  </>
                }
              >
                <PeerList label={t("toolField.nodes")}>
                  {(join.peers ?? []).map(nodeRow)}
                </PeerList>
              </PeerRow>
            ))}
          </PeerList>
        </>
      )}
      {answer?.messages && (
        <>
          <strong>{t("toolField.messages")}</strong>
          {answer.untrusted === true && <span>{t("toolField.untrusted")}</span>}
          {answer.messages.length ? (
            <PeerList label={t("toolField.messages")}>
              {answer.messages.map((message, index) => (
                <PeerRow key={index} name={text(message.from)}>
                  <div className="structured-tool-text">
                    {text(message.message)}
                  </div>
                </PeerRow>
              ))}
            </PeerList>
          ) : (
            <span>{t("toolPreview.noMessages")}</span>
          )}
        </>
      )}
      {!answer && result && (
        <span className="structured-tool-warning">
          {t("toolField.truncated")}
        </span>
      )}
    </div>
  );
}
