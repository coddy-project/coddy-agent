import { remoteApiRequest } from "../env/remoteEnv";
import { readJson, resourceRequest } from "../files/api";

/** What the newest browser report said about a frame, as the board counts it. */
export interface CanvasReportSummary {
  stamp: string;
  loaded: boolean;
  closed?: boolean;
  hidden?: "collapsed" | "zoom";
  error?: string;
  title?: string;
  errors: number;
  warnings: number;
  at: string;
}

/** One page on the canvas (GET /coddy/sessions/{id}/canvas). */
export interface CanvasFrame {
  rank?: number;
  zIndex?: number;
  color?: string;
  id: string;
  path: string;
  root: string;
  title?: string;
  device?: "desktop" | "tablet" | "phone";
  width: number;
  height: number;
  x: number;
  y: number;
  added_by?: string;
  gen: number;
  /** Moves when a file under the frame's root changes. */
  stamp: string;
  /** The frame's address, relative to the API base; "" while held. */
  url: string;
  expires_at: string;
  /** The page waits for the person: the board came with the workspace and
   *  no approval lets this page run. It has no address. */
  held?: boolean;
  report?: CanvasReportSummary;
}

/** Which pages of a board run (tools.canvas.project_trust). */
export interface CanvasTrust {
  policy: "ask" | "allow" | "deny";
  /** Names the board's pages: what an approval sends back. */
  digest: string;
  /** Every page of the board runs. */
  trusted: boolean;
}

/** A node of a .canvas file that is not a live frame: a text card, a file
 *  the canvas does not run, a link or a group (JSON Canvas 1.0). */
export interface CanvasItem {
  rank?: number;
  zIndex?: number;
  collapsed?: boolean;
  background?: string;
  backgroundStyle?: string;
  sketch?: boolean;
  truncated?: boolean;
  styleAttributes?: Record<string, string>;
  id: string;
  type: "text" | "file" | "link" | "group";
  x: number;
  y: number;
  width: number;
  height: number;
  /** A preset "1" to "6" or a hex colour. */
  color?: string;
  text?: string;
  file?: string;
  url?: string;
  label?: string;
  /** Why a file node naming a page does not run. */
  note?: string;
}

export type CanvasSide = "top" | "right" | "bottom" | "left";

/** A line between two nodes of the file. */
export interface CanvasEdge {
  truncated?: boolean;
  styleAttributes?: Record<string, string>;
  id: string;
  fromNode: string;
  fromSide?: CanvasSide;
  fromEnd?: "none" | "arrow";
  toNode: string;
  toSide?: CanvasSide;
  toEnd?: "none" | "arrow";
  color?: string;
  label?: string;
}

/** A .canvas file of the workspace as the canvas shows it
 *  (GET /coddy/sessions/{id}/canvas?file=). */
export interface CanvasBoard {
  metadata?: { startNode?: string; version?: string };
  agentUndo?: string;
  readOnly?: boolean;
  session_id: string;
  /** The file, relative to the workspace; "" while the chat has no canvas. */
  file: string;
  /** The agent shows pages on this file when it names none. */
  current: boolean;
  revision: number;
  /** Moves when the file changes, whoever changed it; "missing" when gone. */
  stamp: string;
  /** Why the file cannot be read; nothing of it is shown then. */
  error?: string;
  frames: CanvasFrame[];
  items: CanvasItem[];
  edges: CanvasEdge[];
  /** Absent from an older server, and while the file cannot be read. */
  trust?: CanvasTrust;
}

export type CanvasDevice = "desktop" | "tablet" | "phone";

/** The sizes the server gives a named device (internal/canvas). */
export const DEVICE_SIZES: Record<
  CanvasDevice,
  { width: number; height: number }
> = {
  desktop: { width: 1280, height: 800 },
  tablet: { width: 820, height: 1180 },
  phone: { width: 390, height: 844 },
};

function boardPath(sessionId: string): string {
  return `/coddy/sessions/${encodeURIComponent(sessionId)}/canvas`;
}

function fileQuery(file: string): string {
  return file ? `?file=${encodeURIComponent(file)}` : "";
}

function framePath(sessionId: string, frameId: string): string {
  return `${boardPath(sessionId)}/frames/${encodeURIComponent(frameId)}`;
}

const json = { "Content-Type": "application/json" };

/** Reads a .canvas file as a board; without a file, the chat's current one. */
export async function readBoard(
  sessionId: string,
  file: string,
  signal?: AbortSignal,
): Promise<CanvasBoard> {
  const raw = await readJson<Partial<CanvasBoard> | null>(
    boardPath(sessionId) + fileQuery(file),
    {
      signal: signal ?? null,
      cache: "no-store",
    },
  );
  return normalizeBoard(raw);
}

