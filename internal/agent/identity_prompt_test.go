package agent

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
)

// Every system prompt Coddy sends has to name the product near its start:
// a gateway in front of the model reads only the opening of the prompt to
// tell one client from another. See internal/prompts/identity.go.
const identityWindowChars = 220

func assertPromptIdentifiesCoddy(t *testing.T, prompt, what string) {
	t.Helper()
	head := prompt
	if len(head) > identityWindowChars {
		head = head[:identityWindowChars]
	}
	if !strings.Contains(strings.ToLower(head), "you are coddy") {
		t.Errorf("%s does not identify Coddy within the first %d characters:\n%s",
			what, identityWindowChars, head)
	}
}

func identityAgent(t *testing.T, cwd string) *Agent {
	t.Helper()
	st := &session.State{ID: "identity", CWD: cwd, Mode: session.ModeAgent}
	cfg := &config.Config{}
	cfg.Agent.ApplyDefaults()
	cfg.Prompts.ApplyDefaults()
	return NewAgent(cfg, st, nil, nil)
}

func TestBuildSystemPromptIdentifiesCoddyInEveryMode(t *testing.T) {
	a := identityAgent(t, t.TempDir())
	for _, mode := range []string{"agent", "plan", "ask"} {
		assertPromptIdentifiesCoddy(t, a.buildSystemPrompt(mode, nil, nil), mode+" mode prompt")
	}
}

// prompts.dir replaces the built-in template wholesale. Users who bring their
// own persona must still be attributable, so the identity line is prepended.
func TestBuildSystemPromptIdentifiesCoddyWithCustomPromptsDir(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"agent.md", "plan.md", "ask.md"} {
		body := "You are a terse assistant. Working directory: {{.CWD}}\n"
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	a := identityAgent(t, t.TempDir())
	a.cfg.Prompts.Dir = dir

	for _, mode := range []string{"agent", "plan", "ask"} {
		prompt := a.buildSystemPrompt(mode, nil, nil)
		assertPromptIdentifiesCoddy(t, prompt, "custom "+mode+" prompt")
		if !strings.Contains(prompt, "You are a terse assistant.") {
			t.Errorf("custom %s template body was dropped:\n%s", mode, prompt)
		}
	}
}

// A broken prompts.dir falls back to a generic stub with no product name.
func TestBuildSystemPromptIdentifiesCoddyOnRenderFallback(t *testing.T) {
	a := identityAgent(t, t.TempDir())
	a.cfg.Prompts.Dir = filepath.Join(t.TempDir(), "missing")

	assertPromptIdentifiesCoddy(t, a.buildSystemPrompt("agent", nil, nil), "fallback prompt")
}

// The summarizer runs as its own request with its own system prompt, so it is
// a separate client from the gateway's point of view.
func TestCompactionRequestIdentifiesCoddy(t *testing.T) {
	msgs := buildCompactionRequest([]llm.Message{{Role: llm.RoleUser, Content: "hi"}}, "")
	if len(msgs) == 0 || msgs[0].Role != llm.RoleSystem {
		t.Fatalf("expected a leading system message, got %+v", msgs)
	}
	assertPromptIdentifiesCoddy(t, msgs[0].Content, "compaction prompt")
	if !strings.Contains(msgs[0].Content, "You are compacting the conversation history") {
		t.Errorf("compaction instructions were lost:\n%s", msgs[0].Content)
	}
}

// No prompt may carry the line twice — that is pure token waste on every turn.
func TestIdentityLineAppearsOnce(t *testing.T) {
	a := identityAgent(t, t.TempDir())
	for _, mode := range []string{"agent", "plan", "ask"} {
		prompt := strings.ToLower(a.buildSystemPrompt(mode, nil, nil))
		if n := strings.Count(prompt, "you are coddy"); n != 1 {
			t.Errorf("%s mode prompt names Coddy %d times, want 1", mode, n)
		}
	}
}

func TestPromptCacheDynamicSystemKeepsProjectAndCustomInstructions(t *testing.T) {
	main, other := t.TempDir(), t.TempDir()
	for cwd, body := range map[string]string{main: "First project rule", other: "Different project rule"} {
		if err := os.WriteFile(filepath.Join(cwd, "AGENTS.md"), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	a := identityAgent(t, main)
	st := sessionStatePtr(a.state)
	for _, mode := range []string{"agent", "plan", "ask"} {
		st.SetCWD(main)
		first := a.buildSystemPromptParts(mode, nil, nil)
		st.SetCWD(other)
		next := a.buildSystemPromptParts(mode, nil, nil)
		if !strings.Contains(first.Content, "Working directory: "+main) || !strings.Contains(next.Content, "Working directory: "+other) {
			t.Fatalf("%s: legacy system lost its working directory", mode)
		}
		if strings.Contains(first.DynamicSystem, main) || strings.Contains(next.DynamicSystem, other) ||
			!strings.Contains(first.DynamicSystem, "First project rule") || !strings.Contains(next.DynamicSystem, "Different project rule") {
			t.Fatalf("%s: dynamic system did not separate the directory from actual project changes", mode)
		}
	}

	a.cfg.Prompts.Dir = t.TempDir()
	body := "Working directory: {{.CWD}}\n"
	if err := os.WriteFile(filepath.Join(a.cfg.Prompts.Dir, "agent.md"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	sys := a.buildSystemPromptParts("agent", nil, nil)
	if sys.DynamicSystem != "" || sys.RuntimeCWD || !strings.Contains(sys.Content, "Working directory: "+other) {
		t.Fatal("dynamic routing rewrote a custom template's CWD")
	}
}
