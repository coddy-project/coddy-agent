package update

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"
)

const (
	backupBinary    = "coddy.old"
	installedMarker = "installed"
	startupArmed    = "startup-armed"
	startupClaimed  = "startup-claimed"
)

// ErrBackupConflict reports an untrusted backup or another backup operation
// in progress without exposing the executable or backup path.
var ErrBackupConflict = errors.New("the update backup already exists and could not be safely replaced")

type backupAction uint8

const (
	validateBackupOnly backupAction = iota
	discardBackup
	restorePrevious
)

// RestoreBackup atomically restores the previous executable after an archive
// update. It refuses to restore an unrelated or unverified backup.
func RestoreBackup() error {
	return backupOperation(resolveExecutablePath, restoreBackup, "could not restore the previous executable")
}

// RemoveBackup discards the previous executable once the replacement is known
// healthy. The absence of a backup is not an error.
func RemoveBackup() error {
	return backupOperation(resolveExecutablePath, removeBackup, "could not remove the update backup")
}

// RestoreBackup restores the previous binary at this service's install path.
func (s *Service) RestoreBackup() error {
	return backupOperation(s.executable, restoreBackup, "could not restore the previous executable")
}

// RemoveBackup discards the previous binary at this service's install path.
func (s *Service) RemoveBackup() error {
	return backupOperation(s.executable, removeBackup, "could not remove the update backup")
}

// ValidateBackup checks that the current executable has a matching rollback
// copy without modifying either file.
func (s *Service) ValidateBackup() error {
	return backupOperation(s.executable, func(dest string) error {
		return withBackup(dest, validateBackupOnly)
	}, "could not verify the update backup")
}

func backupOperation(executable func() (string, error), op func(string) error, message string) error {
	dest, err := executable()
	if err != nil {
		return errors.New("could not locate the executable for rollback")
	}
	if err := op(dest); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return os.ErrNotExist
		}
		if errors.Is(err, ErrBackupConflict) {
			return ErrBackupConflict
		}
		return errors.New(message)
	}
	return nil
}

func installArchiveWithBackup(dest string, original os.FileInfo, name string, data []byte) error {
	return replaceArchiveWithBackup(dest, original, name, data, (*os.Root).Rename)
}

func replaceArchiveWithBackup(dest string, original os.FileInfo, name string, data []byte, commit func(*os.Root, string, string) error) (err error) {
	body, err := executableFromArchive(data, name)
	if err != nil {
		return err
	}
	if len(body) == 0 {
		return errors.New("release archive contains an empty executable")
	}
	staged, err := stageFile(dest, body, original.Mode().Perm())
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(staged) }()
	root, err := os.OpenRoot(filepath.Dir(dest))
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	base := filepath.Base(dest)
	backup := base + ".update-backup"
	current, err := root.Lstat(base)
	if err != nil || !sameExecutable(current, original) {
		return errors.New("executable changed during the update")
	}
	lock := base + ".update-lock"
	if err := reserveBackup(root, lock); err != nil {
		return err
	}
	next := filepath.Join(lock, "next")
	previous := filepath.Join(lock, "previous")
	published, savedPrevious := false, false
	defer func() {
		if err != nil {
			// Roll back the directory rotation, not the binary: commit is
			// atomic and never changed the executable on failure.
			if published {
				if moveErr := root.Rename(backup, next); moveErr != nil {
					// Do not remove the transaction directory if it is the
					// only place that still has the preceding rollback copy.
					err = errors.Join(err, moveErr)
					return
				}
			}
			if savedPrevious {
				if moveErr := root.Rename(previous, backup); moveErr != nil {
					err = errors.Join(err, moveErr)
					return
				}
			}
		}
		_ = root.RemoveAll(lock)
	}()
	if err := root.Mkdir(next, 0o700); err != nil {
		return err
	}
	old := filepath.Join(next, backupBinary)
	if err := root.Link(base, old); err != nil {
		return err
	}
	linked, err := root.Lstat(old)
	if err != nil || !sameExecutable(linked, original) {
		return errors.New("executable changed while preserving the previous version")
	}
	stagedBase := filepath.Base(staged)
	if err := root.Link(stagedBase, filepath.Join(next, installedMarker)); err != nil {
		return err
	}
	// A manually restarted console may leave a preceding rollback copy.
	// Rotate only a verified one and keep it until the new binary commits.
	if err := manageBackup(root, base, validateBackupOnly, original); err == nil {
		if err := rejectActiveStartup(root, backup); err != nil {
			return err
		}
		if err := root.Rename(backup, previous); err != nil {
			return err
		}
		savedPrevious = true
	} else if !errors.Is(err, os.ErrNotExist) {
		return ErrBackupConflict
	}
	if err := root.Rename(next, backup); err != nil {
		return err
	}
	published = true
	return commit(root, stagedBase, base)
}

