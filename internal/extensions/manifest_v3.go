package extensions

import (
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"net"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// LatestAPI is the newest extension API this Coddy speaks. A package that asks
// for a later one is refused at installation, before any code runs.
const LatestAPI = 4

// v3Scopes are the permissions API 3 added. Only an API 3 package may declare
// one: an operator approved a package on API 1 or 2 under the rules of that
// version, and the capabilities of API 3 - a long-lived channel service, bodies
// kept outside the guest's memory - were not among them.
var v3Scopes = map[string]bool{
	"channels.serve":    true,
	"channels.deliver":  true,
	"channels.commands": true,
	"blobs":             true,
	"crypto.hmac":       true,
}

var secretEnvPattern = regexp.MustCompile(`^[A-Z][A-Z0-9_]{0,63}$`)
var channelSettingPattern = regexp.MustCompile(`^[a-z][a-z0-9_.-]{0,63}$`)
var httpHeaderPattern = regexp.MustCompile(`^[A-Za-z0-9-]{1,64}$`)

// NetManifest is the network policy of an API 3 backend: which hosts its
// net.fetch may reach, through which proxy, and which extra root certificates
// it trusts. An API 2 backend has none of it and keeps the API 2 behaviour:
// any host, no proxy, the system roots.
type NetManifest struct {
	// Hosts, when it names any, is the only set of hosts the backend may
	// request: exact names, or "*.example.org" for that domain and everyone of
	// its subdomains, each with an optional port.
	Hosts []string `json:"hosts,omitempty"`
	// Proxy is "inherit" to send the backend's requests through the proxy the
	// Coddy process itself uses. Empty and "none" send them directly.
	Proxy string `json:"proxy,omitempty"`
	// CAFile names a PEM bundle inside the package. Its certificates join the
	// system roots for this backend's requests only, so a messenger behind a
	// private root is reached without trusting that root anywhere else.
	CAFile string `json:"ca_file,omitempty"`
}

func supportedAPI(api int) bool { return api >= 1 && api <= LatestAPI }

// HasBackend reports whether the entry is a package with a server-side WASM
// backend: API 2, or a later API that extends it.
func (e Entry) HasBackend() bool { return e.API >= 2 && e.Backend.Type != "" }

func validateV3(b *bundle) error {
	m := &b.entry.Manifest
	if len(m.Backend.SecretEnv) > 16 {
		return fmt.Errorf("%w: backend.secret_env accepts at most 16 names", ErrInvalid)
	}
	seenSecrets := map[string]bool{}
	for _, name := range m.Backend.SecretEnv {
		if !secretEnvPattern.MatchString(name) {
			return fmt.Errorf("%w: backend.secret_env names must be uppercase environment variable names", ErrInvalid)
		}
		if seenSecrets[name] {
			return fmt.Errorf("%w: backend.secret_env names %s twice", ErrInvalid, name)
		}
		seenSecrets[name] = true
	}
	netPolicy := m.Backend.Net
	if netPolicy == nil {
		return nil
	}
	if netPolicy.Proxy != "" && netPolicy.Proxy != "none" && netPolicy.Proxy != "inherit" {
		return fmt.Errorf("%w: backend.net.proxy must be none or inherit", ErrInvalid)
	}
	if len(netPolicy.Hosts) > 32 {
		return fmt.Errorf("%w: backend.net.hosts accepts at most 32 entries", ErrInvalid)
	}
	seenHosts := map[string]bool{}
	for _, pattern := range netPolicy.Hosts {
		if !validHostPattern(pattern) {
			return fmt.Errorf("%w: backend.net.hosts entry %q is not a host name, *.host name or host:port", ErrInvalid, pattern)
		}
		key := strings.ToLower(pattern)
		if seenHosts[key] {
			return fmt.Errorf("%w: backend.net.hosts names %s twice", ErrInvalid, pattern)
		}
		seenHosts[key] = true
	}
	if netPolicy.CAFile != "" {
		if !validPath(netPolicy.CAFile) || len(b.files[netPolicy.CAFile]) == 0 {
			return fmt.Errorf("%w: backend.net.ca_file must name a file in the package", ErrInvalid)
		}
		if countBundleCertificates(b.files[netPolicy.CAFile]) == 0 {
			return fmt.Errorf("%w: backend.net.ca_file holds no PEM certificate", ErrInvalid)
		}
	}
	return nil
}

// validHostPattern accepts "api.example.org", "*.example.org" and either with
// ":port". An Internet name only: no scheme, no path, no user info, no
// wildcard anywhere but at the start.
func validHostPattern(pattern string) bool {
	if pattern == "" || len(pattern) > 255 || strings.ContainsAny(pattern, "/@?# \t") {
		return false
	}
	name := pattern
	if domain, wildcard := strings.CutPrefix(pattern, "*."); wildcard {
		name = domain
	}
	if strings.Contains(name, "*") {
		return false
	}
	if index := strings.LastIndexByte(name, ':'); index >= 0 {
		port, err := strconv.Atoi(name[index+1:])
		if err != nil || port < 1 || port > 65535 {
			return false
		}
		name = name[:index]
	}
	return validHostName(name)
}

func validHostName(host string) bool {
	if len(host) == 0 || len(host) > 253 {
		return false
	}
	for _, label := range strings.Split(strings.ToLower(host), ".") {
		if len(label) == 0 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for _, char := range label {
			alphanumeric := char >= 'a' && char <= 'z' || char >= '0' && char <= '9'
			if !alphanumeric && char != '-' {
				return false
			}
		}
	}
	return true
}

func countBundleCertificates(pemBytes []byte) int {
	count := 0
	rest := pemBytes
	for {
		var block *pem.Block
		block, rest = pem.Decode(rest)
		if block == nil {
			return count
		}
		if block.Type != "CERTIFICATE" {
			continue
		}
		if _, err := x509.ParseCertificates(block.Bytes); err == nil {
			count++
		}
	}
}

// AllowsHost reports whether the backend may request the URL host host, which
// carries its port when the URL names one. A policy with no hosts allows
// every host, as API 2 does.
func (n *NetManifest) AllowsHost(host string, schemes ...string) bool {
	if n == nil || len(n.Hosts) == 0 {
		return true
	}
	hostname, port := host, ""
	if splitHost, splitPort, err := net.SplitHostPort(host); err == nil {
		hostname, port = splitHost, splitPort
	}
	hostname = strings.ToLower(strings.Trim(hostname, "[]"))
	scheme := ""
	if len(schemes) > 0 {
		scheme = schemes[0]
	}
	for _, pattern := range n.Hosts {
		patternHost, patternPort := pattern, ""
		if index := strings.LastIndexByte(pattern, ':'); index >= 0 {
			patternHost, patternPort = pattern[:index], pattern[index+1:]
		}
		if patternPort != "" && patternPort != port {
			defaultPort := scheme == "https" && patternPort == "443" || scheme == "http" && patternPort == "80"
			if port != "" || !defaultPort {
				continue
			}
		}
		if domain, wildcard := strings.CutPrefix(strings.ToLower(patternHost), "*."); wildcard {
			if strings.HasSuffix(hostname, domain) && (len(hostname) == len(domain) || hostname[len(hostname)-len(domain)-1] == '.') {
				return true
			}
			continue
		}
		if hostname == strings.ToLower(patternHost) {
			return true
		}
	}
	return false
}

// validateMessengerChannel checks a channel on the messenger driver, which
// API 3 added: a backend that polls its platform in a long call and hands the
// host what arrives, so it needs the two scopes of that and none of the
// listener's.
func validateMessengerChannel(b *bundle, channel ChannelManifest) error {
	if !runnableBackend(b.entry) {
		return fmt.Errorf("%w: channel %s: a messenger channel needs a supported WASM backend", ErrInvalid, channel.ID)
	}
	if b.entry.API < 3 {
		return fmt.Errorf("%w: channel %s: the messenger driver requires api 3", ErrInvalid, channel.ID)
	}
	if channel.Listen != "" {
		return fmt.Errorf("%w: channel %s: a messenger channel listens nowhere, so listen must be left out", ErrInvalid, channel.ID)
	}
	permissions := map[string]bool{}
	for _, scope := range b.entry.Permissions {
		permissions[scope] = true
	}
	for _, scope := range []string{"channels.serve", "channels.deliver"} {
		if !permissions[scope] {
			return fmt.Errorf("%w: channel %s requires the %s permission", ErrInvalid, channel.ID, scope)
		}
	}
	if len(channel.Settings) > 64 {
		return fmt.Errorf("%w: channel %s accepts at most 64 settings", ErrInvalid, channel.ID)
	}
	settingsBytes := 0
	for key, value := range channel.Settings {
		if !channelSettingPattern.MatchString(key) || len(value) > 4096 {
			return fmt.Errorf("%w: channel %s has an invalid setting name or value", ErrInvalid, channel.ID)
		}
		settingsBytes += len(key) + len(value)
	}
	if settingsBytes > 64<<10 {
		return fmt.Errorf("%w: channel %s settings exceed 64 KiB", ErrInvalid, channel.ID)
	}
	if err := validateWorkspace(channel.Workspace); err != nil || len(channel.Workspaces) > 64 {
		return fmt.Errorf("%w: channel %s has an invalid workspace", ErrInvalid, channel.ID)
	}
	for chatID, workspace := range channel.Workspaces {
		if len(chatID) == 0 || len(chatID) > 256 || strings.ContainsAny(chatID, "\x00\r\n") || validateWorkspace(workspace) != nil {
			return fmt.Errorf("%w: channel %s has an invalid group workspace", ErrInvalid, channel.ID)
		}
	}
	if channel.AskTimeoutMS != 0 && (channel.AskTimeoutMS < 1000 || channel.AskTimeoutMS > 3600000) {
		return fmt.Errorf("%w: channel %s ask_timeout_ms must be between 1000 and 3600000", ErrInvalid, channel.ID)
	}
	if channel.Webhook != nil {
		hook := channel.Webhook
		if hook.Algorithm != "hmac-sha256" && hook.Algorithm != "jwt-hs256" || !secretEnvPattern.MatchString(hook.SecretEnv) || !httpHeaderPattern.MatchString(hook.SignatureHeader) {
			return fmt.Errorf("%w: channel %s has an invalid webhook verification policy", ErrInvalid, channel.ID)
		}
		declared := false
		for _, name := range b.entry.Backend.SecretEnv {
			declared = declared || name == hook.SecretEnv
		}
		if !declared {
			return fmt.Errorf("%w: channel %s webhook secret must be declared in backend.secret_env", ErrInvalid, channel.ID)
		}
		if len(hook.Audience) > 512 || len(hook.Issuer) > 512 {
			return fmt.Errorf("%w: channel %s webhook audience or issuer is too long", ErrInvalid, channel.ID)
		}
	}
	limits := channel.Limits
	if limits == nil {
		limits = &ChannelLimits{}
	}
	for _, bound := range []struct {
		name  string
		value float64
		low   float64
		high  float64
	}{
		{"typing_interval_ms", float64(limits.TypingIntervalMS), 100, 60000},
		{"text_units", limits.TextUnits, 256, 32000},
		{"writes_per_second", limits.WritesPerSecond, 0.1, 50},
		{"requests_per_second", limits.RequestsPerSecond, 0.5, 200},
	} {
		if bound.value != 0 && (bound.value < bound.low || bound.value > bound.high) {
			return fmt.Errorf("%w: channel %s: limits.%s must be between %v and %v", ErrInvalid, channel.ID, bound.name, bound.low, bound.high)
		}
	}
	for _, size := range []struct {
		name  string
		value int64
	}{{"document_bytes", limits.DocumentBytes}, {"video_bytes", limits.VideoBytes}, {"audio_bytes", limits.AudioBytes}} {
		if size.value < 0 || size.value > maxBlobBytes {
			return fmt.Errorf("%w: channel %s: limits.%s must be between 0 and %d", ErrInvalid, channel.ID, size.name, maxBlobBytes)
		}
	}
	if channel.Retry == nil {
		return nil
	}
	for _, waits := range []struct {
		name  string
		value []int
	}{{"text_ms", channel.Retry.TextMS}, {"media_ms", channel.Retry.MediaMS}} {
		if len(waits.value) > 8 {
			return fmt.Errorf("%w: channel %s: retry.%s takes at most 8 pauses", ErrInvalid, channel.ID, waits.name)
		}
		for _, ms := range waits.value {
			if ms < 100 || ms > int(maxSleep/time.Millisecond) {
				return fmt.Errorf("%w: channel %s: retry.%s holds pauses between 100 and 600000 ms", ErrInvalid, channel.ID, waits.name)
			}
		}
	}
	if len(channel.Retry.MediaErrors) > 16 {
		return fmt.Errorf("%w: channel %s: retry.media_errors takes at most 16 codes", ErrInvalid, channel.ID)
	}
	for _, code := range channel.Retry.MediaErrors {
		if len(code) == 0 || len(code) > 64 || strings.ContainsAny(code, " \t\r\n") {
			return fmt.Errorf("%w: channel %s: retry.media_errors holds codes of at most 64 characters without spaces", ErrInvalid, channel.ID)
		}
	}
	return nil
}

func validateWorkspace(workspace string) error {
	if len(workspace) > 4096 || strings.ContainsRune(workspace, '\x00') {
		return errors.New("invalid workspace")
	}
	return nil
}

// Resolved is the limits of a messenger channel with every value set: what
// the manifest left out takes the default.
func (l *ChannelLimits) Resolved() ChannelLimits {
	if l == nil {
		return DefaultChannelLimits()
	}
	resolved := *l
	if resolved.TypingIntervalMS == 0 {
		resolved.TypingIntervalMS = 4000
	}
	if resolved.TextUnits == 0 {
		resolved.TextUnits = 4000
	}
	if resolved.WritesPerSecond == 0 {
		resolved.WritesPerSecond = 2
	}
	if resolved.RequestsPerSecond == 0 {
		resolved.RequestsPerSecond = 30
	}
	if resolved.DocumentBytes == 0 {
		resolved.DocumentBytes = 50 << 20
	}
	if resolved.VideoBytes == 0 {
		resolved.VideoBytes = 250 << 20
	}
	if resolved.AudioBytes == 0 {
		resolved.AudioBytes = 256 << 20
	}
	return resolved
}

// DefaultChannelLimits is what MAX takes, the first messenger driver.
func DefaultChannelLimits() ChannelLimits {
	return ChannelLimits{
		TypingIntervalMS: 4000, TextUnits: 4000, WritesPerSecond: 2, RequestsPerSecond: 30,
		DocumentBytes: 50 << 20, VideoBytes: 250 << 20, AudioBytes: 256 << 20,
	}
}

// Resolved is how the channel tries a failed send again, with every pause
// set.
func (r *ChannelRetry) Resolved() ChannelRetry {
	if r == nil {
		return ChannelRetry{TextMS: []int{2000, 4000, 8000}, MediaMS: []int{3000, 6000, 9000}}
	}
	resolved := *r
	if len(resolved.TextMS) == 0 {
		resolved.TextMS = []int{2000, 4000, 8000}
	}
	if len(resolved.MediaMS) == 0 {
		resolved.MediaMS = []int{3000, 6000, 9000}
	}
	return resolved
}
