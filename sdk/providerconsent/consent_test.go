package providerconsent

import (
	"errors"
	"net/url"
	"testing"
)

func TestHostPolicy(t *testing.T) {
	var host policySlot
	target, err := url.Parse("https://user:password@provider.test:8443/path?key=private#hidden")
	if err != nil {
		t.Fatal(err)
	}
	if err := host.checkHTTP(target); err != nil {
		t.Fatalf("legacy: %v", err)
	}
	if host.install(nil) == nil {
		t.Fatal("nil policy accepted")
	}
	var seen Recipient
	if err := host.install(func(r Recipient) bool { seen = r; return false }); err != nil {
		t.Fatal(err)
	}
	if host.install(func(Recipient) bool { return true }) == nil {
		t.Fatal("policy replaced")
	}
	if err := host.checkHTTP(target); !errors.Is(err, ErrDenied) {
		t.Fatalf("denial: %v", err)
	}
	if seen != (Recipient{Kind: HTTP, Origin: "https://provider.test:8443"}) {
		t.Errorf("unexpected disclosure: %+v", seen)
	}
	var other policySlot
	if err := other.install(func(Recipient) bool { return true }); err != nil {
		t.Fatal(err)
	}
	if other.checkHTTP(target) != nil || host.checkHTTP(target) == nil {
		t.Fatal("host decisions leaked")
	}
	for _, target := range []*url.URL{nil, {}, {Scheme: "ftp", Host: "example.org"}, {Scheme: "https", Host: ":443"}, {Scheme: "https", Host: "example.org", Opaque: "//other.example"}} {
		if !errors.Is(other.checkHTTP(target), ErrDenied) {
			t.Errorf("invalid target admitted: %v", target)
		}
	}
}
