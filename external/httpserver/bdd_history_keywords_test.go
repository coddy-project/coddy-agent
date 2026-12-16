//go:build http && swarm

package httpserver

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/external/swarm"
	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
	swarmdto "github.com/EvilFreelancer/coddy-agent/internal/swarm"
	"github.com/cucumber/godog"
)

func TestHistoryKeywordsFeature(t *testing.T) {
	mgr, node, _ := testHTTPServerPersist(t)
	agent := httptest.NewServer(node.Handler())
	defer agent.Close()
	cfg := &config.Config{}
	cfg.Swarm.Host = "127.0.0.1"
	cfg.Swarm.AuthToken = "client"
	cfg.Swarm.PairingTokens = []string{"pair"}
	relay, err := swarm.New(cfg, slog.Default())
	if err != nil {
		t.Fatal(err)
	}
	defer relay.Close()
	if _, err := relay.Registry().Register(swarmdto.RegisterRequest{Name: "worker", Kind: swarmdto.KindAgent, Transport: swarmdto.TransportDirect, AdvertiseURL: agent.URL, InstanceUUID: "uuid-worker", Token: "token"}); err != nil {
		t.Fatal(err)
	}
	var response *httptest.ResponseRecorder
	suite := godog.TestSuite{ScenarioInitializer: func(sc *godog.ScenarioContext) {
		sc.Step(`^a conversation about deployment, an archived copy and a partial match$`, func() error {
			for _, id := range []string{"sess_work", "sess_old", "sess_partial"} {
				dir, err := mgr.FileStore().EnsureLayout(id)
				if err != nil {
					return err
				}
				st := &session.State{ID: id, CWD: t.TempDir(), Mode: session.ModeAgent, SessionDir: dir}
				st.SetTitlePinned("PostgreSQL deployment")
				st.SetArchived(id == "sess_old")
				st.AddMessage(llm.Message{Role: llm.RoleUser, Content: "Начнём"})
				st.AddMessage(llm.Message{Role: llm.RoleUser, Content: "Как провести миграцию?"})
				if id != "sess_partial" {
					st.AddMessage(llm.Message{Role: llm.RoleAssistant, Content: "Предусмотрите откат"})
				}
				if err := mgr.FileStore().Save(st); err != nil {
					return err
				}
			}
			return nil
		})
		sc.Step(`^the saved search text includes the late reply$`, func() error {
			data, err := os.ReadFile(filepath.Join(mgr.FileStore().SessionPath("sess_work"), "search.txt"))
			if err != nil {
				return err
			}
			if !strings.Contains(string(data), "предусмотрите откат") {
				return fmt.Errorf("missing reply in search text")
			}
			return nil
		})
		sc.Step(`^I search (History|the swarm|the archive) for "([^"]*)"$`, func(scope, q string) error {
			handler, path := node.Handler(), "/coddy/sessions?q="+url.QueryEscape(q)
			switch scope {
			case "the swarm":
				handler, path = relay.Handler(), "/swarm/sessions?q="+url.QueryEscape(q)
			case "the archive":
				path += "&archived=only"
			}
			req := httptest.NewRequest(http.MethodGet, path, nil)
			req.Header.Set("Authorization", "Bearer client")
			response = httptest.NewRecorder()
			handler.ServeHTTP(response, req)
			if response.Code != http.StatusOK {
				return fmt.Errorf("status %d: %s", response.Code, response.Body.String())
			}
			return nil
		})
		sc.Step(`^only "([^"]*)" is listed without message text$`, func(id string) error {
			var body struct {
				Sessions []struct {
					ID string `json:"id"`
				} `json:"sessions"`
			}
			if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
				return err
			}
			if len(body.Sessions) != 1 || body.Sessions[0].ID != id || strings.Contains(response.Body.String(), "Предусмотрите") {
				return fmt.Errorf("expected only %s, got %s", id, response.Body.String())
			}
			return nil
		})
	}, Options: &godog.Options{Format: "progress", Paths: []string{"../../features/history_keywords.feature"}, TestingT: t}}
	if suite.Run() != 0 {
		t.Fatal("feature failed")
	}
}
