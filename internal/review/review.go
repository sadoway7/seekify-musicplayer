package review

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"log"
	"musicapp/internal/downloads"
	"musicapp/internal/hideexec"
	"musicapp/internal/models"
	"musicapp/internal/musicbrainz"
	"musicapp/internal/store"
	"net/http"
	"os"
	"path/filepath"
	"runtime/debug"
	"strconv"
	"strings"
	"sync"
	"time"
)

var (
	ReviewMu     sync.Mutex
	ReviewActive bool
	ReviewWake   = make(chan struct{}, 1)
)

var (
	enrichMu     sync.Mutex
	enrichActive bool // guard: enrichMu
)

// externalFlags are set outside the periodic worker (runtime playback failure,
// confirmed decode corruption) and are not recomputed by its checks. RunReviewBatch
// preserves them across stale rechecks so they aren't wiped to reviewed_ok.
var externalFlags = map[string]bool{"playback_error": true, "corrupt_audio": true}

func writeJSON(w http.ResponseWriter, v interface{}) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(v)
}

type ReviewProgressInfo struct {
	sync.RWMutex
	CurrentTrack string
	CurrentID    string
	Checked      int
	Total        int
	Active       bool
}

type ReviewLogInfo struct {
	sync.RWMutex
	Entries []string
}

// reviewLogMax caps the in-memory scan log. Without it a 5,000-track scan
// appended a line per track and every client poll shipped the whole thing.
const reviewLogMax = 500

// appendReviewLog adds a line, dropping the oldest when the cap is hit.
func appendReviewLog(line string) {
	ReviewLogData.Lock()
	ReviewLogData.Entries = append(ReviewLogData.Entries, line)
	if len(ReviewLogData.Entries) > reviewLogMax {
		ReviewLogData.Entries = ReviewLogData.Entries[len(ReviewLogData.Entries)-reviewLogMax:]
	}
	ReviewLogData.Unlock()
}

var (
	ReviewProgressData ReviewProgressInfo
	ReviewLogData      ReviewLogInfo
	enrichLastError    string
	enrichProgress     struct {
		sync.RWMutex
		Checked      int
		Total        int
		CurrentTrack string
	}
)

// Integrity-scan state. Mirrors the enrich pattern: a dedicated mutex + active
// flag + progress struct, reported via ReviewProgressHandler when active. Used
// by the on-demand "scan for corrupt audio" admin action.
var (
	integrityMu       sync.Mutex
	integrityActive   bool // guard: integrityMu
	integrityProgress struct {
		sync.RWMutex
		Checked      int
		Total        int
		CurrentTrack string
		Corrupt      int
	}
)

func InitReviewTables() {
	store.DB.Exec(`CREATE TABLE IF NOT EXISTS track_reviews (
		track_id TEXT PRIMARY KEY,
		status TEXT NOT NULL DEFAULT 'unchecked',
		flags TEXT NOT NULL DEFAULT '[]',
		checked_at TEXT NOT NULL DEFAULT '',
		reviewer TEXT NOT NULL DEFAULT ''
	)`)
	store.DB.Exec(`ALTER TABLE track_reviews ADD COLUMN checked_at TEXT NOT NULL DEFAULT ''`)
	store.DB.Exec(`ALTER TABLE track_reviews ADD COLUMN reviewer TEXT NOT NULL DEFAULT ''`)
}

func DbSetReviewStatus(trackID, status, flags, reviewer string) {
	store.DB.Exec(`INSERT INTO track_reviews (track_id, status, flags, checked_at, reviewer)
		VALUES (?, ?, ?, datetime('now'), ?)
		ON CONFLICT(track_id) DO UPDATE SET
			status = excluded.status,
			flags = excluded.flags,
			checked_at = datetime('now'),
			reviewer = excluded.reviewer`,
		trackID, status, flags, reviewer)
	// Review statuses are embedded in /api/library responses (and ETag'd on
	// the library version), so every status write must invalidate it. Bumping
	// here - the single choke point - keeps callers from having to remember.
	store.LibraryVersion.Add(1)
}

// DbSeedReviewUnchecked creates an "unchecked" review row only if none exists.
// Used by the scanner on file import so re-imports don't clobber an existing
// human approval (reviewed_ok) back to unchecked.
func DbSeedReviewUnchecked(trackID string) {
	store.DB.Exec(`INSERT INTO track_reviews (track_id, status, flags, checked_at, reviewer)
		VALUES (?, 'unchecked', '[]', datetime('now'), '')
		ON CONFLICT(track_id) DO NOTHING`, trackID)
}

func DbGetReviewCounts() map[string]int {
	counts := map[string]int{"unchecked": 0, "needs_review": 0, "reviewed_ok": 0}
	rows, err := store.DB.Query("SELECT track_id, status FROM track_reviews")
	if err != nil {
		return counts
	}
	defer rows.Close()
	for rows.Next() {
		var trackID, status string
		rows.Scan(&trackID, &status)
		if store.GetTrack(trackID) == nil {
			continue
		}
		counts[status]++
	}
	return counts
}

func DbGetTracksByReviewStatus(status string, limit int) []string {
	var rows *sql.Rows
	var err error
	if limit > 0 {
		rows, err = store.DB.Query("SELECT track_id FROM track_reviews WHERE status = ? LIMIT ?", status, limit)
	} else {
		rows, err = store.DB.Query("SELECT track_id FROM track_reviews WHERE status = ?", status)
	}
	if err != nil {
		return nil
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		rows.Scan(&id)
		if store.GetTrack(id) == nil {
			continue
		}
		ids = append(ids, id)
	}
	return ids
}

// DbGetStaleReviewTracks returns track IDs with the given status whose
// checked_at is older than age (or NULL). Used to re-evaluate needs_review
// tracks so stale flags clear once the triggering condition resolves (e.g.
// duration populated after the original no_duration flag).
func DbGetStaleReviewTracks(status string, age time.Duration, limit int) []string {
	cutoff := time.Now().UTC().Add(-age).Format("2006-01-02 15:04:05")
	rows, err := store.DB.Query(
		"SELECT track_id FROM track_reviews WHERE status = ? AND (checked_at IS NULL OR checked_at < ?) ORDER BY checked_at ASC LIMIT ?",
		status, cutoff, limit)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		rows.Scan(&id)
		if store.GetTrack(id) == nil {
			continue
		}
		ids = append(ids, id)
	}
	return ids
}

func DbGetReviewTotal(flags ...string) int {
	where, args := reviewFlagWhere(flags)
	var count int
	store.DB.QueryRow("SELECT COUNT(*) FROM track_reviews WHERE "+where, args...).Scan(&count)
	return count
}

func reviewFlagWhere(flags []string) (string, []interface{}) {
	where := "status = 'needs_review'"
	var args []interface{}
	for _, f := range flags {
		if f == "" {
			continue
		}
		where += " AND flags LIKE ?"
		args = append(args, `%"`+f+`"%`)
	}
	return where, args
}

func DbGetReviewForTrack(trackID string) (string, []string) {
	var status, flagsJSON string
	err := store.DB.QueryRow("SELECT status, flags FROM track_reviews WHERE track_id = ?", trackID).Scan(&status, &flagsJSON)
	if err == sql.ErrNoRows {
		return "unchecked", nil
	}
	var flags []string
	json.Unmarshal([]byte(flagsJSON), &flags)
	return status, flags
}

