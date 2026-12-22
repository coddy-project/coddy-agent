package update

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func noServiceTestPackage() *packageEnv {
	return &packageEnv{GOOS: "linux", LookPath: func(string) (string, error) { return "", os.ErrNotExist }}
}

func serviceTestOptions(t *testing.T, dest string) Options {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(dest), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Dir(dest), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dest, []byte("old executable"), 0o755); err != nil {
		t.Fatal(err)
	}
	return Options{
		CurrentVersion: "1.3.70", GOOS: "linux", GOARCH: "amd64", InstallPath: dest,
		isContainer: func() bool { return false },
		packageEnv:  noServiceTestPackage(),
	}
}

func TestServiceInstallRefusedRoutes(t *testing.T) {
	for _, tc := range []struct {
		name, route, command string
		modify               func(*Options)
	}{
		{"development", RouteDev, "", func(o *Options) { o.CurrentVersion += "-dirty" }},
		{"container", RouteContainer, "docker compose pull && docker compose up -d", func(o *Options) { o.isContainer = func() bool { return true } }},
		{"brew", RouteHomebrew, "brew upgrade coddy", func(o *Options) { o.GOOS = "darwin" }},
		{"package as user", RoutePackage, "sudo apt-get install --only-upgrade coddy", func(o *Options) {
			o.packageEnv = &packageEnv{
				GOOS: "linux", Geteuid: func() int { return 1000 },
				LookPath: func(name string) (string, error) { return name, nil },
				Probe: func(_ context.Context, _ string, args ...string) packageProbeResult {
					return packageProbeResult{stdout: "coddy: " + args[1]}
				},
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			if tc.route == RouteHomebrew {
				dir = filepath.Join(dir, "Cellar", "coddy", "1.3.70", "bin")
			}
			opts := serviceTestOptions(t, filepath.Join(dir, "coddy"))
			tc.modify(&opts)
			opts.HTTPClient = &http.Client{Transport: serviceTransport(func(*http.Request) (*http.Response, error) {
				t.Fatal("refused install reached the network")
				return nil, nil
			})}
			svc := NewService(opts, t.TempDir())
			if err := svc.Install(t.Context(), "1.3.71"); !errors.Is(err, ErrInstallRefused) {
				t.Fatalf("Install error = %v", err)
			}
			if s := svc.Status(); s.Phase != PhaseFailed || s.Install.Route != tc.route || s.Install.CanInstall || s.Install.Command != tc.command {
				t.Fatalf("status = %+v", s)
			}
		})
	}
}

func TestServiceRefusesUnwritableArchiveDir(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows uses an ACL-based directory check")
	}
	dir := t.TempDir()
	opts := serviceTestOptions(t, filepath.Join(dir, "coddy"))
	if err := os.Chmod(dir, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
	route := NewService(opts, "").route(t.Context()).info
	if route.Route != RouteManual || route.CanInstall || !strings.Contains(route.Reason, "cannot write") {
		t.Fatalf("unwritable directory route = %+v", route)
	}
}

func TestServiceCheckBoundsMetadataAndRedactsErrors(t *testing.T) {
	const secret = "private-server-data"
	for _, tc := range []struct {
		name, body, want string
		status           int
	}{
		{"HTTP error", secret, "release server returned HTTP 403", 403},
		{"metadata limit", strings.Repeat("x", metadataLimit+1), "release metadata exceeds the size limit", 200},
		{"invalid tag", `{"tag_name":"` + secret + `"}`, "release server did not return a stable release", 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			opts := serviceTestOptions(t, filepath.Join(t.TempDir(), "coddy"))
			opts.HTTPClient = &http.Client{Transport: serviceTransport(func(r *http.Request) (*http.Response, error) {
				if _, ok := r.Context().Deadline(); !ok {
					t.Fatal("release metadata request has no deadline")
				}
				return serviceResponse(tc.status, tc.body), nil
			})}
			svc := NewService(opts, "")
			got, err := svc.Check(t.Context())
			if err == nil || err.Error() != tc.want || got.Error != tc.want {
				t.Fatalf("status = %+v; error = %v", got, err)
			}
		})
	}
}

