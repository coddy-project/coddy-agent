// Package consenttest isolates tests that install a process-lifetime host policy.
package consenttest

import (
	"os"
	"os/exec"
	"regexp"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/platform"
)

// InHost runs the calling top-level test in a fresh process. Only the child
// returns true. The parent reports failures with the child's test output.
func InHost(t *testing.T) bool {
	t.Helper()
	const marker = "CODDY_TEST_CONSENT_HOST"
	if os.Getenv(marker) == t.Name() {
		return true
	}
	cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^"+regexp.QuoteMeta(t.Name())+"$", "-test.v")
	cmd.Env = append(os.Environ(), marker+"="+t.Name())
	platform.AdaptCommand(cmd)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("embedded host: %v\n%s", err, out)
	}
	return false
}
