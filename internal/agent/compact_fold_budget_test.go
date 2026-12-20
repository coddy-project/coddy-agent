package agent

import (
	"context"
	"reflect"
	"strings"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/llm"
)

func TestFoldConfiguredInstructionsBudgetFallback(t *testing.T) {
	small := &compactCannedProvider{t: t, summary: "small"}
	large := &compactCannedProvider{t: t, summary: "large"}
	ag := compactTestAgent(t, seededCompactState(t, 2), config.Compaction{}, large)
	secret := strings.TrimSpace(strings.Repeat("secret-rule ", 80))
	ag.cfg.Compaction.Instructions = secret
	ag.cfg.Models = []config.ModelEntry{{Model: "fake/small", MaxContextTokens: 500, MaxTokens: 100}, {Model: "fake/model", MaxContextTokens: 20000, MaxTokens: 100}}
	chain := []compactionCandidate{{provider: small, modelID: "fake/small"}, {provider: large, modelID: "fake/model"}}
	out, used, _, err := ag.foldFlattened(context.Background(), chain, nil, longHead(2, 2000), secret, nil)
	if err != nil || out != "large" || used != "fake/model" {
		t.Fatalf("fold = %q by %q, %v", out, used, err)
	}
	if len(small.requests) != 0 {
		t.Fatal("small candidate was called")
	}
	for _, req := range large.requests {
		if !strings.Contains(transcriptText(req), secret) {
			t.Fatal("instructions lost")
		}
	}
}

func TestFoldConfiguredInstructionsBudgetError(t *testing.T) {
	p := &compactCannedProvider{t: t, summary: "unexpected"}
	ag := compactTestAgent(t, seededCompactState(t, 2), config.Compaction{}, p)
	secret := strings.TrimSpace(strings.Repeat("secret-rule ", 80))
	ag.cfg.Compaction.Instructions = secret
	ag.cfg.Models[0].MaxContextTokens = 500
	chain := []compactionCandidate{{provider: p, modelID: "fake/model"}}
	_, _, _, err := ag.foldFlattened(context.Background(), chain, nil, longHead(1, 100), secret, nil)
	if err == nil || !strings.Contains(err.Error(), "compaction.instructions") || strings.Contains(err.Error(), secret) {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(p.requests) != 0 {
		t.Fatal("candidate was called")
	}
}

func TestFoldConfiguredInstructionsEveryPass(t *testing.T) {
	p := &compactCannedProvider{t: t, summary: "SUMMARY"}
	ag := compactTestAgent(t, seededCompactState(t, 2), config.Compaction{}, p)
	ag.cfg.Compaction.Instructions = "keep paths"
	ag.cfg.Models[0].MaxContextTokens = 3000
	head := []llm.Message{{Role: llm.RoleUser, Content: strings.Repeat("a", 4000)}, {Role: llm.RoleUser, Content: strings.Repeat("b", 4000)}, {Role: llm.RoleUser, Content: strings.Repeat("c", 4000)}}
	chain := []compactionCandidate{{provider: p, modelID: "fake/model"}}
	_, _, steps, err := ag.foldFlattened(context.Background(), chain, nil, head, "keep paths", nil)
	if err != nil || steps < 2 {
		t.Fatalf("steps = %d, err = %v", steps, err)
	}
	for _, req := range p.requests {
		if !strings.Contains(transcriptText(req), "keep paths") {
			t.Fatal("pass lost instructions")
		}
	}
}

func TestFoldBlankConfiguredInstructionsKeepsLegacyRequests(t *testing.T) {
	p := &compactCannedProvider{t: t, summary: "SUMMARY"}
	ag := compactTestAgent(t, seededCompactState(t, 2), config.Compaction{}, p)
	ag.cfg.Models[0].MaxContextTokens = 100
	chain := []compactionCandidate{{provider: p, modelID: "fake/model"}}
	head := longHead(1, 2000)
	_, _, _, err := ag.foldFlattened(context.Background(), chain, nil, head, "one-time instructions", nil)
	if err != nil {
		t.Fatal(err)
	}
	first := p.requests
	p.requests = nil
	ag.cfg.Compaction.Instructions = " \n\t"
	_, _, _, err = ag.foldFlattened(context.Background(), chain, nil, head, "one-time instructions", nil)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(first, p.requests) {
		t.Fatal("blank configured instructions changed requests")
	}
}

func TestFoldMergeInstructionsCountTowardMinimum(t *testing.T) {
	p := &compactCannedProvider{t: t, summary: "SUMMARY"}
	ag := compactTestAgent(t, seededCompactState(t, 2), config.Compaction{Instructions: "keep paths"}, p)
	instructions := withChainMergeInstructions("keep paths", 500)
	minimum := estimateMessagesTokens(compactionRequest("", "", "", instructions))
	ag.cfg.Models[0].MaxContextTokens = minimum + ag.cfg.Models[0].MaxTokens - 1
	chain := []compactionCandidate{{provider: p, modelID: "fake/model"}}
	_, _, _, err := ag.foldFlattened(context.Background(), chain, nil, longHead(2, 100), instructions, nil)
	if err == nil || len(p.requests) != 0 {
		t.Fatalf("merge fold err = %v, calls = %d", err, len(p.requests))
	}
}
