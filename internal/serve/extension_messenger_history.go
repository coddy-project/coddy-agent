package serve

import (
	"context"
	"strconv"
	"strings"
	"unicode/utf16"

	"github.com/EvilFreelancer/coddy-agent/internal/channel"
	"github.com/EvilFreelancer/coddy-agent/internal/extensions"
	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
)

const (
	historyTail      = 15
	historyPageUnits = 3500
)

func (c *extensionMessengerConversation) commandHistory(ctx context.Context, request channel.CommandRequest) (channel.CommandResult, error) {
	args := strings.Fields(request.Message.Arguments)
	usage := func() (channel.CommandResult, error) {
		return channel.CommandResult{}, &extensions.HostCallError{Code: "invalid_request", Message: c.reply("history_usage_text", "Usage: /history <session_id> [page], starting at page 0.")}
	}
	if len(args) < 1 || len(args) > 2 || session.ValidateFolderSessionID(args[0]) != nil {
		return usage()
	}
	page := -1
	if len(args) == 2 {
		n, err := strconv.Atoi(args[1])
		if err != nil || n < 0 {
			return usage()
		}
		page = n
	}

	// A button can outlive the session binding or the administrator's grant.
	// Check the chat on every read, without creating or changing any binding.
	id, peer := args[0], request.Peer
	denied := func() (channel.CommandResult, error) {
		return channel.CommandResult{}, &extensions.HostCallError{Code: "permission_denied", Message: c.reply("history_unavailable_text", "This session is unavailable in this chat.")}
	}
	if !c.ownsSession(peer, id) && !c.canBrowseSessions(peer) {
		return denied()
	}
	cwd, promised, err := c.workspaceFor(peer)
	if err != nil {
		return channel.CommandResult{}, err
	}
	state, err := c.runtime.Mgr.LoadHTTPSession(ctx, id)
	if err != nil {
		return channel.CommandResult{}, err
	}
	if state == nil || state.IsSubagentRun() || (promised && !session.SameWorkspacePath(state.GetCWD(), cwd)) {
		return denied()
	}
	h := &channel.HistoryPage{Title: state.ConversationTitle()}
	if h.Title == "" {
		h.Title = id
	}
	lines, total, truncated := messengerHistoryLines(state.GetMessages(), page < 0)
	h.Total = total
	if page < 0 {
		h.Lines = lines
		h.HasMore = total > len(lines) || truncated
	}
	text, pages := c.historyPage(lines, max(0, page))
	if page < 0 && pages > 1 {
		h.HasMore = true
	}
	if page >= pages {
		return usage()
	}
	if h.Total == 0 {
		text = c.reply("history_empty_text", "No messages yet.")
	}
	if page >= 0 {
		h.Page, h.Pages, h.Text = page, pages, text
		h.HasMore = page+1 < pages
	}
	// Text also serves adapters that only render ordinary command answers.
	return channel.CommandResult{Kind: "answer", SessionID: id, History: h, Text: text}, nil
}

func messengerHistoryLines(messages []llm.Message, preview bool) ([]channel.HistoryLine, int, bool) {
	var lines []channel.HistoryLine
	total := 0
	truncated := false
	for i := len(messages) - 1; i >= 0; i-- {
		m := &messages[i]
		if m.Role != llm.RoleUser && m.Role != llm.RoleAssistant {
			continue
		}
		if m.CompactionSummary || m.BackgroundWake != nil || m.GoalTurn != nil || m.InterruptedTurn || m.Ephemeral {
			continue
		}
		text := strings.TrimSpace(m.Content)
		if m.Role == llm.RoleAssistant && strings.Contains(text, "<") {
			text = session.StripArtifactMarkers(text)
		}
		if text == "" {
			continue
		}
		total++
		if !preview || total <= historyTail {
			if preview {
				units := 0
				for i, r := range text {
					units += utf16.RuneLen(r)
					if units > historyPageUnits {
						text = text[:i]
						truncated = true
						break
					}
				}
			}
			lines = append(lines, channel.HistoryLine{Role: string(m.Role), At: m.CreatedAt, Text: text})
		}
	}
	return lines, total, truncated
}

// Count every page but retain only the requested text. Keep a message whole
// unless it alone exceeds the platform budget, then split at rune boundaries.
func (c *extensionMessengerConversation) historyPage(lines []channel.HistoryLine, want int) (string, int) {
	user := c.reply("history_user_text", "User")
	assistant := c.reply("history_assistant_text", "Assistant")
	var out strings.Builder
	page, used := 0, 0
	for _, line := range lines {
		label := user
		if line.Role == string(llm.RoleAssistant) {
			label = assistant
		}
		text := label + ": " + line.Text
		for len(text) > 0 {
			end, units := len(text), 0
			for i, r := range text {
				n := utf16.RuneLen(r)
				if units+n > historyPageUnits {
					end = i
					break
				}
				units += n
			}
			if used > 0 && used+2+units > historyPageUnits {
				page++
				used = 0
			}
			if used > 0 {
				if page == want {
					out.WriteString("\n\n")
				}
				used += 2
			}
			if page == want {
				out.WriteString(text[:end])
			}
			used += units
			text = text[end:]
		}
	}
	return out.String(), page + 1
}
