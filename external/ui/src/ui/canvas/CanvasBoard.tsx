import {
  useCallback,
  useEffect,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
  useSyncExternalStore,
} from "react";
import type {
  KeyboardEvent as ReactKeyboardEvent,
  PointerEvent as ReactPointerEvent,
} from "react";
import { useT } from "../i18n/I18nProvider";
import { useEscapeCloses } from "../components/useEscapeCloses";
import { ZoomControls } from "../components/ZoomControls";
import { ZOOM_STEP, wheelFactor } from "../components/zoom";
import {
  serverSnapshotTouchOnly,
  snapshotTouchOnly,
  subscribeTouchOnly,
} from "../shellBreakpoint";
import {
  openCanvasFile,
  type NodeChange,
  rotateFrame,
  untrustBoard,
  type CanvasDevice,
  type CanvasFrame as Frame,
  type CanvasItem,
} from "./api";
import type { PickedElement } from "./bridgeProtocol";
import { boundsOf, fitCamera, pan, zoomAt, type Rect } from "./camera";
import { CameraStore } from "./cameraStore";
import { CanvasFrame, sizeLabel } from "./CanvasFrame";
import { CanvasPromptBar } from "./CanvasPromptBar";
import { CanvasEdges, CanvasNode } from "./CanvasNodes";
import { CanvasHeldFrame, CanvasTrustDialog } from "./CanvasTrust";
import { useCanvasBoard } from "./useCanvasBoard";
import { PermissionPromptSection } from "../chat/PermissionPromptSection";
import { QuestionPromptSection } from "../chat/QuestionPromptSection";
import type { TranscriptItem } from "../chat/types";
import type { PermissionResolvedState } from "../chat/permissionTypes";
import type { QuestionResolvedState } from "../chat/questionTypes";
import { CanvasDraw } from "./CanvasDraw";
import { leaveDraw } from "./drawGuard";
import { sketchPrompt } from "./askSketch";
import type { SketchData } from "./sketch";
import { resetCanvasEdits, useCanvasEdit } from "./CanvasEdit";
import { useCanvasGestures } from "./useCanvasGestures";
import { letter } from "./CanvasNavigation";
import { arrowStep, useCanvasNudge } from "./useCanvasNudge";
import { interactive } from "./useCanvasGestures";
import { canvasColor, drawOrder } from "./jsonCanvas";
import { composeCanvasPrompt, pickLabel, type CanvasPick } from "./pickPrompt";

/** What the bar holds, per chat and file, for the life of the page: closing
 *  the window to read the transcript does not lose a half-written request. */
type Chip = { item: CanvasItem; data?: SketchData };
type Draft = { text: string; picks: CanvasPick[]; sketch?: Chip | undefined };
const drafts = new Map<string, Draft>();
const draftListeners = new Map<string, (d: Draft) => void>();

function draftKey(sessionId: string, file: string): string {
  return `${sessionId}\n${file}`;
}

/** Forgets every draft (tests only). */
export function resetCanvasDraftsForTests(): void {
  drafts.clear();
  resetCanvasEdits();
}

/** Puts a request the server never took back in the bar it came from, ahead
 *  of anything written since, whether or not the canvas is open now. */
function giveBackDraft(key: string, sent: Draft): void {
  const cur = drafts.get(key) ?? { text: "", picks: [] };
  const text =
    !cur.text.trim() || cur.text.trim() === sent.text.trim()
      ? sent.text
      : `${sent.text}\n\n${cur.text}`;
  const picks = [
    ...sent.picks,
    ...cur.picks.filter((p) => !sent.picks.some((s) => s.id === p.id)),
  ];
  const next = { text, picks, sketch: cur.sketch ?? sent.sketch };
  drafts.set(key, next);
  draftListeners.get(key)?.(next);
}

export type CanvasPrompt = Extract<
  TranscriptItem,
  { type: "permission_prompt" } | { type: "question_prompt" }
>;

/** What App hands every canvas of the chat: the turn, the prompts it waits
 *  for, and how a message of the canvas goes. */
export interface CanvasChatProps {
  /** Moves whenever a board of the chat may have changed. */
  epoch: number;
  /** The chat's turn is running. */
  busy: boolean;
  /** Sends the prompt; giveBack puts the bar's text and picks back when the
   *  server never takes it. */
  onSend: (
    text: string,
    giveBack: (reason?: string) => void,
    files?: File[],
  ) => void;
  multimodal?: boolean;
  onStop: () => void;
  /** The chat's unanswered permission and question prompts: the window
   *  covers the chat, so a turn waiting on one is answered here. */
  prompts?: CanvasPrompt[];
  /** The chat's tool calls, for what a permission prompt shows. */
  toolCalls?: ReadonlyMap<
    string,
    Extract<TranscriptItem, { type: "tool_call" }>
  >;
  onPermissionResolved?: (
    sessionId: string,
    itemId: string,
    state: PermissionResolvedState,
  ) => void;
  onQuestionResolved?: (
    sessionId: string,
    itemId: string,
    state: QuestionResolvedState,
  ) => void;
}

export interface CanvasBoardProps extends CanvasChatProps {
  onOpenSource?: () => void;
  readOnly?: boolean;
  sessionId: string;
  /** The .canvas file, relative to the workspace. */
  file: string;
  /** The frame the agent's last show points at, and a counter that moves
   *  whenever it is asked again, for the same frame too. */
  focusFrameId: string;
  focusSeq: number;
  /** Escape with nothing nearer to close, and the bar's Chat: the Files
   *  window goes, the conversation shows. */
  onClose: () => void;
}

