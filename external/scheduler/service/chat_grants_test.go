//go:build scheduler

package schedservice

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/external/scheduler/storage"
	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
)

func chatGrantFixture(t *testing.T) (*Service, storage.JobSnapshot, string) {
	t.Helper()
	home, cwd := t.TempDir(), session.CanonicalWorkspacePath(t.TempDir())
	cfg := &config.Config{Paths: config.Paths{Home: home, CWD: cwd}, Scheduler: config.SchedulerConfig{Enabled: true}}
	cfg.Scheduler.Normalize(cfg.Paths)
	cfg.Scheduler.ApplyDefaults(cfg.Paths)
	svc := NewService(cfg, nil, cwd).WithSession(cwd)
	if err := svc.CreateJob(SchedulerJobCreate{JobID: "sample", Description: "sample", Schedule: "0 * * * *", Body: "tick"}); err != nil {
		t.Fatal(err)
	}
	snap, err := storage.ReadSnapshot(svc.roots().UserRef("sample"))
	if err != nil {
		t.Fatal(err)
	}
	return svc, snap, cwd
}

func TestChatGrantModes(t *testing.T) {
	svc, snap, cwd := chatGrantFixture(t)
	for _, tc := range []struct {
		mode, id, scoped string
		create, newOnly  bool
	}{
		{"this_chat", "sess_1", "sess_1", false, false}, {"new", "sess_1", "", true, true},
		{"existing", "sess_1", "", false, false}, {"existing_and_new", "sess_1", "", true, false}, {"off", "", "", false, false},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			called := false
			err := svc.SetChatHandoff(UserJob("sample"), tc.mode, tc.id, func(actual storage.JobSnapshot, grant ChatGrant) error {
				called = true
				if (tc.mode != "off" && (actual.Digest != snap.Digest || grant.CWD != cwd)) || (tc.mode == "off" && (actual.Ref.ID != "sample" || actual.Digest != "" || grant.CWD != "")) || grant.Job != "sample" || grant.SessionID != tc.scoped || grant.Create != tc.create || grant.NewOnly != tc.newOnly {
					t.Errorf("unexpected approval proposal: %+v", grant)
				}
				return nil
			})
			if err != nil || !called {
				t.Fatalf("confirmation = %v, error = %v", called, err)
			}
			got, err := ReadChatGrant(svc.Cfg.Paths.Home, snap, cwd)
			if err != nil {
				t.Fatal(err)
			}
			if tc.mode == "off" {
				if got != nil {
					t.Fatalf("revocation left %+v", got)
				}
				return
			}
			if got == nil || got.SessionID != tc.scoped || got.Create != tc.create || got.NewOnly != tc.newOnly {
				t.Fatalf("unexpected grant: %+v", got)
			}
		})
	}
}

func TestChatGrantRejectsChangedSnapshot(t *testing.T) {
	svc, snap, cwd := chatGrantFixture(t)
	err := svc.SetChatHandoff(UserJob("sample"), "existing", "", func(_ storage.JobSnapshot, _ ChatGrant) error {
		body := "updated"
		return svc.PatchJob(UserJob("sample"), SchedulerJobPatch{Body: &body})
	})
	if err == nil {
		t.Fatal("approved a different digest")
	}
	if got, err := ReadChatGrant(svc.Cfg.Paths.Home, snap, cwd); got != nil || err != nil {
		t.Fatalf("unexpected grant %+v: %v", got, err)
	}
}

func TestChatGrantRejectsConflictingRestrictions(t *testing.T) {
	svc, snap, cwd := chatGrantFixture(t)
	data, err := json.Marshal([]ChatGrant{{Job: "sample", CWD: cwd, SHA256: snap.Digest, Create: true, SessionID: "sess_1"}})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(svc.Cfg.Paths.Home, "scheduler-handoffs.json"), data, 0600); err != nil {
		t.Fatal(err)
	}
	if got, err := ReadChatGrant(svc.Cfg.Paths.Home, snap, cwd); got != nil || err == nil {
		t.Fatalf("unexpected grant %+v: %v", got, err)
	}
}

