import { useCallback, useRef, useState } from "react";
import {
  readLastWorkspaceDir,
  readWorktreePref,
  writeLastWorkspaceDir,
  writeWorktreePref,
} from "../chat/workspaceCookies";
import { reconcileWorkspaceRecents } from "../chat/workspaceRecents";
import {
  readChatModeCookie,
  writeChatModeCookie,
} from "../chat/chatModeCookie";
import {
  readLlmModelCookie,
  writeLlmModelCookie,
} from "../chat/llmModelCookie";
import { pickDefaultLlmModelForNewChat } from "../chat/llmModelSelection";
import {
  readReasoningCookie,
  writeReasoningCookie,
} from "../chat/reasoningCookie";
import { pickReasoningLevel } from "../chat/reasoningSelection";
import {
  pickServiceTier,
  readServiceTierCookie,
  writeServiceTierCookie,
  type ServiceTierControl,
} from "../chat/serviceTier";
import type { ToolsetControl } from "../chat/sessionSettings";
import type {
  WorkspaceBranchFetch,
  WorkspaceContext,
} from "../chat/workspaceContext";

/**
 * The state of a chat that does not exist yet, held by the surface starting it.
 * The start screen holds one in App; the board's new-chat dialog needs its own,
 * because the board opens over a conversation whose selectors name its model,
 * mode, folder and permission mode, and changing one of them there PATCHes that
 * session. A chat started from the board begins from the browser's defaults and
 * writes back only those defaults and its own state.
 */

/** The part of a `/v1/models` row a new chat chooses from. */
export type NewChatModelRow = {
  id: string;
  reasoningLevels?: readonly string[] | null;
  reasoningDefault?: string | null;
  serviceTierChoices?: readonly string[] | null;
  toolset?: string | null;
  multimodal?: boolean | null;
};

/** A folder or a branch chosen for a chat that has no session yet. */
export type NewChatWorkspacePick = {
  path?: string;
  branch?: string;
  worktree?: boolean;
};

/** What the first send takes from the surface that started the new chat. */
export type NewChatStart = {
  mode: string;
  model: string;
  reasoning: string;
  serviceTier: string;
  serviceTierChoices: string[];
  toolset: string;
  permissionMode: string;
  worktree: boolean;
  workspacePick: NewChatWorkspacePick | null;
  /** The folder the new chat works in, as this surface sees it. */
  folder: string;
  workspaceCtx: WorkspaceContext | null;
};

/** What the defaults are read against: the server's answer, not a session's. */
export type NewChatDeps = {
  backends: string[];
  modelRows: readonly NewChatModelRow[];
  /** The toolset presets the server names, "default" included. */
  toolsetChoices: string[];
  /** The mode a new session starts under, as the server last said it. */
  configuredPermissionMode: string;
  /** Localized words the dialog can show for a failure it causes itself. */
  messages?: { noFolder?: string };
};

export type NewChatSettings = {
  mode: string;
  model: string;
  reasoning: string;
  serviceTier: string;
  toolset: string;
  permissionMode: string;
  worktree: boolean;
};

export type NewChatState = {
  settings: NewChatSettings;
  reasoningLevels: string[];
  multimodal: boolean;
  serviceTierControl: ServiceTierControl | undefined;
  toolsetControl: ToolsetControl | undefined;
  setMode: (value: string) => void;
  setModel: (value: string) => void;
  setReasoning: (value: string) => void;
  setServiceTier: (value: string) => void;
  setToolset: (value: string) => void;
  setPermissionMode: (value: string) => void;
  toggleWorktree: () => void;
  workspacePick: NewChatWorkspacePick | null;
  workspaceCtx: WorkspaceContext | null;
  pickFolder: (path: string) => void;
  pickBranch: (branch: string, worktree: boolean) => void;
  createBranch: (name: string) => Promise<void>;
  refreshBranches: () => Promise<WorkspaceBranchFetch | null>;
  /** Back to the browser's defaults: taken when the board opens. */
  reset: (deps: NewChatDeps) => void;
  /** Follow defaults that arrived late (the model list, the server's mode) for
   *  every choice the operator has not touched in this dialog. */
  sync: (deps: NewChatDeps) => void;
  /** What the first send needs, read at the moment it is sent. */
  start: (deps: NewChatDeps) => NewChatStart;
};

