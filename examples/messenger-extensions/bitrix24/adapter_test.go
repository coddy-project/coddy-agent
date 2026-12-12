package main

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/examples/messenger-extensions/testutil"
	"github.com/EvilFreelancer/coddy-agent/sdk/messenger"
)

func TestBitrixFileUploadUsesJSONBlobWithoutTokenInTemplate(t *testing.T) {
	host := &testutil.Host{}
	client := testutil.Client(host, map[string]string{"base_url": "https://portal/rest/1/${BITRIX_WEBHOOK_TOKEN}", "bot_id": "15"})
	adapter := &bitrixAdapter{}
	peer := messenger.Peer{UserID: "u1", TargetID: "chat5235"}
	if _, err := adapter.Send(context.Background(), client, messenger.SendRequest{Peer: peer, Key: "turn-1", Text: "hello"}); err != nil {
		t.Fatal(err)
	}
	sent := decodeBitrixBody(t, host.LastFetch(t).JSONBody)
	if sent["botId"] != json.Number("15") || sent["dialogId"] != "chat5235" || sent[bitrixBotTokenField] != bitrixBotTokenPlaceholder {
		t.Fatalf("send body %+v", sent)
	}
	if _, err := adapter.SendFile(context.Background(), client, messenger.FileRequest{Peer: peer, Handle: "blob-1", Name: "report.txt", Caption: "report"}); err != nil {
		t.Fatal(err)
	}
	request := host.LastFetch(t)
	if request.JSONBlob == nil || request.JSONBlob.Handle != "blob-1" {
		t.Fatalf("json blob %+v", request.JSONBlob)
	}
	for _, expected := range []string{"${BITRIX_BOT_TOKEN}", "${BLOB_BASE64}", "chat5235"} {
		if !strings.Contains(request.JSONBlob.Template, expected) {
			t.Fatalf("template %q does not contain %q", request.JSONBlob.Template, expected)
		}
	}
	upload := decodeBitrixBody(t, request.JSONBlob.Template)
	if upload["botId"] != json.Number("15") {
		t.Fatalf("upload bot id %#v", upload["botId"])
	}
}

func decodeBitrixBody(t *testing.T, raw string) map[string]any {
	t.Helper()
	decoder := json.NewDecoder(strings.NewReader(raw))
	decoder.UseNumber()
	var body map[string]any
	if err := decoder.Decode(&body); err != nil {
		t.Fatal(err)
	}
	return body
}
