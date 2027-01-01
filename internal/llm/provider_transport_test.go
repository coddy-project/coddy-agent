package llm

import (
	"crypto/tls"
	"crypto/x509"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/consenttest"
	"github.com/EvilFreelancer/coddy-agent/sdk/providerconsent"
	"github.com/EvilFreelancer/coddy-agent/sdk/providertransport"
)

func TestProviderTransportRoutes(t *testing.T) {
	if !consenttest.InHost(t) {
		return
	}
	if err := providertransport.Install(providertransport.Policy{AllowLoopback: true}); err != nil {
		t.Fatal(err)
	}
	var hits atomic.Int32
	sink := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusNoContent)
	}))
	defer sink.Close()
	origin := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/same":
			http.Redirect(w, r, "/ok", http.StatusTemporaryRedirect)
		case "/ok":
			if r.Header.Get("X-Api-Key") != "fixture" {
				t.Error("same-origin redirect lost key")
			}
			w.WriteHeader(http.StatusNoContent)
		case "/query":
			http.Redirect(w, r, "/continue?token=private", http.StatusFound)
		case "/continue":
			panic(http.ErrAbortHandler)
		case "/malformed":
			w.Header().Set("Location", "https://bad%xx?private")
			w.WriteHeader(http.StatusFound)
		default:
			http.Redirect(w, r, sink.URL+"/?private", http.StatusTemporaryRedirect)
		}
	}))
	defer origin.Close()
	previous := http.DefaultTransport
	defer func() { http.DefaultTransport = previous }()
	base := previous.(*http.Transport).Clone()
	roots := x509.NewCertPool()
	roots.AddCert(origin.Certificate())
	base.TLSClientConfig = &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12}
	http.DefaultTransport = base
	client, err := providerHTTPClient("none", 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/same", "/downgrade", "/malformed", "/query"} {
		req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, origin.URL+path, strings.NewReader("private"))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("X-Api-Key", "fixture")
		resp, err := client.Do(req)
		if resp != nil {
			_ = resp.Body.Close()
		}
		if path == "/same" {
			if err != nil || resp.StatusCode != http.StatusNoContent {
				t.Fatalf("same-origin: %v", err)
			}
		} else if err == nil || strings.Contains(err.Error(), "private") || hits.Load() != 0 {
			t.Errorf("%s: %v, sink received %d requests", path, err, hits.Load())
		}
	}
	proxyURL, err := url.Parse(sink.URL)
	if err != nil {
		t.Fatal(err)
	}
	env := func(*http.Request) (*url.URL, error) { return proxyURL, nil }
	environmentProxy.Store(&env)
	for _, via := range []string{sink.URL, "inherit"} {
		c, err := HTTPClientForProviderProxy(via)
		if err != nil {
			t.Fatal(err)
		}
		res, err := c.Get(sink.URL)
		if res != nil {
			_ = res.Body.Close()
		}
		if err == nil || hits.Load() != 0 {
			t.Errorf("loopback over proxy: %v, sink received %d requests", err, hits.Load())
		}
	}
	res, err := client.Get(sink.URL)
	if err != nil {
		t.Fatal(err)
	}
	_ = res.Body.Close()
	if hits.Load() != 1 {
		t.Errorf("expected one direct loopback request, got %d", hits.Load())
	}
}

func TestProviderTransportHandoffs(t *testing.T) {
	if !consenttest.InHost(t) {
		return
	}
	if err := providertransport.Install(providertransport.Policy{AllowLoopback: true}); err != nil {
		t.Fatal(err)
	}
	var calls int
	transports["none"] = diagnosticRoundTripFunc(func(r *http.Request) (*http.Response, error) {
		calls++
		h := http.Header{}
		status := http.StatusOK
		if r.URL.Host == "first.invalid" {
			status = http.StatusTemporaryRedirect
			h.Set("Location", "https://other.invalid/?private")
		}
		return &http.Response{Request: r, Header: h, StatusCode: status, Body: io.NopCloser(strings.NewReader("{}"))}, nil
	})
	bad := "http://models.invalid"
	if err := providerconsent.CheckBrowserLogin(bad + "/?private"); err == nil || strings.Contains(err.Error(), "private") {
		t.Errorf("browser login: %v", err)
	}
	if _, err := StartCodexDeviceLogin(t.Context(), bad+"/?private", "none"); err == nil || strings.Contains(err.Error(), "private") || calls != 0 {
		t.Errorf("device login: %v, calls=%d", err, calls)
	}
	in := ProviderInput{Type: "openai", Model: "m", BaseURL: bad + "/v1?private", APIKey: "fixture", ProxyURL: "none"}
	if _, err := ListModels(t.Context(), in); err == nil || strings.Contains(err.Error(), "private") || calls != 0 {
		t.Errorf("catalog: %v, calls=%d", err, calls)
	}
	if _, err := OpenAIUsageForProvider(t.Context(), config.ProviderConfig{Type: "openai", APIKey: "fixture", APIBase: in.BaseURL, Proxy: "none"}); err == nil || strings.Contains(err.Error(), "private") || calls != 0 {
		t.Errorf("usage: %v, calls=%d", err, calls)
	}
	if _, err := NewProvider(in); err == nil || strings.Contains(err.Error(), "private") {
		t.Errorf("chat construction: %v", err)
	}
	check := func(op string, err error) {
		t.Helper()
		if err == nil || !strings.Contains(err.Error(), "HTTPS") || strings.Contains(err.Error(), "private") || calls != 0 {
			t.Errorf("%s: %v, calls=%d", op, err, calls)
		}
	}
	_, err := StartNeuralDeepDeviceLogin(t.Context(), in.BaseURL, "none", "fixture")
	check("device start", err)
	_, _, err = PollNeuralDeepDeviceToken(t.Context(), in.BaseURL, "none", "fixture")
	check("device poll", err)
	check("revoke", RevokeNeuralDeepKey(t.Context(), in.BaseURL, "fixture", "none"))
	_, err = FetchOpenAILimits(t.Context(), in.BaseURL, "fixture", "none")
	check("limits", err)
	t.Setenv(EnvNeuralDeepBaseURL, in.BaseURL)
	in.Type, in.BaseURL = "neuraldeep", ""
	_, err = ListModels(t.Context(), in)
	check("overridden discovery", err)
	_, err = NewProvider(in)
	check("overridden chat", err)
	client, err := HTTPClientForProviderProxy("none")
	if err != nil {
		t.Fatal(err)
	}
	resp, err := client.Get("https://first.invalid")
	if resp != nil {
		_ = resp.Body.Close()
	}
	if err == nil || strings.Contains(err.Error(), "private") || calls != 1 {
		t.Errorf("cross-origin redirect: %v, calls=%d", err, calls)
	}
}

