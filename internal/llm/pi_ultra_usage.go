package llm

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"
	"unicode"

	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/platform"
)

const (
	piACPCommandName         = "pi-acp"
	piACPPiCommandEnv        = "PI_ACP_PI_COMMAND"
	googleAIUltraProviderID  = "google-ai-ultra"
	googleAIUltraQuotaURL    = "https://generativelanguage.googleapis.com/v1alpha:getUsagePerUserQuota"
	googleAIUltraReadTimeout = 15 * time.Second
	piBearerOutputCap        = 8 << 10
)

// googleAIUltraQuotaEndpoint is the quota GET. Tests replace it; it is not
// a config knob, so a deployment cannot point the bearer at another host.
var googleAIUltraQuotaEndpoint = googleAIUltraQuotaURL

// piUltraBearer reads the Google AI Ultra bearer. Tests replace it. The
// token must not be logged or returned in an error. The env is the row's
// process environment, already expanded and with the row proxy applied.
var piUltraBearer = readPiUltraBearer

// GoogleAIUltraUsage is the pooled monthly allowance. RemainingPercent is
// the share still left. ResetAt is zero when the payload has no reset time.
type GoogleAIUltraUsage struct {
	RemainingPercent float64
	ResetAt          time.Time
}

// PiACPUsageSource reports whether this row is the Pi ACP agent. Other ACP
// commands, including Antigravity (`agy`), are not this source.
func PiACPUsageSource(provider config.ProviderConfig) bool {
	if !strings.EqualFold(strings.TrimSpace(provider.Type), "acp") || provider.ACP == nil {
		return false
	}
	return acpCommandBase(provider.ACP.Command) == piACPCommandName
}

// PiACPUsageFingerprint identifies the Pi install and the row proxy, not
// the bearer. A token refresh must not bust the usage cache. acp.env is
// included because it selects which Pi profile the bearer comes from.
func PiACPUsageFingerprint(provider config.ProviderConfig) string {
	command := ""
	var env map[string]string
	if provider.ACP != nil {
		command = strings.TrimSpace(provider.ACP.Command)
		env = provider.ACP.Env
	}
	h := sha256.New()
	write := func(s string) {
		_, _ = h.Write([]byte(s))
		_, _ = h.Write([]byte{0})
	}
	write(command)
	write(strings.TrimSpace(provider.Proxy))
	if len(env) > 0 {
		keys := make([]string, 0, len(env))
		for k := range env {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			write(k + "=" + env[k])
		}
	}
	return hex.EncodeToString(h.Sum(nil)[:8])
}

// GoogleAIUltraUsageForProvider reads the monthly allowance for a pi-acp row.
// The bearer is dropped after the GET. It is not a model credential.
func GoogleAIUltraUsageForProvider(ctx context.Context, provider config.ProviderConfig) (*GoogleAIUltraUsage, error) {
	env, err := piAuthEnv(provider)
	if err != nil {
		return nil, err
	}
	bin, err := piBinary(provider)
	if err != nil {
		return nil, err
	}
	token, err := piUltraBearer(ctx, bin, env)
	if err != nil {
		return nil, err
	}
	return fetchGoogleAIUltraUsage(ctx, googleAIUltraQuotaEndpoint, token, provider.Proxy)
}

// SetPiUltraUsageTestHooks replaces the bearer reader and the quota URL for
// the duration of a test. Pass a nil bearer to keep the current reader.
func SetPiUltraUsageTestHooks(bearer func(context.Context, string) (string, error), quotaURL string) func() {
	prevBearer, prevURL := piUltraBearer, googleAIUltraQuotaEndpoint
	if bearer != nil {
		piUltraBearer = func(ctx context.Context, bin string, _ []string) (string, error) {
			return bearer(ctx, bin)
		}
	}
	if quotaURL != "" {
		googleAIUltraQuotaEndpoint = quotaURL
	}
	return func() {
		piUltraBearer = prevBearer
		googleAIUltraQuotaEndpoint = prevURL
	}
}

