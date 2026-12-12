package channel

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/EvilFreelancer/coddy-agent/internal/extensions"
)

const (
	OpServe  = "channel.serve"
	OpHealth = "channel.health"

	maxMessageKey = 256
	maxPeerID     = 256
	maxPeerName   = 1024
)

var serviceRestartBackoff = 5 * time.Second

// Peer is the platform identity the backend established for an incoming
// message. ChatID and UserID are strings because messenger identifiers do not
// all fit an integer. IsAdmin is platform information for the model, not a
// host authorization decision: the backend is what asserts it.
type Peer struct {
	ChatID  string `json:"chat_id,omitempty"`
	UserID  string `json:"user_id"`
	Display string `json:"display,omitempty"`
	IsGroup bool   `json:"is_group,omitempty"`
	IsAdmin bool   `json:"is_admin,omitempty"`
}

// Conversation is the stable identity of the chat a session belongs to. A
// group shares one chat; a direct conversation belongs to its user.
func (p Peer) Conversation() string {
	if p.IsGroup {
		return "chat:" + p.ChatID
	}
	return "user:" + p.UserID
}

// Attachment is an incoming file whose body the host already holds by handle.
type Attachment struct {
	Kind   string `json:"kind,omitempty"`
	Name   string `json:"name,omitempty"`
	MIME   string `json:"mime,omitempty"`
	Handle string `json:"handle"`
}

// MessageRef is the message an incoming message answers, when the platform
// supplied its text.
type MessageRef struct {
	Key  string `json:"key,omitempty"`
	Text string `json:"text,omitempty"`
}

// IncomingMessage is one platform message. Key is the idempotency identity of
// the delivery and is unique within the channel.
type IncomingMessage struct {
	Key         string       `json:"key"`
	Text        string       `json:"text"`
	ReplyTo     *MessageRef  `json:"reply_to,omitempty"`
	Attachments []Attachment `json:"attachments,omitempty"`
}

// Delivery is the payload of channel.deliver.
type Delivery struct {
	Channel string          `json:"channel"`
	Peer    Peer            `json:"peer"`
	Message IncomingMessage `json:"message"`

	TurnID string `json:"-"`
}

// Answer is what running the incoming message as a Coddy turn produced.
type Answer struct {
	SessionID string `json:"session_id,omitempty"`
	Text      string `json:"text"`
	Format    string `json:"format,omitempty"`
}

// Conversation runs one incoming message through the session it belongs to.
type Conversation interface {
	Deliver(context.Context, Delivery) (Answer, error)
}

// ConversationFunc adapts a function to Conversation.
type ConversationFunc func(context.Context, Delivery) (Answer, error)

func (f ConversationFunc) Deliver(ctx context.Context, delivery Delivery) (Answer, error) {
	return f(ctx, delivery)
}

// DeliveryResult is the acknowledgement of channel.deliver. Queued means the
// turn finished but its answer is in the persistent outbox.
type DeliveryResult struct {
	OK        bool   `json:"ok"`
	TurnID    string `json:"turn_id"`
	SessionID string `json:"session_id,omitempty"`
	Queued    bool   `json:"queued,omitempty"`
}

// Health is both the answer of the channel.health host call and the health the
// host expects from channel.health on the backend before starting its service.
type Health struct {
	OK             bool       `json:"ok"`
	Queue          int        `json:"queue"`
	LastDeliveryAt *time.Time `json:"last_delivery_at,omitempty"`
	Errors         uint64     `json:"errors"`
}

// LongService is one run of channel.serve. A new run starts only after the
// previous one returned.
type LongService interface {
	Run(context.Context) (json.RawMessage, error)
}

// RunnerOptions builds one messenger channel.
type RunnerOptions struct {
	Entry        extensions.Entry
	Channel      extensions.ChannelManifest
	Platform     Platform
	BaseHost     extensions.Host
	Conversation Conversation
	Outbox       *Outbox
	NewService   func(extensions.Host) (LongService, error)
	Ready        func()
	Log          *slog.Logger
}

