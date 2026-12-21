// Package channel carries a conversation between Coddy and a messenger when
// the messenger is an extension. The backend of the package speaks to its
// platform; what every messenger needs the same way lives here. One session
// per conversation, a turn at a time, an answer cut to what the platform
// takes, a send tried again while the platform is down, and what could not be
// sent kept until it can be.
package channel

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
	"unicode/utf16"

	"github.com/EvilFreelancer/coddy-agent/internal/extensions"
)

// Operations of a messenger backend: what the host calls on it, each on an
// instance of its own.
const (
	OpMeasure = "channel.measure"
	OpSend    = "channel.send"
	OpNotice  = "channel.notice"
	OpFile    = "channel.file"
	OpEdit    = "channel.edit"
	OpTyping  = "channel.typing"
	OpAsk     = "channel.ask"
	OpAdmins  = "channel.admins"
)

// maxFailureWait is the longest a platform's retry_after_ms holds a send.
const maxFailureWait = 10 * time.Minute

// Platform is the backend of one messenger channel as the host sees it.
type Platform interface {
	// Call runs one operation of the backend and returns its JSON answer.
	Call(ctx context.Context, operation string, payload any) (json.RawMessage, error)
}

// Failure is why the backend could not do what the host asked. Every
// operation of a messenger backend answers with ok, or with this under error.
type Failure struct {
	Code         string `json:"code"`
	Message      string `json:"message,omitempty"`
	RetryAfterMS int    `json:"retry_after_ms,omitempty"`
	// Replayable marks a file operation that failed before an upload could
	// create a platform object, so repeating it cannot duplicate that upload.
	Replayable bool `json:"replayable,omitempty"`
	// Transient says the platform could not take it now and may take it
	// later: it is down, it is busy, or an upload of it is not ready yet.
	Transient bool `json:"transient,omitempty"`
}

func (f *Failure) Error() string {
	if f.Message == "" {
		return "the channel backend failed: " + f.Code
	}
	return "the channel backend failed: " + f.Code + ": " + f.Message
}

// TransientFailure reports whether the platform may take the same send later.
// A backend that gave no answer at all counts: its instance died, or it
// answered something the host cannot read, and neither says the message is
// unwelcome.
func TransientFailure(err error) bool {
	var failure *Failure
	return errors.As(err, &failure) && failure.Transient
}

// call makes one operation of the backend and reads its envelope into into.
func call(ctx context.Context, platform Platform, operation string, payload, into any) error {
	raw, err := platform.Call(ctx, operation, payload)
	if err != nil {
		return &Failure{Code: "backend_failed", Message: err.Error(), Transient: true}
	}
	var answer struct {
		OK    bool     `json:"ok"`
		Error *Failure `json:"error"`
	}
	if json.Unmarshal(raw, &answer) != nil || !answer.OK && answer.Error == nil {
		return &Failure{Code: "bad_answer", Message: "the backend answered neither ok nor an error", Transient: true}
	}
	if answer.Error != nil {
		if answer.Error.Code == "" {
			answer.Error.Code = "failed"
		}
		return answer.Error
	}
	if into != nil {
		if err := json.Unmarshal(raw, into); err != nil {
			return &Failure{Code: "bad_answer", Message: "the backend's answer does not have the fields it needs", Transient: true}
		}
	}
	return nil
}

// clock is the time a Sender waits on. The host's is the timer; a test moves
// it by hand.
type clock struct {
	now  func() time.Time
	wait func(context.Context, time.Duration) error
}

func realClock() clock {
	return clock{now: time.Now, wait: func(ctx context.Context, d time.Duration) error {
		timer := time.NewTimer(d)
		defer timer.Stop()
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-timer.C:
			return nil
		}
	}}
}

// SendRequest is what goes out to the backend with channel.send and
// channel.edit.
type SendRequest struct {
	*NoticeHeader
	Conversation string `json:"conversation"`
	Peer         Peer   `json:"peer,omitempty"`
	Key          string `json:"key"`
	Text         string `json:"text"`
	// Format is what the text is written in. markdown is the model's own.
	Format string `json:"format"`
	// ReplyTo is the key of the message of the platform this one answers.
	ReplyTo string `json:"reply_to,omitempty"`
	// First and Last place the message among those of one answer.
	First bool `json:"first,omitempty"`
	Last  bool `json:"last,omitempty"`
}