func reserveBackup(root *os.Root, lock string) error {
	if err := root.Mkdir(lock, 0o700); err != nil {
		if errors.Is(err, os.ErrExist) {
			return ErrBackupConflict
		}
		return err
	}
	return nil
}

func restoreBackup(dest string) error { return withBackup(dest, restorePrevious) }

func removeBackup(dest string) error {
	err := withBackup(dest, discardBackup)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

func withBackup(dest string, action backupAction) error {
	root, err := os.OpenRoot(filepath.Dir(dest))
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	base := filepath.Base(dest)
	if _, err := root.Lstat(base + ".update-backup"); err != nil {
		return err
	}
	lock := base + ".update-lock"
	if action == validateBackupOnly {
		if _, err := root.Lstat(lock); !errors.Is(err, os.ErrNotExist) {
			return ErrBackupConflict
		}
	} else {
		if err := reserveBackup(root, lock); err != nil {
			return err
		}
		defer func() { _ = root.Remove(lock) }()
	}
	if action != validateBackupOnly {
		if err := rejectActiveStartup(root, base+".update-backup"); err != nil {
			return err
		}
	}
	return manageBackup(root, base, action, nil)
}

func manageBackup(root *os.Root, base string, action backupAction, expected os.FileInfo) error {
	backup := base + ".update-backup"
	dir, err := root.Lstat(backup)
	if err != nil {
		return err
	}
	if !dir.IsDir() || dir.Mode().Perm() != 0o700 || !ownsBackup(dir) {
		return errors.New("update backup is not a trusted private directory")
	}
	old, marker := filepath.Join(backup, backupBinary), filepath.Join(backup, installedMarker)
	oldInfo, oldErr := root.Lstat(old)
	markerInfo, markerErr := root.Lstat(marker)
	target, targetErr := root.Lstat(base)
	if oldErr != nil || markerErr != nil || targetErr != nil ||
		!oldInfo.Mode().IsRegular() || oldInfo.Mode().Perm()&0o022 != 0 || !markerInfo.Mode().IsRegular() ||
		!target.Mode().IsRegular() || !os.SameFile(markerInfo, target) || os.SameFile(oldInfo, target) ||
		(expected != nil && !sameExecutable(target, expected)) {
		return errors.New("update backup does not match the installed executable")
	}
	entries, err := readBackupDirectory(root, backup)
	if err != nil || !validBackupEntries(entries) {
		return errors.New("update backup contains unexpected files")
	}
	switch action {
	case validateBackupOnly:
		return nil
	case restorePrevious:
		if err := root.Rename(old, base); err != nil {
			return fmt.Errorf("restore the previous executable: %w", err)
		}
	case discardBackup:
		if err := root.Remove(old); err != nil {
			return err
		}
	}
	var cleanup error
	for _, entry := range entries {
		if entry == startupArmed || entry == startupClaimed {
			cleanup = errors.Join(cleanup, root.Remove(filepath.Join(backup, entry)))
		}
	}
	return errors.Join(cleanup, root.Remove(marker), root.Remove(backup))
}

func readBackupDirectory(root *os.Root, name string) ([]string, error) {
	dir, err := root.Open(name)
	if err != nil {
		return nil, err
	}
	defer func() { _ = dir.Close() }()
	return dir.Readdirnames(4)
}

const archiveStartupLifetime = 3 * time.Minute

func validBackupEntries(entries []string) bool {
	if len(entries) < 2 || len(entries) > 3 {
		return false
	}
	for _, name := range entries {
		switch name {
		case backupBinary, installedMarker, startupArmed, startupClaimed:
		default:
			return false
		}
	}
	return true
}

func rejectActiveStartup(root *os.Root, backup string) error {
	for _, name := range []string{startupArmed, startupClaimed} {
		info, err := root.Lstat(filepath.Join(backup, name))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil || !info.Mode().IsRegular() || time.Since(info.ModTime()) < archiveStartupLifetime {
			return ErrBackupConflict
		}
	}
	return nil
}

// ArmBackupStartup records permission for one specific launch to use this backup.
func (s *Service) ArmBackupStartup(scope string) error {
	return s.startupBackup(false, func(root *os.Root, base, backup string) error {
		if err := rejectActiveStartup(root, backup); err != nil {
			return err
		}
		for _, name := range []string{startupArmed, startupClaimed} {
			if err := root.Remove(filepath.Join(backup, name)); err != nil && !errors.Is(err, os.ErrNotExist) {
				return err
			}
		}
		path := filepath.Join(backup, startupArmed)
		file, err := root.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if err != nil {
			return err
		}
		_, err = file.WriteString(scope)
		if err = errors.Join(err, file.Close()); err != nil {
			return errors.Join(err, root.Remove(path))
		}
		return nil
	})
}

// ClaimBackupStartup consumes an armed marker once. The caller must already
// own the runtime and keep that ownership until it settles the startup.
func (s *Service) ClaimBackupStartup(scope string) (bool, error) {
	claimed := false
	err := s.startupBackup(true, func(root *os.Root, base, backup string) error {
		armed := filepath.Join(backup, startupArmed)
		match, err := matchStartupMarker(root, armed, scope, true)
		if err != nil || !match {
			return err
		}
		if err := root.Rename(armed, filepath.Join(backup, startupClaimed)); err != nil {
			return err
		}
		claimed = true
		return nil
	})
	if errors.Is(err, os.ErrNotExist) {
		err = nil
	}
	return claimed, err
}

// FinishBackupStartup resolves only the backup claimed by this launch.
func (s *Service) FinishBackupStartup(scope string, healthy bool) error {
	return s.startupBackup(false, func(root *os.Root, base, backup string) error {
		match, err := matchStartupMarker(root, filepath.Join(backup, startupClaimed), scope, false)
		if err != nil {
			return err
		}
		if !match {
			return ErrBackupConflict
		}
		if healthy {
			return manageBackup(root, base, discardBackup, nil)
		}
		return manageBackup(root, base, restorePrevious, nil)
	})
}

func matchStartupMarker(root *os.Root, path, scope string, fresh bool) (bool, error) {
	info, err := root.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if !info.Mode().IsRegular() || info.Mode().Perm() != 0o600 || info.Size() != int64(len(scope)) || (fresh && time.Since(info.ModTime()) >= archiveStartupLifetime) {
		return false, nil
	}
	file, err := root.Open(path)
	if err != nil {
		return false, err
	}
	defer func() { _ = file.Close() }()
	data, err := io.ReadAll(io.LimitReader(file, int64(len(scope))+1))
	return string(data) == scope, err
}

func (s *Service) startupBackup(armedOnly bool, fn func(*os.Root, string, string) error) error {
	return backupOperation(s.executable, func(dest string) error {
		root, err := os.OpenRoot(filepath.Dir(dest))
		if err != nil {
			return err
		}
		defer func() { _ = root.Close() }()
		base := filepath.Base(dest)
		backup := base + ".update-backup"
		lock := base + ".update-lock"
		info, err := root.Lstat(backup)
		if err != nil {
			return err
		}
		if !info.IsDir() || info.Mode().Perm() != 0o700 || !ownsBackup(info) {
			if armedOnly {
				// No trusted marker can exist here. Leave unrelated paths alone.
				return nil
			}
			return ErrBackupConflict
		}
		if armedOnly {
			if _, err := root.Lstat(filepath.Join(backup, startupArmed)); err != nil {
				return err
			}
		}

		if err := reserveBackup(root, lock); err != nil {
			return err
		}
		defer func() { _ = root.Remove(lock) }()
		if err := manageBackup(root, base, validateBackupOnly, nil); err != nil {
			return err
		}
		return fn(root, base, backup)
	}, "could not resolve definitive update startup backup")
}
