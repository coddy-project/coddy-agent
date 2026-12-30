package config

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"gopkg.in/yaml.v3"
)

const (
	providerKey = "provider-api-key"
	remoteToken = "remote-bearer"
)

var (
	validCredentialRef  = regexp.MustCompile(`^[0-9a-f]{32}$`)
	errCredentialPolicy = errors.New("credential source incompatible with this host")
)

// Hash a quoted tuple so a delimiter in a name or URL cannot change its
// boundaries. A backend need not retain the server address or proxy password.
func credentialTarget(parts ...string) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(fmt.Sprintf("%q", parts))))
}

func (p ProviderConfig) credentialTarget() string {
	return credentialTarget(strings.TrimSpace(p.Name), strings.TrimSpace(p.Type), strings.TrimSpace(p.APIBase), strings.TrimSpace(p.Mode), strings.TrimSpace(p.Region), p.KimiIdentity, normalizeProxySetting(p.Proxy))
}

func (p ProviderConfig) HostKeyConfigured() bool {
	return p.APIKeyRef != "" && p.host.Configured(providerKey, p.credentialTarget(), p.APIKeyRef)
}

func (r HTTPRemote) credentialTarget() string {
	return credentialTarget(strings.TrimSpace(r.Name), strings.TrimSpace(r.URL))
}

// BindProviderPreviewHost prevents an unsaved provider from using NAME_API_KEY
// when the active configuration requires a host store.
func (c *Config) BindProviderPreviewHost(p *ProviderConfig) {
	p.host = c.Paths.Credentials
}

// InheritAPIKey is used by discovery for a form that omitted the saved key.
func (p *ProviderConfig) InheritAPIKey(saved *ProviderConfig) error {
	if saved.APIKeyRef != "" && p.credentialTarget() != saved.credentialTarget() {
		return errors.New("provider destination changed; enter its key again")
	}
	p.APIKey, p.APIKeyCommand, p.APIKeyRef, p.host = saved.APIKey, saved.APIKeyCommand, saved.APIKeyRef, saved.host
	return nil
}

func (r HTTPRemote) EffectiveToken() (string, error) {
	if r.TokenRef != "" {
		return r.host.Resolve(remoteToken, r.credentialTarget(), r.TokenRef)
	}
	return strings.TrimSpace(r.Token), nil
}

// TokenRoute names a destination, not a credential. Rotating a token leaves
// the route stable and moving the remote invalidates the old route.
func (r HTTPRemote) TokenRoute() string {
	if r.TokenRef == "" || r.host == nil {
		return ""
	}
	return "/coddy/remotes/" + r.credentialTarget()
}

// Inspect only credential slots before expansion: an unset ${VAR} can look
// like an empty key after expansion. Other fields may still need expansion
// before they can be decoded as numbers, paths or durations.
func checkCredentialSource(data []byte, paths Paths) error {
	if paths.Credentials == nil {
		return nil
	}
	var raw struct {
		Providers []struct {
			Key     string `yaml:"api_key"`
			Command string `yaml:"api_key_command"`
		} `yaml:"providers"`
		HTTP struct {
			Remotes []struct {
				Token string `yaml:"token"`
			} `yaml:"remotes"`
		} `yaml:"httpserver"`
	}
	if err := yaml.Unmarshal(data, &raw); err != nil {
		return fmt.Errorf("%w: cannot verify credential fields", errCredentialPolicy)
	}
	for _, p := range raw.Providers {
		if p.Key != "" || p.Command != "" {
			return fmt.Errorf("%w: remove api_key and api_key_command before startup", errCredentialPolicy)
		}
	}
	for _, r := range raw.HTTP.Remotes {
		if r.Token != "" {
			return fmt.Errorf("%w: remove configured remote tokens before startup", errCredentialPolicy)
		}
	}
	return nil
}

// Reject legacy sources before a load can make another recovery copy. Incoming
// JSON is different: its values are staged in the store before YAML rendering.
func (c *Config) checkStoredCredentials() error {
	if c.Paths.Credentials == nil {
		return nil
	}
	for _, p := range c.Providers {
		if p.APIKey != "" || p.APIKeyCommand != "" {
			return fmt.Errorf("%w: remove api_key and api_key_command and re-enter the key in Settings", errCredentialPolicy)
		}
	}
	for _, r := range c.HTTPServer.Remotes {
		if r.Token != "" {
			return fmt.Errorf("%w: remove remote tokens and re-enter them in Settings", errCredentialPolicy)
		}
	}
	return nil
}

func (c *Config) bindCredentials() error {
	host := c.Paths.Credentials
	for i := range c.Providers {
		p := &c.Providers[i]
		p.host = host
		if p.APIKeyRef != "" && (host == nil || !validCredentialRef.MatchString(p.APIKeyRef) || p.APIKey != "" || p.APIKeyCommand != "" || !p.TakesAPIKey()) {
			return fmt.Errorf("%w: invalid or unsupported api_key_ref", errCredentialPolicy)
		}
		if host != nil && (p.APIKeyCommand != "" || p.APIKey != "" && !p.TakesAPIKey()) {
			return fmt.Errorf("%w: unsupported key source", errCredentialPolicy)
		}
	}
	for i := range c.HTTPServer.Remotes {
		r := &c.HTTPServer.Remotes[i]
		r.host = host
		if r.TokenRef != "" && (host == nil || !validCredentialRef.MatchString(r.TokenRef) || r.Token != "") {
			return fmt.Errorf("%w: invalid or unsupported token_ref", errCredentialPolicy)
		}
	}
	return nil
}
