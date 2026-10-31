package main

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"musicapp/internal/handlers"
)

// Window controls belong to whoever is at the machine (guests included),
// never to LAN clients, and stay 404 in server/Docker builds (nil Func).
func TestWindowRoutesLocalOnly(t *testing.T) {
	handlers.WindowMinimizeFunc = func() {}
	handlers.WindowMaximizeFunc = func() {}
	handlers.WindowCloseFunc = func() {}
	t.Cleanup(func() {
		handlers.WindowMinimizeFunc = nil
		handlers.WindowMaximizeFunc = nil
		handlers.WindowCloseFunc = nil
	})

	mux := http.NewServeMux()
	registerRoutes(mux)

	cases := []struct {
		host string
		want int
	}{
		{"localhost:8081", http.StatusOK},
		{"127.0.0.1:8081", http.StatusOK},
		{"[::1]:8081", http.StatusOK},
		{"192.168.1.50:8081", http.StatusForbidden},
		{"10.0.0.7:8080", http.StatusForbidden},
	}
	for _, path := range []string{"/api/window/minimize", "/api/window/maximize", "/api/window/close"} {
		for _, c := range cases {
			req := httptest.NewRequest(http.MethodPost, path, nil)
			req.Host = c.host
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, req)
			if rec.Code != c.want {
				t.Errorf("POST %s Host %s = %d, want %d", path, c.host, rec.Code, c.want)
			}
		}
	}

	// Server/Docker builds: Funcs nil → 404, regardless of origin.
	handlers.WindowMinimizeFunc = nil
	req := httptest.NewRequest(http.MethodPost, "/api/window/minimize", nil)
	req.Host = "localhost:8081"
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Errorf("POST /api/window/minimize with nil Func = %d, want %d", rec.Code, http.StatusNotFound)
	}
}
