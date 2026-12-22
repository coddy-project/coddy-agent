package update

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

func TestServiceRunRefreshesAtCacheExpiration(t *testing.T) {
	opts := serviceTestOptions(t, filepath.Join(t.TempDir(), "coddy"))
	home := t.TempDir()
	synctest.Test(t, func(t *testing.T) {
		requests := make(chan time.Time, 3)
		opts.HTTPClient = &http.Client{Transport: serviceTransport(func(r *http.Request) (*http.Response, error) {
			requests <- time.Now()
			select {
			case <-time.After(5 * time.Second):
			case <-r.Context().Done():
				return nil, r.Context().Err()
			}
			return serviceResponse(200, `{"tag_name":"1.3.71"}`), nil
		})}
		svc := NewService(opts, home)
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		go svc.Run(ctx, nil)
		start := <-requests
		time.Sleep(checkInterval + 5*time.Second)
		synctest.Wait()
		select {
		case got := <-requests:
			if want := start.Add(checkInterval + 5*time.Second); !got.Equal(want) {
				t.Fatalf("second check = %v, want %v", got, want)
			}
		default:
			t.Fatal("release not refreshed when the saved check expired")
		}
	})
}

func TestServiceRunUsesRemainingLifetimeOfSharedCache(t *testing.T) {
	opts := serviceTestOptions(t, filepath.Join(t.TempDir(), "coddy"))
	home := t.TempDir()
	synctest.Test(t, func(t *testing.T) {
		requests := make(chan time.Time, 3)
		opts.HTTPClient = &http.Client{Transport: serviceTransport(func(*http.Request) (*http.Response, error) {
			requests <- time.Now()
			return serviceResponse(200, `{"tag_name":"1.3.71"}`), nil
		})}
		NewService(opts, home).saveCache("1.3.71", "shared")
		expires := time.Now().Add(checkInterval)
		time.Sleep(checkInterval - time.Hour)
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		go NewService(opts, home).Run(ctx, nil)
		time.Sleep(time.Hour)
		synctest.Wait()
		select {
		case got := <-requests:
			if !got.Equal(expires) {
				t.Fatalf("refresh = %v, want %v", got, expires)
			}
		default:
			t.Fatal("release not refreshed when the shared cache expired")
		}
	})
}

func TestServiceRefusesReplacementOfStartupExecutable(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("archive update")
	}
	dest := filepath.Join(t.TempDir(), "coddy")
	opts := serviceTestOptions(t, dest)
	opts.HTTPClient = &http.Client{Transport: serviceTransport(func(*http.Request) (*http.Response, error) {
		t.Fatal("a stale process reached the network for an install")
		return nil, nil
	})}
	stale := NewService(opts, "")
	installReviewArchive(t, dest, "replacement")
	if err := stale.Install(t.Context(), "1.3.71"); !errors.Is(err, ErrInstallRefused) {
		t.Fatalf("stale install error: %v", err)
	}
	if err := NewService(opts, "").ValidateBackup(); err != nil {
		t.Fatalf("replacement rollback lost: %v", err)
	}
}

func installReviewArchive(t *testing.T, dest, body string) {
	t.Helper()
	current, err := os.Stat(dest)
	if err != nil {
		t.Fatal(err)
	}
	archive, err := tarGzArchive("coddy", []byte(body))
	if err != nil {
		t.Fatal(err)
	}
	if err := installArchiveWithBackup(dest, current, "coddy_linux_amd64.tar.gz", archive); err != nil {
		t.Fatal(err)
	}
}

func TestArchiveFailedReplacementKeepsExistingRollback(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("archive update")
	}
	dest := filepath.Join(t.TempDir(), "coddy")
	opts := serviceTestOptions(t, dest)
	installReviewArchive(t, dest, "first update")
	svc := NewService(opts, "")
	current, err := os.Stat(dest)
	if err != nil {
		t.Fatal(err)
	}
	archive, err := tarGzArchive("coddy", []byte("second update"))
	if err != nil {
		t.Fatal(err)
	}
	fault := errors.New("commit fault")
	var injected bool
	err = replaceArchiveWithBackup(dest, current, "coddy_linux_amd64.tar.gz", archive, func(*os.Root, string, string) error { injected = true; return fault })
	if !injected || !errors.Is(err, fault) {
		t.Fatalf("commit fault not returned: %v", err)
	}
	if actual, err := os.ReadFile(dest); err != nil || string(actual) != "first update" {
		t.Fatalf("on-disk executable = %q, %v", actual, err)
	}
	if err := svc.RestoreBackup(); err != nil {
		t.Fatalf("previous backup lost: %v", err)
	}
	if actual, err := os.ReadFile(dest); err != nil || string(actual) != "old executable" {
		t.Fatalf("restored executable = %q, %v", actual, err)
	}
}

func TestServiceBackupConflictIsSpecificAndSanitized(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("archive update")
	}
	var fixture updateFeatureState
	t.Cleanup(fixture.reset)
	if err := fixture.newerSignedReleaseIsAvailable(); err != nil {
		t.Fatal(err)
	}
	opts := fixture.options()
	opts.isContainer = func() bool { return false }
	opts.packageEnv = noServiceTestPackage()
	if err := os.WriteFile(fixture.dest+".update-backup", []byte("foreign"), 0o600); err != nil {
		t.Fatal(err)
	}
	svc := NewService(opts, "")
	if err := svc.Install(t.Context(), featureReleaseTag); !errors.Is(err, ErrBackupConflict) {
		t.Fatalf("backup conflict = %v", err)
	}
	if status := svc.Status(); status.Phase != PhaseFailed || status.Error != ErrBackupConflict.Error() {
		t.Fatalf("conflict status: %+v", status)
	}
}

