import { memo, useEffect, useId, useState } from "react";
import type { CSSProperties } from "react";
import { useT } from "../i18n/I18nProvider";
import { workspaceUrl, readWholeText } from "../files/api";
import {
  acquireObjectUrl,
  objectUrlBlob,
  RASTER_IMAGE_TYPE,
} from "../files/objectUrl";
import { openWorkspaceFile } from "../files/fileBus";
import type { CanvasEdge, CanvasItem } from "./api";
import type { Rect } from "./camera";
import { CanvasMarkdown } from "./CanvasMarkdown";
import { CanvasSilhouette, nodeShape } from "./CanvasSilhouette";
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

export function useFileResource(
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

function edgeLineStyle(value: string | undefined): string {
  switch (value) {
    case "dashed":
    case "long-dashed":
    case "short-dashed":
    case "dotted":
      return value;
    default:
      return "solid";
  }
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
  file?: string;
  folded?: boolean;
  onNote?: (id: string, text: string) => void;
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
  const clipId = useId();
  const shape = nodeShape(item.styleAttributes?.shape);
  const textAlign = item.styleAttributes?.textAlign;
  const border = item.styleAttributes?.border;
  const color = canvasColor(item.color);
  const style = {
    left: item.x + props.dx,
    top: item.y + props.dy,
    width: item.width,
    height: item.height,
    ...(color ? { "--canvas-node-color": color } : {}),
  } as CSSProperties;
  if (item.type === "group") {
    return <GroupNode {...props} style={style} colored={!!color} />;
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
      data-border={border}
      data-shape={shape}
      data-text-align={
        textAlign === "left" || textAlign === "center" || textAlign === "right"
          ? textAlign
          : undefined
      }
    >
      {shape !== "rectangle" ? (
        <CanvasSilhouette
          shape={shape}
          width={item.width}
          height={item.height}
          clipId={clipId}
        />
      ) : null}
      <div
        className="canvas-node-body"
        style={
          shape !== "rectangle" ? { clipPath: `url(#${clipId})` } : undefined
        }
      >
        <NodeBody {...props} />
      </div>
    </div>
  );
});

function safeGroupPicture(path: string | undefined): string {
  if (!path || !isImageFile(path) || /[\\:\u0000-\u001f]/.test(path)) return "";
  return path.split("/").every((part) => part && !part.startsWith("."))
    ? path
    : "";
}

function GroupNode(
  props: CanvasNodeProps & { style: CSSProperties; colored: boolean },
) {
  const { item, folded } = props;
  const border = item.styleAttributes?.border;
  const visible = border !== "invisible";
  const path = !folded && visible ? safeGroupPicture(item.background) : "";
  const { value } = useFileResource(
    "image",
    props.sessionId,
    path,
    props.version,
  );
  const mode = item.backgroundStyle;
  return (
    <div
      className={
        "canvas-group" +
        (props.colored ? " is-colored" : "") +
        (props.dragging ? " is-dragging" : "")
      }
      style={props.style}
      data-testid="canvas-group"
      data-node-id={item.id}
      data-border={border}
      data-folded={folded || undefined}
    >
      {path && value ? (
        <div
          aria-hidden="true"
          className="canvas-group-background"
          data-background-style={
            mode === "repeat" || mode === "ratio" ? mode : "cover"
          }
          style={{ backgroundImage: `url("${value}")` }}
        />
      ) : null}
      {item.label && visible ? (
        <span className="canvas-group-label">{item.label}</span>
      ) : null}
    </div>
  );
}

function NodeBody(props: CanvasNodeProps) {
  const { item } = props;
  switch (item.type) {
    case "text":
      // Obsidian reads a single newline as a line break, in a card and in a
      // note alike (its "Strict line breaks" is off by default).
      return (
        <div className="canvas-node-text">
          <CanvasMarkdown
            text={item.text || ""}
            sessionId={props.sessionId}
            source={props.file ?? ""}
          />
        </div>
      );
    case "link":
      return <LinkCard url={item.url} />;
    default:
      return (
        <FileNode
          sessionId={props.sessionId}
          id={item.id}
          path={item.file || ""}
          note={item.note}
          version={props.version}
          onNote={props.onNote}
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
  id: string;
  path: string;
  note?: string | undefined;
  version: string;
  onNote?: CanvasNodeProps["onNote"];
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
  const { id, onNote } = props;
  useEffect(() => {
    if (!note || !text.value || !onNote) return undefined;
    onNote(id, text.value);
    return () => onNote(id, "");
  }, [note, text.value, id, onNote]);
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
        <CanvasMarkdown
          text={text.value}
          sessionId={props.sessionId}
          source={props.path}
        />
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
  focus?: boolean;
}) {
  const shapes = props.edges.flatMap((edge) => {
    const shape = edgeShape(edge, props.rects, 1);
    if (!shape) return [];
    const dimmed =
      props.focus &&
      !(props.selection.has(edge.fromNode) && props.selection.has(edge.toNode));
    return [{ edge, shape, color: canvasColor(edge.color), dimmed }];
  });
  if (shapes.length === 0) return null;
  return (
    <>
      <svg
        className="canvas-edges"
        aria-hidden="true"
        data-testid="canvas-edges"
      >
        {shapes.map(({ edge, shape, color, dimmed }) => (
          <g
            key={edge.id}
            data-edge-id={edge.id}
            data-active={
              props.selection.has(edge.id) ||
              props.selection.has(edge.fromNode) ||
              props.selection.has(edge.toNode)
            }
            data-line={edgeLineStyle(edge.styleAttributes?.path)}
            style={color ? { color } : undefined}
            className={
              [color && "is-colored", dimmed && "canvas-dim"]
                .filter(Boolean)
                .join(" ") || undefined
            }
          >
            <path className="canvas-edge-hit" d={shape.d} />
            <path className="canvas-edge" d={shape.d} />
            {shape.arrowheads?.map((arrow, i) => {
              if (arrow.kind === "line") {
                return (
                  <polyline
                    key={i}
                    className="canvas-edge-arrow"
                    data-outline
                    points={arrow.points}
                  />
                );
              }
              const style = {
                className: "canvas-edge-arrow",
                "data-outline": arrow.outline || undefined,
              };
              return arrow.kind === "circle" ? (
                <circle
                  key={i}
                  {...style}
                  cx={arrow.cx}
                  cy={arrow.cy}
                  r={arrow.r}
                />
              ) : (
                <polygon key={i} {...style} points={arrow.points} />
              );
            }) ??
              shape.arrows.map((points, i) => (
                <polygon
                  key={i}
                  className="canvas-edge-arrow"
                  points={points}
                />
              ))}
          </g>
        ))}
      </svg>
      {shapes.map(({ edge, shape, dimmed }) =>
        edge.label ? (
          <span
            key={edge.id}
            className={
              dimmed ? "canvas-edge-label canvas-dim" : "canvas-edge-label"
            }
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
