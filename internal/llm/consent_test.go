package llm

import (
	"context"
	"errors"
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/consenttest"
	"github.com/EvilFreelancer/coddy-agent/sdk/providerconsent"
)

func TestDeniedProviderHandoffs(t *testing.T) {
	if !consenttest.InHost(t) {
		return
	}
	if err := providerconsent.Install(func(providerconsent.Recipient) bool { return false }); err != nil {
		t.Fatal(err)
	}
	if !errors.Is(providerconsent.CheckBrowserLogin("https://[bad"), providerconsent.ErrDenied) {
		t.Fatal("malformed browser URL admitted")
	}
	t.Run("browser sign-in", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "auth")
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		_, err := DevinSignIn(ctx, "none", path, DevinSignInOptions{OnPrompt: func(DevinLoginPrompt) { cancel() }})
		if !errors.Is(err, providerconsent.ErrDenied) || ctx.Err() != nil {
			t.Errorf("Devin browser prompt reached: %v", err)
		}
		ctx2, cancel2 := context.WithCancel(t.Context())
		defer cancel2()
		_, err = NeuralDeepSignIn(ctx2, "https://example.org", nil, path, func(NeuralDeepLoginPrompt) { cancel2() })
		if !errors.Is(err, providerconsent.ErrDenied) || ctx2.Err() != nil {
			t.Errorf("NeuralDeep browser prompt reached: %v", err)
		}
	})
	t.Run("before tracing", func(t *testing.T) {
		ctx, trace := WithHTTPTrace(t.Context())
		ctx = WithModelRequestDispatch(ctx, func() { t.Error("recorded a dispatch") })
		body := &consentBody{Reader: strings.NewReader("private")}
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://example.org/path?key=private", body)
		if err != nil {
			t.Fatal(err)
		}
		rt := httpTraceTransport{modelRequests: true}
		_, err = rt.RoundTrip(req)
		if !errors.Is(err, providerconsent.ErrDenied) || strings.Contains(err.Error(), "private") || !body.closed || trace.Snapshot().TotalRequests != 0 {
			t.Fatalf("denial: %v; closed: %v; trace: %+v", err, body.closed, trace.Snapshot())
		}
		if isRetryableLLMError(errors.Join(err, errors.New("connection reset by peer"))) {
			t.Error("retrying a denied request")
		}
	})
	t.Run("pending tool", func(t *testing.T) {
		p := &acpProcess{}
		for _, line := range []string{`{"id":1,"result":{"method":"session/cancel","content":"private"}}`, `{"method":"session/prompt","params":{"text":"session/close"}}`} {
			if _, err := p.write([]byte(line)); !errors.Is(err, providerconsent.ErrDenied) {
				t.Errorf("ACP write: %v", err)
			}
		}
	})
}

type consentBody struct {
	*strings.Reader
	closed bool
}

func (b *consentBody) Close() error { b.closed = true; return nil }