/** Makes a .canvas file the one the agent shows pages on: the person opened
 *  it. Answers the board. */
export async function openCanvasFile(
  sessionId: string,
  file: string,
): Promise<CanvasBoard> {
  return normalizeBoard(
    await readJson<Partial<CanvasBoard>>(
      `${boardPath(sessionId)}/open${fileQuery(file)}`,
      { method: "POST" },
    ),
  );
}

/** A board as the window can draw it, whatever came back: a proxy's answer
 *  may lack a field. */
export function normalizeBoard(
  raw: Partial<CanvasBoard> | null | undefined,
): CanvasBoard {
  const frames = Array.isArray(raw?.frames)
    ? raw.frames
        .filter(
          (f): f is CanvasFrame =>
            !!f &&
            typeof f.id === "string" &&
            (typeof f.url === "string" || f.held === true),
        )
        .map((f) =>
          f.held === true
            ? { ...f, held: true, url: "", expires_at: "" }
            : { ...f, held: false },
        )
    : [];
  const trust = raw?.trust;
  const items = Array.isArray(raw?.items)
    ? raw.items.filter(
        (n): n is CanvasItem =>
          !!n &&
          typeof n.id === "string" &&
          ["text", "file", "link", "group"].includes(n.type) &&
          [n.x, n.y, n.width, n.height].every(Number.isFinite),
      )
    : [];
  const edges = Array.isArray(raw?.edges)
    ? raw.edges.filter(
        (e): e is CanvasEdge =>
          !!e &&
          typeof e.id === "string" &&
          typeof e.fromNode === "string" &&
          typeof e.toNode === "string",
      )
    : [];
  return {
    session_id: typeof raw?.session_id === "string" ? raw.session_id : "",
    file: typeof raw?.file === "string" ? raw.file : "",
    current: raw?.current === true,
    ...(raw?.metadata && typeof raw.metadata === "object"
      ? { metadata: raw.metadata }
      : {}),
    ...(typeof raw?.agentUndo === "string" && raw.agentUndo
      ? { agentUndo: raw.agentUndo }
      : {}),
    ...(raw?.readOnly === true ? { readOnly: true } : {}),
    revision: typeof raw?.revision === "number" ? raw.revision : 0,
    stamp: typeof raw?.stamp === "string" ? raw.stamp : "",
    ...(typeof raw?.error === "string" && raw.error
      ? { error: raw.error }
      : {}),
    frames,
    items,
    edges,
    ...(trust &&
    typeof trust.digest === "string" &&
    ["ask", "allow", "deny"].includes(trust.policy)
      ? {
          trust: {
            policy: trust.policy,
            digest: trust.digest,
            trusted: trust.trusted === true,
          },
        }
      : {}),
  };
}

/** Lets the pages of a board run: digest names the list the person was
 *  shown, and a board whose pages changed since answers 409. */
export async function trustBoard(
  sessionId: string,
  file: string,
  digest: string,
): Promise<CanvasBoard> {
  return normalizeBoard(
    await readJson<Partial<CanvasBoard>>(
      `${boardPath(sessionId)}/trust${fileQuery(file)}`,
      { method: "POST", headers: json, body: JSON.stringify({ digest }) },
    ),
  );
}

/** Holds the pages of a board again until the person trusts it. */
export async function untrustBoard(
  sessionId: string,
  file: string,
): Promise<CanvasBoard> {
  return normalizeBoard(
    await readJson<Partial<CanvasBoard>>(
      `${boardPath(sessionId)}/untrust${fileQuery(file)}`,
      { method: "POST" },
    ),
  );
}

/** One node moved or resized: a frame (by a size or a device), a card, a link
 *  or a group. */
export interface NodeChange {
  collapsed?: true | null;
  id: string;
  x?: number;
  y?: number;
  width?: number;
  height?: number;
  text?: string;
  label?: string | null;
  url?: string;
  file?: string;
  color?: string | null;
  styleAttributes?: Record<string, string | null>;
  expect?: Record<string, unknown>;
  device?: CanvasDevice;
}

export interface CanvasEditResult {
  id?: string;
  ids?: Record<string, string>;
  stamp: string;
  revision: number;
  undo?: string;
  warning?: "trust_prune_failed";
  file?: string;
  over?: string[];
  skipped?: string[];
  added?: string[];
}

