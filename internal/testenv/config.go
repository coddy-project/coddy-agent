// Package testenv provides process setup for Go tests.
package testenv

import (
	"fmt"
	"os"
)

// RunWithIsolatedConfig gives a test process its own Coddy home and ignores
// any inherited config path. Call it from TestMain with m.Run, then exit.
// A test that needs a specific config can still set CODDY_CONFIG itself.
func RunWithIsolatedConfig(run func() int) (code int) {
	home, err := os.MkdirTemp("", "coddy-test-home-")
	if err != nil {
		fmt.Fprintln(os.Stderr, "create test Coddy home:", err)
		return 1
	}
	defer func() {
		if err := os.RemoveAll(home); err != nil {
			fmt.Fprintln(os.Stderr, "remove test Coddy home:", err)
			if code == 0 {
				code = 1
			}
		}
	}()

	return RunWithConfigEnv(home, run)
}

// RunWithConfigEnv drops the inherited config override before running tests.
// An empty home leaves Home selection to the package's fixtures. A nonempty
// home must be owned by the tests; the caller handles its lifetime.
func RunWithConfigEnv(home string, run func() int) int {
	if home != "" {
		if err := os.Setenv("CODDY_HOME", home); err != nil {
			fmt.Fprintln(os.Stderr, "set test CODDY_HOME:", err)
			return 1
		}
	}
	// Keep the variable present so a fixture's .env cannot fill it implicitly.
	if err := os.Setenv("CODDY_CONFIG", ""); err != nil {
		fmt.Fprintln(os.Stderr, "clear test CODDY_CONFIG:", err)
		return 1
	}
	return run()
}
