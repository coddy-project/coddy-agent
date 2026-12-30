import { type ReactNode } from "react";
import { t } from "../i18n/i18n";
import { type JsonNode, type JsonEntry, parseJsonSource } from "./jsonSource";
import { toolFieldLabel, toolOperationLabel } from "./toolPreviewLabels";

// Only these tools return records defined by Coddy. A program's stdout, MCP
// payload or document may contain the same keys with entirely different meanings.
const recordTools = new Set([
  "git_branch_create",
  "git_branch_list",
  "worktree_open",
  "worktree_exit",
  "worktree_list",
  "session_search",
  "session_goal",
  "subagent_peers",
  "subagent_message",
  "subagent_steer",
  "clock.sleep",
  "clock.curr_time",
  "request_user_input_async",
  "send_message_to_user_async",
]);

export function toolRecord(name: string, text: string) {
  if (!recordTools.has(name)) return undefined;
  const node = parseJsonSource(text);
  return node?.kind === "object" || node?.kind === "array" ? node : undefined;
}

function renderValue(
  name: string,
  key: string,
  node: JsonNode,
  depth: number,
): ReactNode {
  if (node.kind === "string") {
    if (
      key === "status" &&
      name.startsWith("coddy_todo_") &&
      /^(pending|in_progress|completed|failed|cancelled)$/.test(node.value)
    ) {
      return t(
        `todo.status.${node.value === "in_progress" ? "inProgress" : node.value}`,
      );
    }
    if (key === "code")
      return <pre className="structured-tool-output">{node.value}</pre>;
    if (key === "op" || key === "action" || key === "base")
      return toolOperationLabel(name, node.value);
    if (node.value === "") return <code>""</code>;
    return <span className="structured-tool-text">{node.value}</span>;
  }
  if (node.kind === "literal") {
    if (node.source === "true") return t("toolPreview.yes");
    if (node.source === "false") return t("toolPreview.no");
    return <span className="structured-tool-mono">{node.source}</span>;
  }
  // Avoid deeply nested grids and unbounded DOM trees for large documents.
  if (
    depth >= 5 ||
    (node.kind === "array" ? node.items : node.entries).length > 100
  )
    return <pre className="structured-tool-output">{node.source}</pre>;
  if (node.kind === "object") return fields(name, node.entries, depth);
  if (!node.items.length)
    return (
      <span className="scheduler-tool-muted">{t("toolPreview.empty")}</span>
    );
  const scalar = node.items.every(
    (item) => item.kind === "literal" || item.kind === "string",
  );
  return (
    <ul
      className={
        scalar ? "tool-field-list tool-field-list--inline" : "tool-field-list"
      }
    >
      {node.items.map((item, index) => (
        <li key={index}>{renderValue(name, key, item, depth + 1)}</li>
      ))}
    </ul>
  );
}

function isGroup(value: JsonNode) {
  return (
    value.kind === "object" ||
    (value.kind === "array" &&
      value.items.some(
        (item) => item.kind === "object" || item.kind === "array",
      ))
  );
}

function fields(name: string, entries: JsonEntry[], depth: number) {
  if (!entries.length)
    return (
      <span className="scheduler-tool-muted">{t("toolPreview.empty")}</span>
    );
  return (
    <dl className="scheduler-tool-fields">
      {entries.map(({ key, value }, index) => (
        <div
          className={
            isGroup(value)
              ? "scheduler-tool-field tool-field-group"
              : "scheduler-tool-field"
          }
          key={index}
        >
          <dt>{toolFieldLabel(key)}</dt>
          <dd
            className={
              key === "discard_changes" && value.source === "true"
                ? "structured-tool-warning"
                : undefined
            }
          >
            {renderValue(name, key, value, depth + 1)}
          </dd>
        </div>
      ))}
    </dl>
  );
}

export function ToolPreviewFields({
  name,
  entries,
}: {
  name: string;
  entries: JsonEntry[];
}) {
  return <div className="tool-preview-fields">{fields(name, entries, 0)}</div>;
}

// A peer's text is untrusted. Keep it literal, and fall back to the full record
// rather than discarding a repeated field or data from a newer server.
function peerRow(node: JsonNode, inbox: boolean, index: number) {
  if (node.kind !== "object") return null;
  const fields = new Map(node.entries.map(({ key, value }) => [key, value]));
  if (fields.size !== node.entries.length) return null;
  function take(key: string) {
    const value = fields.get(key);
    if (value?.kind !== "string") return undefined;
    fields.delete(key);
    return value.value;
  }
  const id = take(inbox ? "from_id" : "session_id");
  const name = take(inbox ? "from_name" : "name");
  const status = !inbox && take("status");
  const text = take(inbox ? "text" : "task");
  const error = inbox && take("file_error");
  const files = inbox ? fields.get("files") : undefined;
  if (files?.kind === "array") fields.delete("files");
  if (!id || !name || fields.size) return null;
  return (
    <li className="peer-row" key={index}>
      <div className="peer-identity">
        <span className="bgtask-tag">{name}</span>
        <span className="structured-tool-mono">{id}</span>
        {status && (
          <span>
            {status === "running" ? t("tasks.status.running") : status}
          </span>
        )}
      </div>
      {text && <div className="structured-tool-text">{text}</div>}
      {files && renderValue("subagent_peers", "files", files, 1)}
      {error && <span className="structured-tool-warning">{error}</span>}
    </li>
  );
}

function peerInbox(node: JsonNode) {
  if (node.kind !== "object" || node.entries.length !== 2) return null;
  const peers = node.entries.find((e) => e.key === "peers")?.value;
  const messages = node.entries.find((e) => e.key === "messages")?.value;
  if (
    peers?.kind !== "array" ||
    messages?.kind !== "array" ||
    peers.items.length + messages.items.length > 100
  )
    return null;
  const people = peers.items.map((item, index) => peerRow(item, false, index));
  const inbox = messages.items.map((item, index) => peerRow(item, true, index));
  if (people.includes(null) || inbox.includes(null)) return null;
  return (
    <div className="peer-inbox">
      {people.length ? (
        <ul className="tool-field-list" aria-label={t("toolField.peers")}>
          {people}
        </ul>
      ) : (
        <span>{t("toolPreview.noPeers")}</span>
      )}
      {inbox.length ? (
        <div className="peer-messages">
          <strong>{t("toolField.messages")}</strong>
          <ul className="tool-field-list" aria-label={t("toolField.messages")}>
            {inbox}
          </ul>
        </div>
      ) : (
        <span>{t("toolPreview.noMessages")}</span>
      )}
    </div>
  );
}

export function ToolRecord({ name, node }: { name: string; node: JsonNode }) {
  const inbox = name === "subagent_peers" ? peerInbox(node) : null;
  return (
    <div className="tool-record">{inbox ?? renderValue(name, "", node, 0)}</div>
  );
}
