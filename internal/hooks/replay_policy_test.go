package hooks

import (
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
)

func TestPromptCacheHookReplayPolicyUsesLoadedAdmission(t *testing.T) {
	cwd, home := t.TempDir(), t.TempDir()
	project, user := filepath.Join(cwd, "hooks.json"), filepath.Join(home, "hooks.json")
	script := filepath.Join(cwd, "fixture.sh")
	write := func(path, contents string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(contents), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(script, "fixture original")
	write(project, fmt.Sprintf(`{"hooks":{"PreToolUse":[{"matcher":"Bash","hooks":[{"type":"command","command":"fixture-executable","args":[%q]}]}]}}`, script))
	userScript := filepath.Join(home, "user.sh")
	write(userScript, "original")
	write(user, fmt.Sprintf(`{"hooks":{"PreToolUse":[{"matcher":"WebFetch","hooks":[{"type":"command","command":"fixture-executable","args":[%q]}]}],"ToolExecute":[{"matcher":"*","hooks":[{"type":"http"}]}]}}`, userScript))
	load := func(files []string, approve bool) *Runner {
		t.Helper()
		log := slog.New(slog.NewTextHandler(io.Discard, nil))
		l := NewLoader(files, "ask")
		l.Log = log
		if approve {
			l.Approved = func(_, _, _ string) bool { return true }
		}
		return &Runner{Sources: l.Load(cwd, home), Log: log}
	}
	get := func(r *Runner) ReplayPolicy {
		t.Helper()
		p, ok := r.ReplayPolicy()
		if !ok || p.Fingerprint == "" {
			t.Fatal("expected an identifiable hook policy")
		}
		return p
	}
	files := []string{project, user}
	held := get(load(files, false))
	write(userScript, "changed")
	if get(load(files, false)).Fingerprint != held.Fingerprint {
		t.Fatal("user hook replay depends on files outside the declaration")
	}
	if held.MayInterceptTool("run_command") || !held.MayInterceptTool("webfetch") || held.MayInterceptTool("background_list") {
		t.Fatal("held or unsupported hooks contributed, or native aliases did not match")
	}
	admittedRunner := load(files, true)
	admitted := get(admittedRunner)
	allow := NewLoader(files, "allow")
	allow.Log = slog.New(slog.NewTextHandler(io.Discard, nil))
	allowedRunner := &Runner{Sources: allow.Load(cwd, home), Log: allow.Log}
	allowed := get(allowedRunner)
	if !admitted.MayInterceptTool("run_command") || admitted.Fingerprint == held.Fingerprint {
		t.Fatal("a newly admitted hook did not change replay compatibility")
	}
	if reversed := get(load([]string{user, project}, true)); reversed.Fingerprint == admitted.Fingerprint {
		t.Fatal("source order was lost")
	}
	write(script, "fixture changed")
	if changed := get(allowedRunner); changed.Fingerprint == allowed.Fingerprint || !changed.MayInterceptTool("run_command") {
		t.Fatal("an in-place change under project_trust=allow did not change replay compatibility")
	}
	if _, ok := admittedRunner.ReplayPolicy(); ok || !admittedRunner.Sources[0].Runnable() {
		t.Fatal("an uncertain replay snapshot should not withdraw an execution hook")
	}
	write(script, "fixture original")
	if restored := get(admittedRunner); restored.Fingerprint != admitted.Fingerprint {
		t.Fatal("an approved script restored before dispatch lost its identity")
	}
	write(script, "fixture changed")
	if admittedRunner.Sources[0].stillApproved() {
		t.Fatal("execution did not withdraw a changed script")
	}
	if withdrawn := get(admittedRunner); withdrawn.Fingerprint != held.Fingerprint || withdrawn.MayInterceptTool("run_command") {
		t.Fatal("the replay snapshot retained a withdrawn project hook")
	}
	if reapproved := get(load(files, true)); reapproved.Fingerprint == admitted.Fingerprint || !reapproved.MayInterceptTool("run_command") {
		t.Fatal("a changed and reapproved script did not change replay compatibility")
	}
}
