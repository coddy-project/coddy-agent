package extensions

import (
	"context"
	"encoding/json"
	"testing"
)

func TestChannelHostBrokerEnforcesOwner(t *testing.T) {
	home := t.TempDir()
	unregister := RegisterChannelHost(home, "first/prod", HostFunc(func(context.Context, HostRequest) (json.RawMessage, error) {
		return json.RawMessage(`{"ok":true}`), nil
	}))
	defer unregister()
	request := HostRequest{Extension: "second", Operation: "channel.stop", Data: json.RawMessage(`{"channel":"first/prod"}`)}
	if _, err := ChannelHostBrokerForHome(home).Call(context.Background(), request); refusal(err) != "permission_denied" {
		t.Fatalf("cross-extension call: %v", err)
	}
	request.Extension = "first"
	if _, err := ChannelHostBrokerForHome(home).Call(context.Background(), request); err != nil {
		t.Fatal(err)
	}
}
