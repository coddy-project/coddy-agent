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
	"github.com/EvilFreelancer/coddy-agent/internal/session"
)

const (
	OpServe  = "channel.serve"
	OpHealth = "channel.health"

	maxMessageKey = 256
	maxPeerID     = 256
	maxPeerName   = 1024
	maxInbox      = 64
	maxInboxChats = 4
)

var serviceRestartBackoff = 5 * time.Second

// Peer is the platform identity the backend established for an incoming
// message. ChatID and UserID are strings because messenger identifiers do not
// all fit an integer. IsAdmin is platform information for the model, not a
// host authorization decision: the backend is what asserts it.
type Peer struct {
	ChatID   string `json:"chat_id,omitempty"`
	UserID   string `json:"user_id"`
	TargetID string `json:"target_id,omitempty"`
	Display  string `json:"display,omitempty"`
	IsGroup  bool   `json:"is_group,omitempty"`
	IsAdmin  bool   `json:"is_admin,omitempty"`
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
	Size   int64  `json:"size,omitempty"`
	Path   string `json:"-"`
}

// MessageRef is the message an incoming message answers, when the platform
// supplied its text.
type MessageRef struct {
	Key         string       `json:"key,omitempty"`
	Text        string       `json:"text,omitempty"`
	Attachments []Attachment `json:"attachments,omitempty"`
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

	TurnID    string `json:"-"`
	SessionID string `json:"-"`
	Async     bool   `json:"async,omitempty"`
}

// Answer is what running the incoming message as a Coddy turn produced.
type Answer struct {
	SessionID   string       `json:"session_id,omitempty"`
	Text        string       `json:"text"`
	Format      string       `json:"format,omitempty"`
	Attachments []Attachment `json:"attachments,omitempty"`
	OriginID    string       `json:"-"`
}

// Conversation runs one incoming message through the session it belongs to.
type Conversation interface {
	Deliver(context.Context, Delivery) (Answer, error)
}

// A session-backed conversation may change its binding during a turn.
// Carry the check through rate limits, retries and split messages without
// holding the binding lock across calls to the platform.
type sessionChecker interface {
	SessionCurrent(Peer, string) bool
}

type sessionReplayChecker interface {
	AllowSessionReplay(Peer, string) bool
}

type sessionCheckKey struct{}

type sessionCheck struct {
	checker sessionChecker
	peer    Peer
	id      string
}

var errSessionChanged = errors.New("the chat switched sessions")

func (r *Runner) withSessionCheck(ctx context.Context, peer Peer, sessionID string) context.Context {
	checker, ok := r.conversation.(sessionChecker)
	if !ok || sessionID == "" {
		return ctx
	}
	return context.WithValue(ctx, sessionCheckKey{}, sessionCheck{checker, peer, sessionID})
}

// AskForDelivery guards the original chat even when a group permission
// request is sent to an administrator in a separate conversation.
func (r *Runner) AskForDelivery(ctx context.Context, delivery Delivery, request AskRequest) (AskResult, error) {
	return r.Ask(r.withSessionCheck(ctx, delivery.Peer, delivery.SessionID), request)
}

func outputSession(ctx context.Context) sessionCheck {
	check, _ := ctx.Value(sessionCheckKey{}).(sessionCheck)
	return check
}

func (s sessionCheck) changed() bool {
	return s.checker != nil && !s.checker.SessionCurrent(s.peer, s.id)
}

// ConversationFunc adapts a function to Conversation.
type ConversationFunc func(context.Context, Delivery) (Answer, error)

func (f ConversationFunc) Deliver(ctx context.Context, delivery Delivery) (Answer, error) {
	return f(ctx, delivery)
}

// ConversationStopper is implemented by a session-backed conversation that can
// cancel the active turn for channel.stop.
type ConversationStopper interface {
	Stop(context.Context, Delivery) error
}

// ConversationStopperWithStatus distinguishes a real cancellation from an idle
// stop request. The original stopper remains valid for third-party drivers.
type ConversationStopperWithStatus interface {
	StopWithStatus(context.Context, Delivery) (bool, error)
}