// Sender is the host's way out through one channel. It keeps to the limits
// the channel's manifest declares: a message is cut before it is longer than
// the platform takes, the writes to one conversation keep their distance, and
// the calls of the channel theirs.
type Sender struct {
	platform Platform
	limits   extensions.ChannelLimits
	features extensions.ChannelFeatures
	retry    extensions.ChannelRetry
	clock    clock

	mu        sync.Mutex
	nextCall  time.Time
	nextWrite map[string]time.Time
}

// NewSender is the sender of one messenger channel.
func NewSender(platform Platform, channel extensions.ChannelManifest) *Sender {
	return &Sender{
		platform: platform,
		limits:   channel.Limits.Resolved(), features: channel.Features, retry: channel.Retry.Resolved(),
		clock:     realClock(),
		nextWrite: map[string]time.Time{},
	}
}

// Limits is what the platform takes, with every value set.
func (s *Sender) Limits() extensions.ChannelLimits { return s.limits }

// Features is what the backend can do beyond sending text.
func (s *Sender) Features() extensions.ChannelFeatures { return s.features }

// call makes one operation of the backend in its turn: each call of the
// channel takes a slot so many to the second, and a write to a conversation
// one of its own.
func (s *Sender) call(ctx context.Context, conversation string, write bool, operation string, payload, into any) error {
	session := outputSession(ctx)
	if session.changed() {
		return errSessionChanged
	}
	s.mu.Lock()
	now := s.clock.now()
	slot := now
	if s.nextCall.After(slot) {
		slot = s.nextCall
	}
	if write && s.nextWrite[conversation].After(slot) {
		slot = s.nextWrite[conversation]
	}
	s.nextCall = slot.Add(time.Duration(float64(time.Second) / s.limits.RequestsPerSecond))
	if write {
		s.nextWrite[conversation] = slot.Add(time.Duration(float64(time.Second) / s.limits.WritesPerSecond))
	}
	wait := slot.Sub(now)
	s.mu.Unlock()
	if wait > 0 {
		if err := s.clock.wait(ctx, wait); err != nil {
			return err
		}
		if session.changed() {
			return errSessionChanged
		}
	}
	return call(ctx, s.platform, operation, payload, into)
}

// Measure is how many units a text takes on the platform once the backend
// rendered it. That is the length the platform's limit applies to, and it is
// not the length of the text the model wrote: rendering adds markup and may
// take characters away. A backend without measure gets the text's own length
// in UTF-16 code units.
func (s *Sender) Measure(ctx context.Context, text, format string) (int, error) {
	if !s.features.Measure {
		units := 0
		for _, r := range text {
			units += utf16.RuneLen(r)
		}
		return units, nil
	}
	var answer struct {
		Units int `json:"units"`
	}
	if err := s.call(ctx, "", false, OpMeasure, SendRequest{Text: text, Format: format}, &answer); err != nil {
		return 0, err
	}
	return answer.Units, nil
}

// Split cuts text into the pieces the platform takes whole. It asks the
// backend how long each piece is once rendered, and it breaks a long text
// where a reader would: after a paragraph, then after a line, then after a
// word, and at any character only where none of them is near.
func (s *Sender) Split(ctx context.Context, text, format string) ([]string, error) {
	limit := int(s.limits.TextUnits)
	units, err := s.Measure(ctx, text, format)
	if err != nil || units <= limit {
		return []string{text}, err
	}
	var pieces []string
	rest := []rune(text)
	for {
		end, err := s.longestHead(ctx, rest, format, limit)
		if err != nil {
			return nil, err
		}
		if end == 0 {
			return nil, &Failure{Code: "unsendable", Message: "the platform cannot take even the first character of the answer"}
		}
		if end == len(rest) {
			// What is left the platform takes in one message, whatever is
			// left of it after the cut.
			if piece := strings.TrimRight(string(rest), " \t\n"); piece != "" {
				pieces = append(pieces, piece)
			}
			return pieces, nil
		}
		// The whitespace at a cut belongs to neither piece: each message
		// starts and ends on something that shows.
		cut := breakBefore(rest[:end])
		if piece := strings.TrimRight(string(rest[:cut]), " \t\n"); piece != "" {
			pieces = append(pieces, piece)
		}
		rest = rest[cut:]
		for len(rest) > 0 && (rest[0] == ' ' || rest[0] == '\t' || rest[0] == '\n') {
			rest = rest[1:]
		}
		if len(rest) == 0 {
			return pieces, nil
		}
	}
}

