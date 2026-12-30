package config

import (
	"fmt"
	"net/netip"
	"net/url"
	"strings"
)

// ManagedURL validates a destination before a host-managed credential is used.
func (r HTTPRemote) ManagedURL() (*url.URL, error) {
	raw := strings.TrimSpace(r.URL)
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.Opaque != "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || strings.Contains(raw, "#") || (u.Scheme != "https" && u.Scheme != "http") {
		return nil, fmt.Errorf("invalid managed remote URL")
	}
	if u.Scheme == "http" {
		ip, err := netip.ParseAddr(u.Hostname())
		if err != nil || !ip.IsLoopback() {
			return nil, fmt.Errorf("managed remote URL must use HTTPS or literal loopback")
		}
	}
	if u.Hostname() == "" || strings.Contains(u.Host, "\\") || strings.Contains(u.EscapedPath(), "%") || strings.Contains(u.Path, "\\") {
		return nil, fmt.Errorf("invalid managed remote URL")
	}
	for _, s := range strings.Split(strings.TrimPrefix(u.Path, "/"), "/") {
		if s == "." || s == ".." {
			return nil, fmt.Errorf("invalid managed remote path")
		}
	}
	if strings.Contains(u.Path, "//") {
		return nil, fmt.Errorf("invalid managed remote path")
	}
	return u, nil
}
