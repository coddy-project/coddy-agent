package providertransport

import (
	"net/url"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/consenttest"
)

func TestStrictHost(t *testing.T) {
	if !consenttest.InHost(t) {
		return
	}
	local := &url.URL{Scheme: "http", Host: "127.0.0.1:8080"}
	if CheckDestination(local) != nil || CheckProxy(local, local) != nil {
		t.Fatal("legacy behavior changed")
	}
	if err := Install(Policy{}); err != nil {
		t.Fatal(err)
	}
	if Install(Policy{AllowLoopback: true}) == nil || CheckDestination(local) == nil || CheckProxy(nil, local) == nil {
		t.Fatal("loopback enabled without host opt-in")
	}
	p := Policy{AllowLoopback: true}
	for host, want := range map[string]bool{
		"127.0.0.1:8000": true, "[::1]:8080": true, "127.0.0.2": true,
		"localhost": false, "127.0.0.1.invalid": false, "127.1": false, "[::1%lo]": false,
		"10.0.2.2": false, "192.168.0.1": false, "0.0.0.0": false, "[::]": false,
	} {
		if p.local(&url.URL{Host: host}) != want {
			t.Errorf("loopback classification: %s", host)
		}
	}
}
