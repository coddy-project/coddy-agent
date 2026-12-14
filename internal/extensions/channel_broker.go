package extensions

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
)

// ChannelHostBroker connects host calls made by short HTTP/webhook invocations
// to the live runner that owns their channel. Polling services normally use the
// host bound directly to channel.serve; this registry is the same door for the
// separate instance that answers an external callback.
type ChannelHostBroker struct {
	mu    sync.RWMutex
	next  uint64
	hosts map[string]channelHostRegistration
}

type channelHostRegistration struct {
	id    uint64
	owner string
	host  Host
}

var channelHostBrokers sync.Map

func ChannelHostBrokerForHome(home string) *ChannelHostBroker {
	if broker, ok := channelHostBrokers.Load(home); ok {
		return broker.(*ChannelHostBroker)
	}
	broker := &ChannelHostBroker{hosts: map[string]channelHostRegistration{}}
	actual, _ := channelHostBrokers.LoadOrStore(home, broker)
	return actual.(*ChannelHostBroker)
}

func RegisterChannelHost(home, channel string, host Host) (unregister func()) {
	broker := ChannelHostBrokerForHome(home)
	broker.mu.Lock()
	broker.next++
	id := broker.next
	owner, _, _ := strings.Cut(channel, "/")
	broker.hosts[channel] = channelHostRegistration{id: id, owner: owner, host: host}
	broker.mu.Unlock()
	var once sync.Once
	return func() {
		once.Do(func() {
			broker.mu.Lock()
			if broker.hosts[channel].id == id {
				delete(broker.hosts, channel)
			}
			broker.mu.Unlock()
		})
	}
}

func (b *ChannelHostBroker) Call(ctx context.Context, request HostRequest) (json.RawMessage, error) {
	var target struct {
		Channel string `json:"channel"`
	}
	if json.Unmarshal(request.Data, &target) != nil || strings.TrimSpace(target.Channel) == "" {
		return nil, &HostCallError{Code: "invalid_request", Message: "channel host call needs a channel"}
	}
	b.mu.RLock()
	registration := b.hosts[target.Channel]
	host := registration.host
	b.mu.RUnlock()
	if host != nil && registration.owner != request.Extension {
		return nil, &HostCallError{Code: "permission_denied", Message: "channel belongs to another extension"}
	}
	if host == nil {
		return nil, &HostCallError{Code: "unavailable", Message: "channel service is not running"}
	}
	return host.Call(ctx, request)
}