// Runner owns the live service and the host calls of one messenger channel.
type Runner struct {
	name         string
	platform     Platform
	baseHost     extensions.Host
	conversation Conversation
	outbox       *Outbox
	newService   func(extensions.Host) (LongService, error)
	ready        func()
	readyOnce    sync.Once
	log          *slog.Logger
	sender       *Sender

	sendMu sync.Mutex

	healthMu       sync.Mutex
	lastDeliveryAt *time.Time
	errors         uint64

	deliveryMu sync.Mutex
	inflight   map[string]*deliveryCall
	recent     map[string]completedDelivery
	recentKeys []string
}

type deliveryCall struct {
	done   chan struct{}
	result DeliveryResult
	err    error
}

type completedDelivery struct {
	result DeliveryResult
	err    error
}

// NewRunner checks the fixed parts of a channel and builds its sender.
func NewRunner(options RunnerOptions) (*Runner, error) {
	if options.Entry.API < 3 || options.Channel.Driver != "messenger" {
		return nil, errors.New("a messenger runner needs an API 3 messenger channel")
	}
	if options.Platform == nil || options.Conversation == nil || options.NewService == nil {
		return nil, errors.New("a messenger runner needs a platform, a conversation and a service")
	}
	if options.Outbox == nil {
		return nil, errors.New("a messenger runner needs an outbox")
	}
	if options.Log == nil {
		options.Log = slog.Default()
	}
	if options.Ready == nil {
		options.Ready = func() {}
	}
	return &Runner{
		name:     options.Entry.ID + "/" + options.Channel.ID,
		platform: options.Platform, baseHost: options.BaseHost, conversation: options.Conversation,
		outbox: options.Outbox, newService: options.NewService, ready: options.Ready, log: options.Log,
		sender:   NewSender(options.Platform, options.Channel),
		inflight: map[string]*deliveryCall{}, recent: map[string]completedDelivery{},
	}, nil
}

// Name is the extension/channel identity used in logs and contracts.
func (r *Runner) Name() string { return r.name }

// Run performs health checks and drains the outbox before starting channel.serve.
// The service's return is an error even when the guest returned no error: a
// messenger service is supposed to live until its context is cancelled.
func (r *Runner) Run(ctx context.Context) error {
	var health Health
	if err := call(ctx, r.platform, OpHealth, map[string]string{"channel": r.name}, &health); err != nil {
		r.recordError()
		return fmt.Errorf("channel health: %w", err)
	}
	if !health.OK {
		r.recordError()
		return errors.New("channel backend is not healthy")
	}
	r.flush(ctx)
	r.readyOnce.Do(r.ready)

	serviceCtx, stop := context.WithCancel(ctx)
	var flushDone sync.WaitGroup
	flushDone.Add(1)
	go func() {
		defer flushDone.Done()
		ticker := time.NewTicker(30 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-serviceCtx.Done():
				return
			case <-ticker.C:
				r.flush(serviceCtx)
			}
		}
	}()
	defer func() {
		stop()
		flushDone.Wait()
	}()

	service, err := r.newService(r.host())
	if err != nil {
		r.recordError()
		return err
	}
	_, err = service.Run(serviceCtx)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	r.recordError()
	if err != nil {
		return err
	}
	return errors.New("channel.serve returned while its context was still live")
}

func (r *Runner) host() extensions.Host {
	return extensions.HostFunc(func(ctx context.Context, request extensions.HostRequest) (json.RawMessage, error) {
		switch request.Operation {
		case "channel.deliver":
			var delivery Delivery
			if err := json.Unmarshal(request.Data, &delivery); err != nil {
				return nil, &extensions.HostCallError{Code: "invalid_request", Message: "channel.deliver needs a JSON delivery"}
			}
			result, err := r.Deliver(ctx, delivery)
			if err != nil {
				return nil, err
			}
			return json.Marshal(result)
		case "channel.health":
			return json.Marshal(r.Health())
		default:
			if r.baseHost == nil {
				return nil, errors.New("host API is unavailable")
			}
			return r.baseHost.Call(ctx, request)
		}
	})
}

