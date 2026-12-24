import {
  useCallback,
  useEffect,
  useLayoutEffect,
  useRef,
  useState,
  useSyncExternalStore,
} from "react";
import {
  deviceAttempt,
  NeuralDeepCleanupNotice,
  NeuralDeepCleanupScope,
  useNeuralDeepCleanup,
} from "./NeuralDeepAttemptCleanup";
import { ProviderDeviceCode } from "./ProviderDeviceCode";
import { matchNeuralDeepRegion, neuralDeepRegions } from "./neuralDeepRegions";
import { responseError } from "./apiError";
import { FieldLabel } from "./FieldHint";
import type { OverrideTexts } from "./settingsSections";
import { useT } from "../i18n/I18nProvider";
import { translate } from "../i18n/i18n";
import { providerAPIKeyEnvVarName } from "./providerApiKeyPlaceholder";

type AuthStatus = {
  connected: boolean;
  masked?: string;
  /** Credential requests actually use: oauth | api_key | api_key_command | env | none. */
  source?: string;
  /** Hub that issued the stored login (recorded in the credential file). */
  hub?: string;
  /** Hub a sign-in for the endpoint queried with ?api_base= would use. */
  endpoint_hub?: string;
};

type DeviceLogin = {
  login_id?: string;
  verification_url?: string;
  user_code?: string;
  status?: string;
  error?: string;
};

/**
 * NeuralDeepAuthField signs the provider in through the hub's device flow:
 * the browser and the Coddy server may run on different machines, so the
 * server polls the hub while the user confirms the code on the portal. The
 * manual api_key field stays available above; when an explicit key shadows a
 * stored login the widget says so instead of pretending the login is active.
 */
type Props = {
  onSignedIn?: () => void;
  providerName: string;
  hasExplicitKey: boolean;
  /**
   * Endpoint currently picked in the form (canonical api_base). It may not be
   * saved yet, so it travels with every call: the device start carries it in
   * the body (the endpoint decides which hub mints the key) and the status
   * read asks for it, so a login issued by the other deployment is flagged.
   */
  apiBase: string;
  /** Current unsaved provider proxy; undefined keeps the saved row route. */
  proxy?: string;
  /** The account's name and description (second); primary is the endpoint's. */
  texts: OverrideTexts;
  /**
   * Lets one primary action outside this field drive the sign-in: `action`
   * receives a description of it on every change (its label, whether it can
   * run, and how to run it) and `hideAction` keeps this field from drawing a
   * button of its own. A modal shows one primary action at a time, so the
   * picker renders it once, in its actions row, instead of beside this field
   * and again at the foot.
   */
  action?: (
    state: {
      label: string;
      disabled: boolean;
      /** The sign-in is running: the label is a wait, not an invitation. */
      pending: boolean;
      run: () => void;
    } | null,
  ) => void;
  hideAction?: boolean | undefined;
  /**
   * Onboarding: the account line and what a sign-in in flight needs, nothing
   * else. The advisory notes and the sign-out belong to the settings screen,
   * where a row is tuned; in a first-run dialog they are chrome around the
   * one fact that matters - the account is connected.
   */
  accountOnly?: boolean | undefined;

  onConnectedChange?: (connected: boolean) => void;
};

export function NeuralDeepAuthField(props: Props) {
  const cleanup = useNeuralDeepCleanup();
  if (cleanup) return <ScopedNeuralDeepAuthField {...props} />;
  return (
    <NeuralDeepCleanupScope>
      <ScopedNeuralDeepAuthField {...props} />
      <NeuralDeepCleanupNotice />
    </NeuralDeepCleanupScope>
  );
}

function ScopedNeuralDeepAuthField(props: Props) {
  const providerName = props.providerName.trim();
  const region = matchNeuralDeepRegion(props.apiBase) ?? neuralDeepRegions[0];
  return (
    <NeuralDeepAuthRow
      key={JSON.stringify([providerName, region.value])}
      {...props}
      providerName={providerName}
      region={region}
    />
  );
}

function safeVerificationURL(raw: string, hub: string): string | null {
  try {
    const url = new URL(raw);
    return url.origin === hub &&
      !url.username &&
      !url.password &&
      (url.pathname === "/device" || url.pathname === "/app/device")
      ? url.href
      : null;
  } catch {
    return null;
  }
}

