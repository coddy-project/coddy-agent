import { memo, useEffect, useState } from "react";
import type { CSSProperties } from "react";
import { useT } from "../i18n/I18nProvider";
import { Markdown } from "../markdown/Markdown";
import { workspaceUrl, readWholeText } from "../files/api";
import {
  acquireObjectUrl,
  objectUrlBlob,
  RASTER_IMAGE_TYPE,
} from "../files/objectUrl";
import { openWorkspaceFile } from "../files/fileBus";
import type { CanvasEdge, CanvasItem } from "./api";
import type { Rect } from "./camera";
import {
  canvasColor,
  edgeShape,
  isImageFile,
  isNoteFile,
  safeLinkUrl,
} from "./jsonCanvas";

/** The most of a note file a card renders. */
const MAX_NOTE_CHARS = 20000;

/** Note texts and picture addresses, per file and version of the board's
 *  file, for the life of the page: a board read every few seconds does not
 *  read every note again. */
const noteCache = new Map<string, Promise<string>>();

function cached(
  cache: Map<string, Promise<string>>,
  key: string,
  read: () => Promise<string>,
): Promise<string> {
  let p = cache.get(key);
  if (!p) {
    p = read();
    p.catch(() => cache.delete(key));
    cache.set(key, p);
    if (cache.size > 200) cache.delete(cache.keys().next().value!);
  }
  return p;
}

/** Forgets the cached notes and pictures (tests only). */
export function resetCanvasNodeCachesForTests(): void {
  noteCache.clear();
}

/** How often a note card reads its file again while the board is open: the
 *  note is edited in Obsidian or by the agent, and the .canvas file, whose
 *  stamp moves the pictures, says nothing about it. */
export const NOTE_REFRESH_MS = 10000;

/** Moves every NOTE_REFRESH_MS while a note card is on the board. */
function useNoteTick(on: boolean): number {
  const [tick, setTick] = useState(0);
  useEffect(() => {
    if (!on) return undefined;
    const timer = window.setInterval(
      () => setTick((n) => n + 1),
      NOTE_REFRESH_MS,
    );
    return () => window.clearInterval(timer);
  }, [on]);
  return tick;
}

function useFileResource(
  kind: "note" | "image",
  sessionId: string,
  path: string,
  version: string,
): { value: string; failed: boolean } {
  const base = `${sessionId}\n${path}`;
  const [state, setState] = useState({ base: "", value: "", failed: false });
  const tick = useNoteTick(kind === "note" && !!path);
  const key = `${base}\n${version}\n${kind === "note" ? tick : 0}`;
  useEffect(() => {
    if (!path) return undefined;
    let live = true;
    const svg = /\.svg$/i.test(path);
    const lease =
      kind === "image"
        ? acquireObjectUrl(
            workspaceUrl(sessionId, "raw", path) +
              "&v=" +
              encodeURIComponent(version),
            svg ? { as: "image/svg+xml" } : { accept: RASTER_IMAGE_TYPE },
          )
        : null;
    // As in FileImage, an SVG must never carry this origin if opened in a tab.
    const p = lease
      ? lease.promise.then((url) => {
          if (!svg) return url;
          const blob = objectUrlBlob(url);
          if (!blob) throw new Error("Missing canvas image");
          return new Promise<string>((resolve, reject) => {
            const reader = new FileReader();
            reader.onload = () => resolve(String(reader.result));
            reader.onerror = () => reject(reader.error);
            reader.readAsDataURL(blob);
          });
        })
      : cached(noteCache, key, () =>
          readWholeText(sessionId, path, "", MAX_NOTE_CHARS),
        );
    p.then(
      (value) => live && setState({ base, value, failed: false }),
      () => live && setState({ base, value: "", failed: true }),
    );
    return () => {
      live = false;
      lease?.release();
    };
  }, [kind, sessionId, path, key, base]);
  // What the file said last stays on the card while it is read again.
  return state.base === base
    ? { value: state.value, failed: state.failed }
    : { value: "", failed: false };
}

function baseName(path: string): string {
  return path.split("/").pop() || path;
}

function folderOf(path: string): string {
  const i = path.lastIndexOf("/");
  return i > 0 ? path.slice(0, i) : "";
}

export interface CanvasNodeProps {
  sessionId: string;
  item: CanvasItem;
  /** A drag in progress, in board units. */
  dx: number;
  dy: number;
  /** The file's stamp: a new one reads the pictures again. */
  version: string;
  dragging: boolean;
}

/**
 * A node of the .canvas file that is not a live frame, drawn the way Obsidian
 * draws it: a text card rendered as Markdown, a note or a picture of the
 * workspace, a file card, a link card, a group with its label. It stands at its
 * own size in the board's world layer, which the camera scales as a whole, and
 * is drawn again only when its own props change.
 */
export const CanvasNode = memo(function CanvasNode(props: CanvasNodeProps) {
  const { item } = props;
  const color = canvasColor(item.color);
  const style = {
    left: item.x + props.dx,
    top: item.y + props.dy,
    width: item.width,
    height: item.height,
    ...(color ? { "--canvas-node-color": color } : {}),
  } as CSSProperties;
  if (item.type === "group") {
    return (
      <div
        className={
          "canvas-group" +
          (color ? " is-colored" : "") +
          (props.dragging ? " is-dragging" : "")
        }
        style={style}
        data-testid="canvas-group"
        data-node-id={item.id}
        data-border={item.styleAttributes?.border}
      >
        {item.label ? (
          <span className="canvas-group-label">{item.label}</span>
        ) : null}
      </div>
    );
  }
  return (
    <div
      className={
        `canvas-node canvas-node--${item.type}` +
        (color ? " is-colored" : "") +
        (props.dragging ? " is-dragging" : "")
      }
      style={style}
      data-testid="canvas-node"
      data-node-id={item.id}
      data-node-type={item.type}
      data-border={item.styleAttributes?.border}
    >
      <div className="canvas-node-body">
        <NodeBody
          sessionId={props.sessionId}
          item={item}
          version={props.version}
        />
      </div>
    </div>
  );
});

