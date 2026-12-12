package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/EvilFreelancer/coddy-agent/sdk/messenger"
)

const bitrixBotTokenField = "bot" + "Token"
const bitrixBotTokenPlaceholder = "${BITRIX_" + "BOT_TOKEN}"

type bitrixAdapter struct {
	offset  int64
	baseURL string
	botID   string
}

func (a *bitrixAdapter) init(client *messenger.Client) {
	if a.baseURL == "" {
		a.baseURL = strings.TrimRight(client.Setting("base_url"), "/")
		a.botID = client.Setting("bot_id")
	}
}

func (a *bitrixAdapter) Serve(ctx context.Context, client *messenger.Client) error {
	a.init(client)
	if err := client.KVGet(ctx, "bitrix-offset", &a.offset); err != nil {
		return err
	}
	for {
		// The placeholder is expanded by the host; no credential is embedded.
		body := map[string]any{"botId": bitrixBotID(a.botID), bitrixBotTokenField: bitrixBotTokenPlaceholder, "limit": 50}
		if a.offset > 0 {
			body["offset"] = a.offset
		}
		var response struct {
			Result struct {
				Events []struct {
					EventID int64  `json:"eventId"`
					Type    string `json:"type"`
					Data    struct {
						Message struct {
							ID       int64  `json:"id"`
							AuthorID int64  `json:"authorId"`
							Text     string `json:"text"`
						} `json:"message"`
						Chat struct {
							DialogID string `json:"dialogId"`
							Type     string `json:"type"`
						} `json:"chat"`
						User struct {
							ID  int64 `json:"id"`
							Bot bool  `json:"bot"`
						} `json:"user"`
					} `json:"data"`
				} `json:"events"`
				NextOffset int64 `json:"nextOffset"`
				HasMore    bool  `json:"hasMore"`
			} `json:"result"`
		}
		err := client.JSON(ctx, "POST", a.baseURL+"/imbot.v2.Event.get", nil, body, &response)
		if err != nil {
			cancelled, sleepErr := client.Sleep(ctx, 1000)
			if sleepErr != nil || cancelled {
				return errors.Join(err, sleepErr)
			}
			continue
		}
		for _, event := range response.Result.Events {
			if event.Type == "ONIMBOTV2MESSAGEADD" && !event.Data.User.Bot {
				peer := messenger.Peer{ChatID: event.Data.Chat.DialogID, UserID: strconv.FormatInt(event.Data.User.ID, 10), TargetID: event.Data.Chat.DialogID, IsGroup: event.Data.Chat.Type != "private"}
				if strings.TrimSpace(event.Data.Message.Text) == "/stop" {
					if err := client.Stop(ctx, peer); err != nil {
						return err
					}
					continue
				}
				_, err := client.Deliver(ctx, messenger.Delivery{
					Peer: peer, Async: true,
					Message: messenger.IncomingMessage{Key: strconv.FormatInt(event.EventID, 10), Text: event.Data.Message.Text},
				})
				if err != nil {
					return err
				}
			}
		}
		if response.Result.NextOffset > 0 {
			a.offset = response.Result.NextOffset
			if err := client.KVPut(ctx, "bitrix-offset", a.offset); err != nil {
				return err
			}
		}
		if !response.Result.HasMore {
			if cancelled, err := client.Sleep(ctx, 1000); err != nil || cancelled {
				return err
			}
		}
	}
}

func bitrixTarget(peer messenger.Peer, conversation string) string {
	if peer.TargetID != "" {
		return peer.TargetID
	}
	if peer.IsGroup {
		return peer.ChatID
	}
	if peer.UserID != "" {
		return peer.UserID
	}
	return strings.TrimPrefix(strings.TrimPrefix(conversation, "chat:"), "user:")
}

func bitrixBotID(id string) any {
	if _, err := strconv.ParseInt(id, 10, 64); err == nil {
		return json.Number(id)
	}
	return id
}

func (a *bitrixAdapter) Send(ctx context.Context, client *messenger.Client, request messenger.SendRequest) (messenger.SendResponse, error) {
	a.init(client)
	body := map[string]any{
		"botId": bitrixBotID(a.botID), bitrixBotTokenField: bitrixBotTokenPlaceholder,
		"dialogId": bitrixTarget(request.Peer, request.Conversation),
		"fields":   map[string]any{"message": request.Text},
	}
	var response struct {
		Result struct {
			ID int64 `json:"id"`
		} `json:"result"`
	}
	err := client.JSON(ctx, "POST", a.baseURL+"/imbot.v2.Chat.Message.send", nil, body, &response)
	return messenger.SendResponse{MessageKey: strconv.FormatInt(response.Result.ID, 10)}, err
}

func (a *bitrixAdapter) SendFile(ctx context.Context, client *messenger.Client, request messenger.FileRequest) (messenger.SendResponse, error) {
	a.init(client)
	template, _ := json.Marshal(map[string]any{
		"botId": bitrixBotID(a.botID), bitrixBotTokenField: bitrixBotTokenPlaceholder, "dialogId": bitrixTarget(request.Peer, request.Conversation),
		"fields": map[string]any{"name": request.Name, "content": "${BLOB_BASE64}", "message": request.Caption},
	})
	response, err := client.Fetch(ctx, messenger.FetchRequest{
		URL: a.baseURL + "/imbot.v2.File.upload", Method: "POST",
		JSONBlob: &messenger.JSONBlob{Template: string(template), Handle: request.Handle}, TimeoutMS: 120000,
	})
	if err != nil {
		return messenger.SendResponse{}, err
	}
	var result struct {
		Result struct {
			MessageID int64 `json:"messageId"`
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
	if response.Status < 200 || response.Status >= 300 {
		return messenger.SendResponse{}, fmt.Errorf("file upload returned HTTP %d", response.Status)
	}
	return messenger.SendResponse{MessageKey: strconv.FormatInt(result.Result.MessageID, 10)}, nil
}