func DbGetReviewTracksPage(limit, offset int, flags ...string) []models.Track {
	where, args := reviewFlagWhere(flags)
	query := "SELECT track_id, flags FROM track_reviews WHERE " + where + " LIMIT ? OFFSET ?"
	args = append(args, limit, offset)
	rows, err := store.DB.Query(query, args...)
	if err != nil {
		return []models.Track{}
	}
	defer rows.Close()
	type row struct {
		id    string
		flags string
	}
	var rowBuf []row
	for rows.Next() {
		var trackID, flagsJSON string
		rows.Scan(&trackID, &flagsJSON)
		rowBuf = append(rowBuf, row{trackID, flagsJSON})
	}
	var result []models.Track
	var orphanIDs []string
	store.View(func(l *store.Library) {
		result = make([]models.Track, 0, len(rowBuf))
		for _, r := range rowBuf {
			t, exists := l.Tracks[r.id]
			if !exists {
				orphanIDs = append(orphanIDs, r.id)
				continue
			}
			cp := *t
			cp.ReviewStatus = "needs_review"
			json.Unmarshal([]byte(r.flags), &cp.ReviewFlags)
			result = append(result, cp)
		}
	})
	if len(orphanIDs) > 0 {
		store.SafeGo("review-cleanup", func() { cleanupOrphanedReviewIDs(orphanIDs) })
	}
	return result
}

func DbLoadAllReviewStatuses() map[string]struct {
	Status string
	Flags  []string
} {
	rows, err := store.DB.Query("SELECT track_id, status, flags FROM track_reviews")
	if err != nil {
		return nil
	}
	defer rows.Close()
	result := make(map[string]struct {
		Status string
		Flags  []string
	})
	for rows.Next() {
		var trackID, status, flagsJSON string
		rows.Scan(&trackID, &status, &flagsJSON)
		var flags []string
		json.Unmarshal([]byte(flagsJSON), &flags)
		result[trackID] = struct {
			Status string
			Flags  []string
		}{status, flags}
	}
	return result
}

func DbResetAllReviews() {
	// Preserve manually-approved tracks (reviewer='manual') so user
	// approvals survive rechecks. Short-title tracks like "OK"/"RN" would
	// otherwise re-flag forever.
	store.DB.Exec("UPDATE track_reviews SET status = 'unchecked', flags = '[]', checked_at = '', reviewer = '' WHERE NOT (status = 'reviewed_ok' AND reviewer = 'manual')")
}

func DbDeleteReview(trackID string) {
	store.DB.Exec("DELETE FROM track_reviews WHERE track_id = ?", trackID)
}

func SeedMissingReviewTracks() {
	trackIDs := make([]string, 0, store.TrackCount())
	store.View(func(l *store.Library) {
		for id := range l.Tracks {
			trackIDs = append(trackIDs, id)
		}
	})

	rows, err := store.DB.Query("SELECT track_id FROM track_reviews")
	if err != nil {
		return
	}
	existing := make(map[string]bool, len(trackIDs))
	for rows.Next() {
		var id string
		rows.Scan(&id)
		existing[id] = true
	}
	rows.Close()

	count := 0
	for _, id := range trackIDs {
		if !existing[id] {
			DbSetReviewStatus(id, "unchecked", "[]", "")
			count++
		}
	}
	if count > 0 {
		log.Printf("[review] Seeded %d existing tracks for review", count)
	}
}

func CleanupOldReviewFlags() {
	rows, err := store.DB.Query("SELECT track_id, flags FROM track_reviews WHERE flags LIKE '%missing_track_number%' OR flags LIKE '%missing_year%'")
	if err != nil {
		return
	}
	defer rows.Close()
	type item struct {
		id    string
		flags string
	}
	var items []item
	for rows.Next() {
		var i item
		rows.Scan(&i.id, &i.flags)
		items = append(items, i)
	}
	for _, i := range items {
		var flags []string
		json.Unmarshal([]byte(i.flags), &flags)
		var cleaned []string
		for _, f := range flags {
			if f != "missing_track_number" && f != "missing_year" {
				cleaned = append(cleaned, f)
			}
		}
		if len(cleaned) == 0 {
			cleaned = []string{}
		}
		flagsJSON, _ := json.Marshal(cleaned)
		status := "needs_review"
		if len(cleaned) == 0 {
			status = "reviewed_ok"
		}
		DbSetReviewStatus(i.id, status, string(flagsJSON), "cleanup")
	}
	if len(items) > 0 {
		log.Printf("[review] Cleaned up %d tracks with removed flags", len(items))
	}
}

func cleanupOrphanedReviewIDs(ids []string) {
	for _, id := range ids {
		store.DB.Exec("DELETE FROM track_reviews WHERE track_id = ?", id)
	}
	if len(ids) > 0 {
		log.Printf("[review] Cleaned up %d orphaned review records", len(ids))
	}
}

func CleanupOrphanedReviews() {
	existingIDs := make([]string, 0, store.TrackCount())
	store.View(func(l *store.Library) {
		for id := range l.Tracks {
			existingIDs = append(existingIDs, id)
		}
	})

	rows, err := store.DB.Query("SELECT track_id FROM track_reviews")
	if err != nil {
		return
	}
	reviewed := make(map[string]bool, len(existingIDs))
	for rows.Next() {
		var id string
		rows.Scan(&id)
		reviewed[id] = true
	}
	rows.Close()

	count := 0
	for _, id := range existingIDs {
		if !reviewed[id] {
			DbSetReviewStatus(id, "unchecked", "[]", "")
			count++
		}
	}

	var orphans int64
	if result, err := store.DB.Exec("DELETE FROM track_reviews WHERE track_id NOT IN (SELECT id FROM tracks)"); err == nil {
		orphans, _ = result.RowsAffected()
	}

	if count > 0 || orphans > 0 {
		log.Printf("[review] Seeded %d new review rows, cleaned up %d orphaned review rows", count, orphans)
	}
}

func DbInsertUncheckedReviews(newTracks map[string]*models.Track) {
	if len(newTracks) == 0 {
		return
	}
	rows, err := store.DB.Query("SELECT track_id FROM track_reviews")
	if err != nil {
		return
	}
	existing := map[string]bool{}
	for rows.Next() {
		var id string
		if rows.Scan(&id) == nil {
			existing[id] = true
		}
	}
	rows.Close()

	tx, err := store.DB.Begin()
	if err != nil {
		log.Printf("[review] ERROR: DB.Begin failed in DbInsertUncheckedReviews: %v", err)
		return
	}
	for id := range newTracks {
		if !existing[id] {
			tx.Exec(`INSERT OR IGNORE INTO track_reviews (track_id, status, flags, checked_at, reviewer) VALUES (?, 'unchecked', '[]', datetime('now'), '')`, id)
		}
	}
	tx.Commit()
}

func saveGenreResult(trackID, canonical, source string, checkedAt int64) bool {
	saved := false
	store.Update(func(l *store.Library) {
		track, ok := l.Tracks[trackID]
		if !ok {
			return
		}
		if track.GenreCanonical != "" || track.GenreCheckedAt != 0 {
			return
		}
		if _, err := store.DB.Exec(`UPDATE tracks SET genre_canonical = ?, genre_source = ?, genre_checked_at = ? WHERE id = ?`,
			canonical, source, checkedAt, trackID); err != nil {
			log.Printf("[review-enrich] genre result save failed for %s: %v", trackID, err)
			return
		}
		track.GenreCanonical = canonical
		track.GenreSource = source
		track.GenreCheckedAt = checkedAt
		saved = true
	})
	return saved
}

