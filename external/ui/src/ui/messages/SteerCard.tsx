import type { PermissionToolPreview } from "../chat/permissionToolPreview";
import { PaperclipIcon } from "../components/PaperclipIcon";
import { useT } from "../i18n/I18nProvider";
import { appNavHrefSession } from "../scheduler/hashRoute";
import { agentTaskName, taskTitle } from "../tasks/taskStatus";
import type { BackgroundTask } from "../tasks/types";
import { CodeBlockCopyButton } from "./CodeBlockCopyButton";
import { AgentPrompt } from "./SpawnAgentCard";

// Keep the full field preview for unknown arguments, duplicate keys and partial calls.
export function steerDetails(preview: PermissionToolPreview) {
  if (preview.kind !== "fields") return null;
  let sessionId = "";
  let message = "";
  const files: string[] = [];
  const seen = new Set<string>();
  for (const { key, value } of preview.entries) {
    if (seen.has(key)) return null;
    seen.add(key);
    if (key === "session_id" && value.kind === "string")
      sessionId = value.value.trim();
    else if (key === "message" && value.kind === "string")
      message = value.value;
    else if (key === "files" && value.kind === "array") {
      for (const item of value.items) {
        if (item.kind !== "string" || !item.value.trim()) return null;
        files.push(item.value);
      }
    } else return null;
  }
  return sessionId && (message.trim() || files.length)
    ? { sessionId, message, files }
    : null;
}

export function SteerCard({
  details,
  task,
  queued,
}: {
  details: NonNullable<ReturnType<typeof steerDetails>>;
  task?: BackgroundTask | undefined;
  queued: boolean;
}) {
  const { t } = useT();
  const { sessionId, message, files } = details;
  const title = task ? taskTitle(task) : "";
  const hasMessage = !!message.trim();
  const label = t(hasMessage ? "toolField.message" : "toolField.files");
  const heading =
    task && title && title !== agentTaskName(task) ? title : label;
  return (
    <section
      className="bgtask-card is-readonly steer-card"
      data-testid="steer-card"
      aria-label={label}
    >
      <div className="bgtask-card-summary">
        <div className="bgtask-card-head">
          <span className="bgtask-card-label" title={heading}>
            {heading}
          </span>
          {hasMessage && (
            <CodeBlockCopyButton
              textToCopy={message}
              ariaLabel={t("messages.copyMessage")}
              dataTestId="tool-preview-copy"
            />
          )}
        </div>
        {hasMessage && <AgentPrompt body={message} label={label} />}
        {files.length > 0 && (
          <ul
            className="tool-field-list tool-field-list--inline"
            aria-label={t("toolField.files")}
          >
            {files.map((file, i) => (
              <li key={i}>
                <PaperclipIcon /> {file}
              </li>
            ))}
          </ul>
        )}
        {(queued || task) && (
          <div className="bgtask-card-meta">
            {queued && (
              <span className="steer-receipt">
                <span className="bgtask-dot bgtask-dot--success" aria-hidden />
                {t("toolPreview.steerQueued")}
              </span>
            )}
            <a
              className="bgtask-card-transcript"
              href={appNavHrefSession(sessionId)}
              title={sessionId}
              aria-label={t("tasks.openTranscriptAria", {
                label: title || sessionId,
              })}
            >
              {t("tasks.openTranscript")}
            </a>
          </div>
        )}
      </div>
    </section>
  );
}
