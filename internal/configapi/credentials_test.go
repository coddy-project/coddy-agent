package configapi

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/credentials"
	"github.com/EvilFreelancer/coddy-agent/internal/config"
)

func credentialEditor(t *testing.T, paths config.Paths) (*Backend, *http.ServeMux) {
	t.Helper()
	if paths.Home == "" {
		paths.Home = t.TempDir()
	}
	paths.ConfigPath = filepath.Join(paths.Home, "config.yaml")
	if err := os.WriteFile(paths.ConfigPath, []byte("providers: []\n"), 0600); err != nil {
		t.Fatal(err)
	}
	c, err := config.LoadWithPaths(paths)
	if err != nil {
		t.Fatal(err)
	}
	b := &Backend{Live: func() *config.Config { return c }, Install: func(next *config.Config) error { c = next; return nil }, Revisions: NewRevisions()}
	mux := http.NewServeMux()
	b.Register(mux)
	return b, mux
}

func credentialRequest(t *testing.T, h http.Handler, method, body string, status int) []byte {
	t.Helper()
	r := httptest.NewRecorder()
	h.ServeHTTP(r, httptest.NewRequest(method, "/coddy/config", strings.NewReader(body)))
	if r.Code != status {
		t.Fatalf("%s: %d, want %d: %s", method, r.Code, status, r.Body.String())
	}
	return r.Body.Bytes()
}

const credentialsBody = `{"providers":[{"name":"work","type":"openai","api_key":"synthetic-key-one"}],"httpserver":{"remotes":[{"name":"lab","url":"https://lab.invalid","token":"synthetic-token-one"}]}}`

