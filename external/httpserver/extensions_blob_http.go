//go:build http

package httpserver

import (
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"github.com/EvilFreelancer/coddy-agent/internal/extensions"
)

const extensionBlobPublicationPattern = "GET /coddy/extensions/{id}/blobs/{token}"

func (s *Server) registerExtensionBlobPublicationRoute() {
	s.mux.HandleFunc(extensionBlobPublicationPattern, s.servePublishedExtensionBlob)
}

func (s *Server) servePublishedExtensionBlob(w http.ResponseWriter, r *http.Request) {
	store := extensions.BlobStoreForHome(s.activeCfg().Paths.Home)
	owner, path, expiresAt, err := store.Ticket(r.PathValue("token"))
	if err != nil || owner != r.PathValue("id") {
		http.Error(w, errorJSON("blob publication is unavailable or expired"), http.StatusNotFound)
		return
	}
	file, err := os.Open(path) //nolint:gosec // G703: Ticket returns only the path of a blob published by its owner, never request input
	if err != nil {
		http.Error(w, errorJSON("blob publication is unavailable"), http.StatusNotFound)
		return
	}
	defer func() { _ = file.Close() }()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		http.Error(w, errorJSON("blob publication is not a regular file"), http.StatusNotFound)
		return
	}
	contentType := mime.TypeByExtension(filepath.Ext(path))
	if contentType == "" {
		var sample [512]byte
		n, _ := file.Read(sample[:])
		contentType = http.DetectContentType(sample[:n])
		if _, err := file.Seek(0, 0); err != nil {
			http.Error(w, errorJSON("cannot read blob publication"), http.StatusInternalServerError)
			return
		}
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Content-Length", strconv.FormatInt(info.Size(), 10))
	w.Header().Set("Cache-Control", "private, max-age="+strconv.FormatInt(max(int64(0), int64(time.Until(expiresAt).Seconds())), 10))
	w.Header().Set("Content-Disposition", "attachment")
	w.Header().Set("Content-Security-Policy", "sandbox; default-src 'none'")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	http.ServeContent(w, r, "", time.Time{}, file)
}
