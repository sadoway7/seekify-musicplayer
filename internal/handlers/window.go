package handlers

import (
	"net"
	"net/http"
	"strings"
)

// Desktop-shell seams. nil in the CLI/Docker build (no window to control —
// routes then 404). Wired by the desktop entrypoint, which owns the
// *application.WebviewWindow.
var (
	WindowMinimizeFunc func()
	WindowMaximizeFunc func()
	WindowCloseFunc    func() // hide to tray — the server keeps running
	WindowRestartFunc  func() // full restart so a new PORT can take effect
)

// isLocalRequest reports whether the request came to a loopback Host. The
// window controls belong to whoever is at the machine (guests included —
// a guest session must still be able to minimize/close), but never to
// LAN clients.
func isLocalRequest(r *http.Request) bool {
	host := r.Host
	if h, _, err := net.SplitHostPort(r.Host); err == nil {
		host = h
	}
	switch strings.ToLower(strings.Trim(host, "[]")) {
	case "localhost", "127.0.0.1", "::1":
		return true
	}
	return false
}

func writeWindowAction(w http.ResponseWriter, r *http.Request, fn func()) {
	if fn == nil {
		http.NotFound(w, r) // not the desktop build
		return
	}
	if !isLocalRequest(r) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	fn()
	writeJSON(w, map[string]bool{"ok": true})
}

// WindowMinimize hides the desktop window to the taskbar.
func WindowMinimize(w http.ResponseWriter, r *http.Request) {
	writeWindowAction(w, r, WindowMinimizeFunc)
}

// WindowMaximize toggles maximize/restore.
func WindowMaximize(w http.ResponseWriter, r *http.Request) {
	writeWindowAction(w, r, WindowMaximizeFunc)
}

// WindowClose hides the window to the tray; playback continues.
func WindowClose(w http.ResponseWriter, r *http.Request) {
	writeWindowAction(w, r, WindowCloseFunc)
}

// WindowRestart restarts the desktop app (server + window) — used after a
// port change so the new port takes effect.
func WindowRestart(w http.ResponseWriter, r *http.Request) {
	writeWindowAction(w, r, WindowRestartFunc)
}
