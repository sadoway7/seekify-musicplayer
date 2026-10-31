package main

import (
	"io"
	"log"
	"os"
	"strings"
	"unicode/utf16"
)

// loadDotEnv reads a .env file and exports its keys into the process
// environment WITHOUT overwriting keys already set, so real env vars win.
// Missing file = silent no-op.
//
// ponytail: hand-rolled ~15 lines instead of pulling godotenv; no new dep.
func loadDotEnv(path string) {
	f, err := os.Open(path)
	if err != nil {
		return // missing .env is fine (Docker/CI use real env vars)
	}
	defer f.Close()

	data, err := io.ReadAll(f)
	if err != nil {
		log.Printf("warning: reading .env: %v", err)
		return
	}

	// The NSIS installer writes .env as UTF-16LE (Windows "Unicode" build);
	// detect it by even length + NUL bytes (plain UTF-8 never contains NULs)
	// and decode before line-splitting.
	if len(data)%2 == 0 && strings.ContainsRune(string(data[:min(len(data), 256)]), 0) {
		u16 := make([]uint16, len(data)/2)
		for i := range u16 {
			u16[i] = uint16(data[2*i]) | uint16(data[2*i+1])<<8
		}
		data = []byte(strings.TrimPrefix(string(utf16.Decode(u16)), "\ufeff"))
	}

	for _, raw := range strings.Split(string(data), "\n") {
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		eq := strings.IndexByte(line, '=')
		if eq <= 0 {
			continue
		}
		key := strings.TrimSpace(line[:eq])
		val := strings.TrimSpace(line[eq+1:])
		// strip optional surrounding quotes
		if len(val) >= 2 && (val[0] == '"' || val[0] == '\'') && val[len(val)-1] == val[0] {
			val = val[1 : len(val)-1]
		}
		if _, set := os.LookupEnv(key); !set {
			os.Setenv(key, val)
		}
	}
}
