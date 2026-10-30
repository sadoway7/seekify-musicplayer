package handlers

import "net/http"

// AppVersion is stamped by the server entrypoint at startup so any client
// (any port, any device) can read the running build's version.
var AppVersion string

// VersionHandler reports the running build version. Open by design: the
// version string is harmless and lets every connected client verify it.
func VersionHandler(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, map[string]string{"version": AppVersion})
}
