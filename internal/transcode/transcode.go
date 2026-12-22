// Package transcode provides on-demand FLAC→AAC transcoding for browsers
// that cannot stream FLAC (iOS/macOS Safari buffers the whole file before
// playing, which makes large FLACs take tens of seconds to start).
//
// The client probes canPlayType() and requests ?fmt=aac for unsupported
// formats; StreamHandler serves a cached .m4a (moov-first via +faststart,
// fully Range-seekable) instead of the raw file. Desktop browsers keep
// getting the original FLAC untouched.
package transcode

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"log"
	"musicapp/internal/hideexec"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"musicapp/internal/downloads"
	"musicapp/internal/store"
)

var (
	singleflightMu sync.Mutex
	inFlight       = map[string]chan struct{}{}

	// Live encode progress for the status endpoint, keyed like singleflight
	// (trackID@bitrate): -1 unknown/no duration, else 0-99 while ffmpeg
	// reports out_time. Deleted when ensure returns.
	progressMu sync.Mutex
	progress   = map[string]float64{}

	// transSem bounds background ffmpeg passes (mirrors normSem/waveSem).
	transSem = make(chan struct{}, 2)

	// fgSem reserves a dedicated lane for foreground (playback-path) encodes
	// so a rush job never queues behind ingest warming/backfill. Background
	// work fills transSem; foreground never touches it. Total concurrent
	// ffmpeg from this package ≤ 3.
	fgSem = make(chan struct{}, 1)

	// Ceiling on a single encode. Without it a wedged ffmpeg (stalled NFS
	// mount, pathological input) holds a sem slot forever; two wedges kill
	// transcoding for the process lifetime and every Safari stream request
	// blocks as a singleflight waiter. Var (not const) so tests can shrink it.
	ensureTimeout = 10 * time.Minute
)

// cacheDir returns the on-disk transcode cache directory (data/transcode).
func cacheDir() string {
	return filepath.Join(filepath.Dir(store.DBPath), "transcode")
}

// CachePath returns the cached .m4a path for a track ID at the default
// bitrate.
func CachePath(trackID string) string { return CachePathAt(trackID, "192") }

// CachePathAt returns the cached .m4a path for a track ID at a bitrate. The
// default bitrate keeps the legacy unsuffixed filename so existing caches
// stay valid; other bitrates get a -<bitrate> suffix.
func CachePathAt(trackID, bitrate string) string {
	if bitrate == "192" {
		return filepath.Join(cacheDir(), trackID+".m4a")
	}
	return filepath.Join(cacheDir(), trackID+"-"+bitrate+".m4a")
}

// findFfmpeg locates the ffmpeg binary for the foreground transcode path.
// Delegates to downloads.FindFfmpeg so the Windows desktop install finds the
// bundled copy (tools\ next to the exe, %APPDATA%\Seekify\bin) - this lookup
// used to know only PATH and Unix dirs, so cold transcodes failed there.
func findFfmpeg() string { return downloads.FindFfmpeg() }

// IsReady reports whether a fresh cached transcode exists for the source
// file. Fresh = cache mtime >= source mtime, so re-downloaded/re-tagged
// files invalidate their cache entry automatically.
func IsReady(trackID, sourcePath string) bool { return IsReadyAt(trackID, sourcePath, "192") }

func IsReadyAt(trackID, sourcePath, bitrate string) bool {
	ci, err := os.Stat(CachePathAt(trackID, bitrate))
	if err != nil {
		return false
	}
	si, err := os.Stat(sourcePath)
	if err != nil {
		return false
	}
	return !ci.ModTime().Before(si.ModTime())
}

// Progress reports encode progress for an in-flight ensure keyed
// trackID@bitrate: -1 unknown, else 0-99. Missing key → -1.
func Progress(trackID, bitrate string) float64 {
	progressMu.Lock()
	defer progressMu.Unlock()
	p, ok := progress[trackID+"@"+bitrate]
	if !ok {
		return -1
	}
	return p
}

// trackDurationSecs reads the library duration for a track (seconds).
func trackDurationSecs(trackID string) float64 {
	if t := store.GetTrack(trackID); t != nil && t.Duration > 0 {
		return float64(t.Duration)
	}
	return 0
}

