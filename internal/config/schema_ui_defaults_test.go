package config

import (
	"bytes"
	"slices"
	"strings"
	"testing"
)

func TestUISchemaToolDefaults(t *testing.T) {
	t.Setenv(WebSearchBraveAPIKeyEnv, "brave-secret-marker")
	t.Setenv(WebSearchDeepSeekAPIKeyEnv, "deepseek-secret-marker")
	raw, err := UISchemaJSON()
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(raw, []byte("secret-marker")) {
		t.Fatal("UI schema includes a search credential")
	}
	root := UISchemaMap()
	defaultAt := func(path string) any {
		node := root
		for _, key := range strings.Split(path, ".") {
			props, _ := node["properties"].(map[string]any)
			node, _ = props[key].(map[string]any)
		}
		return node["default"]
	}
	var tools Tools
	bg := tools.Background.Resolved()
	search := tools.WebSearch.ToolSettings()
	engines, _ := defaultAt("tools.websearch.engines").([]any)
	if !slices.EqualFunc(engines, search.Engines, func(a any, b string) bool { return a == b }) {
		t.Errorf("tools.websearch.engines default = %v, want %v", engines, search.Engines)
	}
	pub := tools.PreviewPublish.ToolSettings("")
	want := map[string]any{
		"background.enable":                  tools.Background.ResolvedEnabled(),
		"background.max_concurrent":          float64(bg.MaxConcurrent),
		"background.default_timeout_seconds": float64(bg.DefaultTimeoutSeconds),
		"background.max_timeout_seconds":     float64(bg.MaxTimeoutSeconds),
		"background.output_buffer_bytes":     float64(bg.OutputBufferBytes),
		"canvas.enable":                      tools.Canvas.ResolvedEnabled(),
		"canvas.allow_cdn":                   slices.Contains(tools.Canvas.Sources(), CanvasCDNSources[0]),
		"canvas.project_trust":               tools.Canvas.ResolvedProjectTrust(),
		"preview_server.enable":              tools.PreviewServer.ResolvedEnabled(),
		"preview_server.host":                tools.PreviewServer.ToolSettings().Host,
		"preview_publish.host":               tools.PreviewPublish.ResolvedHost(),
		"preview_publish.port":               float64(tools.PreviewPublish.ResolvedPort()),
		"preview_publish.ttl_seconds":        float64(pub.TTLSeconds),
		"preview_publish.max_bytes":          float64(pub.MaxBytes),
		"websearch.engine_timeout_seconds":   float64(search.EngineTimeoutSeconds),
		"websearch.total_timeout_seconds":    float64(search.TotalTimeoutSeconds),
		"websearch.max_concurrent_engines":   float64(search.MaxConcurrentEngines),
		"websearch.snippet_chars":            float64(search.SnippetChars),
		"websearch.cache_ttl_seconds":        float64(search.CacheTTLSeconds),
	}
	for name, limit := range tools.OutputLimits.AsMap() {
		if name == "" {
			name = "default"
		}
		want["output_limits."+name] = float64(limit)
	}
	for path, expected := range want {
		if got := defaultAt("tools." + path); got != expected {
			t.Errorf("tools.%s default = %v, want %v", path, got, expected)
		}
	}
	if defaultAt("gateways.telegram.mini_app.menu_button") != true {
		t.Error("Telegram menu button should default to on")
	}
}
