package update

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/EvilFreelancer/coddy-agent/internal/version"
)

const checkInterval = 24 * time.Hour

var stableVersion = regexp.MustCompile(`^v?(0|[1-9][0-9]{0,8})\.(0|[1-9][0-9]{0,8})\.(0|[1-9][0-9]{0,8})$`)

// Serialise installs across services in this process, even if a surface built
// its own service. Archive installs also reserve a backup on disk.
var installMu sync.Mutex

// Service checks for and installs official releases without using stdin or
// stdout. It is safe to share between surfaces and goroutines.
type Service struct {
	opts        Options
	cachePath   string
	startupPath string
	startupFile os.FileInfo
	mu          sync.RWMutex
	status      Status
}

// NewService constructs an updater. home is the Coddy home shared by surfaces;
// an empty home disables the disk cache. CLI-only options are not used.
func NewService(opts Options, home string) *Service {
	if opts.APIBase == "" {
		opts.APIBase = DefaultAPIURL
	}
	opts.APIBase = strings.TrimRight(opts.APIBase, "/")
	if opts.CurrentVersion == "" {
		opts.CurrentVersion = version.Get()
	}
	if opts.GOOS == "" || opts.GOARCH == "" {
		opts.GOOS, opts.GOARCH = CurrentPlatform()
	}
	if opts.HTTPClient == nil {
		opts.HTTPClient = &http.Client{Timeout: 5 * time.Minute}
	}
	s := &Service{opts: opts, status: Status{Current: opts.CurrentVersion, Phase: PhaseIdle}}
	if home != "" {
		s.cachePath = filepath.Join(home, "update-release.json")
	}
	if !stableVersion.MatchString(opts.CurrentVersion) {
		s.status.Install = developmentInstallInfo()
	} else {
		s.startupPath, s.startupFile = captureExecutable(opts.InstallPath)
	}
	return s
}

// Status returns the in-memory state without opening files or making requests.
func (s *Service) Status() Status {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.status
}

func (s *Service) begin(phase string) (Status, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	switch s.status.Phase {
	case PhaseChecking, PhaseInstalling:
		return s.status, ErrBusy
	case PhaseInstalled:
		return s.status, ErrAlreadyInstalled
	}
	s.status.Phase, s.status.Error, s.status.Percent = phase, "", 0
	return s.status, nil
}

func (s *Service) finish(phase string, err error) Status {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.status.Phase = phase
	if err != nil {
		s.status.Phase, s.status.Error = PhaseFailed, err.Error()
	}
	if s.status.Phase == PhaseInstalled {
		s.status.Available, s.status.Percent = false, 100
	}
	return s.status
}

// Check refreshes the in-memory status, using release metadata cached for up
// to one day. It always recomputes the install route from the local machine.
func (s *Service) Check(ctx context.Context) (Status, error) {
	status, _, err := s.check(ctx)
	return status, err
}

func (s *Service) check(ctx context.Context) (Status, time.Time, error) {
	if status, err := s.begin(PhaseChecking); err != nil {
		if err == ErrAlreadyInstalled {
			return status, time.Time{}, nil
		}
		return status, time.Time{}, err
	}
	route := s.route(ctx)
	s.setRoute(route.info)
	if route.info.Route == RouteDev {
		return s.finish(PhaseIdle, nil), time.Time{}, nil
	}
	latest, notes, expires, ok := s.readCache()
	if !ok {
		rel, tag, err := s.fetchLatest(ctx)
		if err != nil {
			return s.finish(PhaseIdle, err), time.Time{}, err
		}
		latest, notes = tag, releaseNotes(rel.Body)
		expires = s.saveCache(latest, notes)
	}
	s.setRelease(latest, notes)
	return s.finish(PhaseIdle, nil), expires, nil
}

// Run checks immediately and again when the last successful check expires.
// A disabled check never reads the cache or contacts the release server.
func (s *Service) Run(ctx context.Context, enabled func() bool) {
	for ctx.Err() == nil {
		var next time.Time
		if enabled == nil || enabled() {
			_, next, _ = s.check(ctx) // The result and any error are recorded in Status.
		}
		if next.IsZero() {
			next = time.Now().Add(checkInterval)
		}
		timer := time.NewTimer(time.Until(next))
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
	}
}

func (s *Service) setRoute(info InstallInfo) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.status.Install = info
}

func (s *Service) setRelease(latest, notes string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.status.Latest, s.status.Notes = latest, notes
	s.status.Available = CompareSemver(s.status.Current, latest) < 0
}

func (s *Service) setPercent(percent int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.status.Percent = percent
}
