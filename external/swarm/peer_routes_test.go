//go:build swarm

package swarm

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"testing/iotest"

	"github.com/cucumber/godog"

	"github.com/EvilFreelancer/coddy-agent/internal/config"
	swarmdto "github.com/EvilFreelancer/coddy-agent/internal/swarm"
)

func registerPeerTarget(t *testing.T, s *Server, kind, name, url, token string) string {
	t.Helper()
	res, err := s.registry.Register(swarmdto.RegisterRequest{Name: name, Kind: kind, InstanceUUID: name,
		Transport: swarmdto.TransportDirect, AdvertiseURL: url, Token: token})
	if err != nil {
		t.Fatal(err)
	}
	return res.LeaseSecret
}

func TestSwarmPeerRoutesFeature(t *testing.T) {
	suite := godog.TestSuite{Name: "swarm_peer_routes", Options: &godog.Options{Strict: true, Format: "progress", TestingT: t, Paths: []string{"../../features/swarm_peer_routes.feature"}}, ScenarioInitializer: func(sc *godog.ScenarioContext) {
		var upper, lower *Server
		var alice, leaf, child string
		var reply *httptest.ResponseRecorder
		var count atomic.Int32
		registerWorker := func(parent *Server, name string) string {
			worker := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				count.Add(1)
				var in map[string]any
				if r.Method != "POST" || r.URL.RequestURI() != "/coddy/swarm/evals" || r.Header.Get("Authorization") != "Bearer worker-token" || r.Header.Get(swarmdto.PeerNodeHeader) != "" || r.Header.Get(SwarmPathHeader) != "" || json.NewDecoder(r.Body).Decode(&in) != nil || len(in) != 2 || in["code"] != "return 21*2" || in["timeout_seconds"] != float64(5) {
					t.Errorf("%s got the wrong request", name)
				}
				_, _ = fmt.Fprint(w, `{"result":42,"private":"ignore"}`)
			}))
			t.Cleanup(worker.Close)
			return registerPeerTarget(t, parent, swarmdto.KindAgent, name, worker.URL, "worker-token")
		}
		sc.Step(`^alice and bob are agents on the same relay$`, func() {
			upper = peerFixture(t, "hub")
			alice = peerRegisterFixture(t, upper, "alice", swarmdto.KindAgent, "")
			registerWorker(upper, "bob")
		})
		sc.Step(`^an upper agent and a lower relay with its own agent$`, func() {
			upper, lower = peerFixture(t, "hub"), peerFixture(t, "branch")
			alice = peerRegisterFixture(t, upper, "alice", swarmdto.KindAgent, "")
			leaf = registerWorker(lower, "leaf")
			branch := httptest.NewServer(lower.Handler())
			t.Cleanup(branch.Close)
			child = registerPeerTarget(t, upper, swarmdto.KindRelay, "lower", branch.URL, peersTestClient)
		})
		sc.Step(`^the upper agent lists its peers$`, func() {
			reply = peerRequestFixture(upper, "GET", "/swarm/peers", "alice", alice, "", "")
		})
		sc.Step(`^the upper agent sees the route lower/leaf without connection details$`, func() error {
			body := reply.Body.String()
			if reply.Code != 200 || !strings.Contains(body, `"name":"lower/leaf"`) || strings.Contains(body, "127.0.0.1") || strings.Contains(body, "token") || strings.Contains(body, "alice") {
				return fmt.Errorf("unexpected peer list %d %s", reply.Code, body)
			}
			return nil
		})
		submit := func(route string) {
			body := fmt.Sprintf(`{"to":%q,"code":"return 21*2","timeout_seconds":5}`, route)
			reply = peerRequestFixture(upper, http.MethodPost, swarmdto.PeerEvalPath, "alice", alice, body, "")
		}
		sc.Step(`^alice submits a script to bob through their relay$`, func() { submit("bob") })
		sc.Step(`^the upper agent submits a script to lower/leaf$`, func() { submit("lower/leaf") })
		checkResult := func() error {
			if count.Load() != 1 || reply.Code != 200 || strings.TrimSpace(reply.Body.String()) != `{"result":42}` {
				return fmt.Errorf("calls %d, response %d %s", count.Load(), reply.Code, reply.Body)
			}
			return nil
		}
		sc.Step(`^alice receives the result from bob without using a relay client token$`, checkResult)
		sc.Step(`^only the leaf receives the script and its own credential$`, checkResult)
		sc.Step(`^a lower agent cannot list or address the upper agent$`, func() error {
			list := peerRequestFixture(lower, "GET", "/swarm/peers", "leaf", leaf, "", "")
			if list.Code != 200 || strings.Contains(list.Body.String(), "alice") || strings.Contains(list.Body.String(), "hub") {
				return fmt.Errorf("lower peer list %d %s", list.Code, list.Body)
			}
			for _, route := range []string{"alice", "hub/alice"} {
				w := peerRequestFixture(lower, "POST", "/swarm/peers/evals", "leaf", leaf, fmt.Sprintf(`{"to":%q,"code":"return 1"}`, route), "")
				if w.Code != 404 {
					return fmt.Errorf("upward request returned %d", w.Code)
				}
			}
			for _, p := range []string{"/swarm/peers", "/swarm/peers/evals"} {
				method := "GET"
				if strings.HasSuffix(p, "evals") {
					method = "POST"
				}
				w := peerRequestFixture(upper, method, p, "lower", child, `{"to":"alice","code":"return 1"}`, "")
				if w.Code != 401 && w.Code != 403 {
					return fmt.Errorf("relay lease used as an upper agent: %d %s", w.Code, w.Body)
				}
			}
			return nil
		})
	}}
	if suite.Run() != 0 {
		t.Fatal("swarm peer routing failed")
	}
}

