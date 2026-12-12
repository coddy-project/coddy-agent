package main

import (
	"context"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/examples/messenger-extensions/testutil"
	"github.com/EvilFreelancer/coddy-agent/sdk/messenger"
)

func TestExpressGetsTokenAndSendsBotXNotification(t *testing.T) {
	calls := 0
	host := &testutil.Host{Fetch: func(request messenger.FetchRequest) messenger.FetchResponse {
		calls++
		if calls == 1 {
			return messenger.FetchResponse{Status: 200, Base64: "eyJzdGF0dXMiOiJvayIsInJlc3VsdCI6InRva2VuIn0="}
		}
		return messenger.FetchResponse{Status: 200, Base64: "eyJzdGF0dXMiOiJvayIsInJlc3VsdCI6eyJzeW5jX2lkIjoic3luYy0xIn19"}
	}}
	client := testutil.Client(host, map[string]string{"base_url": "https://express.example", "bot_id": "bot-1"})
	adapter := &expressAdapter{}
	response, err := adapter.Send(context.Background(), client, messenger.SendRequest{Peer: messenger.Peer{UserID: "u1", TargetID: "chat-1"}, Text: "hello"})
	if err != nil || response.MessageKey != "sync-1" {
		t.Fatalf("response %+v, err %v", response, err)
	}
	request := host.LastFetch(t)
	if request.Headers["Authorization"] != "Bearer token" || request.URL != "https://express.example/api/v4/botx/notifications/direct" {
		t.Fatalf("request %+v", request)
	}
}

func TestExpressBotxServiceUsesMultiSendResult(t *testing.T) {
	host := &testutil.Host{Fetch: func(request messenger.FetchRequest) messenger.FetchResponse {
		return messenger.FetchResponse{Status: 200, Base64: "eyJyZXN1bHRzIjpbeyJzeW5jX2lkIjoic3luYy0xIn1dLCJlcnJvcnMiOltdfQ=="}
	}}
	client := testutil.Client(host, map[string]string{"service_url": "http://127.0.0.1:8080"})
	adapter := &expressBotxAdapter{}
	response, err := adapter.Send(context.Background(), client, messenger.SendRequest{Peer: messenger.Peer{UserID: "u1", TargetID: "chat-1"}, Text: "hello"})
	if err != nil || response.MessageKey != "sync-1" {
		t.Fatalf("response %+v, err %v", response, err)
	}
	request := host.LastFetch(t)
	if request.URL != "http://127.0.0.1:8080/api/v1/send" || request.Headers["Authorization"] != "Bearer ${EXPRESS_BOTX_API_KEY}" {
		t.Fatalf("request %+v", request)
	}
}