// longestHead is how much of text the platform takes in one message, by
// asking the backend about heads of it. Rendering is not strictly growing
// with the text, so a head is taken for what it is only once measured: the
// search halves the range, and what it returns was measured to fit.
func (s *Sender) longestHead(ctx context.Context, text []rune, format string, limit int) (int, error) {
	if !s.features.Measure {
		for i, r := range text {
			limit -= utf16.RuneLen(r)
			if limit < 0 {
				return i, nil
			}
		}
		return len(text), nil
	}
	units, err := s.Measure(ctx, string(text), format)
	if err != nil {
		return 0, err
	}
	if units <= limit {
		return len(text), nil
	}
	low, high, fits := 0, len(text)-1, 0
	for low <= high {
		middle := (low + high) / 2
		units, err := s.Measure(ctx, string(text[:middle]), format)
		if err != nil {
			return 0, err
		}
		if units <= limit {
			fits = middle
			low = middle + 1
		} else {
			high = middle - 1
		}
	}
	return fits, nil
}

// breakBefore is where to cut a head that has to be cut before its end: after
// its last paragraph, or its last line, or its last word, so long as that
// leaves more than half of it; else at its end.
func breakBefore(text []rune) int {
	lowest := len(text) / 2
	for index := len(text) - 2; index >= lowest; index-- {
		if text[index] == '\n' && text[index+1] == '\n' {
			return index + 2
		}
	}
	for index := len(text) - 1; index >= lowest; index-- {
		if text[index] == '\n' {
			return index + 1
		}
	}
	for index := len(text) - 1; index >= lowest; index-- {
		if text[index] == ' ' {
			return index + 1
		}
	}
	return len(text)
}

func normalizeFormat(format string) string {
	if strings.TrimSpace(format) == "plain" {
		return ""
	}
	return strings.TrimSpace(format)
}

// Send sends text as the messages it takes. key names the answer; the
// messages of the answer go out under key, key:2, key:3 and so on. It returns
// how many messages went out and an outbox entry for every message that did
// not. Each entry keeps the key and the text of its own piece, so retrying a
// send that failed partway neither sends an earlier piece twice nor moves the
// later pieces to different keys.
func (s *Sender) Send(ctx context.Context, conversation, key, text, format, replyTo string, peers ...Peer) (int, []OutboxEntry, error) {
	return s.send(ctx, conversation, key, text, format, replyTo, nil, peers...)
}

func (s *Sender) send(ctx context.Context, conversation, key, text, format, replyTo string, notice *NoticeHeader, peers ...Peer) (int, []OutboxEntry, error) {
	format = normalizeFormat(format)
	var peer *Peer
	if len(peers) > 0 {
		peer = &peers[0]
	}
	pieces, err := s.Split(ctx, text, format)
	if err != nil {
		return 0, []OutboxEntry{{
			Notice: notice, Conversation: conversation, Peer: peer, Key: key, Text: text, Format: format, ReplyTo: replyTo, First: true, Last: true, NeedsSplit: true,
		}}, err
	}
	for index, piece := range pieces {
		messageKey := key
		if index > 0 {
			messageKey = fmt.Sprintf("%s:%d", key, index+1)
		}
		err := s.sendPiece(ctx, conversation, messageKey, piece, format, replyTo, index == 0, index == len(pieces)-1, notice, peers...)
		if err != nil {
			pending := make([]OutboxEntry, 0, len(pieces)-index)
			for rest, pendingText := range pieces[index:] {
				pendingKey := key
				if index+rest > 0 {
					pendingKey = fmt.Sprintf("%s:%d", key, index+rest+1)
				}
				pending = append(pending, OutboxEntry{
					Notice: notice, Conversation: conversation, Peer: peer, Key: pendingKey, Text: pendingText, Format: format, ReplyTo: replyTo,
					First: index+rest == 0, Last: index+rest == len(pieces)-1,
				})
			}
			return index, pending, err
		}
	}
	return len(pieces), nil, nil
}

