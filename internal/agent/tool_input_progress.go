package agent

import (
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/EvilFreelancer/coddy-agent/internal/acp"
	"github.com/EvilFreelancer/coddy-agent/internal/tooling"
)

const toolInputPreviewLimit = 1024

type inputObjectPhase uint8

const (
	inputStart inputObjectPhase = iota
	inputKey
	inputColon
	inputValue
	inputScalar
	inputAfterValue
	inputDone
)

// toolInputProgress observes arguments; it never validates or executes them.
// Scanning each byte once avoids re-parsing an ever-growing JSON document.
type toolInputProgress struct {
	field, previewField                         string
	phase                                       inputObjectPhase
	depth                                       int
	inString, escaped                           bool
	keyString, pathString, draftString, capture bool
	previewSeen, previewTitle                   bool
	key, token, escape, path, tail, preview     string
	high                                        rune
	bytes, lines, argumentBytes, argumentRunes  int
	last                                        time.Time
}

func newToolInputProgress(name string) *toolInputProgress {
	p := &toolInputProgress{}
	// Never infer a display field from a third-party tool's schema or copy
	// arbitrary arguments (e.g. headers, environment, passwords or bodies).
	switch name {
	case "run_command", "ssh_run_command":
		p.previewField = "command"
	case "run_evals_tool", "spawn_agent", "preview_server":
		p.previewField = "description"
	case "websearch", "coddy_docs_search":
		p.previewField = "query"
	case "grep", "glob":
		p.previewField = "pattern"
	case "read", "print_tree", "mkdir", "rmdir", "rm", "touch", "share_file":
		p.previewField = "path"
	case "write":
		p.field, p.previewField = "content", "path"
	case "edit":
		p.field, p.previewField = "newString", "path"
	case "apply_patch":
		p.field, p.previewField = "patch", "path"
	}
	return p
}

func (p *toolInputProgress) add(delta string) {
	p.argumentBytes += len(delta)
	p.argumentRunes += utf8.RuneCountInString(delta)
	if p.field == "" && p.previewField == "" {
		return
	}
	for i := 0; i < len(delta) && p.phase != inputDone; i++ {
		c := delta[i]
		if !p.inString {
			p.outsideString(c)
			continue
		}
		if p.escaped {
			p.escape += string(c)
			if len(p.escape) == 1 && c == 'u' {
				continue
			}
			if p.escape[0] == 'u' && len(p.escape) < 5 {
				continue
			}
			if p.escape[0] == 'u' {
				if n, err := strconv.ParseUint(p.escape[1:], 16, 16); err == nil {
					p.unicode(rune(n))
				}
			} else if p.escape == "/" {
				p.decoded("/")
			} else {
				if s, err := strconv.Unquote(`"\` + p.escape + `"`); err == nil {
					p.decoded(s)
				}
			}
			p.escaped = false
			p.escape = ""
			continue
		}
		switch c {
		case '\\':
			p.escaped = true
		case '"':
			p.flushHigh()
			p.inString = false
			if p.keyString {
				p.key = p.token
			} else if p.pathString {
				p.path = p.token
			} else if p.capture && p.previewField == "command" && strings.TrimSpace(p.displayPreview()) == "" {
				p.previewSeen, p.preview = false, ""
			}
		default:
			end := strings.IndexAny(delta[i:], "\"\\")
			if end < 0 {
				end = len(delta) - i
			}
			p.decoded(delta[i : i+end])
			i += end - 1
		}
	}
}

// Track object member boundaries so strings inside arrays, objects and keys
// can't be mistaken for an allowlisted top-level value.
func (p *toolInputProgress) outsideString(c byte) {
	if p.depth > 1 {
		switch c {
		case '{', '[':
			p.depth++
		case '}', ']':
			p.depth--
		case '"':
			p.startString(false, false)
		}
		return
	}
	if c == ' ' || c == '\t' || c == '\n' || c == '\r' {
		return
	}
	switch p.phase {
	case inputStart:
		if c == '{' {
			p.depth, p.phase = 1, inputKey
			return
		}
	case inputKey:
		if c == '"' {
			p.startString(true, false)
			p.phase = inputColon
			return
		}
	case inputColon:
		if c == ':' {
			p.phase = inputValue
			return
		}
	case inputValue:
		switch c {
		case '"':
			p.startString(false, true)
			p.phase = inputAfterValue
			return
		case '{', '[':
			p.depth, p.phase = 2, inputAfterValue
			return
		case 't', 'f', 'n', '-', '0', '1', '2', '3', '4', '5', '6', '7', '8', '9':
			p.phase = inputScalar
			return
		}
	case inputScalar:
		if c == ',' {
			p.phase = inputKey
			return
		}
		if c != '}' && c != '"' && c != '[' && c != '{' {
			return
		}
	case inputAfterValue:
		if c == ',' {
			p.phase = inputKey
			return
		}
	}
	p.phase = inputDone
}

