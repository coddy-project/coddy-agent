// Package extensionviews executes portable views for interactive clients.
package extensionviews

import (
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

type Event struct {
	Type     string         `json:"type"`
	Sequence uint64         `json:"sequence"`
	Turn     uint64         `json:"turnId"`
	Time     int64          `json:"timestamp"`
	Data     map[string]any `json:"data"`
	patch    string
	path     string
}

type feedKey struct{ home, session string }
type feed struct {
	mu             sync.Mutex
	users, readers int
	sequence, turn uint64
	history        []Event
	bytes          int
}

var feeds = struct {
	sync.Mutex
	items map[feedKey]*feed
}{items: map[feedKey]*feed{}}

func watch(k feedKey) *feed {
	feeds.Lock()
	defer feeds.Unlock()
	f := feeds.items[k]
	if f == nil {
		f = &feed{}
		feeds.items[k] = f
	}
	f.users++
	return f
}
func unwatch(k feedKey) {
	feeds.Lock()
	defer feeds.Unlock()
	if f := feeds.items[k]; f != nil {
		f.users--
		if f.users == 0 {
			delete(feeds.items, k)
		}
	}
}
func lookup(home, session string) *feed {
	feeds.Lock()
	defer feeds.Unlock()
	return feeds.items[feedKey{home, session}]
}

// Publish projects only known, non-content fields into the interactive feed.
func Publish(home, session, kind string, fields map[string]any) {
	f := lookup(home, session)
	if f == nil {
		return
	}
	data := map[string]any{}
	switch kind {
	case "turn.started":
	case "turn.ended":
		kind = "turn.completed"
		if fields["error"] == true {
			kind = "turn.failed"
		}
		if fields["stop_reason"] == "cancelled" {
			kind = "turn.cancelled"
		}
	case "permission.answered":
		kind = "permission.resolved"
	case "tool.finished":
		kind = "tool.completed"
		if fields["status"] == "failed" {
			kind = "tool.failed"
		}
		if fields["status"] == "cancelled" {
			kind = "tool.cancelled"
		}
	case "usage.changed", "tool.started", "permission.requested", "agent.spawned", "agent.completed", "agent.failed":
	default:
		return
	}
	for _, key := range []string{"mode", "name", "call_id", "agentId", "answered", "status", "used", "size", "verdict"} {
		if value, ok := fields[key]; ok {
			data[key] = value
		}
	}
	f.add(Event{Type: kind, Data: data})
}

// Edit never puts file contents onto the broadcast extension bus. A bounded
// one-hunk preview preserves the order of multiple edits to the same file.
func Edit(home, session, cwd, path, before, after string) {
	f := lookup(home, session)
	if f == nil {
		return
	}
	if !filepath.IsAbs(path) {
		path = filepath.Join(cwd, path)
	}
	rel, err := filepath.Rel(cwd, path)
	if err != nil || !filepath.IsLocal(rel) {
		return
	}
	f.mu.Lock()
	read := f.readers > 0
	f.mu.Unlock()
	var patch string
	if read {
		patch = "[preview unavailable]"
		if len(before)+len(after) < 64<<10 && utf8.ValidString(before) && utf8.ValidString(after) && !strings.ContainsRune(before, 0) && !strings.ContainsRune(after, 0) {
			a, b := strings.Split(before, "\n"), strings.Split(after, "\n")
			for len(a) > 0 && len(b) > 0 && a[0] == b[0] {
				a, b = a[1:], b[1:]
			}
			for len(a) > 0 && len(b) > 0 && a[len(a)-1] == b[len(b)-1] {
				a, b = a[:len(a)-1], b[:len(b)-1]
			}
			var out strings.Builder
			for _, s := range a {
				out.WriteString("- " + s + "\n")
			}
			for _, s := range b {
				out.WriteString("+ " + s + "\n")
			}
			patch = out.String()
			if len(patch) > 16384 {
				end := 16384
				for !utf8.RuneStart(patch[end]) {
					end--
				}
				patch = patch[:end] + "\n[truncated]"
			}
		}
	}
	f.add(Event{Type: "file.editApplied", path: filepath.ToSlash(rel), patch: patch, Data: map[string]any{}})
}
func (f *feed) add(e Event) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if e.Type == "turn.started" {
		f.turn++
	}
	f.sequence++
	e.Turn = f.turn
	e.Sequence = f.sequence
	e.Time = time.Now().UnixMilli()
	if f.readers == 0 {
		e.patch = ""
	}
	f.history = append(f.history, e)
	f.bytes += len(e.patch)
	for len(f.history) > 512 || f.bytes > 8<<20 || f.history[0].Turn+1 < f.turn {
		f.bytes -= len(f.history[0].patch)
		f.history[0] = Event{}
		f.history = f.history[1:]
	}
}

func (f *feed) since(seq uint64) []Event {
	f.mu.Lock()
	defer f.mu.Unlock()
	i := len(f.history)
	for i > 0 && f.history[i-1].Sequence > seq {
		i--
	}
	return append([]Event{}, f.history[i:]...)
}
