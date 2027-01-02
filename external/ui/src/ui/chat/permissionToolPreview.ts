import { readsADirectory } from "../messages/toolDisplayName";
import {
  flattenDiffLines,
  parseDiffPatch,
  type ParsedDiffLine,
} from "../messages/parseDiff";
import { buildTodoToolPreview, type TodoPlanEntry } from "./todoToolPreview";
import { permissionPromptDetail } from "./permissionPromptDisplay";
import type { CoddyPermissionPayload } from "./permissionTypes";
import { permissionBodyText } from "./permissionTypes";
import { parseLoadSkillName } from "./loadSkillDisplay";
import { parseMcpToolName, toolDisplayName } from "../messages/toolDisplayName";
import { hasTranslation, t, tp } from "../i18n/i18n";
import { parseJsonSource, type JsonEntry } from "./jsonSource";
import { toolOperationLabel } from "./toolPreviewLabels";
import { httpUrl, maskHttpQuery } from "./structuredToolDisplay";
import {
  isSwarmTool,
  swarmPreviewArguments,
  swarmPreviewEntries,
} from "./swarmToolPreview";

export type PermissionToolCallContext = {
  title?: string | undefined;
  kind?: string | undefined;
  argsText?: string | undefined;
  /** Final todo state captured when this tool call completed. */
  todoPlan?: TodoPlanEntry[] | undefined;
};

type PermissionPreviewBase = {
  toolName: string;
  title: string;
  header: string;
  meta: string[];
  copyText: string;
  line?: number;
  note?: string;
};

export type PermissionToolPreview =
  | (PermissionPreviewBase & { kind: "code"; text: string })
  | (PermissionPreviewBase & { kind: "shell"; text: string })
  | (PermissionPreviewBase & { kind: "fields"; entries: JsonEntry[] })
  | (PermissionPreviewBase & { kind: "http"; source: string })
  | (PermissionPreviewBase & { kind: "action" })
  | (PermissionPreviewBase & { kind: "path" })
  | (PermissionPreviewBase & {
      kind: "move";
      sourcePath: string;
      destinationPath: string;
    })
  | (PermissionPreviewBase & {
      kind: "diff";
      lines: ParsedDiffLine[];
      hunkHeaders: Array<{ at: number; text: string }>;
    })
  | (PermissionPreviewBase & {
      kind: "todo";
      variant: "item" | "plan";
      entries: TodoPlanEntry[];
    })
  | (PermissionPreviewBase & { kind: "plan_exit" });

function normalizedToolName(value: string | undefined): string {
  return (value || "").replace(/^run:\s*/i, "").trim();
}

/** Concrete Coddy tool id, preferring the matching transcript call over its generic ACP kind. */
export function permissionPromptToolName(
  payload: CoddyPermissionPayload,
  context?: PermissionToolCallContext | undefined,
): string {
  return (
    normalizedToolName(context?.title) ||
    normalizedToolName(payload.toolCall.title) ||
    normalizedToolName(context?.kind) ||
    normalizedToolName(payload.toolCall.kind) ||
    t("messages.toolDefaultName")
  );
}

function parseArgsText(text: string): Record<string, unknown> | null {
  const raw = text.trim();
  if (!raw) return null;
  const match = /^Arguments:\s*(\{[\s\S]*\})\s*$/i.exec(raw);
  const candidate = match?.[1] || raw;
  if (!candidate.startsWith("{")) return null;
  try {
    const parsed = JSON.parse(candidate) as unknown;
    return parsed && typeof parsed === "object" && !Array.isArray(parsed)
      ? (parsed as Record<string, unknown>)
      : null;
  } catch {
    return null;
  }
}

function stringArg(args: Record<string, unknown>, ...names: string[]): string {
  for (const name of names) {
    const value = args[name];
    if (typeof value === "string") return value;
  }
  return "";
}

/** Longest argument value that still reads as a label on a row rather than as a body. */
const MAX_LABEL_ARG_CHARS = 120;

