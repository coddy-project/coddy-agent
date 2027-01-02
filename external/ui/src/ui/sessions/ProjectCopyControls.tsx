import { useEffect, useRef, useState } from "react";
import { useT } from "../i18n/I18nProvider";
import type { ArchiveRequest } from "./sessionArchive";

type Inventory = Record<
  "roots" | "files" | "bytes" | "chats" | "shared",
  number
> & { revision: string; location: string };

function isInventory(value: unknown): value is Inventory {
  if (typeof value !== "object" || !value) return false;
  const row = value as Record<string, unknown>;
  if (
    typeof row.revision !== "string" ||
    !row.revision ||
    typeof row.location !== "string" ||
    !row.location
  )
    return false;
  return ["roots", "files", "bytes", "chats", "shared"].every((key) => {
    const count = row[key];
    return (
      typeof count === "number" && Number.isSafeInteger(count) && count >= 0
    );
  });
}

export function ProjectCopyControls({
  id,
  request,
  onChanged,
  onBusyChange,
  onUncertain,
}: {
  id: string;
  request: ArchiveRequest;
  onChanged: () => void;
  onBusyChange?: (busy: boolean) => void;
  onUncertain?: () => void;
}) {
  const { t, locale } = useT();
  const [confirming, setConfirming] = useState(false);
  const [busy, setBusy] = useState(false);
  const [failed, setFailed] = useState(false);
  const deleting = useRef(false);
  const run = useRef<AbortController | null>(null);
  const requestRef = useRef(request);
  requestRef.current = request;
  const path = `/coddy/projects/${encodeURIComponent(id)}/copy`;
  const [inventory, setInventory] = useState<{ id: string; data: Inventory }>();
  useEffect(() => {
    const controller = new AbortController();
    run.current = controller;
    setConfirming(false);
    setBusy(false);
    setFailed(false);
    setInventory(undefined);
    async function load() {
      const response = await requestRef.current(path, {
        signal: controller.signal,
      });
      if (!response.ok) return;
      const data: unknown = await response.json();
      if (!controller.signal.aborted && isInventory(data))
        setInventory({ id, data });
    }
    void load().catch(() => {
      if (!controller.signal.aborted) setInventory(undefined);
    });
    return () => controller.abort();
  }, [id, path]);

  if (inventory?.id !== id) return null;
  const { roots, files, bytes, chats, shared, revision, location } =
    inventory.data;
  async function forget() {
    const controller = run.current;
    if (!controller || deleting.current) return;
    deleting.current = true;
    onBusyChange?.(true);
    setBusy(true);
    setFailed(false);
    try {
      if (controller.signal.aborted) return;
      setConfirming(false);
      const query = new URLSearchParams({ revision, confirm: "forget" });
      const response = await request(`${path}?${query}`, {
        method: "DELETE",
        signal: controller.signal,
      });
      if (controller.signal.aborted) {
        onUncertain?.();
        return;
      }
      if (response.status !== 204) {
        setFailed(true);
        onUncertain?.();
        return;
      }
      setInventory(undefined);
      onChanged();
    } catch {
      onUncertain?.();
      if (!controller.signal.aborted) setFailed(true);
    } finally {
      deleting.current = false;
      onBusyChange?.(false);
      if (!controller.signal.aborted) setBusy(false);
    }
  }
  const format = (count: number) => count.toLocaleString(locale);
  return (
    <section aria-label={t("projectCopy.title")}>
      <h3>{t("projectCopy.title")}</h3>
      <p>
        {t("projectCopy.summary", {
          roots: format(roots),
          files: format(files),
          bytes: format(bytes),
        })}
      </p>
      <p>
        {t("projectCopy.references", {
          chats: format(chats),
          shared: format(shared),
        })}
      </p>
      <p>{t("projectCopy.keep", { location })}</p>
      {failed && <p role="alert">{t("projectCopy.failed")}</p>}
      {confirming ? (
        <div
          className="confirm-dialog-actions"
          role="group"
          aria-label={t("projectCopy.confirm")}
        >
          <button
            type="button"
            className="confirm-dialog-btn confirm-dialog-btn--cancel"
            onClick={() => setConfirming(false)}
          >
            {t("common.cancel")}
          </button>
          <button
            type="button"
            className="confirm-dialog-btn confirm-dialog-btn--danger"
            onClick={() => void forget()}
          >
            {t("projectCopy.confirm")}
          </button>
        </div>
      ) : (
        <button
          type="button"
          className="confirm-dialog-btn confirm-dialog-btn--cancel"
          disabled={busy || failed}
          onClick={() => setConfirming(true)}
        >
          {t("projectCopy.forget")}
        </button>
      )}
    </section>
  );
}
