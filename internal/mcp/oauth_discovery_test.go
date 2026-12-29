package mcp

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"golang.org/x/oauth2"
)

func TestDiscoverOAuth(t *testing.T) {
	const wellKnownResource = "/.well-known/oauth-protected-resource"
	const wellKnownServer = "/.well-known/oauth-authorization-server"
	for _, tc := range []struct {
		name, resourceMetadata, issuerPath, issuerMetadata string
		wantRequests                                       string
	}{
		{"path metadata", wellKnownResource + "/mcp", "/tenant", wellKnownServer + "/tenant", "/mcp " + wellKnownResource + "/mcp " + wellKnownServer + "/tenant"},
		{"root metadata", wellKnownResource, "/tenant", "/tenant/.well-known/openid-configuration", "/mcp " + wellKnownResource + "/mcp " + wellKnownResource + " " + wellKnownServer + "/tenant /.well-known/openid-configuration/tenant /tenant/.well-known/openid-configuration"},
		{"challenge metadata", "/metadata", "/tenant", wellKnownServer + "/tenant", "/mcp /metadata " + wellKnownServer + "/tenant"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			requests := make(chan string, 16)
			srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requests <- r.URL.Path
				for _, key := range []string{"Authorization", "Cookie", "Referer", "Proxy-Authorization"} {
					if r.Header.Get(key) != "" {
						t.Errorf("unexpected %s header", key)
					}
				}
				origin := "https://" + r.Host
				switch r.URL.Path {
				case tc.resourceMetadata:
					writeOAuthDiscoveryFixture(t, w, map[string]any{"resource": origin + "/mcp?mode=1", "authorization_servers": []string{origin + tc.issuerPath}})
				case tc.issuerMetadata:
					writeOAuthDiscoveryFixture(t, w, map[string]any{"issuer": origin + tc.issuerPath, "authorization_endpoint": origin + "/authorize", "token_endpoint": origin + "/token", "code_challenge_methods_supported": []string{"S256"}})
				case "/mcp":
					if tc.resourceMetadata == "/metadata" {
						w.Header().Add("WWW-Authenticate", `Basic realm="example", resource_metadata="https://unused.invalid/metadata"`)
						w.Header().Add("WWW-Authenticate", `Digest realm="one,two", BeArEr realm="one,\"two", Resource_Metadata = "`+origin+`/metadata", error="invalid_token"`)
					}
					w.WriteHeader(http.StatusUnauthorized)
				default:
					if r.URL.RawQuery != "" {
						t.Errorf("metadata request inherited resource query")
					}
					http.NotFound(w, r)
				}
			}))
			defer srv.Close()
			got, err := (&oauthClient{resource: srv.URL + "/mcp?mode=1", issuer: "", roots: oauthTestRoots(srv)}).discoverOAuth(t.Context(), oauthChallenge{})
			if err != nil {
				t.Fatal(err)
			}
			want := oauth2.Endpoint{AuthURL: srv.URL + "/authorize", TokenURL: srv.URL + "/token", AuthStyle: oauth2.AuthStyleInParams}
			if got.Endpoint != want {
				t.Fatalf("endpoint = %+v, want %+v", got, want)
			}
			close(requests)
			var paths []string
			for path := range requests {
				paths = append(paths, path)
			}
			if strings.Join(paths, " ") != tc.wantRequests {
				t.Fatalf("discovery order = %q, want %q", paths, tc.wantRequests)
			}
		})
	}
}

