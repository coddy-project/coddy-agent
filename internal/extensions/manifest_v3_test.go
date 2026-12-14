package extensions

import (
	"encoding/pem"
	"strconv"
	"strings"
	"testing"
)

// installManifest installs a package with the given manifest and files and
// returns what the store said.
func installManifest(t *testing.T, manifest string, files map[string]string) error {
	t.Helper()
	all := map[string]string{"manifest.json": manifest}
	for name, body := range files {
		all[name] = body
	}
	_, err := NewStore(t.TempDir()).Install(archive(t, all))
	return err
}

const v3Backend = `{"type":"wazero","entry":"backend.wasm","abi":1`

func TestManifestV3ScopesNeedAPI3(t *testing.T) {
	for _, scope := range []string{"channels.serve", "channels.deliver", "blobs"} {
		for _, api := range []int{1, 2, 3} {
			// API 1 has no backend; the scope is what is under test.
			manifest := `{"api":` + strconv.Itoa(api) + `,"id":"demo","name":"Demo","version":"1","permissions":["` + scope + `"]`
			files := map[string]string{}
			if api == 1 {
				manifest += `,"ui":{"entry":"main.js"}}`
				files["main.js"] = "export {}"
			} else {
				manifest += `,"backend":` + v3Backend + `}}`
				files["backend.wasm"] = wasmFixture(t)
			}
			err := installManifest(t, manifest, files)
			if api < 3 {
				if err == nil || !strings.Contains(err.Error(), "permission "+scope+" requires api 3") {
					t.Fatalf("api %d took the scope %s: %v", api, scope, err)
				}
			} else if err != nil {
				t.Fatalf("api 3 refused the scope %s: %v", scope, err)
			}
		}
	}
}