// StopResult reports whether channel.stop found a turn and whether its visible
// acknowledgement had to wait in the outbox.
type StopResult struct {
	OK      bool `json:"ok"`
	Stopped bool `json:"stopped"`
	Queued  bool `json:"queued,omitempty"`
}

// DeliveryResult is the acknowledgement of channel.deliver. Queued means the
// turn finished but its answer is in the persistent outbox.
type DeliveryResult struct {
	OK        bool   `json:"ok"`
	TurnID    string `json:"turn_id"`
	SessionID string `json:"session_id,omitempty"`
	Queued    bool   `json:"queued,omitempty"`
	Accepted  bool   `json:"accepted,omitempty"`
	Failed    bool   `json:"failed,omitempty"`
}

// Health is both the answer of the channel.health host call and the health the
// host expects from channel.health on the backend before starting its service.
type Health struct {
	OK             bool       `json:"ok"`
	Queue          int        `json:"queue"`
	Inbox          int        `json:"inbox"`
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
	AllowNotice  func(Peer, NoticeScope) bool
	Entry        extensions.Entry
	Channel      extensions.ChannelManifest
	Platform     Platform
	BaseHost     extensions.Host
	Conversation Conversation
	Admins       func() []string
	Outbox       *Outbox
	StepStore    *StepStore
	Blobs        *extensions.BlobStore
	NewService   func(extensions.Host) (LongService, error)
	Log          *slog.Logger
}

// Runner owns the live service and the host calls of one messenger channel.
type Runner struct {
	allowNotice    func(Peer, NoticeScope) bool
	noticeReceipts []string
	noticeDirty    bool
	name           string
	entry          extensions.Entry
	platform       Platform
	baseHost       extensions.Host
	conversation   Conversation
	admins         func() []string
	outbox         *Outbox
	steps          *StepStore
	blobs          *extensions.BlobStore
	fileErrorText  string
	settings       map[string]string
	newService     func(extensions.Host) (LongService, error)
	log            *slog.Logger
	sender         *Sender
	channelTimeout int

	askMu sync.Mutex
	asks  map[string]*pendingAsk

	sendMu sync.Mutex

	typingMu sync.Mutex
	typing   map[string]*chatTyping

	healthMu       sync.Mutex
	lastDeliveryAt *time.Time
	errors         uint64

	deliveryMu   sync.Mutex
	inflight     map[string]*deliveryCall
	recent       map[string]completedDelivery
	recentKeys   []string
	queued       map[string]DeliveryResult
	inbox        []queuedDelivery
	inboxWake    chan struct{}
	stops        map[string]StopResult
	stopAcked    map[string]bool
	stopKeys     []string
	stopInflight map[string]*stopCall
}

type queuedDelivery struct {
	delivery Delivery
	key      string
}

