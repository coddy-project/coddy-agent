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
  const generation = useRef(0);
  const queryRef = useRef(query);
  queryRef.current = query;
  const onConnectedChange = props.onConnectedChange;
  useLayoutEffect(
    () => onConnectedChange?.(connected),
    [connected, onConnectedChange],
  );
  useEffect(() => {
    const mine = ++generation.current;
    const controller = new AbortController();
    setConnected(false);
    setEmail("");
    setLogin(null);
    setError("");
    if (name)
      void fetch(endpoint + queryRef.current, { signal: controller.signal })
        .then(read<{ connected: boolean; email?: string }>)
        .then((status) => {
          if (mine === generation.current) {
            setConnected(status.connected);
            setEmail(status.connected ? status.email || "" : "");
          }
        })
        .catch((err: unknown) => {
          if (!controller.signal.aborted && mine === generation.current)
            setError(err instanceof Error ? err.message : String(err));
        });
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
        const next = await fetch(
          `${endpoint}/device/${encodeURIComponent(login.login_id!)}`,
          { signal: controller.signal },
        ).then(read<Login>);
        if (mine !== generation.current) return;
        if (next.status === "completed") {
          setConnected(true);
          setEmail(next.email || "");
          setLogin(null);
        } else if (next.status === "failed") {
          setLogin(null);
          setError(next.error || t("cursorAuth.failed"));
        } else timer = setTimeout(() => void poll(), 1000);
      } catch (err) {
        if (!controller.signal.aborted && mine === generation.current) {
          setError(err instanceof Error ? err.message : String(err));
          timer = setTimeout(() => void poll(), 2000);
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
      const url = new URL(next.verification_url || "");
      if (
        !next.login_id ||
        url.protocol !== "https:" ||
        url.hostname !== "cursor.com"
      )
        throw new Error(t("cursorAuth.invalidLink"));
      setLogin(next);
    } catch (err) {
      if (mine === generation.current)
        setError(err instanceof Error ? err.message : String(err));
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
        <p className="settings-muted" role="status">
          {email
            ? t("cursorAuth.signedInAs", { email })
            : t("cursorAuth.connected")}
        </p>
      ) : null}
      {login?.verification_url ? (
        <>
          <a
            className="settings-btn"
            href={login.verification_url}
            target="_blank"
            rel="noopener noreferrer"
          >
            {t("cursorAuth.openLink")}
          </a>
          <button
            type="button"
            className="settings-btn"
            disabled={loading}
            onClick={() => void cancel()}
          >
            {t("cursorAuth.cancel")}
          </button>
        </>
      ) : null}
      {!props.accountOnly && connected && !email ? (
        <p className="settings-muted">{t("cursorUsage.noEmail")}</p>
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
          className="settings-btn"
          disabled={loading}
          onClick={() => void signOut()}
        >
          {t("cursorAuth.signOut")}
        </button>
      ) : null}
      {!props.hideAction && !connected && !pending ? (
        <button
          type="button"
          className="settings-btn settings-btn-primary"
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