const rowOf = (deps: NewChatDeps, model: string) =>
  deps.modelRows.find((row) => row.id === model);

const levelsOf = (row: NewChatModelRow | undefined) => [
  ...(row?.reasoningLevels ?? []),
];

const tierChoicesOf = (row: NewChatModelRow | undefined) =>
  [...(row?.serviceTierChoices ?? [])].filter((choice) => choice !== "");

/** The new chat of one surface, apart from any conversation open beside it. */
export function useNewChatDialogState(initial: NewChatDeps): NewChatState {
  const depsRef = useRef(initial);
  depsRef.current = initial;

  const defaultsOf = useCallback((deps: NewChatDeps): NewChatSettings => {
    const cookie = readLlmModelCookie();
    const model =
      deps.backends.length > 0
        ? pickDefaultLlmModelForNewChat({ backends: deps.backends, cookie })
        : (cookie ?? "");
    const row = rowOf(deps, model);
    return {
      mode: readChatModeCookie(),
      model,
      reasoning: pickReasoningLevel({
        levels: levelsOf(row),
        cookie: readReasoningCookie(),
        modelDefault: row?.reasoningDefault ?? null,
      }),
      serviceTier: readServiceTierCookie(),
      toolset: row?.toolset ?? "",
      permissionMode: deps.configuredPermissionMode,
      worktree: readWorktreePref(),
    };
  }, []);

  const [settings, setSettings] = useState<NewChatSettings>(() =>
    defaultsOf(depsRef.current),
  );
  const [workspacePick, setWorkspacePick] =
    useState<NewChatWorkspacePick | null>(null);
  const [workspaceCtx, setWorkspaceCtx] = useState<WorkspaceContext | null>(
    null,
  );
  // Every answer that paints the plate takes a ticket, so a slow preview of a
  // folder picked earlier cannot paint over the folder picked after it.
  const ctxGenRef = useRef(0);
  // Which choices the operator made here themselves. A default that arrives
  // late - the model list, the server's configured mode - may fill every other
  // field, never one of these.
  const touchedRef = useRef<Partial<Record<keyof NewChatSettings, boolean>>>(
    {},
  );
  const syncedFolderRef = useRef("");

  const previewFolder = useCallback(async (path: string) => {
    const gen = ++ctxGenRef.current;
    try {
      const res = await fetch(
        "/coddy/workspace/context?path=" + encodeURIComponent(path),
      );
      if (!res.ok) return;
      const ctx = (await res.json()) as WorkspaceContext;
      if (gen !== ctxGenRef.current) return;
      reconcileWorkspaceRecents(ctx);
      setWorkspaceCtx((prev) =>
        // A branch picked for one folder says nothing about another: the
        // answer of a new folder replaces the old plate whole, and only a
        // refresh of the same one keeps the branch the operator chose.
        prev && prev.path === ctx.path && prev.branch
          ? { ...ctx, branch: prev.branch, is_worktree: prev.is_worktree }
          : ctx,
      );
    } catch {
      // The plate keeps what it had; the first send still asks the server.
    }
  }, []);

  const reset = useCallback(
    (deps: NewChatDeps) => {
      depsRef.current = deps;
      touchedRef.current = {};
      syncedFolderRef.current = "";
      setSettings(defaultsOf(deps));
      // The chat under the board hands nothing of its folder to the next one:
      // the dialog opens on the folder this browser picked last, as the start
      // screen does, and on nothing when it never picked one.
      const remembered = readLastWorkspaceDir();
      setWorkspacePick(remembered ? { path: remembered } : null);
      setWorkspaceCtx(null);
      if (remembered) void previewFolder(remembered);
    },
    [defaultsOf, previewFolder],
  );

  const patch = useCallback((next: Partial<NewChatSettings>) => {
    setSettings((prev) => ({ ...prev, ...next }));
  }, []);

  const sync = useCallback(
    (deps: NewChatDeps) => {
      depsRef.current = deps;
      const next = defaultsOf(deps);
      const touched = touchedRef.current;
      setSettings((prev) => {
        // A choice the operator made here outranks a late default, and an empty
        // default from a list that has not arrived says nothing.
        const take = <K extends keyof NewChatSettings>(key: K) =>
          touched[key] || !next[key] ? prev[key] : next[key];
        const merged: NewChatSettings = {
          mode: take("mode"),
          model: take("model"),
          reasoning: take("reasoning"),
          serviceTier: take("serviceTier"),
          toolset: take("toolset"),
          permissionMode: take("permissionMode"),
          worktree: take("worktree"),
        };
        // Nothing moved: keep the same object, so a caller that syncs on every
        // render cannot turn the sync into a render loop.
        return Object.keys(merged).every(
          (key) =>
            merged[key as keyof NewChatSettings] ===
            prev[key as keyof NewChatSettings],
        )
          ? prev
          : merged;
      });
      // The folder follows the same rule: a dialog that opened with nothing
      // chosen takes the folder this browser remembers once it is known.
      const remembered = readLastWorkspaceDir();
      if (remembered && remembered !== syncedFolderRef.current) {
        syncedFolderRef.current = remembered;
        setWorkspacePick((prev) => (prev ? prev : { path: remembered }));
        void previewFolder(remembered);
      }
    },
    [defaultsOf, previewFolder],
  );

  const pickFolder = useCallback(
    (path: string) => {
      writeLastWorkspaceDir(path);
      setWorkspacePick({ path });
      void previewFolder(path);
    },
    [previewFolder],
  );

  const pickBranch = useCallback((branch: string, worktree: boolean) => {
    setWorkspacePick((prev) => ({ ...prev, branch, worktree }));
    setWorkspaceCtx((prev) =>
      prev ? { ...prev, branch, is_worktree: worktree } : prev,
    );
  }, []);

  const ctxPath = workspaceCtx?.path ?? "";

  const createBranch = useCallback(
    async (name: string) => {
      const path = ctxPath || readLastWorkspaceDir();
      if (!path)
        throw new Error(
          depsRef.current.messages?.noFolder || "No folder chosen",
        );
      const res = await fetch(
        "/coddy/workspace/branches?path=" + encodeURIComponent(path),
        {
          method: "POST",
          headers: { "Content-Type": "application/json" },
          body: JSON.stringify({ branch: name }),
        },
      );
      if (!res.ok) {
        let reason = `HTTP ${res.status}`;
        try {
          const body = (await res.json()) as { error?: { message?: string } };
          reason = body?.error?.message || reason;
        } catch {
          /* The status still names the failure. */
        }
        throw new Error(reason);
      }
      const ctx = (await res.json()) as WorkspaceContext;
      ++ctxGenRef.current;
      const branch = ctx.branch || name;
      setWorkspaceCtx({ ...ctx, branch, is_worktree: false });
      setWorkspacePick((prev) => ({ ...prev, path: ctx.path, branch }));
    },
    [ctxPath],
  );

  const refreshBranches =
    useCallback(async (): Promise<WorkspaceBranchFetch | null> => {
      const path = ctxPath || readLastWorkspaceDir();
      if (!path)
        return {
          status: "failed",
          error: depsRef.current.messages?.noFolder ?? "No folder chosen",
        };
      const gen = ++ctxGenRef.current;
      try {
        const res = await fetch(
          "/coddy/workspace/fetch?path=" + encodeURIComponent(path),
          { method: "POST" },
        );
        if (!res.ok) return { status: "failed", error: `HTTP ${res.status}` };
        const body = (await res.json()) as WorkspaceContext & {
          fetch?: WorkspaceBranchFetch;
        };
        const { fetch: outcome, ...ctx } = body;
        if (gen === ctxGenRef.current) {
          setWorkspaceCtx((prev) =>
            prev?.branch
              ? { ...ctx, branch: prev.branch, is_worktree: prev.is_worktree }
              : ctx,
          );
        }
        return outcome ?? null;
      } catch {
        return { status: "failed" };
      }
    }, [ctxPath]);

  const setModel = useCallback((value: string) => {
    const id = value.trim();
    if (!id) return;
    touchedRef.current.model = true;
    touchedRef.current.reasoning = true;
    writeLlmModelCookie(id);
    const row = rowOf(depsRef.current, id);
    setSettings((prev) => ({
      ...prev,
      model: id,
      // The level and the tier follow the model: the browser's pick where the
      // new model offers it, else the model's own default.
      reasoning: pickReasoningLevel({
        levels: levelsOf(row),
        cookie: readReasoningCookie(),
        modelDefault: row?.reasoningDefault ?? null,
      }),
      serviceTier: pickServiceTier(prev.serviceTier, tierChoicesOf(row)),
      toolset: row?.toolset ?? "",
    }));
  }, []);

  const setReasoning = useCallback(
    (value: string) => {
      const level = value.trim();
      if (!level) return;
      touchedRef.current.reasoning = true;
      writeReasoningCookie(level);
      patch({ reasoning: level });
    },
    [patch],
  );

  const setMode = useCallback(
    (value: string) => {
      touchedRef.current.mode = true;
      writeChatModeCookie(value);
      patch({ mode: value });
    },
    [patch],
  );

  const setServiceTier = useCallback(
    (value: string) => {
      touchedRef.current.serviceTier = true;
      writeServiceTierCookie(value);
      patch({ serviceTier: value });
    },
    [patch],
  );

  // "default" is a choice of its own: sent as metadata.toolset, it asks the
  // server for the standard set even when the model names one of its own.
  const setToolset = useCallback(
    (value: string) => {
      const name = value.trim();
      if (!name) return;
      touchedRef.current.toolset = true;
      patch({ toolset: name });
    },
    [patch],
  );

  const setPermissionMode = useCallback(
    (value: string) => {
      const mode = value.trim();
      if (!mode) return;
      touchedRef.current.permissionMode = true;
      patch({ permissionMode: mode });
    },
    [patch],
  );

  const toggleWorktree = useCallback(() => {
    touchedRef.current.worktree = true;
    setSettings((prev) => {
      const next = !prev.worktree;
      writeWorktreePref(next);
      return { ...prev, worktree: next };
    });
    setWorkspaceCtx((prev) =>
      prev ? { ...prev, is_worktree: !prev.is_worktree } : prev,
    );
  }, []);

  const row = rowOf(depsRef.current, settings.model);
  const tierChoices = tierChoicesOf(row);
  const serviceTierControl: ServiceTierControl | undefined = tierChoices.length
    ? {
        value: pickServiceTier(settings.serviceTier, tierChoices) || "default",
        choices: tierChoices,
        onChange: setServiceTier,
      }
    : undefined;
  const toolsetChoices = depsRef.current.toolsetChoices;
  const toolsetControl: ToolsetControl | undefined = toolsetChoices.length
    ? {
        // An untouched chip names what the send will name: the operator's
        // choice, else the model's own preset, else the server's standard set.
        value:
          [settings.toolset, row?.toolset].find(
            (name) => name && toolsetChoices.includes(name),
          ) ?? "default",
        choices: toolsetChoices,
        onChange: setToolset,
      }
    : undefined;

  const start = useCallback(
    (deps: NewChatDeps): NewChatStart => {
      const chatRow = rowOf(deps, settings.model);
      const choices = tierChoicesOf(chatRow);
      const toolset =
        settings.toolset && deps.toolsetChoices.includes(settings.toolset)
          ? settings.toolset
          : "";
      return {
        mode: settings.mode,
        model: settings.model,
        reasoning: settings.reasoning,
        serviceTier: settings.serviceTier,
        serviceTierChoices: choices,
        toolset,
        permissionMode: settings.permissionMode,
        worktree: settings.worktree,
        workspacePick,
        folder: workspacePick?.path ?? workspaceCtx?.path ?? "",
        workspaceCtx,
      };
    },
    [settings, workspacePick, workspaceCtx],
  );

  return {
    settings,
    reasoningLevels: levelsOf(row),
    multimodal: row?.multimodal ?? false,
    serviceTierControl,
    toolsetControl,
    setMode,
    setModel,
    setReasoning,
    setServiceTier,
    setToolset,
    setPermissionMode,
    toggleWorktree,
    workspacePick,
    workspaceCtx,
    pickFolder,
    pickBranch,
    createBranch,
    refreshBranches,
    reset,
    sync,
    start,
  };
}
