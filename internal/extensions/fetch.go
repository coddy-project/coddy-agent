package extensions

import (
	"bytes"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	// maxFetchTimeout is the longest one API 3 request may take. A messenger's
	// long poll holds a connection for about half a minute at a time.
	maxFetchTimeout = 120 * time.Second
	// maxFetchBody is the most a request carries that does not come from a
	// blob handle.
	maxFetchBody = 4 << 20
	// maxFetchParts and maxFetchMultipart cap a multipart body, and
	// maxFetchField one text field of it.
	// maxFetchMultipart = maxBlobBytes * 2
	maxExtensionJSONBlobBytes = int64(128 << 20)
	maxFetchParts             = 16
	maxFetchMultipart         = maxBlobBytes * 2
	maxFetchField             = 64 << 10
)

// fetchRequest is the body of net.fetch. API 2 uses the first four fields.
// The rest is what API 3 added, and a request from an API 2 backend is read
// as it always was, with the new fields ignored.
type fetchRequest struct {
	URL     string            `json:"url"`
	Method  string            `json:"method,omitempty"`
	Headers map[string]string `json:"headers,omitempty"`
	Base64  string            `json:"base64,omitempty"`
	// JSONBody is a JSON template whose ${SECRET} references the host fills.
	JSONBody string `json:"json_body,omitempty"`
	// JSONBlob assembles a JSON template containing one quoted ${BLOB_BASE64}
	// marker, streaming the blob's base64 without guest-memory buffering.
	JSONBlob *fetchJSONBlob `json:"json_blob,omitempty"`
	// BodyHandle is a blob whose content goes as the body.
	BodyHandle string `json:"body_handle,omitempty"`
	// Multipart assembles a multipart/form-data body out of blobs and short
	// text fields, which is how a platform takes an upload.
	Multipart []fetchPart `json:"multipart,omitempty"`
	// TimeoutMS bounds the whole request. Zero is the API 2 timeout.
	TimeoutMS int `json:"timeout_ms,omitempty"`
	// ResponseBody is "handle" to have the body of a successful answer
	// written into a new blob instead of base64 in the result.
	ResponseBody string `json:"response_body,omitempty"`
}

type fetchJSONBlob struct {
	Template string `json:"template"`
	Handle   string `json:"handle"`
}

type fetchPart struct {
	Name     string `json:"name"`
	Handle   string `json:"handle,omitempty"`
	Filename string `json:"filename,omitempty"`
	MIME     string `json:"mime,omitempty"`
	Value    string `json:"value,omitempty"`
}

// fetchPolicy is what one request may do. An API 2 backend gets the zero
// policy, which is the behaviour API 2 has always had: any host, no proxy,
// the system roots, 30 seconds.
type fetchPolicy struct {
	v3       bool
	store    *BlobStore
	owner    string
	net      *NetManifest
	declared []string
	secrets  map[string]string // the declared names that are set, with their values
	redactor *strings.Replacer
	roots    *x509.CertPool
	timeout  time.Duration
}

var secretReference = regexp.MustCompile(`\$\{([A-Z][A-Z0-9_]*)\}`)

// fetchPolicyFor is the policy of a request from entry. API 3 reads it off
// the package as installed at the moment of the call, so that disabling the
// extension ends the next request.
func (h *LocalHost) fetchPolicyFor(entry Entry) (*fetchPolicy, error) {
	if entry.API < 3 {
		return &fetchPolicy{timeout: 30 * time.Second}, nil
	}
	current, err := NewStore(h.Home).enabledEntry(entry.ID, entry.SHA256)
	if err != nil {
		return nil, ErrUnavailable
	}
	return h.fetchPolicyFromEntry(current)
}

