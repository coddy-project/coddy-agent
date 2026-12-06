import {
  useCallback,
  useEffect,
  useLayoutEffect,
  useRef,
  useState,
} from "react";
import { useT } from "../i18n/I18nProvider";
import { CursorTeamUsage } from "./CursorTeamUsage";
import { responseError } from "./apiError";
import { FieldLabel } from "./FieldHint";
import type { OverrideTexts } from "./settingsSections";

type Login = {
  login_id?: string;
  verification_url?: string;
  status?: string;
  connected?: boolean;
  email?: string;
  error?: string;
};
type Action = {
  label: string;
  disabled: boolean;
  pending: boolean;
  run: () => void;
};

async function read<T>(response: Response): Promise<T> {
  if (!response.ok) throw new Error(await responseError(response));
  return response.json() as Promise<T>;
}

export function CursorAuthField(props: {
  providerName: string;
  proxy?: string;
  texts: OverrideTexts;
  action?: (state: Action | null) => void;
  hideAction?: boolean;
  accountOnly?: boolean;
  onConnectedChange?: (connected: boolean) => void;
}) {
  const { t } = useT();
  const name = props.providerName.trim();
  const endpoint = `/coddy/providers/${encodeURIComponent(name)}/cursor-auth`;
  const query =
    props.proxy === undefined
      ? ""
      : `?proxy=${encodeURIComponent(props.proxy)}`;
  const [connected, setConnected] = useState(false);
  const [email, setEmail] = useState("");
  const [login, setLogin] = useState<Login | null>(null);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState("");
  const [statusRefresh, setStatusRefresh] = useState(0);
  const generation = useRef(0);
  const statusRequest = useRef(0);
  const statusIdentity = useRef({ name, endpoint });
  const onConnectedChange = props.onConnectedChange;
  useLayoutEffect(
    () => onConnectedChange?.(connected),
    [connected, onConnectedChange],
  );
  useEffect(() => {
    const identityChanged =
      statusIdentity.current.name !== name ||
      statusIdentity.current.endpoint !== endpoint;
    if (identityChanged) {
      statusIdentity.current = { name, endpoint };
      generation.current++;
      setConnected(false);
      setEmail("");
      setLogin(null);
      setError("");
    }
    const mine = ++statusRequest.current;
    const authGeneration = generation.current;
    const loginID = login?.login_id;
    const controller = new AbortController();
    const timer = setTimeout(() => {
      if (!name) return;
      void fetch(endpoint + query, { signal: controller.signal })
        .then(read<{ connected: boolean; email?: string }>)
        .then((status) => {
          if (
            mine === statusRequest.current &&
            authGeneration === generation.current &&
            !loginID
          ) {
            setConnected(status.connected);
            setEmail(status.connected ? status.email || "" : "");
            if (status.connected) setError("");
          }
        })
        .catch((err: unknown) => {
          if (
            !controller.signal.aborted &&
            mine === statusRequest.current &&
            authGeneration === generation.current &&
            !loginID
          )
            setError(err instanceof Error ? err.message : String(err));
        });
    }, 180);
    return () => {
      controller.abort();
      clearTimeout(timer);
      if (mine === statusRequest.current) statusRequest.current++;
    };
  }, [name, endpoint, query, login?.login_id, statusRefresh]);

  useEffect(() => {
    if (!login?.login_id || login.status !== "pending") return;
    const controller = new AbortController();
    const mine = generation.current;
    let timer: ReturnType<typeof setTimeout>;
    let failures = 0;
    const poll = async () => {
      try {
        const response = await fetch(
          `${endpoint}/device/${encodeURIComponent(login.login_id!)}`,
          { signal: controller.signal },
        );
        if (!response.ok) {
          const message = await responseError(response);
          if (response.status < 500) {
            if (mine === generation.current) {
              setLogin(null);
              setError(message);
              setStatusRefresh((refresh) => refresh + 1);
            }
            return;
          }
          throw new Error(message);
        }
        const next = (await response.json()) as Login;
        if (mine !== generation.current) return;
        failures = 0;
        setError("");
        if (next.status === "completed") {
          setConnected(next.connected === true);
          setEmail(next.connected ? next.email || "" : "");
          setLogin(null);
          if (next.connected) setError("");
          else {
            setError(next.error || t("cursorAuth.failed"));
            setStatusRefresh((refresh) => refresh + 1);
          }
        } else if (next.status === "failed") {
          setLogin(null);
          setError(next.error || t("cursorAuth.failed"));
          setStatusRefresh((refresh) => refresh + 1);
        } else timer = setTimeout(() => void poll(), 1000);
      } catch (err) {
        if (!controller.signal.aborted && mine === generation.current) {
          const message = err instanceof Error ? err.message : String(err);
          if (failures >= 4) {
            setLogin(null);
            setError(message);
            setStatusRefresh((refresh) => refresh + 1);
          } else {
            failures++;
            setError(message);
            timer = setTimeout(
              () => void poll(),
              Math.min(1000 * 2 ** failures, 8000),
            );
          }
        }
      }
    };
    timer = setTimeout(() => void poll(), 500);
    return () => {
      controller.abort();
      clearTimeout(timer);
    };
  }, [endpoint, login?.login_id, login?.status, t]);

  const signIn = async () => {
    if (!name || loading || login || connected) return;
    const mine = ++generation.current;
    setLoading(true);
    setError("");
    try {
      const next = await fetch(`${endpoint}/device`, {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify(
          props.proxy === undefined ? {} : { proxy: props.proxy },
        ),
      }).then(read<Login>);
      if (mine !== generation.current) return;
      if (!next.login_id) throw new Error(t("cursorAuth.invalidLink"));
      if (next.status === "completed") {
        setConnected(next.connected === true);
        setEmail(next.connected ? next.email || "" : "");
        setLogin(null);
        if (next.connected) setError("");
        else {
          setError(next.error || t("cursorAuth.failed"));
          setStatusRefresh((refresh) => refresh + 1);
        }
        return;
      }
      if (next.status === "failed") {
        setError(next.error || t("cursorAuth.failed"));
        setStatusRefresh((refresh) => refresh + 1);
        return;
      }
      const url = new URL(next.verification_url || "");
      if (url.protocol !== "https:" || url.hostname !== "cursor.com")
        throw new Error(t("cursorAuth.invalidLink"));
      setLogin(next);
    } catch (err) {
      if (mine === generation.current) {
        const message = err instanceof Error ? err.message : String(err);
        setError(message);
        setStatusRefresh((refresh) => refresh + 1);
      }
    } finally {
      if (mine === generation.current) setLoading(false);
    }
  };
  const signOut = async () => {
    const mine = ++generation.current;
    setLoading(true);
    setError("");
    try {
      const status = await fetch(endpoint + query, { method: "DELETE" }).then(
        read<{ connected: boolean; email?: string }>,
      );
      if (mine === generation.current) {
        setConnected(status.connected);
        setEmail(status.connected ? status.email || "" : "");
      }
    } catch (err) {
      if (mine === generation.current)
        setError(err instanceof Error ? err.message : String(err));
    } finally {
      if (mine === generation.current) setLoading(false);
    }
  };
  const cancel = async () => {
    if (!login?.login_id) return;
    const mine = ++generation.current;
    setLoading(true);
    setError("");
    try {
      const next = await fetch(
        `${endpoint}/device/${encodeURIComponent(login.login_id)}`,
        { method: "DELETE" },
      ).then(read<Login>);
      if (mine === generation.current) {
        setLogin(null);
        if (next.connected) {
          setConnected(true);
          setEmail(next.email || "");
          setError("");
        }
      }
    } catch (err) {
      if (mine === generation.current)
        setError(err instanceof Error ? err.message : String(err));
    } finally {
      if (mine === generation.current) setLoading(false);
    }
  };
  const signInRef = useRef(signIn);
  signInRef.current = signIn;
  const run = useCallback(() => void signInRef.current(), []);
  const pending = loading || !!login;
  const label = pending ? t("cursorAuth.waiting") : t("cursorAuth.signIn");
  const publish = props.action;
  useLayoutEffect(() => {
    if (!publish) return;
    publish(
      connected ? null : { label, disabled: !name || pending, pending, run },
    );
    return () => publish(null);
  }, [publish, connected, label, name, pending, run]);
  if (
    props.hideAction &&
    !props.texts.primary &&
    !connected &&
    !login &&
    !error
  )
    return null;
  return (
    <div className="settings-row provider-auth" data-testid="cursor-auth-field">
      {!props.accountOnly && props.texts.primary ? (
        <FieldLabel
          label={props.texts.primary}
          description={props.texts.primaryDesc}
        />
      ) : null}
      {connected ? (
        <p className="provider-auth__caption" role="status">
          {email
            ? t("cursorAuth.signedInAs", { email })
            : t("cursorAuth.connected")}
        </p>
      ) : null}
      {login?.verification_url ? (
        <>
          <a
            className="settings-btn provider-auth__action"
            href={login.verification_url}
            target="_blank"
            rel="noopener noreferrer"
          >
            {t("cursorAuth.openLink")}
          </a>
          <button
            type="button"
            className="settings-btn provider-auth__action"
            disabled={loading}
            onClick={() => void cancel()}
          >
            {t("cursorAuth.cancel")}
          </button>
        </>
      ) : null}
      {!props.accountOnly && connected && !email ? (
        <p className="provider-auth__caption">{t("cursorUsage.noEmail")}</p>
      ) : null}
      {!props.accountOnly && connected && email ? (
        <CursorTeamUsage
          key={JSON.stringify([endpoint, email, props.proxy])}
          endpoint={endpoint}
          email={email}
          proxy={props.proxy}
        />
      ) : null}
      {!props.accountOnly && connected ? (
        <button
          type="button"
          className="settings-btn provider-auth__action"
          disabled={loading}
          onClick={() => void signOut()}
        >
          {t("cursorAuth.signOut")}
        </button>
      ) : null}
      {!props.hideAction && !connected && !pending ? (
        <button
          type="button"
          className="settings-btn settings-btn-primary provider-auth__action"
          disabled={!name}
          onClick={run}
        >
          {label}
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
