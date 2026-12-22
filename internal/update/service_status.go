package update

import "errors"

const (
	PhaseIdle       = "idle"
	PhaseChecking   = "checking"
	PhaseInstalling = "installing"
	PhaseInstalled  = "installed"
	PhaseFailed     = "failed"
)

const (
	RouteArchive   = "archive"
	RouteWindows   = "windows"
	RoutePackage   = "package"
	RouteHomebrew  = "homebrew"
	RouteContainer = "container"
	RouteDev       = "dev"
	RouteManual    = "manual"
)

var (
	ErrBusy             = errors.New("an update operation is already in progress")
	ErrAlreadyInstalled = errors.New("an update has already been installed; restart Coddy first")
	ErrReleaseChanged   = errors.New("the confirmed release is not the latest newer release; check for updates again")
	ErrInstallRefused   = errors.New("this installation cannot be updated in place")
)

// Status is the most recently known release and the current operation state.
// Current describes the running process, even after a new binary is installed.
type Status struct {
	Current   string      `json:"current"`
	Latest    string      `json:"latest"`
	Notes     string      `json:"notes"`
	Phase     string      `json:"phase"`
	Error     string      `json:"error"`
	Available bool        `json:"available"`
	Percent   int         `json:"percent"`
	Install   InstallInfo `json:"install"`
}

// InstallInfo describes the local installation route, not release authority.
type InstallInfo struct {
	Route      string `json:"route"`
	CanInstall bool   `json:"can_install"`
	Reason     string `json:"reason"`
	Command    string `json:"command"`
}
