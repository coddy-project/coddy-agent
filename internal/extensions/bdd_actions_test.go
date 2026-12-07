package extensions_test

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/EvilFreelancer/coddy-agent/internal/acp"
	"github.com/EvilFreelancer/coddy-agent/internal/extensions"
	"github.com/cucumber/godog"
)

func actionArchive(t *testing.T, manifest string, wasm []byte) []byte {
	t.Helper()
	var archive bytes.Buffer
	writer := zip.NewWriter(&archive)
	for name, body := range map[string]string{"manifest.json": manifest, "backend.wasm": string(wasm)} {
		file, err := writer.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := file.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	return archive.Bytes()
}

func TestExtensionActionsFeature(t *testing.T) {
	var home string
	var entry extensions.Entry
	var response json.RawMessage
	var transformed string
	var runtime *extensions.Runtime
	var transformer *extensions.StreamTransformer
	suite := godog.TestSuite{Name: "extension_actions", Options: &godog.Options{Format: "progress", Paths: []string{"../../features/extension_actions.feature"}, TestingT: t}, ScenarioInitializer: func(sc *godog.ScenarioContext) {
		sc.Before(func(ctx context.Context, _ *godog.Scenario) (context.Context, error) {
			home = t.TempDir()
			response, transformed = nil, ""
			transformer = nil
			return ctx, nil
		})
		sc.After(func(ctx context.Context, _ *godog.Scenario, _ error) (context.Context, error) {
			if transformer != nil {
				_ = transformer.Close(context.Background())
				transformer = nil
			}
			if runtime != nil {
				_ = runtime.Close(context.Background())
				runtime = nil
			}
			return ctx, nil
		})
		install := func(fixture, manifest string) error {
			wasm, err := os.ReadFile(filepath.Join("testdata", fixture))
			if err != nil {
				return err
			}
			store := extensions.NewStore(home)
			var err2 error
			entry, err2 = store.Install(actionArchive(t, manifest, wasm))
			if err2 != nil {
				return err2
			}
			_, err2 = store.SetEnabled(entry.ID, entry.SHA256, true)
			if err2 != nil {
				return err2
			}
			runtime, err2 = extensions.NewRuntime(home)
			return err2
		}
		sc.Step(`^an enabled extension allowed to call read$`, func() error {
			return install("call_tool.wasm", `{"api":2,"id":"caller","name":"Caller","version":"1","permissions":["tools.call"],"grants":{"tools":{"allow":["read"]}},"backend":{"type":"wazero","entry":"backend.wasm","abi":1}}`)
		})
		sc.Step(`^its backend calls read with a path parameter$`, func() error {
			host := &extensions.LocalHost{Home: home, CallTool: func(_ context.Context, owner, name string, arguments json.RawMessage) (json.RawMessage, error) {
				if owner != entry.ID || name != "read" || !bytes.Contains(arguments, []byte(`"path":"go.mod"`)) {
					return nil, fmt.Errorf("wrong tool call: %s %s %s", owner, name, arguments)
				}
				return json.RawMessage(`{"content":"module fixture"}`), nil
			}}
			var err error
			response, err = runtime.InvokeSession(context.Background(), entry, "test", extensions.SessionContext{ID: "sess_bdd_tool"}, nil, host)
			return err
		})
		sc.Step(`^the tool result reaches the WASM backend$`, func() error {
			if !bytes.Contains(response, []byte("module fixture")) {
				return fmt.Errorf("response: %s", response)
			}
			return nil
		})
		sc.Step(`^an enabled extension allowed to ask questions$`, func() error {
			return install("ask_question.wasm", `{"api":2,"id":"asker","name":"Asker","version":"1","permissions":["questions.ask","questions.answer"],"backend":{"type":"wazero","entry":"backend.wasm","abi":1}}`)
		})
		sc.Step(`^its backend asks whether to continue$`, func() error {
			events, unsubscribe := extensions.EventBusForHome(home).Subscribe()
			defer unsubscribe()
			done := make(chan error, 1)
			go func() {
				var err error
				response, err = runtime.InvokeSession(context.Background(), entry, "test", extensions.SessionContext{ID: "sess_bdd_question"}, nil, &extensions.LocalHost{Home: home})
				done <- err
			}()
			for {
				select {
				case event := <-events:
					if event.Type != "question.asked" {
						continue
					}
					var payload struct {
						RequestID string `json:"request_id"`
					}
					if err := json.Unmarshal(event.Data, &payload); err != nil {
						return err
					}
					if err := extensions.QuestionBrokerForHome(home).Answer(entry.ID, "sess_bdd_question", payload.RequestID, json.RawMessage(`{"answers":[["yes"]]}`)); err != nil {
						return err
					}
				case err := <-done:
					return err
				case <-time.After(5 * time.Second):
					return context.DeadlineExceeded
				}
			}
		})
		sc.Step(`^the user's answer reaches the WASM backend$`, func() error {
			if !bytes.Contains(response, []byte(`"yes"`)) {
				return fmt.Errorf("response: %s", response)
			}
			return nil
		})
		sc.Step(`^an enabled extension with a message transformer$`, func() error {
			return install("transform.wasm", `{"api":2,"id":"redactor","name":"Redactor","version":"1","permissions":["messages.transform"],"backend":{"type":"wazero","entry":"backend.wasm","abi":1},"contributes":{"message_transform":true}}`)
		})
		sc.Step(`^assistant text passes through the transformer$`, func() error {
			var err error
			transformer, err = runtime.NewStreamTransformer(context.Background(), entry)
			if err != nil {
				return err
			}
			session := extensions.SessionContext{ID: "sess_bdd_transform", CWD: t.TempDir(), Mode: "agent"}
			if _, err := transformer.Call(context.Background(), "message.transform_begin", session, map[string]any{"message_id": "msg_bdd"}); err != nil {
				return err
			}
			for _, operation := range []string{"message.transform_delta", "message.transform_end"} {
				response, err = transformer.Call(context.Background(), operation, session, map[string]any{"message_id": "msg_bdd", "delta": "original", "text": transformed})
				if err != nil {
					return err
				}
				var result struct {
					Patches []acp.MessagePatch `json:"patches"`
				}
				if err := json.Unmarshal(response, &result); err != nil {
					return err
				}
				transformed, err = extensions.ApplyMessagePatches(transformed, result.Patches)
				if err != nil {
					return err
				}
			}
			return nil
		})
		sc.Step(`^the transformed text is the one retained for every surface$`, func() error {
			if transformed != "transformed" {
				return fmt.Errorf("text = %q", transformed)
			}
			return nil
		})
	}}
	if suite.Run() != 0 {
		t.Fatal("extension actions feature failed")
	}
}