func TestServiceCacheSanitizesNotesAndRefusesSymlink(t *testing.T) {
	opts := serviceTestOptions(t, filepath.Join(t.TempDir(), "coddy"))
	svc := NewService(opts, t.TempDir())
	const unsafe = "\x1b[31mRelease\x1b[0m\r\nNotes\x07\u009b\u202e"
	svc.saveCache("1.3.71", unsafe)
	if _, notes, _, ok := svc.readCache(); !ok || notes != "Release\nNotes" {
		t.Fatalf("cached notes = %q (found %v)", notes, ok)
	}
	if err := os.Remove(svc.cachePath); err != nil {
		t.Fatal(err)
	}
	original := filepath.Join(t.TempDir(), "foreign-cache")
	if err := os.WriteFile(original, []byte("untouched"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(original, svc.cachePath); err != nil {
		t.Skipf("symlink not available: %v", err)
	}
	svc.saveCache("1.3.72", "newer")
	if got, err := os.Readlink(svc.cachePath); err != nil || got != original {
		t.Fatalf("cache symlink changed: %q, %v", got, err)
	}
	if got, err := os.ReadFile(original); err != nil || string(got) != "untouched" {
		t.Fatalf("symlink target changed: %q, %v", got, err)
	}
}

func TestServiceRevalidatesConfirmationAndSigning(t *testing.T) {
	for _, tc := range []struct {
		name, current, expected, latest, want string
		requests                              int
	}{
		{"new release supersedes confirmation", "1.3.70", "1.3.71", "1.3.72", ErrReleaseChanged.Error(), 1},
		{"old signed range unsigned", "0.9.67", "0.9.70", "0.9.70", "the release is missing its signed checksum list", 1},
		{"downgrade", "1.3.72", "1.3.71", "1.3.71", ErrReleaseChanged.Error(), 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dest := filepath.Join(t.TempDir(), "coddy")
			opts := serviceTestOptions(t, dest)
			opts.CurrentVersion, opts.TargetVersion, opts.Repo = tc.current, tc.expected, "not-the-official/repository"
			hits := 0
			opts.HTTPClient = &http.Client{Transport: serviceTransport(func(r *http.Request) (*http.Response, error) {
				hits++
				if want := "/repos/" + DefaultRepo + "/releases/latest"; r.URL.Path != want {
					t.Fatalf("release path = %q, want %q", r.URL.Path, want)
				}
				name, err := AssetFileName(tc.latest, opts.GOOS, opts.GOARCH)
				if err != nil {
					t.Fatal(err)
				}
				return serviceResponse(200, fmt.Sprintf(`{"tag_name":%q,"assets":[{"name":%q,"browser_download_url":"https://unused.invalid/asset"}]}`, tc.latest, name)), nil
			})}
			svc := NewService(opts, t.TempDir())
			svc.saveCache(tc.expected, "stale release notes")
			if err := svc.Install(t.Context(), tc.expected); err == nil || err.Error() != tc.want || hits != tc.requests {
				t.Fatalf("err = %v, latest requests = %d", err, hits)
			}
			if data, err := os.ReadFile(dest); err != nil || string(data) != "old executable" {
				t.Fatalf("executable changed: %q, %v", data, err)
			}
		})
	}
}

func TestServiceFailedDownloadDoesNotReplaceExecutableOrLeakURL(t *testing.T) {
	var fixture updateFeatureState
	t.Cleanup(fixture.reset)
	if err := fixture.newerSignedReleaseIsAvailable(); err != nil {
		t.Fatal(err)
	}
	opts := fixture.options()
	opts.isContainer = func() bool { return false }
	opts.packageEnv = noServiceTestPackage()
	opts.HTTPClient = &http.Client{Transport: serviceTransport(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path == "/asset" {
			return nil, errors.New("https://example.invalid/asset?secret-token=private")
		}
		return http.DefaultTransport.RoundTrip(r)
	})}
	svc := NewService(opts, "")
	if err := svc.Install(t.Context(), featureReleaseTag); err == nil || err.Error() != "could not download the release asset" {
		t.Fatalf("install error = %v", err)
	}
	if status := svc.Status(); status.Phase != PhaseFailed || status.Error != "could not download the release asset" {
		t.Fatalf("status = %+v", status)
	}
	if data, err := os.ReadFile(fixture.dest); err != nil || string(data) != "the installed build of Coddy" {
		t.Fatalf("executable changed: %q, %v", data, err)
	}
}

