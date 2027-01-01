package configapi

import (
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/credentials"
	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/consenttest"
	"github.com/EvilFreelancer/coddy-agent/sdk/providertransport"
)

func TestHostProviderSettingsEdits(t *testing.T) {
	if !consenttest.InHost(t) {
		return
	}
	if err := providertransport.Install(providertransport.Policy{}); err != nil {
		t.Fatal(err)
	}
	b, h := credentialEditor(t, config.Paths{Credentials: credentials.NewSession("test")})
	const body = `{"providers":[{"name":"work","type":"openai","api_key":"private","api_base":"http://models.invalid/?private"}]}`
	for _, req := range []struct{ method, path string }{{"POST", "/coddy/config/validate"}, {"PUT", "/coddy/config"}} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(req.method, req.path, strings.NewReader(body)))
		if w.Code != 400 || !strings.Contains(w.Body.String(), "HTTPS") || strings.Contains(w.Body.String(), "private") {
			t.Errorf("%s: %d %s", req.path, w.Code, w.Body)
		}
	}
	if err := b.UpsertProvider(NamedProvider{Name: "work", Type: "openai", APIBase: "http://models.invalid"}, nil); !ConfigBadRequest(err) {
		t.Errorf("extension update: %v", err)
	}
	data, err := os.ReadFile(b.Live().Paths.ConfigPath)
	if err != nil || string(data) != "providers: []\n" || len(b.Live().Providers) != 0 {
		t.Fatalf("rejected save changed the file or runtime: %v", err)
	}
	credentialRequest(t, h, "PUT", credentialsBody, 200)
}
