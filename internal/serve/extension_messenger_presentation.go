package serve

import (
	channel "github.com/EvilFreelancer/coddy-agent/internal/channel"
	"github.com/EvilFreelancer/coddy-agent/internal/extensions"
)

func (c *extensionMessengerConversation) presentationFor(peer channel.Peer) extensions.ChannelFeatures {
	features := c.channel.Features
	cfg := c.runtime.Mgr.Cfg()
	if cfg == nil || !peer.IsGroup {
		return features
	}
	presentation := cfg.Extensions.Channels[c.entry.ID+"/"+c.channel.ID].Chats[peer.ChatID].Presentation
	if presentation == nil {
		return features
	}
	if presentation.Steps != nil {
		features.Steps = *presentation.Steps
	}
	if presentation.Narrative != nil {
		features.Stream = *presentation.Narrative
	}
	if presentation.Cards != nil {
		features.Cards = *presentation.Cards
	}
	if presentation.Reasoning != nil {
		features.Reasoning = *presentation.Reasoning
	}
	return features
}