func DbUpdateTrackMeta(trackID string, fields map[string]interface{}) {
	store.Update(func(l *store.Library) {
		track, exists := l.Tracks[trackID]
		if !exists {
			return
		}
		genreChanged := false
		if v, ok := fields["title"].(string); ok && v != "" {
			track.Title = v
		}
		if v, ok := fields["artist"].(string); ok && v != "" {
			track.Artist = v
		}
		if v, ok := fields["album"].(string); ok && v != "" {
			track.Album = v
		}
		if v, ok := fields["albumArtist"].(string); ok {
			track.AlbumArtist = v
		}
		if v, ok := fields["trackNumber"].(float64); ok {
			track.TrackNumber = int(v)
		}
		if v, ok := fields["year"].(float64); ok {
			track.Year = int(v)
		}
		if v, ok := fields["genreCanonical"].(string); ok {
			genres := models.CanonicalGenres(v)
			if len(genres) == 0 && strings.TrimSpace(v) != "" {
				track.GenreCanonical = strings.TrimSpace(v)
			} else if len(genres) > 0 {
				track.GenreCanonical = strings.Join(genres, ", ")
			}
			track.GenreSource = "manual"
			track.GenreCheckedAt = 0
			if track.Genre != "" && track.GenreCanonical != "" {
				track.Genre = track.GenreCanonical
			}
			genreChanged = true
		}
		if track.AlbumArtist == "" {
			track.AlbumArtist = track.Artist
		}
		oldAlbumID := track.AlbumID
		if track.Album != "" {
			track.AlbumID = models.GenerateAlbumID(track.AlbumArtist, track.Album)
		} else {
			track.AlbumID = models.GenerateID("single:" + trackID)
		}
		if oldAlbumID != "" && track.AlbumID != oldAlbumID {
			store.MoveCustomCover(oldAlbumID, track.AlbumID)
		}
		track.HasMetadata = true

		store.DbUpdateTrackMetadata(track.ID, track.Title, track.Artist, track.Album, track.AlbumArtist)

		if tn, ok := fields["trackNumber"].(float64); ok {
			store.DB.Exec("UPDATE tracks SET track_number = ? WHERE id = ?", int(tn), track.ID)
		}
		if yr, ok := fields["year"].(float64); ok {
			store.DB.Exec("UPDATE tracks SET year = ? WHERE id = ?", int(yr), track.ID)
		}
		if genreChanged {
			store.DB.Exec("UPDATE tracks SET genre = CASE WHEN ? = '' THEN genre ELSE ? END, genre_canonical = ?, genre_source = ?, genre_checked_at = ? WHERE id = ?",
				track.Genre, track.Genre, track.GenreCanonical, track.GenreSource, track.GenreCheckedAt, track.ID)
		}

		musicbrainz.RebuildAlbums(l)
	})

	DbSetReviewStatus(trackID, "reviewed_ok", "[]", "manual")
}

func ResolveTrackFilePath(track *models.Track) string {
	if strings.Contains(track.FilePath, ":") {
		parts := strings.SplitN(track.FilePath, ":", 2)
		prefix := parts[0]
		relPath := parts[1]
		if dir, ok := store.MusicDirs[prefix]; ok {
			return filepath.Join(dir, relPath)
		}
	}
	return filepath.Join(store.MusicDir, track.FilePath)
}

func ReviewDeleteTrack(trackID string) error {
	track := store.GetTrack(trackID)
	if track == nil {
		return nil
	}
	fullPath := ResolveTrackFilePath(track)

	if err := os.Remove(fullPath); err != nil && !os.IsNotExist(err) {
		return err
	}

	store.Update(func(l *store.Library) {
		delete(l.Tracks, trackID)
		store.DbDeleteTrack(trackID)
		DbDeleteReview(trackID)
		musicbrainz.RebuildAlbums(l)
	})

	return nil
}

func ReviewDeleteAllFlagged() (int, error) {
	ids := DbGetTracksByReviewStatus("needs_review", 0)
	if len(ids) == 0 {
		return 0, nil
	}

	type item struct {
		id   string
		path string
	}
	items := make([]item, 0, len(ids))
	store.View(func(l *store.Library) {
		for _, id := range ids {
			if track, exists := l.Tracks[id]; exists {
				items = append(items, item{id, ResolveTrackFilePath(track)})
			}
		}
	})

	for _, it := range items {
		if err := os.Remove(it.path); err != nil && !os.IsNotExist(err) {
			log.Printf("[review] delete-all: failed to remove %s: %v", it.path, err)
		}
	}

	store.Update(func(l *store.Library) {
		for _, it := range items {
			delete(l.Tracks, it.id)
			store.DbDeleteTrack(it.id)
			DbDeleteReview(it.id)
		}
		musicbrainz.RebuildAlbums(l)
	})

	if len(items) > 0 {
		log.Printf("[review] Deleted all flagged tracks: %d removed", len(items))
	}
	return len(items), nil
}

func dbGetReviewIDs(flags []string) []string {
	where, args := reviewFlagWhere(flags)
	rows, err := store.DB.Query("SELECT track_id FROM track_reviews WHERE "+where, args...)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		rows.Scan(&id)
		ids = append(ids, id)
	}
	return ids
}

func ReviewApproveFlagged(flags []string) (int, error) {
	ids := dbGetReviewIDs(flags)
	if len(ids) == 0 {
		return 0, nil
	}
	store.Update(func(l *store.Library) {
		for _, id := range ids {
			DbSetReviewStatus(id, "reviewed_ok", "[]", "manual")
			if t, ok := l.Tracks[id]; ok {
				t.ReviewStatus = "reviewed_ok"
				t.ReviewFlags = nil
			}
		}
	})
	return len(ids), nil
}

func ReviewDeleteFlagged(flags []string) (int, error) {
	ids := dbGetReviewIDs(flags)
	if len(ids) == 0 {
		return 0, nil
	}

	type item struct {
		id   string
		path string
	}
	items := make([]item, 0, len(ids))
	store.View(func(l *store.Library) {
		for _, id := range ids {
			if track, exists := l.Tracks[id]; exists {
				items = append(items, item{id, ResolveTrackFilePath(track)})
			}
		}
	})

	for _, it := range items {
		if err := os.Remove(it.path); err != nil && !os.IsNotExist(err) {
			log.Printf("[review] bulk-delete: failed to remove %s: %v", it.path, err)
		}
	}

	store.Update(func(l *store.Library) {
		for _, it := range items {
			delete(l.Tracks, it.id)
			store.DbDeleteTrack(it.id)
			DbDeleteReview(it.id)
		}
		musicbrainz.RebuildAlbums(l)
	})

	log.Printf("[review] Bulk deleted flagged tracks: %d removed", len(items))
	return len(items), nil
}

// --- Review check functions ---

// trackHasEffectiveCover reports whether a track would display cover art in
// the UI. Cover art is resolved at the ALBUM level (keyed by AlbumID) from
// multiple sources, so checking only the per-track t.HasCover flag (which is
// true only when the individual file has an embedded picture tag) produces
// false-positive "no_cover" flags for tracks whose album has art from a
// sibling track, MusicBrainz, Cover Art Archive, Deezer, or a custom upload.
func trackHasEffectiveCover(t *models.Track) bool {
	if t.HasCover {
		return true
	}
	if t.AlbumID == "" {
		return false
	}
	if store.IsCustomCover(t.AlbumID) {
		return true
	}
	store.CoverMu.RLock()
	_, cached := store.CoverCache[t.AlbumID]
	store.CoverMu.RUnlock()
	if cached {
		return true
	}
	if a := store.GetAlbum(t.AlbumID); a != nil && a.HasCover {
		return true
	}
	coverPath := filepath.Join(store.MusicDir, "images", t.AlbumID+".jpg")
	if _, err := os.Stat(coverPath); err == nil {
		return true
	}
	return false
}

