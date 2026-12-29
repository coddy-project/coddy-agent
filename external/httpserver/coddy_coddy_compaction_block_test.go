//go:build http

package httpserver

import (
	"encoding/json"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/llm"
)

// A summary row that continues the chain of summaries says so on the messages
// route, beside compaction_summary, so a client can tell the rows the model
// reads in turn from the one that starts the chain (issue #361).
func TestLlmMsgsToCoddyOpenAIMarksACompactionBlock(t *testing.T) {
	out := llmMsgsToCoddyOpenAI([]llm.Message{
		{Role: llm.RoleUser, Content: "root", CompactionSummary: true},
		{Role: llm.RoleUser, Content: "block", CompactionSummary: true, CompactionBlock: true},
		{Role: llm.RoleUser, Content: "merged", CompactionSummary: true, CompactionKeepFirst: true},
		{Role: llm.RoleUser, Content: "u"},
	})
	if len(out) != 4 {
		t.Fatalf("len=%d", len(out))
	}
	if got, _ := out[1]["compaction_block"].(bool); !got {
		t.Fatalf("a block does not say so: %#v", out[1])
	}
	if got, _ := out[2]["compaction_keep_first"].(bool); !got {
		t.Fatalf("a merged summary does not preserve the first: %#v", out[2])
	}
	for _, i := range []int{0, 2, 3} {
		if _, ok := out[i]["compaction_block"]; ok {
			t.Fatalf("message %d carries compaction_block: %#v", i, out[i])
		}
	}
	for _, i := range []int{0, 1, 3} {
		if _, ok := out[i]["compaction_keep_first"]; ok {
			t.Fatalf("message %d carries compaction_keep_first: %#v", i, out[i])
		}
	}
}

func TestLlmMsgsToCoddyOpenAICompactionMergeMetadata(t *testing.T) {
	out := llmMsgsToCoddyOpenAI([]llm.Message{
		{Role: llm.RoleUser, CompactionSummary: true},
		{Role: llm.RoleUser, CompactionSummary: true, CompactionBlock: true},
		{Role: llm.RoleUser, CompactionSummary: true, CompactionBlock: true, CompactionParents: 2, CompactionDepth: 1},
		{Role: llm.RoleUser, CompactionSummary: true, CompactionBlock: true, CompactionParents: 3, CompactionDepth: 2},
		{Role: llm.RoleUser},
	})
	for i, want := range []struct{ parents, depth int }{{0, 0}, {0, 0}, {2, 1}, {3, 2}, {0, 0}} {
		for key, value := range map[string]int{"compaction_parents": want.parents, "compaction_depth": want.depth} {
			got, present := out[i][key]
			if value == 0 && present || value != 0 && (!present || got != value) {
				t.Errorf("message %d %s = %v (present %v), want %d", i, key, got, present, value)
			}
		}
	}
}

// The schema of a transcript message describes compaction_block beside
// compaction_summary.
func TestOpenAPIDescribesACompactionBlock(t *testing.T) {
	raw, err := json.Marshal(openAPISpec())
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]interface{}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	var found, described, keepFirstDescribed, parentsDescribed, depthDescribed bool
	var walk func(v interface{})
	walk = func(v interface{}) {
		switch x := v.(type) {
		case map[string]interface{}:
			if _, ok := x["compaction_summary"]; ok {
				found = true
				if p, ok := x["compaction_block"].(map[string]interface{}); ok && p["type"] == "boolean" {
					described = true
				}
				if p, ok := x["compaction_keep_first"].(map[string]interface{}); ok && p["type"] == "boolean" {
					keepFirstDescribed = true
				}
				if p, ok := x["compaction_parents"].(map[string]interface{}); ok && p["type"] == "integer" {
					parentsDescribed = true
				}
				if p, ok := x["compaction_depth"].(map[string]interface{}); ok && p["type"] == "integer" {
					depthDescribed = true
				}
			}
			for _, child := range x {
				walk(child)
			}
		case []interface{}:
			for _, child := range x {
				walk(child)
			}
		}
	}
	walk(doc)
	if !found || !described || !keepFirstDescribed || !parentsDescribed || !depthDescribed {
		t.Fatalf("message schema found = %v, block = %v, legacy = %v, parents = %v, depth = %v; want all", found, described, keepFirstDescribed, parentsDescribed, depthDescribed)
	}
}
