//go:build http

package httpserver

import (
	"errors"
	"net/http"
	"os/exec"

	"github.com/EvilFreelancer/coddy-agent/internal/gitws"
	"github.com/EvilFreelancer/coddy-agent/internal/platform"
	"github.com/EvilFreelancer/coddy-agent/sdk/providerconsent"
)

const (
	capAvailable   = "available"
	capMissing     = "missing"
	capPolicy      = "policy"
	capForbidden   = "forbidden"
	capUnsupported = "unsupported"
	capUnknown     = "unknown"
)

func executableStatus(found bool) string {
	if found {
		return capAvailable
	}
	return capMissing
}

// Probe only fixed preset names. Never resolve a configured command, load
// credentials or start a process. Cursor's default uses both CLI and ACP.
func providerCapabilities() (acp, cursor, pi string) {
	acp, cursor, pi = capPolicy, capPolicy, capPolicy
	if providerconsent.Check(providerconsent.Recipient{Kind: providerconsent.ACP}) == nil {
		acp = capUnknown
		if providerconsent.Check(providerconsent.Recipient{Kind: providerconsent.CursorCLI}) == nil {
			_, err := exec.LookPath("agent")
			if errors.Is(err, exec.ErrNotFound) {
				_, err = exec.LookPath("cursor-agent")
			}
			cursor = executableStatus(err == nil)
		}
	}
	if providerconsent.Check(providerconsent.Recipient{Kind: providerconsent.PiCLI}) == nil {
		_, err := exec.LookPath("pi")
		pi = executableStatus(err == nil)
	}
	return acp, cursor, pi
}

func (s *Server) nodeCapabilities(r *http.Request) map[string]string {
	// DetectShell returns an unresolved fallback name when nothing is installed.
	_, err := exec.LookPath(platform.CurrentShell().Path)
	shell := executableStatus(err == nil)
	gitCLI := executableStatus(gitws.GitAvailable())
	acp, cursor, pi := providerCapabilities()
	store, forward := capUnsupported, capUnsupported
	if cfg := s.activeCfg(); cfg != nil && cfg.Paths.Credentials != nil {
		store, forward = capAvailable, capForbidden
		if s.managedRemoteCaller(r, cfg.Paths.Credentials) {
			forward = capAvailable
		}
	}
	return map[string]string{
		"shell": shell, "terminal": shell,
		"git": capAvailable, "gitCli": gitCLI, "gitHistory": capAvailable, "worktree": capAvailable,
		"acp": acp, "cursor": cursor, "pi": pi, "providerLogin": capAvailable,
		"hostCredentials": store, "remoteForward": forward,
		"sessionZip": capAvailable, "projectZip": capUnsupported, "attention": capAvailable,
	}
}

func nodeCapabilitiesSchema() map[string]any {
	states := []string{capAvailable, capMissing, capPolicy, capForbidden, capUnsupported, capUnknown}
	property := func(description string) map[string]any {
		return map[string]any{"type": "string", "enum": states, "description": description}
	}
	props := map[string]any{
		"shell":           property("A supported shell is on the node's PATH. Tool permissions still apply."),
		"terminal":        property("The chat terminal can find a shell on this node."),
		"git":             property("Basic Git operations, including the built-in backend."),
		"gitCli":          property("The git executable is available on PATH."),
		"gitHistory":      property("Read commit history through Git or the built-in backend."),
		"worktree":        property("Create a linked worktree through Git or the built-in backend."),
		"acp":             property("Custom ACP commands are unknown unless blocked by the host."),
		"cursor":          property("Default Cursor preset (agent or cursor-agent), not a custom command."),
		"pi":              property("Default Pi CLI executable (pi)."),
		"providerLogin":   property("HTTP provider sign-in routes. Each destination still needs consent."),
		"hostCredentials": property("Host-managed credential storage, not a claim about persistence or saved keys."),
		"remoteForward":   property("Caller eligibility for managed remote forwarding. The route and X-Coddy-Remote header are checked separately."),
		"sessionZip":      property("Import and export a single session ZIP."),
		"projectZip":      property("Import and export an entire project with sessions."),
		"attention":       property("Read the node's attention snapshot."),
	}
	return map[string]any{
		"type": "object", "properties": props,
		"description": "Advisory states on the responding node, not client file picker, save or share actions. Missing entries and unrecognized values mean unknown. Read again on target change or reconnect. Each operation enforces its own authorization.",
	}
}