func (h *LocalHost) fetchPolicyFromEntry(current Entry) (*fetchPolicy, error) {
	policy := &fetchPolicy{
		v3: true, store: BlobStoreForHome(h.Home), owner: current.ID,
		net: current.Backend.Net, declared: current.Backend.SecretEnv, timeout: 30 * time.Second,
	}
	policy.secrets = map[string]string{}
	for _, name := range current.Backend.SecretEnv {
		if value, ok := os.LookupEnv(name); ok && value != "" {
			policy.secrets[name] = value
		}
	}
	policy.redactor = fetchSecretRedactor(policy.secrets)
	if policy.net != nil && policy.net.CAFile != "" {
		roots, err := h.fetchRootPool(current)
		if err != nil {
			return nil, err
		}
		policy.roots = roots
	}
	return policy, nil
}

// setTimeout applies the timeout_ms of an API 3 request. API 2 has none to
// set, and zero keeps the default.
func (p *fetchPolicy) setTimeout(ms int) error {
	if !p.v3 || ms == 0 {
		return nil
	}
	if ms < 1000 || ms > int(maxFetchTimeout/time.Millisecond) {
		return &HostCallError{Code: "invalid_request", Message: "timeout_ms must be between 1000 and 120000"}
	}
	p.timeout = time.Duration(ms) * time.Millisecond
	return nil
}

// substitute puts the values of the backend's secrets where the request names
// them as ${NAME}. A name the package does not declare stays as written.
func (p *fetchPolicy) substitute(text string) (string, error) {
	return p.substituteWithEscaper(text, func(value string) string { return value })
}

func (p *fetchPolicy) substituteJSON(text string) (string, error) {
	return p.substituteWithEscaper(text, func(value string) string {
		encoded, _ := json.Marshal(value)
		return string(encoded[1 : len(encoded)-1])
	})
}

func (p *fetchPolicy) substituteWithEscaper(text string, escape func(string) string) (string, error) {
	if !p.v3 || len(p.declared) == 0 {
		return text, nil
	}
	unset := ""
	replaced := secretReference.ReplaceAllStringFunc(text, func(reference string) string {
		name := reference[2 : len(reference)-1]
		if value, ok := p.secrets[name]; ok {
			return escape(value)
		}
		for _, declared := range p.declared {
			if declared == name {
				unset = name
			}
		}
		return reference
	})
	if unset != "" {
		return "", &HostCallError{Code: "secret_unset", Message: "backend.secret_env names " + unset + ", and the variable is not set"}
	}
	return replaced, nil
}

// scrub removes every secret value from text, so that an error or a header
// repeating the request does not carry one into the guest. A body is the
// platform's answer and goes to the guest as it came.
func (p *fetchPolicy) scrub(text string) string {
	if p.redactor == nil {
		return text
	}
	return p.redactor.Replace(text)
}

func fetchSecretRedactor(secrets map[string]string) *strings.Replacer {
	if len(secrets) == 0 {
		return nil
	}
	unique := map[string]bool{}
	for _, value := range secrets {
		encoded, _ := json.Marshal(value)
		for _, form := range []string{value, url.PathEscape(value), url.QueryEscape(value), (&url.URL{Path: value}).EscapedPath(), string(encoded[1 : len(encoded)-1])} {
			unique[form] = true
		}
	}
	forms := make([]string, 0, len(unique))
	for form := range unique {
		forms = append(forms, form)
	}
	// Match the longest secret first so overlapping values leave no suffix.
	sort.Slice(forms, func(i, j int) bool { return len(forms[i]) > len(forms[j]) })
	pairs := make([]string, 0, len(forms)*2)
	for _, form := range forms {
		pairs = append(pairs, form, "[redacted]")
	}
	return strings.NewReplacer(pairs...)
}

func (p *fetchPolicy) networkError(err error) *HostCallError {
	return &HostCallError{Code: "network_error", Message: p.scrub(err.Error())}
}

// fetchResponseReader distinguishes response read errors from blob storage
// errors when io.Copy propagates either through Blob.CopyFrom.
type fetchResponseReader struct {
	io.Reader
	policy *fetchPolicy
}

