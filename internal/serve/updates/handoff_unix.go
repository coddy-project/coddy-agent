//go:build unix

package updates

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/EvilFreelancer/coddy-agent/internal/platform"
	"github.com/EvilFreelancer/coddy-agent/internal/serve"
	"github.com/EvilFreelancer/coddy-agent/internal/update"
	"github.com/EvilFreelancer/coddy-agent/internal/version"
)

const readyEnvironment = "CODDY_UPDATE_READY_VERSION"
const archiveHealthTimeout = 45 * time.Second

var errProbeNotStopped = errors.New("validation process exit could not be confirmed; automatic restart stopped")
var errRollbackFailed = errors.New("archive rollback failed; automatic restart stopped")

// TakeReadiness consumes the validation environment before any child can inherit
// it. The caller reports over a private pipe after read-only config, build
// availability and bind-only checks, then exits without starting any subsystem.
// This does not test external services or guarantee readiness on the later launch.
func TakeReadiness() (func() error, bool) {
	expected := os.Getenv(readyEnvironment)
	_ = os.Unsetenv(readyEnvironment)
	if expected == "" {
		return nil, false
	}
	syscall.CloseOnExec(3)
	syscall.CloseOnExec(4)
	ready := os.NewFile(3, "update readiness")
	owner := os.NewFile(4, "update owner")
	go func() {
		defer func() { _ = owner.Close() }()
		// EOF means the old process can no longer reap this probe. Stop even
		// if subsystem startup has not yet reached the readiness callback.
		_, _ = io.Copy(io.Discard, owner)
		_ = syscall.Kill(os.Getpid(), syscall.SIGTERM)
	}()
	return func() error {
		defer func() { _ = ready.Close() }()
		if strings.TrimPrefix(version.Get(), "v") != expected {
			return fmt.Errorf("replacement version is %s, expected %s", version.Get(), expected)
		}
		_, err := ready.WriteString("ready")
		return err
	}, true
}

// ReplacementSupported is checked before accepting a remote restart. Windows
// helper installs replace the executable only after this process has exited.
func ReplacementSupported() bool { return true }

// Restart checks an archive replacement before relinquishing control to the
// supervisor or execing the selected executable in the foreground.
func (h *Handoff) Restart() error {
	if h.status.Install.Route == update.RouteArchive {
		backup := backupAt(h.exe)
		if err := backup.ValidateBackup(); err != nil {
			return h.validationError(errors.Join(errRollbackFailed, fmt.Errorf("cannot verify the rollback backup after shutdown: %w", err)))
		}
		ctx, cancel := context.WithTimeout(context.Background(), archiveHealthTimeout)
		defer cancel()
		cmd := exec.Command(h.exe, h.args[1:]...)
		cmd.Env = append(append([]string(nil), h.env...), readyEnvironment+"="+strings.TrimPrefix(h.status.Latest, "v"))
		cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
		if err := probeArchive(ctx, cmd, func() error { return h.armStartup(h.exe) }, backup.RestoreBackup); err != nil {
			return h.validationError(err)
		}
	}
	if h.supervised {
		return h.supervisorExit
	}
	return execReplacement(h.exe, h.args, h.env)
}

func execReplacement(exe string, args, env []string) error {
	if !filepath.IsAbs(exe) {
		return errors.New("restart requires an absolute executable path")
	}
	// Use the installation path, never argv[0] or a PATH lookup, for exec.
	cmd := exec.Command(exe)
	cmd.Args, cmd.Env = args, env
	platform.AdaptCommand(cmd)
	return syscall.Exec(cmd.Path, cmd.Args, cmd.Env)
}

