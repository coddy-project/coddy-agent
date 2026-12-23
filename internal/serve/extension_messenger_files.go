package serve

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/EvilFreelancer/coddy-agent/internal/acp"
	channel "github.com/EvilFreelancer/coddy-agent/internal/channel"
	"github.com/EvilFreelancer/coddy-agent/internal/extensions"
	"github.com/EvilFreelancer/coddy-agent/internal/gitws"
	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
)

const maxMessengerInlineImage = 20 << 20

func (c *extensionMessengerConversation) workspaceFor(peer channel.Peer) (string, bool, error) {
	workspace := c.channel.Workspace
	if peer.IsGroup {
		if c.channel.Workspaces[peer.ChatID] != "" {
			workspace = c.channel.Workspaces[peer.ChatID]
		}
		policy := c.channelPolicy()
		if chat := policy.Chats[peer.ChatID]; chat.Workspace != "" {
			workspace = chat.Workspace
		}
		if policy.RequireWorkspace && workspace == "" {
			return "", true, fmt.Errorf("group %s needs a workspace because require_workspace is enabled for this channel", peer.ChatID)
		}
	}
	if workspace == "" {
		return c.runtime.Paths.CWD, false, nil
	}
	if !filepath.IsAbs(workspace) {
		return "", true, fmt.Errorf("the channel workspace %s must be an absolute path", workspace)
	}
	absolute, err := filepath.Abs(workspace)
	if err != nil {
		return "", true, err
	}
	info, err := os.Stat(absolute)
	if err != nil || !info.IsDir() {
		return absolute, true, fmt.Errorf("the channel workspace %s is missing or is not a directory", absolute)
	}
	return absolute, true, nil
}

func (c *extensionMessengerConversation) prepareAttachments(state *session.State, delivery channel.Delivery) ([]acp.ContentBlock, []acp.ImagePartRef, error) {
	var blocks []acp.ContentBlock
	var images []acp.ImagePartRef
	limits := c.channel.Limits.Resolved()
	all := make([]struct {
		attachment channel.Attachment
		quoted     bool
		index      int
	}, 0, len(delivery.Message.Attachments)+4)
	for index, attachment := range delivery.Message.Attachments {
		all = append(all, struct {
			attachment channel.Attachment
			quoted     bool
			index      int
		}{attachment: attachment, index: index})
	}
	if delivery.Message.ReplyTo != nil {
		for index, attachment := range delivery.Message.ReplyTo.Attachments {
			all = append(all, struct {
				attachment channel.Attachment
				quoted     bool
				index      int
			}{attachment: attachment, quoted: true, index: len(delivery.Message.Attachments) + index})
		}
	}
	for _, item := range all {
		attachment := item.attachment
		blob, err := extensions.BlobStoreForHome(c.runtime.Paths.Home).Lookup(c.entry.ID, attachment.Handle)
		if err != nil {
			return nil, nil, err
		}
		limit := messengerAttachmentLimit(limits, attachment.Kind)
		if blob.Size() > limit {
			_ = blob.Release()
			return nil, nil, &extensions.HostCallError{Code: "too_large", Message: fmt.Sprintf("attachment %s is %d bytes, over the %d-byte channel limit; no bytes were read", blob.Name, blob.Size(), limit)}
		}
		path, err := saveMessengerBlob(state.CWD, channel.SessionID(c.entry.ID, c.channel.ID, delivery.Peer), delivery.TurnID, item.index, blob)
		_ = blob.Release()
		if err != nil {
			return nil, nil, err
		}
		mime := blob.MIME
		if mime == "" {
			mime = attachment.MIME
		}
		isImage := attachment.Kind == "image" || strings.HasPrefix(mime, "image/")
		if isImage {
			if blob.Size() > maxMessengerInlineImage {
				return nil, nil, &extensions.HostCallError{Code: "too_large", Message: "an inline image may be at most 20 MiB"}
			}
			data, err := os.ReadFile(path)
			if err != nil {
				return nil, nil, err
			}
			if mime == "application/octet-stream" {
				mime = http.DetectContentType(data)
			}
			images = append(images, acp.ImagePartRef{DataURL: "data:" + mime + ";base64," + base64.StdEncoding.EncodeToString(data), Name: blob.Name})
			if item.quoted {
				blocks = append(blocks, acp.ContentBlock{Type: acp.ContentTypeText, Text: "The attached image " + blob.Name + " belongs to the replied-to message; it is quoted context, not a new upload."})
			}
			continue
		}
		relative, relErr := filepath.Rel(state.CWD, path)
		if relErr != nil {
			relative = path
		}
		label := "The user attached"
		if item.quoted {
			label = "The replied-to message contains"
		}
		blocks = append(blocks, acp.ContentBlock{Type: acp.ContentTypeText, Text: fmt.Sprintf("%s %s (%s, %d bytes), saved at %s. Read this file with the available tools when its contents are relevant.", label, blob.Name, mime, blob.Size(), filepath.ToSlash(relative))})
	}
	return blocks, images, nil
}