// FileRequest is a host blob sent as a platform attachment.
type FileRequest struct {
	Conversation string `json:"conversation"`
	Peer         Peer   `json:"peer,omitempty"`
	Key          string `json:"key"`
	Handle       string `json:"handle"`
	Name         string `json:"name"`
	MIME         string `json:"mime,omitempty"`
	Kind         string `json:"kind,omitempty"`
	Size         int64  `json:"size"`
	Caption      string `json:"caption,omitempty"`
	ReplyTo      string `json:"reply_to,omitempty"`
}

func (s *Sender) SendFileOnce(ctx context.Context, request FileRequest) error {
	return s.call(ctx, request.Conversation, true, OpFile, request, nil)
}

// SendFile sends one attachment. Unlike text, an ambiguous transient failure
// is not repeated unless the backend explicitly says the operation is
// replayable; repeating an upload can create a second platform file.
func (s *Sender) SendFile(ctx context.Context, request FileRequest) error {
	pauses := s.retry.MediaMS
	for attempt := 0; ; attempt++ {
		err := s.call(ctx, request.Conversation, true, OpFile, request, nil)
		if err == nil {
			return nil
		}
		var failure *Failure
		replayable := errors.As(err, &failure) && failure.Replayable
		if !TransientFailure(err) || !replayable || attempt >= len(pauses) {
			return err
		}
		wait := time.Duration(pauses[attempt]) * time.Millisecond
		if failure.RetryAfterMS > 0 {
			wait = min(time.Duration(failure.RetryAfterMS)*time.Millisecond, maxFailureWait)
		}
		if err := s.clock.wait(ctx, wait); err != nil {
			return err
		}
	}
}

// Edit changes a message the platform already accepted.
func (s *Sender) Edit(ctx context.Context, conversation, key, text, format string) error {
	return s.call(ctx, conversation, true, OpEdit, SendRequest{Conversation: conversation, Key: key, Text: text, Format: format}, nil)
}

// Typing changes the platform's composing indicator without sending a message.
func (s *Sender) Typing(ctx context.Context, conversation string, active bool) error {
	return s.call(ctx, conversation, false, OpTyping, map[string]any{"conversation": conversation, "active": active}, nil)
}

func (s *Sender) SendPieceOnce(ctx context.Context, conversation, key, text, format, replyTo string, first, last bool, peers ...Peer) error {
	format = normalizeFormat(format)
	var peer Peer
	if len(peers) > 0 {
		peer = peers[0]
	}
	return s.call(ctx, conversation, true, OpSend, SendRequest{
		Conversation: conversation, Peer: peer, Key: key, Text: text, Format: format, ReplyTo: replyTo, First: first, Last: last,
	}, nil)
}

// SendPiece sends one message and, while the platform cannot take it now,
// tries again: after the pause the platform names, or else after the ones the
// channel declares.
func (s *Sender) SendPiece(ctx context.Context, conversation, key, text, format, replyTo string, first, last bool, peers ...Peer) error {
	return s.sendPiece(ctx, conversation, key, text, format, replyTo, first, last, nil, peers...)
}

func (s *Sender) sendPiece(ctx context.Context, conversation, key, text, format, replyTo string, first, last bool, notice *NoticeHeader, peers ...Peer) error {
	format = normalizeFormat(format)
	var peer Peer
	if len(peers) > 0 {
		peer = peers[0]
	}
	op := OpSend
	if notice != nil {
		op = OpNotice
	}
	pauses := s.retry.TextMS
	for attempt := 0; ; attempt++ {
		err := s.call(ctx, conversation, true, op, SendRequest{NoticeHeader: notice,
			Conversation: conversation, Peer: peer, Key: key, Text: text, Format: format, ReplyTo: replyTo, First: first, Last: last,
		}, nil)
		if err == nil {
			return nil
		}
		if !TransientFailure(err) || attempt >= len(pauses) {
			return err
		}
		wait := time.Duration(pauses[attempt]) * time.Millisecond
		var failure *Failure
		if errors.As(err, &failure) && failure.RetryAfterMS > 0 {
			wait = min(time.Duration(failure.RetryAfterMS)*time.Millisecond, maxFailureWait)
		}
		if err := s.clock.wait(ctx, wait); err != nil {
			return err
		}
	}
}
