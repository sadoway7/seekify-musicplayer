package downloads

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"math"
	"math/rand"
	"musicapp/internal/hideexec"
	"musicapp/internal/models"
	"musicapp/internal/musicbrainz"
	"musicapp/internal/scanner"
	"musicapp/internal/store"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
)

func enrichDownloadGenre(trackID string, job *DownloadJob) {
	var names []string
	var err error
	if job.RecordingID != "" {
		names, err = musicbrainz.MbLookupRecordingGenres(job.RecordingID)
		if err != nil {
			log.Printf("[download-genre] recording genre lookup failed for %s: %v", trackID, err)
		}
	}
	var bestMatch *musicbrainz.MbRecordingResult
	if len(names) == 0 && job.Artist != "" && job.Title != "" {
		cands, _, searchErr := musicbrainz.MbSearchRecordingsPaged(job.Artist, job.Title, 5, 0)
		if searchErr == nil && len(cands) > 0 {
			best := cands[0]
			if musicbrainz.ScoreMatch(job.Artist, job.Title, best.Artist, best.Title, best.Album) >= 0.7 {
				bestMatch = &best
				names, err = musicbrainz.MbLookupRecordingGenres(best.RecordingID)
				if err != nil {
					log.Printf("[download-genre] search genre lookup failed for %s: %v", trackID, err)
				}
			}
		}
	}
	if len(names) == 0 && job.ArtistID != "" {
		names, err = musicbrainz.MbLookupArtistGenres(job.ArtistID)
		if err != nil {
			log.Printf("[download-genre] artist genre lookup failed for %s: %v", trackID, err)
		}
	}
	if len(names) == 0 && bestMatch != nil && bestMatch.ArtistID != "" {
		names, err = musicbrainz.MbLookupArtistGenres(bestMatch.ArtistID)
		if err != nil {
			log.Printf("[download-genre] artist genre lookup failed for %s: %v", trackID, err)
		}
	}
	var canonical []string
	seen := map[string]bool{}
	for _, name := range names {
		for _, g := range models.CanonicalGenres(name) {
			if !seen[g] {
				seen[g] = true
				canonical = append(canonical, g)
			}
		}
	}
	const maxGenres = 3
	if len(canonical) > maxGenres {
		canonical = canonical[:maxGenres]
	}
	if len(canonical) > 0 {
		joined := strings.Join(canonical, ", ")
		store.Update(func(l *store.Library) {
			track, ok := l.Tracks[trackID]
			if ok && track.GenreSource != "manual" {
				if _, dbErr := store.DB.Exec(`UPDATE tracks SET genre = ?, genre_canonical = ?, genre_source = ?, genre_checked_at = ? WHERE id = ?`,
					joined, joined, "musicbrainz", time.Now().Unix(), trackID); dbErr == nil {
					track.GenreCanonical = joined
					track.GenreSource = "musicbrainz"
					track.GenreCheckedAt = time.Now().Unix()
					log.Printf("[download-genre] set %s to %s for %s", trackID, joined, job.Title)
				}
			}
		})
	}
}

type DownloadJob struct {
	ID             string `json:"id"`
	Query          string `json:"query"`
	Artist         string `json:"artist"`
	Title          string `json:"title"`
	Album          string `json:"album,omitempty"`
	AlbumMBID      string `json:"albumMbid,omitempty"`
	TrackNumber    int    `json:"trackNumber,omitempty"`
	TrackTotal     int    `json:"trackTotal,omitempty"`
	Status         string `json:"status"`
	Error          string `json:"error,omitempty"`
	Source         string `json:"source,omitempty"`
	AudioQuality   string `json:"audioQuality,omitempty"`
	FilePath       string `json:"filePath,omitempty"`
	FileDeleted    bool   `json:"fileDeleted"`
	ProgressStage  string `json:"progressStage,omitempty"`
	OverrideDir    string `json:"overrideDir,omitempty"`
	SearchQuery    string `json:"searchQuery,omitempty"`
	ConvertToFlac  bool   `json:"convertToFlac"`
	PlaylistID     string `json:"playlistId,omitempty"`
	VideoID        string `json:"videoId,omitempty"`
	CreatedAt      string `json:"createdAt"`
	CompletedAt    string `json:"completedAt,omitempty"`
	Pipeline       string `json:"pipeline,omitempty"`
	RecordingID    string `json:"recordingId,omitempty"`
	ReleaseID      string `json:"releaseId,omitempty"`
	ArtistID       string `json:"artistId,omitempty"`
	Genre          string `json:"genre,omitempty"`
	Year           string `json:"year,omitempty"`
	CandidatesJSON string `json:"candidates,omitempty"`
	UserID         string `json:"userId,omitempty"`
	// ExpectedDuration is the MusicBrainz track length in seconds when the
	// job came from a metadata-rich flow (album/artist import). 0 = unknown;
	// every duration check treats 0 as "no signal, skip".
	ExpectedDuration int `json:"expectedDuration,omitempty"`
}

var (
	ErrDownloadLimit      = errors.New("download limit reached")
	ErrInvalidOverrideDir = errors.New("download destination must be inside the music directory")
)

var (
	DownloadMu     sync.Mutex
	DownloadActive int
	ActiveJobs     = make(map[string]*exec.Cmd)
	ActiveJobTime  = make(map[string]time.Time)
	createJobMu    sync.Mutex
	// orphanFirstSeen records when the watchdog first observed each job in an
	// active status (searching/downloading/tagging) WITHOUT a running command.
	// Guarded by DownloadMu. Used to give in-progress search-phase jobs a grace
	// period before resetting them — see orphanReset.
	orphanFirstSeen = make(map[string]time.Time)
)

// MaxConcurrentDownloads returns the configured concurrency limit.
// Windows desktop installs default higher (local machines tolerate more
// parallel Soulseek transfers than the conservative server default).
func MaxConcurrentDownloads() int {
	def := 3
	if runtime.GOOS == "windows" {
		def = 10
	}
	n := store.GetSettingInt("download_concurrency", def)
	if n < 1 {
		n = 1
	}
	if n > 10 {
		n = 10
	}
	return n
}

// tryAcquireSlot returns true if a download slot was acquired.
// Uses a counting approach instead of a fixed channel so the limit is
// configurable at runtime.
// slskTurn admits Soulseek-path jobs one at a time. Every Soulseek session
// serializes on slskLoginMu anyway, so admitting N at once only parks N-1
// goroutines (and download slots) on that mutex and starves later searches
// behind up to MaxConcurrentDownloads × DownloadTimeout of queue.
var slskTurn int32

func tryClaimSlskTurn() bool {
	return atomic.CompareAndSwapInt32(&slskTurn, 0, 1)
}

func releaseSlskTurn() {
	atomic.StoreInt32(&slskTurn, 0)
}

func tryAcquireSlot() bool {
	DownloadMu.Lock()
	defer DownloadMu.Unlock()
	if DownloadActive >= MaxConcurrentDownloads() {
		return false
	}
	DownloadActive++
	return true
}

func releaseSlot() {
	DownloadMu.Lock()
	DownloadActive--
	if DownloadActive < 0 {
		DownloadActive = 0
	}
	DownloadMu.Unlock()
}

// 5 min: Soulseek peers can leave jobs parked in their queue; without this
// the transfer burns 10 minutes before the job errors and retries elsewhere.
const DownloadTimeout = 5 * time.Minute
const SearchTimeout = 2 * time.Minute

// Bot-backoff and stale-cookie cooldown, adapted from patterns used by other
// yt-dlp frontends (e.g. musicgrabber). These keep us from hammering YouTube
// right after a block and from letting one set of stale cookies poison every
// subsequent download.
var (
	ytMu                 sync.Mutex
	botBackoffUntil      time.Time
	cookiesDisabledUntil time.Time
)

const (
	botBackoffMin      = 5 * time.Second
	botBackoffMax      = 20 * time.Second
	cookieFailCooldown = 2 * time.Hour
)

func noteBotBlock() {
	sleep := botBackoffMin + time.Duration(rand.Int63n(int64(botBackoffMax-botBackoffMin)+1))
	ytMu.Lock()
	botBackoffUntil = time.Now().Add(sleep)
	ytMu.Unlock()
}

func sleepIfBotted() {
	ytMu.Lock()
	wait := botBackoffUntil.Sub(time.Now())
	ytMu.Unlock()
	if wait > 0 {
		log.Printf("[download] bot-backoff: sleeping %v before next yt-dlp call", wait)
		time.Sleep(wait)
	}
}

func cookiesAllowed() bool {
	ytMu.Lock()
	defer ytMu.Unlock()
	return time.Now().After(cookiesDisabledUntil)
}

func noteCookieFailure() {
	ytMu.Lock()
	cookiesDisabledUntil = time.Now().Add(cookieFailCooldown)
	ytMu.Unlock()
}

func isYtdlp403(output string) bool {
	l := strings.ToLower(output)
	return strings.Contains(l, "403") || strings.Contains(l, "forbidden") || strings.Contains(l, "sign in to confirm")
}

func shouldRetryWithoutCookies(output string) bool {
	l := strings.ToLower(output)
	return isYtdlp403(output) ||
		strings.Contains(l, "downloaded file is empty") ||
		strings.Contains(l, "requested format is not available")
}

func argsHaveCookies(args []string) bool {
	for _, a := range args {
		if a == "--cookies" || a == "--cookies-from-browser" {
			return true
		}
	}
	return false
}

func stripCookiesArgs(args []string) []string {
	var out []string
	skip := false
	for _, a := range args {
		if skip {
			skip = false
			continue
		}
		if a == "--cookies" || a == "--cookies-from-browser" {
			skip = true
			continue
		}
		out = append(out, a)
	}
	return out
}

// EnrichFunc is a callback set by main to break the circular dependency.
// When a v2 pipeline job completes, it calls EnrichFunc for metadata enrichment.
// If nil, TagAudioFile is used as fallback.
var EnrichFunc func(audioFile string, job *DownloadJob)

// TranscodeWarmFunc is a callback set by main to break the circular dependency
// (downloads cannot import transcode: transcode imports downloads for the
// niced-ffmpeg helper). Called after a download finalizes so the AAC streaming
// cache is warm before the first play. If nil, warming is skipped.
var TranscodeWarmFunc func(trackID, path string)