func saveMessengerBlob(cwd, sessionID, turnID string, index int, blob *extensions.Blob) (string, error) {
	root, err := filepath.EvalSymlinks(cwd)
	if err != nil {
		return "", err
	}
	dir := root
	for _, component := range []string{".coddy", "messenger", sessionID} {
		dir = filepath.Join(dir, component)
		info, err := os.Lstat(dir)
		if errors.Is(err, os.ErrNotExist) {
			if err := os.Mkdir(dir, 0o700); err != nil && !errors.Is(err, os.ErrExist) {
				return "", err
			}
		} else if err != nil {
			return "", err
		} else if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return "", errors.New("an incoming attachment parent is not a real directory")
		}
	}
	resolved, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return "", err
	}
	relative, err := filepath.Rel(root, resolved)
	if err != nil || relative == ".." || strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
		return "", errors.New("the incoming attachment directory escapes the workspace")
	}
	name := fmt.Sprintf("%s-%02d-%s", turnID, index+1, blob.Name)
	path := filepath.Join(resolved, name)
	if info, err := os.Lstat(path); err == nil {
		if info.Mode().IsRegular() && info.Size() == blob.Size() {
			matches, err := messengerBlobMatchesFile(path, blob)
			if err != nil {
				return "", err
			}
			if matches {
				return path, nil
			}
		}
		return "", errors.New("an incoming attachment path already exists with different content")
	}
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return "", err
	}
	reader, err := blob.Reader()
	if err != nil {
		_ = file.Close()
		return "", err
	}
	written, copyErr := io.Copy(file, reader)
	closeErr := errors.Join(file.Close(), reader.Close())
	if copyErr != nil || closeErr != nil || written != blob.Size() {
		_ = os.Remove(path)
		return "", errors.Join(copyErr, closeErr, fmt.Errorf("saved %d of %d attachment bytes", written, blob.Size()))
	}
	return path, nil
}

func messengerFileSHA256(path string) ([]byte, error) {
	root, err := os.OpenRoot(filepath.Dir(path))
	if err != nil {
		return nil, err
	}
	defer func() { _ = root.Close() }()
	file, err := gitws.OpenRegularIn(root, filepath.Base(path))
	if err != nil {
		return nil, err
	}
	fileHash := sha256.New()
	_, fileErr := io.Copy(fileHash, file)
	fileErr = errors.Join(fileErr, file.Close())
	return fileHash.Sum(nil), fileErr
}

func messengerBlobMatchesFile(path string, blob *extensions.Blob) (bool, error) {
	fileHash, err := messengerFileSHA256(path)
	if err != nil {
		return false, err
	}
	reader, err := blob.Reader()
	if err != nil {
		return false, err
	}
	blobHash := sha256.New()
	_, blobErr := io.Copy(blobHash, reader)
	blobErr = errors.Join(blobErr, reader.Close())
	if blobErr != nil {
		return false, blobErr
	}
	return bytes.Equal(fileHash, blobHash.Sum(nil)), nil
}