function NeuralDeepAuthRow(
  props: Props & { region: (typeof neuralDeepRegions)[number] },
) {
  const { providerName, region, proxy } = props;
  const apiBase = region.value;
  const endpoint = `/coddy/providers/${encodeURIComponent(providerName)}/neuraldeep-auth`;
  const statusEndpoint = `${endpoint}?api_base=${encodeURIComponent(apiBase)}`;
  const cleanup = useNeuralDeepCleanup()!;
  const { phase: cleanupPhase, revision } = useSyncExternalStore(
    cleanup.subscribe,
    cleanup.getSnapshot,
  );
  const [statusRevision, setStatusRevision] = useState(revision === 0 ? 0 : -1);
  const cleanupBlocked = cleanupPhase !== "idle" || statusRevision !== revision;
  const attempt = useRef<ReturnType<typeof deviceAttempt> | null>(null);
  const [status, setStatus] = useState<AuthStatus>({ connected: false });
  const [login, setLogin] = useState<{
    id: string;
    code: string;
    url: string;
  } | null>(null);
  const [busy, setBusy] = useState(false);
  const [pending, setPending] = useState(false);
  const [cancelling, setCancelling] = useState(false);
  const [pollVersion, setPollVersion] = useState(0);
  const [refreshRequired, setRefreshRequired] = useState(false);
  const [error, setError] = useState("");
  const statusRead = useRef<AbortController | null>(null);
  const operation = useRef<AbortController | null>(null);
  const { t } = useT();

  const readStatus = useCallback(
    async (signal: AbortSignal) => {
      const response = await fetch(statusEndpoint, { method: "GET", signal });
      if (!response.ok) throw new Error(await responseError(response));
      const next = (await response.json()) as AuthStatus;
      if (!signal.aborted) setStatus(next);
    },
    [statusEndpoint],
  );

  useLayoutEffect(
    () => () => {
      statusRead.current?.abort();
      operation.current?.abort();
      if (attempt.current) {
        cleanup.abandon(attempt.current);
        attempt.current = null;
      }
    },
    [cleanup],
  );

  useEffect(() => {
    if (!providerName) return;
    const controller = new AbortController();
    statusRead.current = controller;
    void readStatus(controller.signal)
      .catch((err: unknown) => {
        if (!controller.signal.aborted && !operation.current) {
          if (revision > 0) setRefreshRequired(true);
          setError(err instanceof Error ? err.message : String(err));
        }
      })
      .finally(() => {
        if (!controller.signal.aborted) setStatusRevision(revision);
      });
    return () => controller.abort();
  }, [providerName, readStatus, revision]);

  function finish(controller: AbortController) {
    if (controller.signal.aborted) return;
    operation.current = null;
    setLogin(null);
    setPending(false);
    setBusy(false);
  }

  const { onSignedIn } = props;
  const refreshStatus = useCallback(
    async (controller: AbortController) => {
      statusRead.current?.abort();
      setLogin(null);
      setPending(false);
      setRefreshRequired(true);
      try {
        await readStatus(controller.signal);
        if (!controller.signal.aborted) {
          setRefreshRequired(false);
          onSignedIn?.();
        }
      } catch (err) {
        if (!controller.signal.aborted)
          setError(err instanceof Error ? err.message : String(err));
      } finally {
        finish(controller);
      }
    },
    [readStatus, onSignedIn],
  );

  useEffect(() => {
    const controller = operation.current;
    if (!login || !controller || controller.signal.aborted || cancelling)
      return;
    let timer: ReturnType<typeof setTimeout>;
    const poll = async () => {
      try {
        const response = await fetch(
          `${endpoint}/device/${encodeURIComponent(login.id)}`,
          {
            method: "GET",
            signal: controller.signal,
          },
        );
        if (controller.signal.aborted) return;
        if (response.status === 404) attempt.current = null;
        if (!response.ok) throw new Error(await responseError(response));
        const next = (await response.json()) as DeviceLogin;
        if (controller.signal.aborted) return;
        if (next.status === "pending") {
          timer = setTimeout(() => void poll(), 1000);
        } else if (next.status === "completed") {
          attempt.current = null;
          setError("");
          await refreshStatus(controller);
        } else {
          if (next.status === "failed") attempt.current = null;
          throw new Error(
            next.error || translate("neuralDeepAuth.error.signInFailed"),
          );
        }
      } catch (err) {
        if (controller.signal.aborted) return;
        setError(err instanceof Error ? err.message : String(err));
        if (attempt.current) timer = setTimeout(() => void poll(), 1000);
        else finish(controller);
      }
    };
    timer = setTimeout(() => void poll(), 500);
    return () => clearTimeout(timer);
  }, [endpoint, login, cancelling, pollVersion, refreshStatus]);

  const signIn = async () => {
    if (
      !providerName ||
      operation.current ||
      cleanupBlocked ||
      cleanup.getSnapshot().phase !== "idle"
    )
      return;
    const controller = new AbortController();
    operation.current = controller;
    setBusy(true);
    setError("");
    if (refreshRequired) {
      await refreshStatus(controller);
      return;
    }
    setPending(true);
    // Do not abort the start on a scope change: the response is the only way
    // to learn the attempt ID. Row cleanup can already be waiting for it.
    const started = (async () => {
      const response = await fetch(`${endpoint}/device`, {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({
          api_base: apiBase,
          ...(proxy === undefined ? {} : { proxy }),
        }),
      });
      if (!response.ok) throw new Error(await responseError(response));
      return (await response.json()) as DeviceLogin;
    })();
    const startedAttempt = deviceAttempt(endpoint, started);
    attempt.current = startedAttempt;
    let next: DeviceLogin | undefined;
    try {
      next = await started;
      if (controller.signal.aborted) return;
      if (
        !next.login_id ||
        !next.verification_url ||
        !next.user_code ||
        next.status !== "pending"
      ) {
        throw new Error(translate("neuralDeepAuth.error.incompleteResponse"));
      }
      const url = safeVerificationURL(next.verification_url, region.hub);
      if (!url) throw new Error(translate("neuralDeepAuth.error.unsafeURL"));
      setLogin({ id: next.login_id, url, code: next.user_code });
      window.open(url, "_blank", "noopener,noreferrer");
    } catch (err) {
      if (controller.signal.aborted) return;
      setError(err instanceof Error ? err.message : String(err));
      attempt.current = null;
      // A rejected verification URL must not leave a known attempt active.
      if (next?.login_id) {
        cleanup.abandon(startedAttempt);
      }
      finish(controller);
    }
  };

  const cancelSignIn = async () => {
    const current = attempt.current;
    if (!login || !current || !operation.current || cancelling) return;
    operation.current.abort();
    const controller = new AbortController();
    operation.current = controller;
    setCancelling(true);
    setError("");
    try {
      const result = await current.cancel();
      if (controller.signal.aborted) return;
      attempt.current = null;
      if (result === "completed") await refreshStatus(controller);
      else finish(controller);
    } catch (err) {
      // Keep the attempt visible and resume polling if cancellation failed.
      if (!controller.signal.aborted) {
        setError(err instanceof Error ? err.message : String(err));
        setPollVersion((version) => version + 1);
      }
    } finally {
      if (!controller.signal.aborted) setCancelling(false);
    }
  };

  const signOut = async () => {
    if (operation.current || cleanupBlocked) return;
    statusRead.current?.abort();
    const controller = new AbortController();
    operation.current = controller;
    setBusy(true);
    setError("");
    try {
      const response = await fetch(
        proxy === undefined
          ? endpoint
          : `${endpoint}?proxy=${encodeURIComponent(proxy)}`,
        {
          method: "DELETE",
          signal: controller.signal,
        },
      );
      if (!response.ok) throw new Error(await responseError(response));
      const next = (await response.json()) as AuthStatus;
      if (!controller.signal.aborted) setStatus(next);
    } catch (err) {
      if (!controller.signal.aborted)
        setError(err instanceof Error ? err.message : String(err));
    } finally {
      finish(controller);
    }
  };

  const shadowed =
    status.connected &&
    (props.hasExplicitKey ||
      (status.source && status.source !== "oauth" && status.source !== "none"));
  // The NAME_API_KEY variable of the server wins over the login too, and it
  // follows the row's name: a row called "openai" reads OPENAI_API_KEY. The
  // api_key field is empty then, so the note names the variable instead.
  const shadowEnv =
    !props.hasExplicitKey && status.source === "env"
      ? providerAPIKeyEnvVarName(providerName)
      : "";
  // A key minted by one deployment is not honored by the other; say so while
  // the login is the credential in use, instead of letting requests fail.
  const hubMismatch =
    status.connected &&
    !shadowed &&
    !!status.hub &&
    !!status.endpoint_hub &&
    status.hub.replace(/\/+$/, "").toLowerCase() !==
      status.endpoint_hub.replace(/\/+$/, "").toLowerCase();
  const ready =
    status.connected &&
    !hubMismatch &&
    !pending &&
    !refreshRequired &&
    !cleanupBlocked;
  const showConnected = props.accountOnly
    ? ready
    : status.connected && statusRevision === revision;
  const { onConnectedChange, action: publish } = props;
  const signInRef = useRef(signIn);
  signInRef.current = signIn;
  const run = useCallback(() => void signInRef.current(), []);
  const actionLabel = pending
    ? t("neuralDeepAuth.waiting")
    : refreshRequired
      ? t("providerAuth.retryStatus")
      : t("neuralDeepAuth.signIn");
  const actionDisabled = !providerName || busy || cleanupBlocked;
  useLayoutEffect(() => {
    onConnectedChange?.(ready);
  }, [ready, onConnectedChange]);
  useLayoutEffect(() => {
    if (!publish) return;
    publish(
      ready
        ? null
        : { label: actionLabel, disabled: actionDisabled, pending, run },
    );
    return () => publish(null);
  }, [publish, ready, actionLabel, actionDisabled, pending, run]);

  if (
    props.hideAction &&
    !showConnected &&
    !login &&
    !error &&
    !props.texts.second
  )
    return null;

  return (
    <div
      className="settings-row provider-auth neuraldeep-auth"
      data-testid="neuraldeep-auth-field"
    >
      {props.texts.second ? (
        <FieldLabel
          label={props.texts.second}
          description={props.texts.secondDesc}
        />
      ) : null}
      {showConnected ? (
        <p className="provider-auth__caption" role="status">
          {status.masked
            ? t("neuralDeepAuth.connected", { masked: status.masked })
            : t("neuralDeepAuth.connectedUnmasked")}
        </p>
      ) : null}
      {!props.accountOnly && showConnected && shadowed ? (
        <p
          className="provider-auth__caption"
          data-testid="neuraldeep-auth-shadowed"
        >
          {shadowEnv
            ? t("neuralDeepAuth.shadowedByEnv", { env: shadowEnv })
            : t("neuralDeepAuth.shadowedByKey")}
        </p>
      ) : null}
      {!props.accountOnly && showConnected && hubMismatch ? (
        <p
          className="provider-auth__caption"
          data-testid="neuraldeep-auth-hub-mismatch"
        >
          {t("neuralDeepAuth.hubMismatch", {
            hub: status.hub || "",
            endpoint: apiBase,
          })}
        </p>
      ) : null}
      {login ? (
        <ProviderDeviceCode
          key={login.id}
          code={login.code}
          url={login.url}
          openLabel={t("neuralDeepAuth.openSignInPage")}
          cancelling={cancelling}
          onCancel={() => void cancelSignIn()}
        />
      ) : null}
      {!props.hideAction && pending ? (
        <p className="provider-auth__caption" role="status">
          {actionLabel}
        </p>
      ) : null}
      {!props.accountOnly &&
      !pending &&
      !refreshRequired &&
      status.connected ? (
        <button
          type="button"
          className="settings-btn settings-btn-danger provider-auth__action"
          disabled={busy || cleanupBlocked}
          onClick={() => void signOut()}
        >
          {t("neuralDeepAuth.signOut")}
        </button>
      ) : !props.hideAction &&
        !props.accountOnly &&
        !pending &&
        (!status.connected || refreshRequired) ? (
        <button
          type="button"
          className="settings-btn settings-btn-primary provider-auth__action"
          data-testid="neuraldeep-auth-sign-in"
          disabled={actionDisabled}
          onClick={run}
        >
          {actionLabel}
        </button>
      ) : null}
      {!providerName ? (
        <p className="provider-auth__caption">
          {t("neuralDeepAuth.enterProviderName")}
        </p>
      ) : null}
      {error ? (
        <p className="settings-error" role="alert">
          {error}
        </p>
      ) : null}
    </div>
  );
}
