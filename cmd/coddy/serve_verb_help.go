package main

// The usage text of `coddy serve install` and `coddy serve uninstall`, one text
// for every platform. The verb registers the service of whichever system it
// runs on, and the two implementations take different arguments; the text says
// that rather than letting one platform's shape stand in for the other's. The
// CLI reference (docs/reference/cli.md) is generated from one binary and must
// read the same wherever it is generated - a platform-specific screen here had
// `make docs` write a different page on Windows and on Linux.

const serveInstallUsage = `Usage: coddy serve install
Check the configuration and register the serve service of this binary, then start it (Windows: the SCM service, from an elevated shell; --home and --config name the paths the registration stores; Linux: the systemd user service in ~/Coddy).
`

const serveUninstallUsage = `Usage: coddy serve uninstall
Stop and remove the serve service install wrote; the agent home and ~/Coddy are kept (Windows: --home and --config name the paths the registration holds, and the service goes only when its registered executable matches this binary; Linux: the systemd user unit).
`

// serveVerbUsage answers the usage text of a service verb.
func serveVerbUsage(verb string) string {
	if verb == "uninstall" {
		return serveUninstallUsage
	}
	return serveInstallUsage
}