type chatTyping struct {
	active int
	cancel context.CancelFunc
	done   chan struct{}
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

type stopCall struct {
	done   chan struct{}
	result StopResult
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
	if options.StepStore == nil {
		options.StepStore, _ = OpenStepStore("")
	}
	if options.Log == nil {
		options.Log = slog.Default()
	}
	return &Runner{
		allowNotice: options.AllowNotice,
		name:        options.Entry.ID + "/" + options.Channel.ID,
		entry:       options.Entry,
		platform:    options.Platform, baseHost: options.BaseHost, conversation: options.Conversation,
		admins: options.Admins,
		outbox: options.Outbox, steps: options.StepStore, blobs: options.Blobs, fileErrorText: options.Channel.Settings["file_error_template"], settings: options.Channel.Settings, newService: options.NewService, log: options.Log,
		sender: NewSender(options.Platform, options.Channel), channelTimeout: options.Channel.AskTimeoutMS,
		inflight: map[string]*deliveryCall{}, recent: map[string]completedDelivery{},
		queued: map[string]DeliveryResult{}, inboxWake: make(chan struct{}, 1), stops: map[string]StopResult{}, stopAcked: map[string]bool{}, stopInflight: map[string]*stopCall{},
	}, nil
}

// Name is the extension/channel identity used in logs and contracts.
func (r *Runner) Name() string { return r.name }

// TurnID names work started outside channel.deliver, such as a mirrored turn.
func (r *Runner) TurnID(peer Peer, origin string) string {
	return turnID(r.name, peer.Conversation(), origin)
}

func (r *Runner) setting(key, fallback string) string {
	if value := strings.TrimSpace(r.settings[key]); value != "" {
		return value
	}
	return fallback
}

// Run performs health checks and drains the outbox before starting channel.serve.
// The service's return is an error even when the guest returned no error: a
// messenger service is supposed to live until its context is cancelled.
func (r *Runner) Run(ctx context.Context) error {
	start, stop := r.inboxLifecycle(ctx)
	defer stop()
	return r.runService(ctx, start)
}

func (r *Runner) runService(ctx context.Context, startWorkers func()) error {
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
	startWorkers()

	service, err := r.newService(r.host())
	if err != nil {
		r.recordError()
		return err
	}
	response, err := service.Run(ctx)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	r.recordError()
	if err != nil {
		return err
	}
	if failure := guestFailure(response); failure != "" {
		return errors.New(failure)
	}
	return errors.New("channel.serve returned while its context was still live")
}

// inboxLifecycle starts workers after the first healthy service attempt and
// keeps them alive through guest restarts, until their owner stops.
func (r *Runner) inboxLifecycle(parent context.Context) (start, stop func()) {
	ctx, cancel := context.WithCancel(parent)
	var workers sync.WaitGroup
	start = sync.OnceFunc(func() {
		workers.Go(func() { r.runInbox(ctx) })
		workers.Go(func() {
			ticker := time.NewTicker(30 * time.Second)
			defer ticker.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-ticker.C:
					r.flush(ctx)
				}
			}
		})
	})
	return start, func() {
		cancel()
		workers.Wait()
	}
}

// ChannelHost is the host endpoint of this live channel, including callbacks
// dispatched through extensions.ChannelHostBroker.
func (r *Runner) ChannelHost() extensions.Host { return r.host() }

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
		case "channel.admitted":
			var target struct {
				Channel string `json:"channel"`
				Peer    Peer   `json:"peer"`
			}
			if !r.entry.AllowsHostOperation(request.Operation) {
				return nil, &extensions.HostCallError{Code: "permission_denied", Message: "host operation is not granted: channel.admitted"}
			}
			if json.Unmarshal(request.Data, &target) != nil || target.Channel != r.name {
				return nil, &extensions.HostCallError{Code: "invalid_request", Message: "channel.admitted needs its channel and peer"}
			}
			if err := r.validatePeer(target.Peer); err != nil {
				return nil, err
			}
			policy, ok := r.conversation.(interface{ Admitted(Peer) bool })
			if !ok {
				return nil, &extensions.HostCallError{Code: "unavailable", Message: "channel policy is unavailable"}
			}
			return json.Marshal(map[string]bool{"ok": true, "admitted": policy.Admitted(target.Peer)})
		case OpAdmins:
			admins := []string{}
			if r.admins != nil {
				admins = r.admins()
			}
			return json.Marshal(map[string]any{"ok": true, "admins": admins})
		case "channel.answer":
			var answer AskAnswer
			if err := json.Unmarshal(request.Data, &answer); err != nil {
				return nil, &extensions.HostCallError{Code: "invalid_request", Message: "channel.answer needs a JSON answer"}
			}
			applied, err := r.AnswerAsk(answer)
			if err != nil {
				return nil, err
			}
			return json.Marshal(map[string]any{"ok": true, "applied": applied})
		case "channel.command":
			var command CommandRequest
			if err := json.Unmarshal(request.Data, &command); err != nil {
				return nil, &extensions.HostCallError{Code: "invalid_request", Message: "channel.command needs a JSON command"}
			}
			result, err := r.Command(ctx, command)
			if err != nil {
				return nil, err
			}
			return json.Marshal(result)
		case "channel.stop":
			var delivery Delivery
			if err := json.Unmarshal(request.Data, &delivery); err != nil || delivery.Channel != r.name {
				return nil, &extensions.HostCallError{Code: "invalid_request", Message: "channel.stop needs its channel and peer"}
			}
			result, err := r.stop(ctx, delivery)
			if err != nil {
				return nil, err
			}
			return json.Marshal(result)
		default:
			if r.baseHost == nil {
				return nil, errors.New("host API is unavailable")
			}
			return r.baseHost.Call(ctx, request)
		}
	})
}

