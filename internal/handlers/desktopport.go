package handlers

import (
	"encoding/json"
	"net/http"
	"os"
	"strconv"
)

// DesktopPortSaveFunc persists a new PORT into the desktop .env. nil in the
// CLI/Docker build - the routes then 404 (same seam pattern as window.go).
// The desktop entrypoint wires it to desktopconfig.AppendEnvVar; the caller
// then hits /api/window/restart to apply the new port.
var DesktopPortSaveFunc func(port string) error

func currentPort() string {
	if p := os.Getenv("PORT"); p != "" {
		return p
	}
	return "8081"
}

// DesktopPortHandler reports the port the local server listens on (GET) and
// validates + persists a new one (POST). Save is localhost-only, like the
// window controls: whoever is at the machine may change it, LAN may not.
func DesktopPortHandler(w http.ResponseWriter, r *http.Request) {
	if DesktopPortSaveFunc == nil {
		http.NotFound(w, r) // not the desktop build
		return
	}
	switch r.Method {
	case http.MethodGet:
		writeJSON(w, map[string]string{"port": currentPort()})
	case http.MethodPost:
		if !isLocalRequest(r) {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		var body struct {
			Port int `json:"port"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		if body.Port < 1024 || body.Port > 65535 {
			http.Error(w, "port must be between 1024 and 65535", http.StatusBadRequest)
			return
		}
		if err := DesktopPortSaveFunc(strconv.Itoa(body.Port)); err != nil {
			http.Error(w, "could not save", http.StatusInternalServerError)
			return
		}
		writeJSON(w, map[string]bool{"ok": true})
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}