// Deliver accepts one incoming message. Concurrent repeats and repeats among
// the 256 most recent keys share the original turn and its delivery result.
func (r *Runner) Deliver(ctx context.Context, delivery Delivery) (DeliveryResult, error) {
	if err := r.validate(delivery); err != nil {
		return DeliveryResult{}, err
	}
	conversation := delivery.Peer.Conversation()
	delivery.TurnID = turnID(r.name, conversation, delivery.Message.Key)
	dedupKey := conversation + "\x00" + delivery.Message.Key

	r.deliveryMu.Lock()
	if recent, ok := r.recent[dedupKey]; ok {
		r.deliveryMu.Unlock()
		return recent.result, recent.err
	}
	if active, ok := r.inflight[dedupKey]; ok {
		r.deliveryMu.Unlock()
		select {
		case <-ctx.Done():
			return DeliveryResult{}, ctx.Err()
		case <-active.done:
		}
		return active.result, active.err
	}
	active := &deliveryCall{done: make(chan struct{})}
	r.inflight[dedupKey] = active
	r.deliveryMu.Unlock()

	answer, err := r.conversation.Deliver(ctx, delivery)
	active.result = DeliveryResult{OK: err == nil, TurnID: delivery.TurnID, SessionID: answer.SessionID}
	active.err = err
	if err == nil {
		active.result, active.err = r.sendAnswer(ctx, delivery, answer)
	}

	r.deliveryMu.Lock()
	delete(r.inflight, dedupKey)
	if active.err == nil || active.result.TurnID != "" {
		r.recent[dedupKey] = completedDelivery{result: active.result, err: active.err}
		r.recentKeys = append(r.recentKeys, dedupKey)
		if len(r.recentKeys) > 256 {
			delete(r.recent, r.recentKeys[0])
			r.recentKeys = r.recentKeys[1:]
		}
	}
	close(active.done)
	r.deliveryMu.Unlock()
	return active.result, active.err
}

func (r *Runner) sendAnswer(ctx context.Context, delivery Delivery, answer Answer) (DeliveryResult, error) {
	result := DeliveryResult{OK: true, TurnID: delivery.TurnID, SessionID: answer.SessionID}
	if answer.Text == "" {
		return result, nil
	}
	format := answer.Format
	if format == "" {
		format = "markdown"
	}
	replyTo := ""
	if delivery.Message.ReplyTo != nil {
		replyTo = delivery.Message.ReplyTo.Key
	}
	r.sendMu.Lock()
	defer r.sendMu.Unlock()
	_, pending, err := r.sender.Send(ctx, delivery.Peer.Conversation(), delivery.TurnID, answer.Text, format, replyTo)
	if err == nil {
		r.recordDelivery()
		return result, nil
	}
	r.recordError()
	if TransientFailure(err) {
		for _, entry := range pending {
			if parkErr := r.outbox.Park(entry); parkErr != nil {
				return result, parkErr
			}
		}
		result.Queued = true
		return result, nil
	}
	return result, &extensions.HostCallError{Code: "delivery_failed", Message: err.Error()}
}

func (r *Runner) flush(ctx context.Context) {
	r.sendMu.Lock()
	defer r.sendMu.Unlock()
	for _, entry := range r.outbox.PendingAll() {
		if ctx.Err() != nil {
			return
		}
		err := r.sender.SendPiece(ctx, entry.Conversation, entry.Key, entry.Text, entry.Format, entry.ReplyTo, entry.First, entry.Last)
		if err == nil {
			if err := r.outbox.Sent(entry); err != nil {
				r.log.Warn("extension channel outbox update failed", "channel", r.name, "err", err)
			}
			r.recordDelivery()
			continue
		}
		r.recordError()
		dropped, dropErr := r.outbox.Failed(entry)
		if dropErr != nil {
			r.log.Warn("extension channel outbox update failed", "channel", r.name, "err", dropErr)
		}
		r.log.Warn("extension channel queued answer not delivered", "channel", r.name, "peer", entry.Conversation, "msg", entry.Key, "dropped", dropped, "err", err)
	}
}