func TestChatGrantRejectsAmbiguousJSON(t *testing.T) {
	svc, snap, cwd := chatGrantFixture(t)
	for _, restriction := range []string{`"session_id":null`, `"session_id":"sess_1","session_id":""`, `"new_only":true`, `"session_id":"../other"`} {
		t.Run(restriction, func(t *testing.T) {
			path := filepath.Join(svc.Cfg.Paths.Home, chatGrantsFile)
			data := fmt.Appendf(nil, `[{"job":"sample","sha256":%q,"cwd":%s,"create":false,%s}]`, snap.Digest, mustChatGrantJSON(t, cwd), restriction)
			if err := os.WriteFile(path, data, 0600); err != nil {
				t.Fatal(err)
			}
			if got, err := ReadChatGrant(svc.Cfg.Paths.Home, snap, cwd); got != nil || err == nil {
				t.Fatalf("unexpected grant %+v: %v", got, err)
			}
		})
	}
}

func mustChatGrantJSON(t *testing.T, value any) []byte {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestChatGrantOffAfterTrustWithdrawal(t *testing.T) {
	f := newProjectFixture(t, config.ProjectTrustAllow)
	f.commit(t, "sample", committedJob)
	addr := f.addr("sample")
	snap, err := storage.ReadSnapshot(f.svc.roots().ProjectRef(f.ws, addr.ID))
	if err != nil {
		t.Fatal(err)
	}
	confirm := func(storage.JobSnapshot, ChatGrant) error { return nil }
	if err := f.sessionSvc.SetChatHandoff(addr, "existing", "", confirm); err != nil {
		t.Fatal(err)
	}
	f.cfg.Scheduler.ProjectTrust = config.ProjectTrustDeny
	if err := f.sessionSvc.SetChatHandoff(addr, "new", "", confirm); !errors.Is(err, ErrJobUntrusted) {
		t.Fatalf("grant while denied: %v", err)
	}
	if err := f.sessionSvc.SetChatHandoff(addr, "off", "", confirm); err != nil {
		t.Fatal(err)
	}
	if got, err := ReadChatGrant(f.home, snap, f.ws); got != nil || err != nil {
		t.Fatalf("unexpected grant %+v: %v", got, err)
	}
}

func TestChatGrantRevokesTheFolderThatDiscoveryMatches(t *testing.T) {
	f := newProjectFixture(t, config.ProjectTrustAllow)
	f.commit(t, "sample", committedJob)
	snap, err := storage.ReadSnapshot(f.svc.roots().ProjectRef(f.ws, "sample"))
	if err != nil {
		t.Fatal(err)
	}
	cwd, err := JobCWD(f.svc.ProcessCWD, snap)
	if err != nil {
		t.Fatal(err)
	}
	grant := ChatGrant{Job: "sample", Workspace: session.CanonicalWorkspacePath(f.ws) + string(filepath.Separator), CWD: session.CanonicalWorkspacePath(cwd), SHA256: snap.Digest}
	other := grant
	other.Job = "other"
	path := filepath.Join(f.home, chatGrantsFile)
	if err := os.WriteFile(path, mustChatGrantJSON(t, []ChatGrant{grant, other}), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, err := ReadChatGrant(f.home, snap, cwd); got == nil || err != nil {
		t.Fatalf("fixture wasn't active: %v", err)
	}
	if err := f.sessionSvc.SetChatHandoff(f.addr("sample"), "off", "", func(storage.JobSnapshot, ChatGrant) error { return nil }); err != nil {
		t.Fatal(err)
	}
	rows, err := readChatGrants(path)
	if err != nil || len(rows) != 1 || rows[0] != other {
		t.Fatalf("wrong grants after revocation: %+v %v", rows, err)
	}
}

func TestChatGrantIdentityLifecycle(t *testing.T) {
	for _, action := range []string{"delete", "rename", "external_off", "recreate"} {
		t.Run(action, func(t *testing.T) {
			svc, snap, cwd := chatGrantFixture(t)
			addr := UserJob(snap.Ref.ID)
			if err := svc.SetChatHandoff(addr, "existing", "", approveChatGrant); err != nil {
				t.Fatal(err)
			}
			switch action {
			case "delete":
				if err := svc.DeleteJob(addr); err != nil {
					t.Fatal(err)
				}
			case "rename":
				name := "renamed"
				if err := svc.PatchJob(addr, SchedulerJobPatch{JobID: &name}); err != nil {
					t.Fatal(err)
				}
			case "recreate":
				if err := os.Remove(snap.Ref.Path); err != nil {
					t.Fatal(err)
				}
				if err := svc.CreateJob(SchedulerJobCreate{JobID: snap.Ref.ID, Description: "sample", Schedule: "0 * * * *", Body: "tick"}); err != nil {
					t.Fatal(err)
				}
			case "external_off":
				if err := os.Remove(snap.Ref.Path); err != nil {
					t.Fatal(err)
				}
				if err := svc.SetChatHandoff(addr, "off", "", approveChatGrant); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.WriteFile(snap.Ref.Path, snap.Raw, 0600); err != nil {
				t.Fatal(err)
			}
			if got, err := ReadChatGrant(svc.Cfg.Paths.Home, snap, cwd); got != nil || err != nil {
				t.Fatalf("restored bytes reactivated grant %+v: %v", got, err)
			}
		})
	}
}

func approveChatGrant(storage.JobSnapshot, ChatGrant) error { return nil }

func TestChatGrantPendingApprovalCannotUndoRevocation(t *testing.T) {
	for _, existing := range []bool{false, true} {
		t.Run(fmt.Sprint(existing), func(t *testing.T) {
			svc, snap, cwd := chatGrantFixture(t)
			addr := UserJob(snap.Ref.ID)
			if existing {
				if err := svc.SetChatHandoff(addr, "existing", "", approveChatGrant); err != nil {
					t.Fatal(err)
				}
			}
			err := svc.SetChatHandoff(addr, "new", "", func(storage.JobSnapshot, ChatGrant) error {
				if err := svc.SetChatHandoff(addr, "off", "", approveChatGrant); err != nil {
					t.Fatal(err)
				}
				return nil
			})
			if err == nil || !strings.Contains(err.Error(), "grants changed") {
				t.Fatalf("expected a grant conflict, got %v", err)
			}
			if got, err := ReadChatGrant(svc.Cfg.Paths.Home, snap, cwd); got != nil || err != nil {
				t.Fatalf("stale approval installed %+v: %v", got, err)
			}
		})
	}
}

func TestChatGrantPendingApprovalPreservesUnrelatedChange(t *testing.T) {
	svc, snap, cwd := chatGrantFixture(t)
	if err := svc.CreateJob(SchedulerJobCreate{JobID: "other", Schedule: "0 * * * *", Body: "tick"}); err != nil {
		t.Fatal(err)
	}
	err := svc.SetChatHandoff(UserJob(snap.Ref.ID), "new", "", func(storage.JobSnapshot, ChatGrant) error {
		return svc.SetChatHandoff(UserJob("other"), "existing", "", approveChatGrant)
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{snap.Ref.ID, "other"} {
		snapshot, err := storage.ReadSnapshot(svc.roots().UserRef(id))
		if err != nil {
			t.Fatal(err)
		}
		if got, err := ReadChatGrant(svc.Cfg.Paths.Home, snapshot, cwd); got == nil || err != nil {
			t.Fatalf("missing grant for %s: %v", id, err)
		}
	}
}

func TestChatGrantRejectsDifferentChatWorkspaceBeforePrompt(t *testing.T) {
	svc, snap, _ := chatGrantFixture(t)
	svc = svc.WithSession(t.TempDir())
	err := svc.SetChatHandoff(UserJob(snap.Ref.ID), "this_chat", "sess_1", func(storage.JobSnapshot, ChatGrant) error {
		t.Fatal("prompted for a different workspace")
		return nil
	})
	if err == nil {
		t.Fatal("accepted a different workspace")
	}
}
