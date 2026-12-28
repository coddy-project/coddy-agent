package session

import (
	"strings"

	"github.com/EvilFreelancer/coddy-agent/internal/acp"
	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	"github.com/EvilFreelancer/coddy-agent/internal/mention"
)

func (m *Manager) replayConversation(sessionID string, msgs []llm.Message, sessionDir string, logs []UILogEntry) error {
	if m.server == nil {
		return nil
	}

	var summaries []UILogEntry
	for _, row := range logs {
		if row.Generation != nil {
			summaries = append(summaries, row)
		}
	}
	replayAgentUpdate := func(row llm.Message, i int) {
		if row.AgentUpdate != "" {
			_ = m.server.SendSessionUpdate(sessionID, acp.MessageChunkUpdate{
				SessionUpdate: acp.UpdateTypeAgentMessageChunk,
				Content:       acp.ContentBlock{Type: acp.ContentTypeText, Text: row.AgentUpdate},
				MessageID:     acp.MessageID(i),
			})
		}
	}
	toolStatus := func(cancelled bool) string {
		if cancelled {
			return "cancelled"
		}
		return "completed"
	}
	turn := 0
	flush := func() {
		for len(summaries) > 0 && summaries[0].UserTurnIndex <= turn {
			row := summaries[0]
			summaries = summaries[1:]
			_ = m.server.SendSessionUpdate(sessionID, row.GenerationProgress())
		}
	}
	for i := 0; i < len(msgs); i++ {
		msg := msgs[i]
		switch msg.Role {
		case llm.RoleUser:
			flush()
			turn++
			// The cancellation marker is an instruction for the model. The
			// console already showed the stop when the user interrupted the turn.
			if msg.InterruptedTurn {
				continue
			}
			// A woken turn's first message was not typed by anybody: it is
			// replayed as the wake it stands for, so a client shows what it
			// showed live - nothing, or a one-line note - instead of a
			// message from the user.
			if msg.BackgroundWake != nil {
				_ = m.server.SendSessionUpdate(sessionID, BackgroundWakeUpdate(msg.BackgroundWake))
				continue
			}
			// A goal turn's first message is the supervisor's, not the
			// operator's: replayed as the row it was live.
			if msg.GoalTurn != nil {
				_ = m.server.SendSessionUpdate(sessionID, GoalTurnUpdate(msg.GoalTurn))
				continue
			}
			// The attachments a message was sent with ride in its content;
			// a client shows the mentions that brought them, not their bodies
			// (mention.ForDisplay, the web UI's stripCoddyAttachments twin),
			// and the files saved with it as [image #N] or [file: name], since
			// a text surface cannot show the picture (UserMessageText).
			content := msg.Content
			if msg.CompactionSummary {
				// A summary row written inside a turn starts with the request,
				// which this replay showed at its own place: it is replayed
				// from its preamble on, not as a second copy of the prompt.
				content = SummaryReplayText(content)
			}
			content = UserMessageText(content)
			if content != "" {
				_ = m.server.SendSessionUpdate(sessionID, acp.MessageChunkUpdate{
					SessionUpdate: "user_message_chunk",
					Content:       acp.ContentBlock{Type: acp.ContentTypeText, Text: content},
					MessageID:     acp.MessageID(i),
				})
			}

		case llm.RoleAssistant:
			// The tools the agent behind an acp model ran come first, as they
			// mostly did live: the agent looks things up, then answers.
			for _, t := range msg.AgentTools {
				for _, u := range AgentToolRowUpdates(t) {
					_ = m.server.SendSessionUpdate(sessionID, u)
				}
			}
			if txt := strings.TrimSpace(msg.Content); txt != "" {
				_ = m.server.SendSessionUpdate(sessionID, acp.MessageChunkUpdate{
					SessionUpdate: "agent_message_chunk",
					Content:       acp.ContentBlock{Type: acp.ContentTypeText, Text: txt},
					MessageID:     acp.MessageID(i),
				})
			}
			for _, tc := range msg.ToolCalls {
				_ = m.server.SendSessionUpdate(sessionID, acp.ToolCallUpdate{
					SessionUpdate: acp.UpdateTypeToolCall,
					ToolCallID:    tc.ID,
					Title:         tc.Name,
					Name:          tc.Name,
					Kind:          ToolKind(tc.Name),
					Status:        "pending",
				})
			}
			for k := range msg.ToolCalls {
				tc := msg.ToolCalls[k]
				if i+1 >= len(msgs) || msgs[i+1].Role != llm.RoleTool {
					break
				}
				tm := msgs[i+1]
				i++
				display, pmeta := PreviewToolResultForSessionUpdate(tc.Name, tm.Content)
				var content []acp.ToolCallResultItem
				if display != "" {
					content = []acp.ToolCallResultItem{
						{Type: "content", Content: acp.ContentBlock{Type: acp.ContentTypeText, Text: display}},
					}
				}
				_ = m.server.SendSessionUpdate(sessionID, acp.ToolCallStatusUpdate{
					SessionUpdate: acp.UpdateTypeToolCallUpdate,
					ToolCallID:    tm.ToolCallID,
					Status:        toolStatus(tm.ToolCancelled),
					Content:       content,
					Meta:          pmeta,
				})
				replayAgentUpdate(tm, i)
			}

		case llm.RoleTool:
			toolName := ""
			if sd := strings.TrimSpace(sessionDir); sd != "" {
				if meta, err := ReadToolCallMeta(sd, msg.ToolCallID); err == nil && meta != nil {
					toolName = meta.Name
				}
			}
			display, pmeta := PreviewToolResultForSessionUpdate(toolName, msg.Content)
			var content []acp.ToolCallResultItem
			if display != "" {
				content = []acp.ToolCallResultItem{
					{Type: "content", Content: acp.ContentBlock{Type: acp.ContentTypeText, Text: display}},
				}
			}
			_ = m.server.SendSessionUpdate(sessionID, acp.ToolCallStatusUpdate{
				SessionUpdate: acp.UpdateTypeToolCallUpdate,
				ToolCallID:    msg.ToolCallID,
				Status:        toolStatus(msg.ToolCancelled),
				Content:       content,
				Meta:          pmeta,
			})
			replayAgentUpdate(msg, i)

		default:
			continue
		}
	}

	flush()
	return nil
}

// UserMessageDisplayText is what a surface shows for the content of a user
// message: its attachments collapsed to the mentions that brought them
// (mention.ForDisplay) and the note of the files saved with the session's
// assets left out. It is the twin of the web UI's
// stripCoddyAttachmentsForUserDisplay.
func UserMessageDisplayText(content string) string {
	return strings.TrimSpace(mention.ForDisplay(stripCoddySessionAssetsXML(content)))
}