func (r *Runner) stop(ctx context.Context, delivery Delivery) (result StopResult, err error) {
	if err := r.validatePeer(delivery.Peer); err != nil {
		return StopResult{}, err
	}
	key := strings.TrimSpace(delivery.Message.Key)
	dedupKey := delivery.Peer.Conversation() + "\x00stop\x00" + key
	var active *stopCall
	stoppedAlready := false
	r.deliveryMu.Lock()
	if key != "" {
		if cached, ok := r.stops[dedupKey]; ok {
			if r.stopAcked[dedupKey] {
				r.deliveryMu.Unlock()
				return cached, nil
			}
			result = cached
			stoppedAlready = true
		}
		if current, ok := r.stopInflight[dedupKey]; ok {
			r.deliveryMu.Unlock()
			select {
			case <-ctx.Done():
				return StopResult{}, ctx.Err()
			case <-current.done:
			}
			return current.result, current.err
		}
		active = &stopCall{done: make(chan struct{})}
		r.stopInflight[dedupKey] = active
	}
	r.deliveryMu.Unlock()
	if active != nil {
		defer func() {
			active.result, active.err = result, err
			r.deliveryMu.Lock()
			delete(r.stopInflight, dedupKey)
			close(active.done)
			r.deliveryMu.Unlock()
		}()
	}
	if !stoppedAlready {
		stopper, ok := r.conversation.(ConversationStopper)
		if !ok {
			return StopResult{}, &extensions.HostCallError{Code: "unavailable", Message: "session cancellation is unavailable"}
		}
		stopped := true
		if withStatus, ok := r.conversation.(ConversationStopperWithStatus); ok {
			stopped, err = withStatus.StopWithStatus(ctx, delivery)
		} else {
			err = stopper.Stop(ctx, delivery)
		}
		if err != nil {
			return StopResult{}, err
		}
		result = StopResult{OK: true, Stopped: stopped}
		if key != "" {
			r.deliveryMu.Lock()
			r.stops[dedupKey] = result
			r.stopKeys = append(r.stopKeys, dedupKey)
			if len(r.stopKeys) > 256 {
				delete(r.stops, r.stopKeys[0])
				delete(r.stopAcked, r.stopKeys[0])
				r.stopKeys = r.stopKeys[1:]
			}
			r.deliveryMu.Unlock()
		}
	}
	if key == "" {
		key = fmt.Sprintf("stop-%d", time.Now().UnixNano())
	}
	delivery.TurnID = turnID(r.name, delivery.Peer.Conversation(), key+":stop")
	notice := r.setting("stop_idle_text", "No active turn to stop.")
	if result.Stopped {
		notice = r.setting("stop_text", "Turn interrupted.")
	}
	delivered, err := r.sendAnswer(ctx, delivery, Answer{Text: notice, Format: "plain"})
	result.Queued = delivered.Queued
	if key != "" {
		r.deliveryMu.Lock()
		r.stops[dedupKey] = result
		if err == nil {
			r.stopAcked[dedupKey] = true
		}
		r.deliveryMu.Unlock()
	}
	return result, err
}

func (r *Runner) normalize(delivery *Delivery) (string, error) {
	if err := r.validate(*delivery); err != nil {
		return "", err
	}
	conversation := delivery.Peer.Conversation()
	delivery.TurnID = turnID(r.name, conversation, delivery.Message.Key)
	return conversation + "\x00" + delivery.Message.Key, nil
}

// Deliver accepts one incoming message. Concurrent repeats and repeats among
// the 256 most recent keys share the original turn and its delivery result.
func (r *Runner) Deliver(ctx context.Context, delivery Delivery) (DeliveryResult, error) {
	return r.deliver(ctx, delivery, false)
}

