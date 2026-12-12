package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf16"

	"github.com/EvilFreelancer/coddy-agent/sdk/messenger"
)

type maxAdapter struct {
	base   string
	marker int64
	admins map[string]bool
}

type maxUpdate struct {
	UpdateType string          `json:"update_type"`
	Timestamp  int64           `json:"timestamp"`
	ChatID     int64           `json:"chat_id"`
	UserID     int64           `json:"user_id"`
	MessageID  string          `json:"message_id"`
	User       *maxUser        `json:"user"`
	Message    json.RawMessage `json:"message"`
	Callback   json.RawMessage `json:"callback"`
}

type maxUser struct {
	UserID    int64  `json:"user_id"`
	FirstName string `json:"first_name"`
	LastName  string `json:"last_name"`
	Username  string `json:"username"`
	Name      string `json:"name"`
	IsBot     bool   `json:"is_bot"`
}

type maxMessage struct {
	Sender    maxUser `json:"sender"`
	Recipient struct {
		UserID   int64  `json:"user_id"`
		ChatID   int64  `json:"chat_id"`
		ChatType string `json:"chat_type"`
	} `json:"recipient"`
	Timestamp int64 `json:"timestamp"`
	Body      struct {
		Mid         string          `json:"mid"`
		Text        string          `json:"text"`
		Attachments []maxAttachment `json:"attachments"`
	} `json:"body"`
	Link *struct {
		Type    string `json:"type"`
		Message struct {
			Mid         string          `json:"mid"`
			Text        string          `json:"text"`
			Attachments []maxAttachment `json:"attachments"`
		} `json:"message"`
	} `json:"link"`
}

type maxAttachment struct {
	Type     string `json:"type"`
	Filename string `json:"filename"`
	Size     int64  `json:"size"`
	Payload  struct {
		Token   string `json:"token"`
		URL     string `json:"url"`
		PhotoID int64  `json:"photo_id"`
	} `json:"payload"`
}

func (u maxUser) display() string {
	if u.Name != "" {
		return u.Name
	}
	if name := strings.TrimSpace(u.FirstName + " " + u.LastName); name != "" {
		return name
	}
	if u.Username != "" {
		return "@" + strings.TrimPrefix(u.Username, "@")
	}
	return "MAX"
}

func (a *maxAdapter) init(client *messenger.Client) {
	if a.base == "" {
		a.base = strings.TrimRight(client.Setting("base_url"), "/")
		if a.base == "" {
			a.base = "https://platform-api2.max.ru"
		}
		a.admins = map[string]bool{}
		for _, id := range strings.FieldsFunc(client.Setting("admin_ids"), func(r rune) bool { return r == ',' || r == ' ' }) {
			a.admins[strings.TrimSpace(id)] = true
		}
	}
}

func (a *maxAdapter) Health(ctx context.Context, client *messenger.Client) error {
	a.init(client)
	return client.JSON(ctx, "GET", a.base+"/me", maxAuth(), nil, nil)
}

func (a *maxAdapter) Serve(ctx context.Context, client *messenger.Client) error {
	a.init(client)
	if err := client.KVGet(ctx, "max-marker", &a.marker); err != nil {
		return err
	}
	for {
		query := url.Values{"limit": {"50"}, "timeout": {"30"}}
		if a.marker > 0 {
			query.Set("marker", strconv.FormatInt(a.marker, 10))
		}
		var page struct {
			Updates []maxUpdate `json:"updates"`
			Marker  int64       `json:"marker"`
		}
		err := client.JSON(ctx, "GET", a.base+"/updates?"+query.Encode(), maxAuth(), nil, &page)
		if err != nil {
			cancelled, sleepErr := client.Sleep(ctx, 1000)
			if sleepErr != nil || cancelled {
				return errors.Join(err, sleepErr)
			}
			continue
		}
		for _, update := range page.Updates {
			if err := a.handleUpdate(ctx, client, update); err != nil {
				return err
			}
		}
		if page.Marker > 0 {
			a.marker = page.Marker
			if err := client.KVPut(ctx, "max-marker", a.marker); err != nil {
				return err
			}
		}
		if cancelled, err := client.Sleep(ctx, 100); err != nil || cancelled {
			return err
		}
	}
}

