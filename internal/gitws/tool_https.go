package gitws

import (
	"strings"

	"github.com/go-git/go-git/v5/plumbing/transport"
	"github.com/go-git/go-git/v5/plumbing/transport/client"
	githttp "github.com/go-git/go-git/v5/plumbing/transport/http"
)

// go-git v5 selects transports through a process-wide registry. Register
// once before goroutines start, and select the strict client per request.
// The marker is consumed here, never sent as credentials.
type toolHTTPS struct{ normal, strict transport.Transport }
type exactDestination struct{}

func (exactDestination) Name() string   { return "exact-destination" }
func (exactDestination) String() string { return "exact-destination" }

func init() {
	client.InstallProtocol("https", toolHTTPS{normal: client.Protocols["https"], strict: githttp.NewClientWithOptions(nil, &githttp.ClientOptions{RedirectPolicy: githttp.NoFollowRedirects})})
}

func toolAuth(url string) transport.AuthMethod {
	if strings.HasPrefix(strings.ToLower(url), "https://") {
		return exactDestination{}
	}
	return nil
}

func (t toolHTTPS) NewUploadPackSession(ep *transport.Endpoint, auth transport.AuthMethod) (transport.UploadPackSession, error) {
	if _, ok := auth.(exactDestination); ok {
		return t.strict.NewUploadPackSession(ep, nil)
	}
	return t.normal.NewUploadPackSession(ep, auth)
}
func (t toolHTTPS) NewReceivePackSession(ep *transport.Endpoint, auth transport.AuthMethod) (transport.ReceivePackSession, error) {
	if _, ok := auth.(exactDestination); ok {
		return t.strict.NewReceivePackSession(ep, nil)
	}
	return t.normal.NewReceivePackSession(ep, auth)
}
