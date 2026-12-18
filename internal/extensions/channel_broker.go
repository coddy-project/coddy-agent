package extensions

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// ChannelHostBroker connects host calls made by short HTTP/webhook invocations
// to the live runner that owns their channel. Polling services normally use the
// host bound directly to channel.serve; this registry is the same door for the
// separate instance that answers an external callback.
type ChannelHostBroker struct {
	store *Store
	mu    sync.RWMutex
	next  uint64
	hosts map[string]channelHostRegistration
}

type channelHostRegistration struct {
	id    uint64
	owner string
	sha   string
	host  Host
}

var channelHostBrokers sync.Map

func ChannelHostBrokerForHome(home string) *ChannelHostBroker {
	home = filepath.Clean(home)
	if broker, ok := channelHostBrokers.Load(home); ok {
		return broker.(*ChannelHostBroker)
	}
	broker := &ChannelHostBroker{store: NewStore(home), hosts: map[string]channelHostRegistration{}}
	actual, _ := channelHostBrokers.LoadOrStore(home, broker)
	return actual.(*ChannelHostBroker)
}

// RegisterChannelHost binds the endpoint to the installed package. The runner
// supplies its original entry so a replacement cannot register its old host.
func RegisterChannelHost(home, channel string, host Host, origin Entry) (func(), error) {
	broker := ChannelHostBrokerForHome(home)
	owner, name, ok := strings.Cut(channel, "/")
	if !ok || !contributionIDPattern.MatchString(name) || host == nil || owner != origin.ID {
		return nil, ErrInvalid
	}
	var id uint64
	err := broker.store.withRoot(func(root *os.Root) error {
		if _, err := broker.store.readEnabled(root, owner, origin.SHA256); err != nil {
			return err
		}
		broker.mu.Lock()
		defer broker.mu.Unlock()
		broker.next++
		id = broker.next
		broker.hosts[channel] = channelHostRegistration{id: id, owner: owner, sha: origin.SHA256, host: host}
		return nil
	})
	if err != nil {
		return nil, err
	}
	var once sync.Once
	return func() {
		once.Do(func() {
			broker.mu.Lock()
			if broker.hosts[channel].id == id {
				delete(broker.hosts, channel)
			}
			broker.mu.Unlock()
		})
	}, nil
}

func (b *ChannelHostBroker) revoke(owner string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for name, registration := range b.hosts {
		if registration.owner == owner {
			delete(b.hosts, name)
		}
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
	if entry, ok := callingEntry(ctx); ok && (entry.ID != registration.owner || entry.SHA256 != registration.sha) {
		return nil, &HostCallError{Code: "permission_denied", Message: "channel belongs to another extension package"}
	}
	if err := b.store.CheckEnabled(registration.owner, registration.sha); err != nil {
		return nil, &HostCallError{Code: "unavailable", Message: "channel service is not running"}
	}
	b.mu.RLock()
	stillRegistered := b.hosts[target.Channel].id == registration.id
	b.mu.RUnlock()
	if !stillRegistered {
		return nil, &HostCallError{Code: "unavailable", Message: "channel service is not running"}
	}
	return host.Call(ctx, request)
}
