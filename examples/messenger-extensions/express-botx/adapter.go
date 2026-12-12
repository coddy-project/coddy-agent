package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/EvilFreelancer/coddy-agent/sdk/messenger"
)

type expressBotxAdapter struct{ expressAdapter }

func (a *expressBotxAdapter) serviceURL(client *messenger.Client) string {
	return strings.TrimRight(client.Setting("service_url"), "/")
}

func (a *expressBotxAdapter) headers() map[string]string {
	return map[string]string{"Authorization": "Bearer ${EXPRESS_BOTX_API_KEY}"}
}

func (a *expressBotxAdapter) Health(ctx context.Context, client *messenger.Client) error {
	return client.JSON(ctx, "GET", a.serviceURL(client)+"/healthz", a.headers(), nil, nil)
}

func (a *expressBotxAdapter) Send(ctx context.Context, client *messenger.Client, request messenger.SendRequest) (messenger.SendResponse, error) {
	body := map[string]any{"chat_id": expressTarget(request.Peer, request.Conversation), "message": request.Text}
	var response struct {
		Results []struct {
			SyncID string `json:"sync_id"`
		} `json:"results"`
		Errors []any `json:"errors"`
	}
	err := client.JSON(ctx, "POST", a.serviceURL(client)+"/api/v1/send", a.headers(), body, &response)
	if err == nil && len(response.Results) == 0 {
		err = fmt.Errorf("express-botx returned no accepted messages: %v", response.Errors)
	}
	if err != nil {
		return messenger.SendResponse{}, err
	}
	return messenger.SendResponse{MessageKey: response.Results[0].SyncID}, nil
}

func (a *expressBotxAdapter) SendFile(ctx context.Context, client *messenger.Client, request messenger.FileRequest) (messenger.SendResponse, error) {
	template, _ := json.Marshal(map[string]any{
		"chat_id": expressTarget(request.Peer, request.Conversation), "message": request.Caption,
		"file": map[string]any{"name": request.Name, "data": "${BLOB_BASE64}"},
	})
	response, err := client.Fetch(ctx, messenger.FetchRequest{
		URL: a.serviceURL(client) + "/api/v1/send", Method: "POST", Headers: a.headers(),
		JSONBlob: &messenger.JSONBlob{Template: string(template), Handle: request.Handle}, TimeoutMS: 120000,
	})
	if err != nil {
		return messenger.SendResponse{}, err
	}
	var result struct {
		Results []struct {
			SyncID string `json:"sync_id"`
		} `json:"results"`
		Errors []any `json:"errors"`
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
	if response.Status < 200 || response.Status >= 300 || len(result.Results) == 0 {
		return messenger.SendResponse{}, fmt.Errorf("express-botx file send failed: %v", result.Errors)
	}
	return messenger.SendResponse{MessageKey: result.Results[0].SyncID}, nil
}