/**
 * The first argument of a call that reads as a label: a non-empty single-line string
 * short enough for the row. Arguments are taken in the order the model wrote them, so
 * the leading one wins, which is where a tool puts what it acts on.
 */
function firstLabelArg(args: Record<string, unknown>): string {
  for (const value of Object.values(args)) {
    if (typeof value !== "string" || /[\r\n]/.test(value)) continue;
    const label = value.trim();
    if (label !== "" && label.length <= MAX_LABEL_ARG_CHARS) return label;
  }
  return "";
}

/** A repeated string argument, e.g. the uci commands `config_set` stages. */
function stringListArg(args: Record<string, unknown>, name: string): string[] {
  const value = args[name];
  if (!Array.isArray(value)) return [];
  return value
    .filter((item): item is string => typeof item === "string")
    .map((item) => item.trim())
    .filter((item) => item !== "");
}

function boolArg(
  args: Record<string, unknown>,
  name: string,
  fallback: boolean,
): boolean {
  return typeof args[name] === "boolean" ? args[name] : fallback;
}

function numberArg(
  args: Record<string, unknown>,
  name: string,
  fallback: number,
): number {
  const value = args[name];
  return typeof value === "number" && Number.isFinite(value) ? value : fallback;
}

/**
 * The one argument that identifies what a call acts on: the path it reads, the command it
 * runs, the pattern it searches for. Returns "" when the call takes no meaningful target
 * or its arguments have not streamed in yet. Used by the live status line (liveStatus.ts)
 * to render "Reading src/app.ts" rather than a bare verb.
 */
export function toolCallTargetText(context: PermissionToolCallContext): string {
  const toolName = (
    normalizedToolName(context.title) ||
    normalizedToolName(context.kind) ||
    ""
  ).toLowerCase();
  const args = parseArgsText(context.argsText || "");
  if (!args) {
    return "";
  }
  // Every scheduler tool acts on, or reads, one job.
  if (toolName.startsWith("coddy_scheduler_")) {
    return stringArg(args, "job_id");
  }
  switch (toolName) {
    case "run_command":
    case "ssh_run_command":
      return stringArg(args, "command");
    case "grep":
    case "glob":
      return stringArg(args, "pattern");
    case "websearch":
    case "coddy_docs_search":
      return stringArg(args, "query");
    case "coddy_docs_read":
      // A page of the documentation built into the binary, with its section.
      return stringArg(args, "page");
    case "http_request": {
      // The method is half of what a request does; the url alone reads like a fetch.
      const method = stringArg(args, "method").toUpperCase();
      const url = httpUrl(args);
      return method && url ? method + " " + url : url;
    }
    case "mv":
      return stringArg(args, "src");
    case "worktree_open":
      return stringArg(args, "branch") || stringArg(args, "path");
    case "git_tool": {
      const action = toolOperationLabel(toolName, stringArg(args, "action"));
      const target =
        stringArg(args, "branch", "revision") ||
        stringListArg(args, "paths").join(", ");
      return [action, target].filter(Boolean).join(" · ");
    }
    case "git_branch_create":
    case "worktree_create":
      // The tool's name before worktree_open, in a transcript from then.
      return stringArg(args, "branch");
    case "worktree_exit": {
      // Going back is the call; removing the worktree on the way, and its
      // uncommitted work with it, is what an approval has to see.
      if (stringArg(args, "action").trim() !== "remove") return "";
      return boolArg(args, "discard_changes", false)
        ? t("toolPreview.removeDiscard")
        : t("toolPreview.remove");
    }
    case "browser":
    case "computer_use":
    case "session_goal":
      return toolOperationLabel(toolName, stringArg(args, "action"));
    case "session_search":
      return stringArg(args, "query");
    case "background_wait":
    case "background_output":
    case "background_stop":
      return stringArg(args, "task_id");
    case "subagent_message":
    case "subagent_steer":
      return stringArg(args, "session_id");
    case "canvas_edit":
    case "canvas_inspect":
      return stringArg(args, "file", "frame");
    case "keep_result":
      return stringArg(args, "path", "pattern", "command_id");
    case "preview_unpublish":
      return stringArg(args, "name", "id");
    case "spawn_agent":
      return stringArg(args, "agent");
    case "load_skill":
      // Same spelling as the preview header: no leading slash, however it was called.
      return parseLoadSkillName(context.argsText);
    case "question":
      return "";
    case "session_describe":
      // The new name, when the call carries one; filing that only moves tags
      // has no target worth a row's width.
      return stringArg(args, "title");
    case "config_set":
      // Staged uci commands are what the call is about, the way a command is for
      // run_command. One row, so they read as a list rather than as lines.
      return stringListArg(args, "commands").join(", ");
    default: {
      // read / write / edit / apply_patch / mkdir / touch / rm / rmdir / print_tree /
      // plan_* take a path; webfetch takes a url; config_get and config_revert take a
      // dotted config key.
      const known = stringArg(
        args,
        "path",
        "filePath",
        "file_path",
        "url",
        "name",
      );
      if (known || !parseMcpToolName(toolName)) return known;
      // An MCP server names its own arguments, so a call taking none of the above
      // would show nothing at all beside a label that cannot say what it does. The
      // first argument that reads as a label is what such a call is about. Only for
      // those: a Coddy tool landing here keeps naming the argument it is documented
      // to take, so a write without its path never shows the file body instead.
      return firstLabelArg(args);
    }
  }
}

