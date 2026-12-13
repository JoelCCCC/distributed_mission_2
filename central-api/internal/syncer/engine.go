package syncer

import (
	"context"
	"errors"
	"fmt"
	"log"
	"path"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"distributed_mission_2/central-api/internal/storage"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

var ErrSyncAlreadyRunning = errors.New("a sync job is already running")

type Engine struct {
	pool    *pgxpool.Pool
	rep     *storage.Replicator
	workers int
	running atomic.Bool
}

func NewEngine(pool *pgxpool.Pool, rep *storage.Replicator, workers int) *Engine {
	if workers < 1 {
		workers = 4
	}
	return &Engine{
		pool:    pool,
		rep:     rep,
		workers: workers,
	}
}

type activeFileRecord struct {
	FileID      uuid.UUID
	FullPath    string // e.g., /storage/engineering/specs/design.pdf
	RelPath     string // e.g., engineering/specs/design.pdf
	SizeBytes   int64
	SHA256Hash  string
	ArchivePath string
}

type archiveBlobRecord struct {
	SHA256Hash  string
	SizeBytes   int64
	ArchivePath string
}

type archiveMirrorRecord struct {
	FullPath    string // e.g., /storage/engineering/Private folder/v1_design.pdf
	RelPath     string
	SizeBytes   int64
	SHA256Hash  string
	ArchivePath string // e.g., /storage/archive/<sha256>.blob
}

// StartJob inserts a RUNNING sync_jobs row and launches background reconciliation.
func (e *Engine) StartJob(ctx context.Context, triggeredBy uuid.UUID) (uuid.UUID, error) {
	if !e.running.CompareAndSwap(false, true) {
		return uuid.Nil, ErrSyncAlreadyRunning
	}

	var jobID uuid.UUID
	err := e.pool.QueryRow(ctx, `
		INSERT INTO sync_jobs (triggered_by, status, files_checked, files_repaired)
		VALUES ($1, 'RUNNING', 0, 0)
		RETURNING id
	`, triggeredBy).Scan(&jobID)
	if err != nil {
		e.running.Store(false)
		return uuid.Nil, fmt.Errorf("create sync job: %w", err)
	}

	go e.run(jobID)
	return jobID, nil
}

func (e *Engine) run(jobID uuid.UUID) {
	defer e.running.Store(false)

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()

	var (
		filesChecked  atomic.Int64
		filesRepaired atomic.Int64
		errMu         sync.Mutex
		errMessages   []string
	)

	addErr := func(msg string) {
		log.Printf("[sync %s] ERROR: %s", jobID, msg)
		errMu.Lock()
		errMessages = append(errMessages, msg)
		errMu.Unlock()
	}

	updateProgress := func() {
		_, _ = e.pool.Exec(ctx, `
			UPDATE sync_jobs
			SET files_checked = $1, files_repaired = $2
			WHERE id = $3
		`, filesChecked.Load(), filesRepaired.Load(), jobID)
	}

	// Periodically flush progress to Postgres for live frontend polling.
	stopTicker := make(chan struct{})
	go func() {
		ticker := time.NewTicker(750 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-ticker.C:
				updateProgress()
			case <-stopTicker:
				return
			}
		}
	}()

	// 1. Ensure all folders exist on S1 and S2, and gather root department folders.
	allFolderPaths, rootFolderNames, err := e.loadFolderPaths(ctx)
	if err != nil {
		addErr(fmt.Sprintf("load folder paths: %v", err))
		close(stopTicker)
		e.finalize(jobID, filesChecked.Load(), filesRepaired.Load(), errMessages)
		return
	}

	for _, relDir := range allFolderPaths {
		if mkErr := e.rep.MkdirActive(ctx, relDir); mkErr != nil {
			addErr(fmt.Sprintf("ensure folder %s: %v", relDir, mkErr))
		}
	}

	// 2. Load all ACTIVE files with their resolved paths.
	activeFiles, err := e.loadActiveFiles(ctx)
	if err != nil {
		addErr(fmt.Sprintf("load active files: %v", err))
		close(stopTicker)
		e.finalize(jobID, filesChecked.Load(), filesRepaired.Load(), errMessages)
		return
	}

	expectedActiveSet := make(map[string]struct{}, len(activeFiles))
	activeByHash := make(map[string]activeFileRecord, len(activeFiles))
	for _, af := range activeFiles {
		expectedActiveSet[af.FullPath] = struct{}{}
		activeByHash[af.SHA256Hash] = af
	}

	// 3. Worker pool: reconcile ACTIVE files across S1 and S2.
	activeJobs := make(chan activeFileRecord, e.workers*4)
	var wg sync.WaitGroup
	for i := 0; i < e.workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for rec := range activeJobs {
				repaired, checkErr := e.reconcileActiveFile(rec)
				filesChecked.Add(1)
				if repaired > 0 {
					filesRepaired.Add(int64(repaired))
				}
				if checkErr != nil {
					addErr(checkErr.Error())
				}
			}
		}()
	}
	for _, af := range activeFiles {
		activeJobs <- af
	}
	close(activeJobs)
	wg.Wait()

	// 4. Orphan cleanup on S1 & S2 for every department root folder.
	for _, rootName := range rootFolderNames {
		deptRoot, pathErr := storage.BuildStoragePath(rootName)
		if pathErr != nil {
			continue
		}
		for _, node := range []*storage.NodeClient{e.rep.S1, e.rep.S2} {
			remoteFiles, walkErr := node.WalkFiles(deptRoot)
			if walkErr != nil {
				addErr(fmt.Sprintf("walk %s on %s: %v", deptRoot, node.Name(), walkErr))
				continue
			}
			for _, rf := range remoteFiles {
				if _, ok := expectedActiveSet[rf.FullPath]; ok {
					continue
				}
				// Skip fresh .part uploads that may be in flight.
				if strings.HasSuffix(rf.FullPath, ".part") && time.Since(rf.ModTime) < 5*time.Minute {
					continue
				}
				if rmErr := node.Remove(rf.FullPath); rmErr != nil {
					addErr(fmt.Sprintf("delete orphan %s on %s: %v", rf.FullPath, node.Name(), rmErr))
				} else {
					log.Printf("[sync %s] Removed orphan %s from %s", jobID, rf.FullPath, node.Name())
					filesRepaired.Add(1)
				}
			}
		}
	}

	// 5. Worker pool: verify all distinct file_versions blobs (ACTIVE & ARCHIVED) exist on S3.
	archiveBlobs, err := e.loadArchiveBlobs(ctx)
	if err != nil {
		addErr(fmt.Sprintf("load archive blobs: %v", err))
	} else {
		blobJobs := make(chan archiveBlobRecord, e.workers*4)
		var bwg sync.WaitGroup
		for i := 0; i < e.workers; i++ {
			bwg.Add(1)
			go func() {
				defer bwg.Done()
				for blob := range blobJobs {
					repaired, checkErr := e.reconcileArchiveBlob(blob, activeByHash)
					filesChecked.Add(1)
					if repaired {
						filesRepaired.Add(1)
					}
					if checkErr != nil {
						addErr(checkErr.Error())
					}
				}
			}()
		}
		for _, blob := range archiveBlobs {
			blobJobs <- blob
		}
		close(blobJobs)
		bwg.Wait()
	}

	// 6. Worker pool: ensure every file_version also has its readable mirrored copy on S3
	// inside the matching folder tree (e.g., /storage/<dept>/<folder>/v1_<file>).
	archiveMirrors, err := e.loadArchiveMirrors(ctx)
	if err != nil {
		addErr(fmt.Sprintf("load archive mirrors: %v", err))
	} else {
		mirrorJobs := make(chan archiveMirrorRecord, e.workers*4)
		var mwg sync.WaitGroup
		for i := 0; i < e.workers; i++ {
			mwg.Add(1)
			go func() {
				defer mwg.Done()
				for rec := range mirrorJobs {
					repaired, checkErr := e.reconcileArchiveMirror(rec)
					filesChecked.Add(1)
					if repaired {
						filesRepaired.Add(1)
					}
					if checkErr != nil {
						addErr(checkErr.Error())
					}
				}
			}()
		}
		for _, rec := range archiveMirrors {
			mirrorJobs <- rec
		}
		close(mirrorJobs)
		mwg.Wait()
	}

	close(stopTicker)
	e.finalize(jobID, filesChecked.Load(), filesRepaired.Load(), errMessages)
}