func (p *toolInputProgress) startString(key, value bool) {
	p.inString, p.keyString, p.token = true, key, ""
	p.pathString = value && p.field != "" && p.key == "path"
	p.draftString = value && p.field != "" && p.key == p.field
	// Stick with the first nonempty field so a streamed command never changes
	// into a different argument halfway through the draft.
	p.capture = value && !p.previewSeen && (p.key == p.previewField || (p.previewField == "command" && p.key == "description"))
	if p.capture {
		p.previewSeen, p.previewTitle = true, p.key == "description"
	}
}

func (p *toolInputProgress) unicode(r rune) {
	if p.high != 0 && r >= 0xdc00 && r <= 0xdfff {
		h := p.high
		p.high = 0
		p.decoded(string(utf16.DecodeRune(h, r)))
		return
	}
	p.flushHigh()
	if r >= 0xd800 && r <= 0xdbff {
		p.high = r
		return
	}
	if r >= 0xdc00 && r <= 0xdfff {
		r = utf8.RuneError
	}
	p.decoded(string(r))
}

func (p *toolInputProgress) flushHigh() {
	if p.high != 0 {
		p.high = 0
		p.decoded(string(utf8.RuneError))
	}
}

func (p *toolInputProgress) decoded(s string) {
	p.flushHigh()
	if p.capture {
		p.preview = appendInputPrefix(p.preview, s, toolInputPreviewLimit)
	}
	if p.keyString || p.pathString {
		p.token = appendInputPrefix(p.token, s, 512)
	}
	if !p.draftString {
		return
	}
	if p.bytes == 0 && s != "" {
		p.lines = 1
	}
	p.bytes += len(s)
	p.lines += strings.Count(s, "\n")
	if len(s) >= 1024 {
		p.tail = strings.Clone(s[len(s)-1024:])
	} else {
		if len(p.tail)+len(s) > 1024 {
			p.tail = p.tail[len(p.tail)+len(s)-1024:]
		}
		p.tail += s
	}
}

func appendInputPrefix(dst, src string, limit int) string {
	if n := min(len(src), limit-len(dst)); n > 0 {
		if dst == "" {
			return strings.Clone(src[:n])
		}
		return dst + src[:n]
	}
	return dst
}

func (p *toolInputProgress) displayPreview() string {
	// A UTF-8 rune can straddle deltas or the size cap. Omit an incomplete
	// rune until it is available, and remove terminal and formatting controls.
	preview := strings.ToValidUTF8(p.preview, "")
	if p.previewTitle {
		return tooling.TaskDescription(preview)
	}
	return strings.Map(func(r rune) rune {
		if r != '\n' && r != '\t' && (unicode.IsControl(r) || unicode.Is(unicode.Cf, r)) {
			return -1
		}
		return r
	}, preview)
}

func (p *toolInputProgress) update(id string, now time.Time, force bool) *acp.ToolCallStatusUpdate {
	if p.argumentBytes == 0 || (p.field == "" && p.preview == "") || (!force && !p.last.IsZero() && now.Sub(p.last) < 200*time.Millisecond) {
		return nil
	}
	preview := p.displayPreview()
	if p.field == "" && preview == "" {
		return nil
	}
	p.last = now
	progress := map[string]interface{}{}
	if preview != "" {
		progress["input_preview"] = preview
	}
	if p.field != "" {
		tail := strings.ToValidUTF8(p.tail, "")
		lines := strings.Split(tail, "\n")
		if len(lines) > 6 {
			tail = strings.Join(lines[len(lines)-6:], "\n")
		}
		progress["path"] = strings.ToValidUTF8(p.path, "")
		progress["bytes"] = p.bytes
		progress["lines"] = p.lines
		progress["argumentBytes"] = p.argumentBytes
		progress["preview"] = tail
	}
	return &acp.ToolCallStatusUpdate{
		SessionUpdate: acp.UpdateTypeToolCallUpdate, ToolCallID: id, Status: "pending",
		Meta: map[string]interface{}{"coddy": map[string]interface{}{"toolInputProgress": progress}},
	}
}
