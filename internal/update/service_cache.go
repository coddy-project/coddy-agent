package update

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode"

	"github.com/EvilFreelancer/coddy-agent/internal/platform"
)

const maxReleaseNotes = 64 << 10

type releaseCache struct {
	Source    string    `json:"source"`
	CheckedAt time.Time `json:"checked_at"`
	Latest    string    `json:"latest"`
	Notes     string    `json:"notes"`
}

var noteControls = strings.NewReplacer(
	"\r\n", "\n", "\t", "    ",
	"\u009b", "\x1b[", "\u009d", "\x1b]", "\u009c", "\x1b\\",
)

func releaseNotes(body string) string {
	body = platform.StripANSI(noteControls.Replace(body))
	body = strings.Map(func(r rune) rune {
		if r != '\n' && (unicode.IsControl(r) || unicode.Is(unicode.Cf, r)) {
			return -1
		}
		return r
	}, body)
	if len(body) > maxReleaseNotes {
		head, _ := platform.SplitPartialRune([]byte(body[:maxReleaseNotes]))
		body = string(head)
	}
	return strings.TrimSpace(body)
}

func (s *Service) readCache() (string, string, time.Time, bool) {
	if s.cachePath == "" {
		return "", "", time.Time{}, false
	}
	info, err := os.Lstat(s.cachePath)
	if err != nil || !info.Mode().IsRegular() {
		return "", "", time.Time{}, false
	}
	f, err := os.Open(s.cachePath)
	if err != nil {
		return "", "", time.Time{}, false
	}
	defer func() { _ = f.Close() }()
	var entry releaseCache
	if err := json.NewDecoder(io.LimitReader(f, 8*maxReleaseNotes)).Decode(&entry); err != nil {
		return "", "", time.Time{}, false
	}
	age := time.Since(entry.CheckedAt)
	if entry.Source != s.opts.APIBase || age < 0 || age >= checkInterval || !stableVersion.MatchString(entry.Latest) {
		return "", "", time.Time{}, false
	}
	return strings.TrimPrefix(entry.Latest, "v"), releaseNotes(entry.Notes), entry.CheckedAt.Add(checkInterval), true
}

func (s *Service) saveCache(latest, notes string) time.Time {
	now := time.Now()
	expires := now.Add(checkInterval)
	if s.cachePath == "" {
		return expires
	}
	entry := releaseCache{Source: s.opts.APIBase, CheckedAt: now, Latest: latest, Notes: notes}
	// The cache is advisory, so a read-only home must not break checks or installs.
	if data, err := json.Marshal(entry); err == nil {
		if err := os.MkdirAll(filepath.Dir(s.cachePath), 0o700); err == nil {
			_, _ = platform.WritePrivateFileReplacing(s.cachePath, data)
		}
	}
	return expires
}
