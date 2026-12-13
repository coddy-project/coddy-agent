//go:build cli

package cli

import (
	"os"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/testenv"
)

func TestMain(m *testing.M) {
	os.Exit(testenv.RunWithConfigEnv("", m.Run))
}
