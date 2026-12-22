package agent

import (
	"strings"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/llm"
)

// Issue #678, stage 2: the tool calls the agent behind an acp model ran on
// its own side (llm.Message.AgentTools) must reach the compaction summarizer
// as bounded, untrusted evidence, rendered from the stored fields only.

func TestCompactionRendersAgentToolEvidence(t *testing.T) {
	m := llm.Message{Role: llm.RoleAssistant, Content: "I read the file and ran the tests.", AgentTools: []llm.AgentToolCall{
		{ID: "acp_1", Title: "read notes.txt", ToolName: "fs_read_file", Kind: "read", Status: "completed",
			Input: `{"path":"notes.txt"}`, Output: "line one\nline two"},
		{ID: "acp_2", Title: "run tests", Kind: "execute", Status: "failed",
			Input: "go test ./...", Output: "FAIL", OutputLines: 140},
	}}
	got := renderCompactionMessage(m, &llm.AgentEvidenceBudget{})
	for _, want := range []string{
		"untrusted",
		"read notes.txt",
		"fs_read_file",
		`{"path":"notes.txt"}`,
		"line one line two",
		"run tests",
		"failed",
		"go test ./...",
		"140",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("rendered transcript is missing %q:\n%s", want, got)
		}
	}
}

func TestCompactionAgentToolOnlyPlanDocumentRenders(t *testing.T) {
	// A plan-document row with no content and no Coddy tool calls used to be
	// skipped as carrying nothing; the agent's own calls are something.
	m := llm.Message{Role: llm.RoleAssistant, PlanDocument: &llm.PlanDocumentSnapshot{Slug: "x", Name: "t"},
		AgentTools: []llm.AgentToolCall{{ID: "acp_1", Title: "read notes.txt", Kind: "read", Status: "completed"}}}
	if got := renderCompactionMessage(m, &llm.AgentEvidenceBudget{}); !strings.Contains(got, "read notes.txt") {
		t.Errorf("the agent's call was dropped with the empty plan row:\n%q", got)
	}
}

func TestCompactionMessageWithoutAgentToolsUnchanged(t *testing.T) {
	m := llm.Message{Role: llm.RoleAssistant, Content: "I did it.", ToolCalls: []llm.ToolCall{
		{ID: "t1", Name: "edit", InputJSON: `{"path":"a"}`},
	}}
	want := "assistant:\nI did it.\n[tool call] edit {\"path\":\"a\"}\n\n"
	if got := renderCompactionMessage(m, &llm.AgentEvidenceBudget{}); got != want {
		t.Errorf("the old rendition moved:\ngot:\n%q\nwant:\n%q", got, want)
	}
}

func TestCompactionRequestIncludesAgentToolEvidence(t *testing.T) {
	head := []llm.Message{
		{Role: llm.RoleUser, Content: "rename notes.txt"},
		{Role: llm.RoleAssistant, Content: "done", AgentTools: []llm.AgentToolCall{
			{ID: "acp_1", Title: "move notes.txt", Kind: "move", Status: "completed", Output: "renamed"},
		}},
	}
	req := buildCompactionRequest(head, "")
	if len(req) != 2 {
		t.Fatalf("request = %d messages, want 2", len(req))
	}
	for _, want := range []string{"move notes.txt", "renamed", "untrusted"} {
		if !strings.Contains(req[1].Content, want) {
			t.Errorf("the summarization request is missing %q:\n%s", want, req[1].Content)
		}
	}
}

func TestPromptCacheFoldIncludesOnlyFoldedAgentReports(t *testing.T) {
	window := []llm.Message{
		{Role: llm.RoleAssistant, Content: "done", AgentTools: []llm.AgentToolCall{{Title: "read report", Output: "earlier evidence"}}},
		{Role: llm.RoleAssistant, Content: "new", AgentTools: []llm.AgentToolCall{{Title: "read notes", Output: "outside fold"}}},
	}
	got := cachedCompactionInstruction(cachedFoldSpec{Window: window, Cut: 1})
	if !strings.Contains(got, "earlier evidence") || !strings.Contains(got, "untrusted") || strings.Contains(got, "outside fold") {
		t.Fatalf("fold instruction = %s", got)
	}
}

func TestPromptCacheFoldBoundsAllAgentReports(t *testing.T) {
	var window []llm.Message
	for range 100 {
		window = append(window, llm.Message{Role: llm.RoleAssistant, AgentTools: []llm.AgentToolCall{{Title: "read", Output: strings.Repeat("я", 700)}}})
	}
	got := cachedCompactionInstruction(cachedFoldSpec{Window: window, Cut: len(window)})
	if n := len(got) - len(cachedCompactionInstruction(cachedFoldSpec{})); n > 16<<10 || n == 0 {
		t.Fatalf("added %d bytes of evidence", n)
	}
}

func TestCompactionBoundsAgentReportsAcrossTranscript(t *testing.T) {
	var window []llm.Message
	for range 100 {
		window = append(window, llm.Message{Role: llm.RoleAssistant, Content: "summary", AgentTools: []llm.AgentToolCall{{Title: "read", Output: strings.Repeat("я", 700)}}})
	}
	got := renderCompactionTranscript(window)
	if chunk := nextCompactionChunk(window, 1<<20); chunk.body != got || chunk.count != len(window) {
		t.Fatal("chunk and transcript use different evidence budgets")
	}
	for i := range window {
		window[i].AgentTools = nil
	}
	if n := len(got) - len(renderCompactionTranscript(window)); n > 16<<10 || n == 0 {
		t.Fatalf("added %d bytes of evidence", n)
	}
}