func (r fetchResponseReader) Read(data []byte) (int, error) {
	n, err := r.Reader.Read(data)
	if err != nil && err != io.EOF {
		return n, r.policy.networkError(err)
	}
	return n, err
}

// configure gives the transport what backend.net declares: the proxy and the
// extra roots. What it leaves alone stays as API 2 has it.
func (p *fetchPolicy) configure(transport *http.Transport) error {
	if !p.v3 {
		return nil
	}
	if p.net != nil && p.net.Proxy == "inherit" {
		transport.Proxy = http.ProxyFromEnvironment
	}
	if p.roots != nil {
		transport.TLSClientConfig = &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: p.roots}
	}
	return nil
}

var fetchRootPools sync.Map

// fetchRootPool is the system roots with the certificates of the package's
// ca_file added. Built once per installed package: reading the system roots
// is not free, and a channel polls its platform many times a minute.
func (h *LocalHost) fetchRootPool(entry Entry) (*x509.CertPool, error) {
	name := entry.Backend.Net.CAFile
	key := entry.ID + "@" + entry.SHA256 + "@" + name
	if pool, ok := fetchRootPools.Load(key); ok {
		return pool.(*x509.CertPool), nil
	}
	bundle, err := NewStore(h.Home).Asset(entry.ID, entry.SHA256, name)
	if err != nil {
		return nil, fmt.Errorf("backend.net.ca_file: %w", err)
	}
	roots, err := x509.SystemCertPool()
	if err != nil {
		return nil, fmt.Errorf("backend.net.ca_file: the system roots are unavailable: %w", err)
	}
	if roots == nil {
		roots = x509.NewCertPool()
	}
	if !roots.AppendCertsFromPEM(bundle) {
		return nil, errors.New("backend.net.ca_file holds no certificate this host can parse")
	}
	fetchRootPools.Store(key, roots)
	return roots, nil
}

// requestBody is the body of an API 3 request and how many bytes it is: the
// base64 as in API 2, the content of a blob, or a multipart body assembled
// from both. The closer is nil unless the body reads files, and the content
// type is set only when the host assembles the body and owns its boundary.
func (p *fetchPolicy) requestBody(body *fetchRequest, payload []byte) (io.Reader, int64, io.Closer, string, error) {
	alternatives := 0
	for _, present := range []bool{len(body.Multipart) > 0, body.BodyHandle != "", body.Base64 != "", body.JSONBody != "", body.JSONBlob != nil} {
		if present {
			alternatives++
		}
	}
	if alternatives > 1 {
		return nil, 0, nil, "", invalidFetch("base64, body_handle, multipart, json_body and json_blob are alternatives")
	}
	switch {
	case body.JSONBody != "":
		template, err := p.substituteJSON(body.JSONBody)
		if err != nil {
			return nil, 0, nil, "", err
		}
		if len(template) > maxFetchBody || !json.Valid([]byte(template)) {
			return nil, 0, nil, "", invalidFetch("json_body must be valid JSON of at most 4 MiB")
		}
		return strings.NewReader(template), int64(len(template)), nil, "application/json", nil
	case body.JSONBlob != nil:
		stream, contentType, err := p.jsonBlobBody(body.JSONBlob)
		if err != nil {
			return nil, 0, nil, "", err
		}
		return stream, stream.size, stream, contentType, nil
	case len(body.Multipart) > 0:
		multipart, contentType, err := p.multipartBody(body.Multipart)
		if err != nil {
			return nil, 0, nil, "", err
		}
		return multipart, multipart.size, multipart, contentType, nil
	case body.BodyHandle != "" && body.Base64 != "":
		return nil, 0, nil, "", invalidFetch("base64 and body_handle are alternatives")
	case body.BodyHandle != "":
		blob, err := p.store.Lookup(p.owner, body.BodyHandle)
		if err != nil {
			return nil, 0, nil, "", err
		}
		size := blob.Size()
		if size > maxFetchMultipart {
			return nil, 0, nil, "", errBlobTooLarge
		}
		reader := &blobReader{blob: blob, remaining: size}
		return reader, size, reader, "", nil
	}
	return bytes.NewReader(payload), int64(len(payload)), nil, "", nil
}

