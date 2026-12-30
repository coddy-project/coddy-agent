package config

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/credentials"
)

func TestCredentialDTOReferencePreservation(t *testing.T) {
	current := &Config{
		Providers: []ProviderConfig{{Name: "primary", Type: "openai", APIBase: "https://provider.example/v1", APIKeyRef: "provider-ref"}},
		HTTPServer: HTTPServerConfig{Remotes: []HTTPRemote{
			{Name: "first", URL: "https://first.example", TokenRef: "first-ref"},
			{Name: "second", URL: "https://second.example", TokenRef: "second-ref"},
		}},
	}
	const input = `{"providers":[{"name":"primary","type":"openai","api_base":"https://provider.example/v1","api_key":"  ","api_key_ref":"untrusted","api_key_configured":false}],"httpserver":{"remotes":[{"name":"second","url":"https://second.example","token_ref":"untrusted","token_route":"untrusted"},{"name":"first","url":"https://other.example","token_configured":true}]}}`
	var dto ConfigJSON
	if err := json.Unmarshal([]byte(input), &dto); err != nil {
		t.Fatal(err)
	}
	next := JSONDTOToConfig(&dto, Paths{})
	if next.Providers[0].APIKeyRef != "" || next.HTTPServer.Remotes[0].TokenRef != "" {
		t.Fatal("mapping accepted a JSON credential reference")
	}
	if err := preserveHostCredentialRefs(next, &dto, current); err != nil {
		t.Fatal(err)
	}
	if p := next.Providers[0]; p.APIKey != "" || p.APIKeyRef != "provider-ref" {
		t.Fatal("blank provider key did not preserve its reference")
	}
	if next.HTTPServer.Remotes[0].TokenRef != "second-ref" || next.HTTPServer.Remotes[1].TokenRef != "" {
		t.Fatal("remote references did not follow only their original destinations")
	}
}

func TestCredentialDTOClearAndReplacement(t *testing.T) {
	current := &Config{
		Providers:  []ProviderConfig{{Name: "primary", Type: "openai", APIKeyRef: "provider-ref"}},
		HTTPServer: HTTPServerConfig{Remotes: []HTTPRemote{{Name: "remote", URL: "https://remote.example", TokenRef: "remote-ref"}}},
	}
	for _, tc := range []struct {
		name     string
		provider ProviderJSON
		remote   HTTPRemoteJSON
		wantErr  string
	}{
		{name: "clear and replace", provider: ProviderJSON{ClearAPIKey: true}, remote: HTTPRemoteJSON{Token: "replacement"}},
		{name: "replace and clear", provider: ProviderJSON{APIKey: "replacement"}, remote: HTTPRemoteJSON{ClearToken: true}},
		{name: "provider conflict", provider: ProviderJSON{APIKey: "replacement", ClearAPIKey: true}, wantErr: "clear_api_key"},
		{name: "remote conflict", remote: HTTPRemoteJSON{Token: "replacement", ClearToken: true}, wantErr: "clear_token"},
		{name: "command prohibited", provider: ProviderJSON{APIKeyCommand: "helper"}, wantErr: "api_key_command"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.provider.Name, tc.provider.Type = "primary", "openai"
			tc.remote.Name, tc.remote.URL = "remote", "https://remote.example"
			dto := ConfigJSON{Providers: []ProviderJSON{tc.provider}, HTTPServer: HTTPServerJSON{Remotes: []HTTPRemoteJSON{tc.remote}}}
			next := JSONDTOToConfig(&dto, Paths{})
			err := preserveHostCredentialRefs(next, &dto, current)
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("expected %s error, got %v", tc.wantErr, err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if p := next.Providers[0]; p.APIKeyRef != "" || p.APIKey != tc.provider.APIKey {
				t.Fatal("provider did not clear its reference or keep its replacement")
			}
			if r := next.HTTPServer.Remotes[0]; r.TokenRef != "" || r.Token != tc.remote.Token {
				t.Fatal("remote did not clear its reference or keep its replacement")
			}
		})
	}
}

func TestCredentialDTODuplicateRemoteIdentity(t *testing.T) {
	remote := HTTPRemoteJSON{Name: "remote", URL: "https://remote.example"}
	dto := ConfigJSON{HTTPServer: HTTPServerJSON{Remotes: []HTTPRemoteJSON{remote, remote}}}
	if err := preserveHostCredentialRefs(JSONDTOToConfig(&dto, Paths{}), &dto, nil); err == nil {
		t.Fatal("accepted duplicate remote identity")
	}
	dto.HTTPServer.Remotes = []HTTPRemoteJSON{remote}
	current := &Config{HTTPServer: HTTPServerConfig{Remotes: []HTTPRemote{
		{Name: remote.Name, URL: remote.URL, TokenRef: "first-ref"},
		{Name: remote.Name, URL: remote.URL, TokenRef: "second-ref"},
	}}}
	if err := preserveHostCredentialRefs(JSONDTOToConfig(&dto, Paths{}), &dto, current); err == nil {
		t.Fatal("accepted ambiguous previous remote identity")
	}
}

