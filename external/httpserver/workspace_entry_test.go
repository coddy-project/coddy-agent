//go:build http

package httpserver

import (
	"bytes"
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestWorkspaceEntryOperations(t *testing.T) {
	e := newChangesEnv(t)
	call := func(body string, want int) {
		t.Helper()
		w := workspaceRequest(e, "POST", "entry", []byte(body), nil)
		if w.Code != want {
			t.Fatalf("%s: got %d: %s", body, w.Code, w.Body.String())
		}
	}
	call(`{"action":"create","kind":"directory","path_rel":"notes"}`, 200)
	call(`{"action":"create","kind":"file","path_rel":"notes/a.txt"}`, 200)
	call(`{"action":"create","kind":"file","path_rel":"notes/a.txt"}`, 409)
	call(`{"action":"delete","kind":"directory","path_rel":"notes"}`, 409)
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		call(`{"action":"rename","kind":"file","path_rel":"notes/a.txt","new_name":"b.txt"}`, 501)
		call(`{"action":"delete","kind":"file","path_rel":"notes/a.txt"}`, 200)
		call(`{"action":"delete","kind":"directory","path_rel":"notes"}`, 200)
		return
	}
	call(`{"action":"rename","kind":"file","path_rel":"notes/a.txt","new_name":"b.txt"}`, 200)
	call(`{"action":"delete","kind":"file","path_rel":"notes/b.txt"}`, 200)
	call(`{"action":"rename","kind":"directory","path_rel":"notes","new_name":"archive"}`, 200)
	call(`{"action":"delete","kind":"directory","path_rel":"archive"}`, 200)
	for _, body := range []string{`{"action":"create","kind":"file","path_rel":"../escape"}`, `{"action":"create","kind":"file","path_rel":".git/config"}`, `{"action":"rename","kind":"file","path_rel":"x","new_name":"../y"}`} {
		call(body, 400)
	}
	writeInWorkspace(t, e.cwd, "one.txt", "one")
	writeInWorkspace(t, e.cwd, "two.txt", "two")
	call(`{"action":"rename","kind":"file","path_rel":"one.txt","new_name":"two.txt"}`, 409)
	b, err := os.ReadFile(filepath.Join(e.cwd, "two.txt"))
	if err != nil || string(b) != "two" {
		t.Fatalf("destination changed: %q %v", b, err)
	}
}

func TestWorkspaceEntryRejectsBinaryAndUnsafeNames(t *testing.T) {
	e := newChangesEnv(t)
	binary := []byte{0, 1, 2, 3, 0xff}
	path := filepath.Join(e.cwd, "binary.dat")
	if err := os.WriteFile(path, binary, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, action := range []string{"delete", "rename"} {
		body, _ := json.Marshal(map[string]string{"action": action, "kind": "file", "path_rel": "binary.dat", "new_name": map[bool]string{true: "renamed", false: ""}[action == "rename"]})
		w := workspaceRequest(e, "POST", "entry", body, nil)
		if w.Code < 400 {
			t.Fatalf("%s accepted binary: %d", action, w.Code)
		}
		got, err := os.ReadFile(path)
		if err != nil || !bytes.Equal(got, binary) {
			t.Fatalf("%s changed binary: %x %v", action, got, err)
		}
		if _, err := os.Lstat(filepath.Join(e.cwd, "renamed")); !os.IsNotExist(err) {
			t.Fatalf("rename destination exists: %v", err)
		}
	}
	for _, name := range []string{"a\x00b", "a\nb", ".git", "NUL.txt", "bad:name"} {
		body, _ := json.Marshal(map[string]string{"action": "create", "kind": "file", "path_rel": name})
		w := workspaceRequest(e, "POST", "entry", body, nil)
		if w.Code != 400 {
			t.Errorf("name %q: %d", name, w.Code)
		}
	}
}

func TestWorkspaceEntryRejectsSymlinkParent(t *testing.T) {
	e := newChangesEnv(t)
	if err := os.Mkdir(filepath.Join(e.cwd, "real"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("real", filepath.Join(e.cwd, "link")); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	w := workspaceRequest(e, "POST", "entry", []byte(`{"action":"create","kind":"file","path_rel":"link/file"}`), nil)
	if w.Code < 400 {
		t.Fatalf("symlink parent accepted: %d", w.Code)
	}
	if _, err := os.Stat(filepath.Join(e.cwd, "real", "file")); !os.IsNotExist(err) {
		t.Fatalf("file created: %v", err)
	}
}

func TestWorkspaceEntryRejectsCapability(t *testing.T) {
	e := newChangesEnv(t)
	writeInWorkspace(t, e.cwd, "token.txt", "text")
	e.srv.SetExtraAuthTokens([]string{"secret"})
	w := workspaceRequest(e, "POST", "media-token", []byte(`{"path_rel":"token.txt"}`), map[string]string{"Authorization": "Bearer secret"})
	var token struct {
		Token string `json:"token"`
	}
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &token) != nil {
		t.Fatalf("mint: %d %s", w.Code, w.Body.String())
	}
	w = workspaceRequest(e, "POST", "entry?access_token="+url.QueryEscape(token.Token), []byte(`{"action":"delete","kind":"file","path_rel":"token.txt"}`), nil)
	if w.Code != 401 {
		t.Fatalf("capability accepted: %d", w.Code)
	}
	if _, err := os.Stat(filepath.Join(e.cwd, "token.txt")); err != nil {
		t.Fatal(err)
	}
}

func TestWorkspaceEntryRejectsUnaddressableRename(t *testing.T) {
	e := newChangesEnv(t)
	writeInWorkspace(t, e.cwd, "source.txt", "original")
	for _, name := range []string{"foo..bar", " leading.txt", "\u00a0target.txt", "target.txt\u00a0"} {
		body := mustJSON(t, map[string]string{"action": "rename", "kind": "file", "path_rel": "source.txt", "new_name": name})
		w := workspaceRequest(e, "POST", "entry", body, nil)
		if w.Code != 400 {
			t.Errorf("name %q: %d %s", name, w.Code, w.Body.String())
		}
	}
	data, err := os.ReadFile(filepath.Join(e.cwd, "source.txt"))
	if err != nil || string(data) != "original" {
		t.Fatalf("source changed: %q %v", data, err)
	}
}