/**
 * The lines a file read takes, spelled the way a mention writes a range: ":120-180"
 * for a 1-based inclusive window (`read` takes a 1-based `offset` and a line count
 * `limit`), ":1-40" for a limit alone, ":120-" for an offset that reads to the end
 * of the file. Returns "" for a read of the whole file, of a directory, and for
 * every other tool:
 * an offset of `coddy_docs_read` or `keep_result` is not a line of the path the
 * row names. Kept apart from `toolCallTargetText`, which stays the path alone for
 * the live status line and for `relativeToolTarget`.
 */
export function toolCallTargetRange(
  context: PermissionToolCallContext,
): string {
  const toolName = (
    normalizedToolName(context.title) ||
    normalizedToolName(context.kind) ||
    ""
  ).toLowerCase();
  // A listing has no lines: the tool ignores offset and limit on a directory,
  // and the row calls it one on the same evidence (toolDisplayName).
  if (toolName !== "read" || readsADirectory(context.argsText)) return "";
  const args = parseArgsText(context.argsText || "");
  if (!args) return "";
  // Only a whole number is a line: the tool refuses a call that passes
  // anything else, so such a call names no range at all.
  const lineArg = (name: string): number | null => {
    const value = args[name];
    if (value === undefined || value === null) return 0;
    return typeof value === "number" && Number.isInteger(value) ? value : null;
  };
  const offset = lineArg("offset");
  const limit = lineArg("limit");
  if (offset === null || limit === null) return "";
  // An offset below 1 reads from the first line, as the tool does.
  const start = Math.max(1, offset);
  if (limit > 0) return `:${start}-${start + limit - 1}`;
  return start > 1 ? `:${start}-` : "";
}

/** Argument names whose value is a filesystem path rather than a url or a name. */
const PATH_ARGS = ["path", "filePath", "file_path", "src"];

/**
 * Whether the target of this call is a filesystem path, so a row may spell it
 * relative to the session's directory (see `relativeToolTarget`). A command, a
 * search pattern, a url, a skill or an agent name is not one, and rewriting it
 * against a directory would say something the call never meant.
 */
