package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/workspace"
)

func runWorkspace(args []string) error {
	return runWorkspaceTo(args, os.Stdout)
}

func runWorkspaceTo(args []string, out io.Writer) error {
	const usage = "usage: coddy workspace set --file FILE [--cwd DIR] [--home DIR] | show|forget [--cwd DIR] [--home DIR]"
	if wantsHelp(args) {
		_, err := fmt.Fprintln(out, usage)
		return err
	}
	if len(args) == 0 {
		return errors.New(usage)
	}
	verb := args[0]
	if verb != "set" && verb != "show" && verb != "forget" {
		return fmt.Errorf("unknown workspace subcommand %q", verb)
	}
	fs := flag.NewFlagSet("workspace "+verb, flag.ContinueOnError)
	cwd := fs.String("cwd", "", "project directory")
	home := fs.String("home", "", "agent state directory")
	file := fs.String("file", "", "workspace group JSON file (set only)")
	if err := fs.Parse(args[1:]); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return fmt.Errorf("unexpected argument %q", fs.Arg(0))
	}
	if verb == "set" && strings.TrimSpace(*file) == "" {
		return errors.New("workspace set requires --file")
	}
	if verb != "set" && *file != "" {
		return fmt.Errorf("--file is only valid for workspace set")
	}
	paths, err := config.Resolve(config.CLIPaths{Home: *home, CWD: *cwd})
	if err != nil {
		return err
	}
	switch verb {
	case "set":
		data, err := os.ReadFile(*file)
		if err != nil {
			return fmt.Errorf("read workspace group: %w", err)
		}
		var g workspace.Group
		if err := json.Unmarshal(data, &g); err != nil {
			return fmt.Errorf("parse workspace group: %w", err)
		}
		return workspace.Save(paths.Home, paths.CWD, g)
	case "show":
		g, err := workspace.Load(paths.Home, paths.CWD)
		if err != nil {
			return err
		}
		enc := json.NewEncoder(out)
		enc.SetIndent("", "  ")
		return enc.Encode(g)
	default:
		return workspace.Delete(paths.Home, paths.CWD)
	}
}
