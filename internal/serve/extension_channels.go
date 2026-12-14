package serve

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/EvilFreelancer/coddy-agent/internal/acp"
	"github.com/EvilFreelancer/coddy-agent/internal/extensions"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
)

func ServeExtensionChannels(ctx context.Context, runtime *Runtime, home string) error {
	return extensions.ServeChannels(ctx, home, extensionChannelDelegate{runtime: runtime}, func() { ReportReady(ctx) })
}

type extensionChannelDelegate struct{ runtime *Runtime }

func (d extensionChannelDelegate) HandleChannel(ctx context.Context, entry extensions.Entry, channel extensions.ChannelManifest, peer, text string) (string, error) {
	if d.runtime == nil || d.runtime.Mgr == nil {
		return "", errors.New("extension channel session runtime is unavailable")
	}
	sessionID := extensionChannelSessionID(entry.ID, channel.ID)
	callCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	runtime, err := extensions.RuntimeForHome(d.runtime.Paths.Home)
	var response json.RawMessage
	if err == nil {
		response, err = runtime.InvokeSession(callCtx, entry, "channel.message", extensions.SessionContext{ID: sessionID, CWD: d.runtime.Paths.CWD}, map[string]any{
			"channel": entry.ID + "/" + channel.ID,
			"driver":  channel.Driver,
			"peer":    peer,
			"text":    text,
		}, &extensions.LocalHost{Home: d.runtime.Paths.Home, CWD: d.runtime.Paths.CWD, Events: extensions.EventBusForHome(d.runtime.Paths.Home)})
	}
	cancel()
	if err != nil {
		return "", err
	}
	var action struct {
		Prompt  bool   `json:"prompt,omitempty"`
		Message string `json:"message,omitempty"`
		Ignore  bool   `json:"ignore,omitempty"`
	}
	if err := json.Unmarshal(response, &action); err != nil {
		return "", errors.New("extension channel response must be a JSON object")
	}
	if action.Ignore || !action.Prompt {
		return action.Message, nil
	}
	_, err = d.runtime.Mgr.EnsureHTTPSessionAs(ctx, sessionID, d.runtime.Paths.CWD, session.GatewayOrigin("extension-"+entry.ID))
	if err != nil {
		return "", err
	}
	sender := &extensionChannelSender{}
	mirrored, releaseMirror := d.runtime.MirrorTurn(sessionID, sender)
	defer releaseMirror()
	result, err := d.runtime.Mgr.HandleSessionPromptWithSender(ctx, acp.SessionPromptParams{
		SessionID: sessionID,
		Prompt:    []acp.ContentBlock{{Type: acp.ContentTypeText, Text: text}},
	}, mirrored, &session.PromptRunOpts{
		SkipUsagePublish: true,
		SurfaceSystemPrompt: "## Answering through an extension channel\n\n" +
			"Write plain text for a remote terminal or chat. Put the answer first and keep formatting simple.",
	})
	answer := sender.String()
	if result != nil && result.StopNotice != "" {
		if answer != "" {
			answer += "\n"
		}
		answer += result.StopNotice
	}
	return answer, err
}

func extensionChannelSessionID(extensionID, channelID string) string {
	sum := sha256.Sum256([]byte(extensionID + "\x00" + channelID))
	return "sess_ext_" + hex.EncodeToString(sum[:12])
}

type extensionChannelSender struct {
	order     []string
	messages  map[string]string
	revisions map[string]uint64
}

func (s *extensionChannelSender) message(id string) string {
	if s.messages == nil {
		s.messages = map[string]string{}
		s.revisions = map[string]uint64{}
	}
	if _, ok := s.messages[id]; !ok {
		s.order = append(s.order, id)
	}
	return s.messages[id]
}

func (s *extensionChannelSender) String() string {
	var answer strings.Builder
	for _, id := range s.order {
		answer.WriteString(s.messages[id])
	}
	return answer.String()
}

func (s *extensionChannelSender) SendSessionUpdate(_ string, update interface{}) error {
	switch update := update.(type) {
	case acp.MessageChunkUpdate:
		contentType := update.Content.Type
		if update.SessionUpdate == acp.UpdateTypeAgentMessageChunk && (contentType == acp.ContentTypeText || contentType == "") {
			id := update.MessageID
			s.messages[id] = s.message(id) + update.Content.Text
		}
	case acp.MessagePatchUpdate:
		if update.SessionUpdate != acp.UpdateTypeMessagePatch || update.Revision == 0 {
			return nil
		}
		current := s.message(update.MessageID)
		if update.Revision <= s.revisions[update.MessageID] {
			return nil
		}
		patched, err := extensions.ApplyMessagePatches(current, update.Patches)
		if err != nil {
			return nil
		}
		s.messages[update.MessageID] = patched
		s.revisions[update.MessageID] = update.Revision
	}
	return nil
}

// RequestPermission refuses every prompt the way the scheduled-run sender
// (extensionSchedulePromptSender) does: a channel peer is anything that can
// reach the channel's listener, never an operator at a permission surface, so
// allowing would run the session's tools ungated.
func (s *extensionChannelSender) RequestPermission(context.Context, acp.PermissionRequestParams) (*acp.PermissionResult, error) {
	return &acp.PermissionResult{Outcome: "cancelled", OptionID: "reject"}, nil
}

// RequestQuestion refuses for the same reason: the channel carries plain text
// and has no structured answer surface to ask over.
func (s *extensionChannelSender) RequestQuestion(context.Context, acp.QuestionRequestParams) (*acp.QuestionResult, error) {
	return nil, errors.New("extension channels do not support structured questions")
}
