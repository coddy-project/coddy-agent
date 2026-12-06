//go:build http && swarm

package httpserver

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/tidwall/gjson"

	swarmserver "github.com/EvilFreelancer/coddy-agent/external/swarm"
	"github.com/EvilFreelancer/coddy-agent/internal/acp"
	"github.com/EvilFreelancer/coddy-agent/internal/agent"
	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	"github.com/EvilFreelancer/coddy-agent/internal/llm/acptest"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
	swarmdto "github.com/EvilFreelancer/coddy-agent/internal/swarm"
)

func TestSwarmMountSelectsCursorACPModel(t *testing.T) {
	t.Setenv(llm.ACPDepthEnv, "")
	workspace, home := t.TempDir(), t.TempDir()
	logPath := filepath.Join(home, "acp.log")
	cmd, args := acptest.Command(t, acptest.Script{
		Log: logPath, Models: []string{"small", "large"}, LegacyModels: true, Close: true,
		Turns: []acptest.Turn{{Echo: true}},
	})
	t.Cleanup(llm.StopACPAgents)
	cfg := &config.Config{
		Paths:      config.Paths{Home: home, CWD: workspace},
		HTTPServer: config.HTTPServerConfig{AuthToken: "fixture-node"},
		Providers: []config.ProviderConfig{{Name: "cursor", Type: "cursor", ACP: &config.ACPProviderConfig{
			Command: cmd, Args: args,
		}}},
		Models: []config.ModelEntry{{Model: "cursor/small"}, {Model: "cursor/large"}},
		Agent:  config.Agent{Model: "cursor/small"},
	}
	log := slog.New(slog.DiscardHandler)
	mgr := session.NewManager(cfg, noopSender{}, func(ctx context.Context, st *session.State, prompt []acp.ContentBlock, snd acp.UpdateSender) (string, error) {
		return agent.NewAgent(cfg, st, snd, log).Run(ctx, prompt)
	}, log, workspace, &session.FileStore{Root: filepath.Join(home, "sessions")})
	server := New(cfg, mgr, log, workspace)
	t.Cleanup(server.Drain)
	node := httptest.NewServer(server.Handler())
	t.Cleanup(node.Close)

	relayCfg := &config.Config{Paths: config.Paths{Home: t.TempDir()}}
	relayCfg.Swarm.Host = "127.0.0.1"
	relayCfg.Swarm.AuthToken = "fixture-relay"
	relayCfg.Swarm.PairingTokens = []string{"fixture-pairing"}
	relay, err := swarmserver.New(relayCfg, log)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(relay.Close)
	front := httptest.NewServer(relay.Handler())
	t.Cleanup(front.Close)

	request := func(method, path, token, body string) string {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		req, err := http.NewRequestWithContext(ctx, method, front.URL+path, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+token)
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		res, err := front.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = res.Body.Close() }()
		raw, err := io.ReadAll(res.Body)
		if err != nil {
			t.Fatal(err)
		}
		if res.StatusCode != http.StatusOK {
			t.Fatalf("%s %s: %s: %s", method, path, res.Status, raw)
		}
		return string(raw)
	}
	request(http.MethodPost, "/swarm/register", "fixture-pairing",
		`{"name":"cursor-node","kind":"agent","transport":"direct","advertise_url":"`+node.URL+`","instance_uuid":"fixture-node-id","token":"fixture-node"}`)
	mount := swarmdto.MountPath + "cursor-node"
	catalog := request(http.MethodGet, mount+"/v1/models", "fixture-relay", "")
	if !gjson.Get(catalog, `data.#(id=="cursor/large").id`).Exists() {
		t.Fatalf("mounted catalog does not list cursor/large: %s", catalog)
	}
	events := request(http.MethodPost, mount+"/v1/responses", "fixture-relay",
		`{"model":"agent","stream":true,"input":"mounted Cursor prompt","metadata":{"surface":"webui","model":"cursor/large"}}`)
	if !strings.Contains(events, "data: [DONE]\n") || !strings.Contains(events, `"content":"echo: mounted Cursor prompt`) ||
		!strings.Contains(events, `"model":"cursor/large"`) {
		t.Fatalf("mounted turn did not complete with the ACP reply: %s", events)
	}

	received := acptest.ReadLog(t, logPath)
	models := acptest.Methods(received, "session/set_model")
	prompts := acptest.Methods(received, "session/prompt")
	if len(models) != 1 || gjson.GetBytes(models[0].Params, "modelId").String() != "large" {
		t.Fatalf("fake Cursor ACP did not select large: %+v", models)
	}
	if len(prompts) != 1 || !gjson.GetBytes(prompts[0].Params, `prompt.#(text=="mounted Cursor prompt").text`).Exists() {
		t.Fatalf("fake Cursor ACP did not receive the mounted prompt: %+v", prompts)
	}
	if gjson.GetBytes(models[0].Params, "sessionId").String() != gjson.GetBytes(prompts[0].Params, "sessionId").String() {
		t.Fatal("ACP selected the model and received the prompt on different sessions")
	}
}
