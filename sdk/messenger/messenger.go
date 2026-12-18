// Package messenger is the platform-neutral SDK for API 3 channel extensions.
// It contains no messenger-specific endpoints or credentials.
package messenger

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
	"unicode/utf16"
	"unsafe"
)

type HostRequest struct {
	Operation string          `json:"operation"`
	Data      json.RawMessage `json:"data,omitempty"`
}

type HostError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

type HostResponse struct {
	Data  json.RawMessage `json:"data,omitempty"`
	Error *HostError      `json:"error,omitempty"`
}

type HostCaller func(ptr, size uint32) uint64

var hostCall HostCaller

func ConfigureHostCall(call HostCaller) { hostCall = call }

type Channel struct {
	Name     string            `json:"channel"`
	Driver   string            `json:"driver"`
	Settings map[string]string `json:"settings"`
	Features Features          `json:"features"`
	Limits   Limits            `json:"limits"`
}

type Features struct {
	Notice    bool `json:"notice,omitempty"`
	Files     bool `json:"files,omitempty"`
	Edit      bool `json:"edit,omitempty"`
	Typing    bool `json:"typing,omitempty"`
	Cards     bool `json:"cards,omitempty"`
	Steps     bool `json:"steps,omitempty"`
	Commands  bool `json:"commands,omitempty"`
	Stream    bool `json:"stream,omitempty"`
	Reasoning bool `json:"reasoning,omitempty"`
	Measure   bool `json:"measure,omitempty"`
}

type Limits struct {
	TypingIntervalMS int     `json:"typing_interval_ms,omitempty"`
	TextUnits        float64 `json:"text_units,omitempty"`
	DocumentBytes    int64   `json:"document_bytes,omitempty"`
	VideoBytes       int64   `json:"video_bytes,omitempty"`
	AudioBytes       int64   `json:"audio_bytes,omitempty"`
}

type Peer struct {
	ChatID   string `json:"chat_id,omitempty"`
	UserID   string `json:"user_id"`
	TargetID string `json:"target_id,omitempty"`
	Display  string `json:"display,omitempty"`
	IsGroup  bool   `json:"is_group,omitempty"`
	IsAdmin  bool   `json:"is_admin,omitempty"`
}

type Attachment struct {
	Kind   string `json:"kind,omitempty"`
	Name   string `json:"name,omitempty"`
	MIME   string `json:"mime,omitempty"`
	Handle string `json:"handle"`
	Size   int64  `json:"size,omitempty"`
}

type MessageRef struct {
	Key         string       `json:"key,omitempty"`
	Text        string       `json:"text,omitempty"`
	Attachments []Attachment `json:"attachments,omitempty"`
}

type IncomingMessage struct {
	Key         string       `json:"key"`
	Text        string       `json:"text"`
	ReplyTo     *MessageRef  `json:"reply_to,omitempty"`
	Attachments []Attachment `json:"attachments,omitempty"`
}

type Delivery struct {
	Channel string          `json:"channel"`
	Peer    Peer            `json:"peer"`
	Message IncomingMessage `json:"message"`
	Async   bool            `json:"async,omitempty"`
}

type SendRequest struct {
	Conversation string `json:"conversation"`
	Peer         Peer   `json:"peer,omitempty"`
	Key          string `json:"key"`
	Text         string `json:"text"`
	Format       string `json:"format"`
	ReplyTo      string `json:"reply_to,omitempty"`
	First        bool   `json:"first,omitempty"`
	Last         bool   `json:"last,omitempty"`
}

// NoticeRequest groups the pieces of one report by IdempotencyKey.
// Key identifies one individual delivery, including on retry.
type NoticeRequest struct {
	SendRequest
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

type AskOption struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	Hint  string `json:"hint,omitempty"`
}