// parseOutTime parses ffmpeg -progress "out_time=HH:MM:SS.microseconds".
func parseOutTime(v string) (float64, bool) {
	parts := strings.Split(v, ":")
	if len(parts) != 3 {
		return 0, false
	}
	h, err := strconv.ParseFloat(parts[0], 64)
	if err != nil {
		return 0, false
	}
	m, err := strconv.ParseFloat(parts[1], 64)
	if err != nil {
		return 0, false
	}
	s, err := strconv.ParseFloat(parts[2], 64)
	if err != nil {
		return 0, false
	}
	return h*3600 + m*60 + s, true
}

// Ensure returns the path to a fresh cached .m4a for the track, transcoding
// on miss. Concurrent calls for the same track dedupe via singleflight: the
// loser waits on the winner's done channel, then returns the cached path.
// Returns ("", err) if ffmpeg is absent or the transcode fails - callers
// fall back to serving the raw file. Runs at normal priority: callers on the
// foreground playback path (StreamHandler blocks on it) need the CPU.
func Ensure(trackID, sourcePath string) (string, error) {
	return ensure(trackID, sourcePath, "", false)
}

// EnsureAt is Ensure for a client-requested bitrate (e.g. 128k data-saver
// streams). Same foreground priority: the requesting play is blocked on it.
func EnsureAt(trackID, sourcePath, bitrate string) (string, error) {
	return ensure(trackID, sourcePath, bitrate, false)
}

// EnsureAtContext is EnsureAt tied to a request context: when the listener
// disappears (skip, tab close) the abandoned encode is killed immediately,
// freeing the reserved foreground lane for the track actually being played.
func EnsureAtContext(ctx context.Context, trackID, sourcePath, bitrate string) (string, error) {
	return ensureContext(ctx, trackID, sourcePath, bitrate, false)
}

// EnsureLowAt is EnsureAt at background CPU priority (nice -n 19) - prewarm
// for a specific bitrate must never steal CPU from a foreground play encode.
func EnsureLowAt(trackID, sourcePath, bitrate string) (string, error) {
	return ensure(trackID, sourcePath, bitrate, true)
}

// EnsureLow is Ensure at background CPU priority. Used by ingest warming and
// the backfill: the copy it makes serves legacy fmt=aac clients at the
// server default bitrate.
func EnsureLow(trackID, sourcePath string) (string, error) {
	return ensure(trackID, sourcePath, "", true)
}

func ensure(trackID, sourcePath, bitrate string, lowPriority bool) (string, error) {
	return ensureContext(context.Background(), trackID, sourcePath, bitrate, lowPriority)
}