func TestDiscoverOAuthRejectsUnsafeMetadata(t *testing.T) {
	for _, name := range []string{"unbound resource", "missing issuer", "issuer mismatch", "issuer query", "empty token endpoint", "plain PKCE only", "private token endpoint", "private issuer", "redirect", "oversized document", "bad document"} {
		t.Run(name, func(t *testing.T) {
			srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				origin := "https://" + r.Host
				switch r.URL.Path {
				case "/mcp":
					w.WriteHeader(http.StatusUnauthorized)
				case "/.well-known/oauth-protected-resource/mcp":
					resource, issuer := origin+"/mcp", origin
					switch name {
					case "unbound resource":
						resource += "/other"
					case "private issuer":
						issuer = "https://192.168.10.11"
					case "issuer query":
						issuer += "?query=secret"
					case "redirect":
						http.Redirect(w, r, "/unexpected", http.StatusFound)
						return
					case "oversized document":
						_, _ = w.Write([]byte(strings.Repeat(" ", 1<<20)))
						return
					case "bad document":
						_, _ = w.Write([]byte(`malformed secret`))
						return
					}
					writeOAuthDiscoveryFixture(t, w, map[string]any{"resource": resource, "authorization_servers": []string{issuer}})
				case "/.well-known/oauth-authorization-server":
					issuer, token := origin, origin+"/token"
					switch name {
					case "missing issuer":
						issuer = ""
					case "issuer mismatch":
						issuer += "/other"
					case "plain PKCE only":
						writeOAuthDiscoveryFixture(t, w, map[string]any{"issuer": issuer, "authorization_endpoint": origin + "/authorize", "token_endpoint": token, "code_challenge_methods_supported": []string{"plain"}})
						return
					case "empty token endpoint":
						token = ""
					case "private token endpoint":
						token = "https://10.0.0.1/token"
					}
					writeOAuthDiscoveryFixture(t, w, map[string]any{"issuer": issuer, "authorization_endpoint": origin + "/authorize", "token_endpoint": token, "code_challenge_methods_supported": []string{"S256"}})
				default:
					t.Errorf("unexpected follow-up request: %s", r.URL.Path)
					http.NotFound(w, r)
				}
			}))
			defer srv.Close()
			if _, err := (&oauthClient{resource: srv.URL + "/mcp", issuer: "", roots: oauthTestRoots(srv)}).discoverOAuth(t.Context(), oauthChallenge{}); err == nil || strings.Contains(err.Error(), "secret") {
				t.Fatalf("wanted a sanitized discovery error, got %v", err)
			}
		})
	}
}

func TestValidateOAuthURL(t *testing.T) {
	for _, raw := range []string{"https://example.test/mcp", "http://localhost:9000/mcp", "http://127.0.0.1:9000/mcp", "http://[::1]:9000/mcp"} {
		if err := validateOAuthURL(raw); err != nil {
			t.Errorf("validateOAuthURL(%q): %v", raw, err)
		}
	}
	for _, raw := range []string{"", "/relative", "https:///hostless", "https://:443/hostless", "https://user:pass@example.test", "https://example.test/#fragment", "https://example.test/#", "http://192.168.1.1", "http://example.test", "http://localhost.example.test", "file:///tmp/foo"} {
		if err := validateOAuthURL(raw); err == nil {
			t.Errorf("validateOAuthURL(%q) accepted invalid URL", raw)
		}
	}
}

func TestOAuthDiscoveryAddressPolicy(t *testing.T) {
	for _, tc := range []struct {
		source, host, port string
		allowed            bool
	}{
		{"https://203.0.113.1", "127.0.0.1", "443", false},
		{"https://203.0.113.1", "::ffff:127.0.0.1", "443", false},
		{"https://203.0.113.1", "10.0.0.1", "443", false},
		{"https://203.0.113.1", "100.64.0.1", "443", false},
		{"https://203.0.113.1", "169.254.169.254", "443", false},
		{"https://203.0.113.1", "203.0.113.2", "443", true},
		{"http://127.0.0.1:8000", "127.0.0.1", "8001", true},
		{"https://10.0.0.1:8000", "10.0.0.1", "8000", true},
		{"https://10.0.0.1:8000", "10.0.0.1", "8001", false},
	} {
		source, err := parseOAuthURL(tc.source)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := oauthDiscoveryAddresses(t.Context(), source, tc.host, tc.port); (err == nil) != tc.allowed {
			t.Errorf("from %s to %s port %s: allowed = %v, want %v", tc.source, tc.host, tc.port, err == nil, tc.allowed)
		}
	}
}

func writeOAuthDiscoveryFixture(t *testing.T, w http.ResponseWriter, body map[string]any) {
	t.Helper()
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(body); err != nil {
		t.Errorf("write discovery response: %v", err)
	}
}

