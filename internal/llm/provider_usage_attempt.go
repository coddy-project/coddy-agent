package llm

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"strings"

	"github.com/EvilFreelancer/coddy-agent/internal/config"
)

// Cache comparisons are local to the process. OpenCode also saves the first
// ID of an imported login on rotation and reuses that ID thereafter.
var usageCacheKey = []byte(rand.Text())

func UsageCredentialFingerprint(value string) string {
	return hashSecret([]byte(value))
}

func hashSecret(data []byte) string {
	mac := hmac.New(sha256.New, usageCacheKey)
	mac.Write(data)
	return hex.EncodeToString(mac.Sum(nil))
}

// ProviderUsageAttempt carries a rejected token into one fetch and records
// which credential won. Cache hits must never run the helper to find out.
type ProviderUsageAttempt struct {
	Rejected      *ProviderUsageRefresh
	HelperKeyHash string
	Stored        bool
}

// ResolveKey records the actual result of a dynamic helper, including its
// environment fallback, without retaining the secret in the usage cache.
func (a *ProviderUsageAttempt) ResolveKey(ctx context.Context, p config.ProviderConfig) (string, error) {
	key, err := p.EffectiveAPIKeyContextErr(ctx)
	if err != nil {
		return "", &ProviderUsageError{Kind: ProviderUsageUnavailable, Detail: "credential helper failed"}
	}
	if a != nil && key != "" && strings.TrimSpace(p.APIKey) == "" && strings.TrimSpace(p.APIKeyCommand) != "" {
		a.HelperKeyHash = UsageCredentialFingerprint(key)
	}
	return key, nil
}
