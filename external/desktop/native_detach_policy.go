//go:build desktop

package desktop

func nativeDetachAllowed(shellURL, sourceURL, viewURL, targetURL string, mainFrame bool) bool {
	detachedURL := shellURL + "#detached"
	isShell := func(url string) bool { return url == shellURL || url == detachedURL }
	return mainFrame && targetURL == detachedURL && isShell(sourceURL) && isShell(viewURL)
}