func TestServiceReserveInstallAdmitsBeforeRunning(t *testing.T) {
	opts := serviceTestOptions(t, filepath.Join(t.TempDir(), "coddy"))
	opts.HTTPClient = &http.Client{Transport: serviceTransport(func(r *http.Request) (*http.Response, error) {
		return nil, r.Context().Err()
	})}
	svc := NewService(opts, "")
	run, err := svc.ReserveInstall("1.3.71")
	if err != nil {
		t.Fatalf("ReserveInstall: %v", err)
	}
	if status := svc.Status(); status.Phase != PhaseInstalling {
		t.Fatalf("reserved status = %+v", status)
	}
	if _, err := svc.ReserveInstall("1.3.71"); !errors.Is(err, ErrBusy) {
		t.Fatalf("second reservation error = %v, want ErrBusy", err)
	}
	if _, err := svc.Check(t.Context()); !errors.Is(err, ErrBusy) {
		t.Fatalf("check during reservation error = %v, want ErrBusy", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	var terminal int
	if err := run(ctx, func(stage string, _ int) {
		if stage == PhaseInstalled || stage == PhaseFailed {
			terminal++
		}
	}); err == nil {
		t.Fatal("cancelled reserved install succeeded")
	}
	if terminal != 1 {
		t.Fatalf("terminal callbacks = %d, want 1", terminal)
	}
	if _, err := svc.Check(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("check after reservation error = %v, want context.Canceled", err)
	}
}

func TestServiceInstallIsExclusive(t *testing.T) {
	opts := serviceTestOptions(t, filepath.Join(t.TempDir(), "coddy"))
	started, release, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var installErr error
	opts.HTTPClient = &http.Client{Transport: serviceTransport(func(r *http.Request) (*http.Response, error) {
		close(started)
		select {
		case <-release:
			return serviceResponse(503, ""), nil
		case <-r.Context().Done():
			return nil, r.Context().Err()
		}
	})}
	svc := NewService(opts, "")
	go func() {
		defer close(done)
		installErr = svc.Install(t.Context(), "1.3.71")
	}()
	t.Cleanup(func() { close(release); <-done })
	select {
	case <-started:
	case <-done:
		t.Fatalf("install exited before requesting latest: %v", installErr)
	case <-t.Context().Done():
		t.Fatal("install never reached latest release request")
	}
	if status := svc.Status(); status.Phase != PhaseInstalling {
		t.Fatalf("status = %+v", status)
	}
	if err := NewService(opts, "").Install(t.Context(), "1.3.71"); !errors.Is(err, ErrBusy) {
		t.Fatalf("concurrent install = %v", err)
	}
}

func TestArchiveBackupCoversSuccessiveManualRestarts(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("archive rollback is a Unix install route")
	}
	dest := filepath.Join(t.TempDir(), "coddy")
	_ = serviceTestOptions(t, dest)
	for _, version := range []string{"first update", "second update"} {
		current, err := os.Stat(dest)
		if err != nil {
			t.Fatal(err)
		}
		archive, err := tarGzArchive("coddy", []byte(version))
		if err != nil {
			t.Fatal(err)
		}
		if err := installArchiveWithBackup(dest, current, "coddy_linux_amd64.tar.gz", archive); err != nil {
			t.Fatal(err)
		}
	}
	if err := restoreBackup(dest); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(dest); err != nil || string(data) != "first update" {
		t.Fatalf("restored wrong generation: %q, %v", data, err)
	}
}

func TestArchiveRejectsUnboundBackup(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("archive rollback is a Unix install route")
	}
	dest := filepath.Join(t.TempDir(), "coddy")
	_ = serviceTestOptions(t, dest)
	backup := dest + ".update-backup"
	if err := os.Mkdir(backup, 0o700); err != nil {
		t.Fatal(err)
	}
	old := filepath.Join(backup, backupBinary)
	if err := os.WriteFile(old, []byte("foreign"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := restoreBackup(dest); err == nil {
		t.Fatal("restored an unrelated backup")
	}
	if err := removeBackup(dest); err == nil {
		t.Fatal("removed an unrelated backup")
	}
	archive, err := tarGzArchive("coddy", []byte("new"))
	if err != nil {
		t.Fatal(err)
	}
	current, err := os.Stat(dest)
	if err != nil {
		t.Fatal(err)
	}
	if err := installArchiveWithBackup(dest, current, "coddy_linux_amd64.tar.gz", archive); err == nil {
		t.Fatal("overwrote an unrelated backup")
	}
	if data, err := os.ReadFile(old); err != nil || string(data) != "foreign" {
		t.Fatalf("unrelated backup changed: %q, %v", data, err)
	}
}

func serviceResponse(status int, body string) *http.Response {
	return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body)), ContentLength: int64(len(body))}
}