export function toolCallTargetIsPath(
  context: PermissionToolCallContext,
): boolean {
  const toolName = (
    normalizedToolName(context.title) ||
    normalizedToolName(context.kind) ||
    ""
  ).toLowerCase();
  switch (toolName) {
    case "run_command":
    case "ssh_run_command":
    case "grep":
    case "glob":
    case "websearch":
    case "webfetch":
    case "http_request":
    case "browser":
    case "computer_use":
    case "session_goal":
    case "coddy_docs_search":
    case "coddy_docs_read":
    case "spawn_agent":
    case "load_skill":
    case "question":
    case "session_describe":
    case "config_get":
    case "config_set":
    case "config_revert":
      // A dotted config key looks like nothing on disk; respelling it against the
      // session directory would say something the call never meant.
      return false;
    default: {
      const args = parseArgsText(context.argsText || "");
      return !!args && stringArg(args, ...PATH_ARGS) !== "";
    }
  }
}

function questionForTool(
  toolName: string,
  args: Record<string, unknown>,
): string {
  switch (toolName.toLowerCase()) {
    case "run_command":
    case "ssh_run_command":
      return t("permission.question.runCommand");
    case "write":
    case "write_file":
      return t("permission.question.writeFile");
    case "edit":
      return t("permission.question.editFile");
    case "apply_patch":
      return t("permission.question.applyPatch");
    case "mkdir":
      return t("permission.question.createDirectory");
    case "touch":
      return t("permission.question.createOrUpdateFile");
    case "mv":
      return t("permission.question.movePath");
    case "rm":
      return boolArg(args, "recursive", false)
        ? t("permission.question.removeDirectoryTree")
        : t("permission.question.removePath");
    case "rmdir":
      return t("permission.question.removeEmptyDirectory");
    case "http_request":
      return t("permission.question.httpRequest");
    default:
      return t("permission.question.allowAction");
  }
}

function editDiffLines(oldString: string, newString: string): ParsedDiffLine[] {
  const oldLines = oldString === "" ? [] : oldString.split(/\r?\n/);
  const newLines = newString === "" ? [] : newString.split(/\r?\n/);
  let prefix = 0;
  while (
    prefix < oldLines.length &&
    prefix < newLines.length &&
    oldLines[prefix] === newLines[prefix]
  ) {
    prefix++;
  }
  let suffix = 0;
  while (
    suffix < oldLines.length - prefix &&
    suffix < newLines.length - prefix &&
    oldLines[oldLines.length - 1 - suffix] ===
      newLines[newLines.length - 1 - suffix]
  ) {
    suffix++;
  }

  const contextBefore = Math.min(prefix, 2);
  const contextAfter = Math.min(suffix, 2);
  const rows: ParsedDiffLine[] = [];
  for (let i = prefix - contextBefore; i < prefix; i++) {
    rows.push({
      kind: "ctx",
      oldNo: i + 1,
      newNo: i + 1,
      content: oldLines[i] || "",
    });
  }
  for (let i = prefix; i < oldLines.length - suffix; i++) {
    rows.push({
      kind: "del",
      oldNo: i + 1,
      newNo: null,
      content: oldLines[i] || "",
    });
  }
  for (let i = prefix; i < newLines.length - suffix; i++) {
    rows.push({
      kind: "add",
      oldNo: null,
      newNo: i + 1,
      content: newLines[i] || "",
    });
  }
  for (let offset = contextAfter; offset > 0; offset--) {
    const oldIndex = oldLines.length - offset;
    const newIndex = newLines.length - offset;
    rows.push({
      kind: "ctx",
      oldNo: oldIndex + 1,
      newNo: newIndex + 1,
      content: oldLines[oldIndex] || "",
    });
  }
  return rows;
}

function diffMeta(lines: ParsedDiffLine[]): string[] {
  const additions = lines.filter((line) => line.kind === "add").length;
  const deletions = lines.filter((line) => line.kind === "del").length;
  return ["+" + additions, "−" + deletions];
}

/**
 * Render-ready diff body for a unified patch.
 *
 * Shared by the apply_patch permission preview and the session changes viewer so
 * both count and lay out a diff the same way; the viewer overrides toolName and
 * title, which only affect the permission question and the aria-label.
 */
