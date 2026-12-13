package llm

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/cucumber/godog"
)

func TestGrokProviderFeature(t *testing.T) {
	var (
		auth    string
		version string
		before  []byte
		path    string
	)
	suite := godog.TestSuite{
		ScenarioInitializer: func(sc *godog.ScenarioContext) {
			sc.Step(`^a grok provider whose CLI login is still fresh$`, func() {
				path = writeGrokAuth(t, "access-1", "refresh-1", time.Now().Add(time.Hour).UTC().Format(time.RFC3339Nano))
				raw, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				before = raw
				auth, version = "", ""
			})
			sc.Step(`^a completion is requested$`, func() error {
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					auth = r.Header.Get("Authorization")
					version = r.Header.Get(grokVersionHeader)
					w.Header().Set("Content-Type", "application/json")
					_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}]}`))
				}))
				defer srv.Close()
				restore := setGrokEnv(srv.URL, path, "1.2.3")
				defer restore()
				p, err := NewProvider(ProviderInput{Type: "grok", Name: "grok", Model: "grok-4.7"})
				if err != nil {
					return err
				}
				_, err = p.Complete(context.Background(), []Message{{Role: RoleUser, Content: "hi"}}, nil)
				return err
			})
			sc.Step(`^the request carries the client version and the login bearer$`, func() error {
				if auth != "Bearer access-1" || version != "1.2.3" {
					return fmt.Errorf("authorization or version header mismatch")
				}
				return nil
			})
			sc.Step(`^the auth file is unchanged$`, func() error {
				after, err := os.ReadFile(path)
				if err != nil {
					return err
				}
				if string(after) != string(before) {
					return fmt.Errorf("auth file changed")
				}
				return nil
			})
		},
		Options: &godog.Options{Format: "pretty", Paths: []string{"../../features/grok_provider.feature"}, TestingT: t},
	}
	if suite.Run() != 0 {
		t.Fatal("grok provider feature failed")
	}
}

func setGrokEnv(base, auth, version string) func() {
	prev := map[string]string{}
	set := func(k, v string) {
		prev[k] = os.Getenv(k)
		_ = os.Setenv(k, v)
	}
	set("CODDY_GROK_BASE_URL", base)
	set("CODDY_GROK_AUTH_FILE", auth)
	set("CODDY_GROK_CLIENT_VERSION", version)
	return func() {
		for k, v := range prev {
			_ = os.Setenv(k, v)
		}
	}
}