export function canvasWrite(
  sessionId: string,
  file: string,
  route:
    | "metadata"
    | "organize"
    | "encapsulate"
    | "nodes"
    | "edges"
    | "delete"
    | "restore"
    | "sketches"
    | "links",
  body: unknown,
  method: "POST" | "PATCH" = "POST",
): Promise<CanvasEditResult> {
  return readJson(`${boardPath(sessionId)}/${route}${fileQuery(file)}`, {
    method,
    headers: json,
    body: JSON.stringify(body),
  });
}

export function patchNodes(
  sessionId: string,
  file: string,
  nodes: NodeChange[],
): Promise<CanvasEditResult> {
  return canvasWrite(sessionId, file, "nodes", { nodes }, "PATCH");
}

/** A page the canvas runs, by its name: the extensions the server's
 *  webfs.IsHTML takes (an .xhtml file is previewed as HTML in the Files window
 *  but not run on the canvas). */
export function isCanvasPage(path: string): boolean {
  return /\.html?$/i.test(path);
}

/** A JSON Canvas file, by its name. */
export function isCanvasFile(path: string): boolean {
  return /\.canvas$/i.test(path);
}

/** Puts a page on a board: the file named, or the chat's current one, or a
 *  new canvas/<folder>.canvas made for it (created says so). */
export function addFrame(
  sessionId: string,
  file: string,
  body: { path: string; device?: CanvasDevice; title?: string },
): Promise<{
  reason: string;
  file: string;
  created: boolean;
  frame: CanvasFrame;
  revision: number;
}> {
  return readJson(`${boardPath(sessionId)}/frames${fileQuery(file)}`, {
    method: "POST",
    headers: json,
    body: JSON.stringify(body),
  });
}

/** Takes a frame off its board: its node and the edges at it leave the file. */
export function removeFrame(
  sessionId: string,
  file: string,
  frameId: string,
): Promise<{ revision: number }> {
  return readJson(framePath(sessionId, frameId) + fileQuery(file), {
    method: "DELETE",
  });
}

export function rotateFrame(
  sessionId: string,
  file: string,
  frameId: string,
): Promise<{ frame: CanvasFrame; revision: number }> {
  return readJson(`${framePath(sessionId, frameId)}/rotate${fileQuery(file)}`, {
    method: "POST",
  });
}

/** One line of a frame's console, as the bridge reported it. */
export interface CanvasConsoleEntry {
  level: "error" | "warning";
  message: string;
  source?: string;
  line?: number;
  column?: number;
}

export interface CanvasReport {
  stamp: string;
  loaded: boolean;
  closed?: boolean;
  hidden?: "collapsed" | "zoom";
  title?: string;
  console: CanvasConsoleEntry[];
}

/** Posts what the browser saw in a frame. Best effort: a report that does
 *  not arrive costs the agent a reading, never the person anything. */
export async function postReport(
  sessionId: string,
  file: string,
  frameId: string,
  report: CanvasReport,
  keepalive = false,
): Promise<void> {
  try {
    await resourceRequest(
      `${framePath(sessionId, frameId)}/report${fileQuery(file)}`,
      {
        method: "POST",
        headers: json,
        body: JSON.stringify(report),
        keepalive,
      },
    );
  } catch {
    /* the server is away; the next report carries the state */
  }
}

/** The absolute address a frame's iframe loads: the environment's API base
 *  in front (a remote server, a relay's mount), the capability in the path
 *  and never a token. */
export function frameSrc(url: string): string {
  if (!/^\/coddy\/canvas\/[^/]+\/.+/.test(url)) return "";
  try {
    for (const segment of url.slice("/coddy/canvas/".length).split("/")) {
      const name = decodeURIComponent(segment);
      if (!name || name === "." || name === ".." || /[/\\\0]/.test(name))
        return "";
    }
    const src = new URL(
      remoteApiRequest(url)?.url ?? window.location.origin + url,
    );
    // The remote base comes from the environment picker. A relay may add a
    // mount, but URL parsing must not change the signed path or add credentials.
    if (
      src.username ||
      src.password ||
      src.search ||
      src.hash ||
      !src.pathname.endsWith(url)
    )
      return "";
    if (src.protocol === "https:") return "https://" + src.host + src.pathname;
    if (src.protocol === "http:") return "http://" + src.host + src.pathname;
    return "";
  } catch {
    return "";
  }
}

/** The root address of a frame: everything up to and with its capability,
 *  where the page's own navigations stay. */
export function frameBase(src: string): string {
  const m = /^(.*\/coddy\/canvas\/[^/?#]+\/)/.exec(src);
  return m?.[1] ?? src;
}
