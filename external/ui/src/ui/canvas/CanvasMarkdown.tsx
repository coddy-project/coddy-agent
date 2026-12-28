import { useCallback, useEffect, useState, type ReactNode } from "react";
import { Markdown } from "../markdown/Markdown";
import { searchFiles } from "../files/api";
import { useT } from "../i18n/I18nProvider";
import { readBoard, type CanvasBoard, type CanvasItem } from "./api";
import { isImageFile } from "./jsonCanvas";
import { useFileResource } from "./CanvasNodes";
import { canvasNodeLink, openCanvasNode } from "./nodeLink";

export function resolveCanvasPath(
  name: string,
  source: string,
  paths: string[],
): string | null {
  if (
    !name ||
    name.startsWith("/") ||
    name.includes("\\") ||
    name.split("/").some((s) => !s || s.startsWith("."))
  )
    return null;
  const eligible = paths.filter(
    (p) => !p.split("/").some((s) => s.startsWith(".")),
  );
  if (eligible.includes(name)) return name;
  if (name.includes("/")) return null;
  const basename = name.split("/").pop();
  const matches = eligible.filter((p) => p.split("/").pop() === basename);
  if (matches.length === 1) return matches[0]!;
  const folder = source.split("/").slice(0, -1).join("/");
  const local = matches.filter(
    (p) => p.split("/").slice(0, -1).join("/") === folder,
  );
  return local.length === 1 ? local[0]! : null;
}

type Node = {
  type: string;
  value?: string;
  url?: string;
  data?: { hProperties: Record<string, string> };
  children?: Node[];
};
const MAX_LINKS = 64;
const MAX_EMBEDS = 8;
const MAX_ACTIVE = 4;
const MAX_QUEUED = 128;
const REQUEST_TIMEOUT_MS = 15000;
type Job<T> = {
  key: string;
  controller: AbortController;
  subscribers: number;
  started: boolean;
  run: () => void;
  promise: Promise<T>;
};
let active = 0;
const queue: Job<unknown>[] = [];
const pending = new Map<string, Job<unknown>>();

function bounded<T>(
  key: string,
  signal: AbortSignal,
  work: (signal: AbortSignal) => Promise<T>,
): Promise<T> {
  if (signal.aborted)
    return Promise.reject(new DOMException("Aborted", "AbortError"));
  let job = pending.get(key) as Job<T> | undefined;
  if (job?.controller.signal.aborted) {
    pending.delete(key);
    job = undefined;
  }
  if (!job) {
    if (queue.length >= MAX_QUEUED)
      return Promise.reject(new Error("Canvas lookup limit"));
    const controller = new AbortController();
    let resolve!: (value: T) => void;
    let reject!: (reason: unknown) => void;
    const promise = new Promise<T>((yes, no) => {
      resolve = yes;
      reject = no;
    });
    job = {
      key,
      controller,
      subscribers: 0,
      started: false,
      promise,
      run: () => {
        job!.started = true;
        active++;
        const timer = window.setTimeout(
          () => controller.abort(),
          REQUEST_TIMEOUT_MS,
        );
        const abort = () => reject(new DOMException("Aborted", "AbortError"));
        controller.signal.addEventListener("abort", abort, { once: true });
        Promise.resolve()
          .then(() => work(controller.signal))
          .then(resolve, reject);
        void promise
          .finally(() => {
            window.clearTimeout(timer);
            controller.signal.removeEventListener("abort", abort);
            active--;
            if (pending.get(key) === job) pending.delete(key);
            queue.shift()?.run();
          })
          .catch(() => {});
      },
    };
    pending.set(key, job as Job<unknown>);
    if (active < MAX_ACTIVE) job.run();
    else queue.push(job as Job<unknown>);
  }
  const shared = job;
  shared.subscribers++;
  return new Promise<T>((resolve, reject) => {
    let done = false;
    const finish = () => {
      if (done) return false;
      done = true;
      signal.removeEventListener("abort", cancel);
      if (
        --shared.subscribers === 0 &&
        !shared.controller.signal.aborted &&
        pending.get(key) === shared
      ) {
        if (!shared.started) {
          const i = queue.indexOf(shared as Job<unknown>);
          if (i >= 0) queue.splice(i, 1);
          pending.delete(key);
        }
        shared.controller.abort();
      }
      return true;
    };
    const cancel = () => {
      if (finish()) reject(new DOMException("Aborted", "AbortError"));
    };
    signal.addEventListener("abort", cancel, { once: true });
    shared.promise.then(
      (value) => {
        if (finish()) resolve(value);
      },
      (error) => {
        if (finish()) reject(error);
      },
    );
  });
}

