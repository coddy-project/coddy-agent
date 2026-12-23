import {
  createContext,
  useCallback,
  useContext,
  useEffect,
  useRef,
  useState,
  type ReactNode,
} from "react";
import { ConfirmDialog } from "../components/ConfirmDialog";
import { snapshotEnv } from "../env/remoteEnv";
import { useT } from "../i18n/I18nProvider";
import {
  environmentRequest,
  readUpdate,
  updateAction,
  updateDelay,
  UpdateError,
  updateNeedsManualRestart,
  waitForVersion,
  type UpdateRequest,
  type UpdateStatus,
} from "./api";

type Job = "install" | "restart" | "check";
type Notice = { key: string; version?: string; detail?: string };
type Controls = { label: string; supported: boolean; open: () => void };
const UpdateContext = createContext<Controls | null>(null);

export const useUpdateControls = () => useContext(UpdateContext);

const routeNames: Record<string, string> = {
  archive: "update.route.archive",
  "windows-helper": "update.route.windows",
  windows: "update.route.windows",
  dpkg: "update.route.package",
  rpm: "update.route.package",
  package: "update.route.package",
  homebrew: "update.route.homebrew",
  docker: "update.route.docker",
  container: "update.route.docker",
  manual: "update.route.manual",
  dev: "update.route.dev",
  dispatcher: "update.route.dispatcher",
  systemd: "update.route.systemd",
  foreground: "update.route.foreground",
};

