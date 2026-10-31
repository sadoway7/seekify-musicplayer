package main

import (
	"os"
	"path/filepath"
	"testing"
	"unicode/utf16"
)

// writeUTF16LE encodes s the way NSIS Unicode FileWrite does: UTF-16LE,
// with an optional BOM.
func writeUTF16LE(t *testing.T, s string, bom bool) string {
	t.Helper()
	src := s
	if bom {
		src = "\ufeff" + s
	}
	u := utf16.Encode([]rune(src))
	b := make([]byte, 0, len(u)*2)
	for _, r := range u {
		b = append(b, byte(r), byte(r>>8))
	}
	path := filepath.Join(t.TempDir(), ".env")
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// unsetMUSICDIR clears MUSIC_DIR for the test and restores it afterwards
// (loadDotEnv never overrides existing env vars, so it must start unset).
func unsetMUSICDIR(t *testing.T) {
	t.Helper()
	old, had := os.LookupEnv("MUSIC_DIR")
	os.Unsetenv("MUSIC_DIR")
	t.Cleanup(func() {
		if had {
			os.Setenv("MUSIC_DIR", old)
		} else {
			os.Unsetenv("MUSIC_DIR")
		}
	})
}

func checkMUSICDIR(t *testing.T, path, want string) {
	t.Helper()
	unsetMUSICDIR(t)
	loadDotEnv(path)
	if got := os.Getenv("MUSIC_DIR"); got != want {
		t.Fatalf("MUSIC_DIR = %q, want %q", got, want)
	}
}

func TestLoadDotEnvUTF16LE(t *testing.T) {
	checkMUSICDIR(t, writeUTF16LE(t, "MUSIC_DIR=C:\\Music Rip\r\n", false), `C:\Music Rip`)
}

func TestLoadDotEnvUTF16LEBOM(t *testing.T) {
	checkMUSICDIR(t, writeUTF16LE(t, "MUSIC_DIR=C:\\Music Rip\r\n", true), `C:\Music Rip`)
}

func TestLoadDotEnvPlainASCII(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".env")
	if err := os.WriteFile(path, []byte("MUSIC_DIR=D:\\Plain\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	checkMUSICDIR(t, path, `D:\Plain`)
}

func TestLoadDotEnvDoesNotOverrideExisting(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".env")
	if err := os.WriteFile(path, []byte("MUSIC_DIR=D:\\Other\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("MUSIC_DIR", `E:\RealEnv`)
	loadDotEnv(path)
	if got := os.Getenv("MUSIC_DIR"); got != `E:\RealEnv` {
		t.Fatalf("MUSIC_DIR = %q, want E:\\RealEnv (real env var must win)", got)
	}
}
