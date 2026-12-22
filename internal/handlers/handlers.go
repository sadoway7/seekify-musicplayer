package handlers

import (
	"bytes"
	"encoding/json"
	"fmt"
	htmlpkg "html"
	"io/fs"
	"log"
	"mime"
	"musicapp/internal/hideexec"
	"musicapp/internal/musicbrainz"
	"musicapp/internal/scanner"
	"musicapp/internal/store"
	"net/http"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"
)

// assetVersion is stamped once at process start. Because the container
// restarts on every deploy, every redeploy gets a fresh value, which the
// server injects into all ?v= asset URLs in index.html. This auto-busts the
// browser cache for JS/CSS on every deploy without manual version bumps.
// ponytail: timestamp-not-content-hash; busts on every restart (harmless)
// rather than tracking file mtimes, which are unreliable inside Docker.
var assetVersion = time.Now().Format("20060102150405")

var assetVerRe = regexp.MustCompile(`([?&]v=)[0-9A-Za-z]+`)

// bustAssetVersions rewrites every ?v=… / &v=… in index.html to the current
// assetVersion so browsers fetch fresh JS/CSS after each deploy.
func bustAssetVersions(html []byte) []byte {
	return assetVerRe.ReplaceAll(html, []byte("${1}"+assetVersion))
}

// writeJSON sets the Content-Type and encodes v as JSON to w. Replaces the
// repeated w.Header().Set("Content-Type","application/json") + json.NewEncoder(w).Encode(v) pair.
func writeJSON(w http.ResponseWriter, v interface{}) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(v)
}

// writeJSONError writes a status code and a {"error": msg} JSON body.
func writeJSONError(w http.ResponseWriter, status int, msg string) {
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(map[string]string{"error": msg})
}

// ytDlpSem caps concurrent ad-hoc yt-dlp invocations spawned by HTTP handlers
// (URL resolve, search, cookie extract). Without it, a single request that
// pastes 20 URLs spawns 20 yt-dlp processes at once.
var ytDlpSem = make(chan struct{}, 3)

func ScanHandler(w http.ResponseWriter, r *http.Request) {
	stats := scanner.ScanMusicDir(store.MusicDir)

	// Scan additional media directories
	for prefix, dir := range store.MusicDirs {
		if prefix == "" {
			continue
		}
		mediaStats := scanner.ScanMusicDirWithPrefix(dir, prefix)
		stats.Scanned += mediaStats.Scanned
		stats.Added += mediaStats.Added
		stats.Removed += mediaStats.Removed
	}

	musicbrainz.ApplyApprovedMatches()
	scanner.AutoSortMusic()
	scanner.ExtractEmbeddedCovers()
	log.Printf("Scan complete: %d scanned, %d added, %d removed", stats.Scanned, stats.Added, stats.Removed)

	store.SafeGo("fetch-covers", func() { musicbrainz.FetchMissingCovers() })
	store.SafeGo("fetch-artist-art", func() { musicbrainz.FetchMissingArtistArt() })

	writeJSON(w, stats)
}

func OpenBrowser(url string) {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = hideexec.Command("open", url)
	case "windows":
		cmd = hideexec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	default:
		cmd = hideexec.Command("xdg-open", url)
	}
	cmd.Start()
}

// SpaFS is the embedded SPA fallback (set by the server entrypoint; nil in
// unit tests that only exercise disk behavior). Disk files always win;
// this serves the UI when the working directory has no SPA on disk - the
// Windows desktop build, which chdirs to %APPDATA%\Seekify.
var SpaFS fs.FS

// readIndexHTML returns index.html bytes: disk first, embedded fallback.
func readIndexHTML() ([]byte, error) {
	if html, err := os.ReadFile(filepath.Join(".", "index.html")); err == nil {
		return html, nil
	}
	if SpaFS != nil {
		return fs.ReadFile(SpaFS, "index.html")
	}
	return nil, os.ErrNotExist
}

