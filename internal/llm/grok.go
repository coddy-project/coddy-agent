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
)

const (
	grokDefaultBase   = "https://cli-chat-proxy.grok.com/v1"
	grokOfficialHost  = "cli-chat-proxy.grok.com"
	grokVersionHeader = "x-grok-client-version"
	grokRefreshSkew   = 45 * time.Second
)

var grokVersionRE = regexp.MustCompile(`\d+\.\d+\.\d+`)

// grokBaseURL is the chat endpoint. CODDY_GROK_BASE_URL redirects the whole
// process (tests and a stand). An empty api_base uses the official proxy.
func grokBaseURL(configured string) string {
	if v := strings.TrimSpace(os.Getenv("CODDY_GROK_BASE_URL")); v != "" {
		return strings.TrimRight(v, "/")
	}
	if v := strings.TrimSpace(configured); v != "" {
		return strings.TrimRight(v, "/")
	}
	return grokDefaultBase
}

// grokUsesCLIToken is true for the official host, and for a process-wide
// CODDY_GROK_BASE_URL redirect. An explicit api_base on another host must
// not receive the Grok CLI file token.
func grokUsesCLIToken(base string) bool {
	if strings.TrimSpace(os.Getenv("CODDY_GROK_BASE_URL")) != "" {
		return true
	}
	u, err := url.Parse(base)
	if err != nil {
		return false
	}
	return strings.EqualFold(u.Hostname(), grokOfficialHost)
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

func grokClientVersion() (string, error) {
	if v := strings.TrimSpace(os.Getenv("CODDY_GROK_CLIENT_VERSION")); v != "" {
		return v, nil
	}
	bin := grokBinary()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, bin, "--version").CombinedOutput()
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
	base     http.RoundTripper
	key      string
	baseURL  string
	authPath string
	refresh  *http.Client

	once   sync.Once
	ver    string
	verErr error
}

func (t *grokRT) version() (string, error) {
	t.once.Do(func() {
		t.ver, t.verErr = grokClientVersion()
	})
	return t.ver, t.verErr
}

func (t *grokRT) RoundTrip(req *http.Request) (*http.Response, error) {
	ver, err := t.version()
	if err != nil {
		return nil, err
	}
	token := t.key
	if token == "" {
		if !grokUsesCLIToken(t.baseURL) {
			return nil, errors.New("grok: the CLI login is sent only to cli-chat-proxy.grok.com; set api_key for another host")
		}
		token, err = grokAccess(req.Context(), t.authPath, t.refresh)
		if err != nil {
			return nil, err
		}
	}
	if token == "" {
		return nil, errors.New("grok: empty access token")
	}
	cloned := req.Clone(req.Context())
	cloned.Header.Set(grokVersionHeader, ver)
	cloned.Header.Set("Authorization", "Bearer "+token)
	base := t.base
	if base == nil {
		base = http.DefaultTransport
	}
	return base.RoundTrip(cloned)
}

func withGrokClient(hc *http.Client, explicitKey, base string) *http.Client {
	if hc == nil {
		hc = &http.Client{}
	}
	rt := hc.Transport
	if rt == nil {
		rt = http.DefaultTransport
	}
	clone := *hc
	clone.Transport = &grokRT{
		base:     rt,
		key:      strings.TrimSpace(explicitKey),
		baseURL:  base,
		authPath: grokAuthPath(),
		refresh: &http.Client{
			Transport: rt,
			Timeout:   30 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
	}
	return &clone
}
