package main

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/examples/messenger-extensions/testutil"
	"github.com/EvilFreelancer/coddy-agent/sdk/messenger"
)

func TestYandexSendUsesPayloadIDAndMultipartFile(t *testing.T) {
	host := &testutil.Host{}
	client := testutil.Client(host, map[string]string{})
	adapter := &yandexAdapter{}
	peer := messenger.Peer{UserID: "u1", TargetID: "chat-1"}
	if _, err := adapter.Send(context.Background(), client, messenger.SendRequest{Peer: peer, Key: "turn-1", Text: "hello"}); err != nil {
		t.Fatal(err)
	}
	request := host.LastFetch(t)
	var body map[string]any
	if err := json.Unmarshal([]byte(request.JSONBody), &body); err != nil {
		t.Fatal(err)
	}
	if body["payload_id"] != "turn-1" || body["chat_id"] != "chat-1" || request.Headers["Authorization"] != "OAuth ${YANDEX_OAUTH_TOKEN}" {
		t.Fatalf("body %+v, headers %+v", body, request.Headers)
	}
	if _, err := adapter.SendFile(context.Background(), client, messenger.FileRequest{Peer: peer, Key: "file-1", Handle: "blob-1", Name: "a.txt", Size: 1}); err != nil {
		t.Fatal(err)
	}
	request = host.LastFetch(t)
	if len(request.Multipart) != 2 || request.Multipart[0].Name != "document" || request.Multipart[0].Handle != "blob-1" || request.Multipart[1].Value != "chat-1" {
		t.Fatalf("multipart %+v", request.Multipart)
	}
}

func TestYandexSendParsesMessageID(t *testing.T) {
	host := &testutil.Host{Fetch: func(request messenger.FetchRequest) messenger.FetchResponse {
		return messenger.FetchResponse{Status: 200, Base64: "eyJtZXNzYWdlX2lkIjo0Mn0="}
	}}
	client := testutil.Client(host, nil)
	adapter := &yandexAdapter{}
	response, err := adapter.Send(context.Background(), client, messenger.SendRequest{Peer: messenger.Peer{UserID: "u1"}, Text: "hello"})
	if err != nil || response.MessageKey != "42" {
		t.Fatalf("response %+v, err %v", response, err)
	}
	if !strings.Contains(host.LastFetch(t).URL, "sendText") {
		t.Fatal("wrong endpoint")
	}
}