export function diffPreviewFromPatch(
  patch: string,
  path: string,
): PermissionToolPreview {
  const parsed = parseDiffPatch(patch, path);
  const lines = flattenDiffLines(parsed);
  let at = 0;
  const hunkHeaders = parsed.hunks.map((hunk) => {
    const row = { at, text: hunk.header };
    at += hunk.lines.length;
    return row;
  });
  return {
    toolName: "apply_patch",
    title: "",
    header: parsed.filePath || path,
    meta: diffMeta(lines),
    copyText: patch,
    kind: "diff",
    lines,
    hunkHeaders,
  };
}

/**
 * Whether a preview body carries nothing but an empty argument object. Decided on the
 * parsed value, so `{ }` and a pretty-printed `{\n}` count as empty too, while text that
 * does not parse - a truncated history preview, an ACP rationale - stays a body worth
 * showing rather than being mistaken for a call without arguments.
 */
function isEmptyArgsText(text: string): boolean {
  const raw = text.trim();
  if (raw === "") return true;
  const parsed = parseArgsText(raw);
  return parsed !== null && Object.keys(parsed).length === 0;
}

/** Tool-specific, render-ready preview shared by permission gates and transcript foldouts. */
export function buildToolCallPreview(
  context: PermissionToolCallContext,
  fallback = "",
): PermissionToolPreview {
  const toolName =
    normalizedToolName(context.title) ||
    normalizedToolName(context.kind) ||
    t("messages.toolDefaultName");
  const normalized = toolName.toLowerCase();
  const args = parseArgsText(context.argsText || "") || {};
  const title = questionForTool(normalized, args);
  if (isSwarmTool(normalized)) {
    const { entries, source } = swarmPreviewEntries(
      swarmPreviewArguments(normalized, args),
    );
    const base = {
      toolName,
      title,
      header: toolDisplayName(toolName),
      meta: [],
      copyText: entries.length ? source : "",
    };
    return entries.length
      ? { ...base, kind: "fields", entries }
      : { ...base, kind: "action" };
  }
  const todoPreview = buildTodoToolPreview({
    toolName,
    argsText: context.argsText,
    planSnapshot: context.todoPlan,
  });
  if (todoPreview) {
    return {
      toolName,
      title,
      header: todoPreview.header,
      meta: todoPreview.meta,
      copyText: "",
      kind: "todo",
      variant: todoPreview.variant,
      entries: todoPreview.entries,
    };
  }

  if (normalized === "plan_exit") {
    return {
      toolName,
      title,
      header: t("planExit.preview.header"),
      meta: [],
      copyText: "",
      kind: "plan_exit",
    };
  }

  if (normalized === "run_command" || normalized === "ssh_run_command") {
    const command = stringArg(args, "command") || fallback;
    const host = stringArg(args, "host");
    const port = numberArg(args, "port", 0);
    const cwd = stringArg(args, "cwd");
    const background = boolArg(args, "background", false);
    const timeout = numberArg(args, "timeout_seconds", background ? 0 : 30);
    const expected = numberArg(args, "expected_seconds", 0);
    const meta = [];
    if (cwd) meta.push(t("toolPreview.cwd", { path: cwd }));
    if (background) meta.push(t("toolPreview.background"));
    if (background && expected)
      meta.push(t("toolPreview.expected", { seconds: expected }));
    if (timeout) meta.push(t("permission.meta.timeout", { seconds: timeout }));
    return {
      toolName,
      title,
      header:
        normalized === "ssh_run_command"
          ? host
            ? t("toolPreview.ssh", { host: port ? `${host}:${port}` : host })
            : t("permission.header.sshShell")
          : t("permission.header.shell"),
      meta,
      copyText: command,
      kind: "shell",
      text: command,
    };
  }

  if (normalized === "load_skill") {
    // The skill is what the call is about, and the transcript row already names it next
    // to the label; a `{"name": "..."}` code block would only repeat it.
    const skill = parseLoadSkillName(context.argsText);
    return {
      toolName,
      title,
      header: skill,
      meta: [],
      copyText: skill,
      kind: "path",
    };
  }

  if (normalized === "websearch" || normalized === "webfetch") {
    // The query and the url are the whole of the call; a `{"query": "..."}` block
    // beside a row that already shows it is punctuation, not information.
    const subject = stringArg(args, "query", "url");
    const meta: string[] = [];
    if (normalized === "websearch") {
      // Every parameter the search ran with, defaults included, so the header
      // says what was asked for without opening the arguments: the tool starts
      // at page 1 and returns 15 rows, never more than 25.
      const page = Math.max(1, numberArg(args, "page", 1));
      meta.push(t("permission.meta.page", { page }));
      const requested = numberArg(args, "max_results", 0);
      const maxResults = requested > 0 ? Math.min(requested, 25) : 15;
      meta.push(t("permission.meta.maxResults", { count: maxResults }));
      const site = stringArg(args, "site");
      if (site) meta.push(t("permission.meta.site", { site }));
    } else {
      const count = numberArg(args, "max_chars", 0);
      const seconds = numberArg(args, "timeout_seconds", 0);
      if (count) meta.push(t("toolPreview.maxChars", { count }));
      if (seconds) meta.push(t("permission.meta.timeout", { seconds }));
    }
    return {
      toolName,
      title,
      header: subject,
      meta,
      copyText: subject,
      kind: "path",
    };
  }

  if (
    (normalized === "config_get" || normalized === "config_revert") &&
    stringArg(args, "path")
  ) {
    // The dotted key is the whole of the call and the row already names it, so a
    // `{"path": "..."}` block would only repeat it - same reasoning as load_skill.
    const key = stringArg(args, "path");
    return {
      toolName,
      title,
      header: key,
      meta: [],
      copyText: key,
      kind: "path",
    };
  }

  if (normalized === "config_set") {
    // Staged edits are uci command lines. Read as lines they are a command block
    // like a shell call; read as a JSON array of strings they are punctuation.
    const commands = stringListArg(args, "commands");
    const text = commands.join("\n");
    return {
      toolName,
      title,
      header: "",
      meta: [],
      copyText: text,
      kind: "code",
      text,
    };
  }

  if (normalized === "apply_patch") {
    const path = stringArg(args, "path", "filePath");
    const patch = stringArg(args, "patch", "diff");
    return { ...diffPreviewFromPatch(patch, path), toolName, title };
  }

  if (normalized === "edit") {
    const path = stringArg(args, "path");
    const oldString = stringArg(args, "oldString");
    const newString = stringArg(args, "newString");
    const lines = editDiffLines(oldString, newString);
    const meta = diffMeta(lines);
    if (boolArg(args, "replaceAll", false)) {
      meta.push(t("permission.meta.replaceAll"));
    }
    return {
      toolName,
      title,
      header: path,
      meta,
      copyText: newString,
      kind: "diff",
      lines,
      hunkHeaders: [],
    };
  }

  if (normalized === "write" || normalized === "write_file") {
    const path = stringArg(args, "path", "filePath");
    const content = stringArg(args, "content");
    return {
      toolName,
      title,
      header: path,
      meta: [tp("permission.meta.chars", content.length)],
      copyText: content,
      kind: "code",
      text: content,
    };
  }

  if (normalized === "mv") {
    const sourcePath = stringArg(args, "src");
    const destinationPath = stringArg(args, "dst");
    return {
      toolName,
      title,
      header: t("permission.header.move"),
      meta: [],
      copyText: (sourcePath + "\n" + destinationPath).trim(),
      kind: "move",
      sourcePath,
      destinationPath,
    };
  }

  const path = stringArg(args, "path");
  if (normalized === "mkdir") {
    return {
      toolName,
      title,
      header: path,
      meta: [
        boolArg(args, "parents", true)
          ? t("permission.meta.createParents")
          : t("permission.meta.directParentOnly"),
      ],
      copyText: path,
      kind: "path",
    };
  }
  if (normalized === "touch") {
    return {
      toolName,
      title,
      header: path,
      meta: [
        boolArg(args, "create_parents", true)
          ? t("permission.meta.createParents")
          : t("permission.meta.existingParentsOnly"),
      ],
      copyText: path,
      kind: "path",
    };
  }
  if (normalized === "rm") {
    const recursive = boolArg(args, "recursive", false);
    return {
      toolName,
      title,
      header: path,
      meta: recursive ? [t("permission.meta.recursive")] : [],
      copyText: path,
      kind: "path",
    };
  }
  if (normalized === "rmdir") {
    return {
      toolName,
      title,
      header: path,
      meta: [t("permission.meta.emptyDirectoryOnly")],
      copyText: path,
      kind: "path",
    };
  }

  if (normalized === "read" || normalized === "list_dir") {
    const meta: string[] = [];
    const offset = numberArg(args, "offset", 0);
    const limit = numberArg(args, "limit", 0);
    if (offset > 0) meta.push(t("permission.meta.fromLine", { line: offset }));
    if (limit > 0) meta.push(tp("permission.meta.lines", limit));
    if (boolArg(args, "recursive", false)) {
      meta.push(t("permission.meta.recursive"));
    }
    if (boolArg(args, "show_hidden", false)) {
      meta.push(t("permission.meta.hiddenFiles"));
    }
    if (args.keep === true) meta.push(t("toolPreview.kept"));
    return {
      toolName,
      title,
      header: stringArg(args, "path") || t("permission.header.workspace"),
      meta,
      copyText: stringArg(args, "path"),
      kind: "path",
      line: Math.max(1, offset),
    };
  }

  if (normalized === "grep" || normalized === "glob") {
    const pattern = stringArg(args, "pattern");
    const meta: string[] = [];
    const glob = stringArg(args, "glob");
    if (glob) meta.push(glob);
    if (args.keep === true) meta.push(t("toolPreview.kept"));
    if (boolArg(args, "case_sensitive", false)) {
      meta.push(t("permission.meta.caseSensitive"));
    }
    const maxResults = numberArg(args, "max_results", 0);
    if (maxResults > 0) {
      meta.push(t("permission.meta.maxResults", { count: maxResults }));
    }
    return {
      toolName,
      title,
      header: stringArg(args, "path") || t("permission.header.workspace"),
      meta,
      copyText: pattern,
      kind: "code",
      text: pattern,
    };
  }

  if (normalized === "print_tree") {
    const depth = numberArg(args, "depth", 0);
    return {
      toolName,
      title,
      header: stringArg(args, "path") || t("permission.header.workspace"),
      meta: depth > 0 ? [t("permission.meta.depth", { depth })] : [],
      copyText: stringArg(args, "path"),
      kind: "path",
    };
  }

  // Both the gate and the transcript read the original JSON tokens: an id can be
  // larger than a JavaScript number, and two occurrences of a key must both show.
  if (Object.keys(args).length && hasTranslation(`tool.name.${normalized}`)) {
    const source = (context.argsText || "")
      .trim()
      .replace(/^Arguments:\s*/i, "");
    const node = parseJsonSource(source);
    if (node?.kind === "object") {
      if (normalized === "http_request") {
        return {
          toolName,
          title,
          header: "",
          meta: [],
          copyText: "",
          kind: "http",
          source,
        };
      }
      const action = node.entries.find(({ key }) => key === "action");
      const operation =
        action?.value.kind === "string"
          ? toolOperationLabel(normalized, action.value.value)
          : "";
      const entries = node.entries.flatMap((entry) => {
        if (operation && entry === action) return [];
        if (
          normalized === "browser" &&
          entry.key === "params" &&
          entry.value.kind === "object" &&
          entry.value.entries.length
        )
          return entry.value.entries;
        return [entry];
      });
      const header = operation || toolDisplayName(toolName);
      const base = { toolName, title, header, meta: [], copyText: source };
      return entries.length
        ? { ...base, kind: "fields", entries }
        : { ...base, kind: "path" };
    }
  }

  const text =
    fallback ||
    (Object.keys(args).length > 0 ? JSON.stringify(args, null, 2) : "");
  // A call that takes no input has nothing to preview, and an empty JSON object is not
  // information. Name the action instead, the way plan_exit names its transition.
  if (Object.keys(args).length === 0 && isEmptyArgsText(text)) {
    return {
      toolName,
      title,
      header: toolDisplayName(toolName),
      meta: [],
      copyText: "",
      kind: "action",
    };
  }
  return {
    toolName,
    title,
    header: "",
    meta: [],
    copyText: text,
    kind: "code",
    text,
  };
}

