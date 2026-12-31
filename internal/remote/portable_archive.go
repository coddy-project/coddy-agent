package remote

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strings"

	"github.com/EvilFreelancer/coddy-agent/internal/session"
	"github.com/EvilFreelancer/coddy-agent/internal/workspace"
)

// archiveClient returns a copy of the configured client that never follows a
// redirect. These requests carry the server's bearer credential and a ZIP
// stream; a redirect is therefore a failure, never a reason to retry elsewhere.
func (h *Handler) archiveClient() *http.Client {
	client := *h.hc
	client.CheckRedirect = func(_ *http.Request, _ []*http.Request) error {
		return http.ErrUseLastResponse
	}
	return &client
}

func (h *Handler) archiveRequest(ctx context.Context, method, path string, body io.Reader) (*http.Request, error) {
	req, err := h.newRequest(ctx, method, path, body)
	if err != nil {
		return nil, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/zip")
	}
	return req, nil
}

// doArchive performs one streaming archive exchange. Success bodies stay open
// for the caller; error bodies are bounded and closed here.
func (h *Handler) doArchive(req *http.Request) (*http.Response, error) {
	res, err := h.archiveClient().Do(req)
	if err != nil {
		return nil, fmt.Errorf("remote coddy %s: %w", h.opts.BaseURL, err)
	}
	if res.StatusCode >= 300 && res.StatusCode < 400 {
		_ = res.Body.Close()
		return nil, &apiError{status: res.StatusCode, message: "remote coddy: archive endpoint returned a redirect"}
	}
	if res.StatusCode >= 200 && res.StatusCode <= 299 {
		return res, nil
	}
	body, _ := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	_ = res.Body.Close()
	return nil, h.remoteError(res, body)
}

func (h *Handler) archiveJSON(ctx context.Context, method, path string, body io.Reader, out any) error {
	req, err := h.archiveRequest(ctx, method, path, body)
	if err != nil {
		return err
	}
	res, err := h.doArchive(req)
	if err != nil {
		return err
	}
	defer func() { _ = res.Body.Close() }()
	mediaType, _, _ := mime.ParseMediaType(res.Header.Get("Content-Type"))
	if mediaType != "application/json" {
		return errors.New("remote coddy: archive endpoint did not answer JSON")
	}
	limit := int64(8 << 20)
	// A restored transcript and its UI log may each occupy 64 MiB.
	if _, ok := out.(*messagesResponse); ok {
		limit = 128 << 20
	}
	return json.NewDecoder(io.LimitReader(res.Body, limit)).Decode(out)
}

func validRemoteArchiveSession(id string) error {
	if err := session.ValidateFolderSessionID(strings.TrimSpace(id)); err != nil {
		return fmt.Errorf("invalid remote session id: %w", err)
	}
	return nil
}

// ExportSessionArchive mirrors Manager.ExportSessionArchive. A nil writer is
// the inventory-only preview; otherwise the preview supplies the metadata and
// the ZIP itself is streamed to out without being materialized in memory.
func (h *Handler) ExportSessionArchive(ctx context.Context, id string, out io.Writer) (session.ArchiveInfo, error) {
	var info session.ArchiveInfo
	if err := validRemoteArchiveSession(id); err != nil {
		return info, err
	}
	path := "/coddy/sessions/" + url.PathEscape(id) + "/export?preview=1"
	if err := h.archiveJSON(ctx, http.MethodGet, path, nil, &info); err != nil {
		return info, err
	}
	if out == nil {
		return info, nil
	}
	path = "/coddy/sessions/" + url.PathEscape(id) + "/export"
	req, err := h.archiveRequest(ctx, http.MethodGet, path, nil)
	if err != nil {
		return info, err
	}
	req.Header.Set("Accept", "application/zip, application/json")
	res, err := h.doArchive(req)
	if err != nil {
		return info, err
	}
	defer func() { _ = res.Body.Close() }()
	mediaType, _, _ := mime.ParseMediaType(res.Header.Get("Content-Type"))
	if res.StatusCode != http.StatusOK || mediaType != "application/zip" {
		return info, errors.New("remote coddy: archive export did not answer a ZIP")
	}
	if err := session.ReceiveSessionArchive(ctx, out, res.Body); err != nil {
		return info, fmt.Errorf("remote coddy: archive download: %w", err)
	}
	if err := ctx.Err(); err != nil {
		return info, err
	}
	return info, nil
}