func acpCommandBase(command string) string {
	// Split on both separators: a Windows command string is matched on Linux
	// CI, where filepath.Base leaves the backslashes in place.
	base := strings.ToLower(strings.TrimSpace(command))
	if i := strings.LastIndexAny(base, `/\`); i >= 0 {
		base = base[i+1:]
	}
	// npm on Windows installs pi-acp.cmd beside pi-acp.exe.
	base = strings.TrimSuffix(base, ".exe")
	return strings.TrimSuffix(base, ".cmd")
}

func piBinary(provider config.ProviderConfig) (string, error) {
	if provider.ACP != nil {
		if env := expandLeadingHome(strings.TrimSpace(provider.ACP.Env[piACPPiCommandEnv])); env != "" {
			return env, nil
		}
		command := expandLeadingHome(strings.TrimSpace(provider.ACP.Command))
		if commandHasDir(command) {
			for _, name := range piSiblingNames() {
				sibling := piSiblingPath(command, name)
				if info, err := os.Stat(sibling); err == nil && !info.IsDir() {
					return sibling, nil
				}
			}
		}
	}
	// LookPath("pi") honors PATHEXT, so a Windows npm shim named pi.cmd is found.
	path, err := exec.LookPath("pi")
	if err != nil {
		return "", &ProviderUsageError{Kind: ProviderUsageUnavailable, Detail: "pi is not on PATH"}
	}
	return path, nil
}

func piSiblingNames() []string {
	if runtime.GOOS == "windows" {
		return []string{"pi.exe", "pi.cmd"}
	}
	return []string{"pi"}
}

// piSiblingPath keeps a relative directory. filepath.Join cleans "." away,
// and a bare name would be a PATH lookup instead of the sibling of pi-acp.
func piSiblingPath(command, name string) string {
	sibling := filepath.Join(filepath.Dir(command), name)
	if commandHasDir(command) && !commandHasDir(sibling) {
		return "." + string(filepath.Separator) + name
	}
	return sibling
}

func commandHasDir(command string) bool {
	return strings.ContainsAny(command, `/\`)
}

// piAuthEnv is the environment of `pi auth`. It follows the same proxy rules
// as an ACP row: none strips the process proxy, a URL sets it, inherit keeps
// the process environment. acp.env is expanded and overlaid, so the quota
// read uses the same Pi profile as the agent.
func piAuthEnv(provider config.ProviderConfig) ([]string, error) {
	mode, proxyURL, err := config.ParseProxySetting(provider.Proxy)
	if err != nil {
		return nil, &ProviderUsageError{Kind: ProviderUsageUnavailable, Detail: "invalid proxy configuration"}
	}
	overrides := map[string]string{}
	var removed []string
	switch mode {
	case config.ProxyModeNone:
		removed = proxyEnvNames
	case config.ProxyModeURL:
		removed = []string{"ALL_PROXY", "all_proxy"}
		for _, n := range []string{"HTTPS_PROXY", "https_proxy", "HTTP_PROXY", "http_proxy"} {
			overrides[n] = proxyURL.String()
		}
		for _, n := range []string{"NO_PROXY", "no_proxy"} {
			overrides[n] = "localhost,127.0.0.1,::1"
		}
	}
	if provider.ACP != nil {
		keys := make([]string, 0, len(provider.ACP.Env))
		for k := range provider.ACP.Env {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			overrides[k] = expandLeadingHome(provider.ACP.Env[k])
		}
	}
	return mergeEnv(os.Environ(), overrides, removed), nil
}

func readPiUltraBearer(ctx context.Context, piBin string, env []string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, googleAIUltraReadTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, piBin, "auth", "print-bearer-token", "--provider", googleAIUltraProviderID)
	if len(env) > 0 {
		cmd.Env = env
	}
	var stdout cappedBuffer
	stdout.lim = piBearerOutputCap
	cmd.Stdout = &stdout
	cmd.Stderr = io.Discard
	// A pi.cmd shim, or a wrapper whose grandchild keeps stdout, would hold
	// Run past the deadline and pin the usage fetch. The same grace bounds
	// an ACP agent's process group.
	cmd.WaitDelay = acpTermGrace
	platform.AdaptCommand(cmd)
	err := cmd.Run()
	if ctx.Err() != nil || errors.Is(err, exec.ErrWaitDelay) {
		return "", &ProviderUsageError{Kind: ProviderUsageUnavailable, Detail: "pi auth timed out"}
	}
	line, _, _ := strings.Cut(stdout.String(), "\n")
	token := strings.TrimSpace(strings.TrimSuffix(line, "\r"))
	if err != nil {
		var exitErr *exec.ExitError
		if !errors.As(err, &exitErr) {
			return "", &ProviderUsageError{Kind: ProviderUsageUnavailable, Detail: "pi could not be started"}
		}
	}
	if err != nil || piBearerRejected(token) {
		return "", &ProviderUsageError{Kind: ProviderUsageUnauthorized, Detail: "pi google-ai-ultra login is not ready"}
	}
	return token, nil
}

// piBearerRejected is true when the first stdout line is empty or contains
// whitespace or a control character. Those bytes are not a bearer.
func piBearerRejected(token string) bool {
	if token == "" {
		return true
	}
	for _, r := range token {
		if unicode.IsSpace(r) || r < 0x20 || r == 0x7f {
			return true
		}
	}
	return false
}

type cappedBuffer struct {
	buf bytes.Buffer
	n   int
	lim int
}

func (c *cappedBuffer) Write(p []byte) (int, error) {
	if remain := c.lim - c.n; remain > 0 {
		chunk := p
		if len(chunk) > remain {
			chunk = chunk[:remain]
		}
		_, _ = c.buf.Write(chunk)
		c.n += len(chunk)
	}
	return len(p), nil
}

func (c *cappedBuffer) String() string { return c.buf.String() }

func fetchGoogleAIUltraUsage(ctx context.Context, quotaURL, token, proxy string) (*GoogleAIUltraUsage, error) {
	token = strings.TrimSpace(token)
	if token == "" {
		return nil, &ProviderUsageError{Kind: ProviderUsageUnauthorized, Detail: "pi google-ai-ultra login is not ready"}
	}
	hc, err := HTTPClientForProviderProxy(proxy)
	if err != nil {
		return nil, &ProviderUsageError{Kind: ProviderUsageUnavailable, Detail: "invalid proxy configuration"}
	}
	// The client is shared per proxy key. A redirect would forward the bearer,
	// so the policy is set on a copy.
	client := *hc
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, quotaURL, nil)
	if err != nil {
		return nil, &ProviderUsageError{Kind: ProviderUsageUnavailable, Detail: "quota request could not be built"}
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)
	reqCtx, cancel := context.WithTimeout(ctx, googleAIUltraReadTimeout)
	defer cancel()
	req = req.WithContext(reqCtx)
	// Transport may still read Header after Do. The request stays local.
	resp, err := client.Do(req)
	if err != nil {
		return nil, &ProviderUsageError{Kind: ProviderUsageUnavailable, Detail: "quota request failed"}
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 256<<10))
	if err != nil {
		return nil, &ProviderUsageError{Status: resp.StatusCode, Kind: ProviderUsageUnavailable, Detail: "quota response could not be read"}
	}
	if resp.StatusCode == http.StatusUnauthorized {
		return nil, &ProviderUsageError{Status: resp.StatusCode, Kind: ProviderUsageUnauthorized, Detail: "google rejected the pi login"}
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return nil, &ProviderUsageError{
			Status:     resp.StatusCode,
			Kind:       ProviderUsageUnavailable,
			RetryAfter: parseUsageRetryAfter(resp.Header.Get("Retry-After")),
			Detail:     "google quota read failed",
		}
	}
	usage, err := parseGoogleAIUltraUsage(body)
	if err != nil {
		return nil, err
	}
	return usage, nil
}

func parseGoogleAIUltraUsage(body []byte) (*GoogleAIUltraUsage, error) {
	var payload struct {
		RemainingPercentage *float64 `json:"remainingPercentage"`
		ResetTime           string   `json:"resetTime"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, &ProviderUsageError{Kind: ProviderUsageInvalid, Detail: "quota JSON is not usable"}
	}
	if payload.RemainingPercentage == nil {
		return nil, &ProviderUsageError{Kind: ProviderUsageInvalid, Detail: "remainingPercentage is missing"}
	}
	usage := &GoogleAIUltraUsage{RemainingPercent: *payload.RemainingPercentage}
	if reset := strings.TrimSpace(payload.ResetTime); reset != "" {
		at, err := time.Parse(time.RFC3339, reset)
		if err != nil {
			return nil, &ProviderUsageError{Kind: ProviderUsageInvalid, Detail: "resetTime is not RFC3339"}
		}
		usage.ResetAt = at
	}
	return usage, nil
}