type AskRequest struct {
	Channel      string      `json:"channel"`
	Conversation string      `json:"conversation"`
	UserID       string      `json:"user_id,omitempty"`
	AskID        string      `json:"ask_id"`
	Kind         string      `json:"kind"`
	Text         string      `json:"text"`
	Options      []AskOption `json:"options"`
	Custom       bool        `json:"custom,omitempty"`
	Multiple     bool        `json:"multiple,omitempty"`
	TimeoutMS    int         `json:"timeout_ms"`
}

type AskAnswer struct {
	Channel string   `json:"channel"`
	AskID   string   `json:"ask_id"`
	Choice  string   `json:"choice,omitempty"`
	Choices []string `json:"choices,omitempty"`
	Text    string   `json:"text,omitempty"`
	Peer    Peer     `json:"peer"`
}

type WebhookRequest struct {
	Method     string              `json:"method"`
	Path       string              `json:"path"`
	Query      string              `json:"query"`
	Headers    map[string][]string `json:"headers"`
	Base64     string              `json:"base64"`
	BodyHandle string              `json:"body_handle"`
	BodySize   int64               `json:"body_size"`
}

type WebhookResponse struct {
	Status     int               `json:"status,omitempty"`
	Headers    map[string]string `json:"headers,omitempty"`
	Base64     string            `json:"base64,omitempty"`
	BodyHandle string            `json:"body_handle,omitempty"`
	Data       json.RawMessage   `json:"data,omitempty"`
}

type SendResponse struct {
	MessageKey string `json:"message_key,omitempty"`
}

type CommandMessage struct {
	Key       string `json:"key"`
	Name      string `json:"name"`
	Arguments string `json:"arguments,omitempty"`
	Page      int    `json:"page,omitempty"`
	PageSize  int    `json:"page_size,omitempty"`
}

type CommandRequest struct {
	Channel string         `json:"channel"`
	Peer    Peer           `json:"peer"`
	Message CommandMessage `json:"message"`
}

type CommandOption struct {
	ID    string `json:"id"`
	Label string `json:"label"`
}

type HistoryLine struct {
	Role string `json:"role"`
	At   string `json:"at,omitempty"`
	Text string `json:"text"`
}

// HistoryPage holds either the latest lines or one zero-based transcript page.
type HistoryPage struct {
	Title   string        `json:"title,omitempty"`
	Total   int           `json:"total"`
	Lines   []HistoryLine `json:"lines,omitempty"`
	Page    int           `json:"page"`
	Pages   int           `json:"pages,omitempty"`
	Text    string        `json:"text,omitempty"`
	HasMore bool          `json:"has_more,omitempty"`
}

type CommandResult struct {
	History   *HistoryPage    `json:"history,omitempty"`
	OK        bool            `json:"ok"`
	Kind      string          `json:"kind,omitempty"`
	Name      string          `json:"name,omitempty"`
	Text      string          `json:"text,omitempty"`
	Format    string          `json:"format,omitempty"`
	SessionID string          `json:"session_id,omitempty"`
	Options   []CommandOption `json:"options,omitempty"`
	Page      int             `json:"page,omitempty"`
	Pages     int             `json:"pages,omitempty"`
	Total     int             `json:"total,omitempty"`
	Message   string          `json:"message,omitempty"`
	Prompt    string          `json:"prompt,omitempty"`
	Mode      string          `json:"mode,omitempty"`
}

type Step struct {
	ToolCallID string    `json:"tool_call_id"`
	Name       string    `json:"name,omitempty"`
	Kind       string    `json:"kind,omitempty"`
	Title      string    `json:"title"`
	Status     string    `json:"status"`
	Text       string    `json:"text,omitempty"`
	Seq        uint64    `json:"seq"`
	StartedAt  time.Time `json:"started_at,omitempty"`
	FinishedAt time.Time `json:"finished_at,omitempty"`
}

