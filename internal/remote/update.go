package remote

import "context"

// UpdateInstallInfo describes how the attached server can install a release.
type UpdateInstallInfo struct {
	Route      string `json:"route"`
	CanInstall bool   `json:"can_install"`
	Reason     string `json:"reason"`
	Command    string `json:"command"`
}

// UpdateRestartInfo describes the server's restart mechanism.
type UpdateRestartInfo struct {
	Route string `json:"route"`
}

// UpdateStatus is the server's flattened update snapshot. A relay mount uses
// this same shape because Handler.newRequest appends the routes to its base.
type UpdateStatus struct {
	Current         string            `json:"current"`
	Latest          string            `json:"latest"`
	Notes           string            `json:"notes"`
	Phase           string            `json:"phase"`
	Error           string            `json:"error"`
	Available       bool              `json:"available"`
	Percent         int               `json:"percent"`
	Install         UpdateInstallInfo `json:"install"`
	Restart         UpdateRestartInfo `json:"restart"`
	ActiveSessions  int               `json:"active_sessions"`
	BackgroundTasks int               `json:"background_tasks"`
}

// UpdateStatus reads the cached release state of the attached server.
func (h *Handler) UpdateStatus(ctx context.Context) (UpdateStatus, error) {
	var status UpdateStatus
	err := h.getJSON(ctx, "/coddy/update", &status)
	return status, err
}

// CheckUpdates refreshes the server's release metadata through its cache.
func (h *Handler) CheckUpdates(ctx context.Context) error {
	return h.postJSON(ctx, "/coddy/update/check", struct{}{}, nil)
}

// InstallUpdate asks the server to install the release the operator confirmed.
func (h *Handler) InstallUpdate(ctx context.Context, version string) error {
	return h.postUpdateVersion(ctx, "/coddy/update", version)
}

// RestartUpdate asks the server to restart into the installed release.
func (h *Handler) RestartUpdate(ctx context.Context, version string) error {
	return h.postUpdateVersion(ctx, "/coddy/update/restart", version)
}

func (h *Handler) postUpdateVersion(ctx context.Context, path, version string) error {
	return h.postJSON(ctx, path, struct {
		Version string `json:"version"`
	}{Version: version}, nil)
}