func (a *maxAdapter) handleUpdate(ctx context.Context, client *messenger.Client, update maxUpdate) error {
	if update.UpdateType == "message_callback" {
		return a.handleCallback(ctx, client, update)
	}
	if update.UpdateType != "message_created" {
		return nil
	}
	var message maxMessage
	if err := json.Unmarshal(update.Message, &message); err != nil {
		return err
	}
	if message.Sender.IsBot {
		return nil
	}
	peer := a.peer(message.Sender, message.Recipient.ChatID, message.Recipient.ChatType)
	if update.User != nil && update.User.UserID != 0 {
		peer = a.peer(*update.User, message.Recipient.ChatID, message.Recipient.ChatType)
	}
	if strings.TrimSpace(message.Body.Text) == "/stop" {
		return client.Stop(ctx, peer)
	}
	if a.answerCustom(ctx, client, peer, message.Body.Text) {
		return nil
	}
	key := message.Body.Mid
	if key == "" {
		key = update.MessageID
	}
	if key == "" {
		key = fmt.Sprintf("%d:%d:%d", message.Recipient.ChatID, message.Sender.UserID, message.Timestamp)
	}
	delivery := messenger.Delivery{Peer: peer, Async: true, Message: messenger.IncomingMessage{Key: key, Text: message.Body.Text}}
	delivery.Message.Attachments = a.downloadAll(ctx, client, message.Body.Attachments, &delivery.Message.Text)
	if message.Link != nil && strings.EqualFold(message.Link.Type, "reply") {
		quoted := &messenger.MessageRef{Key: message.Link.Message.Mid, Text: message.Link.Message.Text}
		quoted.Attachments = a.downloadAll(ctx, client, message.Link.Message.Attachments, &quoted.Text)
		delivery.Message.ReplyTo = quoted
	}
	_, err := client.Deliver(ctx, delivery)
	return err
}

func (a *maxAdapter) peer(user maxUser, chatID int64, chatType string) messenger.Peer {
	userID := strconv.FormatInt(user.UserID, 10)
	peer := messenger.Peer{UserID: userID, Display: user.display(), IsAdmin: a.admins[userID]}
	if chatType != "" && chatType != "dialog" || chatType == "" && chatID != 0 {
		peer.ChatID = strconv.FormatInt(chatID, 10)
		peer.TargetID = "chat:" + peer.ChatID
		peer.IsGroup = true
	} else {
		peer.TargetID = "user:" + userID
	}
	return peer
}

func (a *maxAdapter) handleCallback(ctx context.Context, client *messenger.Client, update maxUpdate) error {
	var callback struct {
		CallbackID string  `json:"callback_id"`
		Payload    string  `json:"payload"`
		User       maxUser `json:"user"`
	}
	if err := json.Unmarshal(update.Callback, &callback); err != nil {
		return err
	}
	var message maxMessage
	_ = json.Unmarshal(update.Message, &message)
	peer := a.peer(callback.User, message.Recipient.ChatID, message.Recipient.ChatType)
	if peer.UserID == "0" && update.User != nil {
		peer = a.peer(*update.User, message.Recipient.ChatID, message.Recipient.ChatType)
	}
	action, rest, ok := strings.Cut(callback.Payload, ":")
	if ok && action == "ask" {
		askID, choice, ok := strings.Cut(rest, ":")
		if ok && askID != "" {
			if choice == "custom" {
				if err := client.KVPut(ctx, maxCustomKey(peer), askID); err != nil {
					return err
				}
			} else if err := client.Answer(ctx, messenger.AskAnswer{AskID: askID, Choice: choice, Peer: peer}); err != nil {
				return err
			} else if err := a.settleCard(ctx, client, askID, "Ответ получен."); err != nil {
				return err
			}
		}
	}
	if callback.CallbackID == "" {
		return nil
	}
	return client.JSON(ctx, "POST", a.base+"/answers?callback_id="+url.QueryEscape(callback.CallbackID), maxAuth(), map[string]string{"notification": ""}, nil)
}

func maxCustomKey(peer messenger.Peer) string {
	conversation := "user:" + peer.UserID
	if peer.IsGroup {
		conversation = "chat:" + peer.ChatID
	}
	return "max-custom:" + conversation + ":" + peer.UserID
}

func (a *maxAdapter) answerCustom(ctx context.Context, client *messenger.Client, peer messenger.Peer, text string) bool {
	key := maxCustomKey(peer)
	var askID string
	if err := client.KVGet(ctx, key, &askID); err != nil || askID == "" {
		return false
	}
	if err := client.KVPut(ctx, key, ""); err != nil {
		return false
	}
	if client.Answer(ctx, messenger.AskAnswer{AskID: askID, Text: text, Peer: peer}) != nil {
		return false
	}
	return a.settleCard(ctx, client, askID, "Ответ получен.") == nil
}

func (a *maxAdapter) Send(ctx context.Context, client *messenger.Client, request messenger.SendRequest) (messenger.SendResponse, error) {
	a.init(client)
	body := map[string]any{"text": quietMAXLinks(request.Text)}
	if request.Format != "" {
		body["format"] = request.Format
	}
	return a.sendMessage(ctx, client, request.Peer, request.Conversation, body)
}

func (a *maxAdapter) sendMessage(ctx context.Context, client *messenger.Client, peer messenger.Peer, conversation string, body map[string]any) (messenger.SendResponse, error) {
	query := maxTarget(peer, conversation)
	query.Set("disable_link_preview", "true")
	var response struct {
		Message struct {
			Body struct {
				Mid string `json:"mid"`
			} `json:"body"`
		} `json:"message"`
	}
	err := client.JSON(ctx, "POST", a.base+"/messages?"+query.Encode(), maxAuth(), body, &response)
	return messenger.SendResponse{MessageKey: response.Message.Body.Mid}, err
}