type StepRequest struct {
	Channel      string `json:"channel"`
	Conversation string `json:"conversation"`
	Peer         Peer   `json:"peer"`
	TurnID       string `json:"turn_id"`
	Key          string `json:"key"`
	MessageKey   string `json:"message_key,omitempty"`
	Step         Step   `json:"step"`
}

type StepResponse struct {
	MessageKey string `json:"message_key,omitempty"`
	Queued     bool   `json:"queued,omitempty"`
}

type StopResult struct {
	OK      bool `json:"ok"`
	Stopped bool `json:"stopped"`
	Queued  bool `json:"queued,omitempty"`
}

type Adapter interface {
	Serve(context.Context, *Client) error
	Send(context.Context, *Client, SendRequest) (SendResponse, error)
}

type NoticeAdapter interface {
	Notice(context.Context, *Client, NoticeRequest) (SendResponse, error)
}

type WebhookAdapter interface {
	Webhook(context.Context, *Client, WebhookRequest) (WebhookResponse, error)
}

type HealthAdapter interface {
	Health(context.Context, *Client) error
}

type FileAdapter interface {
	SendFile(context.Context, *Client, FileRequest) (SendResponse, error)
}

type EditAdapter interface {
	Edit(context.Context, *Client, SendRequest) error
}

type TypingAdapter interface {
	Typing(context.Context, *Client, string, bool) error
}

type AskAdapter interface {
	Ask(context.Context, *Client, AskRequest) error
}

type AskCancelAdapter interface {
	AskCancel(context.Context, *Client, string, string) error
}

type StepAdapter interface {
	Step(context.Context, *Client, StepRequest) (StepResponse, error)
}

type CommandAdapter interface {
	Command(context.Context, *Client, CommandRequest) (CommandResult, error)
}

type MeasureAdapter interface {
	Measure(context.Context, *Client, SendRequest) (int, error)
}

type Client struct {
	host    Host
	channel Channel
}

func (c *Client) Channel() Channel { return c.channel }
func NewClient(host Host, channel Channel) *Client {
	return &Client{host: host, channel: channel}
}
func (c *Client) Setting(name string) string { return c.channel.Settings[name] }

func (c *Client) KVGet(ctx context.Context, key string, result any) error {
	raw, err := c.host.Call(ctx, HostRequest{Operation: "kv.get", Data: mustJSON(map[string]string{"key": key})})
	if err != nil {
		return err
	}
	var envelope struct {
		Value json.RawMessage `json:"value"`
	}
	if err := json.Unmarshal(raw, &envelope); err != nil {
		return err
	}
	if len(envelope.Value) == 0 || string(envelope.Value) == "null" {
		return nil
	}
	return json.Unmarshal(envelope.Value, result)
}

func (c *Client) KVPut(ctx context.Context, key string, value any) error {
	_, err := c.host.Call(ctx, HostRequest{Operation: "kv.put", Data: mustJSON(map[string]any{"key": key, "value": value})})
	return err
}

func (c *Client) Deliver(ctx context.Context, delivery Delivery) (json.RawMessage, error) {
	if delivery.Channel == "" {
		delivery.Channel = c.channel.Name
	}
	return c.host.Call(ctx, HostRequest{Operation: "channel.deliver", Data: mustJSON(delivery)})
}

func (c *Client) Answer(ctx context.Context, answer AskAnswer) error {
	answer.Channel = c.channel.Name
	_, err := c.host.Call(ctx, HostRequest{Operation: "channel.answer", Data: mustJSON(answer)})
	return err
}

func (c *Client) Admins(ctx context.Context) ([]string, error) {
	raw, err := c.host.Call(ctx, HostRequest{Operation: "channel.admins", Data: mustJSON(map[string]string{"channel": c.channel.Name})})
	if err != nil {
		return nil, err
	}
	var response struct {
		Admins []string `json:"admins"`
	}
	if err := json.Unmarshal(raw, &response); err != nil {
		return nil, err
	}
	return response.Admins, nil
}

