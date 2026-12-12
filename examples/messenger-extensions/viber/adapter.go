package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/EvilFreelancer/coddy-agent/sdk/messenger"
)

type viberAdapter struct{}

func (a *viberAdapter) Serve(ctx context.Context, client *messenger.Client) error {
	for {
		cancelled, err := client.Sleep(ctx, 30000)
		if err != nil || cancelled {
			return err
		}
	}
}

type viberCallback struct {
	Event   string       `json:"event"`
	Token   int64        `json:"message_token"`
	Sender  viberUser    `json:"sender"`
	User    viberUser    `json:"user"`
	Message viberMessage `json:"message"`
}

type viberUser struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Avatar string `json:"avatar"`
}

type viberMessage struct {
	Type     string        `json:"type"`
	Text     string        `json:"text"`
	Media    string        `json:"media"`
	FileName string        `json:"file_name"`
	FileSize int64         `json:"file_size"`
	MIME     string        `json:"mime_type"`
	ReplyTo  *viberMessage `json:"reply_to_message"`
}

func (a *viberAdapter) Webhook(ctx context.Context, client *messenger.Client, request messenger.WebhookRequest) (messenger.WebhookResponse, error) {
	var body []byte
	var err error
	if request.BodyHandle != "" {
		body, err = client.ReadBlob(ctx, request.BodyHandle, 0)
	} else {
		body, err = base64.StdEncoding.DecodeString(request.Base64)
	}
	if err != nil {
		return messenger.WebhookResponse{}, err
	}
	var callback viberCallback
	if err := json.Unmarshal(body, &callback); err != nil {
		return messenger.WebhookResponse{Status: 400, Data: json.RawMessage(`{"error":"invalid JSON"}`)}, nil
	}
	if callback.Event != "message" {
		return messenger.WebhookResponse{Data: json.RawMessage(`{"status":0}`)}, nil
	}
	user := callback.Sender
	if user.ID == "" {
		user = callback.User
	}
	peer := messenger.Peer{ChatID: user.ID, UserID: user.ID, TargetID: user.ID, Display: user.Name}
	if strings.TrimSpace(callback.Message.Text) == "/stop" {
		if err := client.Stop(ctx, peer); err != nil {
			return messenger.WebhookResponse{}, err
		}
		return messenger.WebhookResponse{Data: json.RawMessage(`{"status":0}`)}, nil
	}
	delivery := messenger.Delivery{
		Peer: peer, Async: true,
		Message: messenger.IncomingMessage{Key: fmt.Sprint(callback.Token), Text: callback.Message.Text},
	}
	delivery.Message.Attachments = a.download(ctx, client, callback.Message)
	if callback.Message.ReplyTo != nil {
		delivery.Message.ReplyTo = &messenger.MessageRef{Text: callback.Message.ReplyTo.Text, Attachments: a.download(ctx, client, *callback.Message.ReplyTo)}
	}
	if _, err := client.Deliver(ctx, delivery); err != nil {
		return messenger.WebhookResponse{}, err
	}
	return messenger.WebhookResponse{Data: json.RawMessage(`{"status":0}`)}, nil
}

func (a *viberAdapter) download(ctx context.Context, client *messenger.Client, message viberMessage) []messenger.Attachment {
	if message.Media == "" || message.Type == "text" || message.Type == "url" {
		return nil
	}
	response, err := client.Fetch(ctx, messenger.FetchRequest{URL: message.Media, ResponseBody: "handle", TimeoutMS: 120000})
	if err != nil || response.Status != 200 {
		client.ReleaseBlob(ctx, response.Handle)
		return nil
	}
	kind := "document"
	switch message.Type {
	case "picture":
		kind = "image"
	case "video":
		kind = "video"
	}
	name := message.FileName
	if name == "" {
		name = "file.bin"
	}
	mime := message.MIME
	if values := response.Headers["Content-Type"]; len(values) > 0 {
		mime = strings.Split(values[0], ";")[0]
	}
	return []messenger.Attachment{{Kind: kind, Name: name, MIME: mime, Handle: response.Handle, Size: response.Size}}
}

func (a *viberAdapter) Send(ctx context.Context, client *messenger.Client, request messenger.SendRequest) (messenger.SendResponse, error) {
	body := map[string]any{"receiver": request.Peer.UserID, "type": "text", "text": request.Text}
	response, err := a.send(ctx, client, body)
	return messenger.SendResponse{MessageKey: fmt.Sprint(response.Token)}, err
}

func (a *viberAdapter) SendFile(ctx context.Context, client *messenger.Client, request messenger.FileRequest) (messenger.SendResponse, error) {
	media, err := client.PublishBlob(ctx, request.Handle, 600000)
	if err != nil {
		return messenger.SendResponse{}, err
	}
	kind := request.Kind
	if kind == "" || kind == "document" {
		kind = "file"
	}
	if kind == "image" {
		kind = "picture"
	}
	body := map[string]any{
		"receiver": request.Peer.UserID, "type": kind, "media": media,
		"file_name": request.Name, "size": request.Size, "text": request.Caption,
	}
	response, err := a.send(ctx, client, body)
	return messenger.SendResponse{MessageKey: fmt.Sprint(response.Token)}, err
}

type viberSendResult struct {
	Status int   `json:"status"`
	Token  int64 `json:"message_token"`
}

func (a *viberAdapter) send(ctx context.Context, client *messenger.Client, body map[string]any) (viberSendResult, error) {
	body["min_api_version"] = 1
	var response viberSendResult
	err := client.JSON(ctx, "POST", "https://chatapi.viber.com/pa/send_message", map[string]string{ //nolint:gosec // G101: named secret reference, not a credential value.
		"X-Viber-Auth-Token": "${VIBER_AUTH_TOKEN}",
	}, body, &response)
	if err != nil {
		return response, err
	}
	if response.Status != 0 {
		return response, fmt.Errorf("viber send returned status %d", response.Status)
	}
	return response, nil
}