const fetchBlobMarker = `"${BLOB_BASE64}"`

func (p *fetchPolicy) jsonBlobBody(request *fetchJSONBlob) (*multipartBody, string, error) {
	template, err := p.substituteJSON(request.Template)
	if err != nil {
		return nil, "", err
	}
	if len(template) > maxFetchBody || !json.Valid([]byte(template)) || strings.Count(template, fetchBlobMarker) != 1 {
		return nil, "", invalidFetch("json_blob.template must be valid JSON with one quoted ${BLOB_BASE64} marker")
	}
	blob, err := p.store.Lookup(p.owner, request.Handle)
	if err != nil {
		return nil, "", err
	}
	size := blob.Size()
	if size > maxExtensionJSONBlobBytes {
		return nil, "", errBlobTooLarge
	}
	prefix, suffix, _ := strings.Cut(template, fetchBlobMarker)
	pipeReader, pipeWriter := io.Pipe()
	reader := &blobReader{blob: blob, remaining: size}
	body := &multipartBody{Reader: io.MultiReader(strings.NewReader(prefix), strings.NewReader(`"`), pipeReader, strings.NewReader(`"`), strings.NewReader(suffix)), closers: []io.Closer{reader, pipeReader}}
	body.size = int64(len(prefix)+len(suffix)) + 2 + (size+2)/3*4
	go func() {
		encoder := base64.NewEncoder(base64.StdEncoding, pipeWriter)
		_, copyErr := io.Copy(encoder, reader)
		closeErr := encoder.Close()
		_ = pipeWriter.CloseWithError(errors.Join(copyErr, closeErr))
	}()
	return body, "application/json", nil
}

// multipartBody is an assembled multipart/form-data body. Its size is known
// before the first byte is read, so the request carries a Content-Length and
// no file is read twice.
type multipartBody struct {
	io.Reader
	closers []io.Closer
	size    int64
}

func (b *multipartBody) Close() error {
	var first error
	for _, closer := range b.closers {
		if err := closer.Close(); err != nil && first == nil {
			first = err
		}
	}
	return first
}

func (p *fetchPolicy) multipartBody(parts []fetchPart) (*multipartBody, string, error) {
	if len(parts) > maxFetchParts {
		return nil, "", &HostCallError{Code: "too_large", Message: "a multipart body takes at most 16 parts"}
	}
	random, err := randomHex(30)
	if err != nil {
		return nil, "", err
	}
	boundary := "coddy" + random
	body := &multipartBody{}
	var readers []io.Reader
	for _, part := range parts {
		if err := validFetchPart(part); err != nil {
			_ = body.Close()
			return nil, "", err
		}
		header := multipartHeader(boundary, part)
		readers = append(readers, bytes.NewReader(header))
		body.size += int64(len(header))
		switch {
		case part.Handle != "":
			blob, err := p.store.Lookup(p.owner, part.Handle)
			if err != nil {
				_ = body.Close()
				return nil, "", err
			}
			size := blob.Size()
			reader := &blobReader{blob: blob, remaining: size}
			body.closers = append(body.closers, reader)
			readers = append(readers, reader, strings.NewReader("\r\n"))
			body.size += size + 2
		case part.Value != "":
			readers = append(readers, strings.NewReader(part.Value), strings.NewReader("\r\n"))
			body.size += int64(len(part.Value)) + 2
		default:
			_ = body.Close()
			return nil, "", invalidFetch("a multipart part needs a handle or a value")
		}
		if body.size > maxFetchMultipart {
			_ = body.Close()
			return nil, "", errBlobTooLarge
		}
	}
	end := "--" + boundary + "--\r\n"
	readers = append(readers, strings.NewReader(end))
	body.size += int64(len(end))
	body.Reader = io.MultiReader(readers...)
	return body, "multipart/form-data; boundary=" + boundary, nil
}

