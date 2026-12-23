package update

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/EvilFreelancer/coddy-agent/internal/platform"
)

type packageProbeResult struct {
	stdout string
	stderr string
	code   int // -1 when the query could not run
}

func runPackageProbe(ctx context.Context, executable string, args ...string) packageProbeResult {
	cmd := exec.CommandContext(ctx, executable, args...)
	cmd.Env = append(cmd.Environ(), "LC_ALL=C")
	platform.AdaptCommand(cmd)
	out, err := cmd.Output()
	res := packageProbeResult{stdout: string(out)}
	if err != nil {
		res.code = -1
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			res.code, res.stderr = exit.ExitCode(), string(exit.Stderr)
		}
	}
	return res
}

type ownership uint8

const (
	probeFailed ownership = iota
	toolAbsent
	fileUnowned
	fileOwned
)

func probeServicePackage(ctx context.Context, env packageEnv, path string) (systemPackage, ownership) {
	if name, cask, ok := homebrewOwner(path); ok {
		return systemPackage{Format: formatBrew, Name: name, Manager: "brew", Cask: cask}, fileOwned
	}
	if env.GOOS != "linux" {
		return systemPackage{}, fileUnowned
	}
	deb, resultDeb := probeDebOwner(ctx, env, path)
	if resultDeb == fileOwned {
		return systemPackage{Format: formatDeb, Name: deb, Manager: packageFrontEnd(env, formatDeb)}, fileOwned
	}
	rpm, resultRPM := probeRPMOwner(ctx, env, path, resultDeb == fileUnowned)
	if resultRPM == fileOwned {
		return systemPackage{Format: formatRPM, Name: rpm, Manager: packageFrontEnd(env, formatRPM)}, fileOwned
	}
	if resultDeb == probeFailed || resultRPM == probeFailed {
		return systemPackage{}, probeFailed
	}
	return systemPackage{}, fileUnowned
}

func packageTool(env packageEnv, name string) (string, ownership) {
	executable, err := env.LookPath(name)
	if err != nil {
		if errors.Is(err, exec.ErrNotFound) || errors.Is(err, os.ErrNotExist) {
			return "", toolAbsent
		}
		return "", probeFailed
	}
	if env.Probe == nil {
		return "", probeFailed
	}
	return executable, fileOwned // The tool itself is available for querying.
}

func probeDebOwner(ctx context.Context, env packageEnv, path string) (string, ownership) {
	bin, state := packageTool(env, "dpkg-query")
	if bin == "" {
		return "", state
	}
	r := env.Probe(ctx, bin, "-S", path)
	switch r.code {
	case 0:
		for line := range strings.SplitSeq(r.stdout, "\n") {
			owners, target, ok := strings.Cut(line, ": ")
			if !ok || filepath.Clean(strings.TrimSpace(target)) != path {
				continue
			}
			first, _, _ := strings.Cut(owners, ",")
			name, _, _ := strings.Cut(strings.TrimSpace(first), ":") // strip architecture
			if packageName.MatchString(name) {
				return name, fileOwned
			}
		}
	case 1:
		if strings.TrimSpace(r.stdout) == "" && strings.TrimSpace(r.stderr) == "dpkg-query: no path found matching pattern "+path {
			return "", fileUnowned
		}
	}
	return "", probeFailed
}

func probeRPMOwner(ctx context.Context, env packageEnv, path string, debConfirmed bool) (string, ownership) {
	bin, state := packageTool(env, "rpm")
	if bin == "" {
		return "", state
	}
	r := env.Probe(ctx, bin, "-qf", "--queryformat", "%{NAME}", path)
	out, diagnostic := strings.TrimSpace(r.stdout), strings.TrimSpace(r.stderr)
	if r.code == 0 && packageName.MatchString(out) {
		return out, fileOwned
	}
	miss := "file " + path + " is not owned by any package"
	if (r.code == 0 || r.code == 1) && ((out == miss && diagnostic == "") || (out == "" && diagnostic == miss)) {
		return "", fileUnowned
	}
	// On Debian an unrelated rpm executable can have no database at all.
	// Do not treat that as a broken native database, but do fail closed if
	// the directory exists with database files or cannot be inspected.
	why := strings.ToLower(diagnostic)
	if debConfirmed && r.code > 0 && out == "" && strings.Contains(why, "cannot open packages database") &&
		!strings.Contains(why, "permission denied") && rpmDatabaseAbsent(ctx, env, bin) {
		return "", fileUnowned
	}
	return "", probeFailed
}

func rpmDatabaseAbsent(ctx context.Context, env packageEnv, bin string) bool {
	r := env.Probe(ctx, bin, "--eval", "%{_dbpath}")
	path := strings.TrimSpace(r.stdout)
	if r.code != 0 || !filepath.IsAbs(path) || strings.ContainsAny(path, "\r\n") {
		return false
	}
	info, err := os.Stat(path)
	if err != nil {
		return errors.Is(err, os.ErrNotExist)
	}
	if !info.IsDir() {
		return false
	}
	dir, err := os.Open(path)
	if err != nil {
		return errors.Is(err, os.ErrNotExist)
	}
	defer func() { _ = dir.Close() }()
	entries, err := dir.Readdirnames(1)
	return len(entries) == 0 && errors.Is(err, io.EOF)
}