export function UpdateProvider(props: {
  children?: ReactNode;
  request?: UpdateRequest;
  target?: string;
  openOnMount?: boolean;
  onClose?: () => void;
  onStatus?: (status: UpdateStatus) => void;
  onRestarting?: (restarting: boolean) => void;
}) {
  const { t, tp } = useT();
  const [environment] = useState(snapshotEnv);
  const request: UpdateRequest = useCallback(
    (path, init) => {
      if (snapshotEnv() !== environment)
        return Promise.reject(new Error("Environment changed"));
      return (props.request ?? environmentRequest)(path, init);
    },
    [environment, props.request],
  );
  const [status, setStatus] = useState<UpdateStatus | null>(null);
  const [open, setOpen] = useState(props.openOnMount ?? false);
  const [job, setJob] = useState<Job | null>(null);
  const [notice, setNotice] = useState<Notice | null>(null);
  const pending = useRef(false);
  const epoch = useRef(0);
  const controller = useRef<AbortController | null>(null);
  const writeStatus = useCallback(
    (value: UpdateStatus | null) => {
      setStatus(value);
      if (value) props.onStatus?.(value);
    },
    [props.onStatus],
  );
  const refresh = useCallback(
    async (signal: AbortSignal) => {
      const id = ++epoch.current;
      try {
        const value = await readUpdate(request, signal);
        if (!signal.aborted && !pending.current && id === epoch.current) {
          writeStatus(value);
          if (!value && props.openOnMount)
            setNotice({ key: "update.statusUnavailable" });
        }
      } catch (error) {
        if (!signal.aborted && !pending.current && id === epoch.current)
          setNotice({
            key: "update.statusUnavailable",
            detail: error instanceof UpdateError ? error.message : "",
          });
      }
    },
    [request, writeStatus, props.openOnMount],
  );

  useEffect(() => {
    const ac = new AbortController();
    controller.current = ac;
    // Do not put an update check on the startup critical path.
    const timer = window.setTimeout(
      () => void refresh(ac.signal),
      props.openOnMount ? 0 : 350,
    );
    const revisit = () => {
      if (document.visibilityState === "visible" && !pending.current)
        void refresh(ac.signal);
    };
    document.addEventListener("visibilitychange", revisit);
    // These are cached reads. Only an active job needs short-interval polling.
    const interval = props.openOnMount
      ? undefined
      : window.setInterval(revisit, 5 * 60_000);
    return () => {
      ac.abort();
      window.clearTimeout(timer);
      window.clearInterval(interval);
      document.removeEventListener("visibilitychange", revisit);
    };
  }, [refresh, props.openOnMount]);

  const show = () => {
    setOpen(true);
    if (controller.current && !pending.current)
      void refresh(controller.current.signal);
  };
  const close = () => {
    if (props.onClose && pending.current) return;
    setOpen(false);
    props.onClose?.();
  };

  const watch = useCallback(
    async (
      action: "check" | "install",
      signal: AbortSignal,
      accepted = false,
    ) => {
      const deadline = Date.now() + 10 * 60_000;
      let awaitingStart = accepted && action === "install" ? 4 : 0;
      do {
        const next = await readUpdate(request, signal);
        if (signal.aborted) return;
        if (!next) throw new UpdateError(404);
        writeStatus(next);
        if (next.phase === "installing") {
          awaitingStart = 0;
        } else if (
          next.phase !== "checking" &&
          !(next.phase === "idle" && awaitingStart-- > 0)
        ) {
          return;
        }
        await updateDelay(action === "check" ? 1000 : 750, signal);
      } while (Date.now() < deadline);
      setNotice({ key: "update.statusUnavailable" });
    },
    [request, writeStatus],
  );

  const phase = status?.phase;
  useEffect(() => {
    if (
      job ||
      pending.current ||
      (phase !== "installing" && phase !== "checking")
    )
      return;
    const ac = new AbortController();
    void watch(phase === "checking" ? "check" : "install", ac.signal).catch(
      () => {
        if (!ac.signal.aborted) setNotice({ key: "update.statusUnavailable" });
      },
    );
    return () => ac.abort();
  }, [job, phase, watch]);

  async function act(action: Job) {
    const signal = controller.current?.signal;
    if (
      pending.current ||
      !signal ||
      signal.aborted ||
      !status ||
      (action !== "check" && !status.latest)
    )
      return;
    pending.current = true;
    ++epoch.current;
    setNotice(null);
    setJob(action);
    try {
      await updateAction(request, signal, action, status.latest);
      if (action === "restart") {
        props.onRestarting?.(true);
        const result = await waitForVersion(request, status.latest, signal);
        if (signal.aborted) return;
        setNotice(
          result.verified
            ? { key: "update.verified", version: result.version }
            : result.version
              ? { key: "update.wrongVersion", version: result.version }
              : { key: "update.reconnectFailed" },
        );
        if (result.verified) {
          writeStatus({
            ...status,
            current: result.version,
            available: false,
            phase: "idle",
            notes: "",
          });
        }
      } else {
        await watch(action, signal, true);
      }
    } catch (error) {
      if (!signal.aborted)
        setNotice({
          key: "update.requestFailed",
          detail: error instanceof UpdateError ? error.message : "",
        });
    } finally {
      if (!signal.aborted) {
        pending.current = false;
        setJob(null);
        if (action === "restart") props.onRestarting?.(false);
        void refresh(signal);
      }
    }
  }

  const busy = job !== null || phase === "checking" || phase === "installing";
  const install =
    !busy &&
    status?.available === true &&
    status.install.can_install &&
    !!status.latest &&
    phase !== "installed";
  const installed = phase === "installed";
  const staged = installed && !!status && updateNeedsManualRestart(status);
  const restart = !busy && installed && !staged && !!status?.latest;
  const check = !busy && !installed && !!status && !status.available;
  const label =
    job === "restart"
      ? t("update.reconnecting")
      : phase === "installing"
        ? t("update.installing")
        : installed
          ? t(staged ? "update.staged" : "update.installed")
          : notice?.key === "update.verified"
            ? t(notice.key, { version: notice.version ?? "" })
            : status?.available
              ? t("update.available")
              : "";
  const routeName = (route: string) =>
    Object.hasOwn(routeNames, route) ? t(routeNames[route]!) : route;
  const dialogTitle = props.target
    ? t("update.targetTitle", { target: props.target })
    : t("update.title");

  return (
    <UpdateContext.Provider
      value={{ label, supported: status !== null, open: show }}
    >
      {props.children}
      <ConfirmDialog
        open={open}
        title={dialogTitle}
        ariaLabel={dialogTitle}
        variant="primary"
        message={
          status?.current && status.latest && status.current !== status.latest
            ? `${status.current} → ${status.latest}`
            : status?.current || status?.latest
        }
        dataTestId="update-dialog"
        cancelLabel={t("update.close")}
        onCancel={close}
        confirming={!!props.onClose && job !== null}
        hideConfirm={!install && !restart && !check}
        confirmLabel={
          restart
            ? t("update.restart")
            : install
              ? t("update.install")
              : t("update.check")
        }
        onConfirm={() =>
          void act(restart ? "restart" : install ? "install" : "check")
        }
      >
        <div className="update-details">
          {status?.install.route ? (
            <p>
              {t("update.installRoute", {
                route: routeName(status.install.route),
              })}
            </p>
          ) : null}
          {status?.available && !status.install.can_install ? (
            <>
              {status.install.reason ? <p>{status.install.reason}</p> : null}
              {status.install.command ? (
                <pre>{status.install.command}</pre>
              ) : null}
            </>
          ) : null}
          {status?.notes && !installed && !busy ? (
            <p className="update-notes" aria-label={t("update.notes")}>
              {status.notes}
            </p>
          ) : null}
          {job === "restart" ? (
            <p role="status">{t("update.reconnecting")}</p>
          ) : null}
          {job === "check" || phase === "checking" ? (
            <p role="status">{t("update.checking")}</p>
          ) : null}
          {job === "install" || phase === "installing" ? (
            <div>
              <p>{t("update.installing")}</p>
              <progress
                aria-label={t("update.installing")}
                max={100}
                value={status?.percent ?? 0}
              />
            </div>
          ) : null}
          {staged && !busy ? (
            <p role="status">{t("update.manualRestartInstructions")}</p>
          ) : null}
          {restart ? (
            <div>
              <p>{t("update.installed")}</p>
              {status.restart.route ? (
                <p>
                  {t("update.restartRoute", {
                    route: routeName(status.restart.route),
                  })}
                </p>
              ) : null}
              <p>
                {tp("update.sessions", status.active_sessions)}{" "}
                {tp("update.tasks", status.background_tasks)}
              </p>
            </div>
          ) : null}
          {check && !notice && phase !== "failed" ? (
            <p>{t("update.none")}</p>
          ) : null}
          {status?.error ? <p role="alert">{status.error}</p> : null}
          {notice ? (
            <p role={notice.key === "update.verified" ? "status" : "alert"}>
              {t(notice.key, { version: notice.version ?? "" })}
              {notice.detail ? ` ${notice.detail}` : ""}
            </p>
          ) : null}
        </div>
      </ConfirmDialog>
    </UpdateContext.Provider>
  );
}

export function UpdateSettingsButton() {
  const update = useUpdateControls();
  const { t } = useT();
  if (!update?.supported) return null;
  return (
    <button
      type="button"
      className="settings-btn update-settings"
      onClick={update.open}
    >
      {update.label || t("update.title")}
    </button>
  );
}
