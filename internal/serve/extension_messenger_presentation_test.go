package serve

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/channel"
	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/extensions"
)

func TestMessengerPresentationNarrowsFeaturesOnlyForTheNamedGroup(t *testing.T) {
	conversation, _, _ := commandConversationForTest(t)
	conversation.channel.Features = extensions.ChannelFeatures{Steps: true, Stream: true, Cards: true, Reasoning: true}
	disabled := false
	conversation.runtime.Mgr.Cfg().Extensions.Channels["max/prod"] = config.ExtensionChannelPolicy{
		Chats: map[string]config.ExtensionChannelChatPolicy{
			"g1": {Presentation: &config.ExtensionChannelPresentation{Steps: &disabled, Narrative: &disabled, Cards: &disabled, Reasoning: &disabled}},
		},
	}
	features := conversation.presentationFor(channel.Peer{UserID: "u2", ChatID: "g1", IsGroup: true})
	if features.Steps || features.Stream || features.Cards || features.Reasoning {
		t.Fatalf("group features %+v", features)
	}
	for _, peer := range []channel.Peer{{UserID: "u2"}, {UserID: "u2", ChatID: "g2", IsGroup: true}} {
		features = conversation.presentationFor(peer)
		if !features.Steps || !features.Stream || !features.Cards || !features.Reasoning {
			t.Fatalf("features changed for %+v: %+v", peer, features)
		}
	}
}

func TestMessengerDeliverAndStopEnforcePeerAccess(t *testing.T) {
	conversation, _, _ := commandConversationForTest(t)
	for _, peer := range []channel.Peer{{UserID: "u2"}, {UserID: "u2", ChatID: "g2", IsGroup: true}} {
		if _, err := conversation.Deliver(context.Background(), channel.Delivery{Channel: "max/prod", Peer: peer}); err == nil {
			t.Fatalf("delivery allowed for %+v", peer)
		}
		if _, err := conversation.StopWithStatus(context.Background(), channel.Delivery{Channel: "max/prod", Peer: peer}); err == nil {
			t.Fatalf("stop allowed for %+v", peer)
		}
	}
}

func TestShortChannelPayloadIncludesManifest(t *testing.T) {
	manifest := extensions.ChannelManifest{ID: "prod", Driver: "messenger", Settings: map[string]string{"token": "value"}}
	payload, err := messengerCallPayload("max/prod", manifest, map[string]any{"conversation": "user:u1"})
	if err != nil {
		t.Fatal(err)
	}
	if string(payload["channel"]) != `"max/prod"` || string(payload["driver"]) != `"messenger"` || string(payload["settings"]) != `{"token":"value"}` || string(payload["conversation"]) != `"user:u1"` {
		t.Fatalf("payload = %#v", payload)
	}
	precise, err := messengerCallPayload("max/prod", manifest, map[string]any{"seq": uint64(9007199254740993)})
	if err != nil || string(precise["seq"]) != "9007199254740993" {
		t.Fatalf("seq = %s, err %v", precise["seq"], err)
	}
}

func TestMessengerReadyIfLastBindingWasDisabledBeforeStartup(t *testing.T) {
	c, _, _ := commandConversationForTest(t)
	ready := false
	ctx := withReadiness(t.Context(), func() { ready = true })
	if err := ServeExtensionMessengerChannels(ctx, c.runtime, t.TempDir()); err != nil {
		t.Fatal(err)
	}
	if !ready {
		t.Fatal("messenger startup blocked on an empty binding list")
	}
}

func TestMessengerOutboundHostCannotReenterDelivery(t *testing.T) {
	called := false
	base := extensions.HostFunc(func(context.Context, extensions.HostRequest) (json.RawMessage, error) { called = true; return nil, nil })
	host := messengerOutboundHost(base)
	for op, allowed := range map[string]bool{"channel.stop": false, "channel.command": false, "channel.deliver": false, "channel.admins": true, "net.fetch": true} {
		called = false
		_, err := host.Call(t.Context(), extensions.HostRequest{Operation: op})
		if called != allowed || (err == nil) != allowed {
			t.Errorf("%s: forwarded=%t, err=%v", op, called, err)
		}
	}
}