func TestOAuthChallengeParsing(t *testing.T) {
	for _, tc := range []struct {
		header string
		want   oauthChallenge
		bad    bool
	}{
		{`Basic realm="x", Bearer resource_metadata="https://example.test/m", scope="read write", error="insufficient_scope"`, oauthChallenge{Metadata: "https://example.test/m", Scope: "read write", InsufficientScope: true}, false},
		{`Bearer realm="", scope="files:read"`, oauthChallenge{Scope: "files:read"}, false},
		{`Bearer scope="a", scope="b"`, oauthChallenge{}, true},
		{`Bearer resource_metadata="unterminated`, oauthChallenge{}, true},
	} {
		got, err := parseOAuthChallenge([]string{tc.header})
		if (err != nil) != tc.bad || (!tc.bad && got != tc.want) {
			t.Errorf("challenge got %+v, %v", got, err)
		}
	}
}

func TestOAuthServerURLRequiresHTTPS(t *testing.T) {
	if validateOAuthServerURL("http://127.0.0.1/token") == nil {
		t.Fatal("accepted HTTP server URL")
	}
}

func TestDiscoverOAuthPinnedIssuer(t *testing.T) {
	for _, match := range []bool{true, false} {
		t.Run(fmt.Sprint(match), func(t *testing.T) {
			contacted := false
			srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				origin := "https://" + r.Host
				switch r.URL.Path {
				case "/mcp":
					w.WriteHeader(http.StatusUnauthorized)
				case "/.well-known/oauth-protected-resource/mcp":
					writeOAuthDiscoveryFixture(t, w, map[string]any{"resource": origin + "/mcp", "authorization_servers": []string{origin + "/other", origin + "/chosen"}})
				case "/.well-known/oauth-authorization-server/chosen":
					contacted = true
					writeOAuthDiscoveryFixture(t, w, map[string]any{"issuer": origin + "/chosen", "authorization_endpoint": origin + "/auth", "token_endpoint": origin + "/token", "code_challenge_methods_supported": []string{"S256"}})
				default:
					contacted = true
					http.NotFound(w, r)
				}
			}))
			defer srv.Close()
			pin := srv.URL + "/chosen"
			if !match {
				pin = srv.URL + "/missing"
			}
			got, err := (&oauthClient{resource: srv.URL + "/mcp", issuer: pin, roots: oauthTestRoots(srv)}).discoverOAuth(t.Context(), oauthChallenge{})
			if match {
				if err != nil || got.Issuer != pin || !contacted {
					t.Fatalf("got %+v %v contacted %v", got, err, contacted)
				}
			} else if err == nil || !strings.Contains(err.Error(), "issuer changed") || contacted {
				t.Fatalf("got %v contacted %v", err, contacted)
			}
		})
	}
}

func TestDiscoverOAuthHintAndMetadata(t *testing.T) {
	var paths []string
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.Path)
		origin := "https://" + r.Host
		switch r.URL.Path {
		case "/custom":
			writeOAuthDiscoveryFixture(t, w, map[string]any{"resource": origin + "/mcp", "authorization_servers": []string{origin}, "scopes_supported": []string{"baseline"}})
		case "/.well-known/oauth-authorization-server":
			writeOAuthDiscoveryFixture(t, w, map[string]any{"issuer": origin, "authorization_endpoint": origin + "/auth", "token_endpoint": origin + "/token", "code_challenge_methods_supported": []string{"S256"}, "authorization_response_iss_parameter_supported": true})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	hint := oauthChallenge{Metadata: srv.URL + "/custom", Scope: "step", InsufficientScope: true}
	got, err := (&oauthClient{resource: srv.URL + "/mcp", issuer: "", roots: oauthTestRoots(srv)}).discoverOAuth(t.Context(), hint)
	if err != nil || got.Challenge != hint || got.Issuer != srv.URL || !got.RequireISS || strings.Join(got.ScopesSupported, " ") != "baseline" || strings.Join(paths, " ") != "/custom /.well-known/oauth-authorization-server" {
		t.Fatalf("got %+v, %v, paths %v", got, err, paths)
	}
}