func TestCredentialReadback(t *testing.T) {
	b, h := credentialEditor(t, config.Paths{Credentials: credentials.NewSession("test")})
	credentialRequest(t, h, "PUT", credentialsBody, 200)
	raw := credentialRequest(t, h, "GET", "", 200)
	if bytes.Contains(raw, []byte("synthetic-")) {
		t.Error("GET returned saved credentials")
	}
	if !bytes.Contains(raw, []byte(`"api_key_configured":true`)) || !bytes.Contains(raw, []byte(`"token_configured":true`)) {
		t.Error("missing configured state")
	}
	credentialRequest(t, h, "PUT", string(raw), 200)
	token, err := b.Live().HTTPServer.Remotes[0].EffectiveToken()
	if err != nil || b.Live().Providers[0].EffectiveAPIKey() != "synthetic-key-one" || token != "synthetic-token-one" {
		t.Error("unrelated save lost a credential")
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	doc["providers"].([]any)[0].(map[string]any)["clear_api_key"] = true
	doc["httpserver"].(map[string]any)["remotes"].([]any)[0].(map[string]any)["clear_token"] = true
	clearBody, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	credentialRequest(t, h, "PUT", string(clearBody), 200)
	if b.Live().Providers[0].APIKeyRef != "" || b.Live().HTTPServer.Remotes[0].TokenRef != "" {
		t.Error("explicit clear kept credentials")
	}
}

func TestCredentialFailedInstall(t *testing.T) {
	b, h := credentialEditor(t, config.Paths{})
	credentialRequest(t, h, "PUT", credentialsBody, 200)
	b.Install = func(*config.Config) error { return errors.New("test refusal") }
	credentialRequest(t, h, "PUT", strings.ReplaceAll(credentialsBody, "-one", "-two"), 500)
	path := b.Live().Paths.ConfigPath
	for _, p := range []string{path, config.BackupPath(path)} {
		data, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Contains(data, []byte("synthetic-key-one")) || !bytes.Contains(data, []byte("synthetic-token-one")) || bytes.Contains(data, []byte("-two")) {
			t.Errorf("%s contains rejected credentials", filepath.Base(p))
		}
	}
}

func TestCredentialFailedInstallRestoresEachFile(t *testing.T) {
	for _, primaryExists := range []bool{true, false} {
		t.Run(fmt.Sprintf("primary_exists_%t", primaryExists), func(t *testing.T) {
			b, h := credentialEditor(t, config.Paths{})
			path := b.Live().Paths.ConfigPath
			primary := []byte("# original\r\nproviders: []\r\n")
			backup := []byte("# unrelated backup\r\nproviders: []\r\n")
			if primaryExists {
				if err := os.WriteFile(path, primary, 0600); err != nil {
					t.Fatal(err)
				}
			} else if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(config.BackupPath(path), backup, 0600); err != nil {
				t.Fatal(err)
			}
			b.Install = func(*config.Config) error { return errors.New("test refusal") }
			credentialRequest(t, h, "PUT", credentialsBody, 500)
			got, err := os.ReadFile(path)
			if primaryExists && (err != nil || !bytes.Equal(got, primary)) {
				t.Errorf("primary = %q, err = %v", got, err)
			}
			if !primaryExists && !errors.Is(err, os.ErrNotExist) {
				t.Errorf("primary should be absent, err = %v", err)
			}
			got, err = os.ReadFile(config.BackupPath(path))
			if err != nil || !bytes.Equal(got, backup) {
				t.Errorf("backup = %q, err = %v", got, err)
			}
		})
	}
}

func TestCredentialFailedInstallRemovesOnlyCreatedBackup(t *testing.T) {
	b, h := credentialEditor(t, config.Paths{})
	path := b.Live().Paths.ConfigPath
	if err := os.Remove(config.BackupPath(path)); err != nil {
		t.Fatal(err)
	}
	b.Install = func(*config.Config) error { return errors.New("test refusal") }
	credentialRequest(t, h, "PUT", credentialsBody, 500)
	if _, err := os.Lstat(config.BackupPath(path)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("created backup remains: %v", err)
	}
}

func TestCredentialSaveRejectsBackupSymlink(t *testing.T) {
	b, h := credentialEditor(t, config.Paths{})
	path := b.Live().Paths.ConfigPath
	backup := config.BackupPath(path)
	if err := os.Remove(backup); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(filepath.Dir(path), "foreign")
	if err := os.WriteFile(target, []byte("foreign"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, backup); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	credentialRequest(t, h, "PUT", credentialsBody, 500)
	info, err := os.Lstat(backup)
	if err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("backup symlink changed: %v", err)
	}
	if got, err := os.ReadFile(target); err != nil || string(got) != "foreign" {
		t.Fatalf("foreign target changed: %q, %v", got, err)
	}
	if got, err := os.ReadFile(path); err != nil || !bytes.Equal(got, before) {
		t.Fatalf("primary changed: %q, %v", got, err)
	}
}

func TestCredentialSaveRejectsBackupDirectory(t *testing.T) {
	b, h := credentialEditor(t, config.Paths{})
	path := b.Live().Paths.ConfigPath
	backup := config.BackupPath(path)
	if err := os.Remove(backup); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(backup, 0700); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	credentialRequest(t, h, "PUT", credentialsBody, 500)
	if got, err := os.ReadFile(path); err != nil || !bytes.Equal(got, before) {
		t.Fatalf("primary changed: %q, %v", got, err)
	}
	if info, err := os.Stat(backup); err != nil || !info.IsDir() {
		t.Fatalf("backup directory changed: %v", err)
	}
}

type testVault struct {
	entries            map[credentials.Key]string
	failRemote, locked bool
	reads              int
}

func (s *testVault) Put(k credentials.Key, v string) error {
	if s.failRemote && k.Purpose == "remote-bearer" {
		return errors.New("rejected " + v)
	}
	s.entries[k] = v
	return nil
}
func (s *testVault) Get(k credentials.Key) (string, error) {
	s.reads++
	if s.locked {
		return "", errors.New("locked " + s.entries[k])
	}
	return s.entries[k], nil
}
func (s *testVault) Delete(k credentials.Key) error { delete(s.entries, k); return nil }

func TestCredentialLifecycle(t *testing.T) {
	t.Setenv("WORK_API_KEY", "forbidden-fallback")
	vault := &testVault{entries: map[credentials.Key]string{}}
	b, h := credentialEditor(t, config.Paths{Credentials: credentials.New("alice", vault)})
	var log bytes.Buffer
	b.Log = slog.New(slog.NewTextHandler(&log, nil))
	validate := httptest.NewRecorder()
	h.ServeHTTP(validate, httptest.NewRequest("POST", "/coddy/config/validate", strings.NewReader(credentialsBody)))
	if validate.Code != 200 || len(vault.entries) != 0 {
		t.Fatal("validation changed the store or failed")
	}
	credentialRequest(t, h, "PUT", credentialsBody, 200)
	first := b.Live()
	stale := credentialRequest(t, h, "GET", "", 200)
	paths := first.Paths
	paths.Credentials = credentials.New("alice", vault)
	restart, err := config.LoadWithPaths(paths)
	if err != nil || vault.reads != 0 || len(vault.entries) != 2 {
		t.Fatalf("unexpected reload: %v, %d reads, %d records", err, vault.reads, len(vault.entries))
	}
	if restart.Providers[0].EffectiveAPIKey() != "synthetic-key-one" {
		t.Fatal("key unavailable after restart")
	}
	p, r := first.Providers[0], first.HTTPServer.Remotes[0]
	p.APIBase = "https://other.invalid"
	if _, err := p.EffectiveAPIKeyContextErr(t.Context()); !errors.Is(err, credentials.ErrUnavailable) {
		t.Fatal("changed endpoint accepted")
	}
	r.TokenRef = p.APIKeyRef
	if _, err := r.EffectiveToken(); !errors.Is(err, credentials.ErrUnavailable) {
		t.Fatal("provider reference used as remote token")
	}
	for _, host := range []*credentials.Host{credentials.New("bob", vault), credentials.NewSession("alice"), credentials.New("alice", nil)} {
		paths.Credentials = host
		foreign, err := config.LoadWithPaths(paths)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := foreign.Providers[0].EffectiveAPIKeyContextErr(t.Context()); !errors.Is(err, credentials.ErrUnavailable) {
			t.Fatal("foreign or missing store fell back")
		}
	}
	paths.Credentials = nil
	if _, err := config.LoadWithPaths(paths); err == nil {
		t.Fatal("standalone load accepted host credentials")
	}
	vault.locked = true
	if _, err := first.Providers[0].EffectiveAPIKeyContextErr(t.Context()); err != credentials.ErrUnavailable {
		t.Fatal("backend error not sanitized")
	}
	vault.locked = false
	next := strings.ReplaceAll(credentialsBody, "-one", "-two")
	install := b.Install
	for _, failure := range []string{"store", "install"} {
		vault.failRemote = failure == "store"
		if failure == "install" {
			b.Install = func(*config.Config) error { return errors.New("install refused") }
		}
		response := credentialRequest(t, h, "PUT", next, 500)
		if bytes.Contains(response, []byte("synthetic-")) || strings.Contains(log.String(), "synthetic-") {
			t.Fatal("diagnostics leaked credentials")
		}
		restored, err := config.LoadWithPaths(first.Paths)
		if err != nil || len(vault.entries) != 2 || restored.Providers[0].EffectiveAPIKey() != "synthetic-key-one" {
			t.Fatalf("%s failure lost working record or retained staged record: %v", failure, err)
		}
	}
	b.Install = install
	credentialRequest(t, h, "PUT", next, 200)
	credentialRequest(t, h, "PUT", string(stale), 200)
	if len(vault.entries) != 2 || first.Providers[0].EffectiveAPIKey() != "" || b.Live().Providers[0].EffectiveAPIKey() != "synthetic-key-two" {
		t.Fatal("rotation or stale update retained the old generation")
	}
	if got, err := b.Live().HTTPServer.Remotes[0].EffectiveToken(); err != nil || got != "synthetic-token-two" {
		t.Fatal("rotated remote is not usable")
	}
	if err := config.DryRunUCICommands(first.Paths, []config.UCICommand{{Op: config.UCIOpSet, Path: "providers[0].api_key", Value: "synthetic-plaintext"}}); err == nil {
		t.Fatal("self-configuration accepted plaintext")
	}
	credentialRequest(t, h, "PUT", `{"providers":[{"name":"work","type":"anthropic"}]}`, 200)
	if len(vault.entries) != 0 || b.Live().Providers[0].EffectiveAPIKey() != "" {
		t.Fatal("switching provider or removing remote retained a credential")
	}
	if strings.Contains(strings.Join(os.Environ(), "\n"), "synthetic-key-") {
		t.Fatal("host secrets entered the child process environment")
	}
}

func TestCredentialFailedRollbackRetainsRecords(t *testing.T) {
	for _, file := range []string{"primary", "backup"} {
		t.Run(file, func(t *testing.T) {
			vault := &testVault{entries: map[credentials.Key]string{}}
			b, h := credentialEditor(t, config.Paths{Credentials: credentials.New("alice", vault)})
			credentialRequest(t, h, "PUT", credentialsBody, 200)
			path := b.Live().Paths.ConfigPath
			if file == "backup" {
				path = config.BackupPath(path)
			}
			var log bytes.Buffer
			b.Log = slog.New(slog.NewTextHandler(&log, nil))
			b.Install = func(*config.Config) error {
				if err := os.Rename(path, path+".candidate"); err != nil {
					t.Fatal(err)
				}
				if err := os.Mkdir(path, 0700); err != nil {
					t.Fatal(err)
				}
				return errors.New("test refusal")
			}
			response := credentialRequest(t, h, "PUT", strings.ReplaceAll(credentialsBody, "-one", "-two"), 500)
			if len(vault.entries) != 4 {
				t.Errorf("rollback lost records: got %d, want 4", len(vault.entries))
			}
			if !bytes.Contains(response, []byte("rollback failed")) || bytes.Contains(response, []byte("test refusal")) {
				t.Errorf("unsafe or unclear response: %s", response)
			}
			if !strings.Contains(log.String(), "coddy config rollback") {
				t.Error("rollback failure not logged")
			}
			candidate, err := os.ReadFile(path + ".candidate")
			if err != nil || !bytes.Contains(candidate, []byte("api_key_ref:")) || !bytes.Contains(candidate, []byte("token_ref:")) {
				t.Fatalf("candidate references missing: %s, %v", candidate, err)
			}
		})
	}
}

func TestCredentialPUTTrimsWhitespace(t *testing.T) {
	vault := &testVault{entries: map[credentials.Key]string{}}
	b, h := credentialEditor(t, config.Paths{Credentials: credentials.New("alice", vault)})
	body := strings.ReplaceAll(strings.ReplaceAll(credentialsBody, "synthetic-key-one", "  synthetic-key-one  "), "synthetic-token-one", "  synthetic-token-one  ")
	credentialRequest(t, h, "PUT", body, 200)
	token, err := b.Live().HTTPServer.Remotes[0].EffectiveToken()
	if got := b.Live().Providers[0].EffectiveAPIKey(); got != "synthetic-key-one" || err != nil || token != "synthetic-token-one" {
		t.Fatalf("credentials not trimmed: key %q token %q err %v", got, token, err)
	}
}

func TestCredentialSaveRejectsPrimarySymlink(t *testing.T) {
	b, h := credentialEditor(t, config.Paths{})
	path := b.Live().Paths.ConfigPath
	target := filepath.Join(filepath.Dir(path), "foreign")
	if err := os.WriteFile(target, []byte("providers: []\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, path); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	credentialRequest(t, h, "PUT", credentialsBody, 500)
	info, err := os.Lstat(path)
	if err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("primary symlink changed: %v", err)
	}
	if got, err := os.ReadFile(target); err != nil || string(got) != "providers: []\n" {
		t.Fatalf("foreign target changed: %q, %v", got, err)
	}
}