func (e *Engine) reconcileActiveFile(rec activeFileRecord) (int, error) {
	s1Stat, s1Err := e.rep.S1.Stat(rec.FullPath)
	s1Healthy := s1Err == nil && s1Stat.Size() == rec.SizeBytes

	s2Stat, s2Err := e.rep.S2.Stat(rec.FullPath)
	s2Healthy := s2Err == nil && s2Stat.Size() == rec.SizeBytes

	if s1Healthy && s2Healthy {
		return 0, nil
	}

	// Pick the healthiest available source (healthy active peer first, then S3 archive).
	var (
		tmpPath    string
		actualHash string
		cleanup    func()
		err        error
	)

	switch {
	case s1Healthy:
		tmpPath, actualHash, _, cleanup, err = e.rep.S1.DownloadToTempFile(rec.FullPath)
	case s2Healthy:
		tmpPath, actualHash, _, cleanup, err = e.rep.S2.DownloadToTempFile(rec.FullPath)
	default:
		tmpPath, actualHash, _, cleanup, err = e.rep.S3.DownloadToTempFile(rec.ArchivePath)
	}

	// If active peer's hash didn't match DB, fall back to S3 immutable archive.
	if err == nil && actualHash != rec.SHA256Hash {
		cleanup()
		tmpPath, actualHash, _, cleanup, err = e.rep.S3.DownloadToTempFile(rec.ArchivePath)
	}
	if err != nil {
		return 0, fmt.Errorf("repair %s: no healthy source available (%v)", rec.RelPath, err)
	}
	defer cleanup()

	if actualHash != rec.SHA256Hash {
		return 0, fmt.Errorf("repair %s: hash mismatch from source (expected %s, got %s)", rec.RelPath, rec.SHA256Hash, actualHash)
	}

	repaired := 0
	var repairErrs []string
	if !s1Healthy {
		if upErr := e.rep.S1.AtomicUploadFromFile(tmpPath, rec.FullPath); upErr != nil {
			repairErrs = append(repairErrs, fmt.Sprintf("S1: %v", upErr))
		} else {
			repaired++
		}
	}
	if !s2Healthy {
		if upErr := e.rep.S2.AtomicUploadFromFile(tmpPath, rec.FullPath); upErr != nil {
			repairErrs = append(repairErrs, fmt.Sprintf("S2: %v", upErr))
		} else {
			repaired++
		}
	}

	if len(repairErrs) > 0 {
		return repaired, fmt.Errorf("repair %s failed (%s)", rec.RelPath, strings.Join(repairErrs, "; "))
	}
	return repaired, nil
}