func ensureContext(ctx context.Context, trackID, sourcePath, bitrate string, lowPriority bool) (string, error) {
	// Empty bitrate = no client preference: the server-wide setting decides
	// (existing behavior for legacy fmt=aac clients).
	if bitrate == "" {
		bitrate = store.GetSetting("transcode_bitrate", "192")
		if _, err := strconv.Atoi(bitrate); err != nil {
			bitrate = "192"
		}
	}
	cp := CachePathAt(trackID, bitrate)

	if IsReadyAt(trackID, sourcePath, bitrate) {
		return cp, nil
	}
	ff := findFfmpeg()
	if ff == "" {
		return "", fmt.Errorf("ffmpeg not found")
	}

	// Singleflight: become the worker or wait for an existing one. Keyed on
	// track+bitrate so a 128k request never waits on a 192k encode.
	key := trackID + "@" + bitrate
	singleflightMu.Lock()
	if done, ok := inFlight[key]; ok {
		singleflightMu.Unlock()
		<-done
		if IsReadyAt(trackID, sourcePath, bitrate) {
			return cp, nil
		}
		return "", fmt.Errorf("transcode failed")
	}
	done := make(chan struct{})
	inFlight[key] = done
	singleflightMu.Unlock()

	defer func() {
		close(done)
		singleflightMu.Lock()
		delete(inFlight, key)
		singleflightMu.Unlock()
		progressMu.Lock()
		delete(progress, key)
		progressMu.Unlock()
	}()

	// Double-check after acquiring leadership: a concurrent goroutine may
	// have completed the work while we waited for the lock.
	if IsReadyAt(trackID, sourcePath, bitrate) {
		return cp, nil
	}

	if lowPriority {
		// Background (warming/backfill) fills the shared 2-slot pool.
		transSem <- struct{}{}
		defer func() { <-transSem }()
	} else {
		// Foreground (a play is blocked on this encode) takes the reserved
		// lane: it never waits behind background work, and background work
		// never waits behind it.
		fgSem <- struct{}{}
		defer func() { <-fgSem }()
	}

	if err := os.MkdirAll(cacheDir(), 0o755); err != nil {
		return "", fmt.Errorf("mkdir cache: %w", err)
	}
	tmp := cp + ".tmp"
	os.Remove(tmp) // stale tmp from a crashed run

	args := []string{
		"-y",
		"-hide_banner", "-loglevel", "error",
		// -progress streams key=value stats (out_time=…) to stdout for the
		// live percent; -nostats keeps stderr quiet.
		"-progress", "pipe:1", "-nostats",
		"-i", sourcePath,
		"-vn",
		"-c:a", "aac",
		"-b:a", bitrate + "k",
		"-movflags", "+faststart",
		// Explicit muxer: the temp filename has no recognized extension, so
		// ffmpeg can't infer the container from it.
		"-f", "ipod",
		tmp,
	}
	// Encode under both the caller's context (request cancellation on skip)
	// and the overall ensureTimeout ceiling.
	ctx, cancel := context.WithTimeout(ctx, ensureTimeout)
	defer cancel()
	var cmd *exec.Cmd
	if lowPriority {
		cmd = downloads.NicedFfmpegCommandContext(ctx, args...)
		if cmd == nil {
			return "", fmt.Errorf("ffmpeg not found")
		}
	} else {
		cmd = hideexec.CommandContext(ctx, ff, args...)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		os.Remove(tmp)
		return "", fmt.Errorf("progress pipe: %w", err)
	}
	var errBuf bytes.Buffer
	cmd.Stderr = &errBuf
	if err := cmd.Start(); err != nil {
		os.Remove(tmp)
		log.Printf("[transcode] %s: start: %v: %s", trackID, err, errBuf.String())
		return "", fmt.Errorf("ffmpeg: %w", err)
	}
	// Stream -progress lines: out_time vs the track duration gives a real
	// 0-99 percent while the encode runs. No duration on file → -1 (the
	// client shows a waiting state instead of a percent).
	go func() {
		dur := trackDurationSecs(trackID)
		sc := bufio.NewScanner(stdout)
		for sc.Scan() {
			line := sc.Text()
			if !strings.HasPrefix(line, "out_time=") {
				continue
			}
			secs, ok := parseOutTime(strings.TrimPrefix(line, "out_time="))
			if !ok {
				continue
			}
			pct := -1.0
			if dur > 0 {
				pct = secs / dur * 100
				if pct > 99 {
					pct = 99
				}
				if pct < 0 {
					pct = 0
				}
			}
			progressMu.Lock()
			progress[key] = pct
			progressMu.Unlock()
		}
	}()
	if err := cmd.Wait(); err != nil {
		os.Remove(tmp)
		log.Printf("[transcode] %s: %v: %s", trackID, err, errBuf.String())
		return "", fmt.Errorf("ffmpeg: %w", err)
	}
	if err := os.Rename(tmp, cp); err != nil {
		os.Remove(tmp)
		return "", fmt.Errorf("rename: %w", err)
	}
	log.Printf("[transcode] %s: cached (%sk)", trackID, bitrate)
	return cp, nil
}

// PruneCache removes leftover .tmp files from crashed encodes. Copies
// themselves are tied to their sources and are never aged or size-capped:
// the Data Saver model keeps a compact copy for every track, rebuilds stale
// ones when a source changes (the data-saver worker), and removes copies
// whose track was deleted (RemoveOrphanCopies).
func PruneCache() {
	dir := cacheDir()
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, e := range entries {
		if e.IsDir() || filepath.Ext(e.Name()) != ".tmp" {
			continue
		}
		// Leftover from a crashed transcode - but the prune ticker can
		// fire while an encode is mid-write (encode writes CachePath+".tmp"
		// for its whole duration), so only remove tmps that predate any
		// legitimate in-flight encode. ensureTimeout bounds legit runs.
		if info, err := e.Info(); err == nil && time.Since(info.ModTime()) > time.Hour {
			os.Remove(filepath.Join(dir, e.Name()))
		}
	}
}

