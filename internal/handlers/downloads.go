package handlers

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"musicapp/internal/auth"
	"musicapp/internal/downloads"
	"musicapp/internal/hideexec"
	"musicapp/internal/scanner"
	"musicapp/internal/store"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// jobOwnedOrAdmin reports whether the current user may act on job. If not,
// it writes a 404 (to hide existence from non-owners) and returns false.
func jobOwnedOrAdmin(w http.ResponseWriter, r *http.Request, job *downloads.DownloadJob) bool {
	u := auth.CurrentUser(r)
	if u != nil && (u.Role == auth.RoleAdmin || job.UserID == u.ID) {
		return true
	}
	http.NotFound(w, r)
	return false
}

func DownloadHandler(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimPrefix(r.URL.Path, "/api/download/")

	track := store.GetTrack(id)
	downloadEnabled := track != nil && track.DownloadEnabled

	if track == nil {
		http.Error(w, "Track not found", http.StatusNotFound)
		return
	}
	if !downloadEnabled {
		http.Error(w, "Downloads are disabled for this track", http.StatusForbidden)
		return
	}

	if !store.GetSettingBool("downloads_enabled", true) {
		http.Error(w, "Downloads are disabled", http.StatusForbidden)
		return
	}

	fullPath := scanner.ResolveFilePath(track.FilePath)
	file, err := os.Open(fullPath)
	if err != nil {
		http.Error(w, "File not found", http.StatusNotFound)
		return
	}
	defer file.Close()

	stat, err := file.Stat()
	if err != nil {
		http.Error(w, "Could not stat file", http.StatusInternalServerError)
		return
	}

	ext := strings.ToLower(filepath.Ext(fullPath))
	contentType := store.AudioExtensions[ext]
	if contentType == "" {
		contentType = "application/octet-stream"
	}

	// Build a friendly filename: Artist - Title.ext
	filename := filepath.Base(fullPath)
	if track.Artist != "" && track.Title != "" {
		filename = scanner.SanitizePath(track.Artist) + " - " + scanner.SanitizePath(track.Title) + ext
	}
	// ponytail: belt-and-braces header-injection guard — titles can come
	// from remote YouTube metadata. SanitizePath may not strip all of these.
	filename = strings.NewReplacer("\r", "", "\n", "", `"`, "'").Replace(filename)

	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Content-Length", strconv.FormatInt(stat.Size(), 10))
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, filename))
	http.ServeContent(w, r, filename, stat.ModTime(), file)
}

func DownloadsListHandler(w http.ResponseWriter, r *http.Request) {
	store.View(func(l *store.Library) {
		type downloadTrack struct {
			ID      string `json:"id"`
			Title   string `json:"title"`
			Artist  string `json:"artist"`
			Album   string `json:"album"`
			Enabled bool   `json:"enabled"`
		}

		var result []downloadTrack
		for _, t := range l.Tracks {
			result = append(result, downloadTrack{
				ID:      t.ID,
				Title:   t.Title,
				Artist:  t.Artist,
				Album:   t.Album,
				Enabled: t.DownloadEnabled,
			})
		}

		if result == nil {
			result = []downloadTrack{}
		}

		writeJSON(w, result)
	})
}

func DownloadToggleHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	trackID := strings.TrimPrefix(r.URL.Path, "/api/admin/download-toggle/")
	if trackID == "" {
		http.Error(w, "Track ID required", http.StatusBadRequest)
		return
	}

	if store.GetTrack(trackID) == nil {
		http.Error(w, "Track not found", http.StatusNotFound)
		return
	}

	enabled := store.DbToggleDownload(trackID)

	store.Update(func(l *store.Library) {
		if t, ok := l.Tracks[trackID]; ok {
			t.DownloadEnabled = enabled
		}
	})

	writeJSON(w, map[string]bool{"enabled": enabled})
}

func DownloadsEnableAllHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	store.DbEnableAllDownloads()
	store.Update(func(l *store.Library) {
		for _, t := range l.Tracks {
			t.DownloadEnabled = true
		}
	})
	writeJSON(w, map[string]bool{"ok": true})
}

