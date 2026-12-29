//go:build cli

package tui

import (
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestPanelMouseRestoresInlineFrame(t *testing.T) {
	term := newFakeTerminal(40, 4)
	s := NewMainScreen(term)
	content := NewText("original inline", 0, 0, nil)
	s.Root.AddChild(content)
	s.RenderNow()
	term.reset()
	s.SetPanelScreen(true, true)
	s.SetPanelScreen(true, true)
	if got := term.all(); strings.Count(got, "\x1b[?1049h") != 1 || !strings.Contains(got, "\x1b[H") || !strings.Contains(got, "\x1b[?1006h") || !strings.Contains(got, "\x1b[?1000h") {
		t.Fatalf("panel entry = %q", got)
	}
	content.SetText("outside viewport\n1\n2\n3\n4\n5")
	s.RenderNow()
	term.cols++
	s.RenderNow()
	term.cols--
	s.RenderNow()
	if got := term.all(); strings.Contains(got, "\x1b[3J") || strings.Contains(got, "outside viewport") {
		t.Fatalf("panel replayed offscreen text or erased scrollback: %q", got)
	}
	term.reset()
	s.SetPanelScreen(false, false)
	s.SetPanelScreen(false, false)
	content.SetText("original inline")
	s.RenderNow()
	if got := term.all(); got != "\x1b[?1000l\x1b[?1006l\x1b[?1049l" {
		t.Fatalf("panel exit repainted the main buffer or changed modes: %q", got)
	}
	term.reset()
	content.SetText("changed inline")
	s.RenderNow()
	if got := term.all(); !strings.Contains(got, "\r\x1b[2Kchanged inline") || strings.Contains(got, "\x1b[3J") {
		t.Fatalf("inline diff was not restored: %q", got)
	}
}

func TestPanelMouseRestoresModesOnFinishAndStop(t *testing.T) {
	for _, tc := range []struct {
		name string
		end  func(*MainScreen)
	}{{"finish", (*MainScreen).FinishInline}, {"stop", (*MainScreen).Stop}} {
		t.Run(tc.name, func(t *testing.T) {
			term := newFakeTerminal(40, 4)
			s := NewMainScreen(term)
			s.Root.AddChild(NewText("panel", 0, 0, nil))
			s.SetPanelScreen(true, true)
			s.RenderNow()
			term.reset()
			tc.end(s)
			s.Stop()
			s.SetPanelScreen(true, true)
			s.RenderNow()
			if got := term.all(); got != "\x1b[?1000l\x1b[?1006l\x1b[?1049l" {
				t.Fatalf("panel teardown = %q", got)
			}
		})
	}
}

func TestPanelMouseResumeAfterWidthChangeDoesNotReplayInlineHistory(t *testing.T) {
	term := newFakeTerminal(40, 3)
	s := NewMainScreen(term)
	s.Root.AddChild(NewText("old scrollback row\n1\n2\n3\n4", 0, 0, nil))
	s.RenderNow()
	s.SetPanelScreen(true, true)
	term.cols--
	s.RenderNow()
	term.reset()
	s.SetPanelScreen(false, false)
	s.RenderNow()
	if got := term.all(); strings.Contains(got, "old scrollback row") || strings.Contains(got, "\x1b[3J") || !strings.Contains(got, "4") {
		t.Fatalf("inline recovery replayed or erased scrollback: %q", got)
	}
}

func TestPanelPointUsesRenderedViewportOnly(t *testing.T) {
	term := newFakeTerminal(20, 3)
	s := NewMainScreen(term)
	content := NewText("0\n1\n2\n3\n4", 0, 0, nil)
	s.Root.AddChild(content)
	check := func(x, y, wantRow int) {
		t.Helper()
		col, row, ok := s.PanelPoint(x, y)
		if ok != (wantRow >= 0) || ok && (col != x || row != wantRow) {
			t.Fatalf("PanelPoint(%d, %d) = (%d, %d, %t), want row %d", x, y, col, row, ok, wantRow)
		}
	}
	s.RenderNow()
	check(0, 0, -1)
	s.SetPanelScreen(true, true)
	check(0, 0, -1)
	s.RenderNow()
	check(2, 0, 2)
	check(19, 2, 4)
	check(20, 2, -1)
	check(0, 3, -1)
	check(-1, 0, -1)
	check(0, -1, -1)
	term.rows = 4
	check(0, 0, -1)
	term.rows = 3
	check(0, 0, -1)
	s.RenderNow()
	check(0, 0, 2)
	content.SetText("short")
	s.RenderNow()
	check(0, 0, 0)
	check(0, 1, -1)
	s.SetPanelScreen(false, false)
	check(0, 0, -1)
}

type panelEpochTerminal struct {
	*fakeTerminal
	epoch uint64
}

func (t *panelEpochTerminal) panelSize() (int, int, uint64) {
	return t.cols, t.rows, t.epoch
}

func TestPanelMouseResizeEpochAndOffscreenDiff(t *testing.T) {
	term := &panelEpochTerminal{fakeTerminal: newFakeTerminal(40, 3)}
	s := NewMainScreen(term)
	content := NewText("old\n1\n2\n3", 0, 0, nil)
	s.Root.AddChild(content)
	s.SetPanelScreen(true, true)
	s.RenderNow()
	term.reset()
	content.SetText("new\n1\n2\n3")
	s.RenderNow()
	if got := term.all(); got != "" {
		t.Fatalf("offscreen change repainted the viewport: %q", got)
	}
	term.epoch += 2 // the terminal resized and returned to the same dimensions
	if _, _, ok := s.PanelPoint(0, 0); ok {
		t.Fatal("coordinates from before the resize were accepted")
	}
	s.RenderNow()
	if _, row, ok := s.PanelPoint(0, 0); !ok || row != 1 {
		t.Fatalf("fresh coordinates = row %d, ok = %t", row, ok)
	}
}

func TestChildOffsetRequiresValidRender(t *testing.T) {
	var c Container
	first := NewText("one\ntwo", 0, 0, nil)
	second := NewText("three", 0, 0, nil)
	check := func(child Component, start, height int, ok bool) {
		t.Helper()
		gotStart, gotHeight, gotOK := c.ChildOffset(child)
		if gotOK != ok || ok && (gotStart != start || gotHeight != height) {
			t.Fatalf("offset = (%d, %d, %t), want (%d, %d, %t)", gotStart, gotHeight, gotOK, start, height, ok)
		}
	}
	c.AddChild(first)
	c.AddChild(second)
	check(second, 0, 0, false)
	c.Render(30)
	check(second, 2, 1, true)
	c.Invalidate()
	check(second, 0, 0, false)
	c.Render(30)
	c.RemoveChild(first)
	check(second, 0, 0, false)
	c.Render(30)
	check(second, 0, 1, true)
	c.Clear()
	check(second, 0, 0, false)
}

func TestParsePanelMouse(t *testing.T) {
	for _, tc := range []struct {
		packet      string
		x, y, wheel int
		ok          bool
	}{
		{"\x1b[<0;1;2M", 0, 1, 0, true},
		{"\x1b[<64;120;42M", 119, 41, -1, true},
		{"\x1b[<65;4;5M", 3, 4, 1, true},
		{packet: "\x1b[<0;1;2m"},
		{packet: "\x1b[<1;1;2M"},
		{packet: "\x1b[<2;1;2M"},
		{packet: "\x1b[<4;1;2M"},
		{packet: "\x1b[<32;1;2M"},
		{packet: "\x1b[<66;1;2M"},
		{packet: "\x1b[<0;0;2M"},
		{packet: "\x1b[<0;1;0M"},
		{packet: "\x1b[<0;+1;2M"},
		{packet: "\x1b[<0;1;2;3M"},
		{packet: "\x1b[<0;;2M"},
		{packet: "\x1b[<0;999999999999999999999;2M"},
		{packet: "\x1b[<0;1;2"},
		{packet: "\x1b[<0;1;2MX"},
	} {
		x, y, wheel, ok := ParsePanelMouse([]byte(tc.packet))
		if ok != tc.ok || ok && (x != tc.x || y != tc.y || wheel != tc.wheel) {
			t.Errorf("ParsePanelMouse(%q) = (%d, %d, %d, %t)", tc.packet, x, y, wheel, ok)
		}
	}
}

func TestStdinBufferReassemblesPanelMouseAndDropsIgnoredReports(t *testing.T) {
	var got []string
	b := NewStdinBuffer(time.Hour)
	b.Emit = func(seq []byte) { got = append(got, string(seq)) }
	for _, chunk := range []string{"a\x1b", "[", "<0;1", "2;", "3M\x1b[<0;12;3", "m\x1b[<32;4;5M\x1b[M", " !!\x1b[<65;1;1M\x1b[A", "b"} {
		b.Feed([]byte(chunk))
	}
	if want := []string{"a", "\x1b[<0;12;3M", "\x1b[<65;1;1M", "\x1b[A", "b"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("buffer emitted %q, want %q", got, want)
	}
}
