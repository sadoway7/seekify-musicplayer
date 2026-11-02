package main

import (
	"compress/gzip"
	"flag"
	"fmt"
	"io"
	"log"
	"musicapp/internal/artcache"
	"musicapp/internal/auth"
	"musicapp/internal/downloads"
	"musicapp/internal/handlers"
	"musicapp/internal/models"
	"musicapp/internal/musicbrainz"
	"musicapp/internal/review"
	"musicapp/internal/scanner"
	"musicapp/internal/store"
	"musicapp/internal/transcode"
	"musicapp/internal/watched"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strconv"
	"strings"
	"sync"
	"time"
)

// wireCrossPackageHooks is THE composition point for cross-package seams.
// These function vars exist only to break import cycles (scanner/review/
// downloads cannot import each other or the handlers package); they are nil
// until wired here and MUST be wired before the server starts serving.
// Library cache invalidation is no longer a seam: store.LibraryVersion is
// called directly by scanner/review.
func wireCrossPackageHooks() {
	downloads.EnrichFunc = handlers.EnrichWithPython
	downloads.TranscodeWarmFunc = handlers.WarmTranscodeCache
	scanner.WakeReviewWorker = review.WakeReviewWorker
	scanner.InsertUncheckedReviews = review.DbInsertUncheckedReviews
	scanner.DeleteReview = review.DbDeleteReview
	scanner.SetReviewStatus = review.DbSetReviewStatus
	scanner.SeedReviewUnchecked = review.DbSeedReviewUnchecked

	// Embedded SPA fallback (disk copies still win where they exist).
	handlers.SpaFS = spaFS
	handlers.AppVersion = Version
}

func recoveryMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if err := recover(); err != nil {
				log.Printf("[PANIC] %s %s — %v", r.Method, r.URL.Path, err)
				http.Error(w, `{"error":"internal server error"}`, http.StatusInternalServerError)
			}
		}()
		next.ServeHTTP(w, r)
	})
}

func loggingMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		// ponytail: skip logging for high-frequency liveness polls
		isPoll := r.URL.Path == "/api/stats"
		if strings.HasPrefix(r.URL.Path, "/api/") && !isPoll {
			log.Printf("[http] %s %s", r.Method, r.URL.Path)
		}
		next.ServeHTTP(w, r)
		if strings.HasPrefix(r.URL.Path, "/api/") && !isPoll {
			log.Printf("[http] %s %s — %s", r.Method, r.URL.Path, time.Since(start))
		}
	})
}

type gzipResponseWriter struct {
	http.ResponseWriter
	io.Writer
}

func (g *gzipResponseWriter) Write(b []byte) (int, error) {
	if g.Header().Get("Content-Type") == "" {
		g.Header().Set("Content-Type", http.DetectContentType(b))
	}
	return g.Writer.Write(b)
}

// gzipMiddleware compresses /api/ JSON responses for clients that accept gzip.
// It deliberately skips binary streams (audio + images) and all non-/api/ paths
// so HTTP Range seeking on audio and Content-Length on static files are unaffected.
func gzipMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := r.URL.Path
		gzipable := strings.HasPrefix(p, "/api/") &&
			!strings.HasPrefix(p, "/api/stream/") &&
			!strings.HasPrefix(p, "/api/cover/") &&
			!strings.HasPrefix(p, "/api/artist-art/") &&
			!strings.HasPrefix(p, "/api/download/") &&
			!strings.HasPrefix(p, "/api/download-job/") &&
			!strings.HasPrefix(p, "/api/preview/")
		if !gzipable || !strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") {
			next.ServeHTTP(w, r)
			return
		}
		w.Header().Set("Content-Encoding", "gzip")
		w.Header().Add("Vary", "Accept-Encoding")
		w.Header().Del("Content-Length")
		gz := gzip.NewWriter(w)
		defer gz.Close()
		next.ServeHTTP(&gzipResponseWriter{ResponseWriter: w, Writer: gz}, r)
	})
}