func messengerAttachmentLimit(limits extensions.ChannelLimits, kind string) int64 {
	switch kind {
	case "video":
		return limits.VideoBytes
	case "audio", "voice":
		return limits.AudioBytes
	default:
		return limits.DocumentBytes
	}
}

type extensionMessengerSender struct {
	extensionChannelSender
	sessionDir   string
	conversation *extensionMessengerConversation
	delivery     channel.Delivery
	files        []channel.Attachment
	stepMu       sync.Mutex
	steps        map[string]*messengerStepState
	streams      map[string]*messengerStreamState
	turnCtx      context.Context
	features     *extensions.ChannelFeatures
	cancelled    atomic.Bool
	failureSent  atomic.Bool
}

func (s *extensionMessengerSender) chatMoved() bool {
	return s.delivery.SessionID != "" && !s.conversation.SessionCurrent(s.delivery.Peer, s.delivery.SessionID)
}

func (s *extensionMessengerSender) featureSet() extensions.ChannelFeatures {
	if s.features != nil {
		return *s.features
	}
	return s.conversation.channel.Features
}

func (s *extensionMessengerSender) warnCapability(capability, requirement string) {
	log := s.conversation.runtime.Log
	if log == nil {
		log = slog.Default()
	}
	log.Warn("extension channel capability is not declared in the manifest", "channel", s.delivery.Channel, "capability", capability, "required", requirement)
}

const permissionPromptRunes = 1200

// Use the permission prompt prepared by the agent. Step output can be hidden
// and is not part of the approval request.
func permissionPromptText(content []acp.ToolCallResultItem) string {
	for _, item := range content {
		if item.Content.Type != "" && item.Content.Type != acp.ContentTypeText {
			continue
		}
		body := strings.TrimSpace(item.Content.Text)
		if body == "" {
			continue
		}
		// Stop at the first omitted rune without copying a large request.
		n := 0
		for i := range body {
			if n == permissionPromptRunes {
				return body[:i] + "…"
			}
			n++
		}
		return body
	}
	return ""
}

func (s *extensionMessengerSender) RequestPermission(ctx context.Context, params acp.PermissionRequestParams) (*acp.PermissionResult, error) {
	manifest := s.conversation.channel
	if !manifest.PermissionsSurface || !manifest.Features.Cards || s.conversation.runner == nil {
		s.warnCapability("permissions", "features.cards and permissions_surface")
		return &acp.PermissionResult{Outcome: "cancelled", OptionID: "reject", Reason: "the channel does not declare a permission surface"}, nil
	}
	options := make([]channel.AskOption, 0, len(params.Options))
	for _, option := range params.Options {
		options = append(options, channel.AskOption{ID: option.OptionID, Label: option.Name, Hint: option.Kind})
	}
	if len(options) == 0 {
		return &acp.PermissionResult{Outcome: "cancelled", OptionID: "reject", Reason: "the permission request has no choices"}, nil
	}
	text := strings.TrimSpace(params.ToolCall.Title)
	if text == "" {
		text = strings.TrimSpace(params.ToolCall.Name)
	}
	if body := permissionPromptText(params.ToolCall.Content); body != "" {
		if text != "" {
			text += "\n\n"
		}
		text += body
	}
	request := channel.AskRequest{
		Channel: s.delivery.Channel, Kind: "permission", Text: text, Options: options,
	}
	if s.delivery.Peer.IsGroup || !s.conversation.channelAdmin(s.delivery.Peer.UserID) {
		return s.requestGroupPermission(ctx, request)
	}
	if !s.featureSet().Cards {
		return &acp.PermissionResult{Outcome: "cancelled", OptionID: "reject", Reason: "permission cards are disabled for this chat"}, nil
	}
	request.Conversation = s.delivery.Peer.Conversation()
	request.UserID = s.delivery.Peer.UserID
	answer, err := s.conversation.runner.AskForDelivery(ctx, s.delivery, request)
	if err != nil || answer.Cancelled {
		return &acp.PermissionResult{Outcome: "cancelled", OptionID: "reject", Reason: "the messenger permission card was not answered"}, nil
	}
	return &acp.PermissionResult{Outcome: "selected", OptionID: answer.Choice}, nil
}

