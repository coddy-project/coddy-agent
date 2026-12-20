package llm

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/EvilFreelancer/coddy-agent/internal/config"
)

// OpenCodeUsage is the Go gateway's subscription usage. Console bills by
// consumption and has no Go windows, even when both rows share a login.
type OpenCodeUsage struct {
	Rolling     OpenCodeUsageWindow `json:"rolling"`
	Weekly      OpenCodeUsageWindow `json:"weekly"`
	Monthly     OpenCodeUsageWindow `json:"monthly"`
	Unsupported bool                `json:"-"`
}

type OpenCodeUsageWindow struct {
	Status   string    `json:"status"`
	Percent  *int      `json:"percent"`
	ResetsAt time.Time `json:"resetsAt"`
}

func OpenCodeGoUsageSupported(base string) bool {
	gateway, known := NormalizeOpenCodeAPIBase(base)
	return !known || gateway == opencodeGoBaseURL
}

// OpenCodeUsageFingerprint never runs the key helper or refreshes a login.
// Include the stored fallback when a command can return an empty key.
func OpenCodeUsageFingerprint(p config.ProviderConfig, authPath string) string {
	var saved *opencodeAuthFile
	if strings.TrimSpace(p.APIKey) == "" {
		saved, _ = loadOpenCodeAuth(authPath)
	}
	return openCodeUsageFingerprint(p, authPath, saved)
}

func openCodeUsageFingerprint(p config.ProviderConfig, authPath string, saved *opencodeAuthFile) string {
	// Device login sets ObtainedAt once. Token rotation must leave the cache
	// key alone so a second reader can join a refresh already in flight.
	identity := ""
	switch {
	case saved == nil:
	case saved.RefreshToken == "":
		identity = "key:" + saved.APIKey
	case saved.ObtainedAt != "":
		identity = "account:" + saved.ObtainedAt + "\x00" + saved.Email + "\x00" + saved.OrgID
	default:
		identity = "login:" + saved.loginID() + "\x00" + saved.OrgID
	}
	// The key, command, environment and proxy have the same resolution as OpenAI.
	sum := sha256.Sum256([]byte(strings.Join([]string{
		"opencode", opencodeAPIBase(p.APIBase), OpenAIUsageFingerprint(p), authPath, identity,
	}, "\x00")))
	return hex.EncodeToString(sum[:16])
}

// OpenCodeUsageAttempt carries a rejected token into one fetch and records
// which credential won. Cache hits must never run the helper to find out.
type OpenCodeUsageAttempt struct {
	Rejected      *ProviderUsageRefresh
	HelperKeyHash string
	Stored        bool
}