func (r *Runner) deliver(ctx context.Context, delivery Delivery, fromQueue bool) (DeliveryResult, error) {
	if delivery.Async {
		delivery.Async = false
		return r.enqueue(delivery)
	}
	dedupKey, err := r.normalize(&delivery)
	if err != nil {
		return DeliveryResult{}, err
	}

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
	if !fromQueue {
		if held, ok := r.queued[dedupKey]; ok {
			r.deliveryMu.Unlock()
			return held, nil
		}
	}
	active := &deliveryCall{done: make(chan struct{})}
	r.inflight[dedupKey] = active
	r.deliveryMu.Unlock()

	answer, err := r.deliverWithTyping(ctx, delivery)
	active.result = DeliveryResult{OK: err == nil, TurnID: delivery.TurnID, SessionID: answer.SessionID}
	active.err = err
	if err != nil && ctx.Err() == nil {
		r.log.Warn("extension channel turn failed", "channel", r.name, "peer", delivery.Peer.Conversation(), "msg", delivery.Message.Key, "err", err)
		text := r.setting("message_error_text", "The message could not be processed.")
		var callError *extensions.HostCallError
		if errors.As(err, &callError) {
			text = callError.Message
		}
		active.result, active.err = r.sendAnswer(ctx, delivery, Answer{SessionID: answer.SessionID, Text: text, Format: "plain"})
	} else if err == nil {
		active.result, active.err = r.sendAnswer(ctx, delivery, answer)
	}

	r.deliveryMu.Lock()
	delete(r.inflight, dedupKey)
	if active.err == nil && active.result.OK && !active.result.Failed && ctx.Err() == nil {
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

func (r *Runner) enqueue(delivery Delivery) (DeliveryResult, error) {
	dedupKey, err := r.normalize(&delivery)
	if err != nil {
		return DeliveryResult{}, err
	}
	result := DeliveryResult{OK: true, Accepted: true, TurnID: delivery.TurnID}
	r.deliveryMu.Lock()
	defer r.deliveryMu.Unlock()
	if recent, ok := r.recent[dedupKey]; ok {
		result = recent.result
		result.Accepted = true
		return result, recent.err
	}
	if _, ok := r.inflight[dedupKey]; ok {
		return result, nil
	}
	if held, ok := r.queued[dedupKey]; ok {
		return held, nil
	}
	if len(r.inbox) >= maxInbox {
		return DeliveryResult{}, &extensions.HostCallError{Code: "queue_full", Message: "the channel already has 64 incoming messages waiting"}
	}
	r.queued[dedupKey] = result
	r.inbox = append(r.inbox, queuedDelivery{delivery: delivery, key: dedupKey})
	select {
	case r.inboxWake <- struct{}{}:
	default:
	}
	return result, nil
}

func (r *Runner) runInbox(ctx context.Context) {
	busy := make(map[string]bool, maxInboxChats)
	finished := make(chan string, maxInboxChats)
	var workers sync.WaitGroup
	defer workers.Wait()
	for ctx.Err() == nil {
		if len(busy) < maxInboxChats {
			if item, chat, ok := r.nextInbox(busy); ok {
				busy[chat] = true
				workers.Go(func() {
					r.deliverQueued(ctx, item)
					finished <- chat
				})
				continue
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-r.inboxWake:
		case chat := <-finished:
			delete(busy, chat)
		}
	}
}

// nextInbox takes the earliest message whose chat has no active worker.
func (r *Runner) nextInbox(busy map[string]bool) (queuedDelivery, string, bool) {
	r.deliveryMu.Lock()
	defer r.deliveryMu.Unlock()
	for index, item := range r.inbox {
		chat := item.delivery.Peer.Conversation()
		if !busy[chat] {
			copy(r.inbox[index:], r.inbox[index+1:])
			r.inbox[len(r.inbox)-1] = queuedDelivery{}
			r.inbox = r.inbox[:len(r.inbox)-1]
			return item, chat, true
		}
	}
	return queuedDelivery{}, "", false
}

func (r *Runner) deliverQueued(ctx context.Context, item queuedDelivery) {
	_, err := r.deliver(ctx, item.delivery, true)
	r.deliveryMu.Lock()
	delete(r.queued, item.key)
	r.deliveryMu.Unlock()
	if err != nil && ctx.Err() == nil {
		r.log.Warn("extension channel incoming message failed", "channel", r.name, "peer", item.delivery.Peer.Conversation(), "msg", item.delivery.Message.Key, "err", err)
	}
}

// Publish sends a final answer produced by another surface into a bound chat.
// OriginID makes mirror retries idempotent without running another agent turn.
func (r *Runner) Publish(ctx context.Context, peer Peer, answer Answer) (DeliveryResult, error) {
	origin := answer.OriginID
	if origin == "" {
		origin = "publish-" + newAskID()
	}
	delivery := Delivery{Channel: r.name, Peer: peer, TurnID: turnID(r.name, peer.Conversation(), "mirror:"+origin)}
	key := peer.Conversation() + "\x00mirror:" + origin
	r.deliveryMu.Lock()
	if recent, ok := r.recent[key]; ok {
		r.deliveryMu.Unlock()
		return recent.result, recent.err
	}
	if active, ok := r.inflight[key]; ok {
		r.deliveryMu.Unlock()
		select {
		case <-ctx.Done():
			return DeliveryResult{}, ctx.Err()
		case <-active.done:
		}
		return active.result, active.err
	}
	active := &deliveryCall{done: make(chan struct{})}
	r.inflight[key] = active
	r.deliveryMu.Unlock()
	active.result, active.err = r.sendAnswer(ctx, delivery, answer)
	r.deliveryMu.Lock()
	delete(r.inflight, key)
	if active.err == nil && active.result.OK && !active.result.Failed && ctx.Err() == nil {
		r.recent[key] = completedDelivery{result: active.result, err: active.err}
		r.recentKeys = append(r.recentKeys, key)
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
	r.sendMu.Lock()
	defer r.sendMu.Unlock()
	return r.sendAnswerLocked(ctx, delivery, answer, nil)
}

func (r *Runner) sendAnswerLocked(ctx context.Context, delivery Delivery, answer Answer, notice *NoticeHeader) (DeliveryResult, error) {
	result := DeliveryResult{OK: true, TurnID: delivery.TurnID, SessionID: answer.SessionID}
	answer.Text = session.StripArtifactMarkers(answer.Text)
	if answer.Text == "" && len(answer.Attachments) == 0 {
		return result, nil
	}
	ctx = r.withSessionCheck(ctx, delivery.Peer, answer.SessionID)
	format := answer.Format
	if format == "" {
		format = "markdown"
	} else {
		format = normalizeFormat(format)
	}
	replyTo := ""
	if delivery.Message.ReplyTo != nil {
		replyTo = delivery.Message.ReplyTo.Key
	}
	var textErr error
	if answer.Text != "" {
		_, pending, err := r.sender.send(ctx, delivery.Peer.Conversation(), delivery.TurnID, answer.Text, format, replyTo, notice, delivery.Peer)
		switch {
		case errors.Is(err, errSessionChanged):
			return result, nil
		case err == nil:
			r.recordDelivery()
		case TransientFailure(err):
			if ctx.Err() != nil {
				return result, ctx.Err()
			}
			r.recordError()
			for _, entry := range pending {
				if notice != nil {
					entry.NoticeScope = notice.scope
				}
				entry.SessionID = answer.SessionID
				if parkErr := r.outbox.Park(entry); parkErr != nil {
					return result, parkErr
				}
			}
			result.Queued = true
		default:
			r.recordError()
			textErr = err
		}
	}
	if r.sendAttachmentsLocked(ctx, delivery, answer, replyTo, notice) {
		result.Queued = true
	}
	if textErr != nil {
		result.Failed = true
		key := delivery.TurnID + ":delivery-error"
		warning := "⚠️ The answer was not delivered: " + textErr.Error()
		if _, _, warningErr := r.sender.Send(ctx, delivery.Peer.Conversation(), key, warning, "plain", "", delivery.Peer); warningErr != nil {
			r.log.Warn("extension channel delivery warning failed", "channel", r.name, "err", warningErr)
		}
		r.log.Warn("extension channel answer not delivered", "channel", r.name, "peer", delivery.Peer.Conversation(), "err", textErr)
	}
	return result, nil
}

func (r *Runner) flush(base context.Context) {
	r.sendMu.Lock()
	defer r.sendMu.Unlock()
	for _, entry := range r.outbox.PendingAll() {
		ctx := base
		if ctx.Err() != nil {
			return
		}
		if entry.Peer != nil {
			ctx = r.withSessionCheck(ctx, *entry.Peer, entry.SessionID)
		}
		var err error
		var stepResponse StepResponse
		if entry.Notice != nil || entry.NoticeScope != nil {
			if entry.Peer == nil || !r.sender.features.Notice || r.entry.API < 4 ||
				(r.allowNotice != nil && (entry.NoticeScope == nil || !r.allowNotice(*entry.Peer, *entry.NoticeScope))) {
				if dropErr := r.outbox.Sent(entry); dropErr != nil {
					r.log.Warn("cannot discard revoked notice", "err", dropErr)
				}
				continue
			}
		}
		check := outputSession(ctx)
		policy, guarded := check.checker.(sessionReplayChecker)
		if check.changed() || guarded && !policy.AllowSessionReplay(check.peer, check.id) {
			err = errSessionChanged
		} else if entry.NeedsSplit {
			pieces, splitErr := r.sender.Split(ctx, entry.Text, entry.Format)
			if splitErr == nil {
				if err := r.outbox.Resplit(entry, pieces); err != nil {
					r.log.Warn("extension channel outbox update failed", "channel", r.name, "err", err)
				}
				continue
			}
			err = splitErr
		}
		if err == nil {
			if entry.StepRequest != nil {
				stepResponse, err = r.sender.StepOnce(ctx, *entry.StepRequest)
			} else if entry.Attachment != nil {
				err = r.sendOutboxAttachment(ctx, entry)
			} else if entry.Notice != nil {
				err = r.sender.call(ctx, entry.Conversation, true, OpNotice, SendRequest{
					NoticeHeader: entry.Notice, Conversation: entry.Conversation, Peer: *entry.Peer, Key: entry.Key, Text: entry.Text, Format: entry.Format, First: entry.First, Last: entry.Last,
				}, nil)
			} else if entry.Peer != nil {
				err = r.sender.SendPieceOnce(ctx, entry.Conversation, entry.Key, entry.Text, entry.Format, entry.ReplyTo, entry.First, entry.Last, *entry.Peer)
			} else {
				err = r.sender.SendPieceOnce(ctx, entry.Conversation, entry.Key, entry.Text, entry.Format, entry.ReplyTo, entry.First, entry.Last)
			}
		}
		if errors.Is(err, errSessionChanged) {
			if dropErr := r.outbox.Sent(entry); dropErr != nil {
				r.log.Warn("extension channel outbox update failed", "channel", r.name, "err", dropErr)
			}
			continue
		}
		if err == nil {
			if entry.StepRequest != nil {
				messageKey := stepResponse.MessageKey
				if messageKey == "" {
					messageKey = entry.StepRequest.MessageKey
				}
				if setErr := r.outbox.SetStepMessageKey(entry, messageKey); setErr != nil {
					err = setErr
				} else if putErr := r.steps.Put(entry.Key, stepState{MessageKey: messageKey, Seq: entry.StepRequest.Step.Seq, Status: entry.StepRequest.Step.Status}); putErr != nil {
					err = putErr
				}
			}
			if err == nil {
				if err := r.outbox.Sent(entry); err != nil {
					r.log.Warn("extension channel outbox update failed", "channel", r.name, "err", err)
				}
				r.recordDelivery()
				continue
			}
		}
		r.recordError()
		if entry.Attachment != nil {
			var failure *Failure
			if !TransientFailure(err) || !errors.As(err, &failure) || !failure.Replayable {
				if dropErr := r.outbox.Sent(entry); dropErr != nil {
					r.log.Warn("extension channel outbox update failed", "channel", r.name, "err", dropErr)
				}
				r.log.Warn("extension channel ambiguous attachment retry discarded", "channel", r.name, "peer", entry.Conversation, "msg", entry.Key, "err", err)
				continue
			}
		}
		dropped, dropErr := r.outbox.Failed(entry)
		if dropErr != nil {
			r.log.Warn("extension channel outbox update failed", "channel", r.name, "err", dropErr)
		}
		r.log.Warn("extension channel queued answer not delivered", "channel", r.name, "peer", entry.Conversation, "msg", entry.Key, "dropped", dropped, "err", err)
	}
}

// Health reports the host side of the channel to its backend.
func (r *Runner) Health() Health {
	r.deliveryMu.Lock()
	inbox := len(r.inbox)
	r.deliveryMu.Unlock()
	r.healthMu.Lock()
	defer r.healthMu.Unlock()
	return Health{OK: true, Queue: r.outbox.Len(), Inbox: inbox, LastDeliveryAt: r.lastDeliveryAt, Errors: r.errors}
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

// guestFailure reads the failure a guest returns inside its answer. The ABI
// carries errors as data, so a discarded payload hides the real reason.
func guestFailure(response json.RawMessage) string {
	var envelope struct {
		OK    bool `json:"ok"`
		Error *struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if len(response) == 0 || json.Unmarshal(response, &envelope) != nil {
		return ""
	}
	if envelope.OK {
		return ""
	}
	if envelope.Error != nil && envelope.Error.Message != "" {
		return envelope.Error.Code + ": " + envelope.Error.Message
	}
	return "the guest reported a failure without a message"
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
			start, stop := runner.inboxLifecycle(ctx)
			defer stop()
			for {
				log.Info("extension messenger channel starting", "channel", runner.Name())
				err := runner.runService(ctx, start)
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

func (r *Runner) deliverWithTyping(ctx context.Context, delivery Delivery) (Answer, error) {
	if r.sender.features.Typing {
		if typing := r.startTyping(ctx, delivery.Peer.Conversation()); typing != nil {
			defer r.stopTyping(typing)
		}
	}
	return r.conversation.Deliver(ctx, delivery)
}

func (r *Runner) startTyping(ctx context.Context, chat string) *chatTyping {
	for ctx.Err() == nil {
		r.typingMu.Lock()
		typing := r.typing[chat]
		if typing == nil {
			// The refresh loop belongs to all active deliveries, not the first one.
			refreshCtx, cancel := context.WithCancel(context.WithoutCancel(ctx))
			typing = &chatTyping{active: 1, cancel: cancel, done: make(chan struct{})}
			if r.typing == nil {
				r.typing = make(map[string]*chatTyping)
			}
			r.typing[chat] = typing
			r.typingMu.Unlock()
			r.refreshTyping(ctx, chat)
			go r.runTyping(refreshCtx, chat, typing.done)
			return typing
		}
		if typing.active > 0 {
			typing.active++
			r.typingMu.Unlock()
			return typing
		}
		r.typingMu.Unlock()
		// Do not send a new on until the preceding off has finished.
		select {
		case <-ctx.Done():
			return nil
		case <-typing.done:
		}
	}
	return nil
}

func (r *Runner) stopTyping(typing *chatTyping) {
	r.typingMu.Lock()
	typing.active--
	last := typing.active == 0
	r.typingMu.Unlock()
	if last {
		typing.cancel()
		<-typing.done
	}
}

func (r *Runner) refreshTyping(ctx context.Context, chat string) {
	if err := r.sender.Typing(ctx, chat, true); err != nil && ctx.Err() == nil {
		r.log.Debug("extension channel typing indicator failed", "channel", r.name, "err", err)
	}
}

func (r *Runner) runTyping(ctx context.Context, chat string, done chan struct{}) {
	defer func() {
		stopCtx, stop := context.WithTimeout(context.Background(), 5*time.Second)
		defer stop()
		_ = r.sender.Typing(stopCtx, chat, false)
		r.typingMu.Lock()
		delete(r.typing, chat)
		close(done)
		r.typingMu.Unlock()
	}()
	ticker := time.NewTicker(time.Duration(r.sender.limits.TypingIntervalMS) * time.Millisecond)
	defer ticker.Stop()
	for ctx.Err() == nil {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			r.refreshTyping(ctx, chat)
		}
	}
}