// RemoveOrphanCopies deletes transcode copies whose track is no longer in
// the library - copies are tied to their sources: when the main file goes,
// the compact copies go with it. In-flight .tmp files are PruneCache's job.
func RemoveOrphanCopies() {
	entries, err := os.ReadDir(cacheDir())
	if err != nil {
		return
	}
	removed := 0
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(name, ".m4a") {
			continue
		}
		id := strings.TrimSuffix(name, ".m4a")
		// Client-requested bitrates suffix the ID (<id>-128); the default
		// bitrate keeps the legacy unsuffixed name. Track IDs are hex -
		// no dashes of their own.
		if i := strings.IndexByte(id, '-'); i > 0 {
			id = id[:i]
		}
		if id == "" || store.GetTrack(id) != nil {
			continue
		}
		if os.Remove(filepath.Join(cacheDir(), name)) == nil {
			removed++
		}
	}
	if removed > 0 {
		log.Printf("[transcode] removed %d orphaned cop(s) for deleted tracks", removed)
	}
}

var (
	alacMu   sync.Mutex
	alacMemo = map[string]bool{}
)

// IsBrowserUnsupportedM4A reports whether an .m4a file's audio codec is one
// browsers cannot decode even though they claim MP4 support via canPlayType:
// Apple Lossless (alac), Dolby Digital Plus (ec-3 - Apple Music "Spatial
// Audio" rips), or Dolby Digital (ac-3). Clients only request fmt=aac for
// FLAC/Opus/Ogg/WAV, so the server must detect these itself and force
// transcoding (see StreamHandler). Walks the MP4 boxes
// (moov→trak→mdia→minf→stbl→stsd); any parse failure = false, which keeps
// today's serve-the-original behavior. Memoized by path+size+mtime.
func IsBrowserUnsupportedM4A(path string) bool {
	si, err := os.Stat(path)
	if err != nil {
		return false
	}
	key := fmt.Sprintf("%s|%d|%d", path, si.Size(), si.ModTime().UnixNano())
	alacMu.Lock()
	cached, ok := alacMemo[key]
	alacMu.Unlock()
	if ok {
		return cached
	}

	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	result := findAlacBox(f, 0, si.Size(), 0)

	alacMu.Lock()
	if len(alacMemo) >= 4096 {
		// ponytail: crude reset cap; LRU if a library ever exceeds it
		alacMemo = map[string]bool{}
	}
	alacMemo[key] = result
	alacMu.Unlock()
	return result
}

// findAlacBox walks MP4 boxes in [start, start+limit) looking for an stsd
// box whose first sample entry is 'alac', recursing into the container
// chain that holds it. limit<0 means "to end of file".
func findAlacBox(r io.ReaderAt, start, limit int64, depth int) bool {
	if depth > 6 {
		return false
	}
	var pos int64
	for pos+8 <= limit {
		var hdr [8]byte
		if _, err := r.ReadAt(hdr[:], start+pos); err != nil {
			return false
		}
		boxSize := int64(binary.BigEndian.Uint32(hdr[0:4]))
		boxType := string(hdr[4:8])
		if boxSize == 0 { // "extends to end of file"
			boxSize = limit - pos
		}
		if boxSize < 8 || boxSize > limit-pos {
			return false
		}
		switch boxType {
		case "moov", "trak", "mdia", "minf", "stbl":
			if findAlacBox(r, start+pos+8, boxSize-8, depth+1) {
				return true
			}
		case "stsd":
			// stsd body: version/flags(4) + entry_count(4), then entries of
			// size(4) + format fourcc(4). The first entry decides.
			var ent [8]byte
			if _, err := r.ReadAt(ent[:], start+pos+16); err != nil {
				return false
			}
			switch string(ent[4:8]) {
			case "alac", "ec-3", "ac-3":
				return true
			}
			return false
		}
		pos += boxSize
	}
	return false
}
