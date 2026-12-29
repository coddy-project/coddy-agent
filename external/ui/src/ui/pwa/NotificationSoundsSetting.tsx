import { useEffect, useRef, useState, useSyncExternalStore } from "react";
import { useT } from "../i18n/I18nProvider";
import { SwitchField } from "../settings/SwitchField";
import { ATTENTION_KINDS, type AttentionKind } from "./attentionState";
import {
  ALLOWED_SOUND_ACCEPT,
  customSoundsSnapshot,
  loadCustomSounds,
  previewNotificationSound,
  readNotificationSoundsPreference,
  replaceCustomSound,
  resetCustomSound,
  setNotificationSounds,
  subscribeCustomSounds,
  subscribeNotificationSoundsState,
  type CustomSoundMeta,
  type CustomSoundsSnapshot,
  type SoundRefusal,
} from "./notificationSounds";

const EMPTY_SOUNDS: CustomSoundsSnapshot = {};

const REFUSAL_KEY: Record<SoundRefusal, string> = {
  empty: "appearance.notifications.soundError.empty",
  "unsupported-format": "appearance.notifications.soundError.unsupportedFormat",
  "too-large": "appearance.notifications.soundError.tooLarge",
  "too-long": "appearance.notifications.soundError.tooLong",
  unreadable: "appearance.notifications.soundError.unreadable",
  storage: "appearance.notifications.soundError.storage",
};

type RowBusy = "saving" | "resetting";

function SoundActionIcon({ kind }: { kind: "preview" | "change" | "reset" }) {
  return (
    <svg
      width="16"
      height="16"
      viewBox="0 0 24 24"
      fill="none"
      stroke="currentColor"
      strokeWidth="1.8"
      strokeLinecap="round"
      strokeLinejoin="round"
      aria-hidden="true"
      focusable="false"
    >
      {kind === "preview" ? (
        <polygon
          points="7 5 19 12 7 19 7 5"
          fill="currentColor"
          stroke="none"
        />
      ) : kind === "change" ? (
        <path d="M12 16V4m-5 5 5-5 5 5M4 16v4h16v-4" />
      ) : (
        <>
          <path d="M3 12a9 9 0 1 0 3-6.7L3 8" />
          <path d="M3 3v5h5" />
        </>
      )}
    </svg>
  );
}

