package remote

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/EvilFreelancer/coddy-agent/internal/sessioncmd"
)

func portableArchiveMux(t *testing.T, prefix string, handle func(w http.ResponseWriter, r *http.Request)) (*httptest.Server, *Handler) {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, prefix+"/") {
			t.Errorf("request escaped node prefix: %s", r.URL.Path)
			http.NotFound(w, r)
			return
		}
		handle(w, r)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	h, err := NewHandler(Options{BaseURL: srv.URL + prefix, Token: "archive-token"})
	if err != nil {
		t.Fatal(err)
	}
	return srv, h
}

func exportInfoJSON() string {
	return `{"id":"sess_target","title":"archive","cwd":"/work","model":"fake/model","createdAt":"2026-01-01T00:00:00Z","updatedAt":"2026-01-01T00:00:00Z","files":3,"entries":7,"bytes":12,"modelAvailable":true}`
}

func remoteTestArchive(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	z := zip.NewWriter(&buf)
	var files []map[string]any
	for name, data := range map[string]string{"session/session.json": `{"version":1,"id":"sess_target"}`, "session/messages.json": `{"version":1,"messages":[]}`} {
		w, err := z.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(w, data); err != nil {
			t.Fatal(err)
		}
		files = append(files, map[string]any{"path": name, "size": len(data), "sha256": fmt.Sprintf("%x", sha256.Sum256([]byte(data)))})
	}
	w, err := z.Create("manifest.json")
	if err != nil {
		t.Fatal(err)
	}
	if err := json.NewEncoder(w).Encode(map[string]any{"format": "coddy.session", "version": 1, "files": files}); err != nil {
		t.Fatal(err)
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestExportSessionArchiveUsesPreviewThenStreamsTheZip(t *testing.T) {
	prefix := "/swarm/nodes/worker"
	payload := remoteTestArchive(t)
	var calls []string
	_, h := portableArchiveMux(t, prefix, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != prefix+"/coddy/sessions/sess_target/export" {
			t.Errorf("unexpected export request: %s %s", r.Method, r.URL)
			http.NotFound(w, r)
			return
		}
		if r.Header.Get("Authorization") != "Bearer archive-token" {
			t.Errorf("missing bearer token")
		}
		if r.ContentLength != 0 {
			t.Errorf("GET carried a body length: %d", r.ContentLength)
		}
		switch r.URL.Query().Get("preview") {
		case "1":
			calls = append(calls, "preview")
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, exportInfoJSON())
		case "":
			calls = append(calls, "download")
			w.Header().Set("Content-Type", "application/zip")
			_, _ = w.Write(payload)
		default:
			t.Errorf("unexpected preview query: %s", r.URL.RawQuery)
		}
	})
	var out bytes.Buffer
	info, err := h.ExportSessionArchive(context.Background(), "sess_target", &out)
	if err != nil {
		t.Fatalf("export: %v", err)
	}
	if info.ID != "sess_target" || info.Entries != 7 || !bytes.Equal(out.Bytes(), payload) {
		t.Fatalf("info=%+v body=%q", info, out.String())
	}
	if strings.Join(calls, ",") != "preview,download" {
		t.Fatalf("calls = %v", calls)
	}

	calls = nil
	out.Reset()
	info, err = h.ExportSessionArchive(context.Background(), "sess_target", nil)
	if err != nil || info.Entries != 7 || out.Len() != 0 || strings.Join(calls, ",") != "preview" {
		t.Fatalf("preview-only: info=%+v body=%d calls=%v err=%v", info, out.Len(), calls, err)
	}
}

type gatedArchiveReader struct {
	ready     <-chan struct{}
	once      sync.Once
	remaining int
}

func (r *gatedArchiveReader) Read(p []byte) (int, error) {
	r.once.Do(func() { <-r.ready })
	if r.remaining == 0 {
		return 0, io.EOF
	}
	n := len(p)
	if n > r.remaining {
		n = r.remaining
	}
	if n > 977 {
		n = 977
	}
	for i := range p[:n] {
		p[i] = byte(i)
	}
	r.remaining -= n
	return n, nil
}

