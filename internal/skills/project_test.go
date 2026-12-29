package skills

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func TestProjectSkillsSkipsOversizedDirectory(t *testing.T) {
	cwd := t.TempDir()
	for i := 0; i < 1025; i++ {
		writeProjectSkillFixture(t, cwd, fmt.Sprintf("crowded/%04d.md", i), []byte("crowded"))
	}
	writeProjectSkillFixture(t, cwd, "healthy/wanted/SKILL.md", []byte("healthy"))

	skills := (Policy{}).ProjectSkills([]string{"healthy", "crowded"}, cwd, "", "")
	if len(skills) != 1 || skills["wanted"] == nil || skills["wanted"].Content != "healthy" {
		t.Fatalf("got %d skills, wanted only the skill from the healthy root", len(skills))
	}
}

func TestProjectSkillsBoundsReads(t *testing.T) {
	cwd := t.TempDir()
	writeProjectSkillFixture(t, cwd, "low/shared.md", []byte("lower priority"))
	writeProjectSkillFixture(t, cwd, "high/shared.md", []byte("higher priority"))
	writeProjectSkillFixture(t, cwd, "low/fallback.md", []byte("valid fallback"))
	body := make([]byte, 256<<10)
	for i := range body {
		body[i] = 'x'
	}
	writeProjectSkillFixture(t, cwd, "high/fallback.md", append(append([]byte(nil), body...), 'x'))
	for i := 0; i < 20; i++ {
		writeProjectSkillFixture(t, cwd, fmt.Sprintf("low/%02d.md", i), body)
	}

	skills := (Policy{}).ProjectSkills([]string{"low", "high"}, cwd, "", "")
	if sk := skills["shared"]; sk == nil || sk.Content != "higher priority" {
		t.Fatalf("higher priority skill did not win: %v", sk)
	}
	if sk := skills["fallback"]; sk == nil || sk.Content != "valid fallback" {
		t.Fatalf("oversized skill hid valid fallback: %v", sk)
	}
	var total int
	for _, sk := range skills {
		total += len(sk.Content)
	}
	// Blocked files must not spend the read budget before an allowed file.
	limited := (Policy{}).Narrow([]string{"00"}, nil).ProjectSkills([]string{"low", "high"}, cwd, "", "")
	if len(limited) != 1 || limited["00"] == nil {
		t.Fatalf("allowed file missing after filtering: %v", limited)
	}
	if total > 4<<20 {
		t.Fatalf("read %d bytes of project skill content, want at most 4 MiB", total)
	}
}

func writeProjectSkillFixture(t *testing.T, cwd, name string, body []byte) {
	t.Helper()
	path := filepath.Join(cwd, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, body, 0o600); err != nil {
		t.Fatal(err)
	}
}
