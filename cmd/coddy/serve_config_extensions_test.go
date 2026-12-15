package main

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/extensions"
)

func TestInstallConfiguredExtensionsUsesConfigRelativePathsAndEnablement(t *testing.T) {
	root := t.TempDir()
	first := extArchive(t, "first", "export function activate() {}")
	second := extArchive(t, "second", "export function activate() {}")
	if err := os.MkdirAll(filepath.Join(root, "packages"), 0o700); err != nil {
		t.Fatal(err)
	}
	firstPath := extFile(t, filepath.Join(root, "packages"), "first.zip", first)
	extFile(t, filepath.Join(root, "packages"), "second.zip", second)
	cfg := &config.Config{Paths: config.Paths{ConfigPath: filepath.Join(root, "config.yaml")}}
	cfg.Extensions.Packages = []config.ExtensionPackageConfig{{Path: "packages/first.zip"}, {Path: "packages/second.zip", Enabled: new(bool)}}
	var out bytes.Buffer
	installConfiguredExtensions(extensions.NewStore(root), cfg, &out)

	store := extensions.NewStore(root)
	rows, err := store.List()
	if err != nil || len(rows) != 2 {
		t.Fatalf("rows %+v, %v", rows, err)
	}
	byID := map[string]extensions.Entry{}
	for _, row := range rows {
		byID[row.ID] = row
	}
	if !byID["first"].Enabled || byID["second"].Enabled {
		t.Fatalf("enablement: %+v", byID)
	}
	if err := os.WriteFile(firstPath, extArchive(t, "first", "export function changed() {}"), 0o600); err != nil {
		t.Fatal(err)
	}
	installConfiguredExtensions(store, cfg, &out)
	rows, _ = store.List()
	for _, row := range rows {
		if row.ID == "first" && row.SHA256 != extDigest(first) {
			t.Fatalf("a different digest replaced the approved package: %s", row.SHA256)
		}
	}
}

func TestConfiguredExtensionRejectsNonRegularPackage(t *testing.T) {
	root := t.TempDir()
	cfg := &config.Config{Paths: config.Paths{ConfigPath: filepath.Join(root, "config.yaml")}}
	for _, enabled := range []bool{false, true} {
		cfg.Extensions.Packages = []config.ExtensionPackageConfig{{Path: root, Enabled: &enabled}}
		var out bytes.Buffer
		installConfiguredExtensions(extensions.NewStore(t.TempDir()), cfg, &out)
		if !bytes.Contains(out.Bytes(), []byte("regular file")) {
			t.Fatalf("enabled=%v: %s", enabled, out.String())
		}
	}
}
