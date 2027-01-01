// Package providerconsent lets an embedding host decide which provider
// recipients may receive data. It does not own the disclosure or its storage.
package providerconsent

import (
	"errors"
	"net/url"
	"sync/atomic"

	"github.com/EvilFreelancer/coddy-agent/sdk/providertransport"
)

// Kind identifies an HTTP destination or an opaque delegation. Approving
// a delegation covers every configured command in that class: Coddy cannot
// tell which network destinations a child process will contact.
type Kind string

const (
	HTTP             Kind = "http"
	ACP              Kind = "acp"
	CursorCLI        Kind = "cursor-cli"
	CredentialHelper Kind = "key-helper"
	PiCLI            Kind = "pi-cli"
	GrokCLI          Kind = "grok-cli"
)

// Recipient never includes a credential, command line, URL path or query.
type Recipient struct {
	Kind   Kind
	Origin string // scheme://host[:port] as addressed, only for HTTP
}

// ErrDenied means the host did not authorize this dispatch.
var ErrDenied = errors.New("provider consent required")

type policySlot struct {
	policy atomic.Pointer[func(Recipient) bool]
}

var process policySlot

// Install binds one host to this process before it starts Coddy. A second
// installation cannot replace or remove the policy. Without Install, provider
// behavior is unchanged. Hosts with independent policies use separate processes.
//
// The callback runs concurrently at dispatch, including on background workers.
// Read the live decision, not a startup snapshot. Return false until the host
// has an affirmative decision for this recipient and disclosure version.
func Install(allow func(Recipient) bool) error { return process.install(allow) }

func (s *policySlot) install(allow func(Recipient) bool) error {
	if allow == nil {
		return errors.New("nil provider consent policy")
	}
	if !s.policy.CompareAndSwap(nil, &allow) {
		return errors.New("provider consent policy already installed")
	}
	return nil
}

// Check asks the host before delegating work to a provider process.
func Check(r Recipient) error {
	if allow := process.policy.Load(); allow != nil && !(*allow)(r) {
		return ErrDenied
	}
	return nil
}

// CheckBrowserLogin covers login flows that hand a URL to a browser before
// making any provider request of their own.
func CheckBrowserLogin(raw string) error {
	if process.policy.Load() == nil && !providertransport.Enabled() {
		return nil
	}
	target, err := url.Parse(raw)
	if err != nil {
		return ErrDenied
	}
	if err := providertransport.CheckDestination(target); err != nil {
		return err
	}
	return CheckHTTP(target)
}

// CheckHTTP asks about the actual recipient of this request or browser login.
func CheckHTTP(target *url.URL) error { return process.checkHTTP(target) }

func (s *policySlot) checkHTTP(target *url.URL) error {
	allow := s.policy.Load()
	if allow == nil {
		return nil
	}
	if target == nil || target.Hostname() == "" || target.Opaque != "" || (target.Scheme != "https" && target.Scheme != "http") {
		return ErrDenied
	}
	if !(*allow)(Recipient{Kind: HTTP, Origin: target.Scheme + "://" + target.Host}) {
		return ErrDenied
	}
	return nil
}
