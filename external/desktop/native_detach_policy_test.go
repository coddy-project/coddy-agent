//go:build desktop

package desktop

import "testing"

func TestNativeDetachPopup(t *testing.T) {
	const shellURL = "http://127.0.0.1:12345/desktop/"
	const detached = shellURL + "#detached"
	for _, tt := range []struct {
		name, source, current, target string
		mainFrame, want               bool
	}{
		{"launcher opens detached shell", shellURL, shellURL, detached, true, true},
		{"detached shell opens another", detached, detached, detached, true, true},
		{"chat iframe finds the shell", shellURL, shellURL, detached, false, false},
		{"other page on the same origin", shellURL + "index.html", shellURL, detached, true, false},
		{"another top-level page", shellURL, shellURL + "index.html", detached, true, false},
		{"other origin", shellURL, shellURL, "http://127.0.0.1:12346/desktop/#detached", true, false},
		{"different hash", shellURL, shellURL, shellURL + "#other", true, false},
		{"query", shellURL, shellURL, shellURL + "?#detached", true, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := nativeDetachAllowed(shellURL, tt.source, tt.current, tt.target, tt.mainFrame); got != tt.want {
				t.Fatalf("allow native popup = %v; want %v", got, tt.want)
			}
		})
	}
}
