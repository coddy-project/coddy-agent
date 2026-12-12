package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"

	"github.com/EvilFreelancer/coddy-agent/sdk/messenger"
)

type yandexAdapter struct{ offset int64 }

func (a *yandexAdapter) base(client *messenger.Client) string {
	if base := strings.TrimRight(client.Setting("base_url"), "/"); base != "" {
		return base
	}
	return "https://botapi.messenger.yandex.net"
}

func (a *yandexAdapter) headers() map[string]string {
	return map[string]string{"Authorization": "OAuth ${YANDEX_OAUTH_TOKEN}"}
}

func (a *yandexAdapter) Serve(ctx context.Context, client *messenger.Client) error {
	if err := client.KVGet(ctx, "yandex-offset", &a.offset); err != nil {
		return err
	}
	for {
		var response yandexUpdates
		address := fmt.Sprintf("%s/bot/v1/messages/getUpdates/?limit=100&offset=%d&timeout=25", a.base(client), a.offset)
		err := client.JSON(ctx, "GET", address, a.headers(), nil, &response)
		if err != nil {
			cancelled, sleepErr := client.Sleep(ctx, 1000)
			if sleepErr != nil || cancelled {
				return errors.Join(err, sleepErr)
			}
			continue
		}
		for _, update := range response.Updates {
			if err := a.deliver(ctx, client, update); err != nil {
				return err
			}
			if update.ID >= a.offset {
				a.offset = update.ID + 1
				if err := client.KVPut(ctx, "yandex-offset", a.offset); err != nil {
					return err
				}
			}
		}
	}
}

type yandexUpdates struct {
	OK      bool           `json:"ok"`
	Updates []yandexUpdate `json:"updates"`
}

type yandexUpdate struct {
	ID        int64          `json:"update_id"`
	MessageID int64          `json:"message_id"`
	Text      string         `json:"text"`
	Chat      yandexChat     `json:"chat"`
	From      yandexUser     `json:"from"`
	File      *yandexFile    `json:"file"`
	Images    [][]yandexFile `json:"images"`
	Reply     *yandexUpdate  `json:"reply_message"`
}

type yandexChat struct {
	ID   string `json:"id"`
	Type string `json:"type"`
}

type yandexUser struct {
	ID          string `json:"id"`
	DisplayName string `json:"display_name"`
	Login       string `json:"login"`
	Robot       bool   `json:"robot"`
}

type yandexFile struct {
	ID     string `json:"id"`
	FileID string `json:"file_id"`
	Name   string `json:"name"`
	Size   int64  `json:"size"`
	MIME   string `json:"mime_type"`
}

func (a *yandexAdapter) deliver(ctx context.Context, client *messenger.Client, update yandexUpdate) error {
	if update.From.Robot {
		return nil
	}
	peer := messenger.Peer{
		ChatID: update.Chat.ID, UserID: update.From.ID, TargetID: update.Chat.ID,
		Display: update.From.DisplayName, IsGroup: update.Chat.Type != "private",
	}
	if strings.TrimSpace(update.Text) == "/stop" {
		return client.Stop(ctx, peer)
	}
	delivery := messenger.Delivery{
		Peer: peer, Async: true,
		Message: messenger.IncomingMessage{Key: strconv.FormatInt(update.ID, 10), Text: update.Text},
	}
	if update.Reply != nil {
		delivery.Message.ReplyTo = &messenger.MessageRef{
			Key: strconv.FormatInt(update.Reply.MessageID, 10), Text: update.Reply.Text,
			Attachments: a.downloadAll(ctx, client, *update.Reply),
		}
	}
	delivery.Message.Attachments = a.downloadAll(ctx, client, update)
	_, err := client.Deliver(ctx, delivery)
	return err
}

func (a *yandexAdapter) downloadAll(ctx context.Context, client *messenger.Client, update yandexUpdate) []messenger.Attachment {
	var attachments []messenger.Attachment
	if update.File != nil {
		if attachment, err := a.download(ctx, client, *update.File, "document"); err == nil {
			attachments = append(attachments, attachment)
		}
	}
	for _, versions := range update.Images {
		if len(versions) == 0 {
			continue
		}
		file := versions[len(versions)-1]
		file.Name = strings.TrimSpace(file.Name)
		if file.Name == "" {
			file.Name = "image.jpg"
		}
		if attachment, err := a.download(ctx, client, file, "image"); err == nil {
			attachments = append(attachments, attachment)
		}
	}
	return attachments
}