func DownloadQueueHandler(w http.ResponseWriter, r *http.Request) {
	limitStr := r.URL.Query().Get("limit")
	limit := 100
	if l, err := strconv.Atoi(limitStr); err == nil && l > 0 {
		limit = l
	}
	status := r.URL.Query().Get("status")

	u := auth.CurrentUser(r)
	var jobs []downloads.DownloadJob
	var err error
	if u != nil && u.Role == auth.RoleAdmin && r.URL.Query().Get("all") == "1" {
		jobs, err = downloads.DbGetJobsAll(limit, status)
	} else if u != nil {
		jobs, err = downloads.DbGetJobsForUser(u.ID, limit, status)
	} else {
		jobs, err = downloads.DbGetJobsForUser("", limit, status)
	}
	if err != nil {
		http.Error(w, `{"error":"failed to load jobs"}`, http.StatusInternalServerError)
		return
	}
	if jobs == nil {
		jobs = []downloads.DownloadJob{}
	}
	writeJSON(w, jobs)
}

func DownloadQueueAddHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != "POST" {
		http.Error(w, `{"error":"method not allowed"}`, http.StatusMethodNotAllowed)
		return
	}

	var req struct {
		Query       string `json:"query"`
		Artist      string `json:"artist"`
		Title       string `json:"title"`
		Album       string `json:"album"`
		AlbumMBID   string `json:"albumMbid"`
		TrackNum    int    `json:"trackNumber"`
		TrackTotal  int    `json:"trackTotal"`
		OverrideDir string `json:"overrideDir"`
		Pipeline    string `json:"pipeline"`
		RecordingID string `json:"recordingId"`
		ReleaseID   string `json:"releaseId"`
		ArtistID    string `json:"artistId"`
		Genre       string `json:"genre"`
		Year        string `json:"year"`
		LengthSec   int    `json:"lengthSec"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, `{"error":"invalid request"}`, http.StatusBadRequest)
		return
	}

	u := auth.CurrentUser(r)
	userID := ""
	if u != nil {
		userID = u.ID
	}
	job, err := downloads.CreateDownloadJob(
		userID, req.Query, req.Artist, req.Title, req.Album,
		req.AlbumMBID, req.TrackNum, req.TrackTotal, req.OverrideDir, "", req.LengthSec,
	)
	if err != nil {
		status := http.StatusInternalServerError
		if errors.Is(err, downloads.ErrDownloadLimit) {
			status = http.StatusTooManyRequests
		} else if errors.Is(err, downloads.ErrInvalidOverrideDir) {
			status = http.StatusBadRequest
		} else if strings.Contains(err.Error(), "already in library") || strings.Contains(err.Error(), "already in download queue") {
			status = http.StatusConflict
		}
		writeJSONError(w, status, err.Error())
		return
	}

	if req.Pipeline == "v2" {
		job.Pipeline = "v2"
		job.RecordingID = req.RecordingID
		job.ReleaseID = req.ReleaseID
		job.ArtistID = req.ArtistID
		job.Genre = req.Genre
		job.Year = req.Year
		// Persist meta only — a full DbUpdateJob here writes a stale
		// status='queued' over a job the runner already claimed (double-claim).
		downloads.DbUpdateJobMeta(job.ID, req.Pipeline, req.RecordingID, req.ReleaseID, req.ArtistID, req.Genre, req.Year)
	}

	writeJSON(w, job)
}

func DownloadQueueAddBatchHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != "POST" {
		http.Error(w, `{"error":"method not allowed"}`, http.StatusMethodNotAllowed)
		return
	}

	var req struct {
		Tracks []struct {
			Artist     string `json:"artist"`
			Title      string `json:"title"`
			Album      string `json:"album"`
			AlbumMBID  string `json:"albumMbid"`
			TrackNum   int    `json:"trackNumber"`
			TrackTotal int    `json:"trackTotal"`
			LengthSec  int    `json:"lengthSec"`
		} `json:"tracks"`
		OverrideDir string `json:"overrideDir"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, `{"error":"invalid request"}`, http.StatusBadRequest)
		return
	}

	u := auth.CurrentUser(r)
	userID := ""
	if u != nil {
		userID = u.ID
	}
	var jobs []*downloads.DownloadJob
	for _, t := range req.Tracks {
		query := ""
		if t.Artist != "" && t.Title != "" {
			query = t.Artist + " - " + t.Title
		} else if t.Title != "" {
			query = t.Title
		}

		job, err := downloads.CreateDownloadJob(
			userID, query, t.Artist, t.Title, t.Album,
			t.AlbumMBID, t.TrackNum, t.TrackTotal, req.OverrideDir, "", t.LengthSec,
		)
		if err != nil {
			log.Printf("[download] Failed to create job for %q: %v", query, err)
			continue
		}
		jobs = append(jobs, job)
		time.Sleep(100 * time.Millisecond)
	}

	writeJSON(w, jobs)
}

