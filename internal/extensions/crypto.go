package extensions

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"os"
	"strings"
)

func (h *LocalHost) cryptoHMAC(ctx context.Context, request HostRequest) (json.RawMessage, error) {
	entry, ok := callingEntry(ctx)
	if !ok || entry.API < 3 {
		return nil, &HostCallError{Code: "permission_denied", Message: "crypto.hmac needs the calling API 3 package"}
	}
	current, ok := h.entry(entry.ID)
	if !ok || current.SHA256 != entry.SHA256 {
		return nil, &HostCallError{Code: "permission_denied", Message: "the calling package is disabled or replaced"}
	}
	var body struct {
		SecretEnv string `json:"secret_env"`
		Base64    string `json:"base64"`
		Encoding  string `json:"encoding,omitempty"`
	}
	if err := json.Unmarshal(request.Data, &body); err != nil || !secretEnvPattern.MatchString(body.SecretEnv) {
		return nil, &HostCallError{Code: "invalid_request", Message: "crypto.hmac needs secret_env and base64"}
	}
	declared := false
	for _, name := range current.Backend.SecretEnv {
		declared = declared || name == body.SecretEnv
	}
	if !declared {
		return nil, &HostCallError{Code: "permission_denied", Message: "secret_env is not declared by the package"}
	}
	secret := os.Getenv(body.SecretEnv)
	if secret == "" {
		return nil, &HostCallError{Code: "secret_unset", Message: "the declared secret is not set"}
	}
	data, err := base64.StdEncoding.DecodeString(body.Base64)
	if err != nil || len(data) > maxBlobChunk {
		return nil, &HostCallError{Code: "invalid_request", Message: "crypto.hmac accepts at most 2 MiB of base64 data"}
	}
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write(data)
	digest := mac.Sum(nil)
	var encoded string
	switch body.Encoding {
	case "", "hex":
		encoded = hex.EncodeToString(digest)
	case "hex_upper":
		encoded = strings.ToUpper(hex.EncodeToString(digest))
	case "base64":
		encoded = base64.StdEncoding.EncodeToString(digest)
	case "base64url":
		encoded = base64.RawURLEncoding.EncodeToString(digest)
	default:
		return nil, &HostCallError{Code: "invalid_request", Message: "unknown digest encoding"}
	}
	return json.Marshal(map[string]any{"digest": encoded, "algorithm": "hmac-sha256"})
}
