import { useLayoutEffect, useRef, useState } from "react";
import {
  isClientDraftSessionId,
  newClientDraftId,
  readClientDraftSessions,
  removeClientDraftSession,
  upsertClientDraftSession,
  type ClientDraftSession,
} from "./draftSessions";

type Input = { draft: string; files: File[] };
type Snapshot = Input & {
  workspaceTab: string;
  sid: string;
  draftId: string;
  cwd: string;
};

/** A saved chat owns its input by id. Only unsent new chats get History rows. */
export function useComposerDrafts(
  sid: string,
  draftId: string,
  cwd: string,
  beforeEdit: Input | null,
  workspaceTab = "",
) {
  const [rows, setRows] = useState(readClientDraftSessions);
  const [draft, setDraft] = useState(
    () => rows.find((r) => r.localId === draftId)?.draftText ?? "",
  );
  const [files, setFiles] = useState<File[]>([]);
  const chats = useRef(new Map<string, Input>());
  const previous = useRef<Snapshot | null>(null);

  // A refused first send leaves the provisional chat open for retry. If the
  // user leaves instead, its input still belongs to the original folder.
  const retry = useRef<{ sid: string; draftId: string; cwd: string } | null>(
    null,
  );

  function stash() {
    const from = previous.current;
    previous.current = null;
    if (!from) return rows;
    if (retry.current?.sid === from.sid) {
      from.draftId = retry.current.draftId;
      from.cwd = retry.current.cwd;
      from.sid = "";
      retry.current = null;
    }
    const { sid, draftId, draft, files, cwd, workspaceTab } = from;
    if (sid) {
      if (draft || files.length) chats.current.set(sid, { draft, files });
      else chats.current.delete(sid);
      return rows;
    }
    if (!draft.trim() && !files.length && !draftId) return rows;
    const next =
      draft.trim() || files.length
        ? upsertClientDraftSession(
            {
              localId: draftId || newClientDraftId(),
              draftText: draft,
              ...(workspaceTab ? { workspaceTab } : {}),
              files,
              cwd,
              updatedAt: new Date().toISOString(),
            },
            rows,
          )
        : removeClientDraftSession(draftId, rows);
    setRows(next);
    return next;
  }

  function show(row?: ClientDraftSession) {
    setDraft(row?.draftText ?? "");
    setFiles(row?.files ?? []);
  }

  // Compare committed owners, not URL events: opening History or Files can
  // change the hash without changing the composer. Swap before the next paint.
  useLayoutEffect(() => {
    const from = previous.current;
    if (from && (from.sid !== sid || from.draftId !== draftId)) {
      const saved = stash();
      const row = saved.find((row) => row.localId === draftId);
      const input = chats.current.get(sid) ?? {
        draft: row?.draftText ?? "",
        files: row?.files ?? [],
      };
      chats.current.delete(sid);
      previous.current = { sid, draftId, cwd, workspaceTab, ...input };
      setDraft(input.draft);
      setFiles(input.files);
      return;
    }
    previous.current = {
      workspaceTab,
      sid,
      draftId,
      cwd,
      ...(beforeEdit ?? { draft, files }),
    };
  });

  function forget(id: string) {
    if (!id) return;
    if (previous.current?.sid === id || previous.current?.draftId === id)
      previous.current = null;
    chats.current.delete(id);
    if (isClientDraftSessionId(id)) {
      removeClientDraftSession(id);
      setRows((current) => current.filter((row) => row.localId !== id));
    }
  }

  function beginFirstSend() {
    previous.current = null;
    // Hide the row during the POST without discarding its persistent copy.
    if (draftId)
      setRows((current) => current.filter((row) => row.localId !== draftId));
  }

  function admitted() {
    const id = retry.current?.sid === sid ? retry.current.draftId : draftId;
    if (retry.current?.sid === sid) retry.current = null;
    if (id) removeClientDraftSession(id);
  }

  function refused(key: string, input: Input, visible: boolean) {
    if (sid) {
      if (!visible) {
        const held = chats.current.get(key);
        chats.current.set(key, {
          draft: [input.draft, held?.draft].filter(Boolean).join("\n\n"),
          files: [...input.files, ...(held?.files ?? [])],
        });
      }
      return;
    }
    const row = {
      localId: draftId || newClientDraftId(),
      cwd,
      draftText: input.draft,
      ...(workspaceTab ? { workspaceTab } : {}),
      files: input.files,
      updatedAt: new Date().toISOString(),
    };
    upsertClientDraftSession(row);
    if (visible) {
      retry.current = { sid: key, draftId: row.localId, cwd };
    } else {
      setRows((current) => [
        row,
        ...current.filter((r) => r.localId !== row.localId),
      ]);
    }
  }

  function renameSession(from: string, to: string) {
    if (previous.current?.sid === from) previous.current.sid = to;
    const held = chats.current.get(from);
    if (held) {
      chats.current.set(to, held);
      chats.current.delete(from);
    }
  }

  return {
    draft,
    setDraft,
    files,
    setFiles,
    rows,
    stash,
    show,
    forget,
    beginFirstSend,
    admitted,
    refused,
    renameSession,
  };
}
