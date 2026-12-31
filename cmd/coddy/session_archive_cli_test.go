package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSessionArchiveZipInferred(t *testing.T) {
	store, cfg, cwd := sessionsExportFixture(t, "sess_archive")
	var out bytes.Buffer
	if err := sessionsExport(&out, store, cfg, cwd, []string{"sess_archive", "--out", "team.zip"}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(cwd, "team.zip")); err != nil {
		t.Fatal(err)
	}
}

func TestSessionArchiveImportRoundTrip(t *testing.T) {
	store, cfg, cwd := sessionsExportFixture(t, "sess_archive")
	var out bytes.Buffer
	if err := sessionsExport(&out, store, cfg, cwd, []string{"sess_archive", "--out", "team.zip"}); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CODDY_HOME", filepath.Join(t.TempDir(), "home"))
	target := filepath.Join(t.TempDir(), "sessions with spaces")
	out.Reset()
	if err := sessionsImport(&out, []string{filepath.Join(cwd, "team.zip"), "--sessions-dir", target}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "coddy cli --session-id sess_") || !strings.Contains(out.String(), "--sessions-dir '"+target+"'") {
		t.Fatalf("continuation: %s", out.String())
	}
}

func TestSessionArchiveImportHelp(t *testing.T) {
	for _, flag := range []string{"--help", "-h"} {
		var out bytes.Buffer
		if err := sessionsImport(&out, []string{flag}); err != nil {
			t.Fatalf("%s: %v", flag, err)
		}
		for _, want := range []string{"sessions import", "--project", "--sessions-dir"} {
			if !strings.Contains(out.String(), want) {
				t.Fatalf("help %q lacks %q", out.String(), want)
			}
		}
	}
}

func TestSessionArchiveImportProjectSafeOutput(t *testing.T) {
	if os.PathSeparator == '\\' {
		t.Skip("newline filenames are not portable")
	}
	store, cfg, cwd := sessionsExportFixture(t, "sess_archive")
	var out bytes.Buffer
	if err := sessionsExport(&out, store, cfg, cwd, []string{"sess_archive", "--out", "team.zip"}); err != nil {
		t.Fatal(err)
	}
	project := filepath.Join(t.TempDir(), "Team\nfolder")
	if err := os.Mkdir(project, 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CODDY_HOME", filepath.Join(t.TempDir(), "home"))
	out.Reset()
	if err := sessionsImport(&out, []string{"--project=" + project, filepath.Join(cwd, "team.zip"), "--sessions-dir", filepath.Join(t.TempDir(), "sessions")}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "Project: ") || !strings.Contains(out.String(), "Team folder") || strings.Contains(out.String(), "Team\nfolder") {
		t.Fatalf("unsafe or missing project: %q", out.String())
	}
}

func TestArchiveContinuationPowerShellQuote(t *testing.T) {
	if got := shellQuoteForOS(`C:\My Team\O'Brien`, "windows"); got != `'C:\My Team\O''Brien'` {
		t.Fatalf("PowerShell quote = %q", got)
	}
}

func TestSessionArchiveImportProjectOptionForms(t *testing.T) {
	store, cfg, cwd := sessionsExportFixture(t, "sess_archive")
	var out bytes.Buffer
	if err := sessionsExport(&out, store, cfg, cwd, []string{"sess_archive", "--out", "team.zip"}); err != nil {
		t.Fatal(err)
	}
	project := filepath.Join(cwd, "Team")
	if err := os.Mkdir(project, 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CODDY_HOME", filepath.Join(t.TempDir(), "home"))
	archive := filepath.Join(cwd, "team.zip")
	for _, args := range [][]string{{archive, "-p", project}, {"--project=" + project, archive}} {
		out.Reset()
		args = append(args, "--sessions-dir", filepath.Join(t.TempDir(), "sessions"))
		if err := sessionsImport(&out, args); err != nil {
			t.Fatalf("%q: %v", args, err)
		}
		if !strings.Contains(out.String(), "Project: "+project) {
			t.Fatalf("%q: %s", args, out.String())
		}
	}
}

func TestSessionArchiveExportHelp(t *testing.T) {
	var out bytes.Buffer
	if err := sessionsExport(&out, nil, nil, "", []string{"--help"}); err != nil {
		t.Fatal(err)
	}
	_, flags, _ := strings.Cut(out.String(), "\n")
	if !strings.Contains(flags, "jsonl, zip") || !strings.Contains(flags, "required for ZIP") {
		t.Errorf("incomplete ZIP options: %s", flags)
	}
}

func TestSessionArchiveExportSafeOutput(t *testing.T) {
	if os.PathSeparator == '\\' {
		t.Skip("newline filenames are not portable")
	}
	store, cfg, cwd := sessionsExportFixture(t, "sess_archive")
	var out bytes.Buffer
	const name = "Team\nchat.zip"
	if err := sessionsExport(&out, store, cfg, cwd, []string{"sess_archive", "--out", name}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(cwd, name)); err != nil {
		t.Fatal(err)
	}
	if strings.Count(out.String(), "\n") != 1 || !strings.Contains(out.String(), "Team chat.zip") {
		t.Errorf("unsafe export status: %q", out.String())
	}
}