/** Permission wrapper that can fall back to the ACP content when transcript args are absent. */
export function buildPermissionToolPreview(
  payload: CoddyPermissionPayload,
  context?: PermissionToolCallContext | undefined,
): PermissionToolPreview {
  const toolName = permissionPromptToolName(payload, context);
  const body = permissionBodyText(payload);
  // The gate can carry both an argument dump and a policy decision. Only the
  // latter belongs beside the preview, even when the stream has not sent args yet.
  const warning =
    /(?:^|\n\n)(?:Safety check:|The tool will refuse these arguments:)/.exec(
      body,
    );
  const description = warning ? body.slice(0, warning.index).trim() : body;
  const safety = warning ? body.slice(warning.index).trim() : "";
  const embedded = /(?:^|\n)(?:Arguments:\s*)?(\{[\s\S]*\})\s*$/i.exec(
    description,
  );
  const embeddedArgs =
    embedded && parseArgsText(embedded[1] ?? "") ? embedded[1] : undefined;
  const argsText = context?.argsText || embeddedArgs || description;
  let preview = buildToolCallPreview(
    { title: toolName, kind: context?.kind, argsText },
    embeddedArgs ? "" : permissionPromptDetail(payload),
  );
  const normalized = toolName.toLowerCase();
  if (normalized === "swarm_dispatch" || normalized === "swarm_message") {
    const args = parseArgsText(argsText);
    if (args) {
      const { entries, source } = swarmPreviewEntries(
        swarmPreviewArguments(normalized, args, true),
      );
      if (entries.length) {
        preview = { ...preview, kind: "fields", entries, copyText: source };
      }
    }
  }
  const http = normalized === "http_request";
  if (http && preview.kind === "code") {
    const text = maskHttpNotice(preview.text);
    return { ...preview, text, copyText: text };
  }
  let note =
    embeddedArgs && embedded
      ? description.slice(0, embedded.index).trim()
      : description;
  if (
    note === argsText ||
    note === preview.copyText ||
    (preview.kind === "diff" && !safety && !embeddedArgs)
  )
    note = "";
  if (
    preview.kind === "fields" &&
    preview.entries.some(
      (entry) =>
        entry.key === "permission_rationale" &&
        entry.value.kind === "string" &&
        entry.value.value === note,
    )
  )
    note = "";
  if (preview.kind === "http") {
    const rationale = stringArg(
      parseArgsText(argsText) || {},
      "permission_rationale",
    );
    if (
      rationale &&
      (note === rationale || note.startsWith(rationale + "\n\n"))
    )
      note = note.slice(rationale.length).trim();
  }
  const notice = [note, safety].filter(Boolean).join("\n\n");
  return notice
    ? { ...preview, note: http ? maskHttpNotice(notice) : notice }
    : preview;
}

function maskHttpNotice(text: string): string {
  return maskHttpQuery(text)
    .replace(
      /^([ \t]*[^:\n]*(?:authorization|cookie|token|secret|password|api[-_]?key)[^:\n]*:)[^\n]*/gim,
      "$1 •••",
    )
    .replace(/(https?:\/\/)[^\s/?#]+@/gi, "$1•••@");
}
