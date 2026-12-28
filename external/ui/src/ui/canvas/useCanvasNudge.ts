import { useEffect, useRef, useState } from "react";
import { environmentKey, getEnv, switchGeneration } from "../env/remoteEnv";
import type { CanvasFrame, CanvasItem, NodeChange } from "./api";
import { insideGroup, type Point } from "./jsonCanvas";

const arrows = new Map<string, Point>([
  ["ArrowLeft", { x: -1, y: 0 }],
  ["ArrowRight", { x: 1, y: 0 }],
  ["ArrowUp", { x: 0, y: -1 }],
  ["ArrowDown", { x: 0, y: 1 }],
]);
export const arrowStep = (key: string) => arrows.get(key);

type Node = CanvasItem | CanvasFrame;
type Move = NodeChange & Point & { expect: Point };
type Burst = { selection: ReadonlySet<string>; moves: Move[] };

export function useCanvasNudge(
  place: (moves: NodeChange[]) => Promise<boolean>,
) {
  const latestPlace = useRef(place);
  latestPlace.current = place;
  const state = useRef({
    server: environmentKey(getEnv()),
    generation: switchGeneration(),
    held: new Set<string>(),
    burst: undefined as Burst | undefined,
    queue: [] as Move[][],
    saving: undefined as Move[] | undefined,
    mounted: false,
  }).current;
  const [preview, setPreview] = useState<ReadonlyMap<string, Point>>(
    () => new Map(),
  );
  function updatePreview() {
    const positions = new Map<string, Point>();
    for (const moves of [state.saving, ...state.queue, state.burst?.moves])
      for (const move of moves ?? []) positions.set(move.id, move);
    if (state.mounted) setPreview(positions);
    return positions;
  }
  async function save() {
    if (state.saving || !state.queue.length) return;
    // Closing a tab must not lose edits, but a server switch must never
    // redirect queued writes to the new environment.
    if (
      state.generation !== switchGeneration() ||
      state.server !== environmentKey(getEnv())
    ) {
      state.queue = [];
      state.burst = undefined;
      return;
    }
    const next = state.queue.shift();
    if (!next) return;
    state.saving = next;
    if (!(await latestPlace.current(next))) {
      // Each batch is atomic. If A failed, an A+B move and a later B move
      // both depend on rejected coordinates, but a move of C can still run.
      const stale = new Set(next.map((m) => m.id));
      const independent = (moves: Move[]) => {
        if (!moves.some((m) => stale.has(m.id))) return true;
        for (const m of moves) stale.add(m.id);
        return false;
      };
      state.queue = state.queue.filter(independent);
      if (state.burst && !independent(state.burst.moves))
        state.burst = undefined;
    }
    state.saving = undefined;
    updatePreview();
    void save();
  }
  function finish() {
    const burst = state.burst;
    if (!burst) return;
    state.burst = undefined;
    const moves = burst.moves.filter(
      (m) => m.x !== m.expect.x || m.y !== m.expect.y,
    );
    if (moves.length) state.queue.push(moves);
    updatePreview();
    void save();
  }
  function release() {
    state.held.clear();
    finish();
  }
  useEffect(() => {
    state.mounted = true;
    const up = (e: KeyboardEvent) => {
      if (state.held.delete(e.key) && !state.held.size) finish();
    };
    window.addEventListener("keyup", up);
    window.addEventListener("blur", release);
    return () => {
      window.removeEventListener("keyup", up);
      window.removeEventListener("blur", release);
      state.mounted = false;
      release();
    };
  }, []);
  function step(
    key: string,
    delta: Point,
    selection: Set<string>,
    nodes: Node[],
  ) {
    if (state.burst?.selection !== selection) finish();
    if (!state.burst) {
      const positions = updatePreview();
      const projected = nodes.map((n) => {
        const p = positions.get(n.id);
        return p ? { ...n, x: p.x, y: p.y } : n;
      });
      const ids = new Set(selection);
      for (const n of projected)
        if (ids.has(n.id) && "type" in n && n.type === "group")
          for (const id of insideGroup(n, projected)) ids.add(id);
      const moves = projected
        .filter((n) => ids.has(n.id))
        .map(({ id, x, y }) => ({ id, x, y, expect: { x, y } }));
      if (!moves.length) return false;
      state.burst = { selection, moves };
    }
    state.held.add(key);
    for (const m of state.burst.moves) {
      m.x += delta.x;
      m.y += delta.y;
    }
    updatePreview();
    return true;
  }
  return { preview, release, step };
}
