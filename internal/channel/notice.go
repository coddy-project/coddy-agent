package channel

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
)

// Notice is produced by the host. A channel never gets filesystem paths.
// Attachments use the existing channel.file calls and their durable snapshots.
type Notice struct {
	Scope                  NoticeScope
	Kind, Key, Title, Text string
	Attachments            []Attachment
}

// NoticeScope stays on the host. A retry must still match operator policy.
type NoticeScope struct {
	Job       string `json:"job,omitempty"`
	Workspace string `json:"workspace,omitempty"`
	CWD       string `json:"cwd,omitempty"`
	Session   string `json:"session,omitempty"`
}

type NoticeHeader struct {
	scope          *NoticeScope
	Kind           string       `json:"kind"`
	Title          string       `json:"title"`
	IdempotencyKey string       `json:"idempotency_key"`
	Attachments    []NoticeFile `json:"attachments,omitempty"`
}

type NoticeFile struct {
	Key  string `json:"key"`
	Name string `json:"name"`
	MIME string `json:"mime,omitempty"`
}

// PublishNotice serializes receipt lookup with sending, including concurrent
// producers. The adapter deduplicates individual piece keys across an abrupt
// shutdown between remote acceptance and the local receipt.
func (r *Runner) PublishNotice(ctx context.Context, peer Peer, n Notice) (DeliveryResult, error) {
	if r.entry.API < 4 || !r.sender.features.Notice || strings.TrimSpace(peer.UserID) == "" || peer.IsGroup && strings.TrimSpace(peer.ChatID) == "" ||
		strings.TrimSpace(n.Key) == "" || strings.TrimSpace(n.Kind) == "" || strings.TrimSpace(n.Title) == "" {
		return DeliveryResult{}, errors.New("invalid or unsupported channel notice")
	}
	id := turnID(r.name, peer.Conversation(), "notice:"+n.Kind+"\x00"+n.Key)
	if peer.TargetID != "" {
		id = turnID(r.name, id, peer.TargetID)
	}
	r.sendMu.Lock()
	defer r.sendMu.Unlock()
	if err := ctx.Err(); err != nil {
		return DeliveryResult{}, err
	}
	if r.allowNotice != nil && !r.allowNotice(peer, n.Scope) {
		return DeliveryResult{}, errors.New("notice destination unavailable")
	}
	path := r.outbox.path + ".notices"
	if r.noticeReceipts == nil {
		data, err := os.ReadFile(path)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return DeliveryResult{}, err
		}
		var receipts []string
		if err == nil {
			if err = json.Unmarshal(data, &receipts); err != nil {
				return DeliveryResult{}, err
			}
		}
		r.noticeReceipts = append([]string{}, receipts...)
	}
	if r.noticeDirty {
		if err := r.saveNoticeReceipts(path); err != nil {
			return DeliveryResult{}, err
		}
	}
	queued := r.outbox.hasNotice(peer.Conversation(), id)
	if slices.Contains(r.noticeReceipts, id) {
		return DeliveryResult{OK: true, TurnID: id, Queued: queued}, nil
	}
	if queued {
		r.rememberNotice(id)
		return DeliveryResult{OK: true, TurnID: id, Queued: true}, r.saveNoticeReceipts(path)
	}
	header := &NoticeHeader{scope: &n.Scope, Kind: n.Kind, Title: n.Title, IdempotencyKey: id}
	for i, file := range n.Attachments {
		header.Attachments = append(header.Attachments, NoticeFile{Key: fmt.Sprintf("%s:file:%d", id, i+1), Name: file.Name, MIME: file.MIME})
	}
	if strings.TrimSpace(n.Text) == "" {
		n.Text = n.Title
	}
	result, err := r.sendAnswerLocked(ctx, Delivery{Channel: r.name, Peer: peer, TurnID: id}, Answer{Text: n.Text, Format: "plain", Attachments: n.Attachments}, header)
	if err != nil || result.Failed {
		return result, err
	}
	r.rememberNotice(id)
	return result, r.saveNoticeReceipts(path)
}

func (r *Runner) rememberNotice(id string) {
	r.noticeReceipts = append(r.noticeReceipts, id)
	r.noticeDirty = true
	const limit = 4096
	if len(r.noticeReceipts) > limit {
		r.noticeReceipts = r.noticeReceipts[len(r.noticeReceipts)-limit:]
	}
}

func (r *Runner) saveNoticeReceipts(path string) error {
	data, err := json.Marshal(r.noticeReceipts)
	if err != nil {
		return err
	}
	if err := atomicWrite(path, data); err != nil {
		return err
	}
	r.noticeDirty = false
	return nil
}
