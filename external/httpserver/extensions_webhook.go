//go:build http

package httpserver

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"hash"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/EvilFreelancer/coddy-agent/internal/extensions"
)

const channelWebhookPattern = "POST /coddy/channels/{id}/{channel}/webhook"

func (s *Server) registerExtensionChannelWebhookRoute() {
	s.mux.HandleFunc(channelWebhookPattern, s.extensionChannelWebhook)
}

func (s *Server) extensionChannelWebhook(w http.ResponseWriter, r *http.Request) {
	entry, channel, ok := extensionWebhookChannel(s.activeCfg().Paths.Home, r.PathValue("id"), r.PathValue("channel"))
	if !ok {
		http.Error(w, errorJSON("channel webhook is unavailable"), http.StatusNotFound)
		return
	}
	secret := strings.TrimSpace(os.Getenv(channel.Webhook.SecretEnv))
	if secret == "" {
		http.Error(w, errorJSON("channel webhook secret is not configured"), http.StatusServiceUnavailable)
		return
	}
	policy := *channel.Webhook
	if policy.Audience == "${bot_id}" {
		policy.Audience = strings.TrimSpace(channel.Settings["bot_id"])
		if policy.Audience == "" {
			http.Error(w, errorJSON("channel webhook audience is not configured"), http.StatusServiceUnavailable)
			return
		}
	}
	var mac hash.Hash
	var signature []byte
	if policy.Algorithm == "jwt-hs256" {
		if err := verifyChannelWebhookJWT(r.Header.Get(policy.SignatureHeader), secret, &policy); err != nil {
			http.Error(w, errorJSON("invalid webhook token"), http.StatusUnauthorized)
			return
		}
	} else {
		var err error
		signature, err = hex.DecodeString(strings.TrimSpace(r.Header.Get(channel.Webhook.SignatureHeader)))
		if err != nil || len(signature) != sha256.Size {
			http.Error(w, errorJSON("invalid webhook signature"), http.StatusUnauthorized)
			return
		}
		mac = hmac.New(sha256.New, []byte(secret))
	}
	home := s.activeCfg().Paths.Home
	body, err := readExtensionHTTPBodyMACLimit(w, r, home, entry.ID, mac, inlineExtensionAPIBody)
	if err != nil {
		if errors.Is(err, errExtensionAPIBodyTooLarge) {
			http.Error(w, errorJSON("webhook body exceeds 2 MiB"), http.StatusRequestEntityTooLarge)
			return
		}
		http.Error(w, errorJSON("cannot store webhook body"), http.StatusInternalServerError)
		return
	}
	defer body.cleanup()
	if mac != nil && !hmac.Equal(signature, mac.Sum(nil)) {
		http.Error(w, errorJSON("invalid webhook signature"), http.StatusUnauthorized)
		return
	}
	response, err := s.invokeExtensionBackend(r.Context(), entry, "http.request", map[string]any{
		"method": r.Method, "path": "webhook", "query": r.URL.RawQuery, "headers": extensionRequestHeaders(r.Header),
		"base64": body.base64, "body_handle": body.handle, "body_size": body.size,
		"channel": entry.ID + "/" + channel.ID, "settings": channel.Settings, "features": channel.Features,
	})
	if err != nil {
		http.Error(w, errorJSON("extension webhook backend failed"), http.StatusBadGateway)
		return
	}
	var result extensionAPIResult
	if err := json.Unmarshal(response, &result); err != nil {
		http.Error(w, errorJSON("extension returned an invalid webhook response"), http.StatusBadGateway)
		return
	}
	var blob *extensions.Blob
	if result.BodyHandle != "" {
		blob, err = extensions.BlobStoreForHome(home).Lookup(entry.ID, result.BodyHandle)
		if err != nil {
			http.Error(w, errorJSON("extension returned an unknown body handle"), http.StatusBadGateway)
			return
		}
		defer func() { _ = blob.Release() }()
	}
	if err := writeExtensionAPIResultBlob(w, result, blob); err != nil {
		var started *extensionResponseStartedError
		if !errors.As(err, &started) {
			http.Error(w, errorJSON("extension webhook backend failed"), http.StatusBadGateway)
		}
	}
}

func extensionWebhookChannel(home, extensionID, channelID string) (extensions.Entry, extensions.ChannelManifest, bool) {
	entry, ok := extensions.FindEnabledEntry(home, extensionID)
	if !ok || !entry.HasBackend() {
		return extensions.Entry{}, extensions.ChannelManifest{}, false
	}
	for _, channel := range entry.Contributes.Channels {
		if channel.ID == channelID && channel.Driver == "messenger" && channel.Webhook != nil {
			return entry, channel, true
		}
	}
	return extensions.Entry{}, extensions.ChannelManifest{}, false
}

func verifyChannelWebhookJWT(header, secret string, policy *extensions.ChannelWebhookManifest) error {
	const prefix = "Bearer "
	if len(header) < len(prefix) || !strings.EqualFold(header[:len(prefix)], prefix) {
		return errors.New("missing bearer token")
	}
	parts := strings.Split(strings.TrimSpace(header[len(prefix):]), ".")
	if len(parts) != 3 {
		return errors.New("invalid JWT")
	}
	headerJSON, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return err
	}
	var algorithm struct {
		Alg string `json:"alg"`
	}
	if json.Unmarshal(headerJSON, &algorithm) != nil || algorithm.Alg != "HS256" {
		return errors.New("unexpected JWT algorithm")
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return err
	}
	signature, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		return err
	}
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write([]byte(parts[0] + "." + parts[1]))
	if !hmac.Equal(signature, mac.Sum(nil)) {
		return errors.New("invalid JWT signature")
	}
	var claims struct {
		Audience  json.RawMessage `json:"aud"`
		Issuer    string          `json:"iss"`
		Expires   int64           `json:"exp"`
		NotBefore int64           `json:"nbf"`
	}
	if err := json.Unmarshal(payload, &claims); err != nil {
		return err
	}
	now := time.Now().Unix()
	if claims.Expires == 0 || now >= claims.Expires || claims.NotBefore > now+30 {
		return errors.New("JWT is outside its validity window")
	}
	if policy.Issuer != "" && claims.Issuer != policy.Issuer {
		return errors.New("unexpected JWT issuer")
	}
	if policy.Audience != "" && !jwtAudienceContains(claims.Audience, policy.Audience) {
		return errors.New("unexpected JWT audience")
	}
	return nil
}

func jwtAudienceContains(raw json.RawMessage, expected string) bool {
	var one string
	if json.Unmarshal(raw, &one) == nil {
		return subtleConstantTimeEqual(one, expected)
	}
	var many []string
	if json.Unmarshal(raw, &many) != nil {
		return false
	}
	for _, audience := range many {
		if subtleConstantTimeEqual(audience, expected) {
			return true
		}
	}
	return false
}

func subtleConstantTimeEqual(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	return hmac.Equal([]byte(a), []byte(b))
}
