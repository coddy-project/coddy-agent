package agent

import (
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
)

func TestPromptCacheRunEvalsMutationEvidence(t *testing.T) {
	cwd := t.TempDir()
	changed := filepath.Join(cwd, "changed.txt")
	unchanged := filepath.Join(cwd, "unchanged.txt")
	read := llm.ToolCall{ID: "read-changed", Name: "read", InputJSON: `{"path":"changed.txt"}`}
	otherRead := llm.ToolCall{ID: "read-unchanged", Name: "read", InputJSON: `{"path":"unchanged.txt"}`}
	const code = `await tools.call('write',{path:'changed.txt',content:'new'});
if (false) await tools.call('write',{path:'unchanged.txt',content:'new'});
throw new Error('failed after a write');`
	args, err := json.Marshal(map[string]string{"code": code, "path": "unchanged.txt"})
	if err != nil {
		t.Fatal(err)
	}
	eval := llm.ToolCall{ID: "eval", Name: "run_evals_tool", InputJSON: string(args)}
	st := &session.State{ID: "sess_eval_write", CWD: cwd, Mode: session.ModeAgent}
	st.SetPermissionMode(config.PermModeAcceptEdits)
	a := NewAgent(&config.Config{}, st, resumePermissionSender{}, nil)
	a.callObservationPaths = []string{changed}
	readResult := a.callResultMessage(read, "original changed.txt contents", nil, "")
	a.callObservationPaths = []string{unchanged}
	otherReadResult := a.callResultMessage(otherRead, "original unchanged.txt contents", nil, "")
	result, err := a.executeToolCall(t.Context(), eval, a.buildToolEnv("agent", ""), "agent", st.ID, false)
	if err == nil || !strings.Contains(err.Error(), "failed after a write") {
		t.Fatalf("expected script failure after the write, got %q, %v", result, err)
	}
	evalResult := a.callResultMessage(eval, result, err, "")
	// A symlink or a Windows short name can give the write a distinct resolved target.
	resolved, err := filepath.EvalSymlinks(changed)
	if err != nil {
		t.Fatal(err)
	}
	want := slices.Compact([]string{changed, resolved})
	if got := evalResult.FileMutationPaths; got == nil || !slices.Equal(*got, want) {
		t.Errorf("failed script mutation paths: got %v, want %v", got, want)
	}
	if len(a.callMutationPaths) != 0 {
		t.Errorf("mutation paths carried over to the next call: %v", a.callMutationPaths)
	}

	history := []llm.Message{
		{Role: llm.RoleAssistant, ToolCalls: []llm.ToolCall{read, otherRead}},
		readResult, otherReadResult,
		{Role: llm.RoleAssistant, ToolCalls: []llm.ToolCall{eval}},
		evalResult,
	}
	opt := resultEvictionOptions{Enabled: true, CWD: cwd, StaleReadGrepOnly: true}
	out := pruneToolResults(history, opt)
	if !strings.Contains(out[1].Content, "was modified after this read") {
		t.Errorf("read of modified file was not invalidated: %q", out[1].Content)
	}
	if out[2].Content != otherReadResult.Content {
		t.Errorf("read without a matching mutation was invalidated: %q", out[2].Content)
	}

	// Even in the mode that guesses write targets for legacy direct-tool
	// results, an eval's source and arguments do not establish a write.
	history[4] = toolResultMessage(eval, "ok", nil, "")
	opt.StaleReadGrepOnly = false
	opt.KeepRecent = 2
	out = pruneToolResults(history, opt)
	if out[1].Content != readResult.Content || out[2].Content != otherReadResult.Content {
		t.Errorf("eval result without mutation evidence invalidated a read: %q, %q", out[1].Content, out[2].Content)
	}
}
