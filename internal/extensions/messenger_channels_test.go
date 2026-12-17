package extensions

import (
	"strconv"
	"strings"
	"testing"
)

func TestMessengerChannelManifestValidation(t *testing.T) {
	for _, tc := range []struct {
		name        string
		api         int
		permissions string
		channel     string
		want        string
	}{
		{name: "valid", api: 3, permissions: `"channels.serve","channels.deliver"`, channel: `{"id":"prod","driver":"messenger","limits":{"text_units":4000,"writes_per_second":2},"retry":{"text_ms":[2000,4000]}}`},
		{name: "API 2", api: 2, permissions: `"channels.serve","channels.deliver"`, channel: `{"id":"prod","driver":"messenger"}`, want: "requires api 3"},
		{name: "service scope", api: 3, permissions: `"channels.deliver"`, channel: `{"id":"prod","driver":"messenger"}`, want: "channels.serve permission"},
		{name: "delivery scope", api: 3, permissions: `"channels.serve"`, channel: `{"id":"prod","driver":"messenger"}`, want: "channels.deliver permission"},
		{name: "listener", api: 3, permissions: `"channels.serve","channels.deliver"`, channel: `{"id":"prod","driver":"messenger","listen":"127.0.0.1:2323"}`, want: "listens nowhere"},
		{name: "typing interval", api: 3, permissions: `"channels.serve","channels.deliver"`, channel: `{"id":"prod","driver":"messenger","limits":{"typing_interval_ms":-1}}`, want: "limits.typing_interval_ms"},
		{name: "text limit", api: 3, permissions: `"channels.serve","channels.deliver"`, channel: `{"id":"prod","driver":"messenger","limits":{"text_units":1}}`, want: "limits.text_units"},
		{name: "retry pause", api: 3, permissions: `"channels.serve","channels.deliver"`, channel: `{"id":"prod","driver":"messenger","retry":{"text_ms":[1]}}`, want: "retry.text_ms"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			manifest := `{"api":` + strconv.Itoa(tc.api) + `,"id":"max","name":"MAX","version":"1","backend":` + v3Backend + `},"permissions":[` + tc.permissions + `],"contributes":{"channels":[` + tc.channel + `]}}`
			err := installManifest(t, manifest, map[string]string{"backend.wasm": wasmFixture(t)})
			if tc.want == "" && err != nil {
				t.Fatal(err)
			}
			if tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)) {
				t.Fatalf("error = %v, want it to contain %q", err, tc.want)
			}
		})
	}
}

func TestMessengerChannelCatalogIsSeparateFromTelnet(t *testing.T) {
	home := t.TempDir()
	store := NewStore(home)
	messenger := `{"api":3,"id":"max","name":"MAX","version":"1","backend":` + v3Backend + `},"permissions":["channels.serve","channels.deliver"],"contributes":{"channels":[{"id":"prod","driver":"messenger"}]}}`
	entry, err := store.Install(archive(t, map[string]string{"manifest.json": messenger, "backend.wasm": wasmFixture(t)}))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.SetEnabled(entry.ID, entry.SHA256, true); err != nil {
		t.Fatal(err)
	}
	if ChannelsEnabled(home) || ChannelsAddress(home) != "" {
		t.Fatal("a messenger channel entered the Telnet listener catalog")
	}
	if !MessengerChannelsEnabled(home) || MessengerChannelsAddress(home) != "max/prod" {
		t.Fatalf("messenger catalog: enabled %v, address %q", MessengerChannelsEnabled(home), MessengerChannelsAddress(home))
	}
	bindings := MessengerChannels(home)
	if len(bindings) != 1 || bindings[0].Entry.ID != "max" || bindings[0].Channel.ID != "prod" {
		t.Fatalf("bindings %+v", bindings)
	}
	fingerprint := MessengerChannelsFingerprint(home)
	if _, err := store.SetEnabled(entry.ID, entry.SHA256, false); err != nil {
		t.Fatal(err)
	}
	if MessengerChannelsEnabled(home) || MessengerChannelsFingerprint(home) == fingerprint {
		t.Fatal("disabling the package did not rebuild the messenger subsystem")
	}
}