func (e *Engine) reconcileArchiveBlob(blob archiveBlobRecord, activeByHash map[string]activeFileRecord) (bool, error) {
	st, err := e.rep.S3.Stat(blob.ArchivePath)
	if err == nil && st.Size() == blob.SizeBytes {
		return false, nil
	}

	// Attempt to self-heal S3 if an active file with this exact SHA-256 is healthy on S1 or S2.
	if af, ok := activeByHash[blob.SHA256Hash]; ok {
		for _, node := range []*storage.NodeClient{e.rep.S1, e.rep.S2} {
			tmpPath, actualHash, _, cleanup, dlErr := node.DownloadToTempFile(af.FullPath)
			if dlErr != nil {
				continue
			}
			if actualHash == blob.SHA256Hash {
				upErr := e.rep.S3.AtomicUploadFromFile(tmpPath, blob.ArchivePath)
				cleanup()
				if upErr == nil {
					return true, nil
				}
			} else {
				cleanup()
			}
		}
	}

	return false, fmt.Errorf("S3 archive missing or corrupted: %s (sha256=%s)", blob.ArchivePath, blob.SHA256Hash)
}

func (e *Engine) reconcileArchiveMirror(rec archiveMirrorRecord) (bool, error) {
	st, err := e.rep.S3.Stat(rec.FullPath)
	if err == nil && st.Size() == rec.SizeBytes {
		return false, nil
	}

	// Self-heal readable versioned mirror on S3 directly from S3's CAS blob.
	tmpPath, actualHash, _, cleanup, dlErr := e.rep.S3.DownloadToTempFile(rec.ArchivePath)
	if dlErr != nil {
		return false, fmt.Errorf("repair S3 mirror %s: failed to fetch archive blob %s (%v)", rec.RelPath, rec.ArchivePath, dlErr)
	}
	defer cleanup()

	if actualHash != rec.SHA256Hash {
		return false, fmt.Errorf("repair S3 mirror %s: blob hash mismatch (expected %s, got %s)", rec.RelPath, rec.SHA256Hash, actualHash)
	}

	if upErr := e.rep.S3.AtomicUploadFromFile(tmpPath, rec.FullPath); upErr != nil {
		return false, fmt.Errorf("repair S3 mirror %s: %v", rec.RelPath, upErr)
	}
	return true, nil
}

func (e *Engine) loadFolderPaths(ctx context.Context) ([]string, []string, error) {
	rows, err := e.pool.Query(ctx, `
		WITH RECURSIVE tree AS (
			SELECT id, name, parent_id, name::TEXT AS rel_path
			FROM folders
			WHERE parent_id IS NULL
			UNION ALL
			SELECT f.id, f.name, f.parent_id, t.rel_path || '/' || f.name
			FROM folders f
			JOIN tree t ON f.parent_id = t.id
		)
		SELECT rel_path, parent_id IS NULL AS is_root FROM tree
	`)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()

	var allPaths, roots []string
	for rows.Next() {
		var relPath string
		var isRoot bool
		if scanErr := rows.Scan(&relPath, &isRoot); scanErr != nil {
			return nil, nil, scanErr
		}
		allPaths = append(allPaths, relPath)
		if isRoot {
			roots = append(roots, relPath)
		}
	}
	return allPaths, roots, rows.Err()
}

