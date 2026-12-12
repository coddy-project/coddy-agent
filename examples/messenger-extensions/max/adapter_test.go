package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/examples/messenger-extensions/testutil"
	"github.com/EvilFreelancer/coddy-agent/sdk/messenger"
)

func TestMAXSendMeasuresTheRenderedForm(t *testing.T) {
	host := &testutil.Host{Fetch: func(request messenger.FetchRequest) messenger.FetchResponse {
		return messenger.FetchResponse{Status: 200, Base64: base64.StdEncoding.EncodeToString([]byte(`{"message":{"body":{"mid":"mid-1"}}}`))}
	}}
	client := testutil.Client(host, map[string]string{"base_url": "https://max.example"})
	adapter := &maxAdapter{}
	response, err := adapter.Send(context.Background(), client, messenger.SendRequest{
		Peer: messenger.Peer{UserID: "42", TargetID: "user:42"}, Text: "README.md https://example.com", Format: "markdown",
	})
	if err != nil || response.MessageKey != "mid-1" {
		t.Fatalf("response %+v, err %v", response, err)
	}
	request := host.LastFetch(t)
	var body map[string]any
	if err := json.Unmarshal([]byte(request.JSONBody), &body); err != nil {
		t.Fatal(err)
	}
	text := body["text"].(string)
	if !strings.Contains(text, "README.\u200bmd") || !strings.Contains(text, "https://example.com") || request.Headers["Authorization"] != "${MAX_BOT_TOKEN}" {
		t.Fatalf("body %+v, headers %+v", body, request.Headers)
	}
	units, err := adapter.Measure(context.Background(), client, messenger.SendRequest{Text: "README.md 😀"})
	if err != nil || units != 13 {
		t.Fatalf("units %d, err %v", units, err)
	}
}

func TestMAXIncomingMessageIncludesQuotedFiles(t *testing.T) {
	host := &testutil.Host{Fetch: func(request messenger.FetchRequest) messenger.FetchResponse {
		return messenger.FetchResponse{Status: 200, Base64: "", Headers: map[string][]string{"Content-Type": {"image/webp"}}, Handle: "blob-1", Size: 123}
	}}
	client := testutil.Client(host, map[string]string{"base_url": "https://max.example", "admin_ids": "42"})
	adapter := &maxAdapter{}
	adapter.init(client)
	update := maxUpdate{UpdateType: "message_created", Message: json.RawMessage(`{
		"sender":{"user_id":42,"first_name":"Vladimir"},
		"recipient":{"chat_id":7,"chat_type":"chat"},
		"body":{"mid":"mid-1","text":"look"},
		"link":{"type":"reply","message":{"mid":"mid-0","text":"photo","attachments":[{"type":"image","payload":{"photo_id":9,"url":"https://max.example/photo"}}]}}
	}`)}
	if err := adapter.handleUpdate(context.Background(), client, update); err != nil {
		t.Fatal(err)
	}
	var delivered messenger.Delivery
	for _, call := range host.Calls {
		if call.Operation == "channel.deliver" {
			if err := json.Unmarshal(call.Data, &delivered); err != nil {
				t.Fatal(err)
			}
		}
	}
	if delivered.Message.Key != "mid-1" || !delivered.Peer.IsGroup || !delivered.Peer.IsAdmin || delivered.Message.ReplyTo == nil || len(delivered.Message.ReplyTo.Attachments) != 1 {
		t.Fatalf("delivery %+v", delivered)
	}
	attachment := delivered.Message.ReplyTo.Attachments[0]
	if attachment.Kind != "image" || attachment.Handle != "blob-1" || attachment.MIME != "image/webp" {
		t.Fatalf("attachment %+v", attachment)
	}
}

func TestMAXFileRetrySendsOnlyTheMessage(t *testing.T) {
	calls := 0
	var urls []string
	host := &testutil.Host{Fetch: func(request messenger.FetchRequest) messenger.FetchResponse {
		calls++
		urls = append(urls, request.URL)
		switch calls {
		case 1:
			return messenger.FetchResponse{Status: 200, Base64: base64.StdEncoding.EncodeToString([]byte(`{"url":"https://upload.example"}`))}
		case 2:
			return messenger.FetchResponse{Status: 200, Base64: base64.StdEncoding.EncodeToString([]byte(`{"token":"token-1"}`))}
		case 3:
			return messenger.FetchResponse{Status: 400, Base64: base64.StdEncoding.EncodeToString([]byte(`{"code":"attachment.not.ready"}`))}
		default:
			return messenger.FetchResponse{Status: 200, Base64: base64.StdEncoding.EncodeToString([]byte(`{"message":{"body":{"mid":"mid-1"}}}`))}
		}
	}}
	client := testutil.Client(host, map[string]string{"base_url": "https://max.example"})
	adapter := &maxAdapter{}
	request := messenger.FileRequest{Peer: messenger.Peer{UserID: "42", TargetID: "user:42"}, Key: "turn-1:file:1", Handle: "blob-1", Name: "report.txt", Caption: "report"}
	if _, err := adapter.SendFile(context.Background(), client, request); err == nil {
		t.Fatal("the first message unexpectedly succeeded")
	}
	response, err := adapter.SendFile(context.Background(), client, request)
	if err != nil || response.MessageKey != "mid-1" {
		t.Fatalf("response %+v, err %v", response, err)
	}
	if len(urls) != 4 || urls[2] != urls[3] || !strings.Contains(urls[3], "/messages?") {
		t.Fatalf("retry requests %v", urls)
	}
}

func TestMAXCardAnswerKeepsItsIdentity(t *testing.T) {
	host := &testutil.Host{}
	client := testutil.Client(host, map[string]string{"base_url": "https://max.example"})
	adapter := &maxAdapter{}
	if err := adapter.Ask(context.Background(), client, messenger.AskRequest{
		Conversation: "chat:7", AskID: "ask-1", Text: "Allow?", Options: []messenger.AskOption{{ID: "allow", Label: "Allow"}}, Custom: true,
	}); err != nil {
		t.Fatal(err)
	}
	request := host.LastFetch(t)
	if !strings.Contains(request.JSONBody, "ask:ask-1:allow") || !strings.Contains(request.JSONBody, "ask:ask-1:custom") {
		t.Fatalf("card %s", request.JSONBody)
	}
	update := maxUpdate{UpdateType: "message_callback", Message: json.RawMessage(`{"recipient":{"chat_id":7,"chat_type":"chat"}}`), Callback: json.RawMessage(`{"callback_id":"cb-1","payload":"ask:ask-1:allow","user":{"user_id":42}}`)}
	if err := adapter.handleCallback(context.Background(), client, update); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, call := range host.Calls {
		if call.Operation == "channel.answer" {
			found = true
			var answer messenger.AskAnswer
			if err := json.Unmarshal(call.Data, &answer); err != nil {
				t.Fatal(err)
			}
			if answer.AskID != "ask-1" || answer.Choice != "allow" || answer.Peer.ChatID != "7" || answer.Peer.UserID != "42" {
				t.Fatalf("answer %+v", answer)
			}
		}
	}
	if !found {
		t.Fatal("callback was not delivered to the waiting card")
	}
}
