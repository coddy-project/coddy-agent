//go:build cli

package tui

import (
	"bytes"
	"fmt"
	"strconv"
	"strings"
)

const (
	mouseOn  = "\x1b[?1006h\x1b[?1000h"
	mouseOff = "\x1b[?1000l\x1b[?1006l"
)

// SetPanelScreen saves the inline buffer during temporary layouts. Pointer
// reporting is separately opt-in so keyboard users retain text selection.
func (m *MainScreen) SetPanelScreen(active, mouse bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.stopped {
		return
	}
	if !active {
		m.leavePanel()
		return
	}
	if m.inlineState == nil {
		inline := m.screenRenderState
		m.inlineState = &inline
		m.screenRenderState = screenRenderState{}
		m.terminal.Write("\x1b[?1049h\x1b[2J\x1b[H")
	}
	if mouse != m.panelMouse {
		if mouse {
			m.terminal.Write(mouseOn)
		} else {
			m.terminal.Write(mouseOff)
		}
		m.panelMouse = mouse
	}
}

// leavePanel restores the saved hardware cursor position (1049) and the
// matching renderer baseline. Alternate-screen frames never enter scrollback.
func (m *MainScreen) leavePanel() {
	if m.inlineState == nil {
		return
	}
	if m.panelMouse {
		m.terminal.Write(mouseOff)
		m.panelMouse = false
	}
	m.terminal.Write("\x1b[?1049l")
	if m.cursorVisible != m.inlineState.cursorVisible {
		if m.inlineState.cursorVisible {
			m.terminal.ShowCursor()
		} else {
			m.terminal.HideCursor()
		}
	}
	m.screenRenderState = *m.inlineState
	m.inlineState = nil
	m.resumingInline = true
}

// PanelPoint maps a zero-based terminal cell to a zero-based column and
// absolute rendered line. It rejects blank viewport rows and stale frames.
func (m *MainScreen) PanelPoint(x, y int) (col, row int, ok bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.inlineState == nil || !m.panelMouse || m.panelStale {
		return 0, 0, false
	}
	width, height, epoch := m.panelSize()
	if width != m.previousWidth || height != m.previousHeight || epoch != m.panelResize {
		m.panelStale = true
		return 0, 0, false
	}
	if x < 0 || y < 0 || x >= width || y >= height || !m.Root.cacheValid {
		return 0, 0, false
	}
	row = m.previousViewportTop + y
	if row >= len(m.previousLines) {
		return 0, 0, false
	}
	return x, row, true
}

func (m *MainScreen) panelSize() (width, height int, epoch uint64) {
	if t, ok := m.terminal.(interface{ panelSize() (int, int, uint64) }); ok {
		return t.panelSize()
	}
	return m.terminal.Columns(), m.terminal.Rows(), 0
}

func (m *MainScreen) renderPanel() {
	width, height, epoch := m.panelSize()
	if width <= 0 || height <= 0 {
		m.panelStale = true
		return
	}
	lines, cursor := m.composeFrame(width, height)
	top := max(0, len(lines)-height)
	prev := m.previousLines[m.previousViewportTop:]
	redraw := m.panelStale || width != m.previousWidth || height != m.previousHeight || epoch != m.panelResize

	var b strings.Builder
	if redraw {
		b.WriteString("\x1b[?2026h\x1b[2J\x1b[H")
		prev = nil
	}
	visible := lines[top:]
	for y := range max(len(visible), len(prev)) {
		if y < len(visible) && y < len(prev) && visible[y] == prev[y] {
			continue
		}
		if b.Len() == 0 {
			b.WriteString("\x1b[?2026h")
		}
		fmt.Fprintf(&b, "\x1b[%d;1H\x1b[2K", y+1)
		if y < len(visible) {
			line := visible[y]
			if VisibleWidth(line) > width {
				line = clipToWidth(line, width) + segmentReset
			}
			b.WriteString(line)
		}
	}
	if cursor != nil {
		if b.Len() == 0 {
			b.WriteString("\x1b[?2026h")
		}
		fmt.Fprintf(&b, "\x1b[%d;%dH", cursor.row-top+1, cursor.col+1)
	}
	if b.Len() > 0 {
		b.WriteString("\x1b[?2026l")
		m.terminal.Write(b.String())
	}
	show := cursor != nil && m.showHardwareCursor
	if show != m.cursorVisible || redraw {
		if show {
			m.terminal.ShowCursor()
		} else {
			m.terminal.HideCursor()
		}
		m.cursorVisible = show
	}
	m.previousLines = lines
	m.previousWidth, m.previousHeight = width, height
	m.previousViewportTop = top
	m.panelResize, m.panelStale = epoch, false
}

func isMouseReport(data []byte) bool {
	return bytes.HasPrefix(data, []byte("\x1b[<")) || bytes.HasPrefix(data, []byte("\x1b[M"))
}

// ParsePanelMouse decodes one SGR mouse report. Coordinates are zero-based;
// wheel is -1 for up, +1 for down, or 0 for an unmodified left-button press.
func ParsePanelMouse(data []byte) (x, y, wheel int, ok bool) {
	if len(data) < len("\x1b[<0;1;1M") || !bytes.HasPrefix(data, []byte("\x1b[<")) || data[len(data)-1] != 'M' {
		return 0, 0, 0, false
	}
	data = data[3 : len(data)-1]
	var values [3]int
	for i := range values {
		part, rest, more := bytes.Cut(data, []byte(";"))
		if len(part) == 0 || more != (i < len(values)-1) {
			return 0, 0, 0, false
		}
		for _, c := range part {
			if c < '0' || c > '9' {
				return 0, 0, 0, false
			}
		}
		value, err := strconv.Atoi(string(part))
		if err != nil {
			return 0, 0, 0, false
		}
		values[i], data = value, rest
	}
	if values[1] == 0 || values[2] == 0 {
		return 0, 0, 0, false
	}
	switch values[0] {
	case 0:
	case 64:
		wheel = -1
	case 65:
		wheel = 1
	default:
		return 0, 0, 0, false
	}
	return values[1] - 1, values[2] - 1, wheel, true
}
