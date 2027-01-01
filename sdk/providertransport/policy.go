// Package providertransport lets an embedding host require verified HTTPS
// for Coddy's provider HTTP clients. It does not govern subprocesses or tools.
package providertransport

import (
	"errors"
	"net/netip"
	"net/url"
	"strings"
	"sync/atomic"
)

// Policy always requires HTTPS off device. The zero value also requires it
// on loopback. Without Install, the host keeps Coddy's normal routing rules.
type Policy struct {
	// AllowLoopback permits direct HTTP to literal loopback IPs and local
	// HTTP/SOCKS proxies for HTTPS providers. No DNS names qualify.
	AllowLoopback bool
}

var process atomic.Pointer[Policy]

// Install binds a copy of the policy once, before starting Coddy or building
// any provider clients. Use separate processes for independent hosts.
func Install(p Policy) error {
	if !process.CompareAndSwap(nil, &p) {
		return errors.New("provider transport policy already installed")
	}
	return nil
}

// Enabled reports whether the host requires secure provider transport.
func Enabled() bool { return process.Load() != nil }

var (
	ErrDestination = errors.New("provider requires an HTTPS address without credentials, query or fragment")
	ErrProxy       = errors.New("provider proxy requires HTTPS; use a secure proxy or connect directly")
	ErrLocalProxy  = errors.New("loopback HTTP requires a direct connection; use HTTPS through a proxy")
	ErrRedirect    = errors.New("provider redirect refused; use the final HTTPS address on the same origin")
)

func (p Policy) local(u *url.URL) bool {
	if !p.AllowLoopback {
		return false
	}
	ip, err := netip.ParseAddr(u.Hostname())
	return err == nil && ip.Zone() == "" && ip.IsLoopback()
}

// CheckBase checks a provider base before a client appends paths and query
// parameters. Never pass through url.Parse errors: they quote the input.
func CheckBase(raw string, proxy *url.URL) error {
	if !Enabled() {
		return nil
	}
	var target *url.URL
	if raw = strings.TrimSpace(raw); raw != "" {
		var err error
		target, err = url.Parse(raw)
		if err != nil || !validEndpoint(target) {
			return ErrDestination
		}
	}
	return CheckProxy(target, proxy)
}

func validEndpoint(u *url.URL) bool {
	return u.RawQuery == "" && !u.ForceQuery && u.Fragment == "" && CheckDestination(u) == nil
}

// CheckRedirect runs before net/http parses Location. Its errors would quote
// a malformed Location or, on a later failure, the last URL including its query.
func CheckRedirect(from *url.URL, location string) error {
	if !Enabled() || location == "" {
		return nil
	}
	next, err := from.Parse(location)
	if err != nil || next.Scheme != from.Scheme || next.Host != from.Host || !validEndpoint(next) {
		return ErrRedirect
	}
	return nil
}

// CheckDestination checks the actual HTTP request or browser login URL.
func CheckDestination(u *url.URL) error {
	p := process.Load()
	if p == nil {
		return nil
	}
	if u == nil || u.Opaque != "" || u.User != nil || u.Hostname() == "" ||
		(u.Scheme != "https" && (u.Scheme != "http" || !p.local(u))) {
		return ErrDestination
	}
	return nil
}

// CheckProxy checks the selected proxy, including an inherited route. A nil
// destination checks the proxy alone, before the provider builds its request.
func CheckProxy(destination, proxy *url.URL) error {
	p := process.Load()
	if p == nil || proxy == nil {
		return nil
	}
	if destination != nil && destination.Scheme == "http" {
		return ErrLocalProxy
	}
	if proxy.Opaque == "" && proxy.Hostname() != "" {
		switch proxy.Scheme {
		case "https":
			return nil
		case "http", "socks5", "socks5h":
			if p.local(proxy) {
				return nil
			}
		}
	}
	return ErrProxy
}
