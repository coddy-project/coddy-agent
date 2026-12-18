package llm

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/EvilFreelancer/coddy-agent/internal/config"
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
// token must not be logged or returned in an error.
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

// PiACPUsageFingerprint identifies the Pi install, not the bearer. A token
// refresh must not bust the usage cache.
func PiACPUsageFingerprint(provider config.ProviderConfig) string {
	command, piCommand := "", ""
	if provider.ACP != nil {
		command = strings.TrimSpace(provider.ACP.Command)
		if provider.ACP.Env != nil {
			piCommand = strings.TrimSpace(provider.ACP.Env[piACPPiCommandEnv])
		}
	}
	sum := sha256.Sum256([]byte(command + "\x00" + piCommand))
	return hex.EncodeToString(sum[:8])
}

// GoogleAIUltraUsageForProvider reads the monthly allowance for a pi-acp row.
// The bearer is dropped after the GET. It is not a model credential.
func GoogleAIUltraUsageForProvider(ctx context.Context, provider config.ProviderConfig) (*GoogleAIUltraUsage, error) {
	bin, err := piBinary(provider)
	if err != nil {
		return nil, err
	}
	token, err := piUltraBearer(ctx, bin)
	if err != nil {
		return nil, err
	}
	return fetchGoogleAIUltraUsage(ctx, googleAIUltraQuotaEndpoint, token)
}

// SetPiUltraUsageTestHooks replaces the bearer reader and the quota URL for
// the duration of a test. Pass a nil bearer to keep the current reader.
func SetPiUltraUsageTestHooks(bearer func(context.Context, string) (string, error), quotaURL string) func() {
	prevBearer, prevURL := piUltraBearer, googleAIUltraQuotaEndpoint
	if bearer != nil {
		piUltraBearer = bearer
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
	return strings.TrimSuffix(base, ".exe")
}

func piBinary(provider config.ProviderConfig) (string, error) {
	if provider.ACP != nil {
		if env := strings.TrimSpace(provider.ACP.Env[piACPPiCommandEnv]); env != "" {
			return env, nil
		}
		command := strings.TrimSpace(provider.ACP.Command)
		if commandHasDir(command) {
			sibling := filepath.Join(filepath.Dir(command), piProgramName())
			if info, err := os.Stat(sibling); err == nil && !info.IsDir() {
				return sibling, nil
			}
		}
	}
	path, err := exec.LookPath(piProgramName())
	if err != nil {
		return "", &ProviderUsageError{Kind: ProviderUsageUnavailable, Detail: "pi is not on PATH"}
	}
	return path, nil
}

func piProgramName() string {
	if runtime.GOOS == "windows" {
		return "pi.exe"
	}
	return "pi"
}

func commandHasDir(command string) bool {
	return strings.ContainsAny(command, `/\`)
}

func readPiUltraBearer(ctx context.Context, piBin string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, googleAIUltraReadTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, piBin, "auth", "print-bearer-token", "--provider", googleAIUltraProviderID)
	var stdout cappedBuffer
	stdout.lim = piBearerOutputCap
	cmd.Stdout = &stdout
	cmd.Stderr = io.Discard
	err := cmd.Run()
	if ctx.Err() != nil {
		return "", &ProviderUsageError{Kind: ProviderUsageUnavailable, Detail: "pi auth timed out"}
	}
	line, _, _ := strings.Cut(stdout.String(), "\n")
	token := strings.TrimSpace(strings.TrimSuffix(line, "\r"))
	if err != nil || token == "" || strings.ContainsAny(token, " \t") {
		return "", &ProviderUsageError{Kind: ProviderUsageUnauthorized, Detail: "pi google-ai-ultra login is not ready"}
	}
	return token, nil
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

func fetchGoogleAIUltraUsage(ctx context.Context, quotaURL, token string) (*GoogleAIUltraUsage, error) {
	token = strings.TrimSpace(token)
	if token == "" {
		return nil, &ProviderUsageError{Kind: ProviderUsageUnauthorized, Detail: "pi google-ai-ultra login is not ready"}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, quotaURL, nil)
	if err != nil {
		return nil, &ProviderUsageError{Kind: ProviderUsageUnavailable, Detail: "quota request could not be built"}
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)
	reqCtx, cancel := context.WithTimeout(ctx, googleAIUltraReadTimeout)
	defer cancel()
	req = req.WithContext(reqCtx)
	client := &http.Client{
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	resp, err := client.Do(req)
	req.Header.Del("Authorization")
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
