package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"unicode"

	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
	"github.com/EvilFreelancer/coddy-agent/internal/sessioncmd"
)

func sessionsImport(out io.Writer, args []string) error {
	for _, arg := range args {
		if arg == "--help" || arg == "-h" {
			_, err := fmt.Fprintf(out, "usage: %s sessions import <archive.zip> [-p|--project NAME_OR_FOLDER] [--sessions-dir DIR]\n", os.Args[0])
			return err
		}
	}
	path, project, root, err := sessioncmd.ParseImportWithSessionsDir(args)
	if err != nil {
		return fmt.Errorf("sessions import: %w", err)
	}
	if root != "" {
		abs, e := filepath.Abs(root)
		if e != nil {
			return e
		}
		if abs != safeArchiveText(abs) {
			return fmt.Errorf("sessions directory contains control characters")
		}
		root = abs
	}
	cwd, err := os.Getwd()
	if err != nil {
		return err
	}
	if !filepath.IsAbs(path) {
		path = filepath.Join(cwd, path)
	}
	f, err := sessioncmd.OpenArchive(path)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	cfg, err := config.LoadFromCLI(config.CLIPaths{})
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}
	store, err := openSessionStore(root, cfg)
	if err != nil {
		return err
	}
	manager := session.NewArchiveStore(cfg, store)
	dest, err := manager.ArchiveImportDestination(context.Background(), cwd, project)
	if err != nil {
		return err
	}
	info, err := manager.ImportSessionArchive(context.Background(), f, dest)
	if err != nil {
		return err
	}
	title := safeArchiveText(info.Title)
	continuation := "coddy cli --session-id " + info.ID
	if root != "" {
		continuation += " --sessions-dir " + shellQuoteForOS(root, runtime.GOOS)
	}
	if _, err = fmt.Fprintf(out, "Imported %s (%s)\nDestination: %s\n", title, info.ID, safeArchiveText(dest.CWD)); err != nil {
		return err
	}
	if project != "" {
		if _, err = fmt.Fprintf(out, "Project: %s\n", safeArchiveText(project)); err != nil {
			return err
		}
	}
	_, err = fmt.Fprintf(out, "Entries: %d\nContinue: %s\n", info.Entries, safeArchiveText(continuation))
	return err
}

func safeArchiveText(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, s)
}

func shellQuoteForOS(s, goos string) string {
	if goos == "windows" {
		return "'" + strings.ReplaceAll(s, "'", "''") + "'"
	}
	return "'" + strings.ReplaceAll(s, "'", "'\\''") + "'"
}
