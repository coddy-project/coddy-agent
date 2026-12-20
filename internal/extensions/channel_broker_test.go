package extensions

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func TestChannelHostBrokerEnforcesOwner(t *testing.T) {
	home := t.TempDir()
	entry := installFetchGuest(t, home, 3, fetchGuestBackend+`}`, `["channels.serve"]`, selfSigned(t))
	unregister, err := RegisterChannelHost(home, entry.ID+"/prod", HostFunc(func(context.Context, HostRequest) (json.RawMessage, error) {
		return json.RawMessage(`{"ok":true}`), nil
	}), entry)
	if err != nil {
		t.Fatal(err)
	}
	defer unregister()
	request := HostRequest{Extension: "second", Operation: "channel.stop", Data: json.RawMessage(`{"channel":"` + entry.ID + `/prod"}`)}
	if _, err := ChannelHostBrokerForHome(home).Call(context.Background(), request); refusal(err) != "permission_denied" {
		t.Fatalf("cross-extension call: %v", err)
	}
	request.Extension = entry.ID
	if _, err := ChannelHostBrokerForHome(home).Call(context.Background(), request); err != nil {
		t.Fatal(err)
	}
}

func TestBrokerAndLocalHostFollowLiveChannelRegistration(t *testing.T) {
	home := t.TempDir()
	entry := installFetchGuest(t, home, 3, fetchGuestBackend+`}`, `["channels.serve"]`, selfSigned(t))
	unregister, err := RegisterChannelHost(home, entry.ID+"/prod", HostFunc(func(context.Context, HostRequest) (json.RawMessage, error) {
		return json.RawMessage(`{"admins":["admin"]}`), nil
	}), entry)
	if err != nil {
		t.Fatal(err)
	}
	defer unregister()
	host := &LocalHost{Home: home}
	request := map[string]string{"channel": entry.ID + "/prod"}
	if raw, err := hostCall(t, host, entry, "channel.admins", request); err != nil || string(raw) != `{"admins":["admin"]}` {
		t.Errorf("channel.admins: %s %v", raw, err)
	}
	if raw, err := hostCall(t, host, entry, "channel.admitted", request); err != nil || string(raw) != `{"admins":["admin"]}` {
		t.Errorf("channel.admitted: %s %v", raw, err)
	}
	store := NewStore(home)
	for _, enabled := range []bool{false, true} {
		if _, err := store.SetEnabled(entry.ID, entry.SHA256, enabled); err != nil {
			t.Fatal(err)
		}
	}
	raw, err := hostCall(t, host, entry, "channel.health", request)
	if refusal(err) != "unavailable" {
		t.Fatalf("old channel registration survived re-enable: %s %v", raw, err)
	}
}

func TestChannelHostBrokerRejectsStaleRegistration(t *testing.T) {
	home := t.TempDir()
	entry := installFetchGuest(t, home, 3, fetchGuestBackend+`}`, `["channels.serve"]`, selfSigned(t))
	entry.SHA256 = strings.Repeat("0", 64)
	host := HostFunc(func(context.Context, HostRequest) (json.RawMessage, error) {
		t.Fatal("an outdated channel host was registered")
		return nil, nil
	})
	if _, err := RegisterChannelHost(home, entry.ID+"/prod", host, entry); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("registration for stale package: %v", err)
	}
}
