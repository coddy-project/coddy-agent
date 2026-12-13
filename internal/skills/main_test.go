package skills_test

import (
	"os"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/testenv"
)

func TestMain(m *testing.M) {
	os.Exit(testenv.RunWithIsolatedConfig(m.Run))
}
