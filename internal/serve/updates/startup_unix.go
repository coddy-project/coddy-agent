//go:build unix

package updates

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/EvilFreelancer/coddy-agent/internal/platform"
	"github.com/EvilFreelancer/coddy-agent/internal/serve"
	"github.com/EvilFreelancer/coddy-agent/internal/version"
)

const definitiveStartupTimeout = 45 * time.Second

func (h *Handoff) startupScope(release string) string {
	role := ""
	for _, item := range h.env {
		if v, ok := strings.CutPrefix(item, serve.EnvRole+"="); ok {
			role = v
		}
	}
	data, _ := json.Marshal([]any{h.home, h.args[1:], role, strings.TrimPrefix(release, "v")})
	digest := sha256.Sum256(data)
	return hex.EncodeToString(digest[:])
}

func (h *Handoff) armStartup(exe string) error {
	if h.home == "" {
		return errUpdateRestartUnavailable
	}
	return backupAt(exe).ArmBackupStartup(h.startupScope(h.status.Latest))
}

// GuardStartup is called only after this launch owns its runtime. The guard
// covers errors and timeouts after that point, not failures before Go runs.
func (h *Handoff) GuardStartup(ctx context.Context) (*StartupGuard, error) {
	if h.home == "" {
		return nil, nil
	}
	exe, err := platform.Executable()
	if err != nil {
		return nil, err
	}
	exe, err = filepath.EvalSymlinks(exe)
	if err != nil {
		return nil, err
	}
	return h.guardStartup(ctx, exe, version.Get(), definitiveStartupTimeout)
}

func (h *Handoff) guardStartup(parent context.Context, exe, release string, limit time.Duration) (*StartupGuard, error) {
	scope := h.startupScope(release)
	backup := backupAt(exe)
	claimed, err := backup.ClaimBackupStartup(scope)
	if err != nil || !claimed {
		return nil, err
	}
	ctx, cancel := context.WithCancel(parent)
	guard := &StartupGuard{ctx: ctx, cancel: cancel, handoff: h, exe: exe, resolve: func(ready bool) error { return backup.FinishBackupStartup(scope, ready) }}
	guard.mu.Lock()
	guard.timer = time.AfterFunc(limit, func() { guard.settle(false, context.DeadlineExceeded) })
	guard.mu.Unlock()
	return guard, nil
}

// StartupGuard resolves the archive backup once, while the runtime owner is
// still held. Only Finish may restart, after ordinary shutdown has drained.
type StartupGuard struct {
	mu             sync.Mutex
	ctx            context.Context
	cancel         context.CancelFunc
	timer          *time.Timer
	handoff        *Handoff
	exe            string
	resolve        func(bool) error
	settled, ready bool
	cause, err     error
}

func (g *StartupGuard) Context() context.Context { return g.ctx }

func (g *StartupGuard) Ready() { g.settle(true, nil) }

func (g *StartupGuard) settle(ready bool, cause error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.settled {
		return
	}
	g.settled, g.ready, g.cause = true, ready, cause
	g.timer.Stop()
	g.err = g.resolve(ready)
	if ready {
		if g.err != nil {
			slog.Warn("could not remove the update backup after startup", "error", g.err)
		}
	} else {
		g.cancel()
	}
}

// SettleOnReturn resolves the backup before releasing runtime ownership.
func (g *StartupGuard) SettleOnReturn(err error) {
	if err == nil {
		err = errors.New("replacement stopped before reporting ready")
	}
	g.settle(false, err)
	g.cancel()
}

// Finish returns the supervisor exit status or re-execs the previous binary.
// The caller must release runtime ownership and stop its listeners first.
func (g *StartupGuard) Finish(err error) error {
	g.SettleOnReturn(err)
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.ready {
		return err
	}
	failure := errors.Join(fmt.Errorf("updated Coddy did not become ready: %w", g.cause), err)
	if g.err != nil {
		return g.handoff.validationError(errors.Join(failure, errRollbackFailed, g.err))
	}
	slog.Error("updated Coddy did not become ready; restored the previous executable", "error", failure)
	if g.handoff.supervised {
		return serve.ExitCodeError{Code: serve.ExitRestart, Err: failure}
	}
	return errors.Join(failure, execReplacement(g.exe, g.handoff.args, g.handoff.env))
}
