package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/EvilFreelancer/coddy-agent/sdk/messenger"
)

type expressAdapter struct {
	botID string
	base  string
	token string
}

func (a *expressAdapter) init(client *messenger.Client) {
	if a.base == "" {
		a.base = strings.TrimRight(client.Setting("base_url"), "/")
		a.botID = client.Setting("bot_id")
		_ = client.KVGet(context.Background(), "express-token", &a.token)
	}
}

func (a *expressAdapter) Serve(ctx context.Context, client *messenger.Client) error {
	a.init(client)
	for {
		cancelled, err := client.Sleep(ctx, 30000)
		if err != nil || cancelled {
			return err
		}
	}
}

type expressCallback struct {
	SyncID      string `json:"sync_id"`
	BotID       string `json:"bot_id"`
	GroupChatID string `json:"group_chat_id"`
	ChatType    string `json:"chat_type"`
	Command     string `json:"command"`
	Body        string `json:"body"`
	From        struct {
		UserHUID string `json:"user_huid"`
		Username string `json:"username"`
		IsAdmin  bool   `json:"is_admin"`
	} `json:"from"`
	Attachments []struct {
		Type     string `json:"type"`
		FileName string `json:"file_name"`
		Data     string `json:"data"`
		URL      string `json:"url"`
		MIME     string `json:"mime_type"`
	} `json:"attachments"`
	ReplyTo *struct {
		Body        string `json:"body"`
		Attachments []struct {
			Type     string `json:"type"`
			FileName string `json:"file_name"`
			Data     string `json:"data"`
			URL      string `json:"url"`
			MIME     string `json:"mime_type"`
		} `json:"attachments"`
	} `json:"reply_to"`
}

func (a *expressAdapter) Webhook(ctx context.Context, client *messenger.Client, request messenger.WebhookRequest) (messenger.WebhookResponse, error) {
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
	var callback expressCallback
	if err := json.Unmarshal(body, &callback); err != nil {
		return messenger.WebhookResponse{Status: 400, Data: json.RawMessage(`{"status":"error"}`)}, nil
	}
	peer := messenger.Peer{
		ChatID: callback.GroupChatID, UserID: callback.From.UserHUID, TargetID: callback.GroupChatID,
		Display: callback.From.Username, IsGroup: callback.ChatType == "group_chat", IsAdmin: callback.From.IsAdmin,
	}
	if strings.TrimSpace(callback.Body) == "/stop" {
		if err := client.Stop(ctx, peer); err != nil {
			return messenger.WebhookResponse{}, err
		}
		return messenger.WebhookResponse{Data: json.RawMessage(`{"status":"ok"}`)}, nil
	}
	delivery := messenger.Delivery{
		Peer: peer, Async: true,
		Message: messenger.IncomingMessage{Key: callback.SyncID, Text: callback.Body},
	}
	for _, attachment := range callback.Attachments {
		if downloaded, err := a.download(ctx, client, attachment.Type, attachment.FileName, attachment.Data, attachment.URL, attachment.MIME); err == nil {
			delivery.Message.Attachments = append(delivery.Message.Attachments, downloaded)
		}
	}
	if callback.ReplyTo != nil {
		delivery.Message.ReplyTo = &messenger.MessageRef{Text: callback.ReplyTo.Body}
		for _, attachment := range callback.ReplyTo.Attachments {
			if downloaded, err := a.download(ctx, client, attachment.Type, attachment.FileName, attachment.Data, attachment.URL, attachment.MIME); err == nil {
				delivery.Message.ReplyTo.Attachments = append(delivery.Message.ReplyTo.Attachments, downloaded)
			}
		}
	}
	if _, err := client.Deliver(ctx, delivery); err != nil {
		return messenger.WebhookResponse{}, err
	}
	return messenger.WebhookResponse{Data: json.RawMessage(`{"status":"ok"}`)}, nil
}

func (a *expressAdapter) download(ctx context.Context, client *messenger.Client, kind, name, data, address, mime string) (messenger.Attachment, error) {
	if kind == "" {
		kind = "document"
	}
	if data != "" {
		_, encoded, found := strings.Cut(data, ",")
		if !found {
			return messenger.Attachment{}, errors.New("attachment is not a data URI")
		}
		decoded, err := base64.StdEncoding.DecodeString(encoded)
		if err != nil {
			return messenger.Attachment{}, err
		}
		handle, err := client.CreateBlob(ctx, name, mime, decoded)
		return messenger.Attachment{Kind: kind, Name: name, MIME: mime, Handle: handle, Size: int64(len(decoded))}, err
	}
	if address == "" {
		return messenger.Attachment{}, errors.New("attachment has no body or URL")
	}
	response, err := client.Fetch(ctx, messenger.FetchRequest{URL: address, ResponseBody: "handle", TimeoutMS: 120000})
	if err != nil || response.Status != 200 {
		client.ReleaseBlob(ctx, response.Handle)
		return messenger.Attachment{}, fmt.Errorf("attachment download failed")
	}
	return messenger.Attachment{Kind: kind, Name: name, MIME: mime, Handle: response.Handle, Size: response.Size}, nil
}

