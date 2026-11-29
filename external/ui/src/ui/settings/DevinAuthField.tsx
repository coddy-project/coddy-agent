import {
  useCallback,
  useEffect,
  useId,
  useLayoutEffect,
  useRef,
  useState,
} from "react";
import { useT } from "../i18n/I18nProvider";
import { responseError } from "../settings/apiError";
import { IconCheck } from "./icons";
import { FieldHint, FieldLabel } from "../settings/FieldHint";
import type { OverrideTexts } from "../settings/settingsSections";

type AuthStatus = {
  connected: boolean;
  source?: string;
  masked?: string;
  email?: string;
};
type DeviceLogin = {
  login_id?: string;
  verification_url?: string;
  status?: string;
  connected?: boolean;
  error?: string;
};

function AuthIcon({ glyph }: { glyph: "open" | "exit" }) {
  return (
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
      <path
        d={
          glyph === "open"
            ? "M14 3h7v7m0-7L10 14m0-9H5a2 2 0 0 0-2 2v12a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2v-5"
            : "M10 4H5v16h5m-1-8h12m-5-5 5 5-5 5"
        }
      />
    </svg>
  );
}

export function DevinAuthField(props: {
  providerName: string;
  proxy?: string;
  hasExplicitKey: boolean;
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
}) {
  const { t } = useT();

  // What the outside primary would do right now. A layout effect so the
  // picker's button and this field never disagree within a paint.
  const name = props.providerName.trim();
  const endpoint = `/coddy/providers/${encodeURIComponent(name)}/devin-auth`;
  const [status, setStatus] = useState<AuthStatus>({ connected: false });
  const [login, setLogin] = useState<DeviceLogin | null>(null);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState("");
  const [paste, setPaste] = useState("");
  const callbackId = useId();
  const captionId = useId();
  const pending = login?.status === "pending";
  const generation = useRef(0);
  const onConnectedChange = props.onConnectedChange;

  useLayoutEffect(() => {
    const managedLogin =
      status.connected &&
      (status.source === "coddy" || status.source === "devin_cli");
    onConnectedChange?.(managedLogin);
  }, [status.connected, status.source, onConnectedChange]);

  useEffect(() => {
    const mine = ++generation.current;
    setStatus({ connected: false });
    setPaste("");
    setLogin(null);
    setLoading(false);
    setError("");
    const controller = new AbortController();
    if (name) {
      void fetch(endpoint, { signal: controller.signal })
        .then(async (response) => {
          if (!response.ok) throw new Error(await responseError(response));
          return (await response.json()) as AuthStatus;
        })
        .then((next) => {
          if (!controller.signal.aborted && mine === generation.current)
            setStatus(next);
        })
        .catch((err: unknown) => {
          if (!controller.signal.aborted && mine === generation.current)
            setError(err instanceof Error ? err.message : String(err));
        });
    }
    return () => {
      controller.abort();
      generation.current++;
    };
  }, [name, endpoint]);

  useEffect(() => {
    if (!login?.login_id || login.status !== "pending") return;
    const controller = new AbortController();
    const mine = generation.current;
    let timer: ReturnType<typeof setTimeout>;
    const poll = async () => {
      try {
        const response = await fetch(
          `${endpoint}/device/${encodeURIComponent(login.login_id!)}`,
          { signal: controller.signal },
        );
        // A restarted server no longer knows the attempt. Transient failures
        // still retry, but a missing attempt needs a fresh sign-in.
        if (!response.ok && response.status !== 404)
          throw new Error(await responseError(response));
        const next: DeviceLogin =
          response.status === 404
            ? { status: "failed", error: await responseError(response) }
            : await response.json();
        if (controller.signal.aborted || mine !== generation.current) return;
        if (next.status === "completed") {
          const account = await fetch(endpoint, { signal: controller.signal })
            .then(async (current) =>
              current.ok
                ? ((await current.json()) as AuthStatus)
                : ({ connected: true, source: "coddy" } as AuthStatus),
            )
            .catch((): AuthStatus => ({ connected: true, source: "coddy" }));
          if (controller.signal.aborted || mine !== generation.current) return;
          generation.current++;
          setError("");
          setStatus(account);
          setLogin(null);
          setLoading(false);
          setPaste("");
        } else if (next.status === "failed") {
          generation.current++;
          setLogin(null);
          setPaste("");
          setLoading(false);
          setError(next.error || t("devinAuth.error.signInFailed"));
        } else {
          if (next.error) setError(next.error);
          timer = setTimeout(() => void poll(), 1000);
        }
      } catch (err) {
        if (controller.signal.aborted || mine !== generation.current) return;
        timer = setTimeout(() => void poll(), 2000);
      }
    };
    timer = setTimeout(() => void poll(), 500);
    return () => {
      controller.abort();
      clearTimeout(timer);
    };
  }, [endpoint, login?.login_id, login?.status, t]);

  const signIn = async () => {
    if (!name || pending || loading || status.connected) return;
    const mine = ++generation.current;
    setLoading(true);
    setError("");
    setLogin(null);
    try {
      const response = await fetch(`${endpoint}/device`, {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify(
          props.proxy === undefined ? {} : { proxy: props.proxy },
        ),
      });
      if (!response.ok) throw new Error(await responseError(response));
      const next = (await response.json()) as DeviceLogin;
      if (mine !== generation.current) return;
      if (!next.login_id || !next.verification_url)
        throw new Error(t("devinAuth.error.incompleteResponse"));
      setLogin(next);
      setLoading(false);
      window.open(next.verification_url, "_blank", "noopener,noreferrer");
    } catch (err) {
      if (mine === generation.current) {
        setLoading(false);
        setError(err instanceof Error ? err.message : String(err));
      }
    }
  };

  const signOut = async () => {
    const mine = ++generation.current;
    setLoading(true);
    setError("");
    setLogin(null);
    try {
      const response = await fetch(endpoint, { method: "DELETE" });
      if (!response.ok) throw new Error(await responseError(response));
      const next = (await response.json()) as AuthStatus;
      if (mine === generation.current) setStatus(next);
    } catch (err) {
      if (mine === generation.current)
        setError(err instanceof Error ? err.message : String(err));
    } finally {
      if (mine === generation.current) setLoading(false);
    }
  };

  const submitPaste = async () => {
    if (!pending || loading || !login?.login_id || !paste.trim()) return;
    const mine = generation.current;
    setError("");
    setLoading(true);
    try {
      const response = await fetch(
        `${endpoint}/device/${encodeURIComponent(login.login_id)}/paste`,
        {
          method: "POST",
          headers: { "Content-Type": "application/json" },
          body: JSON.stringify({ url: paste.trim() }),
        },
      );
      if (!response.ok) throw new Error(await responseError(response));
    } catch (err) {
      // A dropped connection must show why the paste did not arrive, not
      // leave the field silent with an unhandled rejection.
      if (mine === generation.current)
        setError(err instanceof Error ? err.message : String(err));
    } finally {
      if (mine === generation.current) setLoading(false);
    }
  };

  const publish = props.action;
  // A ref keeps `run` the same function across renders, so the effect below
  // publishes only when what the action says or does actually changes. A
  // fresh object every render would be a new state in the picker every
  // render, which is a loop React stops with "maximum update depth".
  const signInRef = useRef(signIn);
  signInRef.current = signIn;
  const run = useCallback(() => void signInRef.current(), []);
  const waiting = loading || pending;
  const actionLabel = waiting ? t("devinAuth.waiting") : t("devinAuth.signIn");
  const actionDisabled = !name || waiting;
  useLayoutEffect(() => {
    if (!publish) return;
    publish(
      status.connected
        ? null
        : {
            label: actionLabel,
            disabled: actionDisabled,
            pending: waiting,
            run,
          },
    );
    return () => publish(null);
  }, [publish, status.connected, actionLabel, actionDisabled, waiting, run]);

  const title = props.texts.second ?? props.texts.primary;
  const description = props.texts.secondDesc ?? props.texts.primaryDesc;
  const compact = props.accountOnly;
  if (props.hideAction && !title && !status.connected && !pending && !error) {
    return null;
  }

  const account = t("devinAuth.connected", {
    account: status.email || status.masked || "Devin",
  });
  const sources: Record<string, string | undefined> = {
    devin_cli: t("devinAuth.source.cli"),
    env: t("devinAuth.source.env"),
    api_key: t("devinAuth.source.key"),
    api_key_command: t("devinAuth.source.command"),
  };
  const externalSource = sources[status.source ?? ""];

  return (
    <div className="settings-row provider-auth" data-testid="devin-auth-field">
      {!compact && title ? (
        <>
          <h3 className="provider-auth__label">
            <FieldLabel label={title} description={description} />
          </h3>
          <p id={captionId} className="provider-auth__caption" role="status">
            {status.connected
              ? externalSource || account
              : pending
                ? t("devinAuth.browserHint")
                : t("devinAuth.signInHint")}
          </p>
        </>
      ) : null}
      {compact && status.connected ? (
        <p className="provider-auth__account" role="status">
          <IconCheck />
          {account}
        </p>
      ) : null}
      {!compact &&
      status.connected &&
      props.hasExplicitKey &&
      !externalSource ? (
        <p className="provider-auth__caption">{t("devinAuth.shadowedByKey")}</p>
      ) : null}
      {pending && login?.verification_url ? (
        <>
          <a
            className="settings-btn provider-auth__action"
            href={login.verification_url}
            target="_blank"
            rel="noopener noreferrer"
          >
            <AuthIcon glyph="open" />
            {t("devinAuth.openSignInPage")}
          </a>
          <div className="provider-auth__remote">
            <div className="settings-label-with-hint">
              <label className="settings-label" htmlFor={callbackId}>
                {t("devinAuth.pasteLabel")}
              </label>
              <FieldHint
                label={t("devinAuth.pasteLabel")}
                text={t("devinAuth.pasteHint")}
              />
            </div>
            <div className="provider-auth__controls">
              <input
                id={callbackId}
                className="provider-picker-input"
                inputMode="url"
                spellCheck={false}
                autoComplete="off"
                autoCapitalize="none"
                placeholder="http://127.0.0.1:…/callback"
                value={paste}
                onChange={(event) => setPaste(event.target.value)}
                onKeyDown={(event) => {
                  if (event.key === "Enter" && !event.nativeEvent.isComposing) {
                    event.preventDefault();
                    void submitPaste();
                  }
                }}
                data-testid="devin-callback-paste"
              />
              <button
                type="button"
                className="settings-btn settings-btn-icon"
                title={t("devinAuth.pasteSubmit")}
                aria-label={t("devinAuth.pasteSubmit")}
                disabled={!paste.trim() || loading}
                onClick={() => void submitPaste()}
                data-testid="devin-paste-submit"
              >
                <IconCheck />
              </button>
            </div>
          </div>
        </>
      ) : null}
      {!props.hideAction && !status.connected && waiting ? (
        <p className="provider-auth__caption" role="status">
          {actionLabel}
        </p>
      ) : null}
      {!compact && status.connected && status.source === "coddy" ? (
        <button
          type="button"
          className="settings-btn provider-auth__action"
          disabled={loading}
          onClick={() => void signOut()}
        >
          <AuthIcon glyph="exit" />
          {t("devinAuth.signOut")}
        </button>
      ) : !compact && !props.hideAction && !status.connected && !waiting ? (
        <button
          type="button"
          className="settings-btn settings-btn-primary provider-auth__action"
          aria-describedby={title ? captionId : undefined}
          data-testid="devin-auth-sign-in"
          disabled={actionDisabled}
          onClick={run}
        >
          <AuthIcon glyph="open" />
          {actionLabel}
        </button>
      ) : null}
      {error ? (
        <p className="settings-error" role="alert">
          {error}
        </p>
      ) : null}
    </div>
  );
}