function SoundRow({
  kind,
  custom,
}: {
  kind: AttentionKind;
  custom: CustomSoundMeta | undefined;
}) {
  const { t } = useT();
  const [busy, setBusy] = useState<RowBusy | null>(null);
  const [errorKey, setErrorKey] = useState<string | null>(null);
  const pendingRef = useRef(false);
  const inputRef = useRef<HTMLInputElement | null>(null);
  const mountedRef = useRef(true);

  useEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
    };
  }, []);

  const eventLabel = t(`appearance.notifications.soundKind.${kind}`);
  const currentName =
    custom?.name ?? t("appearance.notifications.soundDefault");
  const previewLabel = t("appearance.notifications.soundPreview", {
    event: eventLabel,
  });
  const changeLabel = t("appearance.notifications.soundChange", {
    event: eventLabel,
  });
  const resetLabel = t("appearance.notifications.soundReset", {
    event: eventLabel,
  });

  const handlePreview = async () => {
    setErrorKey(null);
    const played = await previewNotificationSound(kind);
    if (!played && mountedRef.current) {
      setErrorKey("appearance.notifications.soundError.playback");
    }
  };

  const runChange = async (
    state: RowBusy,
    action: () => ReturnType<typeof resetCustomSound>,
  ) => {
    if (pendingRef.current) return;
    pendingRef.current = true;
    setErrorKey(null);
    setBusy(state);
    try {
      const result = await action();
      if (!result.ok && mountedRef.current) {
        setErrorKey(REFUSAL_KEY[result.refusal]);
      }
    } finally {
      pendingRef.current = false;
      if (mountedRef.current) setBusy(null);
    }
  };

  return (
    <li
      className="appearance-sound-row"
      data-testid={`appearance-sound-row-${kind}`}
    >
      <div className="appearance-sound-row-main">
        <div className="appearance-sound-info">
          <span className="appearance-sound-event">{eventLabel}</span>
          <span
            className="appearance-sound-current"
            title={currentName}
            data-testid={`appearance-sound-name-${kind}`}
          >
            {currentName}
          </span>
        </div>
        <div className="appearance-sound-actions">
          <button
            type="button"
            className="settings-btn settings-btn-icon appearance-sound-btn"
            title={previewLabel}
            aria-label={previewLabel}
            disabled={busy !== null}
            data-testid={`appearance-sound-preview-${kind}`}
            onClick={() => void handlePreview()}
          >
            <SoundActionIcon kind="preview" />
          </button>
          <button
            type="button"
            className="settings-btn settings-btn-icon appearance-sound-btn"
            title={changeLabel}
            aria-label={changeLabel}
            disabled={busy !== null}
            aria-busy={busy === "saving"}
            data-testid={`appearance-sound-change-${kind}`}
            onClick={() => inputRef.current?.click()}
          >
            <SoundActionIcon kind="change" />
          </button>
          <button
            type="button"
            className="settings-btn settings-btn-icon appearance-sound-btn"
            title={resetLabel}
            aria-label={resetLabel}
            disabled={!custom || busy !== null}
            aria-busy={busy === "resetting"}
            data-testid={`appearance-sound-reset-${kind}`}
            onClick={() =>
              void runChange("resetting", () => resetCustomSound(kind))
            }
          >
            <SoundActionIcon kind="reset" />
          </button>
          <input
            ref={inputRef}
            type="file"
            accept={ALLOWED_SOUND_ACCEPT}
            hidden
            data-testid={`appearance-sound-input-${kind}`}
            onChange={(event) => {
              const file = event.currentTarget.files?.[0];
              event.currentTarget.value = "";
              if (file) {
                void runChange("saving", () => replaceCustomSound(kind, file));
              }
            }}
          />
        </div>
      </div>
      {busy ? (
        <p
          className="settings-field-desc appearance-sound-status"
          role="status"
          data-testid={`appearance-sound-status-${kind}`}
        >
          {t(
            busy === "saving"
              ? "appearance.notifications.soundSaving"
              : "appearance.notifications.soundResetting",
          )}
        </p>
      ) : errorKey ? (
        <p
          className="settings-field-desc appearance-sound-error"
          role="alert"
          data-testid={`appearance-sound-error-${kind}`}
        >
          {t(errorKey)}
        </p>
      ) : null}
    </li>
  );
}

/**
 * NotificationSoundsSetting renders the independent Notification sounds switch
 * and, while enabled, one compact row per attention kind with preview,
 * browser-local file replacement and per-kind reset.
 */
export function NotificationSoundsSetting() {
  const { t } = useT();
  const soundsOn = useSyncExternalStore(
    subscribeNotificationSoundsState,
    readNotificationSoundsPreference,
    () => false,
  );
  const customSounds = useSyncExternalStore(
    subscribeCustomSounds,
    customSoundsSnapshot,
    () => EMPTY_SOUNDS,
  );

  useEffect(() => {
    if (soundsOn) {
      void loadCustomSounds();
    }
  }, [soundsOn]);

  return (
    <>
      <SwitchField
        checked={soundsOn}
        onChange={setNotificationSounds}
        label={t("appearance.notifications.soundsToggle")}
        description={t("appearance.notifications.soundsHint")}
        dataTestId="appearance-notification-sounds-switch"
      />
      {soundsOn ? (
        <ul
          className="appearance-sound-list"
          data-testid="appearance-sound-list"
        >
          {ATTENTION_KINDS.map((kind) => (
            <SoundRow key={kind} kind={kind} custom={customSounds[kind]} />
          ))}
        </ul>
      ) : null}
    </>
  );
}
