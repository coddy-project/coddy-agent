let guard: (() => Promise<boolean>) | undefined;
let dirty: (() => boolean) | undefined;

export function registerDrawGuard(
  next: () => Promise<boolean>,
  isDirty: () => boolean,
): () => void {
  guard = next;
  dirty = isDirty;
  return () => {
    if (guard === next) {
      guard = undefined;
      dirty = undefined;
    }
  };
}

export function hasDrawGuard(): boolean {
  return !!guard && !!dirty?.();
}

export function leaveDraw(): Promise<boolean> {
  return guard ? guard() : Promise.resolve(true);
}
