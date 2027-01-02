package config

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func TestSwarmRemoteEvalsYAMLOnly(t *testing.T) {
	for _, enabled := range []bool{false, true} {
		var current Config
		source := "swarm:\n  allow_remote_evals: " + map[bool]string{false: "false", true: "true"}[enabled] + "\n"
		if err := yaml.Unmarshal([]byte(source), &current); err != nil {
			t.Fatal(err)
		}
		field := reflect.ValueOf(current.Swarm).FieldByName("AllowRemoteEvals")
		if !field.IsValid() || field.Kind() != reflect.Bool || field.Bool() != enabled {
			t.Fatalf("YAML allow_remote_evals=%v did not load", enabled)
		}
		raw, err := json.Marshal(ConfigToJSONDTO(&current))
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(raw), "allow_remote_evals") {
			t.Fatal("privileged setting exposed through JSON DTO")
		}
		for _, payload := range []string{`{"swarm":{}}`, `{"swarm":{"allow_remote_evals":true}}`, `{"swarm":{"allow_remote_evals":false}}`} {
			next, err := ParseConfigJSONPreservingSecrets([]byte(payload), Paths{}, &current)
			if err != nil {
				t.Fatal(err)
			}
			if got := reflect.ValueOf(next.Swarm).FieldByName("AllowRemoteEvals").Bool(); got != enabled {
				t.Fatalf("payload %s changed privileged setting to %v", payload, got)
			}
		}
	}
	cfg, err := ParseAndValidateConfigJSON([]byte(`{"swarm":{"allow_remote_evals":true}}`), Paths{})
	if err != nil {
		t.Fatal(err)
	}
	if reflect.ValueOf(cfg.Swarm).FieldByName("AllowRemoteEvals").Bool() {
		t.Fatal("JSON enabled privileged setting without current config")
	}
}