func TestCredentialDTOReadback(t *testing.T) {
	host := new(credentials.Host)
	cfg := &Config{
		Paths: Paths{Credentials: host},
		Providers: []ProviderConfig{
			{Name: "configured", APIKeyRef: "provider-ref", APIKey: "provider-secret", APIKeyCommand: "provider-helper", host: host},
			{Name: "unconfigured"},
		},
		HTTPServer: HTTPServerConfig{Remotes: []HTTPRemote{
			{Name: "configured", URL: "https://example.com", TokenRef: "remote-ref", Token: "remote-secret", host: host},
			{Name: "unconfigured"},
		}},
	}
	dto := ConfigToJSONDTO(cfg)
	if !dto.HostCredentials || dto.HTTPServer.Remotes[0].TokenRoute != cfg.HTTPServer.Remotes[0].TokenRoute() || dto.HTTPServer.Remotes[0].TokenRoute == "" {
		t.Fatal("protected readback did not advertise host mode and the token route")
	}
	for i := range dto.Providers {
		p, r := dto.Providers[i], dto.HTTPServer.Remotes[i]
		if p.APIKeyConfigured == nil || *p.APIKeyConfigured != (i == 0) || r.TokenConfigured == nil || *r.TokenConfigured != (i == 0) {
			t.Fatalf("incorrect configured state on row %d", i)
		}
	}
	raw, err := json.Marshal(dto)
	if err != nil {
		t.Fatal(err)
	}
	for _, forbidden := range []string{`"api_key"`, `"api_key_command"`, `"token"`, `"api_key_ref"`, `"token_ref"`, "provider-secret", "provider-helper", "remote-secret", "provider-ref", "remote-ref"} {
		if strings.Contains(string(raw), forbidden) {
			t.Errorf("protected readback contains %q", forbidden)
		}
	}
	cfg.Paths.Credentials = nil
	dto = ConfigToJSONDTO(cfg)
	p, r := dto.Providers[0], dto.HTTPServer.Remotes[0]
	if dto.HostCredentials || p.APIKeyConfigured != nil || r.TokenConfigured != nil || r.TokenRoute != "" ||
		p.APIKey != "provider-secret" || p.APIKeyCommand != "provider-helper" || r.Token != "remote-secret" {
		t.Fatal("desktop readback changed")
	}
	parsed, err := ParseConfigJSONPreservingSecrets([]byte(`{"host_credentials":true}`), Paths{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if ConfigToJSONDTO(parsed).HostCredentials {
		t.Fatal("JSON input turned on host credentials")
	}
}

func TestCredentialDTORoundTripUsesLiveReferences(t *testing.T) {
	paths := Paths{Credentials: new(credentials.Host)}
	const servedRef = "11111111111111111111111111111111"
	const liveRef = "22222222222222222222222222222222"
	configWithRef := func(ref string) *Config {
		return &Config{
			Paths:     paths,
			Providers: []ProviderConfig{{Name: "primary", Type: "openai", APIBase: "https://provider.example/v1", APIKeyRef: ref, host: paths.Credentials}},
			HTTPServer: HTTPServerConfig{Remotes: []HTTPRemote{
				{Name: "remote", URL: "https://remote.example", TokenRef: ref, host: paths.Credentials},
			}},
		}
	}
	body, err := json.Marshal(ConfigToJSONDTO(configWithRef(servedRef)))
	if err != nil {
		t.Fatal(err)
	}
	next, err := ParseConfigJSONPreservingSecrets(body, paths, configWithRef(liveRef))
	if err != nil {
		t.Fatal(err)
	}
	if next.Providers[0].APIKeyRef != liveRef || next.HTTPServer.Remotes[0].TokenRef != liveRef {
		t.Fatal("round trip did not preserve the live references")
	}
}

func TestProtectedSourceUCI(t *testing.T) {
	t.Setenv("HOST_EMPTY_953", "")
	paths := Paths{ConfigPath: filepath.Join(t.TempDir(), "config.yaml"), Credentials: credentials.NewSession("test")}
	const base = "providers:\n  - name: test\n    type: openai\n"
	write := func(path, text string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write(paths.ConfigPath, base)
	const key = "providers[name=test].api_key"
	if err := DryRunUCICommands(paths, []UCICommand{{Op: UCIOpSet, Path: key, Value: "${HOST_EMPTY_953}"}}); !errors.Is(err, errCredentialPolicy) {
		t.Errorf("preview did not reject environment source: %v", err)
	}
	write(PrevConfigPath(paths.ConfigPath), base+"    api_key: ${HOST_EMPTY_953}\n")
	if _, err := RollbackConfigFromSnapshot(paths); !errors.Is(err, errCredentialPolicy) || strings.Contains(err.Error(), "swap undone") {
		t.Errorf("snapshot not rejected before swap: %v", err)
	}
	write(paths.ConfigPath, base+"    api_key: legacy-marker\n")
	if _, err := CommitUCICommands(paths, []UCICommand{{Op: UCIOpDelete, Path: key}}); !errors.Is(err, errCredentialPolicy) {
		t.Errorf("commit could snapshot a plaintext key: %v", err)
	}
}

func TestProtectedSourceValidation(t *testing.T) {
	paths := Paths{Credentials: credentials.NewSession("test")}
	t.Setenv("HOST_EMPTY_953", "")
	for _, src := range []string{"providers:\n  - name: test\n    type: openai\n    api_key: ${HOST_EMPTY_953}\n", "httpserver:\n  remotes:\n    - url: https://example.com\n      token: ${HOST_EMPTY_953}\n"} {
		if _, err := ParseConfigYAML([]byte(src), paths); err == nil {
			t.Error("empty environment expansion bypassed protected policy")
		}
	}
	for _, val := range []string{"first\nnext", "first\rnext", "first\x00next"} {
		for _, doc := range []ConfigJSON{{Providers: []ProviderJSON{{Name: "test", Type: "openai", APIKey: val}}}, {HTTPServer: HTTPServerJSON{Remotes: []HTTPRemoteJSON{{URL: "https://example.com", Token: val}}}}} {
			data, err := json.Marshal(doc)
			if err != nil {
				t.Fatal(err)
			}
			if _, err = ParseAndValidateConfigJSON(data, paths); err == nil {
				t.Error("validation accepted control character")
			}
		}
	}
}
