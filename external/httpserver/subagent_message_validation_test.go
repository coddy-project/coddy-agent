//go:build http

package httpserver

import (
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
)

func TestSubagentMessageRejectsInvalidInput(t *testing.T) {
	mgr, srv, _ := testHTTPServerPersist(t)
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)
	_, childID := subagentChildFixture(t, mgr, t.TempDir())
	for _, payload := range []string{`{}`, `{"text":" \n\t "}`, `{"attachments":[]}`, `{"attachments":[{"name":"../note","mimeType":"text/plain","data":"YQ=="}]}`, `{"attachments":[{"name":"note","mimeType":"text/plain","data":"https://example.test/a"}]}`, `{"attachments":[{"name":"note","mimeType":"text/plain","path":"a"}]}`, `{"attachments":[{"name":"note","mimeType":"bad;mimetype","data":"YQ=="}]}`} {
		status, body := httpJSON(t, ts, http.MethodPost, "/coddy/sessions/"+childID+"/subagent-message", payload, nil)
		if status != http.StatusBadRequest {
			t.Errorf("invalid message %s: got HTTP %d (%v), want 400", payload, status, body)
		}
	}
}

func TestChildAttachmentLimits(t *testing.T) {
	makeFile := func(n int) childAttachment {
		return childAttachment{"file.bin", "application/octet-stream", base64.StdEncoding.EncodeToString(make([]byte, n))}
	}
	full := makeFile(maxChildAttachmentBytes)
	if _, err := decodeChildAttachments([]childAttachment{full, full}); err != nil {
		t.Fatalf("exact decoded limits rejected: %v", err)
	}
	tiny := makeFile(1)
	for _, files := range [][]childAttachment{{makeFile(maxChildAttachmentBytes + 1)}, {full, full, tiny}, {tiny, tiny, tiny, tiny, tiny}, {{"pixel.png", "image/png", "YQ=="}}} {
		if parts, err := decodeChildAttachments(files); err == nil || len(parts) != 0 {
			t.Fatal("invalid attachment batch accepted")
		}
	}
}

func TestChildAttachmentNamesSurviveSaving(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"отчёт.pdf", "report (final).pdf", "cafe\u0301 ２０２６.txt"} {
		parts, err := decodeChildAttachments([]childAttachment{{name, "application/octet-stream", "YQ=="}})
		if err != nil {
			t.Fatalf("%q: %v", name, err)
		}
		files := []llm.ImagePart{{Name: parts[0].Name, DataURL: parts[0].DataURL}}
		if err := session.SavePartsToAssets(files, dir); err != nil {
			t.Fatal(err)
		}
		want := filepath.Join(session.AssetsPath(dir), name)
		if files[0].FilePath != want {
			t.Fatalf("got %q, want %q", files[0].FilePath, want)
		}
		if data, err := os.ReadFile(want); err != nil || string(data) != "a" {
			t.Fatalf("saved data = %q, err = %v", data, err)
		}
	}
	for _, name := range []string{"", ".", "..", "../report.pdf", `folder\report.pdf`, "C:report.pdf", "report.pdf:stream", "report\n.pdf", "report\u202e.pdf", "CON.txt", "nul .pdf", "LPT².log", " report.pdf", "report.pdf.", strings.Repeat("я", 65)} {
		if _, err := decodeChildAttachments([]childAttachment{{name, "text/plain", "YQ=="}}); err == nil {
			t.Errorf("unsafe name accepted: %q", name)
		}
	}
	if _, err := decodeChildAttachments([]childAttachment{{"empty.txt", "text/plain", ""}}); err == nil {
		t.Error("empty upload accepted")
	}
}

func TestChildAttachmentSVGDoesNotRequireVision(t *testing.T) {
	svg := base64.StdEncoding.EncodeToString([]byte(`<svg xmlns="http://www.w3.org/2000/svg"/>`))
	cfg := &config.Config{}
	parts, err := decodeChildAttachments([]childAttachment{{"diagram.svg", "image/svg+xml", svg}})
	if err != nil {
		t.Fatal(err)
	}
	if err := session.CheckSubagentParts(cfg, "text-only", parts); err != nil {
		t.Fatal(err)
	}
	parts, err = decodeChildAttachments([]childAttachment{{"pixel.png", "image/png", childMessagePNG}})
	if err != nil {
		t.Fatal(err)
	}
	if err := session.CheckSubagentParts(cfg, "text-only", parts); err == nil {
		t.Fatal("PNG accepted without vision")
	}
}