// Health reports the host side of the channel to its backend.
func (r *Runner) Health() Health {
	r.healthMu.Lock()
	defer r.healthMu.Unlock()
	return Health{OK: true, Queue: r.outbox.Len(), LastDeliveryAt: r.lastDeliveryAt, Errors: r.errors}
}

func (r *Runner) recordDelivery() {
	r.healthMu.Lock()
	defer r.healthMu.Unlock()
	now := time.Now()
	r.lastDeliveryAt = &now
}

func (r *Runner) recordError() {
	r.healthMu.Lock()
	defer r.healthMu.Unlock()
	r.errors++
}

func (r *Runner) validate(delivery Delivery) error {
	invalid := func(message string) error {
		return &extensions.HostCallError{Code: "invalid_request", Message: message}
	}
	if delivery.Channel != r.name {
		return invalid("channel.deliver names " + delivery.Channel + ", but this service serves " + r.name)
	}
	if len(delivery.Message.Key) == 0 || len(delivery.Message.Key) > maxMessageKey || strings.ContainsAny(delivery.Message.Key, "\x00\r\n") {
		return invalid("message.key must be 1 to 256 characters without a line break")
	}
	if len(delivery.Peer.UserID) == 0 || len(delivery.Peer.UserID) > maxPeerID || delivery.Peer.IsGroup && (len(delivery.Peer.ChatID) == 0 || len(delivery.Peer.ChatID) > maxPeerID) {
		return invalid("peer.user_id is required, and a group also needs peer.chat_id")
	}
	if len(delivery.Peer.Display) > maxPeerName || strings.ContainsAny(delivery.Peer.UserID+delivery.Peer.ChatID, "\x00\r\n") {
		return invalid("peer identity holds an invalid character or is too long")
	}
	if strings.TrimSpace(delivery.Message.Text) == "" && len(delivery.Message.Attachments) == 0 {
		return invalid("message needs text or an attachment")
	}
	for _, attachment := range delivery.Message.Attachments {
		if attachment.Handle == "" {
			return invalid("every attachment needs a host blob handle")
		}
	}
	return nil
}

func turnID(channel, conversation, key string) string {
	sum := sha256.Sum256([]byte(channel + "\x00" + conversation + "\x00" + key))
	return "turn_" + hex.EncodeToString(sum[:12])
}

// SessionID is the stable session identity of one extension channel chat.
func SessionID(extensionID, channelID string, peer Peer) string {
	sum := sha256.Sum256([]byte(extensionID + "\x00" + channelID + "\x00" + peer.Conversation()))
	return "sess_ext_" + hex.EncodeToString(sum[:12])
}

// Serve runs every runner without overlap and restarts a failed service after
// five seconds. One channel's failure does not stop the others.
func Serve(ctx context.Context, runners []*Runner, log *slog.Logger) error {
	if log == nil {
		log = slog.Default()
	}
	var group sync.WaitGroup
	for _, runner := range runners {
		group.Add(1)
		go func() {
			defer group.Done()
			for {
				log.Info("extension messenger channel starting", "channel", runner.Name())
				err := runner.Run(ctx)
				if ctx.Err() != nil {
					log.Info("extension messenger channel stopped", "channel", runner.Name())
					return
				}
				log.Warn("extension messenger channel failed, restarting", "channel", runner.Name(), "err", err, "backoff", serviceRestartBackoff)
				timer := time.NewTimer(serviceRestartBackoff)
				select {
				case <-ctx.Done():
					timer.Stop()
					return
				case <-timer.C:
				}
			}
		}()
	}
	group.Wait()
	return nil
}
