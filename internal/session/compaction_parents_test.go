package session

import (
	"encoding/json"
	"reflect"
	"slices"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/llm"
)

func parentTestMerge(content string, parents, depth int) llm.Message {
	m := blockMsg(content)
	m.CompactionParents = parents
	m.CompactionDepth = depth
	return m
}

func TestPromptCacheCompactionParentWindow(t *testing.T) {
	root := NewCompactionSummaryMessage("root", "m")
	prompt := llm.Message{Role: llm.RoleUser, Content: "hidden opening prompt"}
	tail := llm.Message{Role: llm.RoleAssistant, Content: "tail"}
	older := parentTestMerge("older pair", 2, 1)
	younger := parentTestMerge("younger pair", 2, 1)
	nested := parentTestMerge("two merges", 2, 2)

	// The younger pair was merged first. Inserting the older merge later
	// must affect neither the younger replacement nor the following block.
	youngerFirst := []llm.Message{root, prompt, blockMsg("a"), tail, blockMsg("b"), blockMsg("c"), blockMsg("d"), younger, blockMsg("e"), tail}
	both := slices.Insert(slices.Clone(youngerFirst), 5, older)
	all := slices.Insert(slices.Clone(both), 9, nested)
	for _, tc := range []struct {
		name   string
		rows   []llm.Message
		blocks []int
		tail   int
	}{
		{"younger first", youngerFirst, []int{0, 2, 4, 7, 8}, 9},
		{"older inserted afterward", both, []int{0, 5, 8, 9}, 10},
		{"nested", all, []int{0, 9, 10}, 11},
		{"rewind to before the nested merge", all[:9], []int{0, 5, 8}, 9},
	} {
		t.Run(tc.name, func(t *testing.T) {
			blocks, tailStart := LLMWindow(tc.rows)
			if !slices.Equal(blocks, tc.blocks) || tailStart != tc.tail {
				t.Fatalf("window = %v, %d; want %v, %d", blocks, tailStart, tc.blocks, tc.tail)
			}
			want := make([]llm.Message, 0, len(tc.blocks)+len(tc.rows)-tc.tail)
			for _, i := range tc.blocks {
				row := tc.rows[i]
				row.CompactionParents = 0
				want = append(want, row)
			}
			want = append(want, tc.rows[tc.tail:]...)
			active := MessagesForLLM(tc.rows)
			if !reflect.DeepEqual(active, want) || !reflect.DeepEqual(MessagesForLLM(active), want) {
				t.Fatal("projection did not return the same normalized active rows on both passes")
			}
			st := &State{Messages: tc.rows}
			rows, rawBlocks, offset := st.CompactionSnapshot()
			if !slices.Equal(rawBlocks, tc.blocks) || len(rows) != len(want)+1 || len(rows)-len(tc.rows[tc.tail:])+offset != tc.tail || !reflect.DeepEqual(rows[1], prompt) {
				t.Fatalf("snapshot did not preserve the hidden opening prompt and raw indexes: %v, %d", rawBlocks, offset)
			}
			if got := MessagesForLLM(rows); !reflect.DeepEqual(got, want) {
				t.Fatal("snapshot projection exposed the hidden prompt or replayed a merge")
			}
		})
	}
	if all[5].CompactionParents != 2 || all[8].CompactionParents != 2 || all[9].CompactionParents != 2 {
		t.Fatal("projection changed the raw transcript")
	}

	data, err := json.Marshal(all)
	if err != nil {
		t.Fatal(err)
	}
	var replay []llm.Message
	if err := json.Unmarshal(data, &replay); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(replay, all) || !reflect.DeepEqual(MessagesForLLM(replay), MessagesForLLM(all)) {
		t.Fatal("JSON round trip changed merge metadata or its projection")
	}
}

func TestLLMWindowCompactionParentsWithLegacyRootsAndInvalidCounts(t *testing.T) {
	root := NewCompactionSummaryMessage("root", "m")
	anchor := NewCompactionSummaryMessage("anchored", "m")
	anchor.CompactionKeepFirst = true
	for _, tc := range []struct {
		name string
		rows []llm.Message
		want []int
	}{
		{"before unmarked root", []llm.Message{root, blockMsg("old"), root, blockMsg("a"), blockMsg("b"), parentTestMerge("pair", 2, 1)}, []int{2, 5}},
		{"after legacy anchor", []llm.Message{root, blockMsg("archived"), anchor, blockMsg("a"), blockMsg("b"), parentTestMerge("pair", 2, 1)}, []int{0, 2, 5}},
		{"legacy anchor after replacement", []llm.Message{root, blockMsg("a"), parentTestMerge("pair", 2, 1), blockMsg("b"), anchor}, []int{2, 4}},
		{"single active merge", []llm.Message{root, blockMsg("a"), parentTestMerge("pair", 2, 1)}, []int{2}},
		{"sparse archive with both parents", []llm.Message{root, {}, blockMsg("a"), {}, blockMsg("b"), parentTestMerge("pair", 2, 1)}, []int{0, 5}},
		{"sparse archive", []llm.Message{blockMsg("remaining"), parentTestMerge("unavailable children", 2, 1), blockMsg("later")}, []int{0, 1, 2}},
		{"too many active parents", []llm.Message{root, anchor, blockMsg("a"), blockMsg("b"), parentTestMerge("pair", 2, 1), parentTestMerge("oversize", 5, 2)}, []int{0, 1, 4, 5}},
		{"one parent", []llm.Message{root, blockMsg("a"), parentTestMerge("one", 1, 1)}, []int{0, 1, 2}},
		{"negative parents", []llm.Message{root, blockMsg("a"), parentTestMerge("negative", -2, 1)}, []int{0, 1, 2}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			blocks, tail := LLMWindow(tc.rows)
			if !slices.Equal(blocks, tc.want) || tail != len(tc.rows) {
				t.Fatalf("window = %v, %d; want %v, %d", blocks, tail, tc.want, len(tc.rows))
			}
			active := MessagesForLLM(tc.rows)
			if !reflect.DeepEqual(MessagesForLLM(active), active) {
				t.Fatal("projection was not idempotent")
			}
		})
	}
}

func TestRewindPrefixDigestIncludesMergeMetadata(t *testing.T) {
	left := []llm.Message{parentTestMerge("summary", 2, 1)}
	original := prefixDigest(left)
	left[0].CompactionParents++
	if prefixDigest(left) == original {
		t.Fatal("rewind digest missed changed merge parents")
	}
	left[0].CompactionParents--
	left[0].CompactionDepth++
	if prefixDigest(left) == original {
		t.Fatal("rewind digest missed changed merge depth")
	}
}
