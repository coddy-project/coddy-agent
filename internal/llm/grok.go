package llm

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/EvilFreelancer/coddy-agent/internal/platform"
	"github.com/EvilFreelancer/coddy-agent/sdk/providerconsent"
)

const (
	grokVersionHeader = "x-grok-client-version"
	grokRefreshSkew   = 45 * time.Second
)

var (
	grokVersionRE = regexp.MustCompile(`\d+\.\d+\.\d+`)
	// The offline provider tests replace both endpoints with local servers.
	grokDefaultBase = "https://cli-chat-proxy.grok.com/v1"
	grokTokenURL    = grokIssuer + "/oauth2/token"
)

func grokBaseURL(configured string) string {
	if v := strings.TrimSpace(configured); v != "" {
		return strings.TrimRight(v, "/")
	}
	return grokDefaultBase
}

func grokUsesCLIToken(base string) bool {
	u, err := url.Parse(base)
	if err != nil || u.User != nil {
		return false
	}
	u.Host = strings.ToLower(u.Host)
	return u.String() == grokDefaultBase
}

func grokAuthPath() string {
	if p := strings.TrimSpace(os.Getenv("CODDY_GROK_AUTH_FILE")); p != "" {
		return p
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".grok", "auth.json")
}

func grokBinary() string {
	if p := strings.TrimSpace(os.Getenv("CODDY_GROK_BIN")); p != "" {
		return p
	}
	if home, err := os.UserHomeDir(); err == nil {
		p := filepath.Join(home, ".grok", "bin", "grok")
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p
		}
	}
	return "grok"
}

func grokClientVersion(ctx context.Context) (string, error) {
	if v := strings.TrimSpace(os.Getenv("CODDY_GROK_CLIENT_VERSION")); v != "" {
		return v, nil
	}
	if err := providerconsent.Check(providerconsent.Recipient{Kind: providerconsent.GrokCLI}); err != nil {
		return "", err
	}
	bin := grokBinary()
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, "--version")
	platform.AdaptCommand(cmd)
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("grok: %s --version: %w", bin, err)
	}
	m := grokVersionRE.Find(out)
	if m == nil {
		return "", errors.New("grok: --version did not report a version")
	}
	return string(m), nil
}

// grokRT sets the version header and Authorization on each request. The SDK
// key stays empty so a refreshed token is not baked into the client. Refresh
// uses the unwrapped transport and cannot recurse into this tripper.
type grokRT struct {
	base   http.RoundTripper
	key    string
	origin *url.URL
	store  grokStore
	mu     sync.Mutex
	ver    string
}

func (t *grokRT) version(ctx context.Context) (string, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.ver == "" {
		v, err := grokClientVersion(ctx)
		if err != nil {
			return "", err
		}
		t.ver = v
	}
	return t.ver, nil
}

func (t *grokRT) RoundTrip(req *http.Request) (*http.Response, error) {
	// The SDK can retry and net/http can redirect. Never reattach credentials
	// outside the configured origin, even on a different port of the same host.
	if req.URL.User != nil || req.URL.Scheme != t.origin.Scheme || !strings.EqualFold(req.URL.Host, t.origin.Host) {
		return nil, errors.New("grok: refusing a request outside the configured origin")
	}
	ver, err := t.version(req.Context())
	if err != nil {
		return nil, err
	}
	token := t.key
	if token == "" {
		token, err = t.store.access(req.Context())
		if err != nil {
			return nil, err
		}
	}
	cloned := req.Clone(req.Context())
	cloned.Header.Set(grokVersionHeader, ver)
	cloned.Header.Set("Authorization", "Bearer "+token)
	return t.base.RoundTrip(cloned)
}

func withGrokClient(hc *http.Client, in ProviderInput, base string) (*http.Client, error) {
	if hc == nil || hc.Transport == nil {
		return nil, errors.New("grok: provider HTTP client is required")
	}
	u, err := url.Parse(base)
	if err != nil || u.Hostname() == "" || u.User != nil || (u.Scheme != "https" && u.Scheme != "http") {
		return nil, errors.New("grok: invalid API base URL")
	}
	rt := &grokRT{base: hc.Transport, key: strings.TrimSpace(in.APIKey), origin: u}
	if rt.key == "" {
		if in.NoCLILogin || !grokUsesCLIToken(base) {
			return nil, errors.New("grok: this provider needs an explicit api_key")
		}
		rt.store.Path = grokAuthPath()
		rt.store.Refresh = func(ctx context.Context, clientID, token string) (string, string, time.Time, error) {
			return grokOAuthRefresh(ctx, hc, clientID, token)
		}
	}
	clone := *hc
	clone.Transport = rt
	return &clone, nil
}
