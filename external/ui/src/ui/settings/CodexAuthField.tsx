import {
  useCallback,
  useEffect,
  useLayoutEffect,
  useRef,
  useState,
} from "react";
import { copyText } from "../clipboard";
import { IconCheck, IconCopy } from "./icons";
import { responseError } from "./apiError";
import { FieldLabel } from "./FieldHint";
import type { OverrideTexts } from "./settingsSections";
import { useT } from "../i18n/I18nProvider";
import { translate } from "../i18n/i18n";

type AuthStatus = {
  connected: boolean;
  source?: string;
  /**
   * The row the Codex CLI login on the server serves, when this row may not
   * use it: that login is one account and stands in for one codex row.
   */
  cli_login_row?: string;
};

type DeviceLogin = {
  login_id?: string;
  verification_url?: string;
  user_code?: string;
  status?: string;
  error?: string;
};

type Props = {
  providerName: string;
  proxy?: string;
  /** The account's name and description (primary). */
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

const verificationPage = "https://auth.openai.com/codex/device";

function safeVerificationURL(raw: string): string | null {
  try {
    const url = new URL(raw);
    return url.href === verificationPage ? url.href : null;
  } catch {
    return null;
  }
}

export function CodexAuthField(props: Props) {
  const providerName = props.providerName.trim();
  return (
    <CodexAuthRow key={providerName} {...props} providerName={providerName} />
  );
}

function CodexAuthRow(props: Props) {
  const { providerName, onConnectedChange } = props;
  const endpoint = `/coddy/providers/${encodeURIComponent(providerName)}/codex-auth`;
  const [status, setStatus] = useState<AuthStatus>({ connected: false });
  const [login, setLogin] = useState<{
    id: string;
    code: string;
    url: string;
  } | null>(null);
  const [busy, setBusy] = useState(false);
  const [cancelling, setCancelling] = useState(false);
  const [pollVersion, setPollVersion] = useState(0);
  const [refreshRequired, setRefreshRequired] = useState(false);
  const [retry, setRetry] = useState(false);
  const [error, setError] = useState("");
  const statusRead = useRef<AbortController | null>(null);
  const operation = useRef<AbortController | null>(null);
  const cancellingRef = useRef(false);
  const { t } = useT();
  const managed = status.connected && status.source === "coddy";
  const cli = status.connected && status.source === "codex_cli";
  const pending = busy && (!managed || login !== null || refreshRequired);
  // A CLI fallback arriving mid-sign-in must not unlock the picker or start
  // its model discovery while the user is still connecting another account.
  const ready = status.connected && !pending && !refreshRequired;
  const showConnected = props.accountOnly ? ready : status.connected;

  useLayoutEffect(() => {
    onConnectedChange?.(ready);
  }, [ready, onConnectedChange]);

  // Invalidate before a new row can publish actions or receive old responses,
  // even if fetch (or its body reader) doesn't honor the abort signal.
  useLayoutEffect(
    () => () => {
      statusRead.current?.abort();
      operation.current?.abort();
      operation.current = null;
    },
    [],
  );

  useEffect(() => {
    if (!providerName) return;
    const controller = new AbortController();
    statusRead.current = controller;
    void (async () => {
      try {
        const response = await fetch(endpoint, {
          method: "GET",
          signal: controller.signal,
        });
        if (!response.ok) throw new Error(await responseError(response));
        const next = (await response.json()) as AuthStatus;
        if (controller.signal.aborted) return;
        // A CLI login is a fallback and doesn't end a managed sign-in.
        if (
          next.connected &&
          next.source !== "codex_cli" &&
          !cancellingRef.current
        ) {
          operation.current?.abort();
          operation.current = null;
          setLogin(null);
          setBusy(false);
          setError("");
        }
        setStatus(next);
      } catch (err) {
        if (!controller.signal.aborted && !operation.current) {
          setError(err instanceof Error ? err.message : String(err));
        }
      }
    })();
    return () => controller.abort();
  }, [endpoint, providerName]);

  function finish(controller: AbortController) {
    if (controller.signal.aborted) return;
    operation.current = null;
    setLogin(null);
    setBusy(false);
  }

  useEffect(() => {
    const controller = operation.current;
    if (!login || !controller || controller.signal.aborted || cancelling)
      return;
    let timer: ReturnType<typeof setTimeout>;
    const poll = async () => {
      if (controller.signal.aborted) return;
      try {
        const response = await fetch(
          `${endpoint}/device/${encodeURIComponent(login.id)}`,
          {
            method: "GET",
            signal: controller.signal,
          },
        );
        if (!response.ok) {
          throw new Error(
            response.status === 404
              ? translate("codexAuth.error.expired")
              : await responseError(response),
          );
        }
        const next = (await response.json()) as DeviceLogin;
        if (controller.signal.aborted) return;
        if (next.status === "pending") {
          timer = setTimeout(() => void poll(), 1000);
          return;
        }
        if (next.status !== "completed") {
          throw new Error(
            next.error || translate("codexAuth.error.signInFailed"),
          );
        }
        statusRead.current?.abort();
        setStatus({ connected: true, source: "coddy" });
        setError("");
        finish(controller);
      } catch (err) {
        if (controller.signal.aborted) return;
        setError(err instanceof Error ? err.message : String(err));
        setRetry(true);
        finish(controller);
      }
    };
    timer = setTimeout(() => void poll(), 500);
    return () => clearTimeout(timer);
  }, [endpoint, login, cancelling, pollVersion]);

  const signIn = async () => {
    if (!providerName || operation.current || managed || refreshRequired)
      return;
    const controller = new AbortController();
    operation.current = controller;
    setBusy(true);
    setError("");
    setRetry(false);
    try {
      // JSON even without a payload: the server refuses any other content type.
      const response = await fetch(`${endpoint}/device`, {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify(
          props.proxy === undefined ? {} : { proxy: props.proxy },
        ),
        signal: controller.signal,
      });
      if (!response.ok) throw new Error(await responseError(response));
      const next = (await response.json()) as DeviceLogin;
      if (controller.signal.aborted) return;
      if (
        !next.login_id ||
        !next.verification_url ||
        !next.user_code ||
        next.status !== "pending"
      ) {
        throw new Error(translate("codexAuth.error.incompleteResponse"));
      }
      const url = safeVerificationURL(next.verification_url);
      if (!url) throw new Error(translate("codexAuth.error.unsafeURL"));
      setLogin({ id: next.login_id, code: next.user_code, url });
      window.open(url, "_blank", "noopener,noreferrer");
    } catch (err) {
      if (controller.signal.aborted) return;
      setError(err instanceof Error ? err.message : String(err));
      setRetry(true);
      finish(controller);
    }
  };

  const refreshStatus = async (controller: AbortController) => {
    try {
      const response = await fetch(endpoint, {
        method: "GET",
        signal: controller.signal,
      });
      if (!response.ok) throw new Error(await responseError(response));
      const next = (await response.json()) as AuthStatus;
      if (controller.signal.aborted) return;
      setStatus(next);
      setRefreshRequired(false);
    } catch (err) {
      if (!controller.signal.aborted)
        setError(err instanceof Error ? err.message : String(err));
    } finally {
      finish(controller);
    }
  };

  const retryStatus = async () => {
    if (operation.current) return;
    const controller = new AbortController();
    operation.current = controller;
    setBusy(true);
    setError("");
    await refreshStatus(controller);
  };

  const cancelSignIn = async () => {
    if (!login || !operation.current || cancellingRef.current) return;
    // An outstanding poll may already have a response; discard it and let
    // DELETE settle which side won the race with confirmation.
    operation.current.abort();
    const controller = new AbortController();
    operation.current = controller;
    cancellingRef.current = true;
    setCancelling(true);
    setError("");
    try {
      const response = await fetch(
        `${endpoint}/device/${encodeURIComponent(login.id)}`,
        {
          method: "DELETE",
          signal: controller.signal,
        },
      );
      if (controller.signal.aborted) return;
      if (response.status === 204 || response.status === 404) {
        finish(controller);
      } else if (response.status === 409) {
        statusRead.current?.abort();
        setLogin(null);
        setRefreshRequired(true);
        await refreshStatus(controller);
      } else {
        throw new Error(await responseError(response));
      }
    } catch (err) {
      // The attempt may still be active. Keep its controls and resume the poll
      // with the new controller, so the user can retry cancellation or finish.
      if (!controller.signal.aborted) {
        setError(err instanceof Error ? err.message : String(err));
        setPollVersion((version) => version + 1);
      }
    } finally {
      if (!controller.signal.aborted) {
        cancellingRef.current = false;
        setCancelling(false);
      }
    }
  };

  const signOut = async () => {
    if (!managed || operation.current) return;
    const controller = new AbortController();
    operation.current = controller;
    setBusy(true);
    setError("");
    try {
      const response = await fetch(endpoint, {
        method: "DELETE",
        signal: controller.signal,
      });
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

  const publish = props.action;
  const signInRef = useRef(signIn);
  signInRef.current = refreshRequired ? retryStatus : signIn;
  const run = useCallback(() => void signInRef.current(), []);
  const actionLabel = pending
    ? t("codexAuth.waitingForChatGpt")
    : refreshRequired
      ? t("codexAuth.retryStatus")
      : retry
        ? t("codexAuth.retrySignIn")
        : cli
          ? t("codexAuth.signInOwnAccount")
          : t("codexAuth.signInWithChatGpt");
  const actionDisabled = !providerName || busy;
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
    !props.texts.primary
  ) {
    return null;
  }

  return (
    <div className="settings-row provider-auth" data-testid="codex-auth-field">
      {props.texts.primary ? (
        <FieldLabel
          label={props.texts.primary}
          description={props.texts.primaryDesc}
        />
      ) : null}
      {showConnected ? (
        <p className="provider-auth__caption" role="status">
          {cli
            ? t("codexAuth.connected.viaCli")
            : t("codexAuth.connected.withChatGpt")}
        </p>
      ) : null}
      {!props.accountOnly && !status.connected && status.cli_login_row ? (
        <p
          className="provider-auth__caption"
          data-testid="codex-auth-cli-other-row"
        >
          {t("codexAuth.cliLoginOtherRow", { row: status.cli_login_row })}
        </p>
      ) : null}
      {login ? (
        <CodexDeviceCode
          key={login.id}
          code={login.code}
          url={login.url}
          cancelling={cancelling}
          onCancel={() => void cancelSignIn()}
        />
      ) : null}
      {!props.hideAction && pending ? (
        <p className="provider-auth__caption" role="status">
          {actionLabel}
        </p>
      ) : null}
      {!props.accountOnly && managed && !login && !refreshRequired ? (
        <button
          type="button"
          className="settings-btn settings-btn-danger provider-auth__action"
          disabled={busy}
          onClick={() => void signOut()}
        >
          {busy ? t("codexAuth.signingOut") : t("codexAuth.signOut")}
        </button>
      ) : !props.hideAction &&
        !props.accountOnly &&
        !pending &&
        (!status.connected || cli || refreshRequired) ? (
        <button
          type="button"
          className="settings-btn settings-btn-primary provider-auth__action"
          data-testid="codex-auth-sign-in"
          disabled={actionDisabled}
          onClick={run}
        >
          {actionLabel}
        </button>
      ) : null}
      {!providerName ? (
        <p className="provider-auth__caption">
          {t("codexAuth.enterProviderName")}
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

function CodexDeviceCode({
  code,
  url,
  cancelling,
  onCancel,
}: {
  code: string;
  url: string;
  cancelling: boolean;
  onCancel: () => void;
}) {
  const { t } = useT();
  const [copyState, setCopyState] = useState<"" | "copied" | "failed">("");
  const version = useRef(0);
  useLayoutEffect(
    () => () => {
      version.current++;
    },
    [],
  );
  const copy = async () => {
    const current = ++version.current;
    setCopyState("");
    const ok = await copyText(code);
    // Reinsert the announcement in a separate task so repeating a successful
    // copy changes the live region even when the clipboard resolves immediately.
    window.setTimeout(() => {
      if (version.current === current) setCopyState(ok ? "copied" : "failed");
    }, 0);
  };
  return (
    <>
      <div className="provider-auth__device-row">
        <div className="browser-setup-field">
          <input
            className="settings-input browser-setup-value"
            aria-label={t("codexAuth.deviceCode")}
            value={code}
            size={code.length}
            readOnly
            spellCheck={false}
          />
          <span className="browser-setup-actions">
            <button
              type="button"
              className="browser-setup-icon"
              aria-label={t("codexAuth.copyCode")}
              title={t("codexAuth.copyCode")}
              onClick={() => void copy()}
            >
              {copyState === "copied" ? <IconCheck /> : <IconCopy />}
            </button>
          </span>
        </div>
        <a
          className="settings-btn settings-btn-icon"
          href={url}
          target="_blank"
          rel="noopener noreferrer"
          title={t("codexAuth.openSignInPage")}
          aria-label={t("codexAuth.openSignInPage")}
        >
          <svg
            width="15"
            height="15"
            viewBox="0 0 24 24"
            fill="none"
            stroke="currentColor"
            strokeWidth="1.9"
            strokeLinecap="round"
            strokeLinejoin="round"
            aria-hidden="true"
          >
            <path d="M14 3h7v7m0-7L10 14m0-9H5a2 2 0 0 0-2 2v12a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2v-5" />
          </svg>
        </a>
        <button
          type="button"
          className="settings-btn settings-btn-icon"
          title={t("codexAuth.cancel")}
          aria-label={t("codexAuth.cancel")}
          disabled={cancelling}
          onClick={onCancel}
        >
          <svg
            width="15"
            height="15"
            viewBox="0 0 24 24"
            fill="none"
            stroke="currentColor"
            strokeWidth="1.9"
            strokeLinecap="round"
            aria-hidden="true"
          >
            <path d="M5 5l14 14M19 5L5 19" />
          </svg>
        </button>
      </div>
      <span className="sr-only" role="status">
        {copyState === "copied" ? t("providerAuth.codeCopied") : ""}
      </span>
      {copyState === "failed" ? (
        <p className="settings-error" role="alert">
          {t("codexAuth.copyFailed")}
        </p>
      ) : null}
    </>
  );
}
