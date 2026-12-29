//go:build unix

package skills

import (
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func TestProjectSkillsSkipsFIFOs(t *testing.T) {
	cwd := t.TempDir()
	writeProjectSkillFixture(t, cwd, "healthy/wanted.md", []byte("healthy"))
	for _, name := range []string{"pipe", "healthy/fake.md"} {
		if err := unix.Mkfifo(filepath.Join(cwd, name), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	done := make(chan map[string]*Skill, 1)
	go func() {
		done <- (Policy{}).ProjectSkills([]string{"healthy", "pipe"}, cwd, "", "")
	}()
	select {
	case skills := <-done:
		if len(skills) != 1 || skills["wanted"] == nil {
			t.Fatalf("got %d skills, wanted only the regular skill", len(skills))
		}
	case <-time.After(2 * time.Second):
		t.Fatal("project skill discovery blocked on a FIFO")
	}
}