// Each character is visited at most a constant number of times, even for an
// unfinished run of opening brackets supplied by a workspace file.
function canvasWikilinks() {
  let links = 0;
  let embeds = 0;
  const visit = (node: Node) => {
    if (
      !node.children ||
      ["link", "linkReference", "code", "inlineCode"].includes(node.type)
    )
      return;
    node.children = node.children.flatMap((child) => {
      if (child.type !== "text" || !child.value) {
        visit(child);
        return [child];
      }
      const value = child.value;
      const out: Node[] = [];
      let start = -1,
        last = 0;
      for (let i = 0; i < value.length; i++) {
        if (value[i] === "[" && value[i + 1] === "[") {
          start = i;
          i++;
          continue;
        }
        if (start < 0) continue;
        if (
          value[i] === "\n" ||
          value[i] === "\r" ||
          (value[i] === "]" && value[i + 1] !== "]")
        ) {
          start = -1;
          continue;
        }
        if (value[i] !== "]" || value[i + 1] !== "]") continue;
        const body = value.slice(start + 2, i);
        const hash = body.indexOf("#");
        const name = body.slice(0, hash);
        const id = body.slice(hash + 1);
        if (
          links < MAX_LINKS &&
          hash > 0 &&
          id &&
          name.toLowerCase().endsWith(".canvas")
        ) {
          const embed = start > last && value[start - 1] === "!";
          const from = embed ? start - 1 : start;
          if (from > last)
            out.push({ type: "text", value: value.slice(last, from) });
          links++;
          const auto = embed && embeds++ < MAX_EMBEDS;
          out.push({
            type: "link",
            url: "",
            data: {
              hProperties: {
                "data-canvas-node": JSON.stringify([name, id, auto]),
              },
            },
            children: [{ type: "text", value: value.slice(from, i + 2) }],
          });
          last = i + 2;
        }
        start = -1;
        i++;
      }
      if (last < value.length)
        out.push({ type: "text", value: value.slice(last) });
      return out;
    });
  };
  return visit;
}

function Picture({
  sessionId,
  path,
  version,
}: {
  sessionId: string;
  path: string;
  version: string;
}) {
  const image = useFileResource("image", sessionId, path, version);
  return image.value ? (
    <img src={image.value} alt={path.split("/").pop()} draggable={false} />
  ) : null;
}

function Preview({
  board,
  item,
  sessionId,
}: {
  board: CanvasBoard;
  item: CanvasItem;
  sessionId: string;
}) {
  if (item.type === "text")
    return (
      <CanvasText
        text={item.text || ""}
        sessionId={sessionId}
        source={board.file}
        nested
      />
    );
  if (item.type === "file" && item.file && isImageFile(item.file))
    return (
      <Picture sessionId={sessionId} path={item.file} version={board.stamp} />
    );
  if (item.type === "group") {
    const members = board.items.filter(
      (n) =>
        n.id !== item.id &&
        n.x > item.x &&
        n.y > item.y &&
        n.x + n.width < item.x + item.width &&
        n.y + n.height < item.y + item.height,
    );
    const frames = board.frames.filter(
      (n) =>
        n.x > item.x &&
        n.y > item.y &&
        n.x + n.width < item.x + item.width &&
        n.y + n.height < item.y + item.height,
    );
    const position = (n: {
      x: number;
      y: number;
      width: number;
      height: number;
    }) => ({
      left: `${((n.x - item.x) / Math.max(1, item.width)) * 100}%`,
      top: `${((n.y - item.y) / Math.max(1, item.height)) * 100}%`,
      width: `${(n.width / Math.max(1, item.width)) * 100}%`,
      height: `${(n.height / Math.max(1, item.height)) * 100}%`,
    });
    return (
      <span className="canvas-embed-group">
        <strong>{item.label}</strong>
        <span
          className="canvas-embed-map"
          style={{
            aspectRatio: `${Math.max(1, item.width)} / ${Math.max(1, item.height)}`,
          }}
        >
          {members.slice(0, MAX_LINKS).map((n, index) => (
            <span
              className="canvas-embed-member"
              style={position(n)}
              key={n.id}
            >
              {n.type === "file" &&
              n.file &&
              index < MAX_EMBEDS &&
              isImageFile(n.file) ? (
                <Picture
                  sessionId={sessionId}
                  path={n.file}
                  version={board.stamp}
                />
              ) : (
                n.label || n.text || n.file || n.url || n.id
              )}
            </span>
          ))}
          {frames.slice(0, MAX_LINKS).map((n) => (
            <span
              className="canvas-embed-member"
              style={position(n)}
              key={n.id}
            >
              {n.title || n.path}
            </span>
          ))}
        </span>
      </span>
    );
  }
  return <span>{item.label || item.file || item.url || item.id}</span>;
}

