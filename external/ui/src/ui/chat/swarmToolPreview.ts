import { parseJsonSource } from "./jsonSource";
import { parseToolArgs, type ToolArgs } from "./structuredToolDisplay";

export const swarmToolNames = [
  "swarm_dispatch",
  "swarm_inbox",
  "swarm_message",
  "swarm_nodes",
  "swarm_peers",
] as const;

export function isSwarmTool(name: string): boolean {
  return swarmToolNames.some((tool) => tool === name);
}

function fields(record: ToolArgs, ...keys: string[]): ToolArgs {
  const out: ToolArgs = {};
  for (const key of keys) {
    const value = record[key];
    if (typeof value === "string") {
      out[key] = value.length > 240 ? value.slice(0, 240) + "…" : value;
    } else if (typeof value === "boolean") {
      out[key] = value;
    }
  }
  return out;
}

function rows<T>(value: unknown, select: (row: ToolArgs, index: number) => T) {
  if (!Array.isArray(value)) return undefined;
  return value
    .filter(
      (row): row is ToolArgs =>
        !!row && typeof row === "object" && !Array.isArray(row),
    )
    .map(select);
}

function dispatchFields(record: ToolArgs, keys: string[], approval: boolean) {
  const out: ToolArgs = {};
  for (const [key, value] of Object.entries(record)) {
    const field = key.toLowerCase();
    if (!keys.includes(field)) continue;
    if (typeof value === "string") {
      out[key] =
        approval || value.length <= 240 ? value : value.slice(0, 240) + "…";
    } else if (typeof value === "boolean" || typeof value === "number") {
      out[key] = value;
    }
  }
  return out;
}

/** Approval shows exactly what will be sent; transcript summaries stay compact. */
export function swarmPreviewArguments(
  name: string,
  args: ToolArgs,
  approval = false,
) {
  if (name === "swarm_dispatch") {
    const result = dispatchFields(
      args,
      ["relay", "join", "background", "notify_on_finish"],
      approval,
    );
    for (const [key, value] of Object.entries(args)) {
      if (key.toLowerCase() !== "tasks") continue;
      result[key] = rows(value, (task) =>
        dispatchFields(
          task,
          [
            "node",
            "session_id",
            "timeout_seconds",
            ...(approval ? ["prompt", "code"] : []),
          ],
          approval,
        ),
      );
    }
    return result;
  }
  if (name === "swarm_message") {
    return {
      ...fields(args, "relay", "to", "message"),
      ...(approval && typeof args.message === "string"
        ? { message: args.message }
        : {}),
    };
  }
  return fields(args, "relay");
}

type SwarmResult = {
  nodes?: ToolArgs[] | undefined;
  results?: ToolArgs[] | undefined;
  warnings?: string[] | undefined;
  joins?: (ToolArgs & { peers: ToolArgs[] | undefined })[] | undefined;
  messages?: ToolArgs[] | undefined;
  can_target_relay?: unknown;
  sent?: unknown;
  untrusted?: unknown;
};

export function swarmPreviewResult(
  name: string,
  text: string,
  args: ToolArgs,
): SwarmResult | undefined {
  const result = parseToolArgs(text);
  if (!result) return undefined;
  switch (name) {
    case "swarm_nodes":
      return {
        ...fields(result, "can_target_relay"),
        nodes: rows(result.nodes, (node) =>
          fields(node, "node", "kind", "online"),
        ),
        warnings: Array.isArray(result.warnings)
          ? result.warnings
              .filter(
                (warning): warning is string => typeof warning === "string",
              )
              .map((warning) => warning.slice(0, 240))
          : undefined,
      };
    case "swarm_dispatch":
      return {
        results: rows(result.results, (row, index) => {
          // A script returns a JSON value, but an agent's quoted reply is literal prose.
          const task = Array.isArray(args.tasks)
            ? args.tasks[index]
            : undefined;
          if (
            typeof task?.code === "string" &&
            typeof row.text === "string" &&
            row.text.startsWith('"')
          ) {
            const value = parseJsonSource(row.text);
            if (value?.kind === "string") row = { ...row, text: value.value };
          }
          return fields(
            row,
            "node",
            "session_id",
            "task_id",
            "notify_on_finish",
            "text",
            "error",
          );
        }),
      };
    case "swarm_peers":
      return {
        joins: rows(result.joins, (join) => ({
          ...fields(join, "join", "relay", "truncated"),
          peers: rows(join.peers, (peer) => fields(peer, "name", "kind")),
        })),
      };
    case "swarm_message":
      return fields(result, "sent");
    case "swarm_inbox":
      return {
        ...fields(result, "untrusted"),
        messages: rows(result.messages, (message) =>
          fields(message, "from", "message"),
        ),
      };
    default:
      return undefined;
  }
}

export function swarmPreviewEntries(record: ToolArgs) {
  const source = JSON.stringify(record);
  const node = parseJsonSource(source);
  return { source, entries: node?.kind === "object" ? node.entries : [] };
}
