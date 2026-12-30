package llm

import (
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
	"github.com/EvilFreelancer/coddy-agent/sdk/providerconsent"
)

const (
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
// token must not be logged or returned in an error. The ACP spec supplies
// the same working directory and environment as the model process.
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
	// Match Windows paths in a config even when the host uses slash paths.
	command := strings.TrimSpace(provider.ACP.Command)
	switch strings.ToLower(command[strings.LastIndexAny(command, `/\`)+1:]) {
	case "pi-acp", "pi-acp.exe", "pi-acp.cmd":
	default:
		return false
	}
	// Usage is shared across workspaces. Pi auth does not use the ACP args,
	// but its command, working directory and profile must identify one account.
	profile := *provider.ACP
	profile.Args = nil
	return !profile.NamesWorkspace()
}

// PiACPUsageFingerprint identifies the Pi install and the row proxy, not
// the bearer. A token refresh must not bust the usage cache. acp.env is
// included because it selects which Pi profile the bearer comes from.
func PiACPUsageFingerprint(provider config.ProviderConfig) string {
	command, dir := "", ""
	var env map[string]string
	if provider.ACP != nil {
		command = strings.TrimSpace(provider.ACP.Command)
		dir = strings.TrimSpace(provider.ACP.CWD)
		env = provider.ACP.Env
	}
	h := sha256.New()
	write := func(s string) {
		_, _ = h.Write([]byte(s))
		_, _ = h.Write([]byte{0})
	}
	write(command)
	write(dir)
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
	if !PiACPUsageSource(provider) {
		return nil, &ProviderUsageError{Kind: ProviderUsageUnavailable, Detail: "no shared Pi profile"}
	}
	spec, err := resolveACPSpec(ProviderInput{ACP: provider.ACP, ProxyURL: provider.Proxy}, "", "")
	if err != nil {
		return nil, &ProviderUsageError{Kind: ProviderUsageUnavailable, Detail: "invalid Pi configuration"}
	}
	bin, err := piBinary(spec)
	if err != nil {
		return nil, err
	}
	token, err := piUltraBearer(ctx, bin, spec)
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
		piUltraBearer = func(ctx context.Context, bin string, _ acpSpec) (string, error) {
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

func piBinary(spec acpSpec) (string, error) {
	// exec.LookPath on a bare name would search Coddy's PATH, not the one
	// pi-acp passes to Pi. On Windows the last spelling of an env key wins.
	var name, path string
	for _, entry := range spec.env {
		key, value, _ := strings.Cut(entry, "=")
		if runtime.GOOS == "windows" {
			key = strings.ToUpper(key)
		}
		switch key {
		case piACPPiCommandEnv:
			name = strings.TrimSpace(value)
		case "PATH":
			path = value
		}
	}
	if commandHasDir(name) {
		return name, nil
	}
	if name == "" {
		name = "pi"
		if commandHasDir(spec.command) {
			for _, candidate := range piSiblingNames() {
				sibling := piSiblingPath(spec.command, candidate)
				check := sibling
				if spec.dir != "" && !filepath.IsAbs(check) {
					check = filepath.Join(spec.dir, check)
				}
				if info, err := os.Stat(check); err == nil && !info.IsDir() {
					return sibling, nil
				}
			}
		}
	}
	for _, dir := range filepath.SplitList(path) {
		if !filepath.IsAbs(dir) {
			continue
		}
		if bin, err := exec.LookPath(filepath.Join(dir, name)); err == nil {
			return bin, nil
		}
	}
	return "", &ProviderUsageError{Kind: ProviderUsageUnavailable, Detail: "pi is not on PATH"}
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

func readPiUltraBearer(ctx context.Context, piBin string, spec acpSpec) (string, error) {
	if err := providerconsent.Check(providerconsent.Recipient{Kind: providerconsent.PiCLI}); err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(ctx, googleAIUltraReadTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, piBin, "auth", "print-bearer-token", "--provider", googleAIUltraProviderID)
	cmd.Env, cmd.Dir = spec.env, spec.dir
	var stdout piOutput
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
	line, _, _ := strings.Cut(string(stdout), "\n")
	line = strings.TrimSuffix(line, "\r")
	token := strings.TrimSpace(line)
	if err != nil {
		var exitErr *exec.ExitError
		if !errors.As(err, &exitErr) {
			return "", &ProviderUsageError{Kind: ProviderUsageUnavailable, Detail: "pi could not be started"}
		}
	}
	if err != nil || len(line) > piBearerOutputCap || piBearerRejected(token) {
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

// Keep room for CRLF so an exact-length line differs from a truncated one.
type piOutput []byte

func (out *piOutput) Write(p []byte) (int, error) {
	n := min(len(p), piBearerOutputCap+2-len(*out))
	*out = append(*out, p[:n]...)
	return len(p), nil
}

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
	ctx, cancel := context.WithTimeout(ctx, googleAIUltraReadTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, quotaURL, nil)
	if err != nil {
		return nil, &ProviderUsageError{Kind: ProviderUsageUnavailable, Detail: "quota request could not be built"}
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)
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
	return parseGoogleAIUltraUsage(body)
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