interface Popover {
  frame: Frame;
  element: PickedElement;
  at: Rect;
}

let pickSeq = 0;

/**
 * A .canvas file as the Files window shows it: the board of live frames and
 * the file's other nodes and edges, the prompts the turn waits for and a
 * prompt bar under it. Everything on the board stands at its own size in one
 * world layer the camera moves and scales as a whole, so a pan or a zoom draws
 * nothing again; the wheel zooms at the pointer, dragging the empty board pans
 * it. Interact hands the pointer to the pages, Comment picks elements, which
 * become chips of the bar and, sent, a prompt of the chat.
 */
export function CanvasBoard(props: CanvasBoardProps) {
  return <BoardPane key={draftKey(props.sessionId, props.file)} {...props} />;
}
function BoardPane(props: CanvasBoardProps) {
  const { t } = useT();
  const { sessionId, file } = props;
  const touchOnly = useSyncExternalStore(
    subscribeTouchOnly,
    snapshotTouchOnly,
    serverSnapshotTouchOnly,
  );
  const {
    board,
    error: readError,
    reload,
  } = useCanvasBoard(sessionId, file, props.epoch);

  // Opening the file makes it the one the agent shows pages on.
  useEffect(() => {
    if (!sessionId.trim() || !file) return;
    void openCanvasFile(sessionId, file).then(reload, () => {
      /* the read of the board says why */
    });
  }, [sessionId, file, reload]);

  const boardFrames = useMemo(() => board?.frames ?? [], [board]);
  const items = useMemo(() => board?.items ?? [], [board]);
  const revision = board?.revision ?? 0;
  const stamp = board?.stamp ?? "";
  // Where a node was put down, until the board read after the move says so:
  // a dragged node does not jump back while its change is on its way.
  const [placed, setPlaced] = useState<
    Map<string, { x: number; y: number; rev: number }>
  >(() => new Map());
  useEffect(() => {
    setPlaced((m) => {
      if (m.size === 0) return m;
      const next = new Map([...m].filter(([, p]) => p.rev >= revision));
      return next.size === m.size ? m : next;
    });
  }, [revision]);
  const nudge = useCanvasNudge((moves) => place(moves));
  const frames = useMemo(
    () =>
      boardFrames.map((f) => {
        const p = nudge.preview.get(f.id) ?? placed.get(f.id);
        return p ? { ...f, x: p.x, y: p.y } : f;
      }),
    [boardFrames, nudge.preview, placed],
  );
  const nodes = useMemo(
    () =>
      items.map((it) => {
        const p = nudge.preview.get(it.id) ?? placed.get(it.id);
        return p ? { ...it, x: p.x, y: p.y } : it;
      }),
    [items, nudge.preview, placed],
  );

  const camera = useMemo(() => new CameraStore(), []);
  useEffect(() => () => camera.dispose(), [camera]);
  const boardRef = useRef<HTMLDivElement | null>(null);
  const worldRef = useRef<HTMLDivElement | null>(null);
  useLayoutEffect(() => {
    camera.attach(worldRef.current, boardRef.current);
  }, [camera]);

  const [viewport, setViewport] = useState({ width: 0, height: 0 });
  const viewportRef = useRef(viewport);
  viewportRef.current = viewport;
  const [mode, setMode] = useState<"interact" | "comment" | "draw">("interact");
  const [popover, setPopover] = useState<Popover | null>(null);
  const [note, setNote] = useState("");
  const key = draftKey(sessionId, file);
  const initial = drafts.get(key) ?? { text: "", picks: [] };
  const [sendError, setSendError] = useState("");
  const [text, setText] = useState(initial.text);
  const [picks, setPicks] = useState<CanvasPick[]>(initial.picks);
  const [sketch, setSketch] = useState<Chip | undefined>(initial.sketch);
  const [editing, setEditing] = useState<CanvasItem>();
  const sending = useRef(false);
  const paneRef = useRef<HTMLDivElement>(null);
  const [full, setFull] = useState(false);
  const space = useRef(false);
  const fittedFor = useRef<string>("");
  const fittedOnce = useRef(false);
  const fitTargets = useRef<string[]>([]);

  useEffect(() => {
    drafts.set(key, { text, picks, sketch });
  }, [key, text, picks, sketch]);
  useEffect(() => {
    draftListeners.set(key, (d) => {
      setText(d.text);
      setPicks(d.picks);
      setSketch(d.sketch);
    });
    return () => {
      draftListeners.delete(key);
    };
  }, [key]);

  useLayoutEffect(() => {
    const el = boardRef.current;
    if (!el) return undefined;
    const measure = () =>
      setViewport((v) =>
        v.width === el.clientWidth && v.height === el.clientHeight
          ? v
          : { width: el.clientWidth, height: el.clientHeight },
      );
    measure();
    const ro =
      typeof ResizeObserver === "function" ? new ResizeObserver(measure) : null;
    ro?.observe(el);
    return () => ro?.disconnect();
  }, []);

  const fitTo = useCallback(
    (rects: Rect[]) => {
      const b = boundsOf(rects);
      const v = viewportRef.current;
      if (!b || v.width <= 0 || v.height <= 0) return;
      camera.fitTo(fitCamera(b, v));
    },
    [camera],
  );

  const everythingRef = useRef<Rect[]>([]);
  const fitAll = useCallback(() => {
    fitTargets.current = [];
    fitTo(everythingRef.current);
  }, [fitTo]);
  const presenting = useRef(false);
  const zoomBy = useCallback(
    (factor: number) => {
      const v = viewportRef.current;
      camera.move((c) =>
        zoomAt(c, factor, { x: v.width / 2, y: v.height / 2 }),
      );
    },
    [camera],
  );

  // The wheel zooms at the pointer, as the picture viewer and the swarm map
  // do; over a page in Interact the wheel is the page's.
  useEffect(() => {
    const el = boardRef.current;
    if (!el) return undefined;
    const onWheel = (e: WheelEvent) => {
      if (
        (e.target as Element).closest(
          "textarea,.canvas-edit-menu,.canvas-edit-notice,.canvas-presentation",
        )
      )
        return;
      e.preventDefault();
      if (presenting.current) return;
      const r = el.getBoundingClientRect();
      const factor = wheelFactor(e.deltaY, e.deltaMode);
      camera.move((c) =>
        zoomAt(c, factor, { x: e.clientX - r.left, y: e.clientY - r.top }),
      );
    };
    el.addEventListener("wheel", onWheel, { passive: false });
    return () => el.removeEventListener("wheel", onWheel);
  }, [camera]);

  // Dragging the empty board pans it; two fingers pinch it.
  const pointers = useRef(new Map<number, { x: number; y: number }>());
  const pinch = useRef<{ dist: number } | null>(null);
  // A single touch on a card is a potential drag, not a pan. Remember it so
  // a second finger can take over both contacts, even on another card.
  const cardTouch = useRef<{ id: number; x: number; y: number } | null>(null);
  const releasePointer = useCallback((id: number) => {
    if (cardTouch.current?.id === id) cardTouch.current = null;
    pointers.current.delete(id);
    if (pointers.current.size < 2) pinch.current = null;
  }, []);
  useEffect(() => {
    const released = (e: PointerEvent) => releasePointer(e.pointerId);
    const blur = () => {
      cardTouch.current = null;
      pointers.current.clear();
      pinch.current = null;
    };
    window.addEventListener("blur", blur);
    window.addEventListener("pointerup", released);
    window.addEventListener("pointercancel", released);
    return () => {
      window.removeEventListener("blur", blur);
      window.removeEventListener("pointerup", released);
      window.removeEventListener("pointercancel", released);
    };
  }, [releasePointer]);
  const onBoardDown = (e: ReactPointerEvent<HTMLDivElement>) => {
    if (
      !space.current &&
      e.target !== e.currentTarget &&
      !pointers.current.has(e.pointerId)
    )
      return;
    // Otherwise one pan can select toolbar text, and the next starts a
    // native text drag that sends pointercancel even with pointer capture.
    if (e.pointerType === "mouse" && e.button === 0) e.preventDefault();
    pointers.current.set(e.pointerId, { x: e.clientX, y: e.clientY });
    e.currentTarget.setPointerCapture?.(e.pointerId);
    if (pointers.current.size === 2) {
      const [a, b] = [...pointers.current.values()];
      pinch.current = { dist: Math.hypot(a!.x - b!.x, a!.y - b!.y) };
    }
  };
  const onBoardMove = (e: ReactPointerEvent<HTMLDivElement>) => {
    if (e.pointerType === "mouse" && !(e.buttons & 1)) {
      releasePointer(e.pointerId);
      return;
    }
    if (cardTouch.current && cardTouch.current.id === e.pointerId) {
      cardTouch.current.x = e.clientX;
      cardTouch.current.y = e.clientY;
    }
    const prev = pointers.current.get(e.pointerId);
    if (!prev) return;
    pointers.current.set(e.pointerId, { x: e.clientX, y: e.clientY });
    if (pointers.current.size === 2 && pinch.current) {
      const [a, b] = [...pointers.current.values()];
      const dist = Math.hypot(a!.x - b!.x, a!.y - b!.y);
      const r = e.currentTarget.getBoundingClientRect();
      const mid = {
        x: (a!.x + b!.x) / 2 - r.left,
        y: (a!.y + b!.y) / 2 - r.top,
      };
      if (pinch.current.dist > 0) {
        const factor = dist / pinch.current.dist;
        camera.move((c) => zoomAt(c, factor, mid));
      }
      pinch.current = { dist };
      return;
    }
    const dx = e.clientX - prev.x;
    const dy = e.clientY - prev.y;
    camera.move((c) => pan(c, dx, dy));
  };
  const onBoardUp = (e: ReactPointerEvent<HTMLDivElement>) => {
    releasePointer(e.pointerId);
  };
  const onBoardKey = (e: ReactKeyboardEvent<HTMLDivElement>) => {
    if (
      e.defaultPrevented ||
      e.nativeEvent.isComposing ||
      (e.target as Element).closest(
        'input,textarea,select,button,a,[contenteditable]:not([contenteditable="false"]),.canvas-board [role=dialog]',
      )
    )
      return;
    const step = arrowStep(e.key);
    if (!step || e.shiftKey) nudge.release();
    if (
      mode !== "draw" &&
      !edit.active &&
      (!step || nav.slide || (!edit.keyboardBlocked && !popover)) &&
      nav.keyDown(e, edit.readOnly)
    )
      return;
    if (step) {
      if (
        !board ||
        e.target !== e.currentTarget ||
        e.altKey ||
        e.ctrlKey ||
        e.metaKey ||
        e.shiftKey ||
        mode === "draw" ||
        edit.active ||
        edit.keyboardBlocked ||
        popover ||
        nav.slide ||
        space.current ||
        nodeDrag ||
        resize
      )
        return;
      if (!edit.selection.size) {
        e.preventDefault();
        camera.move((c) => pan(c, -step.x * 32, -step.y * 32));
      } else if (
        edit.canWrite &&
        nudge.step(e.key, step, edit.selection, all)
      ) {
        e.preventDefault();
      }
      return;
    }
    if (!e.altKey && !e.ctrlKey && !e.metaKey) {
      if (letter(e, "f") && document.fullscreenEnabled) {
        e.preventDefault();
        if (!e.repeat) toggleFull();
        return;
      }
      if (nav.slide) return;
      if (e.key === " ") {
        space.current = true;
        if (e.target === e.currentTarget) e.preventDefault();
        return;
      }
    }
    edit.keyDown(e);
    if (e.target !== e.currentTarget || e.altKey || e.ctrlKey || e.metaKey)
      return;
    if (e.key === "+" || e.key === "=") {
      e.preventDefault();
      zoomBy(ZOOM_STEP);
    } else if (e.key === "-") {
      e.preventDefault();
      zoomBy(1 / ZOOM_STEP);
    } else if (e.key === "0") {
      e.preventDefault();
      fitAll();
    }
  };

  // Escape: the popover first (its own layer), then Comment, then the window.
  const closePopover = useCallback(() => {
    setPopover(null);
    setNote("");
  }, []);

  const stepRef = useRef({ popover, mode, onClose: props.onClose });
  stepRef.current = { popover, mode, onClose: props.onClose };
  const escapeStep = useCallback(() => {
    const s = stepRef.current;
    if (document.fullscreenElement) void document.exitFullscreen();
    else if (s.mode === "draw") return;
    else if (s.popover) closePopover();
    else if (s.mode === "comment") setMode("interact");
    else s.onClose();
  }, [closePopover]);

  const onPick = useCallback(
    (frame: Frame, element: PickedElement) => {
      if (mode === "draw") return;
      const c = camera.get();
      const r = element.rect;
      setPopover({
        frame,
        element,
        at: {
          x: c.x + (frame.x + r.x) * c.scale,
          y: c.y + (frame.y + r.y) * c.scale,
          width: r.width * c.scale,
          height: r.height * c.scale,
        },
      });
      setNote("");
    },
    [camera, mode],
  );

  const addPick = () => {
    if (!popover) return;
    pickSeq += 1;
    setPicks((list) => [
      ...list,
      {
        id: `pick-${pickSeq}`,
        frameId: popover.frame.id,
        page: popover.frame.path,
        size: sizeLabel(popover.frame),
        element: popover.element,
        note,
      },
    ]);
    closePopover();
  };

  const send = async () => {
    if (sending.current || (sketch && (!board || board.error || readError)))
      return;
    const sent = { text, picks, sketch };
    let prompt = composeCanvasPrompt(picks, text);
    let files: File[] | undefined;
    if (sketch && board) {
      sending.current = true;
      try {
        const rendered = await sketchPrompt(
          sessionId,
          board,
          board.items.find(
            (item) =>
              item.sketch &&
              item.id === sketch.item.id &&
              item.file === sketch.item.file,
          ) ?? sketch.item,
          sketch.data,
          !!props.multimodal,
        );
        const latest = drafts.get(key);
        if (
          !paneRef.current ||
          latest?.text !== text ||
          latest.picks !== picks ||
          latest.sketch !== sketch
        )
          return;
        prompt = [prompt, rendered.text].filter(Boolean).join("\n\n");
        files = rendered.files;
      } catch (err) {
        setSendError(String(err));
        return;
      } finally {
        sending.current = false;
      }
    }
    if (!prompt) return;
    setSendError("");
    setText("");
    setPicks([]);
    setSketch(undefined);
    drafts.set(key, { text: "", picks: [] });
    const restore = (reason?: string) => {
      giveBackDraft(key, sent);
      if (reason) setSendError(reason);
    };
    if (files) props.onSend(prompt, restore, files);
    else props.onSend(prompt, restore);
    if (mode === "comment") setMode("interact");
  };
  function toggleFull() {
    const el = paneRef.current;
    if (!el || !document.fullscreenEnabled) return;
    void (
      document.fullscreenElement === el
        ? document.exitFullscreen()
        : el.requestFullscreen()
    ).catch((err: unknown) => setSendError(String(err)));
  }
  useEffect(() => {
    const changed = () =>
      setFull(document.fullscreenElement === paneRef.current);
    const release = (e: Event) => {
      if (!(e instanceof KeyboardEvent) || e.key === " ") space.current = false;
    };
    document.addEventListener("fullscreenchange", changed);
    window.addEventListener("keyup", release);
    window.addEventListener("blur", release);
    return () => {
      document.removeEventListener("fullscreenchange", changed);
      window.removeEventListener("keyup", release);
      window.removeEventListener("blur", release);
    };
  }, []);
  useEscapeCloses(full, toggleFull);
  const all = useMemo(() => [...frames, ...nodes], [frames, nodes]);
  const positions = useMemo(() => new Map(all.map((n) => [n.id, n])), [all]);
  const removed = useCallback(
    (id: string) => setPicks((list) => list.filter((p) => p.frameId !== id)),
    [],
  );
  const askSketch = useCallback((item: CanvasItem, data?: SketchData) => {
    setSketch(data ? { item, data } : { item });
    paneRef.current
      ?.querySelector<HTMLTextAreaElement>(".canvas-bar textarea")
      ?.focus();
  }, []);
  const draw = useCallback(
    (item?: CanvasItem) => {
      setEditing(item);
      setMode("draw");
      closePopover();
    },
    [closePopover],
  );
  const edit = useCanvasEdit({
    key,
    sessionId,
    file,
    board,
    reload,
    boardRef,
    camera,
    rects: positions,
    drawing: mode === "draw",
    readOnly: !!props.readOnly,
    onRemoved: removed,
    onAsk: askSketch,
    onDraw: draw,
    onOpenSource: props.onOpenSource,
    fit: (targets) => {
      fitTargets.current = targets.map((n) => n.id);
      fitTo(targets);
    },
    fitAll,
    focusId: props.focusFrameId,
    focusSeq: props.focusSeq,
  });
  const { nav } = edit;
  presenting.current = !!nav.slide;
  const everything = nav.visible;
  everythingRef.current = everything;
  useEffect(() => {
    if (!board || !viewport.width || !everything.length) return;
    const focus = all.find((n) => n.id === props.focusFrameId);
    if (focus) {
      const k = `${focus.id}:${props.focusSeq}`;
      if (fittedFor.current === k) return;
      fittedFor.current = k;
    } else if (fittedOnce.current) return;
    fittedOnce.current = true;
    fitTargets.current = focus ? [focus.id] : [];
    fitTo(focus ? [focus] : everything);
  }, [
    board,
    all,
    everything,
    props.focusFrameId,
    props.focusSeq,
    viewport.width,
    fitTo,
  ]);
  useEffect(() => {
    if (!camera.fitted() || !viewport.width) return;
    const ids = new Set(fitTargets.current);
    const targets = everything.filter((n) => ids.has(n.id));
    fitTo(targets.length ? targets : everything);
  }, [viewport.width, viewport.height]);
  const exitDraw = useCallback(() => {
    setEditing(undefined);
    setMode("interact");
  }, []);
  async function switchMode(next: "interact" | "comment") {
    if (mode === "draw" && !(await leaveDraw())) return;
    setEditing(undefined);
    setMode(next);
    closePopover();
  }
  useEscapeCloses(popover !== null, closePopover);
  useEscapeCloses(
    popover === null &&
      !nav.search &&
      !nav.slide &&
      !edit.selection.size &&
      mode === "comment",
    () => setMode("interact"),
  );
  const place = (moves: NodeChange[]) => {
    if (!moves.length || !edit.canWrite) return Promise.resolve(false);
    setPlaced((m) => {
      const next = new Map(m);
      for (const { id, x, y } of moves)
        if (x !== undefined && y !== undefined)
          next.set(id, { x, y, rev: revision });
      return next;
    });
    return edit.patch(moves, () =>
      setPlaced((m) => {
        const next = new Map(m);
        for (const mv of moves) next.delete(mv.id);
        return next;
      }),
    );
  };
  const gestures = useCanvasGestures({
    nodes: all,
    selection: edit.selection,
    camera,
    enabled: edit.canWrite,
    place,
    clone: edit.clone,
    edge: edit.edge,
    select: edit.select,
    openMenu: edit.openMenu,
  });
  const { drag: nodeDrag, resize } = gestures;
  const rects = useMemo(() => {
    const out = new Map<string, Rect>(positions);
    if (nodeDrag)
      for (const id of nodeDrag.ids) {
        const n = positions.get(id);
        if (n)
          out.set(id, { ...n, x: n.x + nodeDrag.dx, y: n.y + nodeDrag.dy });
      }
    if (resize) {
      const n = positions.get(resize.id);
      if (n) out.set(n.id, { ...n, ...resize });
    }
    return out;
  }, [positions, nodeDrag, resize]);
  const ordered = useMemo(
    () => drawOrder(nodes.filter((n) => !n.sketch)),
    [nodes],
  );
  const layers = useMemo(() => {
    const visible = ordered.filter((n) => !nav.hidden.has(n.id));
    const rank = (a: CanvasItem, b: CanvasItem) =>
      (a.rank ?? 0) - (b.rank ?? 0);
    return {
      groups: visible.filter((n) => n.type === "group").sort(rank),
      cards: visible.filter((n) => n.type !== "group").sort(rank),
    };
  }, [ordered, nav.hidden]);
  const { groups, cards } = layers;
  const displayed = useMemo(() => {
    if (!board || !items.some((n) => n.collapsed)) return rects;
    const out = new Map(rects);
    for (const n of items)
      if (n.collapsed && !nav.peek.has(n.id))
        out.set(n.id, { ...rects.get(n.id)!, height: 36 });
    return out;
  }, [rects, board, items, nav.peek]);
  const sketchBoard = useMemo(
    () =>
      board && nav.hidden.size
        ? {
            ...board,
            items: board.items.filter((n) => !nav.hidden.has(n.id)),
            edges: nav.edges,
          }
        : board,
    [board, nav.hidden, nav.edges],
  );
  const onResize = useCallback(
    (f: Frame, device: CanvasDevice) => {
      edit.patch([
        { id: f.id, device, expect: { width: f.width, height: f.height } },
      ]);
    },
    [edit.patch],
  );
  const onRemove = useCallback(
    (f: Frame) => void edit.remove(new Set([f.id])),
    [edit.remove],
  );
  const onLeft = useCallback(
    (f: Frame) => {
      void rotateFrame(sessionId, file, f.id).then(reload, edit.error);
    },
    [sessionId, file, reload, edit.error],
  );
  function renderNode(n: CanvasItem) {
    const folded = !!n.collapsed && !nav.peek.has(n.id);
    return (
      <div key={n.id} className={nav.dim(n.id) ? "canvas-dim" : undefined}>
        <CanvasNode
          file={file}
          folded={folded}
          onNote={nav.onNote}
          sessionId={sessionId}
          item={
            folded
              ? { ...n, height: 36 }
              : resize?.id === n.id
                ? { ...n, ...resize }
                : n
          }
          dx={nodeDrag?.ids.has(n.id) ? nodeDrag.dx : 0}
          dy={nodeDrag?.ids.has(n.id) ? nodeDrag.dy : 0}
          version={stamp}
          dragging={!!nodeDrag?.ids.has(n.id)}
        />
      </div>
    );
  }

  const popoverStyle = popover
    ? {
        left: Math.max(8, Math.min(popover.at.x, viewport.width - 288)),
        top: Math.max(
          8,
          Math.min(popover.at.y + popover.at.height + 8, viewport.height - 170),
        ),
      }
    : undefined;

  // The pages of a board that came with the workspace wait for the person.
  const [asking, setAsking] = useState(false);
  const held = useMemo(() => frames.filter((f) => f.held), [frames]);
  const trust = board?.trust;
  useEffect(() => {
    if (held.length === 0) setAsking(false);
  }, [held.length]);
  const ask = useCallback(() => setAsking(true), []);
  const canHold =
    trust?.policy === "ask" && frames.length > 0 && frames.some((f) => !f.held);
  const hold = () => {
    void untrustBoard(sessionId, file).finally(reload);
  };

  const fileError = board?.error || "";
  const empty = board !== null && everything.length === 0 && !fileError;

  return (
    <div
      ref={paneRef}
      className="canvas-pane"
      data-testid="canvas-view"
      data-board={board ? "read" : readError ? "error" : "reading"}
      aria-label={t("canvas.title")}
    >
      <div
        ref={boardRef}
        className={
          "canvas-board" +
          (mode === "comment"
            ? " is-commenting"
            : mode === "draw"
              ? " is-drawing"
              : "")
        }
        data-testid="canvas-board"
        tabIndex={0}
        onPointerDownCapture={(e) => {
          nudge.release();
          if (nav.slide) return;
          gestures.moved.current = false;
          const target = e.target as Element;
          if (
            mode !== "draw" &&
            e.pointerType === "touch" &&
            !space.current &&
            (target === e.currentTarget ||
              (target.closest(
                "[data-node-id],[data-frame-id],[data-grip],[data-edge-id]",
              ) &&
                !target.closest(
                  "a,button:not([data-grip]),textarea,input,select",
                )))
          ) {
            const first = cardTouch.current;
            if (first || pointers.current.size) {
              gestures.cancel();
              gestures.moved.current = true;
              if (first) {
                pointers.current.set(first.id, { x: first.x, y: first.y });
                e.currentTarget.setPointerCapture?.(first.id);
                cardTouch.current = null;
              }
              pointers.current.set(e.pointerId, { x: e.clientX, y: e.clientY });
              onBoardDown(e);
              e.stopPropagation();
              return;
            }
            if (target !== e.currentTarget)
              cardTouch.current = {
                id: e.pointerId,
                x: e.clientX,
                y: e.clientY,
              };
          }
          if (
            (e.target as Element).closest(
              "input,textarea,button,select,a,[contenteditable=true]",
            )
          ) {
            if ((e.target as Element).closest("[data-grip]")) gestures.down(e);
            return;
          }
          if (space.current) {
            e.stopPropagation();
            onBoardDown(e);
            return;
          }
          if (mode !== "draw") {
            gestures.down(e);
            if (!edit.active) e.currentTarget.focus({ preventScroll: true });
          }
        }}
        onPointerDown={nav.slide ? undefined : onBoardDown}
        onPointerMove={(e) => {
          if (nav.slide) return;
          gestures.move(e);
          onBoardMove(e);
        }}
        onPointerUp={(e) => {
          gestures.up(e);
          onBoardUp(e);
        }}
        onLostPointerCapture={(e) => {
          // Ignore implicit capture transferred from a card to this board.
          if (
            e.target !== e.currentTarget &&
            e.currentTarget.hasPointerCapture?.(e.pointerId)
          )
            return;
          gestures.cancel(e.pointerId);
          releasePointer(e.pointerId);
        }}
        onPointerCancel={(e) => {
          gestures.up(e);
          onBoardUp(e);
        }}
        onClickCapture={(e) => {
          // Touch release can synthesize a click on the menu row now under
          // the finger. Never let a long press itself choose an action.
          if (gestures.moved.current && e.detail > 0) {
            e.preventDefault();
            e.stopPropagation();
            gestures.moved.current = false;
          }
        }}
        onClick={(e) => {
          if (nav.slide) {
            if (
              !interactive(e.target as Element) &&
              !(e.target as Element).closest(
                ".canvas-presentation,[data-frame-id]",
              )
            )
              nav.advance();
            return;
          }
          if (!gestures.moved.current) edit.click(e);
          gestures.moved.current = false;
        }}
        onDoubleClick={edit.double}
        onContextMenu={nav.slide ? undefined : edit.context}
        onKeyDown={onBoardKey}
        onBlur={(e) => {
          if (!e.currentTarget.contains(e.relatedTarget)) nudge.release();
        }}
      >
        <div className="canvas-grid" aria-hidden="true" />
        <div ref={worldRef} className="canvas-world" data-testid="canvas-world">
          {groups.map(renderNode)}
          <CanvasEdges
            edges={nav.edges}
            rects={displayed}
            selection={edit.selection}
            focus={nav.focus}
          />
          {cards.map(renderNode)}
          <div
            className="canvas-frame-layer"
            style={{
              ["--canvas-menu-rank" as string]:
                1 + Math.max(0, ...frames.map((f) => f.rank ?? 0)),
            }}
          >
            {frames.map((f) => (
              <div
                key={f.id}
                className={
                  "canvas-frame-rank" + (nav.dim(f.id) ? " canvas-dim" : "")
                }
                style={{
                  zIndex: f.rank ?? 0,
                  ["--canvas-frame-color" as string]: canvasColor(f.color),
                }}
              >
                {f.held ? (
                  nav.hidden.has(f.id) ? null : (
                    <CanvasHeldFrame
                      frame={f}
                      dx={nodeDrag?.ids.has(f.id) ? nodeDrag.dx : 0}
                      dy={nodeDrag?.ids.has(f.id) ? nodeDrag.dy : 0}
                      policy={trust?.policy}
                      onAsk={ask}
                    />
                  )
                ) : (
                  <CanvasFrameAt
                    camera={camera}
                    collapsed={nav.hidden.has(f.id)}
                    pinned={
                      f.id === props.focusFrameId || f.id === nav.slide?.id
                    }
                    sessionId={sessionId}
                    file={file}
                    frame={resize?.id === f.id ? { ...f, ...resize } : f}
                    shift={nodeDrag?.ids.has(f.id) ? nodeDrag : null}
                    readOnly={!edit.canWrite}
                    mode={
                      !nav.slide && mode === "comment" ? "comment" : "interact"
                    }
                    focused={f.id === props.focusFrameId}
                    onPick={onPick}
                    onEscape={nav.slide ? () => nav.escape() : escapeStep}
                    onResize={onResize}
                    onRemove={onRemove}
                    onLeft={onLeft}
                  />
                )}
              </div>
            ))}
          </div>
          {mode !== "draw" && !edit.active ? gestures.handles : null}
          {gestures.line}
          {edit.editor}
        </div>
        {/* Without sketches, a camera tick must touch only the world and zoom controls. */}
        {sketchBoard && (mode === "draw" || items.some((n) => n.sketch)) ? (
          <CanvasDraw
            sessionId={sessionId}
            file={file}
            board={sketchBoard}
            camera={camera}
            active={mode === "draw"}
            {...(editing ? { editing } : {})}
            onEdit={draw}
            onExit={exitDraw}
            onSaved={edit.saved}
            onAsk={askSketch}
            readOnly={edit.readOnly}
          />
        ) : null}
        {edit.overlay}
        {fileError || readError ? (
          <div
            className="canvas-link-error"
            role="alert"
            data-testid="canvas-file-error"
          >
            {t("canvas.fileError", { file, error: fileError || readError })}
          </div>
        ) : null}
        {empty ? (
          <div className="canvas-empty" data-testid="canvas-empty">
            <p className="canvas-empty-title">{t("canvas.emptyTitle")}</p>
            <p className="canvas-empty-hint">{t("canvas.emptyHint")}</p>
          </div>
        ) : null}
        <div
          className="canvas-mode"
          hidden={!!nav.slide}
          role="group"
          aria-label={t("canvas.mode")}
          onPointerDown={(e) => e.stopPropagation()}
        >
          <button
            type="button"
            className={
              "canvas-mode-btn" + (mode === "interact" ? " is-active" : "")
            }
            aria-pressed={mode === "interact"}
            data-testid="canvas-mode-interact"
            title={t("canvas.interactTitle")}
            onClick={() => void switchMode("interact")}
          >
            {t("canvas.interact")}
          </button>
          <button
            type="button"
            className={
              "canvas-mode-btn" + (mode === "comment" ? " is-active" : "")
            }
            aria-pressed={mode === "comment"}
            data-testid="canvas-mode-comment"
            title={t("canvas.commentTitle")}
            onClick={() => void switchMode("comment")}
          >
            {t("canvas.comment")}
          </button>
          {!edit.readOnly ? (
            <button
              type="button"
              className={
                "canvas-mode-btn" + (mode === "draw" ? " is-active" : "")
              }
              aria-pressed={mode === "draw"}
              data-testid="canvas-mode-draw"
              disabled={edit.active}
              onClick={() => {
                if (mode !== "draw") {
                  edit.select([]);
                  draw();
                }
              }}
            >
              {t("canvas.edit.draw")}
            </button>
          ) : null}
        </div>
        <div className="canvas-edit-tools">
          {edit.toolbar}
          {document.fullscreenEnabled ? (
            <button
              type="button"
              className="canvas-mode-btn"
              data-testid="canvas-fullscreen"
              aria-label={t(full ? "canvas.edit.exit" : "canvas.edit.full")}
              title={t(full ? "canvas.edit.exit" : "canvas.edit.full")}
              onClick={toggleFull}
            >
              {full ? "⊡" : "⛶"}
            </button>
          ) : null}
          {!nav.slide ? (
            <CanvasZoom camera={camera} onZoom={zoomBy} onFit={fitAll} />
          ) : null}
        </div>
        {canHold && !nav.slide ? (
          <button
            type="button"
            className="canvas-hold"
            data-testid="canvas-hold"
            title={t("canvas.holdTitle")}
            onPointerDown={(e) => e.stopPropagation()}
            onClick={hold}
          >
            {t("canvas.hold")}
          </button>
        ) : null}
        {asking && trust && held.length > 0 ? (
          <CanvasTrustDialog
            sessionId={sessionId}
            file={file}
            trust={trust}
            held={held}
            onClose={() => setAsking(false)}
            onDone={() => {
              setAsking(false);
              reload();
            }}
            onStale={reload}
          />
        ) : null}
        {popover ? (
          <div
            className="canvas-popover"
            style={popoverStyle}
            data-testid="canvas-popover"
            role="dialog"
            aria-label={t("canvas.popoverTitle")}
            onPointerDown={(e) => e.stopPropagation()}
          >
            <p className="canvas-popover-target">
              <code>{pickLabel({ element: popover.element })}</code>
            </p>
            <textarea
              className="canvas-popover-note"
              data-testid="canvas-popover-note"
              rows={2}
              value={note}
              autoFocus={!touchOnly}
              placeholder={t("canvas.notePlaceholder")}
              onChange={(e) => setNote(e.target.value)}
              onKeyDown={(e) => {
                if (
                  e.key === "Enter" &&
                  !e.shiftKey &&
                  !e.nativeEvent.isComposing &&
                  !touchOnly
                ) {
                  e.preventDefault();
                  addPick();
                }
              }}
            />
            <div className="canvas-popover-actions">
              <button
                type="button"
                className="canvas-popover-cancel"
                onClick={closePopover}
              >
                {t("canvas.cancel")}
              </button>
              <button
                type="button"
                className="canvas-popover-add"
                data-testid="canvas-popover-add"
                onClick={addPick}
              >
                {t("canvas.addPick")}
              </button>
            </div>
          </div>
        ) : null}
      </div>

      {props.prompts && props.prompts.length > 0 ? (
        <section
          className="canvas-prompts"
          data-testid="canvas-prompts"
          aria-label={t("canvas.promptsTitle")}
        >
          <p className="canvas-prompts-title">{t("canvas.promptsTitle")}</p>
          {props.prompts.map((it) =>
            it.type === "permission_prompt" ? (
              <PermissionPromptSection
                key={it.id}
                itemId={it.id}
                payload={it.payload}
                toolCall={props.toolCalls?.get(it.payload.toolCall.toolCallId)}
                onResolved={(state) =>
                  props.onPermissionResolved?.(
                    it.payload.sessionId,
                    it.id,
                    state,
                  )
                }
              />
            ) : (
              <QuestionPromptSection
                key={it.id}
                itemId={it.id}
                payload={it.payload}
                onResolved={(state) =>
                  props.onQuestionResolved?.(it.payload.sessionId, it.id, state)
                }
              />
            ),
          )}
        </section>
      ) : null}

      <CanvasPromptBar
        {...(sketch
          ? {
              sketchName: sketch.item.file ?? sketch.item.id,
              onRemoveSketch: () => setSketch(undefined),
            }
          : {})}
        error={sendError}
        text={text}
        onText={setText}
        picks={picks}
        onRemovePick={(id) =>
          setPicks((list) => list.filter((p) => p.id !== id))
        }
        busy={props.busy}
        onSend={send}
        onStop={props.onStop}
        onChat={props.onClose}
        touchOnly={touchOnly}
      />
    </div>
  );
}

