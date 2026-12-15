import type { Dispatch, SetStateAction } from "react";
import { Composer, type QueuedMessage, type QueueMode } from "./Composer";
import type { ContextBreakdown } from "./ContextBreakdownPopover";
import type { GoalActions } from "./GoalPopover";
import type { ProviderUsage } from "./providerUsage";
import type { ServiceTierControl } from "./serviceTier";
import type { SessionGoal } from "./goal";
import type { TokenUsage } from "./types";
import type { ToolsetControl, TurnOverride } from "./sessionSettings";
import type {
  WorkspaceBranchFetch,
  WorkspaceContext,
} from "./workspaceContext";

/**
 * Everything the start screen's composer is given. The hero of the home
 * screen and the dashboard's new-chat dialog both render this one component
 * from this one type, so the two forms cannot drift apart: a control added
 * here appears in both, and a caller that leaves a field out loses the same
 * control in both.
 */
export type HeroComposerProps = {
  value: string;
  attachedFiles?: File[];
  onAttachedFilesChange?: Dispatch<SetStateAction<File[]>>;
  /** Refocuses the empty field when it increments (each New chat). */
  focusEpoch?: number;
  /** Scopes cwd-aware slash commands and mentions; absent on a new chat. */
  sessionId?: string;
  /** The folder the chat runs in: the session's, or the one picked on the
   *  start screen before the first message. */
  workspacePath?: string;
  /** Pristine home (no session): the context ring stays empty. */
  contextIdle: boolean;
  mode: string;
  modes: string[];
  tokenUsage: TokenUsage | null;
  providerUsage?: ProviderUsage | null;
  contextPct?: number;
  maxContextTokens?: number;
  contextBreakdown?: ContextBreakdown | null;
  compactionSettings?:
    | { enabled: boolean; autoEnabled: boolean; threshold: number }
    | undefined;
  onContextCompacted?: (() => void) | undefined;
  llmModels?: string[];
  llmModel?: string;
  onLlmModelChange?: (modelId: string) => void;
  llmModelMultimodal?: boolean;
  llmReasoningLevelsByModel?: Readonly<Record<string, readonly string[]>>;
  llmReasoningLevels?: string[];
  llmReasoning?: string;
  onLlmReasoningChange?: (level: string) => void;
  onModeChange: (mode: string) => void;
  permissionMode?: string;
  configuredPermissionMode?: string;
  onPermissionModeChange?: (mode: string) => void;
  serviceTierControl?: ServiceTierControl | undefined;
  toolsetControl?: ToolsetControl | undefined;
  settingsOverrides?: TurnOverride[];
  goal?: SessionGoal | null;
  goalActions?: GoalActions;
  onChange: (value: string) => void;
  onSend: (text: string, files?: File[]) => void;
  onDocsCommand?: (arg: string) => void;
  onMCPCommand?: () => void;
  onContextRingOpen?: () => void;
  generating?: boolean;
  onStop?: () => void;
  queuedMessages?: QueuedMessage[];
  onQueue?: (text: string, mode: QueueMode, files?: File[]) => void;
  queueMode?: QueueMode;
  onQueueModeChange?: (mode: QueueMode) => void;
  onSetQueuedMode?: (id: string, mode: QueueMode) => void;
  onCancelQueued?: (id: string) => void;
  knownSkillNames?: Set<string>;
  /** Extra class on the portaled pickers, to raise them in the host's layer. */
  pickerLayerClassName?: string;
  /** Open the pickers below the field, for a host that puts it at the top. */
  pickerOpensDown?: boolean;
  workspaceCtx?: WorkspaceContext | null;
  worktreePref?: boolean;
  workspaceLocked?: boolean;
  onWorkspacePickFolder?: (path: string) => void;
  onWorkspacePickBranch?: (branch: string, worktree: boolean) => void;
  onWorkspaceCreateBranch?: ((name: string) => Promise<void>) | undefined;
  onWorkspaceRefreshBranches?:
    | (() => Promise<WorkspaceBranchFetch | null>)
    | undefined;
  onWorktreeToggle?: () => void;
};

/**
 * The start screen's composer: the field, its attachments, the workspace
 * plate and every selector under it. One form, rendered by the hero and by
 * the new-chat dialog.
 */