func (h *Handler) archiveFresh(id string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	st := h.sessions[id]
	return st != nil && st.clientOnly
}

func (h *Handler) postSessionArchive(ctx context.Context, id, action, project string, src io.Reader) (session.ArchiveInfo, error) {
	var info session.ArchiveInfo
	if src == nil {
		return info, errors.New("session archive source is required")
	}
	if err := validRemoteArchiveSession(id); err != nil {
		return info, err
	}
	q := url.Values{"action": {action}}
	if project != "" {
		q.Set("project", project)
	}
	h.mu.Lock()
	if st := h.sessions[id]; st != nil && st.clientOnly {
		q.Set("fresh", "1")
		if action == "merge" {
			if st.mode != "" && st.mode != "agent" {
				q.Set("mode", st.mode)
			}
			if st.modelID != "" {
				q.Set("model", st.modelID)
			}
		}
	}
	h.mu.Unlock()
	path := "/coddy/sessions/" + url.PathEscape(id) + "/import?" + q.Encode()
	err := h.archiveJSON(ctx, http.MethodPost, path, src, &info)
	if err == nil && action == "merge" {
		st := h.session(id)
		h.mu.Lock()
		st.clientOnly = false
		h.mu.Unlock()
	}
	return info, err
}

// MergeSessionArchive appends src to the current root chat. For a /new chat
// that has not reached the server yet, the explicit fresh marker asks the
// server to create exactly that id rather than falling back when it is absent.
func (h *Handler) MergeSessionArchive(ctx context.Context, id string, src io.Reader) (session.ArchiveInfo, error) {
	return h.postSessionArchive(ctx, id, "merge", "", src)
}

// RestoreSessionArchive imports src as a separate chat. The target session is
// only the scope that resolves project; restore never creates or mutates it.
func (h *Handler) RestoreSessionArchive(ctx context.Context, sessionID, project string, src io.Reader) (session.ArchiveInfo, error) {
	if strings.TrimSpace(project) == "" {
		return session.ArchiveInfo{}, errors.New("archive destination project is required")
	}
	return h.postSessionArchive(ctx, sessionID, "restore", project, src)
}

// ReplaySessionArchiveHistory takes one consistent snapshot, without applying
// session/load settings. Only replace the visible chat after a successful read.
func (h *Handler) ReplaySessionArchiveHistory(ctx context.Context, id string, before func()) error {
	if err := validRemoteArchiveSession(id); err != nil {
		return err
	}
	var msgs messagesResponse
	path := "/coddy/sessions/" + url.PathEscape(id) + "/messages"
	if err := h.archiveJSON(ctx, http.MethodGet, path, nil, &msgs); err != nil {
		return err
	}
	if before != nil {
		before()
	}
	h.replayMessages(id, msgs.Messages, msgs.UILog)
	st := h.session(id)
	h.mu.Lock()
	st.historyRev, st.historyLoaded, st.clientOnly = msgs.MessagesRev, true, false
	h.mu.Unlock()
	return nil
}

// WorkspaceGroups lists the saved project names of the remote agent home for
// archive destination completion. It deliberately uses the server-side list:
// in --remote mode the console's own home is not where the import runs.
func (h *Handler) WorkspaceGroups(ctx context.Context) ([]workspace.GroupIdentity, error) {
	var res struct {
		Groups []workspace.GroupIdentity `json:"groups"`
	}
	if err := h.archiveJSON(ctx, http.MethodGet, "/coddy/workspace/groups", nil, &res); err != nil {
		return nil, err
	}
	return res.Groups, nil
}
