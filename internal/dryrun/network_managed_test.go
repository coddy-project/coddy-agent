package dryrun

import (
	"context"
	"github.com/EvilFreelancer/coddy-agent/credentials"
	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestProtectedAskRemoteRejectsUnsafeAndRedirects(t *testing.T) {
	cfg := &config.Config{}
	cfg.Paths.Credentials = &credentials.Host{}
	r := &runner{req: Request{Cfg: cfg, Timeout: time.Second}}
	if a := r.askRemote(context.Background(), &http.Client{}, "http://example.test", "secret"); a.err == nil {
		t.Fatal("insecure destination accepted")
	}
	hit := false
	dest := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) { hit = true }))
	defer dest.Close()
	src := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) { http.Redirect(w, req, dest.URL, http.StatusFound) }))
	defer src.Close()
	_ = r.askRemote(context.Background(), &http.Client{}, src.URL, "secret")
	if hit {
		t.Fatal("redirect followed")
	}
}
