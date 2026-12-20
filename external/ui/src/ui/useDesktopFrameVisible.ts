import { useEffect, useState } from "react";

export function desktopFrame(): HTMLIFrameElement | null {
  try {
    const frame = window.frameElement;
    const container = window.parent.document.getElementById(
      "coddy-desktop-frames",
    );
    return frame?.tagName === "IFRAME" && container?.contains(frame)
      ? (frame as HTMLIFrameElement)
      : null;
  } catch {
    return null;
  }
}

export function useDesktopFrameVisible(): boolean {
  const [visible, setVisible] = useState(() => !desktopFrame()?.hidden);
  useEffect(() => {
    const frame = desktopFrame();
    if (!frame) return;
    const update = () => setVisible(!frame.hidden);
    const observer = new MutationObserver(update);
    observer.observe(frame, { attributes: true, attributeFilter: ["hidden"] });
    update();
    return () => observer.disconnect();
  }, []);
  return visible;
}