func maxTarget(peer messenger.Peer, conversation string) url.Values {
	query := url.Values{}
	target := peer.TargetID
	if target == "" {
		if peer.IsGroup || peer.ChatID != "" && peer.ChatID != "0" {
			target = "chat:" + peer.ChatID
		} else {
			target = "user:" + peer.UserID
		}
	}
	kind, id, found := strings.Cut(target, ":")
	if !found {
		kind, id = "chat", target
	}
	switch kind {
	case "user":
		query.Set("user_id", id)
	default:
		query.Set("chat_id", id)
	}
	return query
}

func (a *maxAdapter) Edit(ctx context.Context, client *messenger.Client, request messenger.SendRequest) error {
	a.init(client)
	query := url.Values{"message_id": {request.Key}, "disable_link_preview": {"true"}}
	body := map[string]any{"text": quietMAXLinks(request.Text)}
	if request.Format != "" {
		body["format"] = request.Format
	}
	return client.JSON(ctx, "PUT", a.base+"/messages?"+query.Encode(), maxAuth(), body, nil)
}

func (a *maxAdapter) Typing(ctx context.Context, client *messenger.Client, conversation string, active bool) error {
	if !active || !strings.HasPrefix(conversation, "chat:") {
		return nil
	}
	a.init(client)
	chatID := strings.TrimPrefix(conversation, "chat:")
	return client.JSON(ctx, "POST", a.base+"/chats/"+url.PathEscape(chatID)+"/actions", maxAuth(), map[string]string{"action": "typing_on"}, nil)
}

func (a *maxAdapter) Ask(ctx context.Context, client *messenger.Client, request messenger.AskRequest) error {
	a.init(client)
	rows := make([][]map[string]string, 0, (len(request.Options)+2)/3+1)
	row := []map[string]string{}
	for _, option := range request.Options {
		row = append(row, map[string]string{"type": "callback", "text": option.Label, "payload": "ask:" + request.AskID + ":" + option.ID})
		if len(row) == 3 {
			rows = append(rows, row)
			row = nil
		}
	}
	if len(row) > 0 {
		rows = append(rows, row)
	}
	if request.Custom {
		rows = append(rows, []map[string]string{{"type": "callback", "text": "Свой ответ", "payload": "ask:" + request.AskID + ":custom"}})
	}
	body := map[string]any{
		"text":        request.Text,
		"attachments": []any{map[string]any{"type": "inline_keyboard", "payload": map[string]any{"buttons": rows}}},
	}
	peer := messenger.Peer{TargetID: request.Conversation}
	response, err := a.sendMessage(ctx, client, peer, request.Conversation, body)
	if err == nil && response.MessageKey != "" {
		err = client.KVPut(ctx, maxCardKey(request.AskID), response.MessageKey)
	}
	return err
}

func maxCardKey(askID string) string { return "max-card:" + askID }

func (a *maxAdapter) settleCard(ctx context.Context, client *messenger.Client, askID, note string) error {
	var mid string
	if err := client.KVGet(ctx, maxCardKey(askID), &mid); err != nil || mid == "" {
		return err
	}
	if err := client.KVPut(ctx, maxCardKey(askID), ""); err != nil {
		return err
	}
	query := url.Values{"message_id": {mid}, "disable_link_preview": {"true"}}
	return client.JSON(ctx, "PUT", a.base+"/messages?"+query.Encode(), maxAuth(), map[string]any{
		"text": note, "attachments": []any{},
	}, nil)
}

func (a *maxAdapter) AskCancel(ctx context.Context, client *messenger.Client, _, askID string) error {
	a.init(client)
	return a.settleCard(ctx, client, askID, "Больше не жду.")
}

func (a *maxAdapter) Measure(_ context.Context, _ *messenger.Client, request messenger.SendRequest) (int, error) {
	return len(utf16.Encode([]rune(quietMAXLinks(request.Text)))), nil
}

func maxAuth() map[string]string {
	return map[string]string{"Authorization": "${MAX_BOT_TOKEN}"}
}

var (
	maxLinkSpan = regexp.MustCompile(`https?://[^\s]+`)
	maxHostish  = regexp.MustCompile(`([\p{L}\p{N}][\p{L}\p{N}_-]*)\.([\p{L}]{2,})(\b|/)`)
)

func quietMAXLinks(text string) string {
	if !strings.Contains(text, ".") {
		return text
	}
	var out strings.Builder
	last := 0
	for _, span := range maxLinkSpan.FindAllStringIndex(text, -1) {
		out.WriteString(defuseMAXHosts(text[last:span[0]]))
		out.WriteString(text[span[0]:span[1]])
		last = span[1]
	}
	out.WriteString(defuseMAXHosts(text[last:]))
	return out.String()
}

func defuseMAXHosts(part string) string {
	for strings.Contains(part, ".") {
		out := maxHostish.ReplaceAllString(part, "${1}.\u200b${2}${3}")
		if out == part {
			return part
		}
		part = out
	}
	return part
}