func (c *Client) Stop(ctx context.Context, peer Peer) error {
	_, err := c.StopWithResult(ctx, peer, "")
	return err
}

// StopMessage is Stop with the incoming platform message key, making both the
// cancellation acknowledgement and its retries idempotent.
func (c *Client) StopMessage(ctx context.Context, peer Peer, messageKey string) error {
	_, err := c.StopWithResult(ctx, peer, messageKey)
	return err
}

func (c *Client) StopWithResult(ctx context.Context, peer Peer, messageKey string) (StopResult, error) {
	raw, err := c.host.Call(ctx, HostRequest{Operation: "channel.stop", Data: mustJSON(Delivery{
		Channel: c.channel.Name, Peer: peer, Message: IncomingMessage{Key: messageKey},
	})})
	if err != nil {
		return StopResult{}, err
	}
	var result StopResult
	if err := json.Unmarshal(raw, &result); err != nil {
		return StopResult{}, err
	}
	return result, nil
}

// Admitted checks host policy before the adapter answers a local command.
func (c *Client) Admitted(ctx context.Context, peer Peer) (bool, error) {
	raw, err := c.host.Call(ctx, HostRequest{Operation: "channel.admitted", Data: mustJSON(map[string]any{"channel": c.channel.Name, "peer": peer})})
	if err != nil {
		return false, err
	}
	var result struct {
		Admitted *bool `json:"admitted"`
	}
	if err := json.Unmarshal(raw, &result); err != nil {
		return false, err
	}
	if result.Admitted == nil {
		return false, errors.New("channel.admitted response lacks admitted")
	}
	return *result.Admitted, nil
}

func (c *Client) Command(ctx context.Context, request CommandRequest) (CommandResult, error) {
	if request.Channel == "" {
		request.Channel = c.channel.Name
	}
	raw, err := c.host.Call(ctx, HostRequest{Operation: "channel.command", Data: mustJSON(request)})
	if err != nil {
		return CommandResult{}, err
	}
	var result CommandResult
	if err := json.Unmarshal(raw, &result); err != nil {
		return CommandResult{}, err
	}
	return result, nil
}

type FetchPart struct {
	Name     string `json:"name"`
	Handle   string `json:"handle,omitempty"`
	Filename string `json:"filename,omitempty"`
	MIME     string `json:"mime,omitempty"`
	Value    string `json:"value,omitempty"`
}

type JSONBlob struct {
	Template string `json:"template"`
	Handle   string `json:"handle"`
}

type FetchRequest struct {
	URL          string            `json:"url"`
	Method       string            `json:"method,omitempty"`
	Headers      map[string]string `json:"headers,omitempty"`
	Base64       string            `json:"base64,omitempty"`
	BodyHandle   string            `json:"body_handle,omitempty"`
	Multipart    []FetchPart       `json:"multipart,omitempty"`
	JSONBody     string            `json:"json_body,omitempty"`
	JSONBlob     *JSONBlob         `json:"json_blob,omitempty"`
	TimeoutMS    int               `json:"timeout_ms,omitempty"`
	ResponseBody string            `json:"response_body,omitempty"`
}

type FetchResponse struct {
	Status  int                 `json:"status"`
	Headers map[string][]string `json:"headers"`
	Base64  string              `json:"base64"`
	Handle  string              `json:"handle"`
	Size    int64               `json:"size"`
}

func (c *Client) Fetch(ctx context.Context, request FetchRequest) (FetchResponse, error) {
	raw, err := c.host.Call(ctx, HostRequest{Operation: "net.fetch", Data: mustJSON(request)})
	if err != nil {
		return FetchResponse{}, err
	}
	var response FetchResponse
	if err := json.Unmarshal(raw, &response); err != nil {
		return FetchResponse{}, err
	}
	return response, nil
}