func TestDiscoverOAuthDoesNotGuessIssuer(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.NotFound(w, r) }))
	defer srv.Close()
	if _, err := (&oauthClient{resource: srv.URL + "/mcp", issuer: "", roots: oauthTestRoots(srv)}).discoverOAuth(t.Context(), oauthChallenge{}); err == nil {
		t.Fatal("accepted missing protected resource metadata")
	}
}

func TestDiscoverOAuthRequiresExplicitPKCE(t *testing.T) {
	for _, path := range []string{oauthServerMetadataPath, oauthOIDCMetadataPath} {
		t.Run(path, func(t *testing.T) {
			mux := http.NewServeMux()
			srv := httptest.NewTLSServer(mux)
			defer srv.Close()
			mux.HandleFunc(oauthResourceMetadataPath, func(w http.ResponseWriter, _ *http.Request) {
				writeOAuthDiscoveryFixture(t, w, map[string]any{"resource": srv.URL, "authorization_servers": []string{srv.URL}})
			})
			mux.HandleFunc(path, func(w http.ResponseWriter, _ *http.Request) {
				writeOAuthDiscoveryFixture(t, w, map[string]any{"issuer": srv.URL, "authorization_endpoint": srv.URL + "/auth", "token_endpoint": srv.URL + "/token"})
			})
			if _, err := (&oauthClient{resource: srv.URL, issuer: "", roots: oauthTestRoots(srv)}).discoverOAuth(t.Context(), oauthChallenge{}); err == nil || !strings.Contains(err.Error(), "S256") {
				t.Fatalf("missing PKCE announcement: %v", err)
			}
		})
	}
}

func TestOAuthInitializeChallenge(t *testing.T) {
	mux := http.NewServeMux()
	srv := httptest.NewTLSServer(mux)
	defer srv.Close()
	mux.HandleFunc("/mcp", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		var msg struct {
			Method string `json:"method"`
		}
		if json.NewDecoder(r.Body).Decode(&msg) != nil || r.Header.Get("Authorization") != "" {
			t.Error("expected anonymous protocol discovery")
		}
		if msg.Method == "server/discover" {
			if r.Header.Get("Mcp-Method") != msg.Method || r.Header.Get("MCP-Protocol-Version") != "2026-07-28" {
				t.Error("missing discovery headers")
			}
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if msg.Method != "initialize" {
			t.Errorf("unexpected challenge method %q", msg.Method)
		}
		w.Header().Set("WWW-Authenticate", `Bearer resource_metadata="`+srv.URL+`/custom", scope="read"`)
		w.WriteHeader(http.StatusUnauthorized)
	})
	mux.HandleFunc("/custom", func(w http.ResponseWriter, _ *http.Request) {
		writeOAuthDiscoveryFixture(t, w, map[string]any{"resource": srv.URL + "/mcp", "authorization_servers": []string{srv.URL}})
	})
	mux.HandleFunc(oauthServerMetadataPath, func(w http.ResponseWriter, _ *http.Request) {
		writeOAuthDiscoveryFixture(t, w, map[string]any{"issuer": srv.URL, "authorization_endpoint": srv.URL + "/auth", "token_endpoint": srv.URL + "/token", "code_challenge_methods_supported": []string{"S256"}})
	})
	got, err := (&oauthClient{resource: srv.URL + "/mcp", issuer: "", roots: oauthTestRoots(srv)}).discoverOAuth(t.Context(), oauthChallenge{})
	if err != nil || got.Challenge.Scope != "read" {
		t.Fatalf("missing POST challenge: %v", err)
	}
}

