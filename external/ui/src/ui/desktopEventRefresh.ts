export function createDesktopEventRefresh(refresh: () => void) {
  let timer: ReturnType<typeof setTimeout> | undefined;
  return {
    schedule() {
      if (timer !== undefined) return;
      timer = setTimeout(() => {
        timer = undefined;
        refresh();
      }, 100);
    },
    cancel() {
      if (timer !== undefined) clearTimeout(timer);
      timer = undefined;
    },
  };
}

export function createDesktopSnapshotGate() {
  let isLive = false;
  return {
    live: () => isLive,
    ready: () => {
      isLive = true;
    },
    disconnect: () => {
      isLive = false;
    },
  };
}