func (c *Client) JSON(ctx context.Context, method, url string, headers map[string]string, body any, result any) error {
	var template string
	if body != nil {
		template = string(mustJSON(body))
	}
	response, err := c.Fetch(ctx, FetchRequest{URL: url, Method: method, Headers: headers, JSONBody: template, TimeoutMS: 35000})
	if err != nil {
		return err
	}
	data, err := base64.StdEncoding.DecodeString(response.Base64)
	if err != nil {
		return err
	}
	if response.Status < 200 || response.Status >= 300 {
		return &Failure{Code: "http_" + fmt.Sprint(response.Status), Message: strings.TrimSpace(string(data)), Transient: response.Status == 429 || response.Status >= 500, RetryAfterMS: 1000}
	}
	if result != nil && len(data) > 0 {
		return json.Unmarshal(data, result)
	}
	return nil
}

func (c *Client) CreateBlob(ctx context.Context, name, mime string, data []byte) (string, error) {
	raw, err := c.host.Call(ctx, HostRequest{Operation: "blob.create", Data: mustJSON(map[string]string{"name": name, "mime": mime})})
	if err != nil {
		return "", err
	}
	var created struct {
		Handle string `json:"handle"`
	}
	if err := json.Unmarshal(raw, &created); err != nil {
		return "", err
	}
	for offset := 0; offset < len(data); offset += 2 << 20 {
		end := min(offset+2<<20, len(data))
		if _, err := c.host.Call(ctx, HostRequest{Operation: "blob.write", Data: mustJSON(map[string]any{
			"handle": created.Handle, "offset": offset, "base64": base64.StdEncoding.EncodeToString(data[offset:end]),
		})}); err != nil {
			c.ReleaseBlob(ctx, created.Handle)
			return "", err
		}
	}
	return created.Handle, nil
}

func (c *Client) ReadBlob(ctx context.Context, handle string, limit int64) ([]byte, error) {
	var out []byte
	for offset := int64(0); ; {
		raw, err := c.host.Call(ctx, HostRequest{Operation: "blob.read", Data: mustJSON(map[string]any{"handle": handle, "offset": offset, "limit": 2 << 20})})
		if err != nil {
			return nil, err
		}
		var chunk struct {
			Base64 string `json:"base64"`
			Size   int64  `json:"size"`
		}
		if err := json.Unmarshal(raw, &chunk); err != nil {
			return nil, err
		}
		data, err := base64.StdEncoding.DecodeString(chunk.Base64)
		if err != nil {
			return nil, err
		}
		if limit > 0 && int64(len(out)+len(data)) > limit {
			return nil, errors.New("blob exceeds the adapter's inline limit")
		}
		out = append(out, data...)
		offset += int64(len(data))
		if len(data) == 0 || offset >= chunk.Size {
			return out, nil
		}
	}
}

func (c *Client) PublishBlob(ctx context.Context, handle string, ttlMS int) (string, error) {
	base := strings.TrimRight(c.Setting("public_base_url"), "/")
	if base == "" {
		return "", errors.New("public_base_url is required for URL-based attachments")
	}
	raw, err := c.host.Call(ctx, HostRequest{Operation: "blob.publish", Data: mustJSON(map[string]any{"handle": handle, "ttl_ms": ttlMS})})
	if err != nil {
		return "", err
	}
	var published struct {
		Path string `json:"path"`
	}
	if err := json.Unmarshal(raw, &published); err != nil {
		return "", err
	}
	return base + published.Path, nil
}

func (c *Client) ReleaseBlob(ctx context.Context, handle string) {
	_, _ = c.host.Call(ctx, HostRequest{Operation: "blob.release", Data: mustJSON(map[string]string{"handle": handle})})
}