func TestTransportDeviceVerification(t *testing.T) {
	if !consenttest.InHost(t) {
		return
	}
	if err := providertransport.Install(providertransport.Policy{AllowLoopback: true}); err != nil {
		t.Fatal(err)
	}
	hub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"device_code":"device","user_code":"code","verification_uri":"https://hub.invalid","verification_uri_complete":"http://hub.invalid/?code=private"}`)
	}))
	defer hub.Close()
	login, err := StartNeuralDeepDeviceLogin(t.Context(), hub.URL, "none", "test")
	if login != nil || err == nil || strings.Contains(err.Error(), "private") {
		t.Fatalf("unsafe verification link returned: %t, error: %v", login != nil, err)
	}
}

func TestTransportProxyRetry(t *testing.T) {
	if !consenttest.InHost(t) {
		return
	}
	if err := providertransport.Install(providertransport.Policy{AllowLoopback: true}); err != nil {
		t.Fatal(err)
	}
	var attempts, received atomic.Int32
	origin := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		received.Add(1)
		http.Error(w, "busy", http.StatusServiceUnavailable)
	}))
	defer origin.Close()
	prev := http.DefaultTransport
	defer func() { http.DefaultTransport = prev }()
	http.DefaultTransport = origin.Client().Transport
	env := func(*http.Request) (*url.URL, error) {
		if attempts.Add(1) == 1 {
			return nil, nil
		}
		return url.Parse("http://user:private@proxy.invalid:8080")
	}
	environmentProxy.Store(&env)
	p, err := NewProvider(WithAgentResilience(ProviderInput{Type: "openai", Model: "m", BaseURL: origin.URL + "/v1", APIKey: "fixture"}, 2, 1, 0))
	if err != nil {
		t.Fatal(err)
	}
	_, err = p.Complete(t.Context(), []Message{u("private")}, nil)
	if err == nil || !strings.Contains(err.Error(), "HTTPS") || strings.Contains(err.Error(), "private") || received.Load() != 1 || attempts.Load() != 2 {
		t.Fatalf("attempts=%d, received=%d, err=%v", attempts.Load(), received.Load(), err)
	}
}

func TestTransportTLSVerification(t *testing.T) {
	if !consenttest.InHost(t) {
		return
	}
	if err := providertransport.Install(providertransport.Policy{}); err != nil {
		t.Fatal(err)
	}
	var received atomic.Bool
	origin := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { received.Store(true) }))
	defer origin.Close()
	prev := http.DefaultTransport
	defer func() { http.DefaultTransport = prev }()
	base := prev.(*http.Transport).Clone()
	base.TLSClientConfig = &tls.Config{RootCAs: x509.NewCertPool(), InsecureSkipVerify: true}
	http.DefaultTransport = base
	c, err := HTTPClientForProviderProxy("none")
	if err != nil {
		t.Fatal(err)
	}
	resp, err := c.Get(origin.URL)
	if resp != nil {
		_ = resp.Body.Close()
	}
	if err == nil || received.Load() {
		t.Fatal("untrusted provider received a request")
	}
}

func TestTransportLoopbackTunnel(t *testing.T) {
	if !consenttest.InHost(t) {
		return
	}
	if err := providertransport.Install(providertransport.Policy{AllowLoopback: true}); err != nil {
		t.Fatal(err)
	}
	var received atomic.Bool
	proxy := newProviderHTTPSProxy(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		received.Store(r.TLS != nil && r.Host == "example.com" && r.Header.Get("Authorization") == "Bearer fixture")
		_, _ = io.WriteString(w, `{"data":[{"id":"fixture"}]}`)
	}))
	models, err := ListModels(t.Context(), ProviderInput{Type: "openai", BaseURL: "https://example.com/v1", ProxyURL: proxy, APIKey: "fixture"})
	if err != nil || len(models) != 1 || !received.Load() {
		t.Fatalf("verified TLS through local proxy: %v", err)
	}
}

func TestTransportStartupLog(t *testing.T) {
	if !consenttest.InHost(t) {
		return
	}
	if err := providertransport.Install(providertransport.Policy{}); err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{Paths: config.Paths{Home: t.TempDir()}, Providers: []config.ProviderConfig{{
		Name: "test", Type: "neuraldeep", APIKey: "fixture", APIBase: "https://user:private@example.invalid/v1?key=private",
	}}}
	var log strings.Builder
	LogNeuralDeepAuthNotices(slog.New(slog.NewTextHandler(&log, nil)), cfg)
	if strings.Contains(log.String(), "private") || !strings.Contains(log.String(), "HTTPS") {
		t.Errorf("unsafe startup notice: %s", log.String())
	}
}
