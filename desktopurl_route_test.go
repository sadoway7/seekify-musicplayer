package main

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

// The desktop shell fetches /api/desktop/url to show the LAN Web-UI address.
// It must answer localhost callers and 404 everyone else (the address row
// never renders in a remote browser's UI). Guards the host/port unpack order
// in DesktopURLHandler — swapped, the gate compares the port and 404s locals.
func TestDesktopURLLocalhostOnly(t *testing.T) {
	mux := http.NewServeMux()
	registerRoutes(mux)
	mux.HandleFunc("/", http.NotFound)

	req := httptest.NewRequest(http.MethodGet, "/api/desktop/url", nil)
	req.Host = "127.0.0.1:8081"
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/desktop/url (Host 127.0.0.1:8081) = %d, want 200", rec.Code)
	}

	req2 := httptest.NewRequest(http.MethodGet, "/api/desktop/url", nil)
	req2.Host = "192.168.1.50:8081"
	rec2 := httptest.NewRecorder()
	mux.ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusNotFound {
		t.Fatalf("GET /api/desktop/url (remote Host) = %d, want 404", rec2.Code)
	}
}
