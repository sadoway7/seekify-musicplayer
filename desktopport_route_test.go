package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"musicapp/internal/handlers"
)

// The desktop port endpoints stay 404 in server/Docker builds (nil Func),
// refuse LAN clients on save, validate the range, and persist via the hook.
func TestDesktopPortRoutes(t *testing.T) {
	var saved string
	handlers.DesktopPortSaveFunc = func(port string) error { saved = port; return nil }
	t.Cleanup(func() { handlers.DesktopPortSaveFunc = nil })

	mux := http.NewServeMux()
	registerRoutes(mux)

	// GET works when wired.
	req := httptest.NewRequest(http.MethodGet, "/api/desktop/port", nil)
	req.Host = "localhost:8081"
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/desktop/port = %d, want 200", rec.Code)
	}

	// POST localhost: good port saves, bad port 400s.
	post := func(body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodPost, "/api/desktop/port", strings.NewReader(body))
		r.Host = "localhost:8081"
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, r)
		return rec
	}
	if rec := post(`{"port":9090}`); rec.Code != http.StatusOK || saved != "9090" {
		t.Errorf("POST good port = %d saved=%q, want 200/9090", rec.Code, saved)
	}
	if rec := post(`{"port":80}`); rec.Code != http.StatusBadRequest {
		t.Errorf("POST port 80 = %d, want 400", rec.Code)
	}

	// POST from the LAN is refused even with a valid port.
	r := httptest.NewRequest(http.MethodPost, "/api/desktop/port", strings.NewReader(`{"port":9090}`))
	r.Host = "192.168.1.50:8081"
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, r)
	if rec.Code != http.StatusForbidden {
		t.Errorf("POST from LAN = %d, want 403", rec.Code)
	}

	// Server/Docker builds: nil Func → 404 on both verbs.
	handlers.DesktopPortSaveFunc = nil
	for _, m := range []string{http.MethodGet, http.MethodPost} {
		req := httptest.NewRequest(m, "/api/desktop/port", strings.NewReader(`{"port":9090}`))
		req.Host = "localhost:8081"
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusNotFound {
			t.Errorf("%s /api/desktop/port with nil Func = %d, want 404", m, rec.Code)
		}
	}
}

// Restart belongs to whoever is at the machine, 404s in server builds.
func TestWindowRestartRoute(t *testing.T) {
	calls := 0
	handlers.WindowRestartFunc = func() { calls++ }
	t.Cleanup(func() { handlers.WindowRestartFunc = nil })

	mux := http.NewServeMux()
	registerRoutes(mux)

	r := httptest.NewRequest(http.MethodPost, "/api/window/restart", nil)
	r.Host = "localhost:8081"
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, r)
	if rec.Code != http.StatusOK || calls != 1 {
		t.Errorf("POST /api/window/restart localhost = %d calls=%d, want 200/1", rec.Code, calls)
	}

	r = httptest.NewRequest(http.MethodPost, "/api/window/restart", nil)
	r.Host = "192.168.1.50:8081"
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, r)
	if rec.Code != http.StatusForbidden {
		t.Errorf("POST /api/window/restart from LAN = %d, want 403", rec.Code)
	}
}