func CheckMetadataCompleteness(t *models.Track) []string {
	var flags []string
	title := strings.TrimSpace(t.Title)
	artist := strings.TrimSpace(t.Artist)
	album := strings.TrimSpace(t.Album)

	if store.GetSettingBool("review_flag_missing_title", true) {
		if title == "" || IsGenericName(title, []string{"unknown title", "untitled", "title"}) {
			flags = append(flags, "missing_title")
		}
	}
	if store.GetSettingBool("review_flag_missing_artist", true) {
		if artist == "" || IsGenericName(artist, []string{"unknown artist", "unknown"}) {
			flags = append(flags, "missing_artist")
		}
	}
	if store.GetSettingBool("review_flag_missing_album", true) {
		if album == "" || IsGenericName(album, []string{"unknown album"}) {
			titlePresent := title != "" && !IsGenericName(title, []string{"unknown title", "untitled", "title"})
			artistPresent := artist != "" && !IsGenericName(artist, []string{"unknown artist", "unknown"})
			if !(titlePresent && artistPresent && trackHasEffectiveCover(t)) {
				flags = append(flags, "missing_album")
			}
		}
	}
	if store.GetSettingBool("review_flag_missing_genre", true) {
		if t.GenreCanonical == "" {
			flags = append(flags, "missing_genre")
		}
	}
	if store.GetSettingBool("review_flag_no_cover", false) {
		if !trackHasEffectiveCover(t) {
			flags = append(flags, "no_cover")
		}
	}
	return flags
}

func CheckSuspiciousNaming(t *models.Track) []string {
	var flags []string
	titleLower := strings.ToLower(t.Title)
	artistLower := strings.ToLower(t.Artist)
	combined := titleLower + " " + artistLower

	suspiciousWords := []string{"episode", "podcast", "audiobook", "chapter", "interview",
		"commentary", "copy of", "draft", "final mix", "untitled", "recorded",
		"official", "video"}
	for _, word := range suspiciousWords {
		if strings.Contains(combined, word) {
			flags = append(flags, "suspicious_title")
			break
		}
	}

	videoWords := []string{"video", " cam ", "concert footage", "bootleg", "promo",
		"teaser", "trailer", "snippet", "clip", "behind the scenes", "making of",
		"live cam", "audience recording"}
	for _, word := range videoWords {
		if strings.Contains(combined, word) {
			flags = append(flags, "suspicious_video")
			break
		}
	}

	coverWords := []string{"karaoke", "backing track", "bad cover", "amateur cover",
		"cover by", "performed by", "tribute"}
	for _, word := range coverWords {
		if strings.Contains(combined, word) {
			flags = append(flags, "suspicious_cover")
			break
		}
	}

	if strings.TrimSpace(t.Title) == strings.TrimSpace(t.Artist) && t.Title != "" {
		flags = append(flags, "artist_equals_title")
	}

	if len(t.Title) > 0 && len(t.Title) < 3 {
		flags = append(flags, "very_short_title")
	}
	if len(t.Title) > 200 {
		flags = append(flags, "very_long_title")
	}

	if store.GetSettingBool("review_flag_filename_derived", true) {
		if IsFilenameDerived(t) {
			flags = append(flags, "filename_derived")
		}
	}

	return flags
}

func CheckDuration(t *models.Track, otherFlags []string) []string {
	var flags []string
	// A zero duration means ffprobe never recorded one and the track has never
	// been played in-browser. After downloads persist probed duration this is
	// rare and usually means a corrupt/unreadable file - flag it for review.
	if t.Duration == 0 {
		flags = append(flags, "no_duration")
	} else if t.Duration < 30 {
		flags = append(flags, "short_duration")
	}
	if t.Duration > 540 && len(otherFlags) > 0 {
		flags = append(flags, "long_duration")
	}
	return flags
}

