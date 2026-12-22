package downloads

// slskd.go - single-session Soulseek daemon manager.
//
// The Python side (scripts/soulseek_dl.py --daemon) logs in ONCE and serves
// search/download actions as JSON lines on stdin, emitting JSON events on
// stdout. This manager owns that process and correlates events to jobs.
// Per-track spawns were the source of login churn that slsknet resets
// ("expected login response from server but got None").

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"sync"
	"time"

	"musicapp/internal/hideexec"
	"musicapp/internal/store"
)

var (
	slskdMu      sync.Mutex
	slskdCmd     *exec.Cmd
	slskdStdin   io.WriteCloser
	slskdPending = map[string]chan slskEvent{}
)

type slskEvent struct {
	ID      string             `json:"id"`
	Event   string             `json:"event"`
	Payload []slskRawCandidate `json:"payload"`
	Pct     int                `json:"pct"`
	Done    int64              `json:"done"`
	Total   int64              `json:"total"`
	Path    string             `json:"path"`
	Message string             `json:"message"`
}

var errSlskDaemonUnavailable = errors.New("slsk daemon unavailable")

// slskdAvailable reports whether the daemon can run with current settings.
func slskdAvailable() bool {
	return store.GetSetting("slsk_username", "") != "" &&
		store.GetSetting("slsk_password", "") != "" &&
		findSlsk() != "" &&
		slskScriptPath() != ""
}

// ensureSlskDaemon starts the daemon if it isn't running. Returns
// errSlskDaemonUnavailable when Python/script/credentials are missing so
// callers fall back to the one-shot path (graceful degradation invariant).
func ensureSlskDaemon() error {
	slskdMu.Lock()
	defer slskdMu.Unlock()
	if slskdCmd != nil && slskdCmd.Process != nil {
		return nil
	}
	if !slskdAvailable() {
		return errSlskDaemonUnavailable
	}
	user := store.GetSetting("slsk_username", "")
	pass := store.GetSetting("slsk_password", "")
	python := findSlsk()
	script := slskScriptPath()
	args := []string{
		script, "--daemon",
		"--username", user,
		"--share", SlskShareDir(),
		"--concurrency", strconv.Itoa(MaxConcurrentDownloads()),
	}
	cmd := hideexec.Command(python, args...)
	cmd.Env = append(os.Environ(), "SLSK_PASSWORD="+pass)
	// C2: the daemon owns transfers; kill its whole tree on app shutdown.
	ConfigureCmdProcessTree(cmd)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	slskdCmd = cmd
	slskdStdin = stdin
	go slskdReadLoop(stdout)
	return nil
}

// slskdReadLoop dispatches daemon events: progress updates the job row
// directly; everything else goes to the awaiting job's channel.
func slskdReadLoop(stdout io.ReadCloser) {
	scanner := bufio.NewScanner(stdout)
	scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	for scanner.Scan() {
		var ev slskEvent
		if json.Unmarshal(scanner.Bytes(), &ev) != nil || ev.ID == "" {
			continue
		}
		if ev.Event == "progress" {
			stage := fmt.Sprintf("%d%% (%d / %d)", ev.Pct, ev.Done, ev.Total)
			store.DB.Exec("UPDATE download_jobs SET progress_stage=? WHERE id=?", stage, ev.ID)
			continue
		}
		slskdMu.Lock()
		ch, ok := slskdPending[ev.ID]
		if ok {
			delete(slskdPending, ev.ID)
		}
		slskdMu.Unlock()
		if ok {
			ch <- ev
			close(ch)
		}
	}
	// Daemon died: fail everything in flight; the next call restarts it.
	slskdMu.Lock()
	slskdCmd = nil
	slskdStdin = nil
	for id, ch := range slskdPending {
		ch <- slskEvent{ID: id, Event: "error", Message: "Soulseek session ended unexpectedly"}
		close(ch)
	}
	slskdPending = map[string]chan slskEvent{}
	slskdMu.Unlock()
}

// slskdCall writes one action line and returns the channel its events
// (progress excluded) will arrive on.
func slskdCall(id string, payload map[string]any) (chan slskEvent, error) {
	slskdMu.Lock()
	defer slskdMu.Unlock()
	if slskdCmd == nil || slskdStdin == nil {
		return nil, errSlskDaemonUnavailable
	}
	ch := make(chan slskEvent, 8)
	slskdPending[id] = ch
	payload["id"] = id
	b, err := json.Marshal(payload)
	if err != nil {
		delete(slskdPending, id)
		return nil, err
	}
	if _, err := slskdStdin.Write(append(b, '\n')); err != nil {
		delete(slskdPending, id)
		return nil, err
	}
	return ch, nil
}

// slskdSearch routes a search through the daemon.
func slskdSearch(query string) ([]slskRawCandidate, error) {
	if err := ensureSlskDaemon(); err != nil {
		return nil, err
	}
	ch, err := slskdCall("search-"+strconv.FormatInt(time.Now().UnixNano(), 10), map[string]any{
		"action": "search", "query": query,
	})
	if err != nil {
		return nil, err
	}
	deadline := time.After(SearchTimeout)
	for {
		select {
		case ev := <-ch:
			switch ev.Event {
			case "results":
				return ev.Payload, nil
			case "error":
				return nil, fmt.Errorf("soulseek search failed: %s", ev.Message)
			}
		case <-deadline:
			return nil, fmt.Errorf("soulseek search timed out after %v", SearchTimeout)
		}
	}
}

// slskdDownload routes one download job through the daemon, updating the
// job row from progress events. ctx cancellation sends a cancel action.
func slskdDownload(job *DownloadJob, candidatesJSON, destDir, workDir, fmtPref string, minBr int, ctxDone <-chan struct{}) (slskDownloadResult, error) {
	var res slskDownloadResult
	candidates := json.RawMessage(candidatesJSON)
	ch, err := slskdCall(job.ID, map[string]any{
		"action":       "download",
		"query":        slskQuery(job),
		"candidates":   candidates,
		"out":          destDir,
		"work":         workDir,
		"format":       fmtPref,
		"min_bitrate":  minBr,
	})
	if err != nil {
		return res, err
	}
	cancelSent := false
	deadline := time.After(DownloadTimeout)
	for {
		select {
		case ev := <-ch:
			switch ev.Event {
			case "done":
				res.Path = ev.Path
				return res, nil
			case "error":
				return res, fmt.Errorf("soulseek failed: %s", ev.Message)
			}
		case <-ctxDone:
			if !cancelSent {
				cancelSent = true
				slskdMu.Lock()
				_, pending := slskdPending[job.ID]
				slskdMu.Unlock()
				if pending {
					slskdCall(job.ID, map[string]any{"action": "cancel"})
				}
			}
		case <-deadline:
			return res, fmt.Errorf("soulseek timed out after %v", DownloadTimeout)
		}
	}
}