// runServer starts the whole Seekify server (env, library, workers, HTTP).
// It returns the listening http.Server (so callers can shut it down), a
// channel carrying the ListenAndServe error, and a synchronous startup
// error for pre-listen failures (bad MUSIC_DIR etc.) — the CLI Fatalf's on
// it like it always did; the desktop shows it in a dialog instead of dying
// silently.
// dirFlag is registered at package scope: re-registering flags on a second
// runServer call (desktop port-conflict retry) panics with "flag redefined".
var dirFlag = flag.String("dir", "", "Path to music directory")

// startBackgroundOnce guards watcher/watchdog/scheduler startup so a second
// runServer call (desktop port-conflict retry) never double-starts them —
// the first set is still running.
var startBackgroundOnce sync.Once

func runServer(openBrowserOnStart bool) (*http.Server, <-chan error, error) {
	// Load .env first so every env-based knob (MUSIC_DIR, PORT, ...) sees it.
	// Real env vars still win; missing file is a silent no-op.
	loadDotEnv(".env")

	// Capture logs into a ring buffer for the /api/admin/logs endpoint.
	logBuf := store.InitLogCapture()
	log.SetOutput(io.MultiWriter(os.Stderr, logBuf))

	flag.Parse()

	store.MusicDir = *dirFlag
	if store.MusicDir == "" {
		store.MusicDir = os.Getenv("MUSIC_DIR")
	}
	if store.MusicDir == "" {
		exe, err := os.Executable()
		if err == nil {
			store.MusicDir = filepath.Join(filepath.Dir(exe), "music")
		} else {
			store.MusicDir = "music"
		}
	}
	os.MkdirAll(store.MusicDir, 0755)

	absDir, err := filepath.Abs(store.MusicDir)
	if err != nil {
		return nil, nil, fmt.Errorf("could not resolve music directory path: %v", err)
	}
	store.MusicDir = absDir

	info, err := os.Stat(store.MusicDir)
	if err != nil || !info.IsDir() {
		return nil, nil, fmt.Errorf("music directory does not exist: %s", store.MusicDir)
	}

	// Initialize musicDirs with the primary directory
	store.MusicDirs = map[string]string{"": store.MusicDir}

	// Check for additional media music directory
	mediaDir := os.Getenv("MEDIA_MUSIC_DIR")
	if mediaDir != "" {
		absMedia, err := filepath.Abs(mediaDir)
		if err != nil {
			return nil, nil, fmt.Errorf("could not resolve media music directory path: %v", err)
		}
		mediaInfo, err := os.Stat(absMedia)
		if err != nil || !mediaInfo.IsDir() {
			return nil, nil, fmt.Errorf("media music directory does not exist: %s", absMedia)
		}
		store.MusicDirs["media"] = absMedia
		log.Printf("Media music directory: %s", absMedia)
	}

	store.ReplaceLibrary(make(map[string]*models.Track), make(map[string]*models.Album))
	store.CoverCache = make(map[string][]byte)
	store.CustomCovers = make(map[string]bool)

	store.InitDB(filepath.Join("data", "music.db"))
	_ = os.Setenv("MUSICAPP_MB_RATE_FILE", store.DBPath+".mb-rate")
	store.LoadCustomCovers()
	downloads.InitDownloadTables()
	watched.InitWatchedTables()
	review.InitReviewTables()

	wireCrossPackageHooks()

	// Try loading from DB first
	dbTracks := store.DbLoadTracks()
	dbAlbums := store.DbLoadAlbums()
	if len(dbTracks) > 0 {
		store.ReplaceLibrary(dbTracks, dbAlbums)
		log.Printf("Loaded %d tracks and %d albums from database", store.TrackCount(), store.AlbumCount())
	}

	// Covers and artist art are lazy-loaded from disk on first request

	ytdlp := downloads.FindYtDlp()
	ffmpeg := downloads.FindFfmpeg()
	if ytdlp != "" {
		log.Printf("yt-dlp found: %s", ytdlp)
	} else {
		log.Printf("WARNING: yt-dlp not found — downloads will fail. Install: pip install yt-dlp")
	}
	if ffmpeg != "" {
		log.Printf("ffmpeg found: %s", ffmpeg)
	} else {
		log.Printf("WARNING: ffmpeg not found — audio conversion will fail. Install: apt install ffmpeg")
	}

	go func() {
		defer func() {
			if r := recover(); r != nil {
				log.Printf("[startup] panic recovered: %v\n%s", r, debug.Stack())
			}
		}()

		// Check if file counts match DB — skip full scan if nothing changed.
		// Done here (in the goroutine) rather than in main() so startup is not
		// blocked by a full tree walk on every boot; the DB-loaded library is
		// already available to serve requests immediately.
		needScan := len(dbTracks) == 0
		if !needScan {
			for prefix, dir := range store.MusicDirs {
				if prefix != "" {
					continue
				}
				count := scanner.CountAudioFiles(dir)
				if count != len(dbTracks) {
					log.Printf("Primary dir file count changed (%d in DB vs %d on disk), rescanning", len(dbTracks), count)
					needScan = true
				}
				break
			}
			if !needScan {
				for prefix, dir := range store.MusicDirs {
					if prefix == "" {
						continue
					}
					count := scanner.CountAudioFiles(dir)
					mediaDBCount := 0
					store.View(func(l *store.Library) {
						for _, t := range l.Tracks {
							if strings.HasPrefix(t.FilePath, prefix+":") {
								mediaDBCount++
							}
						}
					})
					if count != mediaDBCount {
						log.Printf("Media dir [%s] file count changed (%d in DB vs %d on disk), rescanning", prefix, mediaDBCount, count)
						needScan = true
					}
					break
				}
			}
		}

		if needScan {
			log.Printf("Scanning music directory: %s", store.MusicDir)
			stats := scanner.ScanMusicDir(store.MusicDir)
			log.Printf("Primary scan complete: %d files found, %d tracks loaded", stats.Scanned, store.TrackCount())

			for prefix, dir := range store.MusicDirs {
				if prefix == "" {
					continue
				}
				log.Printf("Scanning media directory [%s]: %s", prefix, dir)
				mediaStats := scanner.ScanMusicDirWithPrefix(dir, prefix)
				log.Printf("Media scan [%s] complete: %d files found, %d tracks loaded", prefix, mediaStats.Scanned, store.TrackCount())
			}

			store.LibraryVersion.Add(1)
		} else {
			log.Printf("File counts match DB, skipping full scan")
		}

		if pruned := scanner.PruneMissingTracks(); pruned > 0 {
			log.Printf("Pruned %d tracks with missing files", pruned)
		}

		applied := musicbrainz.ApplyApprovedMatches()
		if applied > 0 {
			log.Printf("Applied %d metadata overrides from database", applied)
		}

		scanner.ExtractEmbeddedCovers()
		scanner.PruneSharedDirTracks()
		scanner.PruneTruncatedTracks()
		watched.SyncWatchedPlaylistsToLibrary()
		downloads.RecoverStalledDownloads()
		review.SeedMissingReviewTracks()
		review.CleanupOldReviewFlags()
		review.CleanupOrphanedReviews()
		store.DbCleanupFavorites()
		store.DbCleanupRecent()
		store.DbCleanupPlaylistTracks()

		// Auto-connect Soulseek: if credentials are saved, ensure the share
		// folder is seeded and slsk is enabled. No login test needed — that
		// only matters for first-time setup via the Connect button.
		if u := store.GetSetting("slsk_username", ""); u != "" {
			if p := store.GetSetting("slsk_password", ""); p != "" {
				shareDir := store.SlskShareDir()
				os.MkdirAll(shareDir, 0755)
				if n, err := downloads.SeedSlskShare(shareDir); err != nil {
					log.Printf("[startup] soulseek share seed error: %v", err)
				} else if n > 0 {
					log.Printf("[startup] soulseek: seeded %d files into share folder", n)
				}
				store.SetSetting("slsk_enabled", "true")
				log.Printf("[startup] soulseek: auto-connected as %s", u)
			}
		}

		// Last: warm the AAC cache for pre-existing tracks. Must run after the
		// scan/DB load above — a concurrent fire sees an empty library and
		// burns the once-per-library marker on nothing. The 128k Data Saver
		// backfill chains after it so the two never compete for CPU.
		store.SafeGo("transcode-backfill", func() {
			store.WorkerStart("transcode-backfill")
			defer store.WorkerDone("transcode-backfill", nil)
			handlers.BackfillTranscodeCache()
			handlers.SyncDataSaverAssets()
		})
	}()

	// Register all background workers with the registry so the settings
	// panel can display status and (where possible) trigger them on demand.
	store.RegisterWorker("scanner", "Scans music directories for new/changed files", "Every 30s (configurable)", func() {
		scanner.ForceRescan()
	})
	store.SetWorkerDisplayName("scanner", "New/Change Scanner")
	store.RegisterWorker("cleanup", "Prunes missing/shared/truncated tracks + dedup", "Every 5 min", func() {
		scanner.PruneMissingTracks()
		scanner.PruneSharedDirTracks()
		scanner.PruneTruncatedTracks()
		store.DedupTracks()
	})
	store.RegisterWorker("download-watchdog", "Kills stalled downloads, resets orphaned jobs", "Every 2 min", nil)
	store.RegisterWorker("review", "Flags tracks with missing metadata, duplicates, anomalies", "Every 24h (configurable)", func() {
		review.WakeReviewWorker()
	})
	store.SetWorkerDisplayName("review", "Meta Reviewer")
	store.RegisterWorker("watched-playlists", "Syncs YouTube watched playlists to library", "Every 1 hour (off unless watched_enabled=true)", func() {
		if !store.GetSettingBool("watched_enabled", false) {
			return
		}
		store.SafeGo("watched-refresh-all", func() { watched.RefreshAllWatchedPlaylists() })
	})
	store.RegisterWorker("cover-fetch", "Fetches missing album covers from MusicBrainz", "Startup + every 24h", func() {
		musicbrainz.FetchMissingCovers()
	})
	store.RegisterWorker("integrity-scan", "Decode-checks every track and flags corrupt downloads in Needs Review", "10 min after startup + every 24h", func() {
		review.StartIntegrityScan()
	})
	store.RegisterWorker("artist-art-fetch", "Fetches missing artist art from Deezer", "Startup + every 24h", func() {
		musicbrainz.FetchMissingArtistArt()
	})
	store.RegisterWorker("transcode-prune", "Purges stale/oversized transcode cache entries", "Every 30 min", func() {
		transcode.PruneCache()
	})
	store.RegisterWorker("transcode-backfill", "Warms AAC streaming cache for pre-existing tracks (runs once)", "Startup (once per library)", func() {
		handlers.BackfillTranscodeCache()
	})
	store.RegisterWorker("data-saver", "Prepares Data Saver copies — compact 128k audio for every track, compact WebP for every image; rebuilds stale copies, removes orphans", "Startup + every 6h", func() {
		handlers.SyncDataSaverAssets()
	})

	// A second runServer call (desktop port-conflict retry) must not
	// double-start the watcher, watchdog, schedulers and tickers —
	// the first set is still running (see startBackgroundOnce).
	startBackgroundOnce.Do(func() {
		runWorker := func(name string, body func()) {
			store.SafeGo(name, func() {
				store.WorkerStart(name)
				defer store.WorkerDone(name, nil)
				body()
			})
		}
		runWorker("cover-fetch", func() { musicbrainz.FetchMissingCovers() })
		runWorker("artist-art-fetch", func() { musicbrainz.FetchMissingArtistArt() })
		go scanner.StartWatcher()
		go watched.StartWatchScheduler()
		go downloads.DownloadWatchdog()
		go review.StartReviewScheduler()

		// Scheduled integrity pass: 10 minutes after boot, then daily. This
		// is what catches corrupt downloads automatically — decode-checking
		// every track and flagging failures in Needs Review — instead of
		// waiting for someone to press the scan button. Idempotent: tracks
		// already flagged corrupt_audio are skipped.
		go func() {
			time.Sleep(10 * time.Minute)
			for {
				if store.GetSettingBool("integrity_scan_enabled", true) {
					runWorker("integrity-scan", func() { review.StartIntegrityScan() })
				}
				time.Sleep(24 * time.Hour)
			}
		}()

		// Confess in the logs whether art WebP derivatives will be produced on
		// this deployment (needs an ffmpeg with libwebp; otherwise originals are
		// served and this feature is a silent no-op).
		log.Printf("[artcache] WebP derivatives: %v", artcache.Available())

		// Daily art refresh: the startup fetch is one-shot, and a transient
		// failure at boot (or art enabled later) previously left placeholders
		// until the next restart or manual trigger. Both fetchers have their own
		// overlap guards, so an early run just coalesces.
		go func() {
			t := time.NewTicker(24 * time.Hour)
			for range t.C {
				if store.GetSettingBool("cover_fetch_enabled", true) {
					runWorker("cover-fetch", func() { musicbrainz.FetchMissingCovers() })
				}
				if store.GetSettingBool("artist_art_fetch_enabled", true) {
					runWorker("artist-art-fetch", func() { musicbrainz.FetchMissingArtistArt() })
				}
			}
		}()

		// Cleanup owns its schedule — it previously piggybacked on the watcher
		// tick, so disabling the watcher silently stopped cleanup too.
		go func() {
			t := time.NewTicker(5 * time.Minute)
			for range t.C {
				store.SafeGo("cleanup-tick", func() {
					store.WorkerStart("cleanup")
					defer store.WorkerDone("cleanup", nil)
					scanner.PruneMissingTracks()
					scanner.PruneSharedDirTracks()
					scanner.PruneTruncatedTracks()
					store.DedupTracks()
				})
			}
		}()

		// Transcode cache: purge stale/oversized entries every 30 minutes. The
		// cache lives in data/transcode/ and is keyed by track ID + source mtime,
		// so re-downloaded files invalidate their entry automatically.
		go func() {
			t := time.NewTicker(30 * time.Minute)
			for range t.C {
				store.SafeGo("transcode-prune", func() { transcode.PruneCache() })
			}
		}()

		// Data Saver preparation: one slow background pass on a configurable
		// interval keeps every track's compact audio copy and every image's WebP
		// derivative ready and removes copies whose track was deleted. Never runs
		// in the boot chain above (the library must be loaded before orphan
		// removal is safe). The interval setting is re-read each cycle, so a new
		// value applies after the current sleep.
		go func() {
			for {
				hours := 6
				if n, err := strconv.Atoi(store.GetSetting("data_saver_interval_hours", "6")); err == nil && n >= 1 {
					hours = n
				}
				time.Sleep(time.Duration(hours) * time.Hour)
				store.SafeGo("data-saver-tick", func() {
					handlers.SyncDataSaverAssets()
					transcode.RemoveOrphanCopies()
				})
			}
		}()
	})

	mux := http.NewServeMux()

	registerRoutes(mux)

	var handler http.Handler = mux
	handler = auth.SessionLoad(handler)
	handler = loggingMiddleware(recoveryMiddleware(handler))
	handler = gzipMiddleware(handler)

	mux.HandleFunc("/robots.txt", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Write([]byte("User-agent: *\nDisallow: /\n"))
	})

	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/") {
			http.NotFound(w, r)
			return
		}
		handlers.SpaHandler(w, r)
	})

	port := os.Getenv("PORT")
	if port == "" {
		port = "8081"
	}

	addr := ":" + port
	url := fmt.Sprintf("http://localhost%s", addr)

	log.Printf("Starting server on %s (version %s)", addr, Version)
	log.Printf("Open %s in your browser", url)

	// Containers and headless Linux hosts have no DISPLAY; skip the doomed
	// xdg-open. The darwin (`open`) and windows (`rundll32`) openers don't
	// need DISPLAY, so desktop dev keeps auto-open.
	if openBrowserOnStart && (runtime.GOOS != "linux" || os.Getenv("DISPLAY") != "") {
		store.SafeGo("open-browser", func() {
			time.Sleep(500 * time.Millisecond)
			handlers.OpenBrowser(url)
		})
	}

	// Header-read and idle timeouts shed dead/hung clients. Deliberately no
	// WriteTimeout: synchronous transcodes can legitimately run for minutes
	// and long streams must not be cut off mid-file.
	srv := &http.Server{
		Addr:              addr,
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
	}
	errCh := make(chan error, 1)
	// Bind synchronously so "port already in use" reaches the caller as a
	// return error — the desktop's zombie-kill retry depends on seeing it
	// (async ListenAndServe sent it down errCh where nothing could retry).
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, nil, fmt.Errorf("could not listen on %s: %w", addr, err)
	}
	go func() { errCh <- srv.Serve(ln) }()
	return srv, errCh, nil
}
