package mcp

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/EvilFreelancer/coddy-agent/internal/platform"
)

// stateFileLocks holds one mutex per state file for the whole process, so
// every write of one path queues behind the others whichever TrustStore or
// caller it comes through.
var stateFileLocks sync.Map

// updateStateFile runs one read-modify-write cycle of a state file in the
// coddy home (mcp-trust.json, mcp-overrides.json) against every other writer
// of it. The process-wide mutex of the path covers goroutines; the lock on
// path+".lock" covers the other processes sharing the home - the console,
// coddy serve, coddy mcp trust - which would otherwise replace the file with
// a copy read before another writer's change landed. Readers take neither:
// every write replaces the file whole (writeStateFile).
func updateStateFile(path string, update func() error) error {
	return updateStateFileContext(context.Background(), path, update)
}

// OAuth refreshes hold the lock during a network call. Other requests may
// give up while waiting for either the local mutex or another process.
func updateStateFileContext(ctx context.Context, path string, update func() error) error {
	value, _ := stateFileLocks.LoadOrStore(path, &sync.Mutex{})
	mu := value.(*sync.Mutex)
	if ctx.Done() == nil {
		mu.Lock()
	} else {
		for !mu.TryLock() {
			if err := waitStateLock(ctx); err != nil {
				return err
			}
		}
	}
	defer mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("create %s: %w", filepath.Dir(path), err)
	}
	unlock, err := lockStateFile(ctx, path+".lock")
	if err != nil {
		return err
	}
	defer unlock()
	return update()
}

func lockStateFile(ctx context.Context, path string) (func(), error) {
	if ctx.Done() == nil || !platform.FileLockingAvailable {
		return platform.LockFile(path)
	}
	for {
		unlock, acquired, err := platform.TryLockFile(path)
		if err != nil || acquired {
			return unlock, err
		}
		if err := waitStateLock(ctx); err != nil {
			return nil, err
		}
	}
}

func waitStateLock(ctx context.Context) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(20 * time.Millisecond):
		return ctx.Err()
	}
}

// writeStateFile replaces path with data through a temporary file of its own
// next to it, readable by the operator only: two writers never share a
// temporary, and a reader sees the old file or the new one, never a
// half-written one.
func writeStateFile(path string, data []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".*.tmp")
	if err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}
	tmpPath := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return fmt.Errorf("write %s: %w", path, err)
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return fmt.Errorf("write %s: %w", path, err)
	}
	if err := os.Rename(tmpPath, path); err != nil {
		_ = os.Remove(tmpPath)
		return fmt.Errorf("replace %s: %w", path, err)
	}
	return nil
}