func TestPeerEvalIsolation(t *testing.T) {
	s := peerFixture(t, "hub")
	alice := peerRegisterFixture(t, s, "alice", swarmdto.KindAgent, "")
	const body = `{"to":"worker","code":"return 1"}`
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.URL.Path != "/coddy/swarm/evals" || r.Header.Get("Authorization") != "Bearer private" {
			t.Error("not a fixed eval request")
		}
		_, _ = fmt.Fprint(w, `{"result":false}`)
	}))
	defer server.Close()
	registerPeerTarget(t, s, swarmdto.KindAgent, "worker", server.URL, "private")
	for _, tc := range []struct {
		token, body, origin string
		status              int
	}{
		{peersTestClient, body, "", 401}, {peersTestPair, body, "", 401}, {alice, body, "null", 403},
		{alice, `{"to":"../worker","code":"return 1"}`, "", 400}, {alice, `{"to":"worker","code":"return 1","method":"POST"}`, "", 400},
		{alice, `{"to":"worker","code":"return 1","code":"return 2"}`, "", 400},
		{alice, `{"to":"worker","Code":"return 1"}`, "", 400},
		{alice, `{"to":"worker","code":"return 1","timeout_seconds":null}`, "", 400},
		{alice, `{"to":"worker","code":" "}`, "", 400}, {alice, `{"to":"worker","code":"return 1","timeout_seconds":61}`, "", 400},
		{alice, `{"to":"alice","code":"return 1"}`, "", 400}, {alice, `{"to":"worker/other","code":"return 1"}`, "", 404},
	} {
		w := peerRequestFixture(s, "POST", "/swarm/peers/evals", "alice", tc.token, tc.body, tc.origin)
		if w.Code != tc.status {
			t.Errorf("got %d, want %d: %s", w.Code, tc.status, w.Body)
		}
	}
	if calls.Load() != 0 {
		t.Fatal("invalid request reached the agent")
	}
	w := peerRequestFixture(s, "POST", "/swarm/peers/evals", "alice", alice, body, "")
	if w.Code != 200 || calls.Load() != 1 || strings.TrimSpace(w.Body.String()) != `{"result":false}` {
		t.Fatalf("sibling dispatch: %d %s", w.Code, w.Body)
	}
	s.cfg.Swarm.InsecureOpenRegistration = true
	w = peerRequestFixture(s, "POST", "/swarm/peers/evals", "alice", alice, body, "")
	if w.Code != 403 || calls.Load() != 1 {
		t.Fatalf("open registration allowed dispatch: %d", w.Code)
	}
}

func TestPeerEvalRechecksLeaseAfterBody(t *testing.T) {
	s := peerFixture(t, "hub")
	secret := peerRegisterFixture(t, s, "sender", swarmdto.KindAgent, "")
	// The first read invalidates the registration between auth and dispatch.
	var once atomic.Bool
	body := iotest.OneByteReader(strings.NewReader(`{"to":"missing","code":"return 1"}`))
	r := httptest.NewRequest("POST", swarmdto.PeerEvalPath, peerBodyReader{body, func() {
		if !once.Swap(true) {
			if _, err := s.registry.Delete("sender"); err != nil {
				t.Fatal(err)
			}
		}
	}})
	r.Header.Set(swarmdto.PeerNodeHeader, "sender")
	r.Header.Set("Authorization", "Bearer "+secret)
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, r)
	if !once.Load() || w.Code != http.StatusUnauthorized {
		t.Fatalf("lease revoked during read: %d", w.Code)
	}
}

