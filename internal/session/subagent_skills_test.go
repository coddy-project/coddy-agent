package session_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/acp"
	"github.com/EvilFreelancer/coddy-agent/internal/config"

	"github.com/EvilFreelancer/coddy-agent/internal/session"
	"github.com/EvilFreelancer/coddy-agent/internal/skills"
)

func TestSubagentSkillsSystemWorkspaceReload(t *testing.T) {
	m, _, root := newSubagentTestManager(t)
	parent := newParent(t, m, root)
	for _, kind := range []string{session.SubagentKindMemory, session.SubagentKindGoalVerifier} {
		t.Run(kind, func(t *testing.T) {
			child, err := m.CreateSubagentSession(t.Context(), session.SubagentSpec{
				ID: session.NewSessionID(), ParentSessionID: parent.ID, Name: kind, Kind: kind, CWD: root,
			})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { m.RetireSubagentSession(child.ID) })
			if len(parent.GetSkills()) == 0 {
				t.Fatal("parent skill catalog is empty")
			}
			child.ReplaceSkills(parent.GetSkills())
			if got := len(child.GetSkills()); got != 0 {
				t.Errorf("ReplaceSkills leaked %d skills into a system child", got)
			}
			m.ReloadSessionWorkspace(t.Context(), child)
			if got := len(child.GetSkills()); got != 0 {
				t.Fatalf("workspace reload leaked %d skills into a system child", got)
			}
		})
	}
}

func writeSkillForReload(t *testing.T, dir, name string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	contents := "---\nname: alias-" + name + "\ndescription: " + name + "\n---\n" + name + "\n"
	if err := os.WriteFile(filepath.Join(dir, name+".md"), []byte(contents), 0o600); err != nil {
		t.Fatal(err)
	}
}

func stateSkillNames(st *session.State) []string {
	var names []string
	for _, sk := range st.GetSkills() {
		names = append(names, skills.CanonicalCommandName(sk))
	}
	return names
}

