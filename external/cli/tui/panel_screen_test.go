//go:build cli

package tui

import (
	"strings"
	"testing"
)

func TestPanelScreenWithoutMouse(t *testing.T) {
	term := newFakeTerminal(40, 12)
	s := NewMainScreen(term)
	s.Root.AddChild(NewText("desk", 0, 0, nil))
	s.RenderNow()
	term.reset()
	s.SetPanelScreen(true, false)
	s.RenderNow()
	if got := term.all(); !strings.Contains(got, "\x1b[?1049h") || strings.Contains(got, "?1000h") {
		t.Fatal(got)
	}
	if _, _, ok := s.PanelPoint(0, 0); ok {
		t.Fatal("mouse enabled without consent")
	}
	term.reset()
	s.SetPanelScreen(true, true)
	s.SetPanelScreen(true, false)
	s.SetPanelScreen(false, false)
	if got := term.all(); strings.Count(got, "?1049l") != 1 || strings.Contains(got, "?1049h") || !strings.Contains(got, "?1000l") {
		t.Fatal(got)
	}
}