type peerBodyReader struct {
	io.Reader
	before func()
}

func (r peerBodyReader) Read(p []byte) (int, error) {
	r.before()
	return r.Reader.Read(p)
}

func TestPeerEvalCycleAndTransitCredentials(t *testing.T) {
	a, b := peerFixture(t, "first"), peerFixture(t, "second")
	first, second := httptest.NewServer(a.Handler()), httptest.NewServer(b.Handler())
	defer first.Close()
	defer second.Close()
	registerPeerTarget(t, a, swarmdto.KindRelay, "lower", second.URL, peersTestClient)
	registerPeerTarget(t, b, swarmdto.KindRelay, "back", first.URL, peersTestClient)
	secret := peerRegisterFixture(t, a, "sender", swarmdto.KindAgent, "")
	peerRegisterFixture(t, a, "local", swarmdto.KindAgent, "")
	list := peerRequestFixture(a, "GET", swarmdto.PeerListPath, "sender", secret, "", "")
	if list.Code != 200 || strings.Contains(list.Body.String(), "lower/back/local") {
		t.Fatalf("loop in list: %s", list.Body)
	}
	w := peerRequestFixture(a, "POST", swarmdto.PeerEvalPath, "sender", secret, `{"to":"lower/back/local","code":"return 1"}`, "")
	if w.Code != http.StatusLoopDetected {
		t.Fatalf("cyclic eval: HTTP %d %s", w.Code, w.Body)
	}
	for _, token := range []string{secret, peersTestPair, ""} {
		req := httptest.NewRequest("GET", childPeerPath, nil)
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set(mountedRelayHeader, "1")
		req.Header.Set(SwarmPathHeader, "fake")
		res := httptest.NewRecorder()
		a.Handler().ServeHTTP(res, req)
		if res.Code != http.StatusUnauthorized {
			t.Fatalf("transit endpoint exposed to a non-client: %d", res.Code)
		}
	}
}

func TestPeerTransitRechecksBearerAfterUpload(t *testing.T) {
	s := peerFixture(t, "branch")
	s.liveConfig = func() *config.Config { return s.cfg }
	body := strings.NewReader(`{"to":"missing","code":"return 42"}`)
	req := httptest.NewRequest("POST", childPeerPath, peerBodyReader{body, func() {
		rotated := *s.cfg
		rotated.Swarm.AuthToken = "rotated"
		s.liveConfig = func() *config.Config { return &rotated }
	}})
	req.Header.Set("Authorization", "Bearer "+peersTestClient)
	req.Header.Set(mountedRelayHeader, "1")
	req.Header.Set(SwarmPathHeader, "parent")
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, req)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("transit request authorized after token rotation: %d", w.Code)
	}
}

func TestPeerRoutesKeepDirectPeersWithinReplyBudget(t *testing.T) {
	s := peerFixture(t, "hub")
	secret := peerRegisterFixture(t, s, "sender", swarmdto.KindAgent, "")
	peerRegisterFixture(t, s, "z-direct", swarmdto.KindAgent, "")
	var child []swarmdto.Peer
	for i := 0; i < 6300; i++ {
		child = append(child, swarmdto.Peer{Name: fmt.Sprintf("leaf%d", i), Kind: swarmdto.KindAgent})
	}
	child = append(child, child[0])
	branch := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { writeJSON(w, 200, map[string]any{"peers": child}) }))
	defer branch.Close()
	registerPeerTarget(t, s, swarmdto.KindRelay, "lower-branch", branch.URL, peersTestClient)
	w := peerRequestFixture(s, "GET", swarmdto.PeerListPath, "sender", secret, "", "")
	var out struct {
		Peers     []swarmdto.Peer
		Truncated bool
	}
	if w.Code != 200 || w.Body.Len() > 256<<10 || json.Unmarshal(w.Body.Bytes(), &out) != nil || !out.Truncated || len(out.Peers) < 3 {
		t.Fatalf("invalid partial peer list: %d, %d bytes, %d peers, truncated=%t", w.Code, w.Body.Len(), len(out.Peers), out.Truncated)
	}
	seen := map[string]bool{}
	for _, p := range out.Peers {
		if seen[p.Name] {
			t.Fatalf("duplicate peer %q", p.Name)
		}
		seen[p.Name] = true
	}
	if !seen["z-direct"] || !seen["lower-branch/leaf0"] {
		t.Error("lost direct or nested routes")
	}
}
