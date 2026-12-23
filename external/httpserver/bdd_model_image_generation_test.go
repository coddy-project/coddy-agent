//go:build http

package httpserver

import (
	"fmt"
	"io"
	"net/http"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/cucumber/godog"
	"github.com/tidwall/gjson"
)

func TestModelImageGenerationCapabilityFeature(t *testing.T) {
	suite := godog.TestSuite{
		Name: "model-image-generation-capability",
		ScenarioInitializer: func(sc *godog.ScenarioContext) {
			var base string
			var rows [2]gjson.Result
			sc.Step(`^a "([^"]+)" model with image_generation set to (true|false)$`, func(provider, enabled string) {
				cfg := &config.Config{
					Paths:     config.Paths{Home: t.TempDir(), CWD: t.TempDir()},
					Providers: []config.ProviderConfig{{Name: "test", Type: provider, APIKey: "test"}},
					Models:    []config.ModelEntry{{Model: "test/model", ImageGeneration: enabled == "true"}},
				}
				cfg.Agent.Model = "test/model"
				base = newProviderModelsServer(t, cfg).URL
			})
			sc.Step(`^a client lists and retrieves the model$`, func() error {
				for i, path := range []string{"/v1/models", "/v1/models/test/model"} {
					res, err := http.Get(base + path)
					if err != nil {
						return err
					}
					raw, err := io.ReadAll(res.Body)
					_ = res.Body.Close()
					if err != nil {
						return err
					}
					if res.StatusCode != http.StatusOK {
						return fmt.Errorf("%s: %s: %s", path, res.Status, raw)
					}
					rows[i] = gjson.ParseBytes(raw)
				}
				rows[0] = rows[0].Get(`data.#(id=="test/model")`)
				return nil
			})
			sc.Step(`^both responses advertise image generation as (true|false)$`, func(want string) error {
				for i, row := range rows {
					if row.Get("id").String() != "test/model" || row.Get("image_generation").Bool() != (want == "true") {
						return fmt.Errorf("response %d: want test/model image_generation=%s, got %s", i, want, row.Raw)
					}
				}
				return nil
			})
		},
		Options: &godog.Options{Format: "pretty", Paths: []string{"../../features/model_image_generation_capability.feature"}, TestingT: t, Strict: true},
	}
	if suite.Run() != 0 {
		t.Fatal("model image generation capability feature failed")
	}
}
