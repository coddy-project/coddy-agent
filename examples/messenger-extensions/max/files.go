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

func (a *maxAdapter) downloadAll(ctx context.Context, client *messenger.Client, attachments []maxAttachment, text *string) []messenger.Attachment {
	out := make([]messenger.Attachment, 0, len(attachments))
	for _, attachment := range attachments {
		downloaded, err := a.download(ctx, client, attachment)
		if err != nil {
			name := attachment.Filename
			if name == "" {
				name = attachment.Type
			}
			*text += "\n\nФайл «" + name + "» не скачан: " + err.Error()
			continue
		}
		out = append(out, downloaded)
	}
	return out
}

func (a *maxAdapter) download(ctx context.Context, client *messenger.Client, attachment maxAttachment) (messenger.Attachment, error) {
	if attachment.Type != "image" && attachment.Type != "video" && attachment.Type != "audio" && attachment.Type != "file" {
		return messenger.Attachment{}, errors.New("неподдерживаемый тип вложения")
	}
	address := attachment.Payload.URL
	if attachment.Type == "video" && attachment.Payload.Token != "" {
		var details struct {
			URLs struct {
				MP41080 string `json:"mp4_1080"`
				MP4720  string `json:"mp4_720"`
				MP4480  string `json:"mp4_480"`
				MP4360  string `json:"mp4_360"`
				MP4240  string `json:"mp4_240"`
				MP4144  string `json:"mp4_144"`
			} `json:"urls"`
		}
		if err := client.JSON(ctx, "GET", a.base+"/videos/"+url.PathEscape(attachment.Payload.Token), maxAuth(), nil, &details); err == nil {
			for _, candidate := range []string{details.URLs.MP41080, details.URLs.MP4720, details.URLs.MP4480, details.URLs.MP4360, details.URLs.MP4240, details.URLs.MP4144} {
				if candidate != "" {
					address = candidate
					break
				}
			}
		}
	}
	if address == "" {
		return messenger.Attachment{}, errors.New("платформа не дала ссылку")
	}
	response, err := client.Fetch(ctx, messenger.FetchRequest{URL: address, ResponseBody: "handle", TimeoutMS: 600000})
	if err != nil {
		return messenger.Attachment{}, err
	}
	if response.Status != 200 {
		client.ReleaseBlob(ctx, response.Handle)
		return messenger.Attachment{}, fmt.Errorf("HTTP %d", response.Status)
	}
	kind := attachment.Type
	if kind == "file" {
		kind = "document"
	}
	name := attachment.Filename
	if name == "" && attachment.Type == "image" {
		name = "photo_" + strconv.FormatInt(attachment.Payload.PhotoID, 10)
	}
	if name == "" {
		name = "file"
	}
	mime := ""
	if values := response.Headers["Content-Type"]; len(values) > 0 {
		mime = strings.Split(values[0], ";")[0]
	}
	return messenger.Attachment{Kind: kind, Name: name, MIME: mime, Handle: response.Handle, Size: response.Size}, nil
}

func (a *maxAdapter) SendFile(ctx context.Context, client *messenger.Client, request messenger.FileRequest) (messenger.SendResponse, error) {
	a.init(client)
	tokenKey := "max-upload:" + request.Key
	var token string
	if err := client.KVGet(ctx, tokenKey, &token); err != nil {
		return messenger.SendResponse{}, err
	}
	if token == "" {
		var slot struct {
			URL   string `json:"url"`
			Token string `json:"token"`
		}
		if err := client.JSON(ctx, "POST", a.base+"/uploads?type=file", maxAuth(), nil, &slot); err != nil {
			return messenger.SendResponse{}, err
		}
		if slot.URL == "" {
			return messenger.SendResponse{}, errors.New("MAX upload returned no address")
		}
		token = slot.Token
		if token == "" {
			mime := request.MIME
			if mime == "" {
				mime = "application/octet-stream"
			}
			response, err := client.Fetch(ctx, messenger.FetchRequest{
				URL: slot.URL, Method: "POST", TimeoutMS: 300000,
				Multipart: []messenger.FetchPart{{Name: "data", Handle: request.Handle, Filename: request.Name, MIME: mime}},
			})
			if err != nil {
				return messenger.SendResponse{}, err
			}
			if response.Status < 200 || response.Status >= 300 {
				return messenger.SendResponse{}, fmt.Errorf("MAX upload returned HTTP %d", response.Status)
			}
			var stored struct {
				Token  string `json:"token"`
				Photos map[string]struct {
					Token string `json:"token"`
				} `json:"photos"`
			}
			data, err := base64.StdEncoding.DecodeString(response.Base64)
			if err != nil {
				return messenger.SendResponse{}, err
			}
			if err := json.Unmarshal(data, &stored); err != nil {
				return messenger.SendResponse{}, err
			}
			token = stored.Token
			for _, photo := range stored.Photos {
				if token == "" {
					token = photo.Token
				}
			}
		}
		if token == "" {
			return messenger.SendResponse{}, errors.New("MAX upload returned no token")
		}
		if err := client.KVPut(ctx, tokenKey, token); err != nil {
			return messenger.SendResponse{}, err
		}
	}
	body := map[string]any{
		"text":        request.Caption,
		"attachments": []any{map[string]any{"type": "file", "payload": map[string]any{"token": token}}},
	}
	response, err := a.sendMessage(ctx, client, request.Peer, request.Conversation, body)
	if err != nil {
		var failure *messenger.Failure
		if strings.Contains(err.Error(), "attachment.not.ready") {
			return messenger.SendResponse{}, &messenger.Failure{Code: "attachment.not.ready", Message: err.Error(), Transient: true, Replayable: true, RetryAfterMS: 3000}
		}
		if errors.As(err, &failure) && failure.Transient {
			copy := *failure
			copy.Replayable = true
			return messenger.SendResponse{}, &copy
		}
		return messenger.SendResponse{}, err
	}
	if err := client.KVPut(ctx, tokenKey, ""); err != nil {
		return messenger.SendResponse{}, err
	}
	return response, nil
}
