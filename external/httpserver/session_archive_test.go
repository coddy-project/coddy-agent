//go:build http

package httpserver

import (
	"archive/zip"
	"bytes"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"testing"
)

func TestSessionArchiveDownload(t *testing.T) {
	s := &exportFeatureState{}
	t.Cleanup(s.close)
	for _, step := range []func() error{s.reset, s.startServer, func() error { return s.sessionWithExchanges(1) }} {
		if err := step(); err != nil {
			t.Fatal(err)
		}
	}
	dir := filepath.Join(s.root, "sessions", s.sessionID)
	if err := os.MkdirAll(filepath.Join(dir, "assets"), 0o700); err != nil {
		t.Fatal(err)
	}
	payload := []byte{0, 0xff, 123, 42}
	if err := os.WriteFile(filepath.Join(dir, "assets", "sample.bin"), payload, 0o600); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(filepath.Join(dir, "messages.json"))
	if err != nil {
		t.Fatal(err)
	}
	res, err := s.ts.Client().Get(s.ts.URL + "/coddy/sessions/" + s.sessionID + "/export")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	data, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	if res.StatusCode != http.StatusOK || res.Header.Get("Content-Type") != "application/zip" {
		t.Fatalf("expected a portable ZIP, got %s (%s): %.120s", res.Status, res.Header.Get("Content-Type"), data)
	}
	z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	f, err := z.Open("session/assets/sample.bin")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	if got, err := io.ReadAll(f); err != nil || !bytes.Equal(got, payload) {
		t.Fatalf("attachment = %x, err %v", got, err)
	}
	if after, err := os.ReadFile(filepath.Join(dir, "messages.json")); err != nil || !bytes.Equal(before, after) {
		t.Fatalf("export changed the conversation: %v", err)
	}
}
