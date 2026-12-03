package extensions

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type channelDelegateFunc func(context.Context, Entry, ChannelManifest, string, string) (string, error)

func (f channelDelegateFunc) HandleChannel(ctx context.Context, entry Entry, channel ChannelManifest, peer, text string) (string, error) {
	return f(ctx, entry, channel, peer, text)
}

func TestChannelManifestValidation(t *testing.T) {
	wasm, err := os.ReadFile(filepath.Join("..", "..", "examples", "extensions", "telnet", "backend.wasm"))
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name        string
		permissions string
		listen      string
	}{
		{name: "valid", permissions: `,"channels.listen"`, listen: "127.0.0.1:2323"},
		{name: "permission required", listen: "127.0.0.1:2323"},
		{name: "public listener refused", permissions: `,"channels.listen"`, listen: "0.0.0.0:2323"},
		{name: "hostname refused", permissions: `,"channels.listen"`, listen: "localhost:2323"},
	} {
		t.Run(test.name, func(t *testing.T) {
			manifest := fmt.Sprintf(`{"api":2,"id":"telnet","name":"Telnet","version":"1","permissions":["kv"%s],"backend":{"type":"wazero","entry":"backend.wasm","abi":1},"contributes":{"channels":[{"id":"local","driver":"telnet","listen":%q}]}}`, test.permissions, test.listen)
			_, err := NewStore(t.TempDir()).Install(archive(t, map[string]string{"manifest.json": manifest, "backend.wasm": string(wasm)}))
			if test.name == "valid" && err != nil {
				t.Fatal(err)
			}
			if test.name != "valid" && err == nil {
				t.Fatal("invalid channel was accepted")
			}
		})
	}
}

func TestChannelCatalogFollowsEnablement(t *testing.T) {
	wasm, err := os.ReadFile(filepath.Join("..", "..", "examples", "extensions", "telnet", "backend.wasm"))
	if err != nil {
		t.Fatal(err)
	}
	manifest := `{"api":2,"id":"telnet","name":"Telnet","version":"1","permissions":["channels.listen"],"backend":{"type":"wazero","entry":"backend.wasm","abi":1},"contributes":{"channels":[{"id":"local","driver":"telnet","listen":"127.0.0.1:2323"}]}}`
	home := t.TempDir()
	store := NewStore(home)
	entry, err := store.Install(archive(t, map[string]string{"manifest.json": manifest, "backend.wasm": string(wasm)}))
	if err != nil {
		t.Fatal(err)
	}
	disabled := ChannelsFingerprint(home)
	if ChannelsEnabled(home) {
		t.Fatal("disabled package opened a channel")
	}
	if _, err := store.SetEnabled(entry.ID, entry.SHA256, true); err != nil {
		t.Fatal(err)
	}
	if !ChannelsEnabled(home) || ChannelsAddress(home) != "127.0.0.1:2323" || ChannelsFingerprint(home) == disabled {
		t.Fatal("enabled channel is missing from the supervisor fingerprint")
	}
}

func TestTelnetExtensionChannelInvokesBackendAndSession(t *testing.T) {
	probe, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := probe.Addr().String()
	if err := probe.Close(); err != nil {
		t.Fatal(err)
	}
	wasm, err := os.ReadFile(filepath.Join("..", "..", "examples", "extensions", "telnet", "backend.wasm"))
	if err != nil {
		t.Fatal(err)
	}
	manifest := fmt.Sprintf(`{"api":2,"id":"telnet","name":"Telnet","version":"1","permissions":["channels.listen"],"backend":{"type":"wazero","entry":"backend.wasm","abi":1},"contributes":{"channels":[{"id":"local","driver":"telnet","listen":%q}]}}`, address)
	home := t.TempDir()
	store := NewStore(home)
	entry, err := store.Install(archive(t, map[string]string{"manifest.json": manifest, "backend.wasm": string(wasm)}))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.SetEnabled(entry.ID, entry.SHA256, true); err != nil {
		t.Fatal(err)
	}
	runtime, err := NewRuntime(home)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = runtime.Close(context.Background()) }()
	delegate := channelDelegateFunc(func(ctx context.Context, entry Entry, channel ChannelManifest, peer, text string) (string, error) {
		response, err := runtime.InvokeSession(ctx, entry, "channel.message", SessionContext{ID: "sess_ext_test"}, map[string]any{"channel": entry.ID + "/" + channel.ID, "peer": peer, "text": text}, nil)
		if err != nil {
			return "", err
		}
		var action struct {
			Prompt bool `json:"prompt"`
		}
		if err := json.Unmarshal(response, &action); err != nil || !action.Prompt {
			return "", fmt.Errorf("channel did not request a prompt: %s (%v)", response, err)
		}
		return "agent response: " + text, nil
	})
	ctx, cancel := context.WithCancel(context.Background())
	ready := make(chan struct{})
	done := make(chan error, 1)
	go func() { done <- ServeChannels(ctx, home, delegate, func() { close(ready) }) }()
	select {
	case <-ready:
	case <-time.After(5 * time.Second):
		t.Fatal("channel did not start")
	}
	connection, err := net.DialTimeout("tcp", address, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = connection.Close() }()
	if err := connection.SetDeadline(time.Now().Add(10 * time.Second)); err != nil {
		t.Fatal(err)
	}
	reader := bufio.NewReader(connection)
	if _, err := reader.ReadString('\n'); err != nil {
		t.Fatal(err)
	}
	if _, err := connection.Write([]byte{255, 251, 1}); err != nil {
		t.Fatal(err)
	}
	if _, err := connection.Write([]byte("hello over telnet\r\n")); err != nil {
		t.Fatal(err)
	}
	answer, err := reader.ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(answer) != "agent response: hello over telnet" {
		t.Fatalf("answer: %q", answer)
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("channel did not stop")
	}
}