func (e *Engine) loadActiveFiles(ctx context.Context) ([]activeFileRecord, error) {
	rows, err := e.pool.Query(ctx, `
		WITH RECURSIVE tree AS (
			SELECT id, name::TEXT AS rel_path
			FROM folders
			WHERE parent_id IS NULL
			UNION ALL
			SELECT f.id, t.rel_path || '/' || f.name
			FROM folders f
			JOIN tree t ON f.parent_id = t.id
		)
		SELECT fi.id, t.rel_path || '/' || fi.name AS file_rel_path,
		       fv.size_bytes, fv.sha256_hash, fv.archive_path
		FROM files fi
		JOIN tree t ON fi.folder_id = t.id
		JOIN file_versions fv ON fi.current_version_id = fv.id
		WHERE fi.status = 'ACTIVE'
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var records []activeFileRecord
	for rows.Next() {
		var rec activeFileRecord
		if scanErr := rows.Scan(&rec.FileID, &rec.RelPath, &rec.SizeBytes, &rec.SHA256Hash, &rec.ArchivePath); scanErr != nil {
			return nil, scanErr
		}
		fullPath, pathErr := storage.BuildStoragePath(rec.RelPath)
		if pathErr != nil {
			continue
		}
		rec.FullPath = path.Clean(fullPath)
		rec.SHA256Hash = strings.TrimSpace(rec.SHA256Hash)
		records = append(records, rec)
	}
	return records, rows.Err()
}

func (e *Engine) loadArchiveBlobs(ctx context.Context) ([]archiveBlobRecord, error) {
	rows, err := e.pool.Query(ctx, `
		SELECT DISTINCT sha256_hash, size_bytes, archive_path
		FROM file_versions
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var blobs []archiveBlobRecord
	for rows.Next() {
		var b archiveBlobRecord
		if scanErr := rows.Scan(&b.SHA256Hash, &b.SizeBytes, &b.ArchivePath); scanErr != nil {
			return nil, scanErr
		}
		b.SHA256Hash = strings.TrimSpace(b.SHA256Hash)
		blobs = append(blobs, b)
	}
	return blobs, rows.Err()
}

func (e *Engine) loadArchiveMirrors(ctx context.Context) ([]archiveMirrorRecord, error) {
	rows, err := e.pool.Query(ctx, `
		WITH RECURSIVE tree AS (
			SELECT id, name::TEXT AS rel_path
			FROM folders
			WHERE parent_id IS NULL
			UNION ALL
			SELECT f.id, t.rel_path || '/' || f.name
			FROM folders f
			JOIN tree t ON f.parent_id = t.id
		)
		SELECT t.rel_path, fi.name, fv.version_number,
		       fv.size_bytes, fv.sha256_hash, fv.archive_path
		FROM file_versions fv
		JOIN files fi ON fv.file_id = fi.id
		JOIN tree t ON fi.folder_id = t.id
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var records []archiveMirrorRecord
	for rows.Next() {
		var (
			folderRelPath string
			fileName      string
			verNum        int
			rec           archiveMirrorRecord
		)
		if scanErr := rows.Scan(&folderRelPath, &fileName, &verNum, &rec.SizeBytes, &rec.SHA256Hash, &rec.ArchivePath); scanErr != nil {
			return nil, scanErr
		}
		rec.RelPath = storage.ArchiveVersionRelPath(folderRelPath, fileName, verNum)
		fullPath, pathErr := storage.BuildStoragePath(rec.RelPath)
		if pathErr != nil {
			continue
		}
		rec.FullPath = path.Clean(fullPath)
		rec.SHA256Hash = strings.TrimSpace(rec.SHA256Hash)
		records = append(records, rec)
	}
	return records, rows.Err()
}

func (e *Engine) finalize(jobID uuid.UUID, checked, repaired int64, errMessages []string) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	status := "COMPLETED"
	var errLog *string
	if len(errMessages) > 0 {
		status = "FAILED"
		joined := strings.Join(errMessages, "\n")
		errLog = &joined
	}

	_, err := e.pool.Exec(ctx, `
		UPDATE sync_jobs
		SET status = $1,
		    files_checked = $2,
		    files_repaired = $3,
		    error_log = $4,
		    finished_at = NOW()
		WHERE id = $5
	`, status, checked, repaired, errLog, jobID)
	if err != nil {
		log.Printf("[sync %s] failed to finalize job: %v", jobID, err)
	}
}
