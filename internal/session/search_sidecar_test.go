package session

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/EvilFreelancer/coddy-agent/internal/llm"
)

func TestHistorySearchSidecarLifecycle(t *testing.T) {
	fs, st := savedState(t, "sess_index", 0)
	file := filepath.Join(st.SessionDir, "search.txt")
	st.ReplaceMessagesWithoutPersist([]llm.Message{
		{Role: llm.RoleUser, Content: "Начало\n\n<coddy_attachment path=\"a.txt\" name=\"a.txt\">\n<![CDATA[hiddenasset]]>\n</coddy_attachment>"},
		{Role: llm.RoleTool, Content: "hiddentool"},
		{Role: llm.RoleUser, Content: "hiddensummary", CompactionSummary: true},
		{Role: llm.RoleUser, Content: "hiddenwake", BackgroundWake: &llm.BackgroundWake{}},
		{Role: llm.RoleUser, Content: "hiddengoal", GoalTurn: &llm.GoalTurn{}},
		{Role: llm.RoleUser, Content: "hiddennotice", InterruptedTurn: true},
		{Role: llm.RoleAssistant, Content: "Ответ", Reasoning: "hiddenreasoning"},
	})
	save := func() {
		t.Helper()
		if err := fs.Save(st); err != nil {
			t.Fatal(err)
		}
	}
	read := func() []byte {
		t.Helper()
		d, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	save()
	data := read()
	if bytes.Contains(data, []byte("hidden")) || !bytes.Contains(data, []byte("ответ")) {
		t.Fatal("wrong projection")
	}
	info, err := os.Stat(file)
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm()&0077 != 0 {
		t.Fatal("searchable text is not private")
	}
	save()
	again, err := os.Stat(file)
	if err != nil || !os.SameFile(info, again) {
		t.Fatal("metadata save rewrote the index")
	}
	st.AddMessage(llm.Message{Role: llm.RoleUser, Content: "Appendix"})
	save()
	data = read()
	if !bytes.HasSuffix(data, []byte("ответ\nappendix\n")) {
		t.Fatal("missing appended text")
	}
	load := func() string {
		t.Helper()
		var fresh transcriptSearchCache
		text, err := fresh.read(t.Context(), filepath.Join(st.SessionDir, messagesFile))
		if err != nil {
			t.Fatal(err)
		}
		return text
	}
	want := load()
	if !strings.Contains(want, "начало") || !strings.Contains(want, "appendix") {
		t.Fatal("restart lost text")
	}
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	if load() != want || !bytes.Equal(read(), data) {
		t.Fatal("legacy scan and save disagree")
	}
	data[len(data)-2] ^= 1
	if err := os.WriteFile(file, data, 0600); err != nil {
		t.Fatal(err)
	}
	if load() != want || bytes.Equal(read(), data) {
		t.Fatal("corruption survived restart")
	}
	st.ReplaceMessagesWithoutPersist([]llm.Message{{Role: llm.RoleUser, Content: "Rewound"}})
	save()
	if load() != "rewound\n" || bytes.Contains(read(), []byte("appendix")) {
		t.Fatal("rewind left stale text")
	}
}

func TestHistorySearchSidecarFailure(t *testing.T) {
	fs, st := savedState(t, "sess_cache_link", 0)
	name := filepath.Join(st.SessionDir, "search.txt")
	if err := os.Remove(name); err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	victim := filepath.Join(t.TempDir(), "target")
	if err := os.WriteFile(victim, []byte("unrelated"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(victim, name); err != nil {
		t.Skip(err)
	}
	st.AddMessage(llm.Message{Role: llm.RoleUser, Content: "Keep this"})
	if err := fs.Save(st); err != nil {
		t.Fatal(err)
	}
	var fresh transcriptSearchCache
	got, err := fresh.read(t.Context(), filepath.Join(st.SessionDir, messagesFile))
	if err != nil || got != "keep this\n" {
		t.Fatal("sidecar failure broke search")
	}
	if data, err := os.ReadFile(victim); err != nil || string(data) != "unrelated" {
		t.Fatal("sidecar followed symlink")
	}
}

func TestHistorySearchRepairSkipsConcurrentSave(t *testing.T) {
	fs, st := savedState(t, "sess_lock", 4)
	name := filepath.Join(st.SessionDir, searchSidecar)
	if err := os.Remove(name); err != nil {
		t.Fatal(err)
	}
	unlock, err := fs.lockSessionBundle(st.SessionDir)
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	// The save owns the publish point, even when a concurrent scan can still
	// read the preceding transcript. Don't wait for the writer or race it.
	path := filepath.Join(st.SessionDir, messagesFile)
	entry, err := loadSearchText(t.Context(), path)
	if err != nil || entry.text == "" {
		t.Fatal("a busy writer blocked search")
	}
	if _, err := os.Lstat(name); !os.IsNotExist(err) {
		t.Fatal("published search text during another writer's save")
	}
}

func TestHistorySearchOversizeRemovesPrevious(t *testing.T) {
	_, st := savedState(t, "sess_large", 2)
	path := filepath.Join(st.SessionDir, messagesFile)
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := saveSearchText(path, info, strings.Repeat("z", maxSearchCacheBytes+1)); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(filepath.Join(st.SessionDir, searchSidecar)); !os.IsNotExist(err) {
		t.Fatal("oversized replacement retained old text")
	}
}

func TestHistorySearchInPlaceReplacement(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" && runtime.GOOS != "freebsd" {
		t.Skip("requires a Unix metadata change stamp")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, messagesFile)
	write := func(word string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(`{"messages":[{"role":"user","content":"`+word+`"}]}`), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("before")
	var cache transcriptSearchCache
	if _, err := cache.read(t.Context(), path); err != nil {
		t.Fatal(err)
	}
	before, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(15 * time.Millisecond)
	write("second")
	if err := os.Chtimes(path, before.ModTime(), before.ModTime()); err != nil {
		t.Fatal(err)
	}
	var cold transcriptSearchCache
	for _, c := range []*transcriptSearchCache{&cache, &cold} {
		if got, err := c.read(t.Context(), path); err != nil || got != "second\n" {
			t.Errorf("stale text %q (%v)", got, err)
		}
	}
}
