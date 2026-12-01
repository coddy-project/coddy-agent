package extensions_test

import (
	"archive/zip"
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/EvilFreelancer/coddy-agent/internal/extensions"
	"github.com/EvilFreelancer/coddy-agent/internal/tooling"
	"github.com/cucumber/godog"
)

type channelDelegateFunc func(context.Context, extensions.Entry, extensions.ChannelManifest, string, string) (string, error)

func (f channelDelegateFunc) HandleChannel(ctx context.Context, entry extensions.Entry, channel extensions.ChannelManifest, peer, text string) (string, error) {
	return f(ctx, entry, channel, peer, text)
}

func TestWASMExtensionsV2Feature(t *testing.T) {
	var home string
	var result string
	var modes []extensions.ModeInfo
	var channelAddress, channelAnswer string
	var channelPrompted bool
	var channelCancel context.CancelFunc
	var channelDone chan error
	var channelConn net.Conn
	suite := godog.TestSuite{Name: "extensions_v2", Options: &godog.Options{Format: "progress", Paths: []string{"../../features/extensions_v2.feature"}, TestingT: t}, ScenarioInitializer: func(sc *godog.ScenarioContext) {
		sc.Before(func(ctx context.Context, _ *godog.Scenario) (context.Context, error) {
			home = t.TempDir()
			channelAnswer, channelPrompted = "", false
			return ctx, nil
		})
		sc.After(func(ctx context.Context, _ *godog.Scenario, _ error) (context.Context, error) {
			if channelCancel != nil {
				channelCancel()
				channelCancel = nil
			}
			if channelConn != nil {
				_ = channelConn.Close()
				channelConn = nil
			}
			if channelDone != nil {
				select {
				case err := <-channelDone:
					if err != nil {
						return ctx, err
					}
				case <-time.After(5 * time.Second):
					return ctx, fmt.Errorf("channel did not stop")
				}
				channelDone = nil
			}
			return ctx, nil
		})
		sc.Step(`^an enabled v2 extension with a WASM backend$`, func() error {
			wasm, err := os.ReadFile(filepath.Join("testdata", "echo.wasm"))
			if err != nil {
				return err
			}
			manifest := `{"api":2,"id":"demo","name":"Demo","version":"1","backend":{"type":"wazero","entry":"backend.wasm","abi":1},"contributes":{"tools":[{"name":"demo_echo","description":"Echo through WASM","input_schema":{"type":"object"},"modes":["demo/review"],"effect":"read","requires_permission":false}],"modes":[{"id":"demo/review","base":"ask","tools":["demo_echo"]}]}}`
			var archive bytes.Buffer
			writer := zip.NewWriter(&archive)
			for name, body := range map[string]string{"manifest.json": manifest, "backend.wasm": string(wasm)} {
				file, err := writer.Create(name)
				if err != nil {
					return err
				}
				if _, err := file.Write([]byte(body)); err != nil {
					return err
				}
			}
			if err := writer.Close(); err != nil {
				return err
			}
			store := extensions.NewStore(home)
			row, err := store.Install(archive.Bytes())
			if err != nil {
				return err
			}
			_, err = store.SetEnabled(row.ID, row.SHA256, true)
			return err
		})
		sc.Step(`^its contributed tool is called through the tool registry$`, func() error {
			registry := tooling.NewRegistry()
			if _, err := extensions.RegisterTools(registry, home, nil); err != nil {
				return err
			}
			var err error
			result, err = registry.Execute(context.Background(), "demo_echo", `{}`, &tooling.Env{})
			return err
		})
		sc.Step(`^the WASM response reaches the tool result$`, func() error {
			if result != "hello from wasm" {
				return fmt.Errorf("result = %q", result)
			}
			return nil
		})
		sc.Step(`^its custom mode is advertised alongside the built-in modes$`, func() error {
			modes = extensions.ListModes(home)
			seen := map[string]bool{}
			for _, mode := range modes {
				seen[mode.ID] = true
			}
			for _, id := range []string{"agent", "plan", "ask", "demo/review"} {
				if !seen[id] {
					return fmt.Errorf("mode %s is missing", id)
				}
			}
			return nil
		})

		sc.Step(`^an enabled extension with a loopback Telnet channel$`, func() error {
			probe, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				return err
			}
			channelAddress = probe.Addr().String()
			if err := probe.Close(); err != nil {
				return err
			}
			wasm, err := os.ReadFile(filepath.Join("..", "..", "examples", "extensions", "telnet", "backend.wasm"))
			if err != nil {
				return err
			}
			manifest := fmt.Sprintf(`{"api":2,"id":"telnet","name":"Telnet","version":"1","permissions":["channels.listen"],"backend":{"type":"wazero","entry":"backend.wasm","abi":1},"contributes":{"channels":[{"id":"local","driver":"telnet","listen":%q}]}}`, channelAddress)
			var archive bytes.Buffer
			writer := zip.NewWriter(&archive)
			for name, body := range map[string]string{"manifest.json": manifest, "backend.wasm": string(wasm)} {
				file, err := writer.Create(name)
				if err != nil {
					return err
				}
				if _, err := file.Write([]byte(body)); err != nil {
					return err
				}
			}
			if err := writer.Close(); err != nil {
				return err
			}
			store := extensions.NewStore(home)
			entry, err := store.Install(archive.Bytes())
			if err != nil {
				return err
			}
			_, err = store.SetEnabled(entry.ID, entry.SHA256, true)
			return err
		})
		sc.Step(`^a client sends a prompt through that channel$`, func() error {
			runtime, err := extensions.NewRuntime(home)
			if err != nil {
				return err
			}
			defer func() { _ = runtime.Close(context.Background()) }()
			delegate := channelDelegateFunc(func(ctx context.Context, entry extensions.Entry, channel extensions.ChannelManifest, peer, text string) (string, error) {
				response, err := runtime.InvokeSession(ctx, entry, "channel.message", extensions.SessionContext{ID: "sess_ext_bdd"}, map[string]any{"channel": entry.ID + "/" + channel.ID, "peer": peer, "text": text}, nil)
				if err != nil {
					return "", err
				}
				var action struct {
					Prompt bool `json:"prompt"`
				}
				if err := json.Unmarshal(response, &action); err != nil {
					return "", err
				}
				channelPrompted = action.Prompt
				return "session answer: " + text, nil
			})
			ctx, cancel := context.WithCancel(context.Background())
			channelCancel = cancel
			ready := make(chan struct{})
			channelDone = make(chan error, 1)
			go func() { channelDone <- extensions.ServeChannels(ctx, home, delegate, func() { close(ready) }) }()
			select {
			case <-ready:
			case <-time.After(5 * time.Second):
				return fmt.Errorf("channel did not start")
			}
			channelConn, err = net.DialTimeout("tcp", channelAddress, 5*time.Second)
			if err != nil {
				return err
			}
			if err := channelConn.SetDeadline(time.Now().Add(10 * time.Second)); err != nil {
				return err
			}
			reader := bufio.NewReader(channelConn)
			if _, err := reader.ReadString('\n'); err != nil {
				return err
			}
			if _, err := channelConn.Write([]byte("hello from telnet\r\n")); err != nil {
				return err
			}
			channelAnswer, err = reader.ReadString('\n')
			return err
		})
		sc.Step(`^the WASM backend asks for a session prompt$`, func() error {
			if !channelPrompted {
				return fmt.Errorf("backend did not request a prompt")
			}
			return nil
		})
		sc.Step(`^the session answer returns over the same connection$`, func() error {
			if strings.TrimSpace(channelAnswer) != "session answer: hello from telnet" {
				return fmt.Errorf("answer = %q", channelAnswer)
			}
			return nil
		})
	}}
	if suite.Run() != 0 {
		t.Fatal("WASM extensions v2 feature failed")
	}
}
