package handlers

import (
	"net"
	"net/http"
	"os"
	"strings"
)

// DesktopURLHandler answers the desktop shell (localhost callers only) with
// the LAN address of the web UI, so users can open or route to it from other
// devices. Remote clients have no meaningful answer — 404 — which keeps LAN
// address display out of the browser UI for everyone else.
func DesktopURLHandler(w http.ResponseWriter, r *http.Request) {
	host, _, err := net.SplitHostPort(r.Host)
	if err != nil {
		host = r.Host
	}
	switch strings.ToLower(strings.Trim(host, "[]")) {
	case "localhost", "127.0.0.1", "::1":
	default:
		http.NotFound(w, r)
		return
	}
	port := os.Getenv("PORT")
	if port == "" {
		port = "8081"
	}
	if ip := lanIPv4(); ip != "" {
		writeJSON(w, map[string]string{"url": "http://" + ip + ":" + port})
		return
	}
	writeJSON(w, map[string]string{"url": "http://localhost:" + port})
}

// lanIPv4 picks a user-facing LAN IPv4: a 192.168.x.x address first, then
// any other private-range address (10.x, 172.16-31.x), else "".
// shortcut: first 192.168.* wins, so multi-NIC machines (VMware etc.) may
// surface a virtual adapter; upgrade when someone reports a wrong address.
func lanIPv4() string {
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return ""
	}
	fallback := ""
	for _, a := range addrs {
		ipnet, ok := a.(*net.IPNet)
		if !ok || ipnet.IP.To4() == nil || ipnet.IP.IsLoopback() || ipnet.IP.IsLinkLocalUnicast() {
			continue
		}
		ip := ipnet.IP.To4()
		s := ip.String()
		if strings.HasPrefix(s, "192.168.") {
			return s
		}
		if fallback == "" && (strings.HasPrefix(s, "10.") || (ip[0] == 172 && ip[1] >= 16 && ip[1] <= 31)) {
			fallback = s
		}
	}
	return fallback
}