func TestServiceLinuxPackageProbeClassifiesResults(t *testing.T) {
	for _, tc := range []struct {
		name      string
		deb, rpm  packageProbeResult
		missRPMDB bool
		want      string
	}{
		{"both unowned", packageProbeResult{code: 1, stderr: "dpkg-query: no path found matching pattern {dest}\n"}, packageProbeResult{code: 1, stdout: "file {dest} is not owned by any package\n"}, false, RouteArchive},
		{"Debian database unreadable", packageProbeResult{code: 2, stderr: "dpkg-query: error: failed to open package info file: Permission denied"}, packageProbeResult{}, false, RouteManual},
		{"RPM reports a miss despite a database error", packageProbeResult{code: 1, stderr: "dpkg-query: no path found matching pattern {dest}\n"}, packageProbeResult{code: 1, stdout: "file {dest} is not owned by any package\n", stderr: "error: cannot open Packages database in /var/lib/rpm"}, false, RouteManual},
		{"RPM database unreadable", packageProbeResult{code: 1, stderr: "dpkg-query: no path found matching pattern {dest}\n"}, packageProbeResult{code: 1, stderr: "error: cannot open Packages database: Permission denied"}, false, RouteManual},
		{"Debian with unrelated RPM without database", packageProbeResult{code: 1, stderr: "dpkg-query: no path found matching pattern {dest}\n"}, packageProbeResult{code: 1, stderr: "error: cannot open Packages database"}, true, RouteArchive},
		{"Debian database owner", packageProbeResult{stdout: "coddy:amd64: {dest}\n"}, packageProbeResult{}, false, RoutePackage},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			dest := filepath.Join(dir, "nonstandard", "coddy")
			opts := serviceTestOptions(t, dest)
			resolved, err := filepath.EvalSymlinks(dest)
			if err != nil {
				t.Fatal(err)
			}
			dest = resolved
			opts.packageEnv.LookPath = func(name string) (string, error) { return name, nil }
			opts.packageEnv.Geteuid = func() int { return 1000 }
			opts.packageEnv.Probe = func(_ context.Context, name string, args ...string) packageProbeResult {
				var r packageProbeResult
				switch {
				case name == "dpkg-query":
					r = tc.deb
				case len(args) > 0 && args[0] == "--eval" && tc.missRPMDB:
					return packageProbeResult{stdout: filepath.Join(dir, "missing-rpmdb")}
				case len(args) > 0 && args[0] == "--eval":
					return packageProbeResult{stdout: dir}
				default:
					r = tc.rpm
				}
				r.stdout = strings.ReplaceAll(r.stdout, "{dest}", dest)
				r.stderr = strings.ReplaceAll(r.stderr, "{dest}", dest)
				return r
			}
			if got := NewService(opts, "").route(t.Context()).info.Route; got != tc.want {
				t.Fatalf("route = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestServiceWindowsStagesSignedUpdateAndCleansUpFailure(t *testing.T) {
	for _, fail := range []bool{false, true} {
		name := "scheduled"
		if fail {
			name = "helper failed"
		}
		t.Run(name, func(t *testing.T) {
			var fixture updateFeatureState
			t.Cleanup(fixture.reset)
			if err := fixture.signedReleaseIsAvailable("windows", "amd64"); err != nil {
				t.Fatal(err)
			}
			opts := fixture.options()
			opts.isContainer = func() bool { return false }
			target, err := filepath.EvalSymlinks(fixture.dest)
			if err != nil {
				t.Fatal(err)
			}
			var staged string
			opts.windowsInstaller = func(req windowsUpdateRequest) error {
				staged = req.StagedPath
				if req.ParentPID != os.Getpid() || req.TargetPath != target {
					t.Fatalf("helper request = %+v", req)
				}
				if data, err := os.ReadFile(staged); err != nil || string(data) != featurePayload {
					t.Fatalf("staged binary = %q, %v", data, err)
				}
				if fail {
					return errors.New("private-helper-path")
				}
				return nil
			}
			svc := NewService(opts, "")
			err = svc.Install(t.Context(), featureReleaseTag)
			if staged == "" {
				t.Fatalf("helper not called: %v", err)
			}
			_, stagedErr := os.Stat(staged)
			if fail {
				if err == nil || strings.Contains(err.Error(), "private-helper-path") || !errors.Is(stagedErr, os.ErrNotExist) || svc.Status().Phase != PhaseFailed {
					t.Fatalf("failure result: %v; staged: %v; status: %+v", err, stagedErr, svc.Status())
				}
			} else if err != nil || stagedErr != nil || svc.Status().Phase != PhaseInstalled {
				t.Fatalf("stage result: %v; staged: %v; status: %+v", err, stagedErr, svc.Status())
			}
			if data, err := os.ReadFile(fixture.dest); err != nil || string(data) != "the installed build of Coddy" {
				t.Fatalf("running Windows executable changed: %q, %v", data, err)
			}
		})
	}
}
