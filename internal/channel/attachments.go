package channel

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"unicode/utf16"

	"github.com/EvilFreelancer/coddy-agent/internal/extensions"
)

func (r *Runner) sendAttachmentsLocked(ctx context.Context, delivery Delivery, answer Answer, replyTo string, notice *NoticeHeader) bool {
	queued := false
	for index, attachment := range answer.Attachments {
		key := fmt.Sprintf("%s:file:%d", delivery.TurnID, index+1)
		err := r.sendAttachmentLocked(ctx, delivery.Peer.Conversation(), delivery.Peer, key, attachment, attachmentCaption(answer.Text, attachment.Name), replyTo, notice)
		if err == nil {
			r.recordDelivery()
			continue
		}
		if errors.Is(err, errSessionChanged) {
			break
		}
		r.recordError()
		var parked *attachmentParked
		if errors.As(err, &parked) {
			queued = true
			continue
		}
		r.sendFileWarningLocked(ctx, delivery.Peer, delivery.TurnID, index, attachment.Name, err)
	}
	return queued
}

type attachmentParked struct{}

func (*attachmentParked) Error() string { return "attachment parked" }

func (r *Runner) sendAttachmentLocked(ctx context.Context, conversation string, peer Peer, key string, attachment Attachment, caption, replyTo string, notice *NoticeHeader) error {
	if !r.sender.features.Files {
		return errors.New("the extension did not declare features.files")
	}
	if r.blobs == nil {
		return errors.New("the host blob store is unavailable")
	}
	limit := attachmentLimit(r.sender.limits, attachment.Kind)
	info, err := os.Lstat(attachment.Path)
	if err != nil || !info.Mode().IsRegular() {
		return errors.New("the agent file is missing or is not a regular file")
	}
	if limit > 0 && info.Size() > limit {
		return fmt.Errorf("the file is %d bytes, over the channel limit of %d bytes; nothing was uploaded", info.Size(), limit)
	}
	blob, err := r.blobs.Attach(r.entryID(), attachment.Path, attachment.Name, attachment.MIME)
	if err != nil {
		return err
	}
	defer func() { _ = blob.Release() }()
	request := FileRequest{
		Conversation: conversation, Peer: peer, Key: key, Handle: blob.Handle, Name: blob.Name, MIME: blob.MIME,
		Kind: attachment.Kind, Size: blob.Size(), Caption: caption, ReplyTo: replyTo,
	}
	err = r.sender.SendFile(ctx, request)
	if err == nil {
		return nil
	}
	var failure *Failure
	if TransientFailure(err) && errors.As(err, &failure) && failure.Replayable {
		entry := OutboxEntry{
			Conversation: conversation, SessionID: outputSession(ctx).id, Peer: &peer, Key: key, ReplyTo: replyTo,
			Attachment: &OutboxAttachment{Name: blob.Name, MIME: blob.MIME, Kind: attachment.Kind, Size: blob.Size(), Caption: caption},
		}
		if notice != nil {
			entry.NoticeScope = notice.scope
		}
		if parkErr := r.outbox.ParkAttachment(entry, attachment.Path); parkErr != nil {
			return parkErr
		}
		return &attachmentParked{}
	}
	return err
}

func (r *Runner) sendOutboxAttachment(ctx context.Context, entry OutboxEntry) error {
	if r.blobs == nil {
		return errors.New("the host blob store is unavailable")
	}
	path, ok := r.outbox.AttachmentPath(entry)
	if !ok {
		return errors.New("outbox attachment path is outside its media store")
	}
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() != entry.Attachment.Size {
		return errors.New("outbox attachment snapshot is missing or changed")
	}
	blob, err := r.blobs.Attach(r.entryID(), path, entry.Attachment.Name, entry.Attachment.MIME)
	if err != nil {
		return err
	}
	defer func() { _ = blob.Release() }()
	request := FileRequest{
		Conversation: entry.Conversation, Key: entry.Key, Handle: blob.Handle,
		Name: blob.Name, MIME: blob.MIME, Kind: entry.Attachment.Kind, Size: blob.Size(), Caption: entry.Attachment.Caption, ReplyTo: entry.ReplyTo,
	}
	if entry.Peer != nil {
		request.Peer = *entry.Peer
	}
	return r.sender.SendFileOnce(ctx, request)
}

func (r *Runner) sendFileWarningLocked(ctx context.Context, peer Peer, turnID string, index int, name string, cause error) {
	template := r.fileErrorText
	if template == "" {
		template = `⚠️ File "{name}" was not delivered: {error}. The answer text was sent separately.`
	}
	message := strings.NewReplacer("{name}", name, "{error}", cause.Error()).Replace(template)
	key := fmt.Sprintf("%s:file-error:%d", turnID, index+1)
	_, _, _ = r.sender.Send(ctx, peer.Conversation(), key, message, "plain", "", peer)
	r.log.Warn("extension channel file not delivered", "channel", r.name, "peer", peer.Conversation(), "file", name, "err", cause)
}

func (r *Runner) entryID() string {
	id, _, _ := strings.Cut(r.name, "/")
	return id
}

func attachmentLimit(limits extensions.ChannelLimits, kind string) int64 {
	switch kind {
	case "video":
		return limits.VideoBytes
	case "audio", "voice":
		return limits.AudioBytes
	default:
		return limits.DocumentBytes
	}
}

func attachmentCaption(answer, name string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(answer), "\n")
	caption := strings.TrimSpace(name)
	if line != "" {
		if caption != "" {
			caption += " - "
		}
		caption += line
	}
	runes := utf16.Encode([]rune(caption))
	if len(runes) > 512 {
		caption = string(utf16.Decode(runes[:512]))
	}
	return caption
}
