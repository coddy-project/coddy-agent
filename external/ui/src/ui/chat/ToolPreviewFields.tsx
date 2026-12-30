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

function fields(name: string, entries: JsonEntry[], depth: number) {
  if (!entries.length)
    return (
      <span className="scheduler-tool-muted">{t("toolPreview.empty")}</span>
    );
  return (
    <dl className="scheduler-tool-fields">
      {entries.map(({ key, value }, index) => (
        <div className="scheduler-tool-field" key={index}>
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

export function ToolRecord({ name, node }: { name: string; node: JsonNode }) {
  return <div className="tool-record">{renderValue(name, "", node, 0)}</div>;
}
