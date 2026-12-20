//go:build http

package httpserver

import (
	"context"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"golang.org/x/net/websocket"

	"github.com/EvilFreelancer/coddy-agent/internal/session"
)

// A desktop uses plain loopback HTTP. Each streaming fetch would hold one of
// the browser's six connections until the turn ends. Give just the two composer
// streams a socket of their own, still running the ordinary authenticated handler
// (or the attached service's proxy). Never take a URL or arbitrary headers.
func serveDesktopStream(w http.ResponseWriter, r *http.Request, next http.Handler) {
	if !desktopSameOrigin(r.Header.Get("Origin"), r.Host, r.TLS != nil) {
		http.Error(w, "desktop stream requires a same-origin window", http.StatusForbidden)
		return
	}
	if _, ok := w.(http.Hijacker); !ok || r.Method != http.MethodGet || !strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
		http.Error(w, "expected WebSocket upgrade", http.StatusBadRequest)
		return
	}
	websocket.Handler(func(ws *websocket.Conn) {
		ws.PayloadType = websocket.BinaryFrame
		ws.MaxPayloadBytes = 4096
		if err := ws.SetReadDeadline(time.Now().Add(30 * time.Second)); err != nil {
			return
		}
		var start desktopStreamStart
		if err := websocket.JSON.Receive(ws, &start); err != nil {
			return
		}
		ctx, cancel := context.WithCancel(r.Context())
		defer cancel()
		req := start.request(r, ctx)
		if req == nil {
			return
		}
		// Stream the upload rather than buffering a second copy of inline files.
		// The reader then watches for disconnects, including on an idle relay.
		reader, writer := io.Pipe()
		defer func() { _ = reader.Close() }()
		if start.Size > 0 {
			req.Body = reader
			req.ContentLength = start.Size
		}
		go func() {
			defer cancel()
			_, err := io.CopyN(writer, ws, start.Size)
			_ = writer.CloseWithError(err)
			if err != nil || ws.SetReadDeadline(time.Time{}) != nil {
				return
			}
			var b [1]byte
			_, _ = ws.Read(b[:])
		}()
		out := &desktopStreamWriter{ws: ws, header: make(http.Header), cancel: cancel, writeTimeout: 15 * time.Second}
		next.ServeHTTP(out, req)
		out.Flush()
		if out.beginWrite() {
			out.finishWrite(websocket.Message.Send(ws, "end"))
		}
	}).ServeHTTP(w, r)
}

type desktopStreamStart struct {
	Kind, Session, Since, Last string
	Size                       int64
}

func (s desktopStreamStart) request(r *http.Request, ctx context.Context) *http.Request {
	if s.Session != "" && session.ValidateFolderSessionID(s.Session) != nil {
		return nil
	}
	req := r.Clone(ctx)
	req.Header = make(http.Header)
	for _, key := range []string{"Cookie", "Origin", "Accept-Language", "User-Agent", "Sec-Fetch-Site"} {
		if values := r.Header.Values(key); len(values) > 0 {
			req.Header[key] = values
		}
	}
	if s.Session != "" {
		req.Header.Set("X-Coddy-Session-ID", s.Session)
	}
	req.Body = http.NoBody
	req.ContentLength = 0
	req.TransferEncoding = nil
	switch s.Kind {
	case "turn":
		if s.Size <= 0 {
			return nil
		}
		req.Method = http.MethodPost
		req.URL = &url.URL{Path: "/v1/responses"}
		req.Header.Set("Content-Type", "application/json")
	case "relay":
		if s.Size != 0 || s.Session == "" {
			return nil
		}
		req.Method = http.MethodGet
		req.URL = &url.URL{Path: "/coddy/sessions/" + s.Session + "/composer-stream"}
		if s.Last != "" {
			if _, err := strconv.ParseUint(s.Last, 10, 64); err != nil {
				return nil
			}
			req.Header.Set("Last-Event-ID", s.Last)
		}
		if s.Since != "" {
			req.URL.RawQuery = "since_rev=" + url.QueryEscape(s.Since)
		}
	default:
		return nil
	}
	req.RequestURI = req.URL.RequestURI()
	return req
}

// Text frames delimit the response; binary frames preserve SSE bytes even
// when a write ends in the middle of a UTF-8 character.
type desktopStreamWriter struct {
	ws           *websocket.Conn
	header       http.Header
	sent         bool
	err          error
	cancel       context.CancelFunc
	writeTimeout time.Duration
}

// A connected peer can stop reading. Bound individual writes, not the turn:
// an idle stream waiting for a model or a permission can outlive the timeout.
func (w *desktopStreamWriter) beginWrite() bool {
	if w.err != nil {
		return false
	}
	w.finishWrite(w.ws.SetWriteDeadline(time.Now().Add(w.writeTimeout)))
	return w.err == nil
}

func (w *desktopStreamWriter) finishWrite(err error) {
	if err == nil {
		return
	}
	w.err = err
	w.cancel()
	_ = w.ws.Close()
}

func (w *desktopStreamWriter) Header() http.Header { return w.header }

func (w *desktopStreamWriter) WriteHeader(status int) {
	if w.sent || !w.beginWrite() {
		return
	}
	w.sent = true
	w.finishWrite(websocket.JSON.Send(w.ws, map[string]any{
		"status":  status,
		"session": w.header.Get("X-Coddy-Session-ID"),
		"type":    w.header.Get("Content-Type"),
	}))
}

func (w *desktopStreamWriter) Flush() { w.WriteHeader(http.StatusOK) }

func (w *desktopStreamWriter) Write(b []byte) (int, error) {
	w.Flush()
	if !w.beginWrite() {
		return 0, w.err
	}
	n, err := w.ws.Write(b)
	w.finishWrite(err)
	return n, err
}