// multipartHeader is the head of one part, the way a form upload carries it.
func multipartHeader(boundary string, part fetchPart) []byte {
	disposition := "form-data; name=" + quoteMIME(part.Name)
	if part.Handle != "" {
		filename := part.Filename
		if filename == "" {
			filename = "file"
		}
		disposition += "; filename=" + quoteMIME(filename)
	}
	var builder strings.Builder
	builder.WriteString("--" + boundary + "\r\nContent-Disposition: " + disposition + "\r\n")
	if part.Handle != "" {
		builder.WriteString("Content-Type: " + blobMIME(part.MIME) + "\r\n")
	}
	builder.WriteString("\r\n")
	return []byte(builder.String())
}

// quoteMIME is a quoted-string of MIME, in which a backslash and the quote
// are escaped.
func quoteMIME(text string) string {
	text = strings.ReplaceAll(text, `\`, `\\`)
	return `"` + strings.ReplaceAll(text, `"`, `\"`) + `"`
}

func validFetchPart(part fetchPart) error {
	if part.Handle != "" && part.Value != "" {
		return invalidFetch("a multipart part takes a handle or a value, not both")
	}
	if part.Handle == "" && len(part.Value) > maxFetchField {
		return &HostCallError{Code: "too_large", Message: "a multipart text field takes at most 64 KiB"}
	}
	for _, field := range []string{part.Name, part.Filename} {
		if strings.ContainsAny(field, "\r\n\x00") || len(field) > 255 {
			return invalidFetch("a multipart part name or filename is too long or holds a control character")
		}
	}
	if strings.TrimSpace(part.Name) == "" {
		return invalidFetch("a multipart part needs a name")
	}
	return nil
}

func invalidFetch(message string) error {
	return &HostCallError{Code: "invalid_request", Message: message}
}

// blobReader reads a blob from its start and opens it on the first read.
type blobReader struct {
	blob      *Blob
	file      *os.File
	remaining int64
	mu        sync.Mutex
	closed    bool
}

func (r *blobReader) Read(data []byte) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return 0, os.ErrClosed
	}
	if r.remaining <= 0 {
		return 0, io.EOF
	}
	if r.file == nil {
		file, err := r.blob.Reader()
		if err != nil {
			return 0, err
		}
		r.file = file
	}
	if int64(len(data)) > r.remaining {
		data = data[:r.remaining]
	}
	read, err := r.file.Read(data)
	r.remaining -= int64(read)
	return read, err
}

func (r *blobReader) Close() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.closed = true
	if r.file == nil {
		return nil
	}
	return r.file.Close()
}

// responseBlob writes the body of a successful answer into a blob the guest
// reads by handle.
func (p *fetchPolicy) responseBlob(response *http.Response) (json.RawMessage, error) {
	blob, err := p.store.Create(p.owner, fetchResponseName(response), response.Header.Get("Content-Type"))
	if err != nil {
		return nil, err
	}
	size, err := blob.CopyFrom(fetchResponseReader{Reader: response.Body, policy: p}, maxBlobBytes)
	if err != nil {
		_ = blob.Release()
		var callErr *HostCallError
		if errors.As(err, &callErr) {
			if callErr.Code == "network_error" {
				return nil, callErr
			}
			return nil, &HostCallError{Code: callErr.Code, Message: p.scrub(callErr.Message)}
		}
		return nil, errors.New(p.scrub(err.Error()))
	}
	return json.Marshal(map[string]any{"status": response.StatusCode, "headers": response.Header, "handle": blob.Handle, "size": size})
}

func fetchResponseName(response *http.Response) string {
	if _, params, err := mime.ParseMediaType(response.Header.Get("Content-Disposition")); err == nil && params["filename"] != "" {
		return params["filename"]
	}
	return "response.bin"
}
