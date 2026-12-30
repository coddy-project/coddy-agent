package config

import (
	"context"
	"errors"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/consenttest"
	"github.com/EvilFreelancer/coddy-agent/sdk/providerconsent"
)

func TestCredentialHelperConsent(t *testing.T) {
	if !consenttest.InHost(t) {
		return
	}
	var kinds []providerconsent.Recipient
	if err := providerconsent.Install(func(r providerconsent.Recipient) bool {
		kinds = append(kinds, r)
		return false
	}); err != nil {
		t.Fatal(err)
	}
	key, err := runAPIKeyCommandContext(context.Background(), apiKeyOutputCommand("helper-key"))
	if key != "" || !errors.Is(err, providerconsent.ErrDenied) {
		t.Errorf("helper = %q, %v; want denial", key, err)
	}
	t.Setenv("CONSENT_TEST_API_KEY", "env-key")
	p := ProviderConfig{Name: "consent_test", Type: "openai", APIKeyCommand: apiKeyOutputCommand("helper-key")}
	key, err = p.EffectiveAPIKeyContextErr(context.Background())
	if key != "" || !errors.Is(err, providerconsent.ErrDenied) {
		t.Errorf("fallback = %q, %v; want no key after denial", key, err)
	}
	p.APIKey = "literal"
	key, err = p.EffectiveAPIKeyContextErr(context.Background())
	if key != "literal" || err != nil {
		t.Errorf("literal = %q, %v", key, err)
	}
	if len(kinds) != 2 || kinds[0].Kind != providerconsent.CredentialHelper || kinds[1].Kind != providerconsent.CredentialHelper {
		t.Errorf("consent recipients = %+v", kinds)
	}
}
