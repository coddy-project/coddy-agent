import { useEffect, useLayoutEffect, useRef, useState } from "react";
import { snapshotEnv } from "../env/remoteEnv";
import { useT } from "../i18n/I18nProvider";
import { isCanvasFile, readBoard } from "./api";
import { openCanvas } from "./canvasBus";

/** Resolve on demand: another tab may have changed the chat's current board. */
export function useCurrentCanvas(sessionId: string | undefined) {
  const { t } = useT();
  const [notice, setNotice] = useState("");
  const request = useRef<AbortController | null>(null);
  useLayoutEffect(() => {
    setNotice("");
    return () => request.current?.abort();
  }, [sessionId]);
  useEffect(() => {
    if (!notice) return;
    const timer = window.setTimeout(() => setNotice(""), 4000);
    return () => window.clearTimeout(timer);
  }, [notice]);

  async function show() {
    if (!sessionId) {
      setNotice(t("canvas.none"));
      return;
    }
    if (request.current && !request.current.signal.aborted) return;
    const controller = new AbortController();
    request.current = controller;
    const env = snapshotEnv();
    const hash = window.location.hash;
    // Even a round trip back to the same hash cancels this navigation.
    const cancel = () => controller.abort();
    window.addEventListener("hashchange", cancel, {
      signal: controller.signal,
    });
    const stillHere = () =>
      !controller.signal.aborted &&
      env === snapshotEnv() &&
      hash === window.location.hash;
    setNotice("");
    try {
      const board = await readBoard(sessionId, "", controller.signal);
      if (!stillHere()) return;
      if (
        board.session_id !== sessionId ||
        (board.file && !isCanvasFile(board.file))
      ) {
        setNotice(t("canvas.unavailable"));
      } else if (!board.file) {
        setNotice(t("canvas.none"));
      } else {
        openCanvas(board.file);
      }
    } catch {
      if (stillHere()) setNotice(t("canvas.unavailable"));
    } finally {
      window.removeEventListener("hashchange", cancel);
      if (request.current === controller) request.current = null;
    }
  }
  return { show, notice };
}