// probeTrackDuration ffprobes the file and returns duration in seconds (0 on
// failure). Used to backfill tracks whose duration was never persisted (e.g.
// downloaded before the ffprobe-duration-persist fix shipped).
func probeTrackDuration(filePath string) int {
	fullPath := resolveTrackPath(filePath)
	if fullPath == "" {
		return 0
	}
	if _, err := os.Stat(fullPath); err != nil {
		return 0
	}
	ffprobePath := downloads.FindFfprobe()
	if ffprobePath == "" {
		return 0
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	output, err := hideexec.CommandContext(ctx, ffprobePath,
		"-v", "quiet",
		"-show_entries", "format=duration",
		"-of", "default=nw=1:nk=1",
		fullPath,
	).Output()
	if err != nil {
		return 0
	}
	durStr := strings.TrimSpace(string(output))
	if idx := strings.Index(durStr, "\n"); idx > 0 {
		durStr = durStr[:idx]
	}
	dur, err := strconv.ParseFloat(durStr, 64)
	if err != nil || dur <= 0 {
		return 0
	}
	return int(dur)
}

// resolveTrackPath mirrors scanner.ResolveFilePath without importing scanner.
func resolveTrackPath(filePath string) string {
	for prefix, dir := range store.MusicDirs {
		if prefix == "" {
			continue
		}
		prefixKey := prefix + ":"
		if strings.HasPrefix(filePath, prefixKey) {
			return filepath.Join(dir, strings.TrimPrefix(filePath, prefixKey))
		}
	}
	return filepath.Join(store.MusicDir, filePath)
}

func CheckAllDuplicates() {
	byArtist := make(map[string][]models.Track)
	store.View(func(l *store.Library) {
		for _, t := range l.Tracks {
			artistKey := strings.ToLower(strings.TrimSpace(t.Artist))
			if artistKey == "" || artistKey == "unknown artist" {
				continue
			}
			byArtist[artistKey] = append(byArtist[artistKey], *t)
		}
	})

	for _, artistTracks := range byArtist {
		if len(artistTracks) < 2 {
			continue
		}
		byTitle := make(map[string][]models.Track)
		for i := range artistTracks {
			t := &artistTracks[i]
			titleKey := NormalizeForCompare(t.Title)
			byTitle[titleKey] = append(byTitle[titleKey], *t)
		}
		checked := make(map[string]bool)
		for _, titleGroup := range byTitle {
			if len(titleGroup) < 2 {
				continue
			}
			for i, a := range titleGroup {
				if checked[a.ID] {
					continue
				}
				var group []models.Track
				for j := range titleGroup {
					b := &titleGroup[j]
					if i == j || checked[b.ID] {
						continue
					}
					if TitleSimilarity(a.Title, b.Title) >= 0.95 {
						group = append(group, *b)
						checked[b.ID] = true
					}
				}
				if len(group) > 0 {
					group = append(group, a)
					checked[a.ID] = true
					best := PickBestQuality(toPtrSlice(group))
					for _, t := range group {
						if t.ID == best.ID {
							status, _ := DbGetReviewForTrack(t.ID)
							if status == "unchecked" {
								DbSetReviewStatus(t.ID, "reviewed_ok", "[]", "worker")
							}
							continue
						}
						existingStatus, existingFlags := DbGetReviewForTrack(t.ID)
						// A human (manual/rescrape) already approved this track -
						// never re-flag it as a duplicate. (Previous check used
						// `existingFlags == nil` which is never true: stored "[]"
						// unmarshals to an empty non-nil slice.)
						if existingStatus == "reviewed_ok" {
							continue
						}
						var newFlags []string
						for _, f := range existingFlags {
							if f != "potential_duplicate" {
								newFlags = append(newFlags, f)
							}
						}
						newFlags = append(newFlags, "potential_duplicate")
						flagJSON, _ := json.Marshal(newFlags)
						DbSetReviewStatus(t.ID, "needs_review", string(flagJSON), "worker")
					}
				}
			}
		}
	}
}

func toPtrSlice(tracks []models.Track) []*models.Track {
	out := make([]*models.Track, len(tracks))
	for i := range tracks {
		out[i] = &tracks[i]
	}
	return out
}

func TitleSimilarity(a, b string) float64 {
	aNorm := NormalizeForCompare(a)
	bNorm := NormalizeForCompare(b)
	if aNorm == bNorm {
		return 1.0
	}
	tokensA := strings.Fields(aNorm)
	tokensB := strings.Fields(bNorm)
	if len(tokensA) == 0 || len(tokensB) == 0 {
		return 0.0
	}
	matches := 0
	for _, ta := range tokensA {
		for _, tb := range tokensB {
			if ta == tb {
				matches++
				break
			}
		}
	}
	maxLen := len(tokensA)
	if len(tokensB) > maxLen {
		maxLen = len(tokensB)
	}
	return float64(matches) / float64(maxLen)
}

func NormalizeForCompare(s string) string {
	s = strings.ToLower(s)
	s = strings.ReplaceAll(s, "(", "")
	s = strings.ReplaceAll(s, ")", "")
	s = strings.ReplaceAll(s, "[", "")
	s = strings.ReplaceAll(s, "]", "")
	s = strings.ReplaceAll(s, "-", " ")
	s = strings.ReplaceAll(s, "_", " ")
	s = strings.ReplaceAll(s, "'", "")
	s = strings.ReplaceAll(s, ".", "")
	fields := strings.Fields(s)
	return strings.Join(fields, " ")
}

func PickBestQuality(group []*models.Track) *models.Track {
	best := group[0]
	bestScore := QualityScore(best)
	for _, t := range group[1:] {
		s := QualityScore(t)
		if s > bestScore || (s == bestScore && t.ModTime > best.ModTime) {
			best = t
			bestScore = s
		}
	}
	return best
}

func QualityScore(t *models.Track) int {
	score := 0
	if t.HasCover {
		score += 3
	}
	if t.Title != "" && !IsGenericName(t.Title, nil) {
		score += 1
	}
	if t.Artist != "" && !IsGenericName(t.Artist, nil) {
		score += 1
	}
	if t.Album != "" && !IsGenericName(t.Album, nil) {
		score += 1
	}
	if t.TrackNumber > 0 {
		score += 2
	}
	if t.Year > 0 {
		score += 1
	}
	if t.GenreCanonical != "" {
		score += 1
	}
	if t.Duration > 0 {
		score += 1
	}
	return score
}

func IsGenericName(s string, extras []string) bool {
	lower := strings.ToLower(strings.TrimSpace(s))
	if lower == "" {
		return true
	}
	generic := []string{"track", "unknown", "untitled", "title"}
	for _, g := range generic {
		if lower == g {
			return true
		}
	}
	for _, e := range extras {
		if lower == e {
			return true
		}
	}
	for i := 0; i < 100; i++ {
		if lower == fmt.Sprintf("track %d", i) || lower == fmt.Sprintf("track%02d", i) || lower == fmt.Sprintf("track %02d", i) {
			return true
		}
	}
	return false
}

func IsFilenameDerived(t *models.Track) bool {
	// Only flag when the track has NO embedded tags - the scanner's
	// TitleFromFilename fallback only runs on untagged files, so a matching
	// title on a tagged track (HasMetadata) means the file was simply named
	// after the song (common for yt-dlp/Soulseek downloads), not that the
	// title was guessed from the filename.
	if t.HasMetadata {
		return false
	}
	fileName := filepath.Base(t.FilePath)
	if strings.Contains(fileName, ":") {
		parts := strings.SplitN(fileName, ":", 2)
		fileName = parts[len(parts)-1]
	}
	ext := filepath.Ext(fileName)
	name := strings.TrimSuffix(fileName, ext)
	name = strings.ReplaceAll(name, "_", " ")
	name = strings.ReplaceAll(name, "-", " ")
	name = strings.TrimSpace(name)
	return strings.EqualFold(name, strings.TrimSpace(t.Title))
}

// --- Review worker ---

func StartReviewScheduler() {
	// Delay the first batch: the startup scan wakes the scheduler immediately,
	// but cover extraction (scanner.ExtractEmbeddedCovers) and the cover/artist
	// fetch workers run AFTER the scan in server.go. A batch running before
	// those complete flags tracks no_cover/missing_album spuriously - flags
	// the periodic recheck then preserves forever. 90s clears the boot window
	// (scan + cover extraction + first fetch pass); subsequent batches are
	// unchanged.
	time.Sleep(90 * time.Second)

	for {
		if !store.GetSettingBool("review_enabled", true) {
			time.Sleep(5 * time.Minute)
			continue
		}

		ReviewMu.Lock()
		if ReviewActive {
			ReviewMu.Unlock()
			time.Sleep(1 * time.Minute)
			continue
		}
		ReviewActive = true
		ReviewMu.Unlock()

		worked := func() (didWork bool) {
			defer func() {
				if r := recover(); r != nil {
					log.Printf("[review] panic recovered: %v\n%s", r, debug.Stack())
				}
				store.WorkerDoneTick("review", didWork, nil)
				ReviewMu.Lock()
				ReviewActive = false
				ReviewMu.Unlock()
			}()
			store.WorkerStart("review")
			return RunReviewBatch()
		}()

		if !worked {
			hours := store.GetSettingInt("review_recheck_hours", 24)
			if hours < 1 {
				hours = 24
			}
			log.Printf("[review] All tracks checked, sleeping %d hours (or until woken)", hours)
			select {
			case <-ReviewWake:
				log.Printf("[review] Woken up - new tracks to check")
			case <-time.After(time.Duration(hours) * time.Hour):
			}
		} else {
			time.Sleep(2 * time.Second)
		}
	}
}

func WakeReviewWorker() {
	select {
	case ReviewWake <- struct{}{}:
	default:
	}
}

func RunReviewBatch() bool {
	batch := DbGetTracksByReviewStatus("unchecked", 50)
	recheck := false
	if len(batch) == 0 {
		// No new tracks. Re-evaluate stale needs_review flags so conditions
		// that resolved since the original flag (e.g. duration now populated
		// via ffprobe/playback) clear automatically. 1h minimum age avoids
		// hot-looping on tracks that are legitimately and still flagged.
		batch = DbGetStaleReviewTracks("needs_review", 1*time.Hour, 50)
		if len(batch) == 0 {
			return false
		}
		recheck = true
	}

	log.Printf("[review] Checking batch of %d tracks (recheck=%v)", len(batch), recheck)

	ReviewLogData.Lock()
	ReviewLogData.Entries = nil
	ReviewLogData.Entries = append(ReviewLogData.Entries, fmt.Sprintf("--- Scan started %s ---", time.Now().Format("2006-01-02 15:04:05")))
	ReviewLogData.Unlock()

	var toCheck []models.Track
	store.View(func(l *store.Library) {
		for _, id := range batch {
			if t, ok := l.Tracks[id]; ok {
				toCheck = append(toCheck, *t)
			}
		}
	})

	for idx := range toCheck {
		t := &toCheck[idx]
		ReviewProgressData.Lock()
		ReviewProgressData.CurrentTrack = t.Title + " - " + t.Artist
		ReviewProgressData.CurrentID = t.ID
		ReviewProgressData.Checked++
		ReviewProgressData.Total = len(toCheck)
		ReviewProgressData.Active = true
		ReviewProgressData.Unlock()

		var allFlags []string
		var details []string

		hasMetaFlag := store.GetSettingBool("review_flag_missing_title", true) ||
			store.GetSettingBool("review_flag_missing_artist", true) ||
			store.GetSettingBool("review_flag_missing_album", true) ||
			store.GetSettingBool("review_flag_missing_genre", false) ||
			store.GetSettingBool("review_flag_no_cover", false)
		if hasMetaFlag {
			metaFlags := CheckMetadataCompleteness(t)
			if len(metaFlags) > 0 {
				allFlags = append(allFlags, metaFlags...)
				details = append(details, fmt.Sprintf("  metadata: title=%q artist=%q album=%q genre=%q cover=%v → %v",
					t.Title, t.Artist, t.Album, t.Genre, t.HasCover, metaFlags))
			}
		}

		if store.GetSettingBool("review_flag_suspicious", true) {
			nameFlags := CheckSuspiciousNaming(t)
			if len(nameFlags) > 0 {
				allFlags = append(allFlags, nameFlags...)
				details = append(details, fmt.Sprintf("  naming: title=%q artist=%q file=%q → %v",
					t.Title, t.Artist, t.FilePath, nameFlags))
			}
		}

		if store.GetSettingBool("review_flag_duration", true) {
			// Backfill: if duration is still 0, probe the file with ffprobe.
			// Tracks downloaded before the duration-persist fix never got probed.
			if t.Duration == 0 {
				if probed := probeTrackDuration(t.FilePath); probed > 0 {
					t.Duration = probed
					store.Update(func(l *store.Library) {
						if orig, ok := l.Tracks[t.ID]; ok {
							orig.Duration = probed
						}
					})
					store.DB.Exec("UPDATE tracks SET duration = ? WHERE id = ?", probed, t.ID)
				}
			}
			durFlags := CheckDuration(t, allFlags)
			if len(durFlags) > 0 {
				allFlags = append(allFlags, durFlags...)
				details = append(details, fmt.Sprintf("  duration: %ds (%.1fmin) with other flags=%v → %v",
					t.Duration, float64(t.Duration)/60.0, allFlags, durFlags))
			}
		}

		allFlags = UniqueFlags(allFlags)

		// Preserve externally-set flags (playback failure, confirmed decode
		// corruption) that the periodic checks don't recompute. Without this,
		// a stale recheck of a needs_review track would wipe a real
		// playback_error flag and flip it back to reviewed_ok. Cleared
		// automatically once an upstream step (manual approve, integrity scan)
		// drops the flag - preserve only re-adds flags still present.
		if _, existing := DbGetReviewForTrack(t.ID); len(existing) > 0 {
			for _, f := range existing {
				if externalFlags[f] {
					allFlags = append(allFlags, f)
				}
			}
			allFlags = UniqueFlags(allFlags)
		}

		if len(allFlags) > 0 {
			flagsJSON, _ := json.Marshal(allFlags)
			DbSetReviewStatus(t.ID, "needs_review", string(flagsJSON), "worker")
			DbSetReviewStatus(t.ID, "needs_review", string(flagsJSON), "worker")
			appendReviewLog(fmt.Sprintf("⚠ %s - %s [%s] → needs_review", t.Artist, t.Title, strings.Join(allFlags, ", ")))
		} else {
			DbSetReviewStatus(t.ID, "reviewed_ok", "[]", "worker")
			appendReviewLog(fmt.Sprintf("✓ %s - %s → ok", t.Artist, t.Title))
		}

	}

	if store.GetSettingBool("review_flag_duplicates", true) {
		appendReviewLog("--- Checking duplicates ---")
		CheckAllDuplicates()
	}

	counts := DbGetReviewCounts()
	appendReviewLog(fmt.Sprintf("--- Scan complete: %d unchecked, %d needs_review, %d reviewed_ok ---", counts["unchecked"], counts["needs_review"], counts["reviewed_ok"]))

	ReviewProgressData.Lock()
	ReviewProgressData.CurrentTrack = ""
	ReviewProgressData.CurrentID = ""
	ReviewProgressData.Checked = 0
	ReviewProgressData.Total = 0
	ReviewProgressData.Active = false
	ReviewProgressData.Unlock()

	return len(toCheck) > 0
}

func UniqueFlags(flags []string) []string {
	seen := make(map[string]bool)
	var result []string
	for _, f := range flags {
		if !seen[f] {
			seen[f] = true
			result = append(result, f)
		}
	}
	return result
}

// --- Review API handlers ---

func ReviewTracksHandler(w http.ResponseWriter, r *http.Request) {
	limit := 200
	if l, err := strconv.Atoi(r.URL.Query().Get("limit")); err == nil && l > 0 && l <= 500 {
		limit = l
	}
	offset := 0
	if o, err := strconv.Atoi(r.URL.Query().Get("offset")); err == nil && o >= 0 {
		offset = o
	}
	flags := r.URL.Query()["flag"]
	tracks := DbGetReviewTracksPage(limit, offset, flags...)
	total := DbGetReviewTotal(flags...)
	writeJSON(w, map[string]interface{}{
		"tracks": tracks,
		"total":  total,
	})
}

func ReviewCountsHandler(w http.ResponseWriter, r *http.Request) {
	resp := map[string]interface{}{"flags": DbGetReviewFlagCounts()}
	for k, v := range DbGetReviewCounts() {
		resp[k] = v
	}
	writeJSON(w, resp)
}

// DbGetReviewFlagCounts tallies per-flag counts across needs_review tracks.
// Filters to tracks present in memory, matching DbGetReviewCounts - otherwise
// the chip badges can disagree with the counts beside them.
func DbGetReviewFlagCounts() map[string]int {
	counts := map[string]int{}
	rows, err := store.DB.Query("SELECT track_id, flags FROM track_reviews WHERE status = 'needs_review'")
	if err != nil {
		return counts
	}
	defer rows.Close()
	for rows.Next() {
		var trackID, flagsJSON string
		if rows.Scan(&trackID, &flagsJSON) != nil {
			continue
		}
		if store.GetTrack(trackID) == nil {
			continue
		}
		var flags []string
		json.Unmarshal([]byte(flagsJSON), &flags)
		for _, f := range flags {
			counts[f]++
		}
	}
	return counts
}

func ReviewMarkOkHandler(w http.ResponseWriter, r *http.Request) {
	var body struct {
		TrackID string `json:"trackId"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.TrackID == "" {
		http.Error(w, "Track ID required", http.StatusBadRequest)
		return
	}
	DbSetReviewStatus(body.TrackID, "reviewed_ok", "[]", "manual")

	store.Update(func(l *store.Library) {
		if t, ok := l.Tracks[body.TrackID]; ok {
			t.ReviewStatus = "reviewed_ok"
			t.ReviewFlags = nil
		}
	})

	writeJSON(w, map[string]bool{"ok": true})
}

func ReviewEditMetaHandler(w http.ResponseWriter, r *http.Request) {
	var body struct {
		TrackID string                 `json:"trackId"`
		Fields  map[string]interface{} `json:"fields"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.TrackID == "" {
		http.Error(w, "Invalid request", http.StatusBadRequest)
		return
	}
	DbUpdateTrackMeta(body.TrackID, body.Fields)
	DbSetReviewStatus(body.TrackID, "reviewed_ok", "[]", "manual")

	store.LibraryVersion.Add(1)

	store.Update(func(l *store.Library) {
		if t, ok := l.Tracks[body.TrackID]; ok {
			t.ReviewStatus = "reviewed_ok"
			t.ReviewFlags = nil
		}
	})

	writeJSON(w, map[string]bool{"updated": true})
}

func ReviewDeleteHandler(w http.ResponseWriter, r *http.Request) {
	var body struct {
		TrackID string `json:"trackId"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.TrackID == "" {
		http.Error(w, "Track ID required", http.StatusBadRequest)
		return
	}
	if err := ReviewDeleteTrack(body.TrackID); err != nil {
		http.Error(w, "Could not delete file", http.StatusInternalServerError)
		return
	}
	writeJSON(w, map[string]bool{"deleted": true})
}

func ReviewDeleteAllHandler(w http.ResponseWriter, r *http.Request) {
	count, err := ReviewDeleteAllFlagged()
	if err != nil {
		http.Error(w, "Could not delete files", http.StatusInternalServerError)
		return
	}
	writeJSON(w, map[string]int{"deleted": count})
}

func ReviewBulkDeleteHandler(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Flags []string `json:"flags"`
	}
	json.NewDecoder(r.Body).Decode(&body)
	count, err := ReviewDeleteFlagged(body.Flags)
	if err != nil {
		http.Error(w, "Could not delete files", http.StatusInternalServerError)
		return
	}
	writeJSON(w, map[string]int{"deleted": count})
}

func ReviewBulkApproveHandler(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Flags []string `json:"flags"`
	}
	json.NewDecoder(r.Body).Decode(&body)
	count, err := ReviewApproveFlagged(body.Flags)
	if err != nil {
		http.Error(w, "Could not approve", http.StatusInternalServerError)
		return
	}
	writeJSON(w, map[string]int{"approved": count})
}

func ReviewRecheckAllHandler(w http.ResponseWriter, r *http.Request) {
	DbResetAllReviews()
	ReviewLogData.Lock()
	ReviewLogData.Entries = nil
	ReviewLogData.Unlock()

	writeJSON(w, map[string]bool{"reset": true})

	store.SafeGo("review-recheck", func() {
		ReviewMu.Lock()
		if !ReviewActive {
			ReviewActive = true
			ReviewMu.Unlock()
			defer func() {
				if r := recover(); r != nil {
					log.Printf("[review-recheck] panic recovered: %v\n%s", r, debug.Stack())
				}
				ReviewMu.Lock()
				ReviewActive = false
				ReviewMu.Unlock()
			}()
			RunReviewBatch()
		} else {
			ReviewMu.Unlock()
		}
	})
}

func ReviewProgressHandler(w http.ResponseWriter, r *http.Request) {
	// Integrity scan is the most recent admin action - report it first.
	integrityMu.Lock()
	iActive := integrityActive
	integrityMu.Unlock()
	if iActive {
		integrityProgress.RLock()
		resp := map[string]interface{}{
			"active":       true,
			"currentTrack": integrityProgress.CurrentTrack,
			"currentID":    "",
			"checked":      integrityProgress.Checked,
			"total":        integrityProgress.Total,
			"corrupt":      integrityProgress.Corrupt,
			"lastError":    "",
		}
		integrityProgress.RUnlock()
		writeJSON(w, resp)
		return
	}
	// If enrich is running, report its dedicated progress (not the periodic
	// worker's ReviewProgressData, which races and clobbers it).
	enrichMu.Lock()
	active := enrichActive
	enrichMu.Unlock()
	if active {
		enrichProgress.RLock()
		resp := map[string]interface{}{
			"active":       true,
			"currentTrack": enrichProgress.CurrentTrack,
			"currentID":    "",
			"checked":      enrichProgress.Checked,
			"total":        enrichProgress.Total,
			"lastError":    enrichLastError,
		}
		enrichProgress.RUnlock()
		writeJSON(w, resp)
		return
	}
	ReviewProgressData.RLock()
	resp := map[string]interface{}{
		"active":       ReviewProgressData.Active,
		"currentTrack": ReviewProgressData.CurrentTrack,
		"currentID":    ReviewProgressData.CurrentID,
		"checked":      ReviewProgressData.Checked,
		"total":        ReviewProgressData.Total,
		"lastError":    enrichLastError,
	}
	ReviewProgressData.RUnlock()
	writeJSON(w, resp)
}

func ReviewLogHandler(w http.ResponseWriter, r *http.Request) {
	ReviewLogData.RLock()
	logText := strings.Join(ReviewLogData.Entries, "\n")
	ReviewLogData.RUnlock()
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Write([]byte(logText))
}

// ReviewEnrichHandler batch-fetches cover art and metadata for tracks flagged
// for review (the Needs Review page's set). Per track: MB metadata search
// (auto-apply if score >= 0.7), then genre lookup, then cover art.
func ReviewEnrichHandler(w http.ResponseWriter, r *http.Request) {
	ids := DbGetTracksByReviewStatus("needs_review", 0)
	log.Printf("[review-enrich] handler called, found %d tracks needing review", len(ids))

	writeJSON(w, map[string]interface{}{"status": "started", "found": len(ids)})

	store.SafeGo("review-enrich", func() {
		defer func() {
			if rec := recover(); rec != nil {
				log.Printf("[review-enrich] panic: %v\n%s", rec, debug.Stack())
				enrichLastError = fmt.Sprintf("panic: %v", rec)
			}
			enrichMu.Lock()
			enrichActive = false
			enrichMu.Unlock()
		}()

		// Guard: prevent overlapping enrich runs only (not periodic worker).
		enrichMu.Lock()
		if enrichActive {
			enrichMu.Unlock()
			log.Printf("[review-enrich] already running, aborting")
			return
		}
		enrichActive = true
		enrichMu.Unlock()
		enrichLastError = ""

		if len(ids) == 0 {
			log.Printf("[review-enrich] no tracks need review, aborting")
			return
		}

		// Snapshot IDs; each iteration re-reads the current track under the lock.
		var trackIDs []string
		store.View(func(l *store.Library) {
			for _, id := range ids {
				if _, ok := l.Tracks[id]; ok {
					trackIDs = append(trackIDs, id)
				}
			}
		})

		enrichProgress.Lock()
		enrichProgress.Checked = 0
		enrichProgress.Total = len(trackIDs)
		enrichProgress.CurrentTrack = "Starting..."
		enrichProgress.Unlock()

		log.Printf("[review-enrich] %d tracks to enrich", len(trackIDs))
		fetchedCovers := 0
		appliedMeta := 0
		appliedGenres := 0

		for i, trackID := range trackIDs {
			current := store.GetTrack(trackID)
			if current == nil {
				continue
			}
			snapshot := *current

			enrichProgress.Lock()
			enrichProgress.Checked = i
			enrichProgress.CurrentTrack = snapshot.Artist + " - " + snapshot.Title
			enrichProgress.Unlock()

			// Phase A: metadata - fill missing/derived fields from MB
			searchTitle := snapshot.Title
			searchArtist := snapshot.Artist
			if searchTitle == "" {
				continue
			}

			cands, _, err := musicbrainz.MbSearchRecordingsPaged(searchArtist, searchTitle, 5, 0)
			if err == nil && len(cands) > 0 {
				best := cands[0]
				score := musicbrainz.ScoreMatch(searchArtist, searchTitle, best.Artist, best.Title, best.Album)
				if score >= 0.7 {
					gone := false
					store.Update(func(l *store.Library) {
						current, ok := l.Tracks[trackID]
						if !ok {
							gone = true
							return
						}
						// Only fill in missing fields; never overwrite existing metadata
						// during a genre-enrich run so album IDs (and their covers) stay stable.
						changed := false
						if current.Artist == "" && best.Artist != "" {
							current.Artist = best.Artist
							changed = true
						}
						if current.Title == "" && best.Title != "" {
							current.Title = best.Title
							changed = true
						}
						if current.Album == "" && best.Album != "" {
							current.Album = best.Album
							changed = true
						}
						if current.AlbumArtist == "" && best.Artist != "" {
							current.AlbumArtist = best.Artist
							changed = true
						}
						if changed {
							if current.Album != "" {
								current.AlbumID = models.GenerateAlbumID(current.AlbumArtist, current.Album)
							}
							current.HasMetadata = true
							store.DbUpdateTrackMetadata(current.ID, current.Title, current.Artist, current.Album, current.AlbumArtist)
							appliedMeta++
						}
					})
					if gone {
						continue
					}
				}
			}

			if snapshot.GenreCanonical == "" && snapshot.GenreSource != "manual" && err == nil {
				if len(cands) > 0 {
					best := cands[0]
					if musicbrainz.ScoreMatch(searchArtist, searchTitle, best.Artist, best.Title, best.Album) >= 0.7 {
						names, genreErr := musicbrainz.MbLookupRecordingGenres(best.RecordingID)
						if genreErr != nil {
							log.Printf("[review-enrich] genre lookup failed for %s: %v", trackID, genreErr)
						}
						if len(names) == 0 && best.ArtistID != "" {
							names, genreErr = musicbrainz.MbLookupArtistGenres(best.ArtistID)
							if genreErr != nil {
								log.Printf("[review-enrich] artist genre lookup failed for %s: %v", trackID, genreErr)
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
							if saveGenreResult(trackID, joined, "musicbrainz", time.Now().Unix()) {
								appliedGenres++
							}
						}

					}
				}
			}

			// Phase B: cover - now album may be populated from metadata
			current = store.GetTrack(trackID)
			albumID, artist, album := "", "", ""
			if current != nil {
				albumID = current.AlbumID
				artist = current.Artist
				album = current.Album
			}
			if albumID != "" && artist != "" && album != "" {
				// Check if cover already exists
				hasCover := false
				if a := store.GetAlbum(albumID); a != nil {
					hasCover = a.HasCover
				}
				if !hasCover && !store.IsCustomCover(albumID) {
					if musicbrainz.FetchAndCacheCover(albumID, artist, album) {
						fetchedCovers++
					}
					time.Sleep(600 * time.Millisecond)
				}
			}

			time.Sleep(300 * time.Millisecond)
		}

		log.Printf("[review-enrich] done: %d meta applied, %d genres applied, %d covers fetched", appliedMeta, appliedGenres, fetchedCovers)

		// Re-evaluate only tracks that were actually in needs_review before this
		// run. Tracks enriched solely because they lacked a genre should not have
		// their review status touched.
		for _, trackID := range trackIDs {
			status, _ := DbGetReviewForTrack(trackID)
			if status == "needs_review" {
				DbSetReviewStatus(trackID, "unchecked", "[]", "enrich")
			}
		}
		log.Printf("[review-enrich] marked %d needs_review tracks for re-eval", len(trackIDs))

		// Signal open SPAs: genres/metadata/covers changed. One bump per run,
		// not per track - the /api/stats poll refetches the library once.
		if appliedMeta+appliedGenres+fetchedCovers > 0 {
			store.LibraryVersion.Add(int64(len(trackIDs)))
		}
	})
}

// IntegrityScanHandler kicks off a one-time, decode-based integrity scan over the
// whole library. Tracks whose audio frames fail to decode (corrupt_audio) are
// flagged in Needs Review. Non-destructive - it only adds flags, never deletes.
// Skips tracks already flagged corrupt_audio. This is the proactive detector for
// bad files nobody has played yet (playback-error reporting, by contrast, only
// catches files a user actually tried to play). Progress is reported via
// ReviewProgressHandler. Mirrors the enrich handler's guard/progress pattern.
//
// ponytail: sequential decode - ffmpeg -f null is fast (decode-only, no encode),
// but a very large library can take a while. Bound it with a semaphore if needed.
func IntegrityScanHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, `{"error":"method not allowed"}`, http.StatusMethodNotAllowed)
		return
	}
	if downloads.FindFfmpeg() == "" {
		http.Error(w, `{"error":"ffmpeg not installed"}`, http.StatusServiceUnavailable)
		return
	}
	if !StartIntegrityScan() {
		http.Error(w, `{"error":"scan already running"}`, http.StatusConflict)
		return
	}
	writeJSON(w, map[string]bool{"started": true})
}

// StartIntegrityScan launches a library-wide decode check (one at a time)
// and reports whether it started. Used by the manual Needs Review button
// AND the scheduled background pass - corrupt downloads surface in Needs
// Review automatically instead of waiting for someone to click scan.
func StartIntegrityScan() bool {
	integrityMu.Lock()
	if integrityActive {
		integrityMu.Unlock()
		return false
	}
	integrityActive = true
	integrityMu.Unlock()

	store.SafeGo("review-integrity", func() {
		defer func() {
			if rec := recover(); rec != nil {
				log.Printf("[review-integrity] panic: %v\n%s", rec, debug.Stack())
			}
			integrityMu.Lock()
			integrityActive = false
			integrityMu.Unlock()
		}()

		// Snapshot IDs + display info + resolved paths outside the lock.
		type item struct{ id, title, artist, path string }
		var items []item
		store.View(func(l *store.Library) {
			items = make([]item, 0, len(l.Tracks))
			for id, t := range l.Tracks {
				items = append(items, item{id, t.Title, t.Artist, ResolveTrackFilePath(t)})
			}
		})

		integrityProgress.Lock()
		integrityProgress.Checked = 0
		integrityProgress.Total = len(items)
		integrityProgress.CurrentTrack = "Starting..."
		integrityProgress.Corrupt = 0
		integrityProgress.Unlock()

		corrupt := 0
		skipped := 0
		for i, it := range items {
			integrityProgress.Lock()
			integrityProgress.Checked = i
			integrityProgress.CurrentTrack = it.artist + " - " + it.title
			integrityProgress.Unlock()

			// Skip files that no longer exist (PruneMissingTracks reconciles those).
			if _, err := os.Stat(it.path); err != nil {
				skipped++
				continue
			}
			// Idempotent: don't re-decode tracks already known corrupt.
			if _, flags := DbGetReviewForTrack(it.id); hasFlag(flags, "corrupt_audio") {
				skipped++
				continue
			}
			if n, _ := downloads.DecodeCheckAudio(it.path); n >= downloads.CorruptDecodeErrorThreshold {
				flagTrack(it.id, "corrupt_audio", "integrity-scan")
				corrupt++
			}
		}

		integrityProgress.Lock()
		integrityProgress.Checked = integrityProgress.Total
		integrityProgress.CurrentTrack = ""
		integrityProgress.Corrupt = corrupt
		integrityProgress.Unlock()

		log.Printf("[review-integrity] done: %d/%d flagged corrupt, %d skipped", corrupt, len(items), skipped)
	})
	return true
}

// flagTrack merges a flag into a track's existing review flags and marks it
// needs_review, without clobbering other flags or down-grading richer context.
// Shared by the integrity scan (corrupt_audio) - playback-error flagging lives
// in the handler package with the same merge shape.
func flagTrack(trackID, flag, reviewer string) {
	_, flags := DbGetReviewForTrack(trackID)
	if !hasFlag(flags, flag) {
		flags = append(flags, flag)
	}
	flagsJSON, _ := json.Marshal(flags)
	DbSetReviewStatus(trackID, "needs_review", string(flagsJSON), reviewer)
	store.Update(func(l *store.Library) {
		if t, ok := l.Tracks[trackID]; ok {
			t.ReviewStatus = "needs_review"
			t.ReviewFlags = flags
		}
	})
}

func hasFlag(flags []string, flag string) bool {
	for _, f := range flags {
		if f == flag {
			return true
		}
	}
	return false
}