// serveEmbedded serves path (like "/js/app.js") from SpaFS with the same
// content-type/cache logic as the disk path. Returns false when not embedded.
func serveEmbedded(w http.ResponseWriter, r *http.Request, path string) bool {
	if SpaFS == nil {
		return false
	}
	name := strings.TrimPrefix(path, "/")
	data, err := fs.ReadFile(SpaFS, name)
	if err != nil {
		return false
	}
	ext := filepath.Ext(name)
	if ct := mime.TypeByExtension(ext); ct != "" {
		w.Header().Set("Content-Type", ct)
	}
	if ext == ".html" {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache, no-store, must-revalidate")
		w.Write(bustAssetVersions(data))
		return true
	}
	if ext == ".js" || ext == ".css" {
		if r.URL.Query().Get("v") != "" && r.URL.Query().Get("v") == assetVersion {
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		} else {
			w.Header().Set("Cache-Control", "no-cache")
		}
	}
	http.ServeContent(w, r, name, time.Time{}, bytes.NewReader(data))
	return true
}

func SpaHandler(w http.ResponseWriter, r *http.Request) {
	// A URL path is slash-separated on every OS. filepath.Clean turns "/" into
	// "\" on Windows: nothing below matched, every page was a 404, and the
	// desktop app - which waits for a 200 on "/" - never showed its window.
	urlPath := path.Clean(r.URL.Path)
	if urlPath == "/" {
		urlPath = "/index.html"
	}

	q := r.URL.Query()
	playlistID := q.Get("playlist")
	trackID := q.Get("play")
	albumID := q.Get("album")
	artistName := q.Get("artist")

	if playlistID != "" || trackID != "" || albumID != "" || artistName != "" {
		html, err := readIndexHTML()
		if err != nil {
			http.NotFound(w, r)
			return
		}

		var ogTitle, ogDesc, ogImage string
		host := "http://" + r.Host
		if r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https" {
			host = "https://" + r.Host
		}
		ogURL := host + r.URL.RequestURI()

		if playlistID != "" {
			p := store.DbFindPlaylistByID(playlistID)
			if p != nil {
				ogTitle = p.Name + " - Seekify Playlist"
				ogDesc = fmt.Sprintf("%d tracks. Private Music Library.", len(p.TrackIDs))
			} else {
				ogTitle = "Seekify Playlist"
				ogDesc = "Private Music Library."
			}
		} else if trackID != "" {
			t := store.GetTrack(trackID)
			if t == nil {
				t = store.DbGetTrackByID(trackID)
			}
			if t != nil {
				ogTitle = t.Artist + " - " + t.Title
				ogDesc = "Private Music Library."
				if t.AlbumID != "" {
					ogImage = host + "/api/cover/" + t.AlbumID + "?size=300"
				}
			} else {
				ogTitle = "Seekify"
				ogDesc = "Private Music Library."
			}
		} else if albumID != "" {
			a := store.GetAlbum(albumID)
			if a == nil {
				a = store.DbGetAlbumByID(albumID)
			}
			if a != nil {
				ogTitle = a.Artist + " - " + a.Name
				ogDesc = fmt.Sprintf("%d tracks. Private Music Library.", a.TrackCount)
				ogImage = host + "/api/cover/" + albumID + "?size=300"
			} else {
				ogTitle = "Seekify"
				ogDesc = "Private Music Library."
			}
		} else if artistName != "" {
			ogTitle = artistName + " - Seekify"
			ogDesc = "Private Music Library."
		}

		ogTags := "\n<meta property=\"og:title\" content=\"" + htmlpkg.EscapeString(ogTitle) + "\">"
		ogTags += "\n<meta property=\"og:description\" content=\"" + htmlpkg.EscapeString(ogDesc) + "\">"
		ogTags += "\n<meta property=\"og:url\" content=\"" + htmlpkg.EscapeString(ogURL) + "\">"
		ogTags += "\n<meta property=\"og:type\" content=\"music.playlist\">"
		if ogImage != "" {
			ogTags += "\n<meta property=\"og:image\" content=\"" + htmlpkg.EscapeString(ogImage) + "\">"
		}
		ogTags += "\n<meta name=\"twitter:card\" content=\"summary\">"
		ogTags += "\n<meta name=\"twitter:title\" content=\"" + htmlpkg.EscapeString(ogTitle) + "\">"
		ogTags += "\n<meta name=\"twitter:description\" content=\"" + htmlpkg.EscapeString(ogDesc) + "\">"
		if ogImage != "" {
			ogTags += "\n<meta name=\"twitter:image\" content=\"" + htmlpkg.EscapeString(ogImage) + "\">"
		}

		htmlStr := string(bustAssetVersions(html))
		htmlStr = strings.Replace(htmlStr, "</title>", "</title>"+ogTags, 1)

		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache, no-store, must-revalidate")
		w.Write([]byte(htmlStr))
		return
	}

	// ponytail: static-asset whitelist - blocks /data/, /.env, /vendor/, etc.
	// Root-level PNGs (icon.png, favicon-*.png, apple-touch-icon.png, icon-192.png)
	// are allowed; nested PNGs under /data/ etc. are not (no "/" in path).
	isRootPng := strings.HasSuffix(urlPath, ".png") && !strings.Contains(strings.TrimPrefix(urlPath, "/"), "/")
	allowed := urlPath == "/index.html" ||
		urlPath == "/favicon.ico" || urlPath == "/manifest.webmanifest" || isRootPng ||
		strings.HasPrefix(urlPath, "/css/") || strings.HasPrefix(urlPath, "/js/") ||
		strings.HasPrefix(urlPath, "/img/") || strings.HasPrefix(urlPath, "/assets/") ||
		strings.HasPrefix(urlPath, "/extension/")
	if !allowed {
		http.NotFound(w, r)
		return
	}

	// Localize makes the OS path and refuses anything that is not a plain
	// relative slash path - a backslash on Windows included, which would
	// otherwise resolve ".." segments hidden behind the whitelisted prefix.
	fullPath, err := filepath.Localize(strings.TrimPrefix(urlPath, "/"))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	info, err := os.Stat(fullPath)
	if err != nil || info.IsDir() {
		// No disk copy: embedded SPA first (desktop build), then the SPA
		// route fallback - serve index.html so client-side routing renders
		// for whitelisted paths whose file simply isn't on disk.
		if serveEmbedded(w, r, urlPath) {
			return
		}
		html, err := readIndexHTML()
		if err == nil {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Header().Set("Cache-Control", "no-cache, no-store, must-revalidate")
			w.Write(bustAssetVersions(html))
			return
		}
		http.NotFound(w, r)
		return
	}
	ext := filepath.Ext(fullPath)
	if ct := mime.TypeByExtension(ext); ct != "" {
		w.Header().Set("Content-Type", ct)
	}
	// HTML entry points get their ?v= params rewritten to this deploy's
	// assetVersion so browsers pick up fresh JS/CSS after every deploy
	// (and so those busted URLs can be cached immutably). Root "/" serves
	// through here as /index.html - previously it went out with the
	// hardcoded v= values from the file on disk.
	if ext == ".html" {
		if b, err := os.ReadFile(fullPath); err == nil {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Header().Set("Cache-Control", "no-cache, no-store, must-revalidate")
			w.Write(bustAssetVersions(b))
			return
		}
	}
	// ponytail: Safari caches JS/CSS aggressively; force revalidation.
	// Exception: a ?v= matching this process's assetVersion is a
	// per-deploy-busted URL - cache it immutably (saves 21 revalidation
	// round trips per app open). Hardcoded v= values in admin
	// never match and stay no-cache, so they can't go stale.
	if ext == ".js" || ext == ".css" {
		if r.URL.Query().Get("v") != "" && r.URL.Query().Get("v") == assetVersion {
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		} else {
			w.Header().Set("Cache-Control", "no-cache")
		}
	}
	http.ServeFile(w, r, fullPath)
}
