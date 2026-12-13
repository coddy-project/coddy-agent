package serve

import (
	"context"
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
