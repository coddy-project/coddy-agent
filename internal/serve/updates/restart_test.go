package updates

import (
	"errors"
	"os"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/serve"
	"github.com/EvilFreelancer/coddy-agent/internal/update"
)

func TestUpdateRegistrationWithdrawalKeepsNewOwner(t *testing.T) {
	first := update.NewService(update.Options{}, "")
	second := update.NewService(update.Options{}, "")
	withdrawFirst := RegisterUpdates(first, nil)
	withdrawSecond := RegisterUpdates(second, nil)
	withdrawFirst()
	if Updates() != second {
		t.Fatal("withdrawing the old owner removed the current service")
	}
	withdrawSecond()
	if Updates() != nil {
		t.Fatal("service survived its owner's shutdown")
	}
}

func TestUpdateRestartCoordinator(t *testing.T) {
	var calls atomic.Int32
	c := restartCoordinator{installed: func() bool { return true }, restart: func() error { calls.Add(1); return nil }}
	var wg sync.WaitGroup
	for range 20 {
		wg.Add(1)
		go func() { defer wg.Done(); _ = c.request() }()
	}
	wg.Wait()
	if got := calls.Load(); got != 1 {
		t.Fatalf("restart calls = %d, want 1", got)
	}
}

func TestUpdateRestartCoordinatorRefusesUninstalledAndRetriesFailure(t *testing.T) {
	installed := false
	attempts := 0
	c := restartCoordinator{installed: func() bool { return installed }, restart: func() error {
		attempts++
		if attempts == 1 {
			return errors.New("failed")
		}
		return nil
	}}
	if err := c.request(); err == nil {
		t.Fatal("uninstalled restart accepted")
	}
	installed = true
	if err := c.request(); err == nil {
		t.Fatal("expected restart failure")
	}
	if err := c.request(); err != nil {
		t.Fatal(err)
	}
	if attempts != 2 {
		t.Fatalf("attempts = %d", attempts)
	}
}

func TestRestartRouteSurvivesClearingRole(t *testing.T) {
	for _, tc := range []struct{ role, route string }{{serve.RoleWorker, "dispatcher"}, {serve.RoleService, "systemd"}, {"", "foreground"}} {
		t.Run(tc.route, func(t *testing.T) {
			t.Setenv(serve.EnvRole, tc.role)
			withdraw := RegisterUpdates(update.NewService(update.Options{}, ""), func() error { return nil })
			defer withdraw()
			if err := os.Unsetenv(serve.EnvRole); err != nil {
				t.Fatal(err)
			}
			want := tc.route
			if !ReplacementSupported() {
				want = "manual"
			}
			if got := RestartRoute(); got != want {
				t.Fatalf("route=%q, want %q", got, want)
			}
		})
	}
}
