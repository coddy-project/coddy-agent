package update

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
)

// Install synchronously installs expected only if it still names the latest
// official release and that release is signed, newer and usable on this host.
func (s *Service) Install(ctx context.Context, expected string) error {
	return s.InstallWithProgress(ctx, expected, nil)
}

// InstallWithProgress runs Install with an optional synchronous progress
// callback. The callback runs without the Status lock held.
func (s *Service) InstallWithProgress(ctx context.Context, expected string, progress func(stage string, percent int)) error {
	run, err := s.ReserveInstall(expected)
	if err != nil {
		return err
	}
	return run(ctx, progress)
}

// InstallReservation is a one-shot install admitted by ReserveInstall. The
// caller must run it so the shared install lock is released.
type InstallReservation func(context.Context, func(stage string, percent int)) error

// ReserveInstall admits an install before its goroutine starts. The reservation
// blocks checks and other installs immediately and returns the work to run.
func (s *Service) ReserveInstall(expected string) (InstallReservation, error) {
	if !installMu.TryLock() {
		return nil, ErrBusy
	}
	if _, err := s.begin(PhaseInstalling); err != nil {
		installMu.Unlock()
		return nil, err
	}
	var claimed atomic.Bool
	return func(ctx context.Context, progress func(stage string, percent int)) error {
		if !claimed.CompareAndSwap(false, true) {
			return ErrBusy
		}
		defer installMu.Unlock()
		publish := func(stage string, percent int) {
			s.setPercent(percent)
			if progress != nil {
				progress(stage, percent)
			}
		}
		err := s.installLatest(ctx, expected, publish)
		status := s.finish(PhaseInstalled, err)
		if progress != nil {
			progress(status.Phase, status.Percent)
		}
		return err
	}, nil
}

func (s *Service) installLatest(ctx context.Context, expected string, publish func(string, int)) error {
	route := s.route(ctx)
	s.setRoute(route.info)
	if !route.info.CanInstall {
		return fmt.Errorf("%w: %s", ErrInstallRefused, route.info.Reason)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if !stableVersion.MatchString(expected) || CompareSemver(s.opts.CurrentVersion, expected) >= 0 {
		return ErrReleaseChanged
	}
	rel, latest, err := s.fetchLatest(ctx)
	if err != nil {
		return err
	}
	notes := releaseNotes(rel.Body)
	s.setRelease(latest, notes)
	s.saveCache(latest, notes)
	if latest != strings.TrimPrefix(expected, "v") {
		return ErrReleaseChanged
	}
	name, err := route.assetName(s.opts, latest)
	if err != nil {
		return errors.New("the release has no update for this installation")
	}
	asset, err := pickAsset(rel, name)
	if err != nil {
		return errors.New("the release is missing the asset for this installation")
	}
	publish("downloading", 0)
	// The CLI can opt in to an older or fork release. The service always
	// authenticates the official checksum list, even for older tags.
	checksums, err := s.authenticatedChecksums(ctx, rel)
	if err != nil {
		return err
	}
	if _, err := findChecksum(string(checksums), asset.Name); err != nil {
		return errors.New("the signed checksum list does not include this installation's asset")
	}
	data, err := downloadURL(ctx, s.opts.HTTPClient, asset.BrowserDownloadURL, &serviceDownloadProgress{publish: publish})
	if err != nil {
		return publicUpdateError(ctx, "could not download the release asset")
	}
	publish("verifying", 100)
	if err := verifyAssetDigest(checksums, asset.Name, data); err != nil {
		return errors.New("the downloaded asset does not match the signed release checksum")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := route.verifyTarget(); err != nil {
		return errors.New("the executable changed during the update; restart Coddy first")
	}
	publish("installing", 100)
	switch route.info.Route {
	case RoutePackage:
		err = installServicePackage(ctx, route, asset.Name, data)
	case RouteWindows:
		err = s.stageWindowsUpdate(route.dest, asset.Name, data)
	default:
		err = installArchiveWithBackup(route.dest, route.file, asset.Name, data)
	}
	if errors.Is(err, ErrBackupConflict) {
		return ErrBackupConflict
	}
	if err != nil {
		return publicUpdateError(ctx, "could not install the verified release; check installation permissions")
	}
	return nil
}

func installServicePackage(ctx context.Context, route serviceRoute, name string, data []byte) error {
	dir, err := os.MkdirTemp("", "coddy-package-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	file := filepath.Join(dir, name)
	if err := os.WriteFile(file, data, 0o644); err != nil {
		return err
	}
	argv := packageInstallCommand(route.pkg.Manager, file)
	argv = slices.DeleteFunc(argv, func(arg string) bool { return arg == "--allow-downgrades" || arg == "--oldpackage" })
	if argv[0] == "dpkg" {
		argv = slices.Insert(argv, 1, "--refuse-downgrade")
	}
	if err := route.env.Install(ctx, io.Discard, argv[0], argv[1:]...); err != nil {
		return fmt.Errorf("install with %s: %w", argv[0], err)
	}
	return nil
}

func (s *Service) stageWindowsUpdate(dest, name string, data []byte) error {
	body, err := executableFromArchive(data, name)
	if err != nil {
		return err
	}
	staged, err := stageExecutable(dest, body)
	if err != nil {
		return err
	}
	installer := s.opts.windowsInstaller
	if installer == nil {
		installer = scheduleWindowsUpdate
	}
	if err := installer(windowsUpdateRequest{ParentPID: os.Getpid(), StagedPath: staged, TargetPath: dest}); err != nil {
		_ = os.Remove(staged)
		return err
	}
	return nil
}

type serviceDownloadProgress struct {
	publish func(string, int)
	last    int
}

func (p *serviceDownloadProgress) Progress(downloaded, total int64) {
	if total > 0 {
		p.report(min(100, int(downloaded*100/total)))
	}
}

func (p *serviceDownloadProgress) Complete(int64)        { p.report(100) }
func (p *serviceDownloadProgress) Retry(int, int, error) {}

func (p *serviceDownloadProgress) report(percent int) {
	if p.last != percent {
		p.last = percent
		p.publish("downloading", percent)
	}
}