func probeArchive(ctx context.Context, cmd *exec.Cmd, accept, restore func() error) error {
	r, w, err := os.Pipe()
	if err != nil {
		return rollback(err, restore)
	}
	defer func() { _ = r.Close(); _ = w.Close() }()
	owner, hold, err := os.Pipe()
	if err != nil {
		return rollback(err, restore)
	}
	defer func() { _ = owner.Close(); _ = hold.Close() }()
	cmd.ExtraFiles = []*os.File{w, owner}
	platform.DetachProcessGroup(cmd)
	platform.AdaptCommand(cmd)
	if err := cmd.Start(); err != nil {
		return rollback(err, restore)
	}
	_ = w.Close()
	_ = owner.Close()
	done := make(chan struct{})
	var waitErr error
	go func() { waitErr = cmd.Wait(); close(done) }()
	ready := make(chan error, 1)
	go func() {
		var msg [5]byte
		_, err := io.ReadFull(r, msg[:])
		if err == nil && string(msg[:]) != "ready" {
			err = errors.New("invalid readiness signal")
		}
		ready <- err
	}()
	// The bind-only child must report success and then exit cleanly. The
	// pipe and wait notifications may be delivered in either order.
	var reported, exited bool
	for !reported || !exited {
		select {
		case err := <-ready:
			if err != nil {
				return resolveValidationFailure(fmt.Errorf("update validation did not report readiness: %w", err), stopValidation(cmd, done, &waitErr), restore)
			}
			reported = true
		case <-done:
			exited = true
			if waitErr != nil {
				var exitErr *exec.ExitError
				var cleanupErr error
				if !errors.As(waitErr, &exitErr) {
					cleanupErr = fmt.Errorf("wait for validation process: %w", waitErr)
				}
				return resolveValidationFailure(fmt.Errorf("update validation failed: %w", waitErr), cleanupErr, restore)
			}
			// The child has exited; disable this select arm while the pipe drains.
			done = nil
		case <-ctx.Done():
			var cleanupErr error
			if !exited {
				cleanupErr = stopValidation(cmd, done, &waitErr)
			}
			return resolveValidationFailure(ctx.Err(), cleanupErr, restore)
		}
	}
	if err := accept(); err != nil {
		return rollback(fmt.Errorf("arm definitive update startup: %w", err), restore)
	}
	return nil
}

func stopValidation(cmd *exec.Cmd, done <-chan struct{}, waitErr *error) error {
	if done == nil {
		return nil
	}
	var termination error
	select {
	case <-done:
	default:
		if err := platform.TerminateProcessGroup(cmd, time.Second); err != nil {
			termination = fmt.Errorf("terminate validation process: %w", err)
		}
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			return errors.Join(termination, errors.New("timed out waiting for validation process"))
		}
	}
	var exitErr *exec.ExitError
	if *waitErr != nil && !errors.As(*waitErr, &exitErr) {
		return errors.Join(termination, fmt.Errorf("wait for validation process: %w", *waitErr))
	}
	return termination
}

func rollback(cause error, restore func() error) error {
	return resolveValidationFailure(cause, nil, restore)
}

func resolveValidationFailure(healthErr, cleanupErr error, restore func() error) error {
	cause := fmt.Errorf("update replacement failed: %w", healthErr)
	var restoreErr error
	if err := restore(); err != nil {
		restoreErr = errors.Join(errRollbackFailed, fmt.Errorf("restore previous executable: %w", err))
	}
	if cleanupErr != nil {
		cleanupErr = errors.Join(errProbeNotStopped, cleanupErr)
	}
	if restoreErr != nil || cleanupErr != nil {
		return errors.Join(cause, cleanupErr, restoreErr)
	}
	slog.Error("update validation failed; restored the previous executable", "error", healthErr)
	return nil
}

func (h *Handoff) validationError(err error) error {
	if h.supervised && (errors.Is(err, errProbeNotStopped) || errors.Is(err, errRollbackFailed)) {
		// systemd's Restart=on-failure and the dispatcher retry a nonzero exit.
		// Keep the errors for logging, but do not launch a competing process.
		return serve.ExitCodeError{Code: 0, Err: err}
	}
	return err
}