export default CanvasBoard;

/** A frame, shifted while the group it lies in is dragged. */
function CanvasFrameAt(
  props: Omit<Parameters<typeof CanvasFrame>[0], "frame"> & {
    frame: Frame;
    shift: { dx: number; dy: number } | null;
  },
) {
  const { shift, frame, ...rest } = props;
  const at = useMemo(
    () =>
      shift
        ? { ...frame, x: frame.x + shift.dx, y: frame.y + shift.dy }
        : frame,
    [frame, shift],
  );
  return <CanvasFrame {...rest} frame={at} />;
}

/** The zoom controls of the board, the only part a zoom draws again. */
function CanvasZoom(props: {
  camera: CameraStore;
  onZoom: (factor: number) => void;
  onFit: () => void;
}) {
  const { t } = useT();
  const { camera } = props;
  const percent = useSyncExternalStore(
    useCallback((fn: () => void) => camera.subscribe(fn), [camera]),
    () => camera.percent(),
    () => null,
  );
  return (
    <ZoomControls
      testId="canvas"
      percent={percent}
      onZoomOut={() => props.onZoom(1 / ZOOM_STEP)}
      onZoomIn={() => props.onZoom(ZOOM_STEP)}
      onFit={props.onFit}
      labels={{
        group: t("canvas.zoom"),
        zoomOut: t("canvas.zoomOut"),
        zoomIn: t("canvas.zoomIn"),
        fit: t("canvas.fitTitle"),
      }}
    />
  );
}
