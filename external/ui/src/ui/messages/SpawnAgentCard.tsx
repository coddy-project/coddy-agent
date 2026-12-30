import {
  type ReactNode,
  useId,
  useLayoutEffect,
  useRef,
  useState,
} from "react";
import type { SpawnAgentDetails } from "../chat/spawnAgentDisplay";
import { useT } from "../i18n/I18nProvider";
import { CodeBlockCopyButton } from "./CodeBlockCopyButton";
import "./SpawnAgentCard.css";

export function AgentMessageCard(props: {
  title: string;
  label: string;
  body: string;
  bodyLabel: string;
  testId?: string;
  children?: ReactNode;
}) {
  const { t } = useT();
  return (
    <section
      className="bgtask-card is-readonly agent-message-card"
      aria-label={props.label}
      data-testid={props.testId}
    >
      <div className="bgtask-card-summary">
        {(props.title || props.body) && (
          <div className="bgtask-card-head">
            <span className="bgtask-card-label">
              {props.title || props.bodyLabel}
            </span>
            {props.body && (
              <CodeBlockCopyButton
                textToCopy={props.body}
                ariaLabel={t("messages.copyMessage")}
                dataTestId="tool-preview-copy"
              />
            )}
          </div>
        )}
        {props.body && (
          <AgentPrompt body={props.body} label={props.bodyLabel} />
        )}
        {props.children}
      </div>
    </section>
  );
}

/**
 * The original request when there is no linked child task, or the launch failed.
 */
export function SpawnAgentCard(props: {
  details: SpawnAgentDetails;
  taskHeading?: boolean;
}) {
  const { t } = useT();
  const body = props.details.prompt || props.details.files;
  const description = props.details.description;
  const bodyLabel = t(
    props.details.prompt ? "messages.spawnAgentPrompt" : "files.title",
  );
  return (
    <AgentMessageCard
      label={t("messages.spawnAgentDetails")}
      title={
        props.taskHeading ||
        description === props.details.agent ||
        description === body
          ? ""
          : description
      }
      body={body ?? ""}
      bodyLabel={bodyLabel}
    >
      {props.details.model || props.details.timeoutSeconds !== undefined ? (
        <div className="spawn-agent-meta" data-testid="spawn-agent-meta">
          {props.details.model ? (
            <div className="spawn-agent-model">{props.details.model}</div>
          ) : null}
          {props.details.model && props.details.reasoning ? (
            <div className="spawn-agent-reasoning">
              {t("messages.spawnAgentReasoning", {
                reasoning:
                  props.details.reasoning.charAt(0).toUpperCase() +
                  props.details.reasoning.slice(1),
              })}
            </div>
          ) : null}
          {props.details.timeoutSeconds !== undefined ? (
            <div
              className="spawn-agent-timeout"
              title={t("messages.spawnAgentTimeoutHint")}
            >
              {t("messages.spawnAgentTimeout", {
                seconds: props.details.timeoutSeconds,
              })}
            </div>
          ) : null}
        </div>
      ) : null}
    </AgentMessageCard>
  );
}

function AgentPrompt({ body, label }: { body: string; label: string }) {
  const { t } = useT();
  const [promptExpanded, setPromptExpanded] = useState(false);
  // More is offered only for what the collapsed box actually cuts off.
  const [promptOverflows, setPromptOverflows] = useState(false);
  const promptRef = useRef<HTMLDivElement | null>(null);
  const promptId = useId();

  useLayoutEffect(() => {
    const el = promptRef.current;
    if (!el || promptExpanded) return;
    const measure = () => setPromptOverflows(el.scrollHeight > el.clientHeight);
    measure();
    if (typeof ResizeObserver === "undefined") return;
    const observer = new ResizeObserver(measure);
    observer.observe(el);
    return () => observer.disconnect();
  }, [body, promptExpanded]);

  const collapsePrompt = () => {
    if (promptRef.current) {
      promptRef.current.scrollTop = 0;
    }
    setPromptExpanded(false);
  };

  return (
    <>
      {body ? (
        <div
          ref={promptRef}
          id={promptId}
          className={[
            "spawn-agent-prompt",
            promptExpanded
              ? "spawn-agent-prompt--scroll"
              : "spawn-agent-prompt--collapsed",
          ].join(" ")}
          aria-label={label}
          aria-expanded={promptExpanded}
        >
          {body}
        </div>
      ) : null}
      {body && (promptOverflows || promptExpanded) ? (
        <button
          type="button"
          className="tool-overflow-toggle spawn-agent-prompt-toggle"
          aria-controls={promptId}
          aria-expanded={promptExpanded}
          onClick={() => {
            if (promptExpanded) {
              collapsePrompt();
            } else {
              setPromptExpanded(true);
            }
          }}
        >
          {promptExpanded ? t("messages.toolLess") : t("messages.toolMore")}
        </button>
      ) : null}
    </>
  );
}
