package llm

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"

	"github.com/EvilFreelancer/coddy-agent/internal/llm/models"
	"github.com/openai/openai-go"
)

type responsesCapabilities struct {
	dynamicInstructions bool
	losslessReplay      bool
}

// Only adapters that already selected the Responses protocol call this.
func effectiveResponsesCapabilities(in ProviderInput, endpoint string) responsesCapabilities {
	dynamic, replay := models.VerifiedResponsesCapabilities(in.Type, endpoint, in.Model)
	if in.Responses.DynamicInstructions != nil {
		dynamic = *in.Responses.DynamicInstructions
	}
	if in.Responses.LosslessReplay != nil {
		replay = *in.Responses.LosslessReplay
	}
	return responsesCapabilities{dynamicInstructions: dynamic, losslessReplay: replay}
}

func (c responsesCapabilities) options(scope string) responsesWireOptions {
	return responsesWireOptions{dynamicInstructions: c.dynamicInstructions, losslessReplay: c.losslessReplay, scope: scope}
}

// A scope is persisted, so it must not contain credentials, account names or
// endpoint text. In particular a new credential at the same path is not a match.
func responsesScope(parts ...string) string {
	h := sha256.New()
	hashCodexField(h, "coddy/responses/replay-scope/v1")
	for _, part := range parts {
		hashCodexField(h, part)
	}
	return hex.EncodeToString(h.Sum(nil))
}

// Do not forward opaque replay items to a route other than the one the
// envelope binds, including a different path at the same origin.
type responsesOpaqueRequest struct{}

var errResponsesRedirect = errors.New("refusing to redirect a Responses request")

func responsesGuardRedirect(hc *http.Client, always bool) *http.Client {
	client := *hc
	client.Transport = responsesRedirectTransport{inner: hc.Transport, always: always}
	return &client
}

type responsesRedirectTransport struct {
	inner  http.RoundTripper
	always bool
}

func (t responsesRedirectTransport) CloseIdleConnections() {
	if inner, ok := t.inner.(interface{ CloseIdleConnections() }); ok {
		inner.CloseIdleConnections()
	}
}

func (t responsesRedirectTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if t.inner == nil {
		return nil, errors.New("missing HTTP transport for Responses provider")
	}
	res, err := t.inner.RoundTrip(req)
	if err != nil || res == nil || !t.always && req.Context().Value(responsesOpaqueRequest{}) == nil {
		return res, err
	}
	switch res.StatusCode {
	case http.StatusMovedPermanently, http.StatusFound, http.StatusSeeOther, http.StatusTemporaryRedirect, http.StatusPermanentRedirect:
		// net/http parses Location (and includes it in parse errors) before
		// consulting CheckRedirect. Refuse the response at the transport.
		_ = res.Body.Close()
		return nil, errResponsesRedirect
	default:
		return res, nil
	}
}

// Providers can echo parts of their input in an error. Classifiers still need
// the typed error, but its body (and any included prompt or opaque item) should
// not appear in the error string shown to users or written to the log.
type responsesPrivateError struct{ cause error }

func (e *responsesPrivateError) Error() string {
	if status := UpstreamStatus(e.cause); status > 0 {
		return fmt.Sprintf("Responses provider returned HTTP %d", status)
	}
	return "Responses provider reported an error"
}

func (e *responsesPrivateError) Unwrap() error { return e.cause }

func redactResponsesError(err error) error {
	if errors.Is(err, errResponsesRedirect) {
		// net/http copies the untrusted Location into a url.Error.
		return errResponsesRedirect
	}
	var api *openai.Error
	var server *streamServerError
	var failure *responsesFailure
	if errors.As(err, &api) || errors.As(err, &server) || errors.As(err, &failure) {
		return &responsesPrivateError{cause: err}
	}
	if _, ok := sdkStreamErrorPayload(err); ok {
		return &responsesPrivateError{cause: err}
	}
	return err
}

func responsesErrorDiagnostic(err error) string {
	return errorText(responsesErrorCause(err))
}

func responsesErrorCause(err error) error {
	var private *responsesPrivateError
	if errors.As(err, &private) {
		return private.cause
	}
	return err
}