func (s *extensionMessengerSender) publishNotice(ctx context.Context, kind, text string) {
	if s.chatMoved() {
		return
	}
	if _, err := s.conversation.runner.Publish(ctx, s.delivery.Peer, channel.Answer{
		SessionID: s.delivery.SessionID, Text: text, Format: "plain", OriginID: s.delivery.TurnID + ":" + kind,
	}); err != nil {
		s.conversation.runtime.Log.Warn("extension channel notice failed", "channel", s.delivery.Channel, "notice", kind, "err", err)
	}
}

func (s *extensionMessengerSender) requestGroupPermission(ctx context.Context, request channel.AskRequest) (*acp.PermissionResult, error) {
	admins := s.conversation.channelAdmins()
	if len(admins) == 0 {
		return &acp.PermissionResult{Outcome: "cancelled", OptionID: "reject", Reason: "no channel administrator is configured to approve this request"}, nil
	}
	s.publishNotice(ctx, "permission-notice", s.conversation.reply("approval_requested_text", "Approval was requested from a channel administrator."))
	type outcome struct {
		answer channel.AskResult
		err    error
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	results := make(chan outcome, len(admins))
	for _, adminID := range admins {
		request := request
		request.Conversation = "user:" + adminID
		request.UserID = adminID
		request.Text = fmt.Sprintf("Conversation %s, user %s requested permission:\n%s", s.delivery.Peer.Conversation(), s.delivery.Peer.UserID, request.Text)
		go func() {
			answer, err := s.conversation.runner.AskForDelivery(ctx, s.delivery, request)
			results <- outcome{answer: answer, err: err}
		}()
	}
	var selected *acp.PermissionResult
	for range admins {
		result := <-results
		if result.err == nil && !result.answer.Cancelled && selected == nil {
			selected = &acp.PermissionResult{Outcome: "selected", OptionID: result.answer.Choice}
			cancel()
		}
	}
	if selected != nil {
		return selected, nil
	}
	return &acp.PermissionResult{Outcome: "cancelled", OptionID: "reject", Reason: "no channel administrator answered the permission request"}, nil
}

func (s *extensionMessengerSender) RequestQuestion(ctx context.Context, params acp.QuestionRequestParams) (*acp.QuestionResult, error) {
	manifest := s.conversation.channel
	if !manifest.QuestionsSurface || !manifest.Features.Cards || s.conversation.runner == nil {
		s.warnCapability("structured questions", "features.cards and questions_surface")
		return nil, errors.New("this messenger channel does not support structured questions")
	}
	if !s.featureSet().Cards {
		return nil, errors.New("structured questions are disabled for this chat")
	}
	result := &acp.QuestionResult{Answers: make([][]string, len(params.Questions))}
	for index, question := range params.Questions {
		options := make([]channel.AskOption, 0, len(question.Options))
		var text strings.Builder
		if question.Header != "" {
			text.WriteString(question.Header + "\n")
		}
		text.WriteString(question.Question)
		for optionIndex, option := range question.Options {
			id := fmt.Sprintf("%c", 'a'+optionIndex)
			options = append(options, channel.AskOption{ID: id, Label: option.Label, Hint: option.Description})
			_, _ = fmt.Fprintf(&text, "\n%s) %s", strings.ToUpper(id), option.Label)
			if option.Description != "" {
				text.WriteString(" - " + option.Description)
			}
		}
		answer, err := s.conversation.runner.AskForDelivery(ctx, s.delivery, channel.AskRequest{
			Channel: s.delivery.Channel, Conversation: s.delivery.Peer.Conversation(), UserID: s.delivery.Peer.UserID,
			Kind: "question", Text: text.String(), Options: options, Custom: question.Custom, Multiple: question.Multiple,
		})
		if err != nil || answer.Cancelled {
			return result, nil
		}
		if answer.Text != "" {
			result.Answers[index] = []string{answer.Text}
			continue
		}
		choices := answer.Choices
		if answer.Choice != "" {
			choices = []string{answer.Choice}
		}
		for _, choice := range choices {
			for _, option := range options {
				if option.ID == choice {
					result.Answers[index] = append(result.Answers[index], option.Label)
				}
			}
		}
	}
	return result, nil
}

func (s *extensionMessengerSender) SendSessionUpdate(sessionID string, update interface{}) error {
	if s.chatMoved() {
		return nil
	}
	reasoning := false
	switch chunk := update.(type) {
	case acp.MessageChunkUpdate:
		reasoning = chunk.Content.Type == acp.ContentTypeReasoning
	case *acp.MessageChunkUpdate:
		reasoning = chunk != nil && chunk.Content.Type == acp.ContentTypeReasoning
	}
	if reasoning {
		s.recordSessionUpdate(update)
		return nil
	}
	if err := s.extensionChannelSender.SendSessionUpdate(sessionID, update); err != nil {
		return err
	}
	s.recordSessionUpdate(update)
	var images []session.ToolImage
	switch update := update.(type) {
	case acp.ToolCallStatusUpdate:
		if update.Status == "completed" {
			images = session.ToolImagesFromMeta(update.Meta)
		}
	case acp.AssistantImagesUpdate:
		for _, image := range update.Images {
			images = append(images, session.ToolImage{Name: image.Name, MIMEType: image.MIMEType, Asset: image.Asset})
		}
	}
	for _, image := range images {
		if image.Asset == "" || filepath.Base(image.Asset) != image.Asset {
			continue
		}
		path := filepath.Join(session.AssetsPath(s.sessionDir), image.Asset)
		if info, err := os.Lstat(path); err != nil || !info.Mode().IsRegular() {
			continue
		}
		s.files = append(s.files, channel.Attachment{Kind: "image", Name: image.Name, MIME: image.MIMEType, Path: path})
	}
	return nil
}

func (s *extensionMessengerSender) artifacts(artifacts []llm.Artifact) []channel.Attachment {
	files := append([]channel.Attachment(nil), s.files...)
	for _, artifact := range artifacts {
		path := session.ArtifactPath(s.sessionDir, artifact.SHA256)
		kind := "document"
		mime := ""
		if file, err := os.Open(path); err == nil {
			var sample [512]byte
			if n, _ := file.Read(sample[:]); n > 0 {
				mime = http.DetectContentType(sample[:n])
				if strings.HasPrefix(mime, "image/") {
					kind = "image"
				}
			}
			_ = file.Close()
		}
		files = append(files, channel.Attachment{Kind: kind, Name: artifact.Name, MIME: mime, Path: path})
	}
	return uniqueMessengerFiles(files)
}

// Compact the turn in delivery order. Read content only for matching names
// and sizes, and hash each candidate at most once even on large collisions.
func uniqueMessengerFiles(files []channel.Attachment) []channel.Attachment {
	if len(files) < 2 {
		return files
	}
	type key struct {
		name string
		size int64
	}
	paths := make(map[string]bool, len(files))
	groups := make(map[key][]int)
	for i, f := range files {
		if paths[f.Path] {
			continue
		}
		paths[f.Path] = true
		if info, err := os.Lstat(f.Path); err == nil && info.Mode().IsRegular() {
			k := key{f.Name, info.Size()}
			groups[k] = append(groups[k], i)
		}
	}
	for _, indices := range groups {
		if len(indices) < 2 {
			continue
		}
		seen := make(map[string]bool, len(indices))
		for _, i := range indices {
			path := files[i].Path
			sum, err := messengerFileSHA256(path)
			if err != nil {
				continue
			} // Let delivery report unreadable files.
			if seen[string(sum)] {
				delete(paths, path)
			}
			seen[string(sum)] = true
		}
	}
	out := files[:0]
	for _, f := range files {
		if paths[f.Path] {
			out = append(out, f)
			delete(paths, f.Path)
		}
	}
	return out
}