func TestOAuthMethodNotAllowedFallback(t *testing.T) {
	mux := http.NewServeMux()
	srv := httptest.NewTLSServer(mux)
	defer srv.Close()
	missing := func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusMethodNotAllowed) }
	mux.HandleFunc(oauthResourceMetadataPath+"/mcp", missing)
	mux.HandleFunc(oauthServerMetadataPath, missing)
	mux.HandleFunc(oauthResourceMetadataPath, func(w http.ResponseWriter, _ *http.Request) {
		writeOAuthDiscoveryFixture(t, w, map[string]any{"resource": srv.URL + "/mcp", "authorization_servers": []string{srv.URL}})
	})
	mux.HandleFunc(oauthOIDCMetadataPath, func(w http.ResponseWriter, _ *http.Request) {
		writeOAuthDiscoveryFixture(t, w, map[string]any{"issuer": srv.URL, "authorization_endpoint": srv.URL + "/auth", "token_endpoint": srv.URL + "/token", "code_challenge_methods_supported": []string{"S256"}})
	})
	if _, err := (&oauthClient{resource: srv.URL + "/mcp", issuer: "", roots: oauthTestRoots(srv)}).discoverOAuth(t.Context(), oauthChallenge{}); err != nil {
		t.Fatal(err)
	}
}

// A server that answers server/discover with HTTP 404 JSON-RPC -32601 only
// lacks discovery: the challenge probe continues with initialize.
func TestOAuthInitializeChallengeAfterDiscoveryMethodNotFound(t *testing.T) {
	var calls atomic.Int32
	mux := http.NewServeMux()
	srv := httptest.NewTLSServer(mux)
	defer srv.Close()
	mux.HandleFunc("/mcp", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		calls.Add(1)
		var msg struct {
			Method string `json:"method"`
		}
		if json.NewDecoder(r.Body).Decode(&msg) != nil || r.Header.Get("Authorization") != "" {
			t.Error("expected anonymous protocol discovery")
		}
		switch msg.Method {
		case "server/discover":
			if r.Header.Get("Mcp-Method") != msg.Method || r.Header.Get("MCP-Protocol-Version") != "2026-07-28" {
				t.Error("missing discovery headers")
			}
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":1,"error":{"code":-32601,"message":"sensitive","data":{"method":"server/discover"}}}`))
		case "initialize":
			w.Header().Set("WWW-Authenticate", `Bearer resource_metadata="`+srv.URL+`/custom", scope="read"`)
			w.WriteHeader(http.StatusUnauthorized)
		default:
			t.Errorf("unexpected challenge method %q", msg.Method)
			w.WriteHeader(http.StatusBadRequest)
		}
	})
	mux.HandleFunc("/custom", func(w http.ResponseWriter, _ *http.Request) {
		writeOAuthDiscoveryFixture(t, w, map[string]any{"resource": srv.URL + "/mcp", "authorization_servers": []string{srv.URL}})
	})
	mux.HandleFunc(oauthServerMetadataPath, func(w http.ResponseWriter, _ *http.Request) {
		writeOAuthDiscoveryFixture(t, w, map[string]any{"issuer": srv.URL, "authorization_endpoint": srv.URL + "/auth", "token_endpoint": srv.URL + "/token", "code_challenge_methods_supported": []string{"S256"}})
	})
	got, err := (&oauthClient{resource: srv.URL + "/mcp", issuer: "", roots: oauthTestRoots(srv)}).discoverOAuth(t.Context(), oauthChallenge{})
	if err != nil || got.Challenge.Scope != "read" || calls.Load() != 2 {
		t.Fatalf("missing POST challenge after discovery method not found: calls=%d, error=%v", calls.Load(), err)
	}
}

// Recognized modern protocol errors keep their meaning: the probe does not
// treat them as evidence of an absent discovery method.
func TestOAuthDiscoveryModernErrorDoesNotFallBack(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.Method != http.MethodPost || r.URL.Path != "/mcp" {
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		var msg struct {
			Method string `json:"method"`
		}
		if json.NewDecoder(r.Body).Decode(&msg) != nil || msg.Method != "server/discover" {
			t.Errorf("unexpected challenge method %q", msg.Method)
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":1,"error":{"code":-32020,"message":"Header mismatch"}}`))
	}))
	defer srv.Close()
	_, err := (&oauthClient{resource: srv.URL + "/mcp", issuer: "", roots: oauthTestRoots(srv)}).discoverOAuth(t.Context(), oauthChallenge{})
	if err == nil || !strings.Contains(err.Error(), "-32020") || strings.Contains(err.Error(), "Header mismatch") || calls.Load() != 1 {
		t.Fatalf("modern discovery error: calls=%d, error=%v", calls.Load(), err)
	}
}
