package main

import (
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/EvilFreelancer/coddy-agent/internal/extensions"
)

const extensionHelp = "extensions list | validate ZIP | install ZIP | enable ID SHA256 | disable ID | remove ID | view ID PANEL web|cli on|off|reset"

func runExtensions(args []string) error {
	if len(args) == 0 || wantsHelp(args) || args[0] == "help" {
		fmt.Println(extensionHelp)
		return nil
	}
	cfg, err := loadSkillsConfig()
	if err != nil {
		return err
	}
	return extensionCommand(extensions.NewStore(cfg.Paths.Home), args, os.Stdout)
}
func extensionCommand(s *extensions.Store, args []string, w io.Writer) error {
	bad := fmt.Errorf("usage: %s", extensionHelp)
	var writeErr error
	printLine := func(format string, values ...any) {
		if writeErr == nil {
			_, writeErr = fmt.Fprintf(w, format, values...)
		}
	}
	show := func(e extensions.Entry) {
		printLine("%s %s enabled=%t sha256=%s permissions=%s\n", e.ID, strings.ToValidUTF8(fmt.Sprintf("%q", e.Version), "?"), e.Enabled, e.SHA256, strings.Join(e.Permissions, ","))
	}
	if len(args) == 0 {
		return bad
	}
	switch args[0] {
	case "validate", "install":
		if len(args) != 2 {
			return bad
		}
		f, err := os.Open(args[1])
		if err != nil {
			return err
		}
		defer func() { _ = f.Close() }()
		data, err := io.ReadAll(io.LimitReader(f, extensions.MaxArchive+1))
		if err != nil {
			return err
		}
		var e extensions.Entry
		if args[0] == "install" {
			e, err = s.Install(data)
		} else {
			e, err = extensions.ValidateArchive(data)
		}
		if err == nil {
			show(e)
			return writeErr
		}
		return err
	case "list":
		if len(args) != 1 {
			return bad
		}
		rows, err := s.List()
		if err != nil {
			return err
		}
		prefs, err := s.ViewPreferences()
		if err != nil {
			return err
		}
		for _, e := range rows {
			show(e)
			if e.Views != nil {
				target := func(t extensions.ViewTarget) {
					printLine("  %s web=%t cli=%t\n", t.ID, prefs.Visible(e.ID, t, "web"), prefs.Visible(e.ID, t, "cli"))
				}
				for _, p := range e.Views.Panels {
					target(p.ViewTarget)
				}
				for _, r := range e.Views.Recommendations {
					target(r.ViewTarget)
				}
			}
		}
		return writeErr
	case "enable":
		if len(args) != 3 {
			return bad
		}
		_, err := s.SetEnabled(args[1], args[2], true)
		return err
	case "remove":
		if len(args) != 2 {
			return bad
		}
		return s.Remove(args[1])
	case "disable", "view":
		if args[0] == "disable" && len(args) != 2 || args[0] == "view" && len(args) != 5 {
			return bad
		}
		rows, err := s.List()
		if err != nil {
			return err
		}
		for _, e := range rows {
			if e.ID != args[1] {
				continue
			}
			if args[0] == "disable" {
				_, err = s.SetEnabled(e.ID, e.SHA256, false)
				return err
			}
			var setting *bool
			switch args[4] {
			case "on", "off":
				v := args[4] == "on"
				setting = &v
			case "reset":
			default:
				return bad
			}
			return s.SetViewPreference(e.ID, e.SHA256, args[2], args[3], setting)
		}
		return extensions.ErrUnavailable
	}
	return bad
}
