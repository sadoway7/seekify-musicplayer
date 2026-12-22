package handlers

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
)

// The desktop build runs with a working directory that has no SPA files;
// SpaHandler must fall back to the embedded FS (SpaFS) on disk misses.
func TestSpaHandlerServesEmbeddedFallbackWhenDiskMisses(t *testing.T) {
	// Empty cwd: nothing on disk.
	t.Chdir(t.TempDir())
	orig := SpaFS
	t.Cleanup(func() { SpaFS = orig })
	SpaFS = fstest.MapFS{
		"index.html":      &fstest.MapFile{Data: []byte("<html><title>Seekify</title></html>")},
		"js/app.js":       &fstest.MapFile{Data: []byte("console.log(1)")},
		"css/unsupported": &fstest.MapFile{Data: []byte("/* chrome */")},
	}

	for path, want := range map[string]string{
		"/":           "<title>Seekify</title>",
		"/index.html": "<title>Seekify</title>",
		"/js/app.js":  "console.log(1)",
	} {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		rec := httptest.NewRecorder()
		SpaHandler(rec, req)
		if rec.Code != http.StatusOK {
			t.Errorf("GET %s = %d, want 200 (body: %s)", path, rec.Code, rec.Body.String())
			continue
		}
		if !strings.Contains(rec.Body.String(), want) {
			t.Errorf("GET %s body missing %q: %s", path, want, rec.Body.String())
		}
	}
}

func TestSpaHandlerMissingWhitelistedAssetFallsBackToIndex(t *testing.T) {
	// Original SPA contract: a whitelisted path with no file on disk serves
	// index.html (200) so client-side routing can render - my restructure
	// briefly broke this; this test pins it.
	t.Chdir(t.TempDir())
	orig := SpaFS
	t.Cleanup(func() { SpaFS = orig })
	SpaFS = fstest.MapFS{"index.html": &fstest.MapFile{Data: []byte("<title>fallback</title>")}} // js/ absent

	req := httptest.NewRequest(http.MethodGet, "/js/missing.js", nil)
	rec := httptest.NewRecorder()
	SpaHandler(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "fallback") {
		t.Errorf("GET /js/missing.js = %d %s; want 200 index fallback", rec.Code, rec.Body.String())
	}
}

func TestSpaHandlerDiskWinsOverEmbed(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	os.WriteFile(dir+"/index.html", []byte("<title>disk wins</title>"), 0o644)
	orig := SpaFS
	t.Cleanup(func() { SpaFS = orig })
	SpaFS = fstest.MapFS{"index.html": &fstest.MapFile{Data: []byte("<title>embed</title>")}}

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	rec := httptest.NewRecorder()
	SpaHandler(rec, req)
	if !strings.Contains(rec.Body.String(), "disk wins") {
		t.Errorf("disk copy must win over embed; got: %s", rec.Body.String())
	}
}

// SpaHandler must clean the request's URL path with path.Clean, never
// filepath.Clean: on Windows the latter yields backslash paths, the whitelist
// matches nothing and every page - "/" included - is a 404. The desktop app
// waited for a 200 that never came and never showed its window, while every
// test here passed on Linux. The property is invisible to a Linux behaviour
// test, so it is asserted on the source.
func TestSpaHandlerDoesNotCleanURLPathsWithFilepath(t *testing.T) {
	src, err := os.ReadFile("handlers.go")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(src), "filepath.Clean(r.URL.Path)") {
		t.Fatal(`SpaHandler cleans the URL path with filepath.Clean; URL paths are slash-separated on every OS - use path.Clean`)
	}
}

// A backslash smuggled into a URL must never reach the disk as a directory
// separator: on Windows "..\.." hidden behind a whitelisted prefix would
// otherwise resolve outside the asset tree once forward-slash paths work.
func TestSpaHandlerRejectsBackslashTraversal(t *testing.T) {
	root := t.TempDir()
	const secret = "TOP-SECRET-MARKER"
	if err := os.WriteFile(filepath.Join(root, "secret.txt"), []byte(secret), 0o644); err != nil {
		t.Fatal(err)
	}
	cwd := filepath.Join(root, "cwd") // secret.txt sits one level above the served directory
	if err := os.Mkdir(cwd, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Chdir(cwd)
	orig := SpaFS
	t.Cleanup(func() { SpaFS = orig })
	SpaFS = fstest.MapFS{"index.html": &fstest.MapFile{Data: []byte("<title>fallback</title>")}}

	for _, urlPath := range []string{"/css/..%5Csecret.txt", "/js/..%5C..%5Csecret.txt", "/..%5Csecret.txt"} {
		req := httptest.NewRequest(http.MethodGet, urlPath, nil)
		rec := httptest.NewRecorder()
		SpaHandler(rec, req)
		if strings.Contains(rec.Body.String(), secret) {
			t.Errorf("GET %s served a file outside the asset tree (status %d)", urlPath, rec.Code)
		}
	}
}
