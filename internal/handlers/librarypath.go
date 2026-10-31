package handlers

import (
	"encoding/json"
	"net/http"
	"path/filepath"
	"strings"

	"musicapp/internal/store"
)

// LibraryPathSetFunc is wired only in the desktop build: it persists a new
// primary music location into .env and restarts the server. nil (server /
// Docker builds) → POST 404; the location is fixed by deployment there.
var LibraryPathSetFunc func(newPath string) error

// LibraryPathHandler → GET {path, extra}. Admin-only: shows where the
// primary library (and any read-only secondary libraries) live on disk.
// POST (desktop build only, localhost-only) points the library at a new
// folder; the desktop wiring restarts the server so it rescans.
func LibraryPathHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodPost {
		if LibraryPathSetFunc == nil {
			http.NotFound(w, r) // not the desktop build
			return
		}
		if !isLocalRequest(r) {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		var body struct {
			Path string `json:"path"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		p := filepath.Clean(strings.TrimSpace(body.Path))
		if !filepath.IsAbs(p) {
			http.Error(w, "path must be an absolute folder path", http.StatusBadRequest)
			return
		}
		if err := LibraryPathSetFunc(p); err != nil {
			http.Error(w, "could not save", http.StatusInternalServerError)
			return
		}
		writeJSON(w, map[string]bool{"ok": true})
		return
	}
	writeJSON(w, map[string]interface{}{"path": store.MusicDir, "extra": store.MusicDirs})
}
