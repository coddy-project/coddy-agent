import {
  useState,
  useSyncExternalStore,
  type InputHTMLAttributes,
} from "react";
import { IconEye } from "./icons";
import { useT } from "../i18n/I18nProvider";
import { environmentKey, getEnv } from "../env/remoteEnv";

const visibility = new Map<string, boolean>();
const listeners = new Set<() => void>();

export function providerVisibilityKey(name: string): string {
  return JSON.stringify(["provider", environmentKey(getEnv()), name]);
}

export function resetProviderVisibility(name: string): void {
  if (visibility.delete(providerVisibilityKey(name))) {
    listeners.forEach((listener) => listener());
  }
}

export function SecretInput(
  props: InputHTMLAttributes<HTMLInputElement> & {
    children?: React.ReactNode;
    visibilityKey?: string;
    /** The eye button's accessible label when the value is hidden. */
    showLabel?: string;
    /** The eye button's accessible label when the value is shown. */
    hideLabel?: string;
  },
) {
  const [localVisible, setLocalVisible] = useState(false);
  const storedVisible = useSyncExternalStore(
    (listener) => {
      listeners.add(listener);
      return () => {
        listeners.delete(listener);
      };
    },
    () =>
      props.visibilityKey
        ? visibility.get(props.visibilityKey) === true
        : false,
    () => false,
  );
  const visible = props.visibilityKey ? storedVisible : localVisible;
  const setVisible = () => {
    if (props.visibilityKey) {
      visibility.set(props.visibilityKey, !visible);
      listeners.forEach((listener) => listener());
    } else setLocalVisible(!visible);
  };
  const { t } = useT();
  const { children, showLabel, hideLabel, visibilityKey, ...inputProps } =
    props;
  return (
    <div className="settings-secret-input">
      <input
        {...inputProps}
        className={inputProps.className ?? "settings-input"}
        type={visible ? "text" : "password"}
      />
      <button
        type="button"
        className="settings-btn-icon"
        aria-label={
          visible
            ? (hideLabel ?? t("settings.auth.hidePassword"))
            : (showLabel ?? t("settings.auth.showPassword"))
        }
        aria-pressed={visible}
        onClick={setVisible}
      >
        <IconEye off={!visible} />
      </button>
      {props.children}
    </div>
  );
}