func (a *expressAdapter) auth(ctx context.Context, client *messenger.Client) (map[string]string, error) {
	if a.token == "" {
		signature, err := client.HMAC(ctx, "EXPRESS_SECRET_KEY", []byte(a.botID), "hex_upper")
		if err != nil {
			return nil, err
		}
		var response struct {
			Status string `json:"status"`
			Result string `json:"result"`
		}
		address := fmt.Sprintf("%s/api/v2/botx/bots/%s/token?signature=%s", a.base, a.botID, signature)
		if err := client.JSON(ctx, "GET", address, nil, nil, &response); err != nil {
			return nil, err
		}
		if response.Status != "ok" || response.Result == "" {
			return nil, errors.New("BotX token request failed")
		}
		a.token = response.Result
		if err := client.KVPut(ctx, "express-token", a.token); err != nil {
			return nil, err
		}
	}
	return map[string]string{"Authorization": "Bearer " + a.token}, nil
}

func (a *expressAdapter) Send(ctx context.Context, client *messenger.Client, request messenger.SendRequest) (messenger.SendResponse, error) {
	a.init(client)
	headers, err := a.auth(ctx, client)
	if err != nil {
		return messenger.SendResponse{}, err
	}
	body := map[string]any{
		"group_chat_id": expressTarget(request.Peer, request.Conversation),
		"notification":  map[string]any{"status": "ok", "body": request.Text},
	}
	var response struct {
		Status string `json:"status"`
		Result struct {
			SyncID string `json:"sync_id"`
		} `json:"result"`
	}
	err = client.JSON(ctx, "POST", a.base+"/api/v4/botx/notifications/direct", headers, body, &response)
	if err != nil {
		a.token = ""
		return messenger.SendResponse{}, err
	}
	return messenger.SendResponse{MessageKey: response.Result.SyncID}, nil
}

func expressTarget(peer messenger.Peer, conversation string) string {
	if peer.TargetID != "" {
		return peer.TargetID
	}
	if peer.ChatID != "" {
		return peer.ChatID
	}
	if peer.UserID != "" {
		return peer.UserID
	}
	return strings.TrimPrefix(strings.TrimPrefix(conversation, "chat:"), "user:")
}

func (a *expressAdapter) SendFile(ctx context.Context, client *messenger.Client, request messenger.FileRequest) (messenger.SendResponse, error) {
	a.init(client)
	if request.MIME == "" {
		request.MIME = "application/octet-stream"
	}
	headers, err := a.auth(ctx, client)
	if err != nil {
		return messenger.SendResponse{}, err
	}
	template, _ := json.Marshal(map[string]any{
		"group_chat_id": expressTarget(request.Peer, request.Conversation),
		"file":          map[string]any{"file_name": request.Name, "data": "data:" + request.MIME + ";base64,${BLOB_BASE64}"},
	})
	response, err := client.Fetch(ctx, messenger.FetchRequest{
		URL: a.base + "/api/v4/botx/notifications/direct", Method: "POST", Headers: headers,
		JSONBlob: &messenger.JSONBlob{Template: string(template), Handle: request.Handle}, TimeoutMS: 120000,
	})
	if err != nil {
		return messenger.SendResponse{}, err
	}
	var result struct {
		Status string `json:"status"`
		Result struct {
			SyncID string `json:"sync_id"`
		} `json:"result"`
	}
	if response.Base64 != "" {
		data, err := base64.StdEncoding.DecodeString(response.Base64)
		if err != nil {
			return messenger.SendResponse{}, err
		}
		if err := json.Unmarshal(data, &result); err != nil {
			return messenger.SendResponse{}, err
		}
	}
	if response.Status < 200 || response.Status >= 300 || result.Status != "ok" {
		return messenger.SendResponse{}, fmt.Errorf("BotX file send returned HTTP %d", response.Status)
	}
	return messenger.SendResponse{MessageKey: result.Result.SyncID}, nil
}
