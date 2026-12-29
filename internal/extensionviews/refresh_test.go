package extensionviews

import (
	"context"
	"errors"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestPanelActionShape(t *testing.T) {
	h := activityHost(t)
	f := frames(t, h, nil)[0]
	for _, in := range []Input{
		{Action: Action{ID: "$scroll"}, Start: 1},
		{Action: Action{ID: "go"}, Value: "unexpected"},
		{Action: Action{ID: "hit"}, X: 5, Y: 1},
		{Action: Action{ID: "hit"}, X: 2, Y: 0},
		{Action: Action{ID: "missing"}},
	} {
		in.Key, in.Revision = f.Key, f.Revision
		next := frames(t, h, &in)[0]
		if in.Handled || next.Revision != f.Revision {
			t.Errorf("invalid action affected panel: %+v", in)
		}
		f = next
	}
	in := Input{Key: f.Key, Revision: f.Revision, Action: Action{ID: "hit"}, X: 4, Y: 2}
	frames(t, h, &in)
	if !in.Handled {
		t.Error("valid click ignored")
	}
}

func TestCancelledRefreshDoesNotConsumeEvents(t *testing.T) {
	h := activityHost(t)
	frames(t, h, nil)
	for i := range 512 {
		Publish(h.key.home, "s", "usage.changed", map[string]any{"used": i, "size": 1000})
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := h.Step(ctx, 42, 10, nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancel: %v", err)
	}
	if v := frames(t, h, nil)[0].View; v.Children[1].Text != "512" {
		t.Fatal(v)
	}
}

func TestEditTruncatesOnRuneBoundary(t *testing.T) {
	home := t.TempDir()
	h := New(home, "s", home, "cli")
	defer h.Close()
	h.setReader(true)
	Edit(home, "s", home, "test.txt", "a", strings.Repeat("界", 6000))
	if patch := h.f.since(0)[0].patch; !utf8.ValidString(patch) || !strings.HasSuffix(patch, "[truncated]") {
		t.Fatal("invalid truncated patch")
	}
}
