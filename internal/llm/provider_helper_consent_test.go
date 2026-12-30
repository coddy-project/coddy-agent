package llm

import (
	"context"
	"errors"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/consenttest"
	"github.com/EvilFreelancer/coddy-agent/sdk/providerconsent"
)

func TestProviderHelperConsent(t *testing.T) {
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
	t.Setenv("CODDY_GROK_CLIENT_VERSION", "override")
	if v, err := grokClientVersion(context.Background()); v != "override" || err != nil {
		t.Errorf("override = %q, %v", v, err)
	}
	t.Setenv("CODDY_GROK_CLIENT_VERSION", "")
	t.Setenv("CODDY_GROK_BIN", writePiStub(t, "1.2.3", 0))
	if v, err := grokClientVersion(context.Background()); v != "" || !errors.Is(err, providerconsent.ErrDenied) {
		t.Errorf("grok = %q, %v; want denial", v, err)
	}
	if token, err := readPiUltraBearer(context.Background(), writePiStub(t, "bearer", 0), acpSpec{}); token != "" || !errors.Is(err, providerconsent.ErrDenied) {
		t.Errorf("pi = %q, %v; want denial", token, err)
	}
	if len(kinds) != 2 || kinds[0].Kind != providerconsent.GrokCLI || kinds[1].Kind != providerconsent.PiCLI {
		t.Errorf("consent recipients = %+v", kinds)
	}
}