function WikiLink({
  name,
  id,
  embed,
  sessionId,
  source,
  nested,
  children,
}: {
  name: string;
  id: string;
  embed: boolean;
  sessionId: string;
  source: string;
  nested: boolean;
  children: React.ReactNode;
}) {
  const { t } = useT();
  const [path, setPath] = useState<string | null>(null);
  const [board, setBoard] = useState<CanvasBoard | null>(null);
  const [missing, setMissing] = useState(false);
  useEffect(() => {
    const abort = new AbortController();
    setPath(null);
    setBoard(null);
    setMissing(false);
    void bounded(
      `search\n${sessionId}\n${name.split("/").pop() || name}`,
      abort.signal,
      (signal) =>
        searchFiles(sessionId, "", name.split("/").pop() || name, signal),
    )
      .then(async (hits) => {
        if (abort.signal.aborted) return;
        const files = hits.filter((h) => h.kind === "file").map((h) => h.path);
        const found =
          hits.length < 60 || files.includes(name)
            ? resolveCanvasPath(name, source, files)
            : null;
        if (!found) return;
        setPath(found);
        if (embed && !nested) {
          const b = await bounded(
            `board\n${sessionId}\n${found}`,
            abort.signal,
            (signal) => readBoard(sessionId, found, signal),
          );
          if (!abort.signal.aborted) {
            setBoard(b);
            setMissing(
              !b.items.some((n) => n.id === id) &&
                !b.frames.some((n) => n.id === id),
            );
          }
        }
      })
      .catch(() => {
        if (!abort.signal.aborted) setMissing(true);
      });
    return () => abort.abort();
  }, [sessionId, name, id, source, embed, nested]);
  if (!path) return <>{children}</>;
  const link = (
    <a
      href={canvasNodeLink(sessionId, path, id)}
      onClick={(event) => {
        if (
          !event.metaKey &&
          !event.ctrlKey &&
          !event.shiftKey &&
          !event.altKey &&
          event.button === 0
        ) {
          event.preventDefault();
          event.stopPropagation();
          openCanvasNode(sessionId, path, id);
        }
      }}
    >
      {children}
    </a>
  );
  if (!embed || nested) return link;
  const item = board?.items.find((n) => n.id === id);
  const frame = board?.frames.find((n) => n.id === id);
  return (
    <span className="canvas-embed">
      {item ? (
        <Preview board={board!} item={item} sessionId={sessionId} />
      ) : frame ? (
        <span>
          {frame.title || frame.path} {link}
        </span>
      ) : (
        link
      )}
      {missing ? (
        <span className="canvas-embed-warning">
          {" "}
          {t("canvas.links.missing")}
        </span>
      ) : null}
    </span>
  );
}

function CanvasText({
  text,
  sessionId,
  source,
  nested,
}: {
  text: string;
  sessionId: string;
  source: string;
  nested: boolean;
}) {
  const renderLink = useCallback(
    (
      _href: string,
      children: ReactNode,
      node?: { properties?: Record<string, unknown> },
    ) => {
      const marker = node?.properties?.["data-canvas-node"];
      if (typeof marker !== "string") return null;
      try {
        const [name, id, embed] = JSON.parse(marker) as [
          string,
          string,
          boolean,
        ];
        return (
          <WikiLink
            name={name}
            id={id}
            embed={embed}
            sessionId={sessionId}
            source={source}
            nested={nested}
          >
            {children}
          </WikiLink>
        );
      } catch {
        return <>{children}</>;
      }
    },
    [sessionId, source, nested],
  );
  return (
    <Markdown
      text={text}
      breaks
      blockParagraphs={!nested && text.includes("![[")}
      remarkPlugin={canvasWikilinks}
      renderLink={renderLink}
    />
  );
}
export function CanvasMarkdown({
  text,
  sessionId,
  source,
}: {
  text: string;
  sessionId: string;
  source: string;
}) {
  return (
    <CanvasText
      text={text}
      sessionId={sessionId}
      source={source}
      nested={false}
    />
  );
}