func DownloadJobStatusHandler(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimPrefix(r.URL.Path, "/api/queue/")
	if id == "" {
		http.Error(w, `{"error":"missing job id"}`, http.StatusBadRequest)
		return
	}

	job, err := downloads.DbGetJob(id)
	if err != nil {
		http.Error(w, `{"error":"job not found"}`, http.StatusNotFound)
		return
	}
	if !jobOwnedOrAdmin(w, r, job) {
		return
	}

	writeJSON(w, job)
}

func DownloadJobRetryHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != "POST" {
		http.Error(w, `{"error":"method not allowed"}`, http.StatusMethodNotAllowed)
		return
	}

	id := strings.TrimPrefix(r.URL.Path, "/api/queue/")
	id = strings.TrimSuffix(id, "/retry")
	if id == "" {
		http.Error(w, `{"error":"missing job id"}`, http.StatusBadRequest)
		return
	}

	job, err := downloads.DbGetJob(id)
	if err != nil {
		http.Error(w, `{"error":"job not found"}`, http.StatusNotFound)
		return
	}
	if !jobOwnedOrAdmin(w, r, job) {
		return
	}

	// Only failed jobs can be retried. Re-queueing a job that's still
	// searching/downloading would spawn a second processing goroutine while the
	// first is still running (duplicate download, status flap, slot waste). The
	// UI only surfaces Retry on failed jobs; this guards the API directly.
	if job.Status != "failed" {
		writeJSONError(w, http.StatusConflict, "only failed jobs can be retried")
		return
	}

	job.Status = "queued"
	job.Error = ""
	job.ProgressStage = ""
	job.CompletedAt = ""
	downloads.DbUpdateJob(job)

	store.SafeGo("process-queue", func() { downloads.ProcessDownloadQueue() })

	writeJSON(w, job)
}

// DownloadRetryAllFailedHandler bulk-retries every failed job in one request.
// Admins with ?all=1 retry every user's jobs; everyone else retries only their
// own. One UPDATE + one queue kick — replaces the fragile N-request frontend loop.
func DownloadRetryAllFailedHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != "POST" {
		http.Error(w, `{"error":"method not allowed"}`, http.StatusMethodNotAllowed)
		return
	}
	u := auth.CurrentUser(r)
	all := u != nil && u.Role == auth.RoleAdmin && r.URL.Query().Get("all") == "1"
	userID := ""
	if !all && u != nil {
		userID = u.ID
	}
	n := downloads.DbRetryAllFailed(userID)
	if n > 0 {
		store.SafeGo("process-queue", func() { downloads.ProcessDownloadQueue() })
	}
	writeJSON(w, map[string]int{"retried": n})
}

func DownloadJobDeleteHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != "POST" && r.Method != "DELETE" {
		http.Error(w, `{"error":"method not allowed"}`, http.StatusMethodNotAllowed)
		return
	}

	id := strings.TrimPrefix(r.URL.Path, "/api/queue/")
	id = strings.TrimSuffix(id, "/delete")
	if id == "" {
		http.Error(w, `{"error":"missing job id"}`, http.StatusBadRequest)
		return
	}

	job, err := downloads.DbGetJob(id)
	if err != nil {
		http.Error(w, `{"error":"job not found"}`, http.StatusNotFound)
		return
	}
	if !jobOwnedOrAdmin(w, r, job) {
		return
	}

	downloads.KillActiveJob(id)
	store.DB.Exec("DELETE FROM download_jobs WHERE id = ?", id)

	writeJSON(w, map[string]string{"status": "deleted"})
}

func DownloadJobSelectHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != "POST" {
		http.Error(w, `{"error":"method not allowed"}`, http.StatusMethodNotAllowed)
		return
	}

	id := strings.TrimPrefix(r.URL.Path, "/api/queue/")
	id = strings.TrimSuffix(id, "/select")
	if id == "" {
		http.Error(w, `{"error":"missing job id"}`, http.StatusBadRequest)
		return
	}

	job, err := downloads.DbGetJob(id)
	if err != nil || job.Status != "needs_selection" {
		http.Error(w, `{"error":"job not found or not awaiting selection"}`, http.StatusBadRequest)
		return
	}
	if !jobOwnedOrAdmin(w, r, job) {
		return
	}

	var req struct {
		VideoID string `json:"videoId"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.VideoID == "" {
		http.Error(w, `{"error":"missing videoId"}`, http.StatusBadRequest)
		return
	}

	if job.Source == "soulseek" {
		idx, err := strconv.Atoi(req.VideoID)
		if err != nil || idx < 0 {
			http.Error(w, `{"error":"invalid selection index"}`, http.StatusBadRequest)
			return
		}
		// Persist a non-queued status BEFORE spawning: a 'queued' row is
		// claimable by any queue driver in the spawn window, which would
		// re-search and auto-pick a different candidate (double download).
		job.VideoID = req.VideoID
		job.Status = "downloading"
		job.ProgressStage = ""
		job.Error = ""
		downloads.DbUpdateJob(job)
		resp := *job
		store.SafeGo("slsk-selection", func() { downloads.ProcessSlskSelection(job, idx) })
		writeJSON(w, resp)
		return
	}

	job.VideoID = req.VideoID
	job.Status = "queued"
	job.ProgressStage = ""
	job.Error = ""
	job.CandidatesJSON = ""
	downloads.DbUpdateJob(job)
	store.SafeGo("process-queue", func() { downloads.ProcessDownloadQueue() })
	writeJSON(w, job)
}

func DownloadJobFileHandler(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimPrefix(r.URL.Path, "/api/download-job/")
	if id == "" {
		http.Error(w, "missing job id", http.StatusBadRequest)
		return
	}

	job, err := downloads.DbGetJob(id)
	if err != nil || job.FilePath == "" {
		http.Error(w, "file not found", http.StatusNotFound)
		return
	}
	if !jobOwnedOrAdmin(w, r, job) {
		return
	}

	f, err := os.Open(job.FilePath)
	if err != nil {
		http.Error(w, "file not found", http.StatusNotFound)
		return
	}
	defer f.Close()

	stat, _ := f.Stat()
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, filepath.Base(job.FilePath)))
	w.Header().Set("Content-Length", strconv.FormatInt(stat.Size(), 10))
	io.Copy(w, f)
}

func QueueClearCompletedHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != "POST" {
		http.Error(w, `{"error":"method not allowed"}`, http.StatusMethodNotAllowed)
		return
	}

	u := auth.CurrentUser(r)
	var result sql.Result
	if u != nil && u.Role == auth.RoleAdmin {
		result, _ = store.DB.Exec("DELETE FROM download_jobs WHERE status NOT IN ('queued', 'searching', 'downloading', 'needs_selection')")
	} else if u != nil {
		result, _ = store.DB.Exec("DELETE FROM download_jobs WHERE status NOT IN ('queued', 'searching', 'downloading', 'needs_selection') AND user_id = ?", u.ID)
	}
	cleared := 0
	if result != nil {
		affected, _ := result.RowsAffected()
		cleared = int(affected)
	}

	writeJSON(w, map[string]int{"cleared": cleared})
}

func DownloadTogglePauseHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != "POST" {
		http.Error(w, `{"error":"method not allowed"}`, http.StatusMethodNotAllowed)
		return
	}
	paused := !store.GetSettingBool("download_paused", false)
	store.SetSetting("download_paused", strconv.FormatBool(paused))
	if !paused {
		store.SafeGo("process-queue", func() { downloads.ProcessDownloadQueue() })
	}
	writeJSON(w, map[string]bool{"paused": paused})
}

func QueueCountsHandler(w http.ResponseWriter, r *http.Request) {
	u := auth.CurrentUser(r)
	var result map[string]int
	if u != nil && u.Role == auth.RoleAdmin {
		result = downloads.DbGetJobCounts()
	} else if u != nil {
		result = downloads.DbGetJobCountsForUser(u.ID)
	} else {
		result = downloads.DbGetJobCountsForUser("")
	}
	result["paused"] = 0
	if store.GetSettingBool("download_paused", false) {
		result["paused"] = 1
	}
	writeJSON(w, result)
}

func PreviewAudioHandler(w http.ResponseWriter, r *http.Request) {
	videoID := strings.TrimPrefix(r.URL.Path, "/api/preview/")
	if videoID == "" {
		http.Error(w, `{"error":"missing video id"}`, http.StatusBadRequest)
		return
	}

	ytdlpPath := downloads.FindYtDlp()
	if ytdlpPath == "" {
		http.Error(w, `{"error":"yt-dlp not available"}`, http.StatusServiceUnavailable)
		return
	}

	ytDlpSem <- struct{}{}
	defer func() { <-ytDlpSem }()

	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	cmd := hideexec.CommandContext(ctx, ytdlpPath,
		append(downloads.YtCommonArgs(),
			"-f", "bestaudio[protocol=https]/bestaudio/best",
			"-g", "--no-warnings",
			fmt.Sprintf("https://www.youtube.com/watch?v=%s", videoID),
		)...)
	output, err := cmd.Output()
	if err != nil {
		http.Error(w, `{"error":"could not resolve stream"}`, http.StatusInternalServerError)
		return
	}

	streamURL := strings.TrimSpace(strings.Split(string(output), "\n")[0])
	if streamURL == "" {
		http.Error(w, `{"error":"no stream url"}`, http.StatusInternalServerError)
		return
	}

	writeJSON(w, map[string]string{"url": streamURL, "videoId": videoID})
}

// SoulseekConnectHandler implements the one-click "Connect Soulseek" onboarding.
// It persists the provided credentials, ensures + seeds the share folder, then
// runs a login smoke test. A successful login also flips slsk_enabled on.
func SoulseekConnectHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != "POST" {
		http.Error(w, `{"error":"method not allowed"}`, http.StatusMethodNotAllowed)
		return
	}

	var req struct {
		Username string `json:"username"`
		Password string `json:"password"`
		ShareDir string `json:"share_dir"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, `{"error":"invalid request"}`, http.StatusBadRequest)
		return
	}
	if req.Username == "" || req.Password == "" {
		http.Error(w, `{"error":"username and password required"}`, http.StatusBadRequest)
		return
	}

	store.SetSetting("slsk_username", req.Username)
	store.SetSetting("slsk_password", req.Password)
	if req.ShareDir != "" {
		store.SetSetting("slsk_share_dir", req.ShareDir)
	}

	shareDir := req.ShareDir
	if shareDir == "" {
		shareDir = store.GetSetting("slsk_share_dir", "")
	}
	if shareDir == "" {
		shareDir = downloads.SlskShareDir()
	}
	if err := os.MkdirAll(shareDir, 0755); err != nil {
		writeJSONError(w, http.StatusInternalServerError, "could not create share folder: "+err.Error())
		return
	}

	seeded, err := downloads.SeedSlskShare(shareDir)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "could not access share folder: "+err.Error())
		return
	}

	ok, msg, terr := downloads.TestSlskConnection(req.Username, req.Password, shareDir)
	if terr != nil {
		log.Printf("[soulseek] connect test error: %v", terr)
		writeJSONError(w, http.StatusBadGateway, terr.Error())
		return
	}

	if ok {
		store.SetSetting("slsk_enabled", "true")
		writeJSON(w, map[string]interface{}{
			"ok":        true,
			"message":   "Connected — account created if it was new",
			"share_dir": shareDir,
			"seeded":    seeded,
		})
		return
	}

	writeJSON(w, map[string]interface{}{
		"ok":        false,
		"message":   msg,
		"share_dir": shareDir,
		"seeded":    seeded,
	})
}
