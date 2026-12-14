//go:build http

package httpserver

import (
	"encoding/base64"
	"errors"
	"fmt"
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
	return readExtensionHTTPBodyMACLimit(w, r, home, owner, nil, maxExtensionAPIBodyBytes)
}

func readExtensionHTTPBodyForAPI(w http.ResponseWriter, r *http.Request, home, owner string, api int) (extensionHTTPBody, error) {
	if api >= 3 {
		return readExtensionHTTPBody(w, r, home, owner)
	}
	if r.ContentLength > inlineExtensionAPIBody {
		return extensionHTTPBody{}, fmt.Errorf("extension HTTP body exceeds 2 MiB: %w", errExtensionAPIBodyTooLarge)
	}
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, inlineExtensionAPIBody))
	if err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			return extensionHTTPBody{}, fmt.Errorf("extension HTTP body exceeds 2 MiB: %w", errExtensionAPIBodyTooLarge)
		}
		return extensionHTTPBody{}, err
	}
	return extensionHTTPBody{
		base64: base64.StdEncoding.EncodeToString(data), size: int64(len(data)), cleanup: func() {},
	}, nil
}

func readExtensionHTTPBodyMACLimit(w http.ResponseWriter, r *http.Request, home, owner string, mac hash.Hash, limit int64) (extensionHTTPBody, error) {
	if r.ContentLength > limit {
		return extensionHTTPBody{}, errExtensionAPIBodyTooLarge
	}
	store := extensions.BlobStoreForHome(home)
	blob, err := store.Create(owner, "http-request-body", r.Header.Get("Content-Type"))
	if err != nil {
		return extensionHTTPBody{}, err
	}
	body := extensionHTTPBody{cleanup: func() { _ = blob.Release() }}
	reader := io.Reader(http.MaxBytesReader(w, r.Body, limit))
	if mac != nil {
		reader = io.TeeReader(reader, mac)
	}
	size, err := blob.CopyFrom(reader, limit)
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
