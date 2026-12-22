//go:build windows

package handlers

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
)

// The desktop build runs from %APPDATA%\Seekify with no SPA on disk and shows
// its window only once "/" answers 200. With filepath.Clean the URL "/" became
// "\" here, nothing matched the whitelist, every page was a 404, and the
// Windows app never opened. Same requests as the Linux test — on the OS where
// the bug lived.
func TestSpaHandlerServesPagesOnWindows(t *testing.T) {
	t.Chdir(t.TempDir())
	orig := SpaFS
	t.Cleanup(func() { SpaFS = orig })
	SpaFS = fstest.MapFS{
		"index.html": &fstest.MapFile{Data: []byte("<html><title>Seekify</title></html>")},
		"js/app.js":  &fstest.MapFile{Data: []byte("console.log(1)")},
		"css/x.css":  &fstest.MapFile{Data: []byte("body{}")},
	}

	for urlPath, want := range map[string]string{
		"/":           "<title>Seekify</title>",
		"/index.html": "<title>Seekify</title>",
		"/js/app.js":  "console.log(1)",
		"/css/x.css":  "body{}",
	} {
		req := httptest.NewRequest(http.MethodGet, urlPath, nil)
		rec := httptest.NewRecorder()
		SpaHandler(rec, req)
		if rec.Code != http.StatusOK {
			t.Errorf("GET %s = %d, want 200 (body: %s)", urlPath, rec.Code, rec.Body.String())
			continue
		}
		if !strings.Contains(rec.Body.String(), want) {
			t.Errorf("GET %s body missing %q: %s", urlPath, want, rec.Body.String())
		}
	}
}