// FindBinary locates an executable by name on PATH, falling back to a list of
// well-known absolute paths (checked via os.Stat). Returns "" if not found.
func FindBinary(name string, fallbackPaths ...string) string {
	if p, err := exec.LookPath(name); err == nil {
		return p
	}
	for _, p := range fallbackPaths {
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	return ""
}

func FindYtDlp() string {
	return FindBinary("yt-dlp", append([]string{
		"/opt/homebrew/bin/yt-dlp",
		"/usr/local/bin/yt-dlp",
		"/usr/bin/yt-dlp",
	}, windowsToolFallbacks("yt-dlp")...)...)
}

func FindFfmpeg() string {
	return FindBinary("ffmpeg", append([]string{
		"/opt/homebrew/bin/ffmpeg",
		"/usr/local/bin/ffmpeg",
		"/usr/bin/ffmpeg",
	}, windowsToolFallbacks("ffmpeg")...)...)
}

// FindFfprobe mirrors FindFfmpeg: the installer ships ffprobe.exe beside
// ffmpeg.exe in tools\, so integrity checks and duration probes must look
// in the same Windows fallback locations.
func FindFfprobe() string {
	return FindBinary("ffprobe", append([]string{
		"/opt/homebrew/bin/ffprobe",
		"/usr/local/bin/ffprobe",
		"/usr/bin/ffprobe",
	}, windowsToolFallbacks("ffprobe")...)...)
}

// toolFallbackPaths returns the Windows desktop tool locations in lookup
// order: the writable copy in %APPDATA%\Seekify\bin FIRST (so yt-dlp -U
// self-updates take effect — spec), then the installer's read-only tools
// dir beside the exe as seed/fallback. Pure path math (OS gating lives in
// windowsToolFallbacks) so tests run on any host.
func toolFallbackPaths(name, exeDir, appData string) []string {
	return []string{
		filepath.Join(appData, "Seekify", "bin", name),
		filepath.Join(exeDir, "tools", name),
	}
}

// windowsToolFallbacks resolves the runtime locations for toolFallbackPaths.
// Empty on non-Windows; on failure of either resolver that half is skipped.
func windowsToolFallbacks(name string) []string {
	if runtime.GOOS != "windows" {
		return nil
	}
	name += ".exe" // bundled tools ship as .exe; bare name works via PATH only
	var exeDir, appData string
	if exe, err := os.Executable(); err == nil {
		exeDir = filepath.Dir(exe)
	}
	if v, ok := os.LookupEnv("APPDATA"); ok {
		appData = v
	}
	return toolFallbackPaths(name, exeDir, appData)
}

// NicedFfmpegCommandContext builds an ffmpeg command that runs at the lowest OS
// CPU scheduling priority on Unix (via `nice -n 19`). This is the playback-first
// policy: background audio analysis (waveform/bands/normalize) always yields CPU
// to the foreground playback transcode, which blocks StreamHandler and must stay
// fast. On Windows `nice` is unavailable, so ffmpeg runs at normal priority
// (background work is still bounded by each pipeline's own semaphore). Returns
// nil if ffmpeg is missing.
func NicedFfmpegCommandContext(ctx context.Context, args ...string) *exec.Cmd {
	ffmpeg := FindFfmpeg()
	if ffmpeg == "" {
		return nil
	}
	if runtime.GOOS == "windows" {
		return hideexec.CommandContext(ctx, ffmpeg, args...)
	}
	return hideexec.CommandContext(ctx, "nice", append([]string{"-n", "19", ffmpeg}, args...)...)
}

// YtCommonArgs returns yt-dlp flags shared by every stream-resolving command:
// an optional player client override, plus cookies (file or browser).
//
// By default ("default" sentinel or empty) NO player_client override is passed,
// letting yt-dlp use its built-in client cascade — yt-dlp's maintainers
// recommend this, since the cascade picks clients that don't currently require
// a PO Token. Forcing a single client (e.g. "web") disables that cascade and
// "web" in particular is one of the most aggressively throttled clients.
//
// YouTube increasingly bot-blocks requests ("Sign in to confirm you're not a
// bot"); passing cookies (a Netscape cookies.txt exported from a logged-in
// YouTube session) is the standard workaround. See:
// https://github.com/yt-dlp/yt-dlp/wiki/Extractors#exporting-youtube-cookies
func YtCommonArgs() []string {
	var args []string
	if client := store.GetSetting("yt_player_client", "default"); client != "" && client != "default" {
		args = append(args, "--extractor-args", "youtube:player_client="+client)
	}
	if cookiesAllowed() {
		if cookiesFile := store.GetSetting("yt_cookies_file", ""); cookiesFile != "" {
			args = append([]string{"--cookies", cookiesFile}, args...)
		} else if cookiesFrom := store.GetSetting("yt_cookies_from_browser", ""); cookiesFrom != "" {
			args = append([]string{"--cookies-from-browser", cookiesFrom}, args...)
		}
	}
	return args
}

// runDownloadCmd executes a yt-dlp download command with active-job tracking
// and the standard download timeout. Returns combined output, error, and
// whether it timed out (and was killed).
func runDownloadCmd(jobID, ytdlpPath string, args []string) (output string, err error, timedOut bool) {
	cmd := hideexec.Command(ytdlpPath, args...)
	// Put yt-dlp in its own process group so we can kill the whole tree
	// (ffmpeg/aria2c children). Without this, killing yt-dlp orphans its
	// children which hold the stdout pipe open and block CombinedOutput forever.
	ConfigureCmdProcessTree(cmd)
	DownloadMu.Lock()
	ActiveJobs[jobID] = cmd
	ActiveJobTime[jobID] = time.Now()
	DownloadMu.Unlock()
	defer func() {
		DownloadMu.Lock()
		delete(ActiveJobs, jobID)
		delete(ActiveJobTime, jobID)
		DownloadMu.Unlock()
	}()

	done := make(chan struct{})
	var out []byte
	go func() {
		defer func() {
			if r := recover(); r != nil {
				log.Printf("[download-cmd] panic recovered: %v\n%s", r, debug.Stack())
			}
			close(done)
		}()
		out, err = cmd.CombinedOutput()
	}()
	select {
	case <-done:
		return string(out), err, false
	case <-time.After(DownloadTimeout):
		KillProcessTree(cmd)
		<-done
		return string(out), err, true
	}
}

// KillActiveJob terminates the subprocess running for jobID, if any. Used by
// the job-delete handler so a removed job stops downloading instead of
// running to completion and importing its file into the library.
func KillActiveJob(jobID string) {
	DownloadMu.Lock()
	cmd := ActiveJobs[jobID]
	DownloadMu.Unlock()
	if cmd != nil {
		KillProcessTree(cmd)
	}
}

func InitDownloadTables() {
	store.DB.Exec(`CREATE TABLE IF NOT EXISTS download_jobs (
		id TEXT PRIMARY KEY,
		query TEXT NOT NULL DEFAULT '',
		artist TEXT NOT NULL DEFAULT '',
		title TEXT NOT NULL DEFAULT '',
		album TEXT NOT NULL DEFAULT '',
		album_mbid TEXT NOT NULL DEFAULT '',
		track_number INTEGER NOT NULL DEFAULT 0,
		track_total INTEGER NOT NULL DEFAULT 0,
		status TEXT NOT NULL DEFAULT 'queued',
		error TEXT NOT NULL DEFAULT '',
		source TEXT NOT NULL DEFAULT '',
		audio_quality TEXT NOT NULL DEFAULT '',
		file_path TEXT NOT NULL DEFAULT '',
		file_deleted INTEGER NOT NULL DEFAULT 0,
		progress_stage TEXT NOT NULL DEFAULT '',
		override_dir TEXT NOT NULL DEFAULT '',
		search_query TEXT NOT NULL DEFAULT '',
		convert_to_flac INTEGER NOT NULL DEFAULT 1,
		playlist_id TEXT NOT NULL DEFAULT '',
		created_at TEXT NOT NULL,
		completed_at TEXT NOT NULL DEFAULT ''
	)`)

	migrations := []string{
		`ALTER TABLE download_jobs ADD COLUMN file_path TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE download_jobs ADD COLUMN file_deleted INTEGER NOT NULL DEFAULT 0`,
		`ALTER TABLE download_jobs ADD COLUMN progress_stage TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE download_jobs ADD COLUMN override_dir TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE download_jobs ADD COLUMN search_query TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE download_jobs ADD COLUMN convert_to_flac INTEGER NOT NULL DEFAULT 1`,
		`ALTER TABLE download_jobs ADD COLUMN audio_quality TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE download_jobs ADD COLUMN source TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE download_jobs ADD COLUMN album_mbid TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE download_jobs ADD COLUMN track_number INTEGER NOT NULL DEFAULT 0`,
		`ALTER TABLE download_jobs ADD COLUMN track_total INTEGER NOT NULL DEFAULT 0`,
		`ALTER TABLE download_jobs ADD COLUMN completed_at TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE download_jobs ADD COLUMN playlist_id TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE download_jobs ADD COLUMN video_id TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE download_jobs ADD COLUMN pipeline TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE download_jobs ADD COLUMN recording_id TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE download_jobs ADD COLUMN release_id TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE download_jobs ADD COLUMN artist_id TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE download_jobs ADD COLUMN genre TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE download_jobs ADD COLUMN year TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE download_jobs ADD COLUMN candidates TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE download_jobs ADD COLUMN user_id TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE download_jobs ADD COLUMN expected_duration INTEGER NOT NULL DEFAULT 0`,
	}
	for _, m := range migrations {
		store.DB.Exec(m)
	}
}

func DbCreateJob(job *DownloadJob) error {
	_, err := store.DB.Exec(`INSERT INTO download_jobs
		(id, query, artist, title, album, album_mbid, track_number, track_total,
		 status, error, source, audio_quality, file_path, file_deleted, progress_stage,
		 override_dir, search_query, convert_to_flac, playlist_id, video_id, created_at, completed_at, user_id)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		job.ID, job.Query, job.Artist, job.Title, job.Album, job.AlbumMBID,
		job.TrackNumber, job.TrackTotal, job.Status, job.Error, job.Source,
		job.AudioQuality, job.FilePath, store.BoolToInt(job.FileDeleted), job.ProgressStage,
		job.OverrideDir, job.SearchQuery, store.BoolToInt(job.ConvertToFlac), job.PlaylistID, job.VideoID, job.CreatedAt, job.CompletedAt, job.UserID)
	return err
}

// DbUpdateJobMeta sets cosmetic pipeline fields without touching status.
// The queue runner may already own the row — writing the whole job back
// would reset a claimed job to 'queued' and double-claim it.
func DbUpdateJobMeta(id string, pipeline, recordingID, releaseID, artistID, genre, year string) {
	store.DB.Exec(`UPDATE download_jobs SET pipeline=?, recording_id=?, release_id=?, artist_id=?, genre=?, year=? WHERE id=?`,
		pipeline, recordingID, releaseID, artistID, genre, year, id)
}

func DbUpdateJob(job *DownloadJob) error {
	_, err := store.DB.Exec(`UPDATE download_jobs SET
		status = ?, error = ?, source = ?, audio_quality = ?,
		file_path = ?, file_deleted = ?, progress_stage = ?, completed_at = ?,
		pipeline = ?, recording_id = ?, release_id = ?, artist_id = ?, genre = ?, year = ?,
		candidates = ?, video_id = ?
		WHERE id = ?`,
		job.Status, job.Error, job.Source, job.AudioQuality,
		job.FilePath, store.BoolToInt(job.FileDeleted), job.ProgressStage, job.CompletedAt,
		job.Pipeline, job.RecordingID, job.ReleaseID, job.ArtistID, job.Genre, job.Year,
		job.CandidatesJSON, job.VideoID,
		job.ID)
	return err
}

func DbGetJob(id string) (*DownloadJob, error) {
	row := store.DB.QueryRow(`SELECT
		id, query, artist, title, album, album_mbid, track_number, track_total,
		status, error, source, audio_quality, file_path, file_deleted, progress_stage,
		override_dir, search_query, convert_to_flac, playlist_id, video_id, created_at, completed_at,
		pipeline, recording_id, release_id, artist_id, genre, year, candidates, user_id, expected_duration
		FROM download_jobs WHERE id = ?`, id)
	return ScanJob(row)
}

// DbGetJobs returns all download jobs (admin view). Back-compat wrapper.
func DbGetJobs(limit int, status string) ([]DownloadJob, error) {
	return DbGetJobsAll(limit, status)
}

// DbGetJobsAll returns every job (admin). DbGetJobsForUser returns only a
// user's own jobs. status filters: "" = all (ordered actionable-first),
// "active" = searching/downloading/tagging, otherwise a literal status value.
func DbGetJobsAll(limit int, status string) ([]DownloadJob, error) {
	return dbGetJobs("", limit, status)
}

func DbGetJobsForUser(userID string, limit int, status string) ([]DownloadJob, error) {
	return dbGetJobs(userID, limit, status)
}

func dbGetJobs(userID string, limit int, status string) ([]DownloadJob, error) {
	if limit <= 0 {
		limit = 50
	}
	query := `SELECT
		id, query, artist, title, album, album_mbid, track_number, track_total,
		status, error, source, audio_quality, file_path, file_deleted, progress_stage,
		override_dir, search_query, convert_to_flac, playlist_id, video_id, created_at, completed_at,
		pipeline, recording_id, release_id, artist_id, genre, year, candidates, user_id, expected_duration
		FROM download_jobs `
	var args []interface{}
	whereUser := ""
	if userID != "" {
		whereUser = " WHERE user_id = ? "
		args = append(args, userID)
	}
	switch status {
	case "", "all":
		query += whereUser
	case "active":
		if userID != "" {
			query += whereUser + ` AND status IN ('searching','downloading','tagging') `
		} else {
			query += ` WHERE status IN ('searching','downloading','tagging') `
		}
	default:
		if userID != "" {
			query += whereUser + ` AND status = ? `
		} else {
			query += ` WHERE status = ? `
		}
		args = append(args, status)
	}
	query += ` ORDER BY
			CASE status
				WHEN 'searching' THEN 0
				WHEN 'downloading' THEN 1
				WHEN 'tagging' THEN 2
				WHEN 'needs_selection' THEN 3
				WHEN 'queued' THEN 4
				WHEN 'failed' THEN 5
				WHEN 'completed' THEN 6
				ELSE 7
			END,
			completed_at DESC,
			created_at DESC
		LIMIT ?`
	args = append(args, limit)
	rows, err := store.DB.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return ScanJobs(rows)
}

func DbGetQueuedJobs() ([]DownloadJob, error) {
	rows, err := store.DB.Query(`SELECT
		id, query, artist, title, album, album_mbid, track_number, track_total,
		status, error, source, audio_quality, file_path, file_deleted, progress_stage,
		override_dir, search_query, convert_to_flac, playlist_id, video_id, created_at, completed_at,
		pipeline, recording_id, release_id, artist_id, genre, year, candidates, user_id, expected_duration
		FROM download_jobs WHERE status = 'queued' ORDER BY created_at ASC LIMIT 1`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return ScanJobs(rows)
}

func DbGetJobCounts() map[string]int {
	counts := map[string]int{"queued": 0, "searching": 0, "downloading": 0, "tagging": 0, "completed": 0, "failed": 0, "needs_selection": 0}
	rows, err := store.DB.Query("SELECT status, COUNT(*) FROM download_jobs GROUP BY status")
	if err != nil {
		return counts
	}
	defer rows.Close()
	for rows.Next() {
		var status string
		var count int
		if rows.Scan(&status, &count) == nil {
			counts[status] = count
		}
	}
	return counts
}

// DbRetryAllFailed resets every failed job back to queued in a single statement.
// A blank userID retries all jobs (admin); otherwise only that user's jobs.
// Replaces the old per-job HTTP loop from the frontend, which aborted on the
// first transient error and left the bulk of a large failed batch un-retried.
func DbRetryAllFailed(userID string) int {
	var res sql.Result
	var err error
	if userID == "" {
		res, err = store.DB.Exec(`UPDATE download_jobs SET status='queued', error='', progress_stage='', completed_at='' WHERE status='failed'`)
	} else {
		res, err = store.DB.Exec(`UPDATE download_jobs SET status='queued', error='', progress_stage='', completed_at='' WHERE status='failed' AND user_id=?`, userID)
	}
	if err != nil {
		log.Printf("[download] DbRetryAllFailed error: %v", err)
		return 0
	}
	n, _ := res.RowsAffected()
	return int(n)
}

// DbGetJobCountsForUser returns job-status counts scoped to one user.
func DbGetJobCountsForUser(userID string) map[string]int {
	counts := map[string]int{"queued": 0, "searching": 0, "downloading": 0, "tagging": 0, "completed": 0, "failed": 0, "needs_selection": 0}
	rows, err := store.DB.Query("SELECT status, COUNT(*) FROM download_jobs WHERE user_id = ? GROUP BY status", userID)
	if err != nil {
		return counts
	}
	defer rows.Close()
	for rows.Next() {
		var status string
		var count int
		if rows.Scan(&status, &count) == nil {
			counts[status] = count
		}
	}
	return counts
}

// ActiveJobCountForUser counts a user's non-terminal jobs (queue budget used).
func ActiveJobCountForUser(userID string) (int, error) {
	var n int
	err := store.DB.QueryRow(
		`SELECT COUNT(*) FROM download_jobs WHERE user_id = ? AND status NOT IN ('completed','failed')`,
		userID).Scan(&n)
	return n, err
}

// ActiveJobCountAll counts every non-terminal job (global queue budget used).
func ActiveJobCountAll() (int, error) {
	var n int
	err := store.DB.QueryRow(
		`SELECT COUNT(*) FROM download_jobs WHERE status NOT IN ('completed','failed')`).Scan(&n)
	return n, err
}

// EnforceDownloadLimits returns ErrDownloadLimit if adding a job for userID
// would breach the admin-set per-user or global cap. 0 = unlimited.
// A blank userID (system/background job) skips the per-user check.
func EnforceDownloadLimits(userID string) error {
	if userID != "" {
		perUser := store.GetSettingInt("download_limit_per_user", 0)
		if perUser > 0 {
			n, err := ActiveJobCountForUser(userID)
			if err != nil {
				return err
			}
			if n >= perUser {
				return fmt.Errorf("%w: per-user limit %d reached", ErrDownloadLimit, perUser)
			}
		}
	}
	global := store.GetSettingInt("download_limit_global", 0)
	if global > 0 {
		n, err := ActiveJobCountAll()
		if err != nil {
			return err
		}
		if n >= global {
			return fmt.Errorf("%w: global limit %d reached", ErrDownloadLimit, global)
		}
	}
	return nil
}

func ScanJob(row *sql.Row) (*DownloadJob, error) {
	var j DownloadJob
	var fileDeleted, convertFlac int
	err := row.Scan(&j.ID, &j.Query, &j.Artist, &j.Title, &j.Album,
		&j.AlbumMBID, &j.TrackNumber, &j.TrackTotal,
		&j.Status, &j.Error, &j.Source, &j.AudioQuality,
		&j.FilePath, &fileDeleted, &j.ProgressStage,
		&j.OverrideDir, &j.SearchQuery, &convertFlac,
		&j.PlaylistID, &j.VideoID, &j.CreatedAt, &j.CompletedAt,
		&j.Pipeline, &j.RecordingID, &j.ReleaseID, &j.ArtistID, &j.Genre, &j.Year, &j.CandidatesJSON, &j.UserID, &j.ExpectedDuration)
	if err != nil {
		return nil, err
	}
	j.FileDeleted = fileDeleted == 1
	j.ConvertToFlac = convertFlac == 1
	return &j, nil
}

func ScanJobs(rows *sql.Rows) ([]DownloadJob, error) {
	var jobs []DownloadJob
	for rows.Next() {
		var j DownloadJob
		var fileDeleted, convertFlac int
		err := rows.Scan(&j.ID, &j.Query, &j.Artist, &j.Title, &j.Album,
			&j.AlbumMBID, &j.TrackNumber, &j.TrackTotal,
			&j.Status, &j.Error, &j.Source, &j.AudioQuality,
			&j.FilePath, &fileDeleted, &j.ProgressStage,
			&j.OverrideDir, &j.SearchQuery, &convertFlac,
			&j.PlaylistID, &j.VideoID, &j.CreatedAt, &j.CompletedAt,
			&j.Pipeline, &j.RecordingID, &j.ReleaseID, &j.ArtistID, &j.Genre, &j.Year, &j.CandidatesJSON, &j.UserID, &j.ExpectedDuration)
		if err != nil {
			continue
		}
		j.FileDeleted = fileDeleted == 1
		j.ConvertToFlac = convertFlac == 1
		jobs = append(jobs, j)
	}
	return jobs, nil
}

func CreateDownloadJob(userID, query, artist, title, album, albumMBID string, trackNum, trackTotal int, overrideDir, videoID string, expectedDurationSec int) (*DownloadJob, error) {
	var err error
	overrideDir, err = constrainOverrideDir(overrideDir)
	if err != nil {
		return nil, err
	}

	// Keep limit checks, duplicate detection, and insertion atomic relative to
	// other job creators. The database claim still controls queue processing.
	createJobMu.Lock()
	defer createJobMu.Unlock()

	if err := EnforceDownloadLimits(userID); err != nil {
		return nil, err
	}
	id := uuid.New().String()[:8]
	searchQuery := query
	if searchQuery == "" && (artist != "" || title != "") {
		parts := []string{}
		if artist != "" {
			parts = append(parts, artist)
		}
		if title != "" {
			parts = append(parts, title)
		}
		searchQuery = strings.Join(parts, " - ")
	}

	if artist != "" && title != "" {
		inLibrary := false
		store.View(func(l *store.Library) {
			for _, t := range l.Tracks {
				if strings.EqualFold(t.Artist, artist) && strings.EqualFold(t.Title, title) {
					inLibrary = true
					break
				}
			}
		})
		if inLibrary {
			return nil, fmt.Errorf("already in library")
		}
	}

	// Dedup: reject if there's already an in-flight job for the same track.
	// Completed/failed jobs are history, not queue; users can re-download after deleting.
	if artist != "" && title != "" {
		key := strings.ToLower(artist + "|" + title)
		var count int
		store.DB.QueryRow(`SELECT COUNT(*) FROM download_jobs WHERE LOWER(artist)||'|'||LOWER(title) = ? AND status IN ('queued','searching','downloading','needs_selection')`, key).Scan(&count)
		if count > 0 {
			return nil, fmt.Errorf("already in download queue")
		}
	}

	job := &DownloadJob{
		ID:               id,
		Query:            query,
		Artist:           artist,
		Title:            title,
		Album:            album,
		AlbumMBID:        albumMBID,
		TrackNumber:      trackNum,
		TrackTotal:       trackTotal,
		Status:           "queued",
		OverrideDir:      overrideDir,
		SearchQuery:      searchQuery,
		ConvertToFlac:    true,
		VideoID:          videoID,
		ExpectedDuration: expectedDurationSec,
		CreatedAt:        time.Now().Format(time.RFC3339),
		UserID:           userID,
	}

	if err := DbCreateJob(job); err != nil {
		return nil, err
	}

	store.SafeGo("process-queue", func() { ProcessDownloadQueue() })
	return job, nil
}

// constrainOverrideDir normalizes a caller-provided destination and rejects
// paths outside the primary music directory. Blank means "use the normal
// artist/album layout" and intentionally stays blank.
func constrainOverrideDir(overrideDir string) (string, error) {
	if strings.TrimSpace(overrideDir) == "" {
		return "", nil
	}

	root, err := filepath.Abs(store.MusicDir)
	if err != nil {
		return "", ErrInvalidOverrideDir
	}
	target := overrideDir
	if !filepath.IsAbs(target) {
		target = filepath.Join(root, target)
	}
	target, err = filepath.Abs(target)
	if err != nil || !pathInside(root, target) {
		return "", ErrInvalidOverrideDir
	}

	// Resolve existing path components so a symlink below MusicDir cannot
	// redirect a download outside it. The final directory may not exist yet.
	resolvedRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		resolvedRoot = root
	}
	resolvedTarget, err := evalExistingPath(target)
	if err != nil || !pathInside(resolvedRoot, resolvedTarget) {
		return "", ErrInvalidOverrideDir
	}
	return target, nil
}

func pathInside(root, target string) bool {
	rel, err := filepath.Rel(filepath.Clean(root), filepath.Clean(target))
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// evalExistingPath resolves symlinks in the deepest existing ancestor, then
// appends any not-yet-created suffix without following it.
func evalExistingPath(path string) (string, error) {
	current := filepath.Clean(path)
	var suffix []string
	for {
		resolved, err := filepath.EvalSymlinks(current)
		if err == nil {
			parts := append([]string{resolved}, suffix...)
			return filepath.Join(parts...), nil
		}
		parent := filepath.Dir(current)
		if parent == current {
			return "", err
		}
		suffix = append([]string{filepath.Base(current)}, suffix...)
		current = parent
	}
}

func ProcessDownloadQueue() {
	if store.GetSettingBool("download_paused", false) {
		return
	}

	for {
		if store.GetSettingBool("download_paused", false) {
			return
		}

		// Try to acquire a concurrency slot. Non-blocking: if all slots are
		// busy, return and let the watchdog re-trigger when a slot frees.
		if !tryAcquireSlot() {
			return
		}

		// Soulseek modes run one job at a time (see slskTurn): if a Soulseek
		// job is already running, stop here — finishing jobs re-trigger the
		// queue, so nothing is lost, just honest ordering.
		slskGated := func() bool {
			switch getDownloadSource() {
			case "soulseek", "soulseek_preferred":
				return true
			}
			return false
		}()
		if slskGated && !tryClaimSlskTurn() {
			releaseSlot()
			return
		}

		// Find a queued job and atomically claim it. Every exit below this
		// point holds the Soulseek turn and must release it too — leaking it
		// rejects every future Soulseek job until restart.
		jobs, err := DbGetQueuedJobs()
		if err != nil || len(jobs) == 0 {
			releaseSlot()
			if slskGated {
				releaseSlskTurn()
			}
			return
		}

		job := &jobs[0]
		res, err := store.DB.Exec(`UPDATE download_jobs SET status='searching' WHERE id=? AND status='queued'`, job.ID)
		if err != nil {
			releaseSlot()
			if slskGated {
				releaseSlskTurn()
			}
			return
		}
		if n, _ := res.RowsAffected(); n == 0 {
			// Someone else claimed it — release both and loop to try next.
			releaseSlot()
			if slskGated {
				releaseSlskTurn()
			}
			continue
		}

		// Process this job in a goroutine. Defers run LIFO: the queue
		// re-kick is registered first so it fires LAST — after the turn and
		// slot are released. Otherwise the next runner loses the turn CAS
		// and the queue waits on the watchdog instead of starting.
		go func(j *DownloadJob, gated bool) {
			defer store.SafeGo("process-queue", func() { ProcessDownloadQueue() })
			defer releaseSlot()
			if gated {
				defer releaseSlskTurn()
			}
			defer func() {
				if r := recover(); r != nil {
					log.Printf("[download] PANIC in ProcessSingleDownload for %s: %v", j.ID, r)
					j.Status = "failed"
					j.Error = fmt.Sprintf("Internal error: %v", r)
					j.CompletedAt = time.Now().Format(time.RFC3339)
					DbUpdateJob(j)
				}
			}()
			ProcessSingleDownload(j)
		}(job, slskGated)

		time.Sleep(100 * time.Millisecond)
	}
}

// getDownloadSource returns the configured global source mode: "youtube",
// "soulseek" (strict), "soulseek_preferred" (Soulseek first, YT fallback),
// or "auto" (YouTube with Soulseek fallback on failure).
func getDownloadSource() string {
	switch s := store.GetSetting("download_source", "auto"); s {
	case "youtube", "soulseek", "soulseek_preferred", "auto":
		return s
	default:
		return "auto"
	}
}

// computeDest returns the destination directory + safe filename for a job,
// shared by the YouTube and Soulseek paths (extracted verbatim from the former
// ProcessSingleDownload body so both sources land files in the same layout).
func computeDest(job *DownloadJob) (destDir, safeTitle string) {
	destDir = store.MusicDir
	organise := store.GetSettingBool("download_organise_by_artist", true)
	// download_album_subdir is read for parity with the original block; it is
	// not currently used to alter the path but is preserved to avoid changing
	// observable behaviour (the value was always fetched).
	_ = store.GetSetting("download_album_subdir", "Albums")

	if job.OverrideDir != "" {
		destDir = job.OverrideDir
	} else if job.Album != "" && job.Artist != "" {
		destDir = filepath.Join(store.MusicDir, SanitizeFilename(job.Artist), SanitizeFilename(job.Album))
	} else if job.Artist != "" && organise {
		destDir = filepath.Join(store.MusicDir, SanitizeFilename(job.Artist))
	} else {
		destDir = store.MusicDir
	}

	safeTitle = SanitizeFilename(job.Title)
	if safeTitle == "" {
		safeTitle = SanitizeFilename(job.SearchQuery)
	}
	if safeTitle == "" {
		safeTitle = "track"
	}
	return destDir, safeTitle
}

// finalizeDownload owns locate → validate → bitrate gate → tag → complete →
// scan/playlist. Shared by the YouTube and Soulseek download paths (DRY).
//
// downloadedPath is the resolved audio file: for YouTube it is the result of
// FindDownloadedFile(destDir, safeTitle); for Soulseek it is the absolute path
// reported by the python script. An empty path means the download produced no
// findable file and is treated as a failure.
// finalizeDownload validates, tags, and scans a downloaded file. Returns true
// only on full success (file validated + accepted). expectedDuration is the
// authoritative song length in seconds from the source (Soulseek candidate's
// self-reported duration; 0 when unknown). When known, a downloaded file whose
// real duration is < 80% of expected is rejected as truncated and deleted —
// the strongest signal against short-but-decodable partials.
func finalizeDownload(job *DownloadJob, downloadedPath string, expectedDuration int) bool {
	audioFile := downloadedPath
	if audioFile == "" {
		job.Status = "failed"
		job.Error = "Download completed but file not found"
		job.CompletedAt = time.Now().Format(time.RFC3339)
		DbUpdateJob(job)
		return false
	}

	job.ProgressStage = "Validating audio"
	DbUpdateJob(job)

	ok, reason, probedDur := ValidateAudioIntegrity(audioFile)
	if !ok {
		os.Remove(audioFile)
		job.Status = "failed"
		job.Error = fmt.Sprintf("Audio validation failed: %s", reason)
		job.CompletedAt = time.Now().Format(time.RFC3339)
		DbUpdateJob(job)
		return false
	}

	// Truncation check: the server's only reliable "is this the whole song?"
	// signal. ffprobe gives the real length; expectedDuration comes from the
	// source's own metadata (Soulseek candidate Duration). A clean-disconnect
	// partial reads as COMPLETE to Soulseek but decodes short — this catches it.
	// ponytail: 0.99 floor matches the python size check; tighten if false-negs.
	if expectedDuration > 0 && probedDur > 0 {
		if probedDur < float64(expectedDuration)*0.99 {
			os.Remove(audioFile)
			job.Status = "failed"
			job.Error = fmt.Sprintf("Truncated: %.0fs vs %ds expected (%.0f%%)", probedDur, expectedDuration, probedDur/float64(expectedDuration)*100)
			job.CompletedAt = time.Now().Format(time.RFC3339)
			DbUpdateJob(job)
			log.Printf("[download] Rejected truncated %q: %.0fs < 0.8×%ds", job.SearchQuery, probedDur, expectedDuration)
			return false
		}
		// Wrong-version check: the album import knows the real track length
		// (MusicBrainz). A live version of the same song runs 15-50% longer —
		// a 127%-length "I Am The Man" (Live Version) passed every title/
		// channel heuristic and got tagged as the studio track. 0 = duration
		// unknown → skip, never blocks.
		if job.ExpectedDuration > 0 && probedDur > float64(job.ExpectedDuration)*1.25 {
			os.Remove(audioFile)
			job.Status = "failed"
			job.Error = fmt.Sprintf("Wrong version: %.0fs vs %ds expected — likely a live/extended recording", probedDur, job.ExpectedDuration)
			job.CompletedAt = time.Now().Format(time.RFC3339)
			DbUpdateJob(job)
			log.Printf("[download] Rejected wrong version %q: %.0fs > 1.25×%ds", job.SearchQuery, probedDur, job.ExpectedDuration)
			return false
		}
	}

	minBr := store.GetSettingInt("download_min_bitrate", 0)
	quality := ProbeAudioQuality(audioFile)
	if minBr > 0 && quality != "" {
		br := ExtractBitrateFromQuality(quality)
		if br > 0 && br < minBr {
			os.Remove(audioFile)
			job.Status = "failed"
			job.Error = fmt.Sprintf("Bitrate too low: %dkbps < %dkbps minimum", br, minBr)
			job.CompletedAt = time.Now().Format(time.RFC3339)
			DbUpdateJob(job)
			log.Printf("[download] Rejected %q: bitrate %dkbps below minimum %dkbps", job.SearchQuery, br, minBr)
			return false
		}
	}

	job.ProgressStage = "Tagging file"
	DbUpdateJob(job)
	log.Printf("[download] Tagging %s - %s (album=%q)", job.Artist, job.Title, job.Album)

	if job.Pipeline == "v2" && EnrichFunc != nil {
		job.ProgressStage = "Enriching metadata"
		DbUpdateJob(job)
		EnrichFunc(audioFile, job)
	} else {
		TagAudioFile(audioFile, job.Artist, job.Title, job.Album, job.TrackNumber, job.TrackTotal)
	}

	quality = ProbeAudioQuality(audioFile)

	job.Status = "completed"
	job.AudioQuality = quality
	job.FilePath = audioFile
	job.ProgressStage = "Done"
	job.CompletedAt = time.Now().Format(time.RFC3339)
	DbUpdateJob(job)

	log.Printf("[download] Completed: %s - %s -> %s (%s)", job.Artist, job.Title, audioFile, quality)

	// Scan synchronously — we hold a download slot and this eliminates the
	// race where AutoSort moves the file between the sleep and ScanSingleFile.
	scanner.ScanSingleFile(audioFile)

	// Enrich canonical genre from MusicBrainz now that the track is in memory.
	var enrichedTrack *models.Track
	store.View(func(l *store.Library) {
		for _, tr := range l.Tracks {
			if scanner.ResolveFilePath(tr.FilePath) == audioFile {
				enrichedTrack = tr
				break
			}
		}
	})
	if enrichedTrack != nil && TranscodeWarmFunc != nil {
		TranscodeWarmFunc(enrichedTrack.ID, audioFile)
	}
	if enrichedTrack != nil && enrichedTrack.GenreCanonical == "" && enrichedTrack.GenreSource != "manual" {
		store.SafeGo("enrich-download-genre", func() { enrichDownloadGenre(enrichedTrack.ID, job) })
	}

	// Persist the ffprobe-probed duration immediately. The scanner inserts
	// duration=0 (the tag library doesn't compute it) and duration is otherwise
	// only filled when a track is *played* in the browser. Recording it here
	// means unplayed downloads get a real duration, which arms the review
	// worker's short-duration check and the UI's seek bar.
	if probedDur > 0 {
		durSec := int(probedDur)
		store.Update(func(l *store.Library) {
			for _, tr := range l.Tracks {
				if scanner.ResolveFilePath(tr.FilePath) == audioFile {
					if tr.Duration == 0 {
						tr.Duration = durSec
						store.DB.Exec("UPDATE tracks SET duration = ? WHERE id = ?", durSec, tr.ID)
					}
					break
				}
			}
		})
	}

	if job.AlbumMBID != "" {
		var albumID string
		store.View(func(l *store.Library) {
			for _, tr := range l.Tracks {
				if scanner.ResolveFilePath(tr.FilePath) == audioFile {
					albumID = tr.AlbumID
					break
				}
			}
		})
		if albumID != "" {
			musicbrainz.FetchAndCacheCoverByMBID(albumID, job.AlbumMBID)
		}
	} else {
		// No MBID (common for bulk Soulseek imports). Fall back to a
		// name-based cover search using the track's tag metadata.
		var albumID, artist, album string
		store.View(func(l *store.Library) {
			for _, tr := range l.Tracks {
				if scanner.ResolveFilePath(tr.FilePath) == audioFile {
					albumID = tr.AlbumID
					artist = tr.Artist
					album = tr.Album
					break
				}
			}
		})
		if albumID != "" && artist != "" && album != "" {
			musicbrainz.FetchAndCacheCover(albumID, artist, album)
		}
	}

	if job.PlaylistID != "" && job.Artist != "" && job.Title != "" {
		store.View(func(l *store.Library) {
			for _, tr := range l.Tracks {
				if strings.EqualFold(tr.Artist, job.Artist) && strings.EqualFold(tr.Title, job.Title) {
					store.DbAddTrackToPlaylist(job.PlaylistID, tr.ID)
					log.Printf("[download] Added %s - %s to playlist %s", tr.Artist, tr.Title, job.PlaylistID)
					break
				}
			}
		})
	}
	return true
}

// ProcessSingleDownload routes a job to the configured source and handles
// auto-fallback from YouTube to Soulseek on failure. It is the dispatcher;
// per-source work lives in downloadFromYouTube / downloadFromSoulseek.
func ProcessSingleDownload(job *DownloadJob) {
	source := getDownloadSource()

	// A job already marked Soulseek stays on the Soulseek path when it's
	// resuming a user-acted flow (candidates picked / explicit retry after
	// selection). A merely-failed search must NOT pin the job: in
	// soulseek_preferred mode that skipped the YouTube fallback on every
	// retry, hard-failing tracks YT could supply.
	if job.Source == "soulseek" && (job.CandidatesJSON != "" || job.VideoID != "") {
		downloadFromSoulseek(job)
		return
	}
	if job.Source == "soulseek" && source == "soulseek" {
		downloadFromSoulseek(job)
		return
	}
	if source == "soulseek" {
		// Strict Soulseek: never touch YouTube.
		downloadFromSoulseek(job)
		return
	}
	if source == "soulseek_preferred" {
		// A configuration problem (python/script or credentials missing) is not
		// a Soulseek "failure": falling back would hide the misconfiguration and
		// every rip would quietly come from YouTube. Keep the reason visible.
		if downloadFromSoulseek(job) {
			return
		}
		// Soulseek-preferred mode: if Soulseek failed (no results, all peers
		// unreachable, search timeout after retry), fall back to YouTube so
		// soulseek-preferred mode doesn't hard-fail tracks YT could supply.
		// Quality-conscious: we only reach here on genuine soulseek failure,
		// so FLAC-via-soulseek is still preferred on every successful path.
		// needs_selection/completed are non-failed → we return above-this-check.
		if job.Status != "failed" || FindYtDlp() == "" {
			return
		}
		log.Printf("[download] Soulseek failed for %q (%s); falling back to YouTube", job.SearchQuery, job.Error)
		destDir, safeTitle := computeDest(job)
		cleanupFailedDownload(destDir, safeTitle)
		job.Error = ""
		job.ProgressStage = ""
		job.CompletedAt = ""
		job.Source = "" // let ProcessSingleDownload re-evaluate on any later retry
		downloadFromYouTube(job)
		return
	}

	// "youtube" or "auto".
	ytOK := downloadFromYouTube(job)
	if ytOK || source == "youtube" {
		return
	}
	// auto-mode fallback: YouTube failed; try Soulseek on the same job.
	if !store.GetSettingBool("slsk_enabled", false) || findSlsk() == "" {
		return
	}
	log.Printf("[download] YouTube failed for %q, falling back to Soulseek", job.SearchQuery)
	// Clean up any partial/failed YouTube output before Soulseek writes to the
	// same destDir — otherwise both files survive and the scanner imports duplicates.
	destDir, safeTitle := computeDest(job)
	cleanupFailedDownload(destDir, safeTitle)
	// NOTE: do NOT set job.Source = "soulseek" here. Persisting it would pin the
	// job to Soulseek, so a retry (after this fallback also fails) would skip
	// YouTube entirely. Leaving Source unset lets ProcessSingleDownload
	// re-evaluate getDownloadSource() on each attempt.
	job.Error = ""
	job.ProgressStage = ""
	job.CompletedAt = ""
	downloadFromSoulseek(job)
}

// downloadFromYouTube runs the existing YouTube flow. It returns true when the
// job reached a terminal non-failed state (completed or needs_selection); on
// any failed exit it leaves job.Status="failed" set and returns false so the
// dispatcher can attempt Soulseek fallback.
func downloadFromYouTube(job *DownloadJob) bool {
	ytdlpPath := FindYtDlp()
	if ytdlpPath == "" {
		job.Status = "failed"
		job.Error = "yt-dlp not found. Install with: pip install yt-dlp  OR  apt install yt-dlp  OR  apk add yt-dlp"
		job.CompletedAt = time.Now().Format(time.RFC3339)
		DbUpdateJob(job)
		log.Printf("[download] yt-dlp not found on PATH or known locations")
		return false
	}
	log.Printf("[download] using yt-dlp at %s", ytdlpPath)

	job.Status = "searching"
	job.ProgressStage = "Searching YouTube"
	DbUpdateJob(job)

	var videoID string
	if job.VideoID != "" {
		videoID = job.VideoID
		log.Printf("[download] Using direct video ID %s for %q", videoID, job.SearchQuery)
	} else {
		candidates, serr := SearchYouTubeWithTimeout(job.SearchQuery, job.Artist, job.Title, SearchTimeout, job.ExpectedDuration)
		if serr != nil {
			job.Status = "failed"
			job.Error = fmt.Sprintf("Search failed: %v", serr)
			job.CompletedAt = time.Now().Format(time.RFC3339)
			DbUpdateJob(job)
			log.Printf("[download] Search failed for %q: %v", job.SearchQuery, serr)
			return false
		}
		if len(candidates) == 0 {
			job.Status = "failed"
			job.Error = "No results found on YouTube"
			job.CompletedAt = time.Now().Format(time.RFC3339)
			DbUpdateJob(job)
			return false
		}

		const minConfidence = 40.0
		if candidates[0].Score < minConfidence {
			max := len(candidates)
			if max > 8 {
				max = 8
			}
			toSave := candidates[:max]
			candJSON, _ := json.Marshal(toSave)
			job.CandidatesJSON = string(candJSON)
			job.Status = "needs_selection"
			job.ProgressStage = "Awaiting user selection"
			DbUpdateJob(job)
			log.Printf("[download] Low confidence (%.1f) for %q, waiting for user selection", candidates[0].Score, job.SearchQuery)
			return true
		}

		videoID = candidates[0].VideoID
		log.Printf("[download] Auto-selected %s (score %.1f) for %q", videoID, candidates[0].Score, job.SearchQuery)
	}

	job.ProgressStage = "Found match, preparing download"
	DbUpdateJob(job)

	destDir, safeTitle := computeDest(job)
	os.MkdirAll(destDir, 0755)

	job.Status = "downloading"
	job.Source = "youtube"
	job.ProgressStage = "Downloading audio"
	DbUpdateJob(job)

	outputTemplate := filepath.Join(destDir, safeTitle+".%(ext)s")

	url := fmt.Sprintf("https://www.youtube.com/watch?v=%s", videoID)

	audioFormat := store.GetSetting("download_format", "flac")
	audioQuality := "0"
	switch audioFormat {
	case "mp3":
		audioQuality = store.GetSetting("mp3_bitrate", "v2")
	case "opus":
		audioQuality = store.GetSetting("opus_bitrate", "320k")
	case "best", "m4a":
		audioFormat = "best"
		audioQuality = "0"
	default:
		audioFormat = "flac"
	}

	if !store.GetSettingBool("download_convert_to_flac", true) {
		audioFormat = "best"
	}

	ytArgs := append(YtCommonArgs(),
		"-f", "bestaudio[ext=webm]/bestaudio[ext=m4a]/bestaudio/best",
		"-x",
		"--audio-format", audioFormat,
		"--audio-quality", audioQuality,
		"--embed-thumbnail",
		"--convert-thumbnails", "jpg",
		"--no-warnings",
		"-o", outputTemplate,
		url,
	)

	sleepIfBotted()

	out, cmdErr, timedOut := runDownloadCmd(job.ID, ytdlpPath, ytArgs)
	if timedOut {
		job.Status = "failed"
		job.Error = "Download timed out after " + DownloadTimeout.String()
		job.CompletedAt = time.Now().Format(time.RFC3339)
		DbUpdateJob(job)
		log.Printf("[download] Timed out after %v for %q", DownloadTimeout, job.SearchQuery)
		return false
	}
	if cmdErr != nil {
		if isYtdlp403(out) {
			noteBotBlock()
		}
		// If cookies are present and the failure looks cookie-caused, retry
		// once without them. A cookieless success means the cookies were
		// actively harmful (stale/premium session) — disable them for a while.
		if argsHaveCookies(ytArgs) && shouldRetryWithoutCookies(out) {
			log.Printf("[download] cookie-related failure for %q, retrying without cookies", job.SearchQuery)
			out2, cmdErr2, timedOut2 := runDownloadCmd(job.ID, ytdlpPath, stripCookiesArgs(ytArgs))
			if timedOut2 {
				job.Status = "failed"
				job.Error = "Download timed out after " + DownloadTimeout.String()
				job.CompletedAt = time.Now().Format(time.RFC3339)
				DbUpdateJob(job)
				log.Printf("[download] Timed out after %v for %q", DownloadTimeout, job.SearchQuery)
				return false
			}
			if cmdErr2 == nil {
				noteCookieFailure()
				log.Printf("[download] cookieless retry succeeded for %q — disabling cookies for %v", job.SearchQuery, cookieFailCooldown)
			} else {
				if isYtdlp403(out2) {
					noteBotBlock()
				}
				job.Status = "failed"
				job.Error = userFriendlyError(out2)
				job.CompletedAt = time.Now().Format(time.RFC3339)
				DbUpdateJob(job)
				log.Printf("[download] yt-dlp failed for %q (with and without cookies): %v", job.SearchQuery, cmdErr2)
				return false
			}
		} else {
			job.Status = "failed"
			job.Error = userFriendlyError(out)
			job.CompletedAt = time.Now().Format(time.RFC3339)
			DbUpdateJob(job)
			log.Printf("[download] yt-dlp failed for %q: %v", job.SearchQuery, cmdErr)
			return false
		}
	}

	finalizeDownload(job, FindDownloadedFile(destDir, safeTitle), 0)
	return true
}

// downloadFromSoulseek runs the Soulseek flow (auto-pick only; manual picks go
// through ProcessSlskSelection). It searches, auto-selects on a strong match
// and downloads that exact candidate by username+filename, else surfaces the
// picker by populating CandidatesJSON. Returns true when a configuration
// problem (python/script or credentials missing) short-circuited the job —
// callers must not fall back to YouTube then; the user needs to see the reason.
func downloadFromSoulseek(job *DownloadJob) bool {
	if findSlsk() == "" || slskScriptPath() == "" {
		job.Status = "failed"
		job.Error = "Soulseek unavailable (python3 or script missing)"
		job.CompletedAt = time.Now().Format(time.RFC3339)
		DbUpdateJob(job)
		return true
	}
	if store.GetSetting("slsk_username", "") == "" || store.GetSetting("slsk_password", "") == "" {
		job.Status = "failed"
		job.Error = "Soulseek needs a username AND password (the password is required) — set them in Settings → Downloads"
		job.CompletedAt = time.Now().Format(time.RFC3339)
		DbUpdateJob(job)
		return true
	}

	// Auto-pick path: search and either auto-download a strong match or surface
	// the existing picker by populating CandidatesJSON in the UI shape.
	job.Status = "searching"
	job.Source = "soulseek"
	job.ProgressStage = "Searching Soulseek"
	DbUpdateJob(job)

	// Soulseek search is prone to transient timeouts (peer/network blips).
	// Retry once before failing — recovers a meaningful chunk of jobs that
	// would otherwise die on a single dropped search response.
	// ponytail: single retry, no backoff; SearchTimeout (2m) already bounds cost.
	cands, serr := searchSlsk(slskQuery(job))
	if serr != nil {
		log.Printf("[download] soulseek search failed for %q (%v); retrying once", job.SearchQuery, serr)
		cands, serr = searchSlsk(slskQuery(job))
	}
	if serr != nil {
		job.Status = "failed"
		job.Error = "Soulseek search failed: " + serr.Error()
		job.CompletedAt = time.Now().Format(time.RFC3339)
		DbUpdateJob(job)
		log.Printf("[download] soulseek search failed for %q after retry: %v", job.SearchQuery, serr)
		return false
	}

	if len(cands) > 0 {
		job.ProgressStage = fmt.Sprintf("Found %d results, matching", len(cands))
		DbUpdateJob(job)
	}

	// H2: match against the cleaned title (parentheticals stripped) the same way
	// slskQuery builds the search, so "Money (Remastered 2011)" still matches the
	// "Money" results the search actually returned.
	minBr := store.GetSettingInt("slsk_min_bitrate", 0)
	pickIdx, pickOK := autoPickSlsk(cands, job.Artist, slskCleanTitle(job.Title), job.Title, minBr)
	if !pickOK {
		if len(cands) > 0 {
			// ponytail: only surface strong (artist+title-in-filename) matches to
			// the picker — dumping every raw search result floods the modal with
			// unrelated songs. autoPickSlsk already passed over these on quality
			// gates; show them so the user can override, but never show non-matches.
			strong := make([]slskRawCandidate, 0, len(cands))
			for _, c := range cands {
				if slskStrongMatch(c, job.Artist, slskCleanTitle(job.Title)) {
					strong = append(strong, c)
				}
			}
			if len(strong) == 0 {
				job.Status = "failed"
				job.Error = "No matching Soulseek results (try Search Again)"
				job.CompletedAt = time.Now().Format(time.RFC3339)
				DbUpdateJob(job)
				log.Printf("[download] no strong Soulseek match for %q among %d results", job.SearchQuery, len(cands))
				return false
			}
			if len(strong) > 8 {
				strong = strong[:8]
			}
			candJSON, jerr := slskCandidatesToJSON(strong)
			if jerr != nil {
				job.Status = "failed"
				job.Error = "Failed to encode Soulseek candidates: " + jerr.Error()
				job.CompletedAt = time.Now().Format(time.RFC3339)
				DbUpdateJob(job)
				return false
			}
			job.CandidatesJSON = candJSON
			job.Status = "needs_selection"
			job.Source = "soulseek"
			job.ProgressStage = "Awaiting user selection"
			DbUpdateJob(job)
			log.Printf("[download] %d strong Soulseek matches for %q need user pick", len(strong), job.SearchQuery)
			return false
		}
		job.Status = "failed"
		job.Error = "No Soulseek results"
		job.CompletedAt = time.Now().Format(time.RFC3339)
		DbUpdateJob(job)
		return false
	}

	// Build multi-candidate list. Include ALL candidates (not just strong
	// matches) ranked by size/quality. autoPickSlsk's pick is first, then
	// strong matches, then others. Peers are frequently unreachable behind
	// NAT/firewall, so trying multiple improves success rate dramatically.
	type dlCand struct {
		Username string `json:"username"`
		Filename string `json:"filename"`
		Size     int64  `json:"size,omitempty"`
	}
	displayName := ""
	// Pick the autoPick first, then strong matches, then everything else.
	var ordered []slskRawCandidate
	picked := false
	for _, c := range cands {
		if c.Index == pickIdx {
			ordered = append([]slskRawCandidate{c}, ordered...)
			displayName = c.Username
			picked = true
		} else if slskStrongMatch(c, job.Artist, slskCleanTitle(job.Title)) {
			ordered = append(ordered, c)
		}
	}
	// If autoPick wasn't in cands (shouldn't happen), still proceed
	if !picked {
		for _, c := range cands {
			if c.Index == pickIdx {
				ordered = append([]slskRawCandidate{c}, ordered...)
				displayName = c.Username
				break
			}
		}
	}
	// Prefer known-fast peers: stable-sort everything EXCEPT the autoPick
	// winner (idx 0) by descending reputation. Unknown peers rank equally
	// (0) and keep their existing order, so this never overrides the quality
	// pick — it only reorders the fallback queue so faster peers are tried
	// before slower ones. ponytail: stall_timeout (30s) still cuts anyone
	// who stalls; this just avoids burning that budget on slow peers first.
	if len(ordered) > 2 {
		ranking := slskSpeedRanking(slskCandidateUsernames(ordered[1:]))
		sort.SliceStable(ordered[1:], func(i, j int) bool {
			return ranking[ordered[1+i].Username] > ranking[ordered[1+j].Username]
		})
	}
	// Only try strong matches — non-strong candidates risk downloading
	// completely wrong songs.
	// Cap at 8 candidates
	maxCands := 8
	if len(ordered) > maxCands {
		ordered = ordered[:maxCands]
	}
	topCands := make([]dlCand, len(ordered))
	// Map winning filename → candidate's self-reported duration so we can pass
	// an expected length into finalizeDownload's truncation check. Zero/unknown
	// candidates map to 0 (check is skipped).
	expectedDurByFile := make(map[string]int, len(ordered))
	for i, c := range ordered {
		topCands[i] = dlCand{Username: c.Username, Filename: c.Filename, Size: c.Size}
		if c.Duration != nil && *c.Duration > 0 {
			expectedDurByFile[c.Filename] = *c.Duration
		}
	}
	candListJSON, _ := json.Marshal(topCands)

	job.Status = "downloading"
	job.Source = "soulseek"
	job.ProgressStage = "Downloading from " + displayName
	DbUpdateJob(job)

	// Try candidates until one validates. The python script already loops the
	// list for TRANSFER failures (unreachable peers), but a file that transfers
	// and then fails validation (corrupt/truncated/bitrate) previously failed
	// the whole job — the remaining candidates were abandoned. Drop the failed
	// file and retry the next candidate, up to 3 attempts.
	// ponytail: 3 attempts bounds cost; each attempt is a full download.
	for attempt := 0; attempt < 3; attempt++ {
		audioFile, peer, err := runSlskDownloadMulti(job, string(candListJSON), displayName)
		if err != nil {
			job.Status = "failed"
			job.Error = err.Error()
			job.CompletedAt = time.Now().Format(time.RFC3339)
			DbUpdateJob(job)
			log.Printf("[download] soulseek download failed for %q: %v", job.SearchQuery, err)
			return false
		}
		expected := expectedDurByFile[peer.Filename]
		if finalizeDownload(job, audioFile, expected) {
			if peer.Username != "" {
				recordSlskSpeed(peer.Username, peer.BytesPerSec)
			}
			return false
		}
		// Validation failed — finalizeDownload already marked the job failed
		// and deleted the corrupt file. Remove it from the list and retry.
		log.Printf("[download] %q rejected candidate %s; trying next (%d left)", job.SearchQuery, peer.Filename, len(topCands)-1)
		remaining := topCands[:0]
		for _, c := range topCands {
			if c.Filename != peer.Filename {
				remaining = append(remaining, c)
			}
		}
		topCands = remaining
		if len(topCands) == 0 {
			return false // job already failed by finalizeDownload
		}
		candListJSON, _ = json.Marshal(topCands)
		job.Status = "downloading"
		job.Error = ""
		job.CompletedAt = ""
		job.ProgressStage = "Trying next candidate"
		DbUpdateJob(job)
	}
	return false
}

func SearchYouTubeWithTimeout(query, expectedArtist, expectedTitle string, timeout time.Duration, expectedDurationSec int) ([]YTSearchCandidate, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	candidates, err := SearchYouTubeScored(ctx, query, expectedArtist, expectedTitle, expectedDurationSec)
	if err != nil {
		if ctx.Err() == context.DeadlineExceeded {
			return nil, fmt.Errorf("search timed out after %v", timeout)
		}
		return nil, err
	}
	return candidates, nil
}

type YTSearchCandidate struct {
	VideoID  string  `json:"videoId"`
	Title    string  `json:"title"`
	Channel  string  `json:"channel"`
	Duration int     `json:"duration"`
	Score    float64 `json:"score"`
}

func SearchYouTubeScored(ctx context.Context, query, expectedArtist, expectedTitle string, expectedDurationSec int) ([]YTSearchCandidate, error) {
	ytdlpPath := FindYtDlp()
	if ytdlpPath == "" {
		return nil, fmt.Errorf("yt-dlp not found")
	}

	sleepIfBotted()

	cmd := hideexec.CommandContext(ctx, ytdlpPath,
		"--dump-json",
		"--flat-playlist",
		"--no-warnings",
		fmt.Sprintf("ytsearch10:%s", query),
	)
	output, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("yt-dlp search failed: %w", err)
	}

	musicOutput, musicErr := hideexec.CommandContext(ctx, ytdlpPath,
		"--dump-json",
		"--flat-playlist",
		"--no-warnings",
		"--playlist-end", "5",
		"https://music.youtube.com/search?q="+url.QueryEscape(query),
	).Output()

	type rawResult struct {
		ID         string  `json:"id"`
		Title      string  `json:"title"`
		Channel    string  `json:"channel"`
		Uploader   string  `json:"uploader"`
		Duration   float64 `json:"duration"`
		ViewCount  int     `json:"view_count"`
		Extractor  string  `json:"extractor"`
		WebpageURL string  `json:"webpage_url"`
	}

	var raw []rawResult
	for _, line := range strings.Split(string(output), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var r rawResult
		if err := json.Unmarshal([]byte(line), &r); err != nil {
			continue
		}
		if r.ID != "" && r.Duration > 15 {
			raw = append(raw, r)
		}
	}

	if len(raw) == 0 && musicErr != nil {
		return nil, fmt.Errorf("no results found on YouTube")
	}

	if musicErr == nil {
		for _, line := range strings.Split(string(musicOutput), "\n") {
			line = strings.TrimSpace(line)
			if line == "" {
				continue
			}
			var r rawResult
			if err := json.Unmarshal([]byte(line), &r); err != nil {
				continue
			}
			if r.ID != "" && r.Duration > 15 {
				r.Extractor = "youtube:music"
				raw = append(raw, r)
			}
		}
	}

	seen := make(map[string]bool)
	var deduped []rawResult
	for _, r := range raw {
		if !seen[r.ID] {
			seen[r.ID] = true
			deduped = append(deduped, r)
		}
	}
	raw = deduped

	if len(raw) == 0 {
		return nil, fmt.Errorf("no results found on YouTube")
	}

	candidates := make([]YTSearchCandidate, 0, len(raw))
	for _, r := range raw {
		s := ScoreSearchResult(r.Title, r.Channel, expectedArtist, expectedTitle, r.Duration)
		if r.Extractor == "youtube:music" {
			s += 25
		}
		s += DurationMatchScore(r.Duration, float64(expectedDurationSec))
		candidates = append(candidates, YTSearchCandidate{
			VideoID:  r.ID,
			Title:    r.Title,
			Channel:  r.Channel,
			Duration: int(r.Duration),
			Score:    s,
		})
	}
	sort.Slice(candidates, func(i, j int) bool {
		return candidates[i].Score > candidates[j].Score
	})

	return candidates, nil
}

// DurationMatchScore scores a candidate's duration against the expected
// track length (MusicBrainz, seconds). It is the strongest identity signal
// available: a "Live Version" Topic upload of the same song runs 15-50%
// longer than the studio recording, and title/channel heuristics can't
// tell them apart — the clock can. expected == 0 means "unknown" and the
// function is a no-op (never blocks or penalizes on missing data).
func DurationMatchScore(candidate, expected float64) float64 {
	if expected <= 0 || candidate <= 0 {
		return 0
	}
	diff := candidate - expected
	abs := math.Abs(diff)
	switch {
	case abs <= 10: // exact-enough (uploads vary a few seconds of silence)
		return 60
	case abs <= expected*0.12: // close — plausible upload variance
		return 25
	case diff > expected*0.2: // clearly longer — live/extended/mix
		return -80
	case diff < -expected*0.2: // clearly shorter — clip/edit/preview
		return -80
	default:
		return 0 // ambiguous middle band: no opinion
	}
}

func ScoreSearchResult(title, channel, expectedArtist, expectedTitle string, duration float64) float64 {
	score := 0.0
	t := strings.ToLower(title)
	c := strings.ToLower(channel)
	a := strings.ToLower(expectedArtist)

	if a != "" && strings.Contains(c, a) {
		score += 60
	}
	if a != "" && LevenshteinContains(t, a) {
		score += 40
	}

	if expectedTitle != "" {
		et := strings.ToLower(expectedTitle)
		if strings.Contains(t, et) {
			score += 50
		} else if LevenshteinContains(t, et) {
			score += 30
		}
	}

	lowerWords := []string{
		"karaoke", "instrumental", "cover", "tutorial", "reaction",
		"review", "mashup", "parody", "backing track", "how to play",
		"top 10", "top 5", "compilation", "mix -", "dj mix",
		"8d audio", "bass boosted", "nightcore", "slowed",
		"podcast", "episode", "interview", "vlog", "unboxing",
		"trailer", "teaser", "behind the scenes", "making of",
		"full album stream",
	}
	for _, w := range lowerWords {
		if strings.Contains(t, w) {
			score -= 60
		}
	}

	videoContentWords := []string{
		"gameplay", "walkthrough", "let's play", "stream highlight",
		"funny moments", "fails", "prank", "challenge",
	}
	for _, w := range videoContentWords {
		if strings.Contains(t, w) {
			score -= 80
		}
	}

	if strings.Contains(t, "remix") && !strings.Contains(strings.ToLower(expectedTitle), "remix") {
		score -= 40
	}
	// Live-version penalty (unless the user asked for a live track). Must be
	// strong: auto-generated "- Topic" uploads of LIVE albums stack
	// channel+topic+music bonuses (+45) on a "Live Version" title and
	// otherwise outrank the studio recording — e.g. "Cry (Live Version
	// (Album Version))" beat every studio upload. The audio is a concert
	// performance even though the tags then get stamped as the studio album.
	if !strings.Contains(strings.ToLower(expectedTitle), "live") {
		isLive := false
		for _, f := range strings.Fields(t) {
			// Trim punctuation so "(live)" and "live," match as the word
			// "live"; substring matching would false-positive on "deliver".
			if strings.Trim(f, "()[]{}.,!?:-\"'") == "live" {
				isLive = true
				break
			}
		}
		if !isLive && (strings.Contains(t, "unplugged") || strings.Contains(t, "in concert")) {
			isLive = true
		}
		if isLive {
			score -= 75
		}
	}
	if strings.Contains(t, "feat.") && !strings.Contains(strings.ToLower(expectedTitle), "feat") {
		score -= 10
	}

	// Video-version penalty: "Music Video"/"Official Video"/MV uploads are
	// usually the wrong grab for a music library (intro/outro skits, crowd
	// noise, video edits) — the user asked for the song, not its video. Only
	// applied when the expected title itself doesn't reference a video.
	if !strings.Contains(strings.ToLower(expectedTitle), "video") {
		videoPhrases := []string{
			"official video", "music video", "videoclip", "video clip",
			"video oficial", "official mv", "video lyrics", "lyrics video",
		}
		for _, w := range videoPhrases {
			if strings.Contains(t, w) {
				score -= 35
			}
		}
		if strings.Contains(t, "(mv)") || strings.Contains(t, "[mv]") || strings.Contains(t, " mv ") {
			score -= 35
		}
	}

	upperWords := []string{"official", "audio", "lyric"}
	for _, w := range upperWords {
		if strings.Contains(t, w) {
			score += 10
		}
	}

	musicSignals := []string{
		"provided to youtube", "auto-generated by youtube",
	}
	lowerFull := strings.ToLower(title + " " + channel)
	for _, sig := range musicSignals {
		if strings.Contains(lowerFull, sig) {
			score += 15
		}
	}

	if strings.HasSuffix(c, " - topic") || strings.HasSuffix(c, " topic") {
		score += 20
	}

	if strings.HasSuffix(c, "vevo") {
		score += 10
	}

	nonMusicChannels := []string{
		"games", "gaming", "funny", "fails", "clips",
	}
	channelWords := strings.Fields(c)
	for _, cw := range channelWords {
		for _, nm := range nonMusicChannels {
			if cw == nm {
				score -= 30
			}
		}
	}

	if duration > 60*60 {
		score -= 20
	}
	if duration > 0 && duration < 30 {
		score -= 40
	}

	return score
}

func LevenshteinContains(s, sub string) bool {
	if len(sub) == 0 {
		return false
	}
	subLower := strings.ToLower(sub)
	sLower := strings.ToLower(s)
	if strings.Contains(sLower, subLower) {
		return true
	}
	words := strings.Fields(subLower)
	matched := 0
	for _, w := range words {
		if len(w) > 2 && strings.Contains(sLower, w) {
			matched++
		}
	}
	return matched >= len(words)/2+1
}

// cleanupFailedDownload removes any audio files + yt-dlp temp artifacts in dir
// matching safeTitle. Called before a Soulseek fallback so the two downloads
// don't leave duplicate files.
func cleanupFailedDownload(dir, safeTitle string) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	stem := strings.ToLower(safeTitle)
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		lower := strings.ToLower(name)
		// H7: only delete files whose stem EXACTLY matches safeTitle (not prefix),
		// including partial-file variants (stem.part, stem.mp3.part, stem.ytdl, ...).
		// Bulk rips share destDir across jobs — a bare suffix match would delete
		// sibling jobs' files.
		base := lower
		for _, s := range []string{".part", ".tmp", ".incomplete", ".ytdl"} {
			base = strings.TrimSuffix(base, s)
		}
		base = strings.TrimSuffix(base, filepath.Ext(base))
		if base == stem {
			os.Remove(filepath.Join(dir, name))
		}
	}
}

func FindDownloadedFile(dir, expectedTitle string) string {
	extensions := []string{".flac", ".m4a", ".mp3", ".ogg", ".opus", ".wav", ".webm"}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return ""
	}

	expectedLower := strings.ToLower(expectedTitle)

	var newestMatch string
	var newestTime time.Time

	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		ext := strings.ToLower(filepath.Ext(e.Name()))
		found := false
		for _, supported := range extensions {
			if ext == supported {
				found = true
				break
			}
		}
		if !found {
			continue
		}

		info, err := e.Info()
		if err != nil || info.Size() == 0 {
			continue
		}

		if expectedLower != "" && strings.Contains(strings.ToLower(e.Name()), expectedLower) {
			return filepath.Join(dir, e.Name())
		}

		if info.ModTime().After(newestTime) {
			newestTime = info.ModTime()
			newestMatch = filepath.Join(dir, e.Name())
		}
	}

	return newestMatch
}

// CorruptDecodeErrorThreshold is the ffmpeg error-line count at/above which a
// file is deemed corrupt. Run with `ffmpeg -v error`, which prints one line per
// decode error and nothing else — so a clean file emits zero lines. ANY error
// line is a real decode failure: a localized corrupt region (e.g. a bad seek
// point) can emit as few as 3 lines while still breaking playback, so the
// threshold is 1. End-truncation is caught separately by the duration-ratio
// check in finalizeDownload.
// ponytail: const for now; expose as a setting if false rejections appear.
const CorruptDecodeErrorThreshold = 1

// DecodeCheckAudio decodes the file to /dev/null and counts ffmpeg decode
// errors. This is the only reliable signal for mid-stream corruption: ffprobe
// (used by ValidateAudioIntegrity) reads container headers, which can report a
// valid duration even when the audio frames are broken. firstErr holds the first
// error line for logs/UI. Returns (0,"") when ffmpeg is absent (graceful
// degradation) or the file is clean. Exported so the review integrity scan can
// reuse the exact same check the download pipeline uses.
func DecodeCheckAudio(filePath string) (errorCount int, firstErr string) {
	ffmpegPath := FindFfmpeg()
	if ffmpegPath == "" {
		return 0, ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	// -f null - decodes every frame and discards it; stderr holds errors only.
	// Exit code is unreliable for decode errors (ffmpeg often exits 0 with
	// stderr errors), so we inspect stderr instead.
	out, _ := hideexec.CommandContext(ctx, ffmpegPath, "-v", "error", "-i", filePath, "-f", "null", "-").CombinedOutput()
	s := strings.TrimSpace(string(out))
	if s == "" {
		return 0, ""
	}
	lines := strings.Count(s, "\n") + 1
	first := s
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		first = s[:i]
	}
	return lines, first
}

func ValidateAudioIntegrity(filePath string) (bool, string, float64) {
	ffprobePath := FindFfprobe()
	if ffprobePath == "" {
		return true, "", 0
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	cmd := hideexec.CommandContext(ctx, ffprobePath,
		"-v", "error",
		"-show_entries", "format=duration,size:stream=codec_type",
		"-of", "json",
		filePath,
	)
	output, err := cmd.Output()
	if err != nil {
		return false, fmt.Sprintf("ffprobe failed: %v", err), 0
	}

	var info struct {
		Format struct {
			Duration string `json:"duration"`
			Size     string `json:"size"`
		} `json:"format"`
		Streams []struct {
			CodecType string `json:"codec_type"`
		} `json:"streams"`
	}
	if err := json.Unmarshal(output, &info); err != nil {
		return false, "invalid probe output", 0
	}

	hasAudio := false
	for _, s := range info.Streams {
		if s.CodecType == "audio" {
			hasAudio = true
		}
	}
	if !hasAudio {
		return false, "no audio stream found", 0
	}

	if info.Format.Duration == "" || info.Format.Duration == "N/A" {
		return false, "no duration", 0
	}
	dur, err := strconv.ParseFloat(info.Format.Duration, 64)
	if err != nil || dur <= 0 {
		return false, "invalid duration", 0
	}
	if dur < 10 {
		return false, fmt.Sprintf("duration too short: %.0fs (likely truncated)", dur), 0
	}

	// Decode pass: the ffprobe checks above only inspected container headers.
	// A file with intact headers but broken audio frames (mid-stream corruption
	// from a bad peer/transfer) passes ffprobe yet won't actually decode. This
	// is the gap that let corrupt downloads enter the library.
	if n, first := DecodeCheckAudio(filePath); n >= CorruptDecodeErrorThreshold {
		return false, fmt.Sprintf("audio decode errors (%d): %s", n, first), 0
	}

	return true, "", dur
}

func TagAudioFile(filePath, artist, title, album string, trackNum, trackTotal int) {
	ffmpegPath := FindFfmpeg()
	if ffmpegPath == "" {
		return
	}

	tmpFile := filePath + ".tagged" + filepath.Ext(filePath)

	args := []string{"-y", "-i", filePath,
		"-metadata", fmt.Sprintf("artist=%s", artist),
		"-metadata", fmt.Sprintf("title=%s", title),
		"-metadata", fmt.Sprintf("album=%s", album),
	}
	if trackNum > 0 {
		trackVal := fmt.Sprintf("%d", trackNum)
		if trackTotal > 0 {
			trackVal = fmt.Sprintf("%d/%d", trackNum, trackTotal)
		}
		args = append(args, "-metadata", fmt.Sprintf("track=%s", trackVal))
	}
	args = append(args, "-c", "copy", tmpFile)

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	cmd := hideexec.CommandContext(ctx, ffmpegPath, args...)
	if err := cmd.Run(); err != nil {
		log.Printf("[download] WARNING: tag write failed for %s: %v", filePath, err)
		os.Remove(tmpFile)
		return
	}

	info, err := os.Stat(tmpFile)
	if err != nil || info.Size() == 0 {
		os.Remove(tmpFile)
		return
	}

	if err := os.Rename(tmpFile, filePath); err != nil {
		log.Printf("[download] WARNING: tag rename failed %s -> %s: %v", tmpFile, filePath, err)
		os.Remove(tmpFile)
	}
}

func SanitizeFilename(name string) string {
	return scanner.SanitizePath(name)
}

func ProbeAudioQuality(filePath string) string {
	ffprobePath := FindFfprobe()
	if ffprobePath == "" {
		return ""
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	cmd := hideexec.CommandContext(ctx, ffprobePath,
		"-v", "quiet",
		"-select_streams", "a:0",
		"-show_entries", "stream=codec_name,bit_rate,sample_rate,bits_per_raw_sample",
		"-of", "json",
		filePath,
	)
	output, err := cmd.Output()
	if err != nil {
		return ""
	}

	var info struct {
		Streams []struct {
			CodecName     string `json:"codec_name"`
			BitRate       string `json:"bit_rate"`
			SampleRate    string `json:"sample_rate"`
			BitsPerSample string `json:"bits_per_raw_sample"`
		} `json:"streams"`
	}
	if err := json.Unmarshal(output, &info); err != nil || len(info.Streams) == 0 {
		return ""
	}

	s := info.Streams[0]
	codec := strings.ToUpper(s.CodecName)
	bitRate, _ := strconv.Atoi(s.BitRate)
	sampleRate, _ := strconv.Atoi(s.SampleRate)

	if codec == "FLAC" {
		parts := []string{"FLAC"}
		if sampleRate > 0 {
			parts = append(parts, fmt.Sprintf("%.1fkHz", float64(sampleRate)/1000))
		}
		return strings.Join(parts, " ")
	}

	if bitRate > 0 {
		return fmt.Sprintf("%s %dkbps", codec, bitRate/1000)
	}
	return codec
}

func ExtractBitrateFromQuality(quality string) int {
	parts := strings.Fields(quality)
	for _, p := range parts {
		if strings.HasSuffix(p, "kbps") {
			n, err := strconv.Atoi(strings.TrimSuffix(p, "kbps"))
			if err == nil {
				return n
			}
		}
	}
	return 0
}

// orphanReset resets jobs stuck in active states that have no running command
// AND have been in that state longer than orphanGrace. Called from the watchdog
// (every 2 min) to recover jobs orphaned by panics, crashes, or process kills.
//
// The grace period is the critical part: during the SEARCH phase a job has
// status searching/downloading but NO entry in ActiveJobs (only the download
// subprocess is registered there, not the search). Resetting such a job
// immediately would re-queue it while the original search goroutine is still
// running, causing duplicate downloads, status flapping, and slot exhaustion.
// 45 min comfortably exceeds the longest legitimate no-cmd window: a YouTube
// search (≤2m) or a Soulseek search blocked behind slskLoginMu (which serializes
// behind up to MaxConcurrentDownloads × DownloadTimeout ≈ 30m of downloads).
// Truly-orphaned jobs (goroutine exited without setting a terminal status —
// rare, since the panic recover sets status=failed) are recovered within the
// grace window; restart-time orphans are handled separately by
// RecoverStalledDownloads at boot.
func orphanReset() {
	const orphanGrace = 45 * time.Minute

	DownloadMu.Lock()
	activeIDs := make(map[string]bool, len(ActiveJobs))
	for id := range ActiveJobs {
		activeIDs[id] = true
	}
	now := time.Now()
	DownloadMu.Unlock()

	stuck := []string{"searching", "downloading", "tagging"}
	for _, status := range stuck {
		rows, err := store.DB.Query("SELECT id FROM download_jobs WHERE status = ?", status)
		if err != nil {
			continue
		}
		var candidates []string
		for rows.Next() {
			var id string
			rows.Scan(&id)
			if activeIDs[id] {
				// Has a running command — genuinely active. Clear any stale
				// first-seen entry so a later genuine orphan starts a fresh
				// grace window.
				DownloadMu.Lock()
				delete(orphanFirstSeen, id)
				DownloadMu.Unlock()
				continue
			}
			candidates = append(candidates, id)
		}
		rows.Close()

		for _, id := range candidates {
			DownloadMu.Lock()
			first, seen := orphanFirstSeen[id]
			if !seen {
				// First tick we've noticed this job orphaned — start the clock
				// and leave it alone (it's almost certainly mid-search).
				orphanFirstSeen[id] = now
				DownloadMu.Unlock()
				continue
			}
			age := now.Sub(first)
			DownloadMu.Unlock()
			if age < orphanGrace {
				continue
			}
			DownloadMu.Lock()
			delete(orphanFirstSeen, id)
			DownloadMu.Unlock()
			store.DB.Exec("UPDATE download_jobs SET status='queued', progress_stage='' WHERE id=?", id)
			log.Printf("[download-watchdog] Reset orphaned job %s from %s to queued (no active command for %v)", id, status, age)
		}
	}

	// Drop first-seen entries for jobs that are no longer in an active status
	// (completed/failed/queued/deleted) so the map can't grow unbounded.
	live := make(map[string]bool)
	for _, status := range stuck {
		rows, err := store.DB.Query("SELECT id FROM download_jobs WHERE status = ?", status)
		if err != nil {
			continue
		}
		for rows.Next() {
			var id string
			rows.Scan(&id)
			live[id] = true
		}
		rows.Close()
	}
	DownloadMu.Lock()
	for id := range orphanFirstSeen {
		if !live[id] {
			delete(orphanFirstSeen, id)
		}
	}
	DownloadMu.Unlock()
}

func RecoverStalledDownloads() {
	stalled := []string{"searching", "downloading", "tagging"}
	for _, status := range stalled {
		// M5: if a job's file already exists on disk, mark it completed instead of re-queuing.
		rows, err := store.DB.Query("SELECT id, file_path FROM download_jobs WHERE status = ?", status)
		if err == nil {
			var completedIDs []string
			for rows.Next() {
				var id, fp string
				rows.Scan(&id, &fp)
				if fp != "" {
					if _, statErr := os.Stat(fp); statErr == nil {
						completedIDs = append(completedIDs, id)
					}
				}
			}
			rows.Close()
			for _, id := range completedIDs {
				store.DB.Exec("UPDATE download_jobs SET status = 'completed', progress_stage = '', error = '' WHERE id = ?", id)
				log.Printf("[download] Recovered stalled job %s as completed (file exists on disk)", id)
			}
		}
		result, err := store.DB.Exec("UPDATE download_jobs SET status = 'queued', progress_stage = '', error = '' WHERE status = ?", status)
		if err == nil {
			if affected, _ := result.RowsAffected(); affected > 0 {
				log.Printf("[download] Recovered %d stalled %s jobs back to queued", affected, status)
			}
		}
	}
	go ProcessDownloadQueue()
}

func DownloadWatchdog() {
	ticker := time.NewTicker(2 * time.Minute)
	defer ticker.Stop()
	for range ticker.C {
		func() {
			defer func() {
				if r := recover(); r != nil {
					log.Printf("[download-watchdog] panic recovered: %v\n%s", r, debug.Stack())
				}
				store.WorkerDone("download-watchdog", nil)
			}()
			store.WorkerStart("download-watchdog")

			DownloadMu.Lock()
			now := time.Now()
			for jobID, startTime := range ActiveJobTime {
				if now.Sub(startTime) > DownloadTimeout+time.Minute {
					if cmd, ok := ActiveJobs[jobID]; ok && cmd.Process != nil {
						log.Printf("[download-watchdog] Killing stalled job %s (running %v)", jobID, now.Sub(startTime))
						cmd.Process.Kill()
					}
					// H11: remove the killed job so the watchdog doesn't re-kill
					// it every tick forever. The owning runDownloadCmd/runSlskDownload
					// defer also cleans up, but those may be blocked on the killed
					// process's IO; clearing here is belt-and-suspenders.
					delete(ActiveJobs, jobID)
					delete(ActiveJobTime, jobID)
				}
			}
			DownloadMu.Unlock()

			// Reset orphaned jobs: stuck in searching/downloading/tagging with
			// no active command processing them. This happens when a goroutine
			// exits (panic, crash) without updating the job status.
			orphanReset()

			jobs, _ := DbGetQueuedJobs()
			if len(jobs) > 0 {
				DownloadMu.Lock()
				active := DownloadActive
				DownloadMu.Unlock()
				if active < MaxConcurrentDownloads() {
					store.SafeGo("process-queue", func() { ProcessDownloadQueue() })
				}
			}
		}()
	}
}

func userFriendlyError(output string) string {
	out := strings.ToLower(output)
	switch {
	case strings.Contains(out, "sign in to confirm your age") || strings.Contains(out, "age-restricted"):
		return "Age-restricted video — add YouTube cookies in Settings to download"
	case strings.Contains(out, "sign in to confirm you're not a bot") || strings.Contains(out, "not a bot") || strings.Contains(out, "forbidden") || strings.Contains(out, "403"):
		return "YouTube blocked the request (403) — add cookies in Settings, or try another Player Client"
	case strings.Contains(out, "private video"):
		return "Private video — not downloadable"
	case strings.Contains(out, "video unavailable"):
		return "Video unavailable — it may be private, deleted, or region-restricted"
	case strings.Contains(out, "http error 429") || strings.Contains(out, "too many requests"):
		return "YouTube rate limit (429) — try again later"
	case strings.Contains(out, "requested format is not available") || strings.Contains(out, "format is not available"):
		return "Requested audio format unavailable — cookies may be stale; re-export them in Settings"
	case strings.Contains(out, "unable to extract") || strings.Contains(out, "failed to extract"):
		return "YouTube metadata extraction failed — site may have changed; try updating yt-dlp"
	case strings.Contains(out, "unable to download webpage") || strings.Contains(out, "timed out"):
		return "Network error or timeout — check connection and retry"
	case strings.Contains(out, "yt-dlp not found"):
		return "yt-dlp not installed"
	}
	if len(output) > 200 {
		return strings.TrimSpace(output[:200])
	}
	return strings.TrimSpace(output)
}