export function HeroComposer(props: HeroComposerProps) {
  return (
    <Composer
      value={props.value}
      isEmpty={true}
      providerUsage={props.providerUsage ?? null}
      {...(props.attachedFiles !== undefined
        ? { attachedFiles: props.attachedFiles }
        : {})}
      {...(props.onAttachedFilesChange
        ? { onAttachedFilesChange: props.onAttachedFilesChange }
        : {})}
      {...(props.focusEpoch !== undefined
        ? { focusEpoch: props.focusEpoch }
        : {})}
      {...(props.sessionId !== undefined ? { sessionId: props.sessionId } : {})}
      workspacePath={props.workspacePath ?? ""}
      contextIdle={props.contextIdle}
      mode={props.mode}
      modes={props.modes}
      tokenUsage={props.tokenUsage}
      {...(props.contextPct !== undefined
        ? { contextPct: props.contextPct }
        : {})}
      {...(props.maxContextTokens !== undefined
        ? { maxContextTokens: props.maxContextTokens }
        : {})}
      {...(props.contextBreakdown !== undefined
        ? { contextBreakdown: props.contextBreakdown }
        : {})}
      {...(props.compactionSettings !== undefined
        ? { compactionSettings: props.compactionSettings }
        : {})}
      {...(props.onContextCompacted
        ? { onContextCompacted: props.onContextCompacted }
        : {})}
      {...(props.llmModels !== undefined &&
      props.llmModels.length > 0 &&
      props.onLlmModelChange !== undefined
        ? {
            llmModels: props.llmModels,
            llmModel: props.llmModel,
            onLlmModelChange: props.onLlmModelChange,
            llmModelMultimodal: props.llmModelMultimodal,
            ...(props.llmReasoningLevelsByModel !== undefined
              ? { llmReasoningLevelsByModel: props.llmReasoningLevelsByModel }
              : {}),
            ...(props.llmReasoningLevels !== undefined &&
            props.llmReasoningLevels.length > 0 &&
            props.onLlmReasoningChange !== undefined
              ? {
                  llmReasoningLevels: props.llmReasoningLevels,
                  llmReasoning: props.llmReasoning,
                  onLlmReasoningChange: props.onLlmReasoningChange,
                }
              : {}),
          }
        : {})}
      onModeChange={props.onModeChange}
      {...(props.permissionMode !== undefined
        ? { permissionMode: props.permissionMode }
        : {})}
      {...(props.configuredPermissionMode !== undefined
        ? { configuredPermissionMode: props.configuredPermissionMode }
        : {})}
      {...(props.onPermissionModeChange
        ? { onPermissionModeChange: props.onPermissionModeChange }
        : {})}
      {...(props.serviceTierControl
        ? { serviceTierControl: props.serviceTierControl }
        : {})}
      {...(props.toolsetControl
        ? { toolsetControl: props.toolsetControl }
        : {})}
      {...(props.settingsOverrides
        ? { settingsOverrides: props.settingsOverrides }
        : {})}
      {...(props.goalActions
        ? { goal: props.goal ?? null, goalActions: props.goalActions }
        : {})}
      onChange={props.onChange}
      onSend={props.onSend}
      {...(props.onDocsCommand ? { onDocsCommand: props.onDocsCommand } : {})}
      {...(props.onMCPCommand ? { onMCPCommand: props.onMCPCommand } : {})}
      {...(props.onContextRingOpen
        ? { onContextRingOpen: props.onContextRingOpen }
        : {})}
      {...(props.generating === true && props.onStop !== undefined
        ? { generating: true, onStop: props.onStop }
        : {})}
      {...(props.onQueue
        ? {
            queuedMessages: props.queuedMessages ?? [],
            onQueue: props.onQueue,
            ...(props.queueMode ? { queueMode: props.queueMode } : {}),
            ...(props.onQueueModeChange
              ? { onQueueModeChange: props.onQueueModeChange }
              : {}),
            ...(props.onSetQueuedMode
              ? { onSetQueuedMode: props.onSetQueuedMode }
              : {}),
            ...(props.onCancelQueued
              ? { onCancelQueued: props.onCancelQueued }
              : {}),
          }
        : {})}
      {...(props.knownSkillNames
        ? { knownSkillNames: props.knownSkillNames }
        : {})}
      {...(props.pickerLayerClassName
        ? { pickerLayerClassName: props.pickerLayerClassName }
        : {})}
      {...(props.pickerOpensDown
        ? { pickerOpensDown: props.pickerOpensDown }
        : {})}
      {...(props.onWorkspacePickFolder
        ? {
            workspaceCtx: props.workspaceCtx ?? null,
            worktreePref: props.worktreePref ?? false,
            workspaceLocked: props.workspaceLocked ?? false,
            onWorkspacePickFolder: props.onWorkspacePickFolder,
            onWorkspacePickBranch: props.onWorkspacePickBranch,
            onWorkspaceCreateBranch: props.onWorkspaceCreateBranch,
            onWorkspaceRefreshBranches: props.onWorkspaceRefreshBranches,
            onWorktreeToggle: props.onWorktreeToggle,
          }
        : {})}
    />
  );
}