func TestSubagentSkillsReplaceAndReload(t *testing.T) {
	root, home := t.TempDir(), t.TempDir()
	t.Setenv("CODDY_HOME", home)
	path := filepath.Join(home, "config.yaml")
	if err := os.WriteFile(path, []byte("agent:\n  max_turns: 8\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	local := filepath.Join(root, ".coddy", "skills")
	writeSkillForReload(t, local, "visible")
	writeSkillForReload(t, local, "hidden")
	writeSkillForReload(t, local, "disabled")
	if err := skills.DisableSkill(cfg.Skills.ManagedDir(home), "disabled"); err != nil {
		t.Fatal(err)
	}
	m := session.NewManager(cfg, noopSender{}, noopRunner, slog.Default(), root, &session.FileStore{Root: t.TempDir()})
	parent := newParent(t, m, root)
	parentNames := stateSkillNames(parent)
	if !slices.Contains(parentNames, "hidden") || slices.Contains(parentNames, "disabled") {
		t.Fatalf("fixture root skills = %v", parentNames)
	}
	allow := []string{"visible", "hot", "disabled", "alias-hidden"}
	child, err := m.CreateSubagentSession(t.Context(), session.SubagentSpec{
		ID: session.NewSessionID(), ParentSessionID: parent.ID, Name: "worker", CWD: root, SkillPolicy: (skills.Policy{}).Narrow(allow, nil),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { m.RetireSubagentSession(child.ID) })
	check := func(step string, want ...string) {
		t.Helper()
		if got := stateSkillNames(child); !slices.Equal(got, want) {
			t.Fatalf("%s: child skills = %v, want %v", step, got, want)
		}
		if got := stateSkillNames(parent); !slices.Equal(got, parentNames) {
			t.Fatalf("%s changed root skills: %v, want %v", step, got, parentNames)
		}
	}
	check("creation", "visible")
	// Neither an input slice nor a copy of the metadata can widen the policy.
	allow[0] = "hidden"
	child.Subagent().SkillPolicy = skills.Policy{}
	child.ReplaceSkills(parent.GetSkills())
	check("catalog replacement from root", "visible")
	m.ReloadSessionWorkspace(t.Context(), child)
	check("workspace refresh", "visible")

	extra := filepath.Join(root, "extra-skills")
	writeSkillForReload(t, extra, "hot")
	writeSkillForReload(t, extra, "hidden-hot")
	if err := os.WriteFile(path, fmt.Appendf(nil, "skills:\n  dirs: [%q]\n", extra), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, warnings, err := m.ReloadConfigForSession(t.Context(), child); err != nil || len(warnings) != 0 {
		t.Fatalf("reload config: %v; warnings: %v", err, warnings)
	}
	check("config refresh", "visible", "hot")
}

func TestSubagentSkillsResumeOverride(t *testing.T) {
	for _, tc := range []struct {
		name     string
		initial  []string
		want     []string
		wantJSON string
	}{
		{"old bundle without override", nil, []string{"beta"}, ""},
		{"keep empty override", []string{}, nil, "[]"},
		{"recheck named selection", []string{"alpha"}, nil, `["alpha"]`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, store, root := newSubagentTestManager(t)
			writeSkillForReload(t, filepath.Join(root, ".coddy", "skills"), "alpha")
			writeSkillForReload(t, filepath.Join(root, ".coddy", "skills"), "beta")
			parent := newParent(t, m, root)
			spec := session.SubagentSpec{
				ID: session.NewSessionID(), ParentSessionID: parent.ID, Name: "worker", CWD: root,
				SkillPolicy: (skills.Policy{}).Narrow([]string{"alpha"}, nil), SkillsOverride: tc.initial,
			}
			if _, err := m.CreateSubagentSession(t.Context(), spec); err != nil {
				t.Fatal(err)
			}
			assertOverride := func(want string) {
				t.Helper()
				data, err := os.ReadFile(filepath.Join(store.SessionPath(spec.ID), "session.json"))
				if err != nil {
					t.Fatal(err)
				}
				var fields map[string]json.RawMessage
				if err := json.Unmarshal(data, &fields); err != nil {
					t.Fatal(err)
				}
				var compact bytes.Buffer
				if raw, ok := fields["subagentSkillsOverride"]; ok {
					if err := json.Compact(&compact, raw); err != nil {
						t.Fatal(err)
					}
				}
				if got := compact.String(); got != want {
					t.Fatalf("stored override = %q, want %q", got, want)
				}
			}
			assertOverride(tc.wantJSON)
			m.RetireSubagentSession(spec.ID)
			m.ForgetLiveSession(parent.ID)

			m = session.NewManager(m.Cfg(), noopSender{}, noopRunner, slog.Default(), root, &session.FileStore{Root: store.Root})
			for _, id := range []string{parent.ID, spec.ID} {
				if _, err := m.HandleSessionLoad(t.Context(), acp.SessionLoadParams{SessionID: id}); err != nil {
					t.Fatal(err)
				}
			}
			// Saving the transcript from a reader must not lose the override.
			if err := store.Save(m.SessionByID(spec.ID)); err != nil {
				t.Fatal(err)
			}
			assertOverride(tc.wantJSON)
			checkResume := func(override, want []string) {
				t.Helper()
				spec.Resume, spec.SkillsOverride, spec.SkillPolicy = true, override, (skills.Policy{}).Narrow([]string{"beta"}, nil)
				child, err := m.CreateSubagentSession(t.Context(), spec)
				if err != nil {
					t.Fatal(err)
				}
				defer m.RetireSubagentSession(spec.ID)
				if got := stateSkillNames(child); !slices.Equal(got, want) {
					t.Fatalf("resumed skills = %v, want %v", got, want)
				}
				// Resumed metadata is committed only once the run owns its turn.
				if _, err := m.RunSubagentTurn(t.Context(), spec.ID, []acp.ContentBlock{{Type: acp.ContentTypeText, Text: "continue"}}, noopSender{}); err != nil {
					t.Fatal(err)
				}
				// The stub runner does not append messages itself.
				if err := store.Save(child); err != nil {
					t.Fatal(err)
				}
			}
			checkResume(nil, tc.want)
			assertOverride(tc.wantJSON)
			checkResume([]string{"beta"}, []string{"beta"})
			assertOverride(`["beta"]`)
			checkResume([]string{}, nil)
			assertOverride("[]")
			checkResume(nil, nil)
		})
	}
}