func TestManifestV3BackendPolicy(t *testing.T) {
	// A certificate in PEM that parses: what ca_file has to hold.
	bundle := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: selfSigned(t).Certificate[0]}))
	for _, tc := range []struct {
		name    string
		backend string
		caFile  string
	}{
		{name: "no policy", backend: v3Backend + `}`},
		{name: "hosts, proxy and a certificate", caFile: bundle,
			backend: v3Backend + `,"net":{"hosts":["platform-api2.max.ru","*.example.org:8443","127.0.0.1:2323"],"proxy":"inherit","ca_file":"ca.pem"}}`},
		{name: "the proxy named as none", backend: v3Backend + `,"net":{"proxy":"none"}}`},
		{name: "secret names", backend: v3Backend + `,"secret_env":["MAX_BOT_TOKEN","CODDY_MAX_API_BASE"]}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			manifest := `{"api":3,"id":"demo","name":"Demo","version":"1","backend":` + tc.backend + `,"permissions":["net.fetch","channels.serve"]}`
			err := installManifest(t, manifest, map[string]string{"backend.wasm": wasmFixture(t), "ca.pem": tc.caFile})
			if err != nil {
				t.Fatal(err)
			}
		})
	}
	// The policy is what API 3 added: API 2 takes none of it.
	for _, backend := range []string{
		v3Backend + `,"secret_env":["MAX_BOT_TOKEN"]}`,
		v3Backend + `,"net":{"hosts":["example.org"]}}`,
	} {
		err := installManifest(t, `{"api":2,"id":"demo","name":"Demo","version":"1","backend":`+backend+`,"permissions":["net.fetch"]}`,
			map[string]string{"backend.wasm": wasmFixture(t)})
		if err == nil || !strings.Contains(err.Error(), "require api 3") {
			t.Fatalf("api 2 took the policy %s: %v", backend, err)
		}
	}
}

func TestManifestV3RefusesABadBackendPolicy(t *testing.T) {
	repeat := func(item string, count int) string {
		return strings.TrimSuffix(strings.Repeat(item+",", count), ",")
	}
	for _, tc := range []struct {
		name    string
		backend string
		want    string
	}{
		{name: "a lowercase secret name", backend: v3Backend + `,"secret_env":["max_bot_token"]}`, want: "uppercase environment variable names"},
		{name: "a secret name with a digit first", backend: v3Backend + `,"secret_env":["1TOKEN"]}`, want: "uppercase environment variable names"},
		{name: "a secret name twice", backend: v3Backend + `,"secret_env":["TOKEN","TOKEN"]}`, want: "names TOKEN twice"},
		{name: "seventeen secrets", backend: v3Backend + `,"secret_env":[` + repeat(`"S1"`, 17) + `]}`, want: "at most 16 names"},
		{name: "an address for a proxy", backend: v3Backend + `,"net":{"proxy":"http://proxy.example.org:3128"}}`, want: "proxy must be none or inherit"},
		{name: "a host with a scheme", backend: v3Backend + `,"net":{"hosts":["https://example.org"]}}`, want: "is not a host name"},
		{name: "a host with a path", backend: v3Backend + `,"net":{"hosts":["example.org/api"]}}`, want: "is not a host name"},
		{name: "a user in a host", backend: v3Backend + `,"net":{"hosts":["user@example.org"]}}`, want: "is not a host name"},
		{name: "a wildcard in the middle", backend: v3Backend + `,"net":{"hosts":["api.*.example.org"]}}`, want: "is not a host name"},
		{name: "an empty host", backend: v3Backend + `,"net":{"hosts":[""]}}`, want: "is not a host name"},
		{name: "a port out of range", backend: v3Backend + `,"net":{"hosts":["example.org:65536"]}}`, want: "is not a host name"},
		{name: "a port that is not a number", backend: v3Backend + `,"net":{"hosts":["example.org:https"]}}`, want: "is not a host name"},
		{name: "a host twice in another case", backend: v3Backend + `,"net":{"hosts":["example.org","EXAMPLE.org"]}}`, want: "names EXAMPLE.org twice"},
		{name: "thirty-three hosts", backend: v3Backend + `,"net":{"hosts":[` + repeat(`"h.example.org"`, 33) + `]}}`, want: "at most 32 entries"},
		{name: "a certificate that is not in the package", backend: v3Backend + `,"net":{"ca_file":"ca.pem"}}`, want: "must name a file in the package"},
		{name: "a certificate outside the package", backend: v3Backend + `,"net":{"ca_file":"../ca.pem"}}`, want: "must name a file in the package"},
		{name: "a file that is no certificate", backend: v3Backend + `,"net":{"ca_file":"notes.txt"}}`, want: "holds no PEM certificate"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			manifest := `{"api":3,"id":"demo","name":"Demo","version":"1","backend":` + tc.backend + `,"permissions":["net.fetch","channels.serve"]}`
			err := installManifest(t, manifest, map[string]string{"backend.wasm": wasmFixture(t), "notes.txt": "a note"})
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want it to say %q", err, tc.want)
			}
		})
	}
}

func TestNetManifestAllowsHosts(t *testing.T) {
	for _, tc := range []struct {
		hosts []string
		host  string
		want  bool
	}{
		{host: "anything.example.org", want: true},                    // no policy: every host
		{hosts: []string{}, host: "anything.example.org", want: true}, // an empty list: every host
		{hosts: []string{"platform-api2.max.ru"}, host: "platform-api2.max.ru", want: true},
		{hosts: []string{"platform-api2.max.ru"}, host: "PLATFORM-API2.MAX.RU", want: true},
		{hosts: []string{"platform-api2.max.ru"}, host: "evil.example.org", want: false},
		{hosts: []string{"platform-api2.max.ru"}, host: "platform-api2.max.ru.evil.example.org", want: false},
		{hosts: []string{"platform-api2.max.ru"}, host: "xplatform-api2.max.ru", want: false},
		{hosts: []string{"*.example.org"}, host: "example.org", want: true},
		{hosts: []string{"*.example.org"}, host: "api.example.org", want: true},
		{hosts: []string{"*.example.org"}, host: "a.b.example.org", want: true},
		{hosts: []string{"*.example.org"}, host: "notexample.org", want: false},
		{hosts: []string{"*.example.org"}, host: "example.org.evil.net", want: false},
		{hosts: []string{"127.0.0.1:2323"}, host: "127.0.0.1:2323", want: true},
		{hosts: []string{"127.0.0.1:2323"}, host: "127.0.0.1:2324", want: false},
		{hosts: []string{"127.0.0.1:2323"}, host: "127.0.0.1", want: false},
		{hosts: []string{"example.org"}, host: "example.org:8443", want: true}, // a host with no port is any port of it
		{hosts: []string{"*.example.org:8443"}, host: "api.example.org:8443", want: true},
		{hosts: []string{"*.example.org:8443"}, host: "api.example.org:80", want: false},
	} {
		if got := (&NetManifest{Hosts: tc.hosts}).AllowsHost(tc.host); got != tc.want {
			t.Fatalf("hosts %v: AllowsHost(%q) = %v", tc.hosts, tc.host, got)
		}
	}
	var absent *NetManifest
	if !absent.AllowsHost("anything.example.org") {
		t.Fatal("a backend without a policy may reach no host")
	}
}

func TestUnknownPermissionErrorListsAllowedScopes(t *testing.T) {
	manifest := `{"api":3,"id":"demo","name":"Demo","version":"1","backend":` + v3Backend + `},"permissions":["channels.ask"]}`
	err := installManifest(t, manifest, map[string]string{"backend.wasm": wasmFixture(t)})
	if err == nil {
		t.Fatal("an unknown channels.ask scope was accepted")
	}
	for _, want := range []string{`permission "channels.ask" is not a known scope`, "channels.serve", "channels.deliver", "blobs", "kv"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("error %q does not contain %q", err, want)
		}
	}
}

func TestNetworkAllowlistDefaultPorts(t *testing.T) {
	policy := &NetManifest{Hosts: []string{"api.example.org:443", "plain.example.org:80"}}
	if !policy.AllowsHost("api.example.org", "https") || !policy.AllowsHost("plain.example.org", "http") {
		t.Fatal("default ports did not match scheme-less URLs")
	}
	if policy.AllowsHost("api.example.org", "http") || policy.AllowsHost("api.example.org:444", "https") {
		t.Fatal("non-default port matched")
	}
}
