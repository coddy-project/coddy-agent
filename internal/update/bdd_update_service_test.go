package update

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/cucumber/godog"
)

func TestUpdateServiceFeature(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("archive rollback is a Unix install route")
	}
	var fixture updateFeatureState
	defer fixture.reset()
	var svc *Service
	var opts Options
	var home string
	var requests atomic.Int32
	ctx := context.Background()
	suite := godog.TestSuite{
		Options: &godog.Options{Format: "progress", Paths: []string{"../../features/update_service.feature"}, TestingT: t},
		ScenarioInitializer: func(s *godog.ScenarioContext) {
			s.Step(`^the update service has a signed newer release and a temporary executable$`, func() error {
				if err := fixture.newerSignedReleaseIsAvailable(); err != nil {
					return err
				}
				opts = fixture.options()
				opts.isContainer = func() bool { return false }
				opts.packageEnv = noServiceTestPackage()
				opts.HTTPClient = &http.Client{Transport: serviceTransport(func(r *http.Request) (*http.Response, error) {
					if strings.HasSuffix(r.URL.Path, "/releases/latest") {
						requests.Add(1)
					}
					return http.DefaultTransport.RoundTrip(r)
				})}
				home = filepath.Join(fixture.dir, "home")
				svc = NewService(opts, home)
				return nil
			})
			s.Step(`^the update service checks for the latest release$`, func() error {
				status, err := svc.Check(ctx)
				if err != nil {
					return err
				}
				if !status.Available || status.Current != featureInstalledVersion || status.Latest != featureReleaseTag || !status.Install.CanInstall || status.Install.Route != "archive" {
					return fmt.Errorf("unexpected update status: %+v", status)
				}
				return nil
			})
			s.Step(`^another update service can read the same release from its daily cache$`, func() error {
				status, err := NewService(opts, home).Check(ctx)
				if err != nil {
					return err
				}
				if !status.Available || status.Latest != featureReleaseTag || requests.Load() != 1 {
					return fmt.Errorf("cache status: %+v, latest requests: %d", status, requests.Load())
				}
				return nil
			})
			s.Step(`^the update service installs the confirmed release$`, func() error {
				return svc.Install(ctx, featureReleaseTag)
			})
			s.Step(`^the executable is from the release and the previous executable is kept$`, func() error {
				if status := svc.Status(); status.Phase != "installed" || status.Percent != 100 || requests.Load() != 2 {
					return fmt.Errorf("install status: %+v, latest requests: %d", status, requests.Load())
				}
				if err := svc.ValidateBackup(); err != nil {
					return err
				}
				return fixture.installedExecutableIsFromTheRelease()
			})
			s.Step(`^the update service restores the previous executable$`, func() error { return restoreBackup(fixture.dest) })
			s.Step(`^the previous executable is back in place$`, func() error {
				body, err := os.ReadFile(fixture.dest)
				if err != nil {
					return err
				}
				if string(body) != "the installed build of Coddy" {
					return fmt.Errorf("restored executable: %q", body)
				}
				return nil
			})
		},
	}
	if code := suite.Run(); code != 0 {
		t.Fatalf("update service feature exited with %d", code)
	}
}

type serviceTransport func(*http.Request) (*http.Response, error)

func (f serviceTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
