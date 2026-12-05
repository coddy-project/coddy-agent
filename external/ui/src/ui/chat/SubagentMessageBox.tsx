import { useRef, useState, type ComponentProps } from "react";
import { useT } from "../i18n/I18nProvider";
import { Composer } from "./Composer";
import type { SubagentTranscriptMeta } from "./subagentTranscript";

type ToolbarProps = Pick<
  ComponentProps<typeof Composer>,
  | "modes"
  | "llmModels"
  | "llmModelMultimodal"
  | "llmModelImageGen"
  | "tokenUsage"
  | "contextPct"
  | "maxContextTokens"
>;

const noSettingChange = () => {};

// A delegated child takes text through its own route, without changing its
// settings or sending a normal turn. The caller owns its per-session draft.
export function SubagentMessageBox({
  meta,
  draft,
  onDraftChange,
  onSend,
  reasoningLevels,
  ...composerProps
}: ToolbarProps & {
  meta: SubagentTranscriptMeta;
  draft: string;
  onDraftChange: (v: string) => void;
  /** Resolves once the server accepted the text; rejects with its message. */
  onSend: (text: string) => Promise<void>;
  reasoningLevels?: readonly string[] | undefined;
} & Pick<
    ComponentProps<typeof Composer>,
    | "sessionId"
    | "caretToEndEpoch"
    | "expanded"
    | "expandRoomPx"
    | "onExpandedChange"
    | "sessionLoading"
  >) {
  const { t } = useT();
  const pendingRef = useRef(false);
  const [pending, setPending] = useState(false);
  const [error, setError] = useState("");
  const levels = reasoningLevels ?? meta.reasoningChoices ?? [];
  const models = meta.model
    ? composerProps.llmModels?.length
      ? composerProps.llmModels
      : [meta.model]
    : [];
  const send = async (text: string) => {
    if (!text || pendingRef.current || composerProps.sessionLoading) return;
    pendingRef.current = true;
    setPending(true);
    setError("");
    try {
      await onSend(text);
    } catch (err) {
      setError(err instanceof Error ? err.message : String(err));
    } finally {
      pendingRef.current = false;
      setPending(false);
    }
  };

  return (
    <>
      <Composer
        {...composerProps}
        textOnly
        isEmpty={false}
        value={draft}
        onChange={onDraftChange}
        onSend={(text) => void send(text)}
        sessionLoading={pending || composerProps.sessionLoading}
        llmModels={models}
        mode={meta.mode ?? ""}
        onModeChange={noSettingChange}
        onImageGenToggle={noSettingChange}
        serviceTierControl={
          meta.serviceTierChoices?.length
            ? {
                value: meta.serviceTier ?? "",
                choices: meta.serviceTierChoices,
                onChange: noSettingChange,
              }
            : undefined
        }
        toolsetControl={
          meta.toolsetChoices?.length
            ? {
                value: meta.toolset ?? "default",
                choices: meta.toolsetChoices,
                onChange: noSettingChange,
              }
            : undefined
        }
        {...(meta.model ? { llmModel: meta.model } : {})}
        {...(meta.reasoning ? { llmReasoning: meta.reasoning } : {})}
        llmReasoningLevels={
          levels.length ? [...levels] : meta.reasoning ? [meta.reasoning] : []
        }
        {...(meta.permissionMode
          ? { permissionMode: meta.permissionMode }
          : {})}
      />
      {pending ? (
        <div className="subagent-message-status" role="status">
          {t("chat.subagentMessage.sending")}
        </div>
      ) : null}
      {error ? (
        <div className="subagent-message-error" role="alert">
          {error}
        </div>
      ) : null}
    </>
  );
}
