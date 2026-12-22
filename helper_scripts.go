package main

import (
	"bytes"
	"embed"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

// The helper scripts ship inside the exe for the same reason the SPA does:
// an in-app update swaps only the exe and never refreshes the scripts folder
// the installer wrote, so a script fix would never arrive that way (the
// 1.1.17 Soulseek fix stayed broken on every in-app-updated install).
//
//go:embed scripts/soulseek_dl.py scripts/enrich.py
var helperScripts embed.FS

// materializeScripts writes this build's helper scripts into dir/scripts,
// which the lookups resolve before the copies beside the exe, and skips any
// copy that already matches.
func materializeScripts(dir string) error {
	entries, err := fs.ReadDir(helperScripts, "scripts")
	if err != nil {
		return err
	}
	for _, e := range entries {
		want, err := helperScripts.ReadFile("scripts/" + e.Name())
		if err != nil {
			return err
		}
		dst := filepath.Join(dir, "scripts", e.Name())
		if have, err := os.ReadFile(dst); err == nil && bytes.Equal(have, want) {
			continue
		}
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(dst, want, 0o644); err != nil {
			return fmt.Errorf("write %s: %w", dst, err)
		}
	}
	return nil
}