func (c *Client) HMAC(ctx context.Context, secretEnv string, data []byte, encoding string) (string, error) {
	raw, err := c.host.Call(ctx, HostRequest{Operation: "crypto.hmac", Data: mustJSON(map[string]string{
		"secret_env": secretEnv, "base64": base64.StdEncoding.EncodeToString(data), "encoding": encoding,
	})})
	if err != nil {
		return "", err
	}
	var result struct {
		Digest string `json:"digest"`
	}
	if err := json.Unmarshal(raw, &result); err != nil {
		return "", err
	}
	return result.Digest, nil
}

func (c *Client) Sleep(ctx context.Context, milliseconds int) (bool, error) {
	raw, err := c.host.Call(ctx, HostRequest{Operation: "time.sleep", Data: mustJSON(map[string]int{"ms": milliseconds})})
	if err != nil {
		return false, err
	}
	var result struct {
		Cancelled bool `json:"cancelled"`
	}
	if err := json.Unmarshal(raw, &result); err != nil {
		return false, err
	}
	return result.Cancelled, nil
}

type Failure struct {
	Code         string `json:"code"`
	Message      string `json:"message,omitempty"`
	RetryAfterMS int    `json:"retry_after_ms,omitempty"`
	Transient    bool   `json:"transient,omitempty"`
	Replayable   bool   `json:"replayable,omitempty"`
}

func (f *Failure) Error() string { return f.Code + ": " + f.Message }

// Host is the ABI host boundary used by Client.
type Host interface {
	Call(context.Context, HostRequest) (json.RawMessage, error)
}

type abiHost struct{}

func (abiHost) Call(_ context.Context, request HostRequest) (json.RawMessage, error) {
	if hostCall == nil {
		return nil, errors.New("coddy.host_call is not configured")
	}
	raw := mustJSON(request)
	if len(raw) > 4<<20 {
		return nil, errors.New("host request exceeds 4 MiB")
	}
	pointer := Alloc(uint32(len(raw))) //nolint:gosec // G115: the request length is bounded above.
	copy(pinBytes(pointer), raw)
	packed := hostCall(pointer, uint32(len(raw))) //nolint:gosec // G115: the request length is bounded above.
	deletePin(pointer)
	if uint64(packed>>32) > uint64(^uint32(0)) {
		return nil, errors.New("host response is outside guest memory")
	}
	resultPointer, size := uint32(packed), uint32(packed>>32) //nolint:gosec // G115: the high word is range-checked above.
	if size == 0 {
		deletePin(resultPointer)
		return nil, errors.New("the host returned no response")
	}
	pinsMu.Lock()
	buffer := pins[resultPointer]
	if len(buffer) < int(size) {
		delete(pins, resultPointer)
		pinsMu.Unlock()
		return nil, errors.New("the host response is outside guest memory")
	}
	data := append([]byte(nil), buffer[:size]...)
	delete(pins, resultPointer)
	pinsMu.Unlock()
	var response HostResponse
	if err := json.Unmarshal(data, &response); err != nil {
		return nil, err
	}
	if response.Error != nil {
		return nil, &Failure{Code: response.Error.Code, Message: response.Error.Message, Transient: response.Error.Code == "network_error"}
	}
	return response.Data, nil
}

var pins = map[uint32][]byte{}
var pinsMu sync.Mutex
var invokeMu sync.Mutex
var dispatchCancelMu sync.Mutex
var dispatchCancel context.CancelFunc

