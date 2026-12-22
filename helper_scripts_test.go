package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// An in-app update replaces only the exe, so the helper scripts it runs must
// travel inside it and be written where the lookups resolve first.
func TestMaterializeScripts(t *testing.T) {
	dir := t.TempDir()
	if err := materializeScripts(dir); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"soulseek_dl.py", "enrich.py"} {
		dst := filepath.Join(dir, "scripts", name)
		want, err := helperScripts.ReadFile("scripts/" + name)
		if err != nil || len(want) == 0 {
			t.Fatalf("%s not embedded: %v", name, err)
		}
		if got, _ := os.ReadFile(dst); string(got) != string(want) {
			t.Errorf("%s: not written", name)
		}

		// The installer's stale copy is what an in-app update leaves behind.
		if err := os.WriteFile(dst, []byte("stale"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := materializeScripts(dir); err != nil {
			t.Fatal(err)
		}
		if got, _ := os.ReadFile(dst); string(got) != string(want) {
			t.Errorf("%s: stale copy not refreshed", name)
		}
	}

	// A matching copy is left alone.
	stamp := filepath.Join(dir, "scripts", "enrich.py")
	old := time.Now().Add(-time.Hour)
	if err := os.Chtimes(stamp, old, old); err != nil {
		t.Fatal(err)
	}
	if err := materializeScripts(dir); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(stamp); err != nil || !info.ModTime().Equal(old) {
		t.Errorf("matching copy was rewritten: %v", err)
	}
}
