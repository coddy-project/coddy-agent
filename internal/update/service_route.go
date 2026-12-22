package update

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
)

type serviceRoute struct {
	info InstallInfo
	dest string
	file os.FileInfo
	pkg  systemPackage
	env  packageEnv
}

func developmentInstallInfo() InstallInfo {
	return InstallInfo{Route: RouteDev, Reason: "Development and go install builds cannot be updated in place. Install an official release instead."}
}

func containerized() bool {
	for _, key := range []string{"container", "KUBERNETES_SERVICE_HOST"} {
		if os.Getenv(key) != "" {
			return true
		}
	}
	for _, path := range []string{"/.dockerenv", "/run/.containerenv", "/run/systemd/container"} {
		if _, err := os.Stat(path); err == nil {
			return true
		}
	}
	return false
}

func (s *Service) route(ctx context.Context) serviceRoute {
	if !stableVersion.MatchString(s.opts.CurrentVersion) {
		return serviceRoute{info: developmentInstallInfo()}
	}
	inContainer := s.opts.isContainer
	if inContainer == nil {
		inContainer = containerized
	}
	if inContainer() {
		return serviceRoute{info: InstallInfo{
			Route: RouteContainer, Reason: "Update the container image; changes inside the container do not survive recreation.",
			Command: "docker compose pull && docker compose up -d",
		}}
	}
	dest, err := s.executable()
	if err != nil {
		return manualRoute("Cannot locate the running Coddy executable.")
	}
	file, err := os.Lstat(dest)
	if err != nil || !file.Mode().IsRegular() {
		return manualRoute("The running Coddy executable is not a regular file on disk.")
	}
	if s.startupFile == nil || !sameExecutable(file, s.startupFile) {
		return manualRoute("The executable on disk has already changed or could not be verified. Restart Coddy first.")
	}
	if s.opts.GOOS == "darwin" || s.opts.GOOS == "linux" {
		env := defaultPackageEnv()
		if s.opts.packageEnv != nil {
			env = *s.opts.packageEnv
		}
		probe, cancel := context.WithTimeout(ctx, metadataTimeout)
		pkg, owner := probeServicePackage(probe, env, dest)
		probeErr := probe.Err()
		cancel()
		if probeErr != nil || owner == probeFailed {
			return manualRoute("The executable's package ownership could not be verified.")
		}
		if owner == fileOwned {
			return s.packageRoute(env, pkg, dest, file)
		}
		if s.opts.GOOS == "linux" && dest == "/usr/bin/coddy" {
			return manualRoute("The system package that owns /usr/bin/coddy could not be verified.")
		}
	}
	if _, err := AssetFileName("0.0.0", s.opts.GOOS, s.opts.GOARCH); err != nil {
		return manualRoute("This platform does not have a supported release archive.")
	}
	dirPath := filepath.Dir(dest)
	dir, err := os.Stat(dirPath)
	if err != nil || !dir.IsDir() {
		return manualRoute("Cannot verify the executable directory.")
	}
	if runtime.GOOS != "windows" && (dir.Mode().Perm()&0o022 != 0 || file.Mode().Perm()&0o022 != 0) {
		return manualRoute("The executable or its directory is writable by other users.")
	}
	if !canReplaceExecutable(dirPath, dir) {
		return manualRoute("This process cannot write to the executable directory. Update Coddy as the installation owner.")
	}
	if s.opts.GOOS == "windows" {
		return serviceRoute{info: InstallInfo{Route: RouteWindows, CanInstall: true, Reason: "A helper replaces the executable after this process exits."}, dest: dest, file: file}
	}
	return serviceRoute{info: InstallInfo{Route: RouteArchive, CanInstall: true, Reason: "Replace the executable with the official release archive."}, dest: dest, file: file}
}

var packageName = regexp.MustCompile(`^[[:alnum:]][[:alnum:].+_@-]*$`)

func (s *Service) packageRoute(env packageEnv, pkg systemPackage, dest string, file os.FileInfo) serviceRoute {
	info := InstallInfo{Route: RoutePackage}
	if packageName.MatchString(pkg.Name) {
		info.Command = packageUpgradeHint(pkg)
	}
	switch {
	case pkg.Format == formatBrew:
		info.Route, info.Reason = RouteHomebrew, "Homebrew owns the executable. Upgrade it with Homebrew."
	case pkg.Name != "coddy" || env.Geteuid() != 0:
		info.Reason = "Upgrade the executable through its package manager."
	default:
		if _, err := PackageAssetFileName("0.0.0", string(pkg.Format), s.opts.GOARCH); err != nil {
			info.Reason = "This platform does not have a supported release package."
		} else {
			info.CanInstall, info.Reason = true, "Install the official release package with "+pkg.Manager+"."
		}
	}
	return serviceRoute{info: info, dest: dest, file: file, pkg: pkg, env: env}
}

func manualRoute(reason string) serviceRoute {
	return serviceRoute{info: InstallInfo{Route: RouteManual, Reason: reason}}
}

func (s *Service) executable() (string, error) {
	if s.startupPath != "" {
		return s.startupPath, nil
	}
	return serviceExecutable(s.opts.InstallPath)
}

func serviceExecutable(installPath string) (string, error) {
	if dest := strings.TrimSpace(installPath); dest != "" {
		abs, err := filepath.Abs(dest)
		if err != nil {
			return "", err
		}
		return filepath.EvalSymlinks(abs)
	}
	return resolveExecutablePath()
}

// Keep startup I/O to path resolution and stat calls; no package probes or
// file reads on the console's startup path. A later check must never adopt the
// executable another Coddy already installed on disk.
func captureExecutable(installPath string) (string, os.FileInfo) {
	dest, err := serviceExecutable(installPath)
	if err != nil {
		return "", nil
	}
	info, err := os.Lstat(dest)
	if err != nil || !info.Mode().IsRegular() {
		return dest, nil
	}
	if runtime.GOOS == "linux" {
		if runningPath, _ := resolveExecutablePath(); dest == runningPath {
			if running, err := os.Stat("/proc/self/exe"); err == nil {
				return dest, running
			}
		}
	}
	return dest, info
}

func (r serviceRoute) assetName(opts Options, latest string) (string, error) {
	if r.info.Route == RoutePackage {
		return PackageAssetFileName(latest, string(r.pkg.Format), opts.GOARCH)
	}
	return AssetFileName(latest, opts.GOOS, opts.GOARCH)
}

func (r serviceRoute) verifyTarget() error {
	info, err := os.Lstat(r.dest)
	if err != nil {
		return err
	}
	if !sameExecutable(info, r.file) {
		return fmt.Errorf("executable changed during the update; restart Coddy first")
	}
	return nil
}

func sameExecutable(actual, original os.FileInfo) bool {
	return actual.Mode().IsRegular() && actual.Mode() == original.Mode() &&
		actual.Size() == original.Size() && actual.ModTime().Equal(original.ModTime()) && os.SameFile(actual, original)
}