func TestMergeAndRestoreSessionArchivePostExplicitActionsWithoutBuffering(t *testing.T) {
	prefix := "/swarm/nodes/worker"
	ready := make(chan struct{})
	var closeReady sync.Once
	var requests []string
	_, h := portableArchiveMux(t, prefix, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != prefix+"/coddy/sessions/sess_target/import" {
			t.Errorf("unexpected import request: %s %s", r.Method, r.URL)
			http.NotFound(w, r)
			return
		}
		closeReady.Do(func() { close(ready) })
		if r.Header.Get("Authorization") != "Bearer archive-token" {
			t.Errorf("missing bearer token")
		}
		if got := r.Header.Get("Content-Type"); got != "application/zip" {
			t.Errorf("Content-Type = %q", got)
		}
		n, err := io.Copy(io.Discard, r.Body)
		if err != nil || n != 2<<20 {
			t.Errorf("streamed body bytes = %d, %v", n, err)
		}
		q := r.URL.Query()
		requests = append(requests, r.URL.RawQuery)
		switch q.Get("action") {
		case "merge":
			if len(q) != 1 || q.Has("fresh") {
				t.Errorf("merge query = %s", r.URL.RawQuery)
			}
		case "restore":
			if len(q) != 2 || q.Get("project") != "../destination project" {
				t.Errorf("restore query = %s", r.URL.RawQuery)
			}
		default:
			t.Errorf("missing explicit action: %s", r.URL.RawQuery)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, exportInfoJSON())
	})

	for _, run := range []struct {
		name string
		call func(io.Reader) error
	}{
		{"merge", func(src io.Reader) error {
			_, err := h.MergeSessionArchive(context.Background(), "sess_target", src)
			return err
		}},
		{"restore", func(src io.Reader) error {
			_, err := h.RestoreSessionArchive(context.Background(), "sess_target", "../destination project", src)
			return err
		}},
	} {
		t.Run(run.name, func(t *testing.T) {
			done := make(chan error, 1)
			go func() { done <- run.call(&gatedArchiveReader{ready: ready, remaining: 2 << 20}) }()
			select {
			case err := <-done:
				if err != nil {
					t.Fatalf("action: %v", err)
				}
			case <-time.After(3 * time.Second):
				t.Fatal("the archive was buffered before the request started")
			}
		})
	}
	if len(requests) != 2 || !strings.Contains(requests[0], "action=merge") || !strings.Contains(requests[1], "action=restore") {
		t.Fatalf("queries = %v", requests)
	}
	if got, err := url.QueryUnescape(requests[1]); err != nil || !strings.Contains(got, "project=../destination project") {
		t.Fatalf("restore project query = %q (%v)", requests[1], err)
	}
}

func TestPortableArchiveRejectsRedirects(t *testing.T) {
	prefix := "/swarm/nodes/worker"
	_, h := portableArchiveMux(t, prefix, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Location", "https://evil.example/coddy/sessions/sess_target/export")
		w.WriteHeader(http.StatusTemporaryRedirect)
	})
	var out bytes.Buffer
	if _, err := h.ExportSessionArchive(context.Background(), "sess_target", &out); err == nil {
		t.Fatal("export followed or accepted a redirect")
	}
	if _, err := h.MergeSessionArchive(context.Background(), "sess_target", strings.NewReader("zip")); err == nil {
		t.Fatal("merge followed or accepted a redirect")
	}
}

func TestPortableArchiveErrorsKeepTheRemoteStatus(t *testing.T) {
	prefix := ""
	_, h := portableArchiveMux(t, prefix, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusConflict)
		_, _ = io.WriteString(w, `{"error":{"message":"session is busy"}}`)
	})
	if _, err := h.MergeSessionArchive(context.Background(), "sess_target", strings.NewReader("zip")); err == nil || !strings.Contains(err.Error(), "session is busy") {
		t.Fatalf("merge error = %v", err)
	} else {
		var ae *apiError
		if !errors.As(err, &ae) || ae.status != http.StatusConflict {
			t.Fatalf("status not retained: %#v", err)
		}
	}
}

func TestExportSessionArchiveDownloadCancellation(t *testing.T) {
	prefix := ""
	downloadStarted := make(chan struct{})
	var once sync.Once
	_, h := portableArchiveMux(t, prefix, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("preview") == "1" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, exportInfoJSON())
			return
		}
		once.Do(func() { close(downloadStarted) })
		w.Header().Set("Content-Type", "application/zip")
		w.WriteHeader(http.StatusOK)
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
		<-r.Context().Done()
	})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, err := h.ExportSessionArchive(ctx, "sess_target", io.Discard)
		done <- err
	}()
	select {
	case <-downloadStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("download did not start")
	}
	cancel()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("cancelled export succeeded")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("cancelled export did not stop")
	}
}

func TestExportSessionArchiveRejectsPartialDownload(t *testing.T) {
	for _, tc := range []struct {
		name    string
		status  int
		payload string
	}{
		{"empty", 200, ""}, {"truncated", 200, "PK\x03\x04short"}, {"partial", 206, string(remoteTestArchive(t))}, {"no manifest", 200, "PK\x05\x06" + strings.Repeat("\x00", 18)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, h := portableArchiveMux(t, "", func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Query().Has("preview") {
					w.Header().Set("Content-Type", "application/json")
					_, _ = io.WriteString(w, exportInfoJSON())
					return
				}
				w.Header().Set("Content-Type", "application/zip")
				w.WriteHeader(tc.status)
				_, _ = io.WriteString(w, tc.payload)
			})
			path := filepath.Join(t.TempDir(), "failed.zip")
			err := sessioncmd.WriteArchive(path, func(out io.Writer) error {
				_, err := h.ExportSessionArchive(t.Context(), "sess_target", out)
				return err
			})
			if err == nil {
				t.Error("incomplete archive accepted")
			}
			if _, err := os.Lstat(path); !os.IsNotExist(err) {
				t.Error("incomplete archive published")
			}
		})
	}
}
