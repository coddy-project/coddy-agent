//go:build http && swarm

package httpserver

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/credentials"
	swarmserver "github.com/EvilFreelancer/coddy-agent/external/swarm"
	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
	swarmdto "github.com/EvilFreelancer/coddy-agent/internal/swarm"
)

func TestProjectArchiveRemoteRoundTrip(t *testing.T) {
	fixture := newProjectArchiveFixture(t)
	log := slog.New(slog.DiscardHandler)
	nodeCfg := *fixture.mgr.Cfg()
	nodeCfg.HTTPServer.AuthToken = "archive-node-token"
	nodeServer := New(&nodeCfg, fixture.mgr, log, fixture.workspace)
	nodeServer.SetExtraAuthTokens([]string{nodeCfg.HTTPServer.AuthToken})
	t.Cleanup(nodeServer.Drain)
	node := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("revision") == "must-not-reach-node" {
			t.Error("managed remote forwarded a local-only copy request")
		}
		if r.Header.Get("Authorization") != "Bearer archive-node-token" || r.Header.Get("Cookie") != "" {
			t.Error("node received wrong credentials or an ambient cookie")
		}
		nodeServer.Handler().ServeHTTP(w, r)
	}))
	t.Cleanup(node.Close)
	relayCfg := &config.Config{}
	relayCfg.Swarm.Host = "127.0.0.1"
	relayCfg.Swarm.AuthToken = "upstream-test-token"
	relayCfg.Swarm.PairingTokens = []string{"archive-pair-token"}
	relayServer, err := swarmserver.New(relayCfg, log)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(relayServer.Close)
	relay := httptest.NewServer(relayServer.Handler())
	t.Cleanup(relay.Close)
	register, err := json.Marshal(swarmdto.RegisterRequest{Name: "archive", Kind: swarmdto.KindAgent, Transport: swarmdto.TransportDirect, AdvertiseURL: node.URL, InstanceUUID: "archive-test-node", Token: nodeCfg.HTTPServer.AuthToken, Version: "test"})
	if err != nil {
		t.Fatal(err)
	}
	archiveRemoteRequest(t, relay.Client(), http.MethodPost, relay.URL+"/swarm/register", "archive-pair-token", "", "application/json", register, 200)
	for _, tc := range []struct{ name, upstream, mount string }{{"direct", node.URL, ""}, {"relay", relay.URL, swarmdto.MountPath + "archive"}} {
		t.Run(tc.name, func(t *testing.T) {
			home := t.TempDir()
			paths := config.Paths{Home: home, CWD: home, ConfigPath: filepath.Join(home, "config.yaml"), Credentials: credentials.New("test", archiveRemoteStore{transport: tc.name})}
			configYAML := "httpserver:\n  auth_token: local-test-token\n  remotes:\n    - name: test\n      url: " + tc.upstream + "\n      token_ref: " + strings.Repeat("a", 32) + "\n"
			if err := os.WriteFile(paths.ConfigPath, []byte(configYAML), 0600); err != nil {
				t.Fatal(err)
			}
			cfg, err := config.LoadWithPaths(paths)
			if err != nil {
				t.Fatal(err)
			}
			mgr := session.NewManager(cfg, noopSender{}, nil, log, home, nil)
			server := New(cfg, mgr, log, home)
			t.Cleanup(server.Drain)
			local := httptest.NewServer(server.Handler())
			t.Cleanup(local.Close)
			root := local.URL + cfg.HTTPServer.Remotes[0].TokenRoute() + tc.mount + "/coddy/projects/"
			request := func(method, path, typ string, body []byte, code int) ([]byte, http.Header) {
				return archiveRemoteRequest(t, local.Client(), method, root+path, cfg.HTTPServer.AuthToken, local.URL, typ, body, code)
			}
			export := fixture.projectID + "/export"
			preview, _ := request(http.MethodGet, export+"?preview=1", "", nil, 200)
			var info session.ProjectArchiveInfo
			if err := json.Unmarshal(preview, &info); err != nil || info.Review == "" {
				t.Fatalf("preview: %s (%v)", preview, err)
			}
			data, header := request(http.MethodGet, export+"?review="+url.QueryEscape(info.Review), "", nil, 200)
			if header.Get("Content-Type") != "application/zip" || !strings.Contains(header.Get("Content-Disposition"), ".project.zip") {
				t.Fatalf("download headers: %v", header)
			}
			if _, err := zip.NewReader(bytes.NewReader(data), int64(len(data))); err != nil {
				t.Fatal(err)
			}
			for _, value := range []string{"bytes=0-5", "bytes=0-5,10-12"} {
				req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, root+export+"?review="+url.QueryEscape(info.Review), nil)
				if err != nil {
					t.Fatal(err)
				}
				req.Header.Set("Authorization", "Bearer "+cfg.HTTPServer.AuthToken)
				req.Header.Set("Origin", local.URL)
				req.Header.Set("X-Coddy-Remote", "1")
				req.Header.Set("Range", value)
				res, err := local.Client().Do(req)
				if err != nil {
					t.Fatal(err)
				}
				archive, err := io.ReadAll(res.Body)
				_ = res.Body.Close()
				if err != nil || res.StatusCode != 200 || res.Header.Get("Content-Type") != "application/zip" || res.Header.Get("Content-Range") != "" {
					t.Fatalf("range %q: status %d, headers %v, length %d, error %v", value, res.StatusCode, res.Header, len(archive), err)
				}
				if _, err := zip.NewReader(bytes.NewReader(archive), int64(len(archive))); err != nil {
					t.Fatal(err)
				}
			}
			request(http.MethodPost, "import?preview=1", "application/zip|text/plain", data, 415)
			request(http.MethodPost, "import?preview=1", "application/zip", data, 200)
			restored, _ := request(http.MethodPost, "import?name="+url.QueryEscape("Archive "+tc.name), "application/zip", data, 201)
			if err := json.Unmarshal(restored, &info); err != nil {
				t.Fatal(err)
			}
			payload, err := os.ReadFile(filepath.Join(info.CWD, "assets", "logo.bin"))
			if err != nil || !bytes.Equal(payload, []byte{0, 255, 1, 2, 3}) {
				t.Fatalf("binary payload: %v (%v)", payload, err)
			}
			copies := filepath.Join(fixture.mgr.Cfg().Paths.Home, "project-copies")
			if filepath.Base(info.CWD) != "main" || !session.SameWorkspacePath(filepath.Dir(filepath.Dir(info.CWD)), copies) {
				t.Fatalf("import not on node: %q", info.CWD)
			}
			request(http.MethodGet, "missing/export?preview=1", "", nil, 404)
			for _, method := range []string{http.MethodGet, http.MethodDelete} {
				request(method, info.ID+"/copy?confirm=forget&revision=must-not-reach-node", "", nil, 404)
				for _, action := range []string{"copy", "%63opy"} {
					nested := relay.URL + swarmdto.MountPath + "archive" + swarmdto.MountPath + "child/coddy/projects/" + info.ID + "/" + action
					denied, _ := archiveRemoteRequest(t, relay.Client(), method, nested, relayCfg.Swarm.AuthToken, "", "", nil, 404)
					if !bytes.Contains(denied, []byte("not carried by a node mount")) {
						t.Fatalf("nested path was not blocked at the relay: %s", denied)
					}
				}
			}
			copyURL := node.URL + "/coddy/projects/" + info.ID + "/copy"
			previewBody, previewHeaders := archiveRemoteRequest(t, node.Client(), http.MethodGet, copyURL, nodeCfg.HTTPServer.AuthToken, "", "", nil, 200)
			var copyInfo session.ProjectCopyPreview
			if err := json.Unmarshal(previewBody, &copyInfo); err != nil || copyInfo.Revision == "" || copyInfo.Files == 0 || copyInfo.Chats == 0 || previewHeaders.Get("Cache-Control") != "no-store" {
				t.Fatalf("copy preview: %s (%v)", previewBody, err)
			}
			archiveRemoteRequest(t, node.Client(), http.MethodDelete, copyURL+"?confirm=forget&revision=stale", nodeCfg.HTTPServer.AuthToken, "", "", nil, 409)
			archiveRemoteRequest(t, node.Client(), http.MethodDelete, copyURL+"?confirm=forget&revision="+url.QueryEscape(copyInfo.Revision), nodeCfg.HTTPServer.AuthToken, "", "", nil, 204)
			archiveRemoteRequest(t, node.Client(), http.MethodGet, copyURL, nodeCfg.HTTPServer.AuthToken, "", "", nil, 404)
			if kept, err := os.ReadFile(filepath.Join(info.CWD, "assets", "logo.bin")); err != nil || !bytes.Equal(kept, payload) {
				t.Fatalf("copy file not preserved: %v (%v)", kept, err)
			}
			for _, id := range info.SessionIDs {
				archiveRemoteRequest(t, node.Client(), http.MethodGet, node.URL+"/coddy/sessions/"+id+"/messages", nodeCfg.HTTPServer.AuthToken, "", "", nil, 200)
			}
		})
	}
}

type archiveRemoteStore struct {
	remoteForwardStore
	transport string
}

func (s archiveRemoteStore) Get(key credentials.Key) (string, error) {
	if s.transport == "direct" {
		return "archive-node-token", nil
	}
	return s.remoteForwardStore.Get(key)
}

func archiveRemoteRequest(t *testing.T, client *http.Client, method, address, token, origin, contentType string, body []byte, want int) ([]byte, http.Header) {
	t.Helper()
	r, err := http.NewRequestWithContext(t.Context(), method, address, bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	r.Header.Set("Authorization", "Bearer "+token)
	for _, value := range strings.Split(contentType, "|") {
		r.Header.Add("Content-Type", value)
	}
	if origin != "" {
		r.Header.Set("Origin", origin)
		r.Header.Set("X-Coddy-Remote", "1")
		r.Header.Set("Cookie", "ambient=local-only")
	}
	res, err := client.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	data, err := io.ReadAll(res.Body)
	if err != nil || res.StatusCode != want {
		t.Fatalf("%s %s: got %d want %d: %s (%v)", method, address, res.StatusCode, want, data, err)
	}
	return data, res.Header
}
