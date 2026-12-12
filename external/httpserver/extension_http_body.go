//go:build http

package httpserver

import (
	"encoding/base64"
	"errors"
	"hash"
	"io"
	"net/http"

	"github.com/EvilFreelancer/coddy-agent/internal/extensions"
)

const (
	maxExtensionAPIBodyBytes = int64(128 << 20)
	inlineExtensionAPIBody   = int64(2 << 20)
)

var errExtensionAPIBodyTooLarge = errors.New("extension HTTP body exceeds 128 MiB")

type extensionHTTPBody struct {
	base64  string
	handle  string
	size    int64
	cleanup func()
}

func readExtensionHTTPBody(w http.ResponseWriter, r *http.Request, home, owner string) (extensionHTTPBody, error) {
	return readExtensionHTTPBodyMAC(w, r, home, owner, nil)
}

func readExtensionHTTPBodyMAC(w http.ResponseWriter, r *http.Request, home, owner string, mac hash.Hash) (extensionHTTPBody, error) {
	if r.ContentLength > maxExtensionAPIBodyBytes {
		return extensionHTTPBody{}, errExtensionAPIBodyTooLarge
	}
	store := extensions.BlobStoreForHome(home)
	blob, err := store.Create(owner, "http-request-body", r.Header.Get("Content-Type"))
	if err != nil {
		return extensionHTTPBody{}, err
	}
	body := extensionHTTPBody{cleanup: func() { _ = blob.Release() }}
	reader := io.Reader(http.MaxBytesReader(w, r.Body, maxExtensionAPIBodyBytes))
	if mac != nil {
		reader = io.TeeReader(reader, mac)
	}
	size, err := blob.CopyFrom(reader, maxExtensionAPIBodyBytes)
	if err != nil {
		body.cleanup()
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			return extensionHTTPBody{}, errExtensionAPIBodyTooLarge
		}
		return extensionHTTPBody{}, err
	}
	body.size = size
	if size > inlineExtensionAPIBody {
		body.handle = blob.Handle
		return body, nil
	}
	file, err := blob.Reader()
	if err != nil {
		body.cleanup()
		return extensionHTTPBody{}, err
	}
	data, readErr := io.ReadAll(file)
	closeErr := file.Close()
	if readErr != nil || closeErr != nil {
		body.cleanup()
		return extensionHTTPBody{}, errors.Join(readErr, closeErr)
	}
	body.base64 = base64.StdEncoding.EncodeToString(data)
	body.cleanup()
	body.cleanup = func() {}
	return body, nil
}