func (a *yandexAdapter) download(ctx context.Context, client *messenger.Client, file yandexFile, kind string) (messenger.Attachment, error) {
	id := file.ID
	if id == "" {
		id = file.FileID
	}
	name := file.Name
	if name == "" {
		name = "file.bin"
	}
	response, err := client.Fetch(ctx, messenger.FetchRequest{
		URL:     a.base(client) + "/bot/v1/messages/getFile?file_id=" + url.QueryEscape(id),
		Headers: a.headers(), ResponseBody: "handle", TimeoutMS: 120000,
	})
	if err != nil {
		return messenger.Attachment{}, err
	}
	if response.Status != 200 {
		client.ReleaseBlob(ctx, response.Handle)
		return messenger.Attachment{}, fmt.Errorf("getFile returned HTTP %d", response.Status)
	}
	mime := file.MIME
	if values := response.Headers["Content-Type"]; len(values) > 0 {
		mime = strings.Split(values[0], ";")[0]
	}
	return messenger.Attachment{Kind: kind, Name: name, MIME: mime, Handle: response.Handle, Size: response.Size}, nil
}

func yandexTarget(peer messenger.Peer, conversation string) map[string]string {
	if peer.TargetID != "" {
		return map[string]string{"chat_id": peer.TargetID}
	}
	if peer.IsGroup {
		return map[string]string{"chat_id": peer.ChatID}
	}
	if peer.UserID != "" {
		return map[string]string{"user_id": peer.UserID}
	}
	return map[string]string{"chat_id": strings.TrimPrefix(conversation, "chat:")}
}

func (a *yandexAdapter) Send(ctx context.Context, client *messenger.Client, request messenger.SendRequest) (messenger.SendResponse, error) {
	body := map[string]any{"text": request.Text, "payload_id": request.Key}
	for key, value := range yandexTarget(request.Peer, request.Conversation) {
		body[key] = value
	}
	if request.ReplyTo != "" {
		if id, err := strconv.ParseInt(request.ReplyTo, 10, 64); err == nil {
			body["reply_message_id"] = id
		}
	}
	var response struct {
		MessageID int64 `json:"message_id"`
	}
	err := client.JSON(ctx, "POST", a.base(client)+"/bot/v1/messages/sendText/", a.headers(), body, &response)
	return messenger.SendResponse{MessageKey: strconv.FormatInt(response.MessageID, 10)}, err
}

func (a *yandexAdapter) SendFile(ctx context.Context, client *messenger.Client, request messenger.FileRequest) (messenger.SendResponse, error) {
	parts := []messenger.FetchPart{{Name: "document", Handle: request.Handle, Filename: request.Name, MIME: request.MIME}}
	for key, value := range yandexTarget(request.Peer, request.Conversation) {
		parts = append(parts, messenger.FetchPart{Name: key, Value: value})
	}
	response, err := client.Fetch(ctx, messenger.FetchRequest{
		URL: a.base(client) + "/bot/v1/messages/sendFile/", Method: "POST", Headers: a.headers(), Multipart: parts, TimeoutMS: 120000,
	})
	if err != nil {
		return messenger.SendResponse{}, err
	}
	var result struct {
		MessageID int64 `json:"message_id"`
	}
	if response.Base64 != "" {
		if err := jsonUnmarshalBase64(response.Base64, &result); err != nil {
			return messenger.SendResponse{}, err
		}
	}
	if response.Status < 200 || response.Status >= 300 {
		return messenger.SendResponse{}, fmt.Errorf("sendFile returned HTTP %d", response.Status)
	}
	return messenger.SendResponse{MessageKey: strconv.FormatInt(result.MessageID, 10)}, nil
}

func (a *yandexAdapter) Typing(ctx context.Context, client *messenger.Client, conversation string, active bool) error {
	if !active {
		return nil
	}
	body := yandexTarget(messenger.Peer{}, conversation)
	return client.JSON(ctx, "POST", a.base(client)+"/bot/v1/messages/sendTyping/", a.headers(), body, nil)
}

func jsonUnmarshalBase64(encoded string, target any) error {
	data, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return err
	}
	return json.Unmarshal(data, target)
}
