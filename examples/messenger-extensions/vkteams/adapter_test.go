package main

import (
	"context"
	"strings"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/examples/messenger-extensions/testutil"
	"github.com/EvilFreelancer/coddy-agent/sdk/messenger"
)

func TestVKTeamsSendAndFileUseTokenAndIdempotencyKey(t *testing.T) {
	host := &testutil.Host{}
	client := testutil.Client(host, nil)
	adapter := &vkTeamsAdapter{}
	peer := messenger.Peer{UserID: "u1", TargetID: "chat-1"}
	if _, err := adapter.Send(context.Background(), client, messenger.SendRequest{Peer: peer, Key: "turn-1", Text: "hello"}); err != nil {
		t.Fatal(err)
	}
	request := host.LastFetch(t)
	for _, expected := range []string{"chatId=chat-1", "request-id=turn-1", "token=%24%7BVK_TEAMS_TOKEN%7D"} {
		if !strings.Contains(request.URL, expected) {
			t.Fatalf("URL %q does not contain %q", request.URL, expected)
		}
	}
	if _, err := adapter.SendFile(context.Background(), client, messenger.FileRequest{Peer: peer, Handle: "blob-1", Name: "a.txt"}); err != nil {
		t.Fatal(err)
	}
	request = host.LastFetch(t)
	if len(request.Multipart) != 1 || request.Multipart[0].Name != "file" || request.Multipart[0].Handle != "blob-1" {
		t.Fatalf("multipart %+v", request.Multipart)
	}
}
