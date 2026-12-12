//go:build http

package httpserver

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"strconv"
	"testing"
	"time"

	"github.com/EvilFreelancer/coddy-agent/internal/extensions"
)

func TestVerifyChannelWebhookJWT(t *testing.T) {
	secret := "secret"
	header := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"HS256","typ":"JWT"}`))
	payload := base64.RawURLEncoding.EncodeToString([]byte(`{"aud":["bot-1"],"iss":"express.example","exp":` + jsonInt(time.Now().Add(time.Minute).Unix()) + `,"nbf":` + jsonInt(time.Now().Add(-time.Minute).Unix()) + `}`))
	sign := func(data string) string {
		mac := hmac.New(sha256.New, []byte(secret))
		_, _ = mac.Write([]byte(data))
		return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
	}
	token := header + "." + payload + "." + sign(header+"."+payload)
	policy := &extensions.ChannelWebhookManifest{Audience: "bot-1", Issuer: "express.example"}
	if err := verifyChannelWebhookJWT("Bearer "+token, secret, policy); err != nil {
		t.Fatalf("valid token refused: %v", err)
	}
	for name, candidate := range map[string]string{
		"bad signature":  header + "." + payload + "." + sign("wrong"),
		"wrong audience": header + "." + base64.RawURLEncoding.EncodeToString([]byte(`{"aud":["other"],"iss":"express.example","exp":`+jsonInt(time.Now().Add(time.Minute).Unix())+`}`)) + "." + sign(header+"."+payload),
		"expired":        header + "." + base64.RawURLEncoding.EncodeToString([]byte(`{"aud":["bot-1"],"iss":"express.example","exp":1,"nbf":0}`)) + "." + sign(header+"."+payload),
	} {
		t.Run(name, func(t *testing.T) {
			if err := verifyChannelWebhookJWT("Bearer "+candidate, secret, policy); err == nil {
				t.Fatal("invalid token accepted")
			}
		})
	}
}

func jsonInt(value int64) string {
	return strconv.FormatInt(value, 10)
}
