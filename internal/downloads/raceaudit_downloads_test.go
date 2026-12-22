package downloads

// Race-audit repro tests. READ-ONLY audit artifact: demonstrates two races in
// the download pipeline without modifying any existing file.
//   1. slskTurn turnstile leak: ProcessDownloadQueue claims the turn, then
//      early-returns on an empty queue / DB error / lost claim WITHOUT
//      releasing it. Every later Soulseek job is then rejected forever.
//   2. Stale-status overwrite: DownloadQueueAddHandler's post-create
//      DbUpdateJob (handlers/downloads.go) writes status='queued' from a
//      stale job copy after the queue runner may already have claimed the
//      job, resetting a live/claimed job to claimable.

import (
	"path/filepath"
	"testing"

	"musicapp/internal/store"
)

func raceAuditInitDB(t *testing.T) {
	t.Helper()
	prevPath := store.DBPath
	store.InitDB(filepath.Join(t.TempDir(), "raceaudit.db"))
	InitDownloadTables()
	t.Cleanup(func() {
		store.DB.Close()
		store.DBPath = prevPath
	})
}

// TestRaceAuditSlskTurnLeakOnEmptyQueue reproduces the turnstile leak via the
// most common trigger: an unconditional queue kick while the queue is empty.
// The per-job re-kick (downloads.go, "store.SafeGo(\"process-queue\", ...)"
// right after ProcessSingleDownload), DownloadTogglePauseHandler and
// DownloadJobSelectHandler all call ProcessDownloadQueue without checking
// that the queue is non-empty. In a Soulseek-gated mode the runner:
//   claims a slot -> claims slskTurn (downloads.go tryClaimSlskTurn) ->
//   DbGetQueuedJobs returns empty -> "releaseSlot(); return" - and the turn
// is never released (releaseSlskTurn only runs in the spawned-job goroutine's
// defer, which is never reached on this path).
//
// Expected (correct) behavior: the turn is free after the call.
// Actual: slskTurn == 1 forever -> every future tryClaimSlskTurn fails ->
// ProcessDownloadQueue releases its slot and returns immediately -> the whole
// Soulseek pipeline is dead until process restart (the watchdog re-kick hits
// the same stuck CAS).
func TestRaceAuditSlskTurnLeakOnEmptyQueue(t *testing.T) {
	raceAuditInitDB(t)
	store.SetSetting("download_source", "soulseek")
	store.SetSetting("download_paused", "false")
	t.Cleanup(releaseSlskTurn)
	releaseSlskTurn() // clean slate

	if !tryClaimSlskTurn() {
		t.Fatalf("precondition failed: could not claim an initially-free turn")
	}
	releaseSlskTurn()

	// Queue is empty. This is a perfectly legal state for the unconditional
	// kickers listed above.
	ProcessDownloadQueue()

	if !tryClaimSlskTurn() {
		t.Fatalf("LEAK CONFIRMED: slskTurn still held after ProcessDownloadQueue returned on an empty queue; every future Soulseek job will be rejected until restart")
	}
	releaseSlskTurn()
}

// TestRaceAuditStaleStatusOverwrite deterministically demonstrates the
// DownloadQueueAddHandler "v2" tail race:
//
//	handlers/downloads.go DownloadQueueAddHandler:
//	    job, err := downloads.CreateDownloadJob(...)   // inserts row, spawns queue runner
//	    if req.Pipeline == "v2" { ... downloads.DbUpdateJob(job) }  // job.Status is still "queued"
//
// CreateDownloadJob kicks ProcessDownloadQueue via SafeGo (downloads.go),
// so the runner can claim the job (atomic
// `UPDATE download_jobs SET status='searching' WHERE id=? AND status='queued'`,
// downloads.go) BEFORE the handler's DbUpdateJob lands. DbUpdateJob writes
// status = job.Status ("queued", stale) unconditionally, so the claimed job
// becomes claimable AGAIN and a second runner takes it: two goroutines own
// one job (duplicate download, interleaved DbUpdateJob writes, double
// ActiveJobs registration under one job ID).
//
// This test replays that interleaving with the real functions: claim (as the
// runner does), then the handler's v2 meta write, then a second claim - which
// must affect 0 rows. The handler must persist meta via DbUpdateJobMeta
// (status untouched); a full DbUpdateJob here would re-queue an owned job.
func TestRaceAuditStaleStatusOverwrite(t *testing.T) {
	raceAuditInitDB(t)
	store.SetSetting("download_paused", "true") // keep CreateDownloadJob's own kick inert
	t.Cleanup(releaseSlskTurn)

	job, err := CreateDownloadJob("user", "query", "Artist", "Title", "", "", 0, 0, "", "", 0)
	if err != nil {
		t.Fatalf("CreateDownloadJob: %v", err)
	}
	if job.Status != "queued" {
		t.Fatalf("precondition: job status %q", job.Status)
	}

	// Interleave step 1: the queue runner claims the job first (verbatim
	// ProcessDownloadQueue claim statement).
	res, err := store.DB.Exec(`UPDATE download_jobs SET status='searching' WHERE id=? AND status='queued'`, job.ID)
	if err != nil {
		t.Fatalf("runner claim: %v", err)
	}
	if n, _ := res.RowsAffected(); n != 1 {
		t.Fatalf("precondition: runner claim affected %d rows", n)
	}

	// Interleave step 2: the HTTP handler's v2 tail runs after the claim -
	// it persists meta via DbUpdateJobMeta (never a full DbUpdateJob, whose
	// stale status='queued' would make the owned job claimable again).
	DbUpdateJobMeta(job.ID, "v2", "rec-1", "rel-1", "art-1", "Rock", "1987")

	// Interleave step 3: a second runner claims the SAME job. The job must
	// still be owned, so this must affect 0 rows.
	res2, err := store.DB.Exec(`UPDATE download_jobs SET status='searching' WHERE id=? AND status='queued'`, job.ID)
	if err != nil {
		t.Fatalf("second claim: %v", err)
	}
	if n, _ := res2.RowsAffected(); n != 0 {
		t.Fatalf("RACE: a meta write resurrected a claimed job - second runner re-claimed job %s", job.ID)
	}

	// The meta fields must still land on the owned row.
	var pipeline, rec string
	if err := store.DB.QueryRow(`SELECT pipeline, recording_id FROM download_jobs WHERE id=?`, job.ID).Scan(&pipeline, &rec); err != nil {
		t.Fatalf("read back: %v", err)
	}
	if pipeline != "v2" || rec != "rec-1" {
		t.Fatalf("meta not persisted: pipeline=%q recording_id=%q", pipeline, rec)
	}
}
