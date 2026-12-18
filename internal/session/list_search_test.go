package session

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/llm"
)

func TestHistorySearchText(t *testing.T) {
	fs, st := savedState(t, "sess_zephyr", 0)
	st.SetTitlePinned("Workshop")
	st.ReplaceMessagesWithoutPersist([]llm.Message{
		{Role: llm.RoleSystem, Content: "onlysystem"},
		{Role: llm.RoleUser, Content: "@notes.md\n\n<coddy_attachment path=\"notes.md\" name=\"notes.md\">\n<![CDATA[onlyattachment]]>\n</coddy_attachment>"},
		{Role: llm.RoleTool, Content: "onlytool"},
		{Role: llm.RoleAssistant, Content: "Резервная копия", Reasoning: "onlyreasoning"},
		{Role: llm.RoleUser, Content: "onlysummary", CompactionSummary: true},
		{Role: llm.RoleUser, Content: "onlywake", BackgroundWake: &llm.BackgroundWake{}},
		{Role: llm.RoleUser, Content: "onlygoal", GoalTurn: &llm.GoalTurn{}},
		{Role: llm.RoleUser, Content: "onlynotice", InterruptedTurn: true},
	})
	if err := fs.Save(st); err != nil {
		t.Fatal(err)
	}
	rows, err := fs.ListSnapshots("", false)
	if err != nil || len(rows) != 1 {
		t.Fatalf("list: %v, %v", rows, err)
	}
	check := func(q string, want int) {
		t.Helper()
		got, err := fs.FilterSnapshotListForSearch(rows, q)
		if err != nil || len(got) != want {
			t.Errorf("search %q: got %d rows, %v; want %d", q, len(got), err, want)
		}
	}
	check("  ", 1)
	check("WORKSHOP zeph", 1)
	check("  КОПИЯ\t zephyr  notes.md РЕЗ  ", 1)
	for _, q := range []string{"onlysystem", "onlytool", "onlyreasoning", "onlyattachment", "onlysummary", "onlywake", "onlygoal", "onlynotice", "копия missingterm"} {
		check(q, 0)
	}
	st.AddMessage(llm.Message{Role: llm.RoleUser, Content: "restore"})
	if err := fs.Save(st); err != nil {
		t.Fatal(err)
	}
	check("restore копия", 1)
	st.ReplaceMessagesWithoutPersist([]llm.Message{{Role: llm.RoleUser, Content: "replacement"}})
	if err := fs.Save(st); err != nil {
		t.Fatal(err)
	}
	check("restore", 0)
	check("replacement", 1)
	if err := os.WriteFile(filepath.Join(st.SessionDir, messagesFile), []byte(`{"messages":[`), 0600); err != nil {
		t.Fatal(err)
	}
	check("replacement", 0)
	check("workshop", 1)
}

func TestHistorySearchCacheReplacement(t *testing.T) {
	fs := &FileStore{Root: t.TempDir()}
	row := SessionListEntry{bundleDir: fs.Root, Title: "Fixture"}
	path := filepath.Join(fs.Root, messagesFile)
	write := func(path, word string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(`{"messages":[{"role":"user","content":"`+word+`"}]}`), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write(path, "before")
	if !fs.matchesSearch(t.Context(), row, []string{"fixture"}) || len(fs.searchCache.entries) != 0 {
		t.Fatal("metadata hit read the transcript")
	}
	if !fs.matchesSearch(t.Context(), row, []string{"before"}) {
		t.Fatal("missing original text")
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	next := path + ".tmp"
	write(next, "second")
	if err := os.Chtimes(next, info.ModTime(), info.ModTime()); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(next, path); err != nil {
		t.Fatal(err)
	}
	if !fs.matchesSearch(t.Context(), row, []string{"second"}) || fs.matchesSearch(t.Context(), row, []string{"before"}) {
		t.Fatal("cached text survived atomic replacement")
	}
}

func TestHistorySearchConcurrent(t *testing.T) {
	fs, _ := savedState(t, "sess_parallel", 12)
	rows, err := fs.ListSnapshots("", false)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := fs.FilterSnapshotListForSearchContext(ctx, rows, "repository"); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancel: %v", err)
	}
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			got, err := fs.FilterSnapshotListForSearchContext(t.Context(), rows, "repository answer")
			if err != nil || len(got) != 1 {
				t.Errorf("got %d rows: %v", len(got), err)
			}
		})
	}
	wg.Wait()
}

func TestHistorySearchCacheCapacity(t *testing.T) {
	path := filepath.Join(t.TempDir(), messagesFile)
	if err := os.WriteFile(path, []byte(`{"messages":[{"role":"assistant","content":"fresh"}]}`), 0600); err != nil {
		t.Fatal(err)
	}
	cache := transcriptSearchCache{entries: make(map[string]searchText)}
	for i := range maxCachedListMetaEntries {
		cache.entries[string(rune(i))] = searchText{text: "old"}
		cache.bytes += 3
	}
	if _, err := cache.read(t.Context(), path); err != nil {
		t.Fatal(err)
	}
	if cache.entries[path].text != "fresh\n" || len(cache.entries) > maxCachedListMetaEntries || cache.bytes != 3*(len(cache.entries)-1)+6 {
		t.Fatalf("new entry %q, %d entries, %d bytes", cache.entries[path].text, len(cache.entries), cache.bytes)
	}
}

func TestHistorySearchRejectsSymlink(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, messagesFile)
	if err := os.WriteFile(path, []byte(`{"messages":[]}`), 0600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "link")
	if err := os.Symlink(path, link); err != nil {
		t.Skip(err)
	}
	var cache transcriptSearchCache
	if _, err := cache.read(t.Context(), link); err == nil {
		t.Fatal("followed symlink")
	}
}