function NodeBody(props: {
  sessionId: string;
  item: CanvasItem;
  version: string;
}) {
  const { item } = props;
  switch (item.type) {
    case "text":
      // Obsidian reads a single newline as a line break, in a card and in a
      // note alike (its "Strict line breaks" is off by default).
      return (
        <div className="canvas-node-text">
          <Markdown text={item.text || ""} breaks />
        </div>
      );
    case "link":
      return <LinkCard url={item.url} />;
    default:
      return (
        <FileNode
          sessionId={props.sessionId}
          path={item.file || ""}
          note={item.note}
          version={props.version}
        />
      );
  }
}

function LinkCard(props: { url?: string | undefined }) {
  const { t } = useT();
  const href = safeLinkUrl(props.url);
  let host = props.url || "";
  try {
    if (href) host = new URL(href).host;
  } catch {
    /* the address as written */
  }
  return (
    <div className="canvas-node-card">
      <span className="canvas-node-kind">{t("canvas.node.link")}</span>
      <span className="canvas-node-name">{host}</span>
      {href ? (
        <a
          className="canvas-node-url"
          href={href}
          target="_blank"
          rel="noopener noreferrer"
        >
          {props.url}
        </a>
      ) : (
        <span className="canvas-node-url">{props.url}</span>
      )}
    </div>
  );
}

function FileNode(props: {
  sessionId: string;
  path: string;
  note?: string | undefined;
  version: string;
}) {
  const { t } = useT();
  const image = !props.note && isImageFile(props.path);
  const note = !props.note && isNoteFile(props.path);
  const picture = useFileResource(
    "image",
    props.sessionId,
    image ? props.path : "",
    props.version,
  );
  const text = useFileResource(
    "note",
    props.sessionId,
    note ? props.path : "",
    props.version,
  );
  if (image && picture.value) {
    return (
      <img
        className="canvas-node-image"
        src={picture.value}
        alt={baseName(props.path)}
        draggable={false}
        data-image-name={baseName(props.path)}
      />
    );
  }
  if (note && text.value) {
    return (
      <div className="canvas-node-text canvas-node-note">
        <p className="canvas-node-note-name">{baseName(props.path)}</p>
        <Markdown text={text.value} breaks />
      </div>
    );
  }
  return (
    <div className="canvas-node-card">
      <span className="canvas-node-kind">{t("canvas.node.file")}</span>
      <span className="canvas-node-name" title={props.path}>
        {baseName(props.path)}
      </span>
      {folderOf(props.path) ? (
        <span className="canvas-node-folder">{folderOf(props.path)}</span>
      ) : null}
      {props.note ? (
        <span className="canvas-node-warning" data-testid="canvas-node-note">
          {props.note}
        </span>
      ) : null}
      {picture.failed || text.failed ? (
        <span className="canvas-node-warning">
          {t("canvas.node.unreadable")}
        </span>
      ) : null}
      {props.path ? (
        <button
          type="button"
          className="canvas-node-open"
          onClick={() => openWorkspaceFile(props.path)}
        >
          {t("canvas.node.openInFiles")}
        </button>
      ) : null}
    </div>
  );
}

/** The edges of the file, under the nodes, with their labels, in board
 *  units: the camera scales them with everything else. */
export const CanvasEdges = memo(function CanvasEdges(props: {
  edges: CanvasEdge[];
  rects: ReadonlyMap<string, Rect>;
  selection: ReadonlySet<string>;
}) {
  const shapes = props.edges.flatMap((edge) => {
    const shape = edgeShape(edge, props.rects, 1);
    return shape ? [{ edge, shape, color: canvasColor(edge.color) }] : [];
  });
  if (shapes.length === 0) return null;
  return (
    <>
      <svg
        className="canvas-edges"
        aria-hidden="true"
        data-testid="canvas-edges"
      >
        {shapes.map(({ edge, shape, color }) => (
          <g
            key={edge.id}
            data-edge-id={edge.id}
            data-active={
              props.selection.has(edge.id) ||
              props.selection.has(edge.fromNode) ||
              props.selection.has(edge.toNode)
            }
            data-line={edge.styleAttributes?.path}
            style={color ? { color } : undefined}
            className={color ? "is-colored" : undefined}
          >
            <path className="canvas-edge-hit" d={shape.d} />
            <path className="canvas-edge" d={shape.d} />
            {shape.arrows.map((points, i) => (
              <polygon key={i} className="canvas-edge-arrow" points={points} />
            ))}
          </g>
        ))}
      </svg>
      {shapes.map(({ edge, shape }) =>
        edge.label ? (
          <span
            key={edge.id}
            className="canvas-edge-label"
            data-edge-id={edge.id}
            style={{ left: shape.mid.x, top: shape.mid.y }}
          >
            {edge.label}
          </span>
        ) : null,
      )}
    </>
  );
});