// Cancel interrupts the dispatch running on this module. It is optional for a
// host to call it from a different goroutine while coddy_invoke is active.
func Cancel() {
	dispatchCancelMu.Lock()
	cancel := dispatchCancel
	dispatchCancelMu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func Alloc(size uint32) uint32 {
	buffer := make([]byte, max(int(size), 1))
	pointer := uint32(uintptr(unsafe.Pointer(unsafe.SliceData(buffer)))) //nolint:gosec // G103: the WASI ABI passes a live Go slice's address to the host.
	pinsMu.Lock()
	pins[pointer] = buffer
	pinsMu.Unlock()
	return pointer
}

func pinBytes(pointer uint32) []byte {
	pinsMu.Lock()
	defer pinsMu.Unlock()
	return pins[pointer]
}

func deletePin(pointer uint32) {
	pinsMu.Lock()
	delete(pins, pointer)
	pinsMu.Unlock()
}

//go:wasmexport coddy_free
func Free(pointer uint32) { deletePin(pointer) }

func Invoke(factory func() Adapter, ptr, size uint32) uint64 {
	invokeMu.Lock()
	defer invokeMu.Unlock()
	pinsMu.Lock()
	buffer, ok := pins[ptr]
	if !ok || len(buffer) < int(size) {
		pinsMu.Unlock()
		return pack(fail(errors.New("request buffer is not pinned")))
	}
	request := append([]byte(nil), buffer[:size]...)
	delete(pins, ptr)
	pinsMu.Unlock()
	ctx, cancel := context.WithCancel(context.Background())
	dispatchCancelMu.Lock()
	dispatchCancel = cancel
	dispatchCancelMu.Unlock()
	defer func() {
		cancel()
		dispatchCancelMu.Lock()
		dispatchCancel = nil
		dispatchCancelMu.Unlock()
	}()
	return pack(dispatch(factory, request, ctx))
}

func pack(answer []byte) uint64 {
	if len(answer) > 8<<20 {
		answer = []byte(`{"ok":false,"error":{"code":"too_large","message":"response exceeds 8 MiB"}}`)
	}
	pointer := Alloc(uint32(len(answer))) //nolint:gosec // G115: the response length is bounded above.
	copy(pinBytes(pointer), answer)
	return uint64(pointer) | uint64(len(answer))<<32
}

func dispatch(factory func() Adapter, raw []byte, ctx context.Context) []byte {
	var invocation struct {
		Operation string          `json:"operation"`
		Payload   json.RawMessage `json:"payload"`
	}
	if err := json.Unmarshal(raw, &invocation); err != nil {
		return fail(err)
	}
	adapter := factory()
	client := NewClient(abiHost{}, Channel{Name: "extension/default"})
	if len(invocation.Payload) > 0 {
		if err := json.Unmarshal(invocation.Payload, &client.channel); err != nil {
			return fail(err)
		}
		if client.channel.Name == "" {
			client.channel.Name = "extension/default"
		}
	}
	var answer any
	var err error
	switch invocation.Operation {
	case "channel.serve":
		err = adapter.Serve(ctx, client)
	case "channel.health":
		if health, ok := adapter.(HealthAdapter); ok {
			err = health.Health(ctx, client)
		}
		answer = map[string]any{"ok": err == nil}
	case "channel.send":
		var request SendRequest
		err = json.Unmarshal(invocation.Payload, &request)
		if err == nil {
			answer, err = adapter.Send(ctx, client, request)
		}
	case "channel.notice":
		var request NoticeRequest
		err = json.Unmarshal(invocation.Payload, &request)
		if notices, ok := adapter.(NoticeAdapter); ok && err == nil {
			answer, err = notices.Notice(ctx, client, request)
		} else if err == nil {
			err = errors.New("notices are not implemented")
		}
	case "channel.measure":
		var request SendRequest
		err = json.Unmarshal(invocation.Payload, &request)
		if err == nil {
			if measure, ok := adapter.(MeasureAdapter); ok {
				var units int
				units, err = measure.Measure(ctx, client, request)
				answer = map[string]int{"units": units}
			} else {
				answer = map[string]int{"units": len(utf16.Encode([]rune(request.Text)))}
			}
		}
	case "channel.file":
		var request FileRequest
		err = json.Unmarshal(invocation.Payload, &request)
		if file, ok := adapter.(FileAdapter); ok && err == nil {
			answer, err = file.SendFile(ctx, client, request)
		} else if err == nil {
			err = errors.New("channel.file is not implemented")
		}
	case "channel.edit":
		var request SendRequest
		err = json.Unmarshal(invocation.Payload, &request)
		if edit, ok := adapter.(EditAdapter); ok && err == nil {
			err = edit.Edit(ctx, client, request)
		} else if err == nil {
			err = errors.New("channel.edit is not implemented")
		}
	case "channel.typing":
		var request struct {
			Conversation string `json:"conversation"`
			Active       bool   `json:"active"`
		}
		err = json.Unmarshal(invocation.Payload, &request)
		if typing, ok := adapter.(TypingAdapter); ok && err == nil {
			err = typing.Typing(ctx, client, request.Conversation, request.Active)
		} else if err == nil {
			err = errors.New("channel.typing is not implemented")
		}
	case "channel.ask":
		var request AskRequest
		err = json.Unmarshal(invocation.Payload, &request)
		if ask, ok := adapter.(AskAdapter); ok && err == nil {
			err = ask.Ask(ctx, client, request)
		} else if err == nil {
			err = errors.New("channel.ask is not implemented")
		}
	case "command.run":
		var request struct {
			Command string `json:"command"`
			Args    string `json:"args"`
		}
		err = json.Unmarshal(invocation.Payload, &request)
		if command, ok := adapter.(CommandAdapter); ok && err == nil {
			answer, err = command.Command(ctx, client, CommandRequest{Channel: client.channel.Name, Message: CommandMessage{Name: request.Command, Arguments: request.Args}})
		} else if err == nil {
			err = errors.New("command.run is not implemented")
		}
	case "channel.step":
		var request StepRequest
		err = json.Unmarshal(invocation.Payload, &request)
		if step, ok := adapter.(StepAdapter); ok && err == nil {
			answer, err = step.Step(ctx, client, request)
		} else if err == nil {
			err = errors.New("channel.step is not implemented")
		}
	case "channel.ask_cancel":
		var request struct {
			Channel string `json:"channel"`
			AskID   string `json:"ask_id"`
		}
		err = json.Unmarshal(invocation.Payload, &request)
		if cancel, ok := adapter.(AskCancelAdapter); ok && err == nil {
			err = cancel.AskCancel(ctx, client, request.Channel, request.AskID)
		}
	case "http.request":
		var request WebhookRequest
		err = json.Unmarshal(invocation.Payload, &request)
		if webhook, ok := adapter.(WebhookAdapter); ok && err == nil {
			answer, err = webhook.Webhook(ctx, client, request)
		} else if err == nil {
			err = errors.New("webhooks are not implemented")
		}
	default:
		err = errors.New("unknown operation " + invocation.Operation)
	}
	if err != nil {
		return fail(err)
	}
	if invocation.Operation == "channel.serve" || invocation.Operation == "channel.edit" || invocation.Operation == "channel.typing" || invocation.Operation == "channel.ask" {
		answer = map[string]any{"ok": true}
	}
	if answer == nil {
		answer = map[string]any{"ok": true}
	}
	data, marshalErr := json.Marshal(answer)
	if marshalErr != nil {
		return fail(marshalErr)
	}
	if invocation.Operation == "channel.health" || invocation.Operation == "channel.serve" || invocation.Operation == "http.request" {
		return data
	}
	var envelope map[string]any
	if json.Unmarshal(data, &envelope) != nil {
		envelope = map[string]any{}
	}
	envelope["ok"] = true
	return mustJSON(envelope)
}

func fail(err any) []byte {
	failure := &Failure{Code: "backend_failed", Message: fmt.Sprint(err)}
	if err, ok := err.(error); ok {
		failure.Message = err.Error()
		var typed *Failure
		if errors.As(err, &typed) {
			failure = typed
		}
	}
	return mustJSON(map[string]any{"ok": false, "error": failure})
}

func mustJSON(value any) []byte {
	data, err := json.Marshal(value)
	if err != nil {
		return []byte(`{"ok":false,"error":{"code":"json","message":"cannot encode response"}}`)
	}
	return data
}
