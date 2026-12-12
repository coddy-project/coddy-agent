package main

import (
	"context"
	"strings"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/examples/messenger-extensions/testutil"
	"github.com/EvilFreelancer/coddy-agent/sdk/messenger"
)

func TestViberFileUsesPublishedURLAndReceiver(t *testing.T) {
	host := &testutil.Host{}
	client := testutil.Client(host, map[string]string{"public_base_url": "https://bot.example"})
	adapter := &viberAdapter{}
	response, err := adapter.SendFile(context.Background(), client, messenger.FileRequest{
		Peer: messenger.Peer{UserID: "u1"}, Handle: "blob-1", Name: "report.pdf", Kind: "document", Size: 6,
	})
	if err != nil || response.MessageKey != "0" {
		t.Fatalf("response %+v, err %v", response, err)
	}
	request := host.LastFetch(t)
	if request.URL != "https://chatapi.viber.com/pa/send_message" || request.Headers["X-Viber-Auth-Token"] != "${VIBER_AUTH_TOKEN}" {
		t.Fatalf("request %+v", request)
	}
	if request.JSONBody == "" || !strings.Contains(request.JSONBody, "https://bot.example/coddy/extensions/demo/blobs/token") || !strings.Contains(request.JSONBody, `"receiver":"u1"`) {
		t.Fatalf("body %q", request.JSONBody)
	}
}
