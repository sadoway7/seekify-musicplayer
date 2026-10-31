package handlers

import (
	"net/http"

	"musicapp/internal/store"
)

// LibraryPathHandler → {path, extra}. Admin-only: shows where the primary
// library (and any read-only secondary libraries) live on disk.
func LibraryPathHandler(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, map[string]interface{}{"path": store.MusicDir, "extra": store.MusicDirs})
}
