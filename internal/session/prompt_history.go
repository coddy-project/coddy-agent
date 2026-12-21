package session

import (
	"errors"
	"regexp"
	"strings"

	"github.com/EvilFreelancer/coddy-agent/internal/llm"
)

// PromptPreview is a human message's position in the transcript's prompt
// numbering and a short, plain-text label for it.
type PromptPreview struct {
	Turn         int    `json:"turn"`
	Text         string `json:"text"`
	CreatedAtUTC string `json:"created_at_utc,omitempty"`
}

// PromptHistory reads the live conversation or its stored snapshot without
// loading a cold session into the manager or running its resume lifecycle.
// A nil slice means the session does not exist; an empty slice means it has
// no prompts.
func (m *Manager) PromptHistory(id string) ([]PromptPreview, error) {
	if err := ValidateFolderSessionID(id); err != nil {
		return nil, err
	}
	if st := m.getSession(id); st != nil {
		st.mu.RLock()
		prompts := collectPrompts(st.Messages)
		st.mu.RUnlock()
		return formatPromptPreviews(prompts), nil
	}
	if m.store == nil || m.store.Root == "" {
		return nil, nil
	}
	snap, err := m.store.ReadSnapshot(id)
	if errors.Is(err, errSnapshotFileMissing) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return formatPromptPreviews(collectPrompts(snap.Messages)), nil
}

func collectPrompts(msgs []llm.Message) []PromptPreview {
	prompts := make([]PromptPreview, 0)
	turn := 0
	for i := range msgs {
		m := &msgs[i]
		if !opensTurn(*m) {
			continue
		}
		// A stored Stop hook follow-up has no marker beyond its reserved prefix.
		if m.BackgroundWake == nil && m.GoalTurn == nil && !m.InterruptedTurn && !strings.HasPrefix(m.Content, StopHookPrefix) {
			prompts = append(prompts, PromptPreview{Turn: turn, Text: m.Content, CreatedAtUTC: m.CreatedAt})
		}
		turn++
	}
	return prompts
}

func formatPromptPreviews(prompts []PromptPreview) []PromptPreview {
	for i := range prompts {
		prompts[i].Text = promptPreviewText(prompts[i].Text)
	}
	return prompts
}

const promptPreviewLimit = 160

var (
	promptInternalOpen = regexp.MustCompile(`(?i)<(coddy_attachment|coddy_session_assets|coddy_ext_context)(?:[\s/>]|$)|\[Uploaded files saved to session assets \(read-only\):`)
	promptInternalEnd  = regexp.MustCompile(`(?i)<!\[CDATA\[|<(coddy_attachment|coddy_session_assets|coddy_ext_context)(?:[\s/>]|$)|</(coddy_attachment|coddy_session_assets|coddy_ext_context)\s*>`)
)

func promptPreviewText(text string) string {
	if strings.ContainsAny(text, "<[") {
		text = stripPromptInternals(text)
	}
	for line := range strings.SplitSeq(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		n, last := 0, 0
		for i := range line {
			if n == promptPreviewLimit {
				return line[:last] + "…"
			}
			n++
			last = i
		}
		return strings.Clone(line)
	}
	return ""
}

// Strip both the body and the opening attributes. Unlike a full transcript,
// the index must not expose even a partial internal block if it is broken.
func stripPromptInternals(text string) string {
	var out strings.Builder
	for {
		open := promptInternalOpen.FindStringSubmatchIndex(text)
		if open == nil {
			if out.Len() == 0 {
				return text
			}
			out.WriteString(text)
			return out.String()
		}
		out.WriteString(text[:open[0]])
		out.WriteByte(' ')
		if open[2] == -1 {
			const end = "You can read these files directly or copy them to the workspace as needed.]"
			_, rest, found := strings.Cut(text[open[1]:], end)
			if !found {
				return out.String()
			}
			text = rest
			continue
		}
		stack := []string{text[open[2]:open[3]]}
		text = text[open[1]:]
		for {
			end := promptInternalEnd.FindStringSubmatchIndex(text)
			if end == nil {
				return out.String()
			}
			if end[2] == -1 && end[4] == -1 {
				// A closing tag in a CDATA section is attachment data.
				close := strings.Index(text[end[1]:], "]]>")
				if close < 0 {
					return out.String()
				}
				text = text[end[1]+close+len("]]>"):]
				continue
			}
			if end[2] != -1 {
				stack = append(stack, text[end[2]:end[3]])
				text = text[end[1]:]
				continue
			}
			if !strings.EqualFold(stack[len(stack)-1], text[end[4]:end[5]]) {
				return out.String()
			}
			stack = stack[:len(stack)-1]
			text = text[end[1]:]
			if len(stack) == 0 {
				break
			}
		}
	}
}