// OpenCodeUsageForProvider returns the fingerprint of the login used on the
// wire when a refresh may have rotated it. An explicit key keeps the cache
// entry's original fingerprint, which never includes a helper's output.
func OpenCodeUsageForProvider(ctx context.Context, p config.ProviderConfig, authPath string, attempt *OpenCodeUsageAttempt) (*OpenCodeUsage, string, error) {
	if attempt == nil {
		attempt = &OpenCodeUsageAttempt{}
	}
	if !OpenCodeGoUsageSupported(p.APIBase) {
		return nil, "", &ProviderUsageError{Kind: ProviderUsageUnavailable, Detail: "not an OpenCode Go gateway"}
	}
	hc, err := HTTPClientForProviderProxy(p.Proxy)
	if err != nil {
		return nil, "", &ProviderUsageError{Kind: ProviderUsageUnavailable, Detail: "invalid proxy configuration"}
	}
	key, err := p.EffectiveAPIKeyContextErr(ctx)
	if err != nil {
		return nil, "", &ProviderUsageError{Kind: ProviderUsageUnavailable, Detail: "credential helper failed"}
	}
	const requestTimeout = 5 * time.Second
	cred := opencodeWireCredential{key: key}
	var fingerprint string
	var refreshable bool
	if key != "" && strings.TrimSpace(p.APIKey) == "" && strings.TrimSpace(p.APIKeyCommand) != "" {
		attempt.HelperKeyHash = hashSecret([]byte(key))
	}
	if key == "" {
		authCtx, cancel := context.WithTimeout(ctx, requestTimeout)
		login, err := openCodeStoredCredential(authCtx, authPath, hc, attempt.Rejected)
		cancel()
		attempt.Stored = login != nil || err != nil
		if err != nil {
			var status *httpStatusError
			if errors.As(err, &status) {
				return nil, "", openCodeUsageHTTPError(status.status, status.header)
			}
			kind := ProviderUsageUnavailable
			if errors.Is(err, errOpenCodeGrantDenied) {
				kind = ProviderUsageUnauthorized
			}
			return nil, "", &ProviderUsageError{Kind: kind, Detail: "credential unavailable"}
		}
		if login != nil {
			cred = login.wireCredential()
			refreshable = login.RefreshToken != ""
			fingerprint = openCodeUsageFingerprint(p, authPath, login)
		}
	}
	if strings.TrimSpace(cred.key) == "" {
		return nil, fingerprint, &ProviderUsageError{Kind: ProviderUsageUnauthorized, Detail: "credential missing"}
	}
	client, err := opencodeClient(hc, "", opencodeSessionHeader(""), "")
	if err != nil {
		return nil, fingerprint, &ProviderUsageError{Kind: ProviderUsageUnavailable, Detail: "client unavailable"}
	}
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	ctx = context.WithValue(ctx, opencodeCredentialKey{}, cred)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, opencodeAPIBase(p.APIBase)+"/usage", nil)
	if err != nil {
		return nil, fingerprint, &ProviderUsageError{Kind: ProviderUsageUnavailable, Detail: "invalid request"}
	}
	req.Header.Set("Accept", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return nil, fingerprint, &ProviderUsageError{Kind: ProviderUsageUnavailable, Detail: "request failed"}
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusMethodNotAllowed {
		return &OpenCodeUsage{Unsupported: true}, fingerprint, nil
	}
	if resp.StatusCode != http.StatusOK {
		failure := openCodeUsageHTTPError(resp.StatusCode, resp.Header)
		if resp.StatusCode == http.StatusUnauthorized && refreshable && attempt.Rejected == nil {
			failure.Refresh = &ProviderUsageRefresh{tokenHash: hashSecret([]byte(cred.key))}
		}
		return nil, fingerprint, failure
	}
	const maxBody = 256 << 10
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBody+1))
	if err != nil {
		return nil, fingerprint, &ProviderUsageError{Kind: ProviderUsageUnavailable, Detail: "read response"}
	}
	var payload struct {
		Usage OpenCodeUsage `json:"usage"`
	}
	if len(body) > maxBody || json.Unmarshal(body, &payload) != nil || !payload.Usage.valid() {
		return nil, fingerprint, &ProviderUsageError{Kind: ProviderUsageInvalid, Detail: "invalid payload"}
	}
	return &payload.Usage, fingerprint, nil
}

func openCodeUsageHTTPError(status int, header http.Header) *ProviderUsageError {
	failure := &ProviderUsageError{
		Kind: ProviderUsageUnavailable, Status: status,
		RetryAfter: parseUsageRetryAfter(header.Get("Retry-After")), Detail: "upstream error",
	}
	if status == http.StatusUnauthorized || status == http.StatusForbidden {
		failure.Kind = ProviderUsageUnauthorized
	}
	return failure
}

func (u *OpenCodeUsage) valid() bool {
	for _, w := range []OpenCodeUsageWindow{u.Rolling, u.Weekly, u.Monthly} {
		if w.Percent == nil || *w.Percent < 0 || *w.Percent > 100 || w.ResetsAt.IsZero() || (w.Status != "ok" && w.Status != "rate-limited") {
			return false
		}
	}
	return true
}
