package llm

import (
	"strconv"
	"time"
)

const (
	ProviderUsageUnauthorized = "unauthorized"
	ProviderUsageUnavailable  = "unavailable"
	ProviderUsageInvalid      = "invalid"
)

// ProviderUsageRefresh identifies a rejected access token without retaining
// the secret. The next scheduled read can refresh it once, unless another
// request has already rotated it.
type ProviderUsageRefresh struct {
	tokenHash string
}

func (r *ProviderUsageRefresh) matches(token string) bool {
	return r != nil && r.tokenHash == hashSecret([]byte(token))
}

type ProviderUsageError struct {
	Status     int
	Kind       string
	RetryAfter time.Duration
	Detail     string
	Refresh    *ProviderUsageRefresh
}

func (e *ProviderUsageError) Error() string {
	msg := "provider usage: " + e.Kind
	if e.Status > 0 {
		msg += " (HTTP " + strconv.Itoa(e.Status) + ")"
	}
	if e.Detail != "" {
		msg += ": " + e.Detail
	}
	return msg
}
