package main

import (
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/product"
)

const productUsage = `coddy product install /absolute/path/product.json
coddy product run ID serve|desktop [options]
coddy product rollback ID
coddy product export ID
coddy product import ID FILE

Install only a trusted distribution. Installation approves and enables every
listed ZIP with its declared permissions. Use the same install command to
update a stopped product. Rollback restores the previous generation and its
configuration. Export writes portable preferences to stdout.`

func runProduct(args []string) error {
	if len(args) == 1 && (args[0] == "--help" || args[0] == "-h") {
		fmt.Println(productUsage)
		return nil
	}
	if len(args) < 2 {
		return fmt.Errorf("usage: %s", productUsage)
	}
	paths, err := config.Resolve(config.CLIPaths{})
	if err != nil {
		return err
	}
	op, id := args[0], args[1]
	switch {
	case op == "install" && len(args) == 2:
		name, err := product.Install(paths.Home, id)
		if err == nil {
			fmt.Println(name)
		}
		return err
	case op == "rollback" && len(args) == 2:
		return product.Rollback(paths.Home, id)
	case op == "export" && len(args) == 2:
		return product.WithActive(paths.Home, id, func(r product.Release) error {
			b, err := r.Export()
			if err != nil {
				return err
			}
			_, err = fmt.Println(string(b))
			return err
		})
	case op == "import" && len(args) == 3:
		return product.WithActive(paths.Home, id, func(r product.Release) error {
			f, err := os.Open(args[2])
			if err != nil {
				return err
			}
			defer func() { _ = f.Close() }()
			data, err := io.ReadAll(io.LimitReader(f, (256<<10)+1))
			if err != nil {
				return err
			}
			return r.Import(data)
		})
	case op == "run" && len(args) >= 3 && (args[2] == "serve" || args[2] == "desktop"):
		return product.WithActive(paths.Home, id, func(r product.Release) error {
			for _, arg := range args[3:] {
				key, _, _ := strings.Cut(strings.TrimLeft(arg, "-"), "=")
				if key == "home" || key == "config" {
					return fmt.Errorf("product owns its home and config")
				}
			}
			stop := r.Bind()
			defer stop()
			opts := append([]string{"--home", r.Home, "--config", r.ConfigPath()}, args[3:]...)
			if args[2] == "desktop" {
				return runDesktop(opts)
			}
			return runServe(opts)
		})
	}
	return fmt.Errorf("usage: %s", productUsage)
}
