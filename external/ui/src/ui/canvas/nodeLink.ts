import { sessionFilesHash } from "../scheduler/hashRoute";
import { openCanvas } from "./canvasBus";

export function canvasNodeLink(
  sessionId: string,
  file: string,
  id: string,
): string {
  const url = new URL(window.location.href);
  url.username = "";
  url.password = "";
  url.search = "";
  url.hash = sessionFilesHash(sessionId, file, 1, id);
  return url.href;
}

export function openCanvasNode(
  sessionId: string,
  file: string,
  id: string,
): void {
  const hash = sessionFilesHash(sessionId, file, 1, id);
  if (window.location.hash === hash) openCanvas(file, id);
  else window.location.hash = hash;
}
