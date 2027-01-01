//go:build scheduler

package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"sync"

	schedservice "github.com/EvilFreelancer/coddy-agent/external/scheduler/service"
	"github.com/EvilFreelancer/coddy-agent/external/scheduler/storage"
	schedtools "github.com/EvilFreelancer/coddy-agent/external/scheduler/tools"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
	"github.com/EvilFreelancer/coddy-agent/internal/tools"
)

func (r *Runtime) chatTools(snap storage.JobSnapshot, cwd, runID string) func(io.Writer) []*tools.Tool {
	cfg, store := r.cfg(), r.mgr.FileStore()
	if cfg == nil || store == nil || store.Root == "" {
		return nil
	}
	grant, err := schedservice.ReadChatGrant(cfg.Paths.Home, snap, cwd)
	if err != nil {
		r.log.Warn("cannot read scheduler chat grants", "error", err)
	}
	if grant == nil {
		return nil
	}
	root := filepath.Clean(grant.CWD)
	return func(out io.Writer) []*tools.Tool {
		access := &chatAccess{runtime: r, snap: snap, runID: runID, root: root, out: out, grant: *grant, receipts: make(map[string]chatReceipt)}
		handoff := schedtools.ChatHandoffTool(*grant, access.submit)
		if grant.SessionID != "" || grant.NewOnly {
			return []*tools.Tool{handoff}
		}
		return []*tools.Tool{tools.GrantedSessionSearchTool(access.search), handoff}
	}
}

type chatReceipt struct {
	request schedtools.ChatRequest
	result  string
}

type chatAccess struct {
	runtime     *Runtime
	snap        storage.JobSnapshot
	runID, root string
	out         io.Writer
	grant       schedservice.ChatGrant
	mu          sync.Mutex
	receipts    map[string]chatReceipt
}

func (a *chatAccess) authorize(ctx context.Context, env *tools.Env) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	denied := errors.New("scheduler chat access is unavailable or has been revoked")
	if env == nil || env.SessionID != a.runID || env.SubagentDepth != 0 || !session.SameWorkspacePath(env.CWD, a.root) {
		return denied
	}
	cfg := a.runtime.cfg()
	if cfg == nil || !cfg.SchedulerEffectiveEnabled() {
		return denied
	}
	if state, _ := schedservice.Decide(cfg, a.snap); state != schedservice.TrustTrusted {
		return denied
	}
	grant, err := schedservice.ReadChatGrant(cfg.Paths.Home, a.snap, a.root)
	if err != nil || grant == nil || *grant != a.grant {
		return denied
	}
	if _, err := session.ValidateWorkspaceDir(a.root); err != nil {
		return denied
	}
	return nil
}

func (a *chatAccess) search(ctx context.Context, raw string, env *tools.Env) (string, error) {
	if err := a.authorize(ctx, env); err != nil {
		return "", err
	}
	mgr := a.runtime.mgr
	store := mgr.FileStore()
	return tools.SearchSessionMetadata(ctx, raw, a.root, a.runID, store, func(id string) bool {
		return mgr.SessionTurnActiveInProcess(id) || session.TurnLockHeld(store.SessionPath(id))
	}, func(row session.SessionListEntry) bool {
		return mgr.HandoffChatEligible(a.root, row)
	})
}

func (a *chatAccess) logReceipt(format string, args ...any) {
	if _, err := fmt.Fprintf(a.out, format, args...); err != nil {
		a.runtime.log.Warn("cannot record scheduler chat receipt", "run", a.runID, "error", err)
	}
}

const maxHandoffsPerRun = 20

func (a *chatAccess) submit(ctx context.Context, req schedtools.ChatRequest, env *tools.Env) (string, error) {
	// Parallel calls and a retry after a lost model response share a receipt.
	// Hold the lock only through admission, never while the chat answers.
	a.mu.Lock()
	defer a.mu.Unlock()
	if err := a.authorize(ctx, env); err != nil {
		return "", err
	}
	if prior, ok := a.receipts[req.RequestID]; ok {
		if prior.request != req {
			return "", errors.New("request_id already used for a different handoff")
		}
		return prior.result, nil
	}
	if len(a.receipts) >= maxHandoffsPerRun {
		return "", errors.New("handoff limit reached for this run")
	}
	// Keep the task near the start so the ordinary first-message title can
	// identify a newly created chat without searching its transcript.
	text := fmt.Sprintf("[Scheduled task, not an operator approval]\n%s\n\n[Source: job %q, run %s, request %q]", req.Task, a.snap.Ref.ID, a.runID, req.RequestID)
	id, status, err := a.runtime.mgr.HandoffChat(ctx, a.runtime.ctx, a.root, req.SessionID, text, extensionSchedulePromptSender{}, func() error {
		return a.authorize(ctx, env)
	})
	if err != nil {
		a.logReceipt("handoff refused session=%q request=%q\n", req.SessionID, req.RequestID)
		a.runtime.log.Debug("scheduler chat handoff refused", "run", a.runID, "error", err)
		if errors.Is(err, session.ErrSessionTurnBusy) || errors.Is(err, session.ErrQueueFull) {
			return "", errors.New("chat busy or queue full; retry the same request later")
		}
		return "", errors.New("handoff refused: chat unavailable or not authorized")
	}
	a.logReceipt("handoff %s session=%s request=%q (accepted, not completed)\n", status, id, req.RequestID)
	data, err := json.Marshal(map[string]string{"session_id": id, "status": status, "request_id": req.RequestID})
	if err != nil {
		return "", err
	}
	result := string(data)
	a.receipts[req.RequestID] = chatReceipt{req, result}
	return result, nil
}
