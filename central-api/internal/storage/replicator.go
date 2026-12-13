package storage

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log"
	"os"

	"golang.org/x/sync/errgroup"
)

var ErrFileTooLarge = errors.New("file exceeds maximum allowed upload size")

type Replicator struct {
	S1 *NodeClient
	S2 *NodeClient
	S3 *NodeClient
}

func NewReplicator(s1, s2, s3 *NodeClient) *Replicator {
	return &Replicator{S1: s1, S2: s2, S3: s3}
}

func (r *Replicator) Close() {
	r.S1.Close()
	r.S2.Close()
	r.S3.Close()
}

// ArchivePathForHash returns the content-addressable path on Server 3.
func ArchivePathForHash(sha256Hash string) string {
	return fmt.Sprintf("%s/archive/%s.blob", StorageRoot, sha256Hash)
}

// ArchiveVersionRelPath returns the readable versioned path inside the mirrored folder tree on Server 3.
func ArchiveVersionRelPath(folderRelPath, fileName string, versionNumber int) string {
	return fmt.Sprintf("%s/v%d_%s", folderRelPath, versionNumber, fileName)
}

// SpoolAndHash streams incoming upload bytes into a temporary file while calculating
// SHA-256 and byte length in O(1) RAM using io.TeeReader.
func SpoolAndHash(src io.Reader, maxBytes int64) (tempPath string, sha256Hex string, sizeBytes int64, cleanup func(), err error) {
	tmpFile, err := os.CreateTemp("", "filesync-upload-*")
	if err != nil {
		return "", "", 0, nil, fmt.Errorf("create upload temp file: %w", err)
	}
	tmpPath := tmpFile.Name()
	cleanupFn := func() {
		_ = os.Remove(tmpPath)
	}

	hasher := sha256.New()
	limited := io.LimitReader(src, maxBytes+1)
	written, copyErr := io.Copy(tmpFile, io.TeeReader(limited, hasher))
	closeErr := tmpFile.Close()

	if copyErr != nil {
		cleanupFn()
		return "", "", 0, nil, fmt.Errorf("spool upload: %w", copyErr)
	}
	if closeErr != nil {
		cleanupFn()
		return "", "", 0, nil, closeErr
	}
	if written > maxBytes {
		cleanupFn()
		return "", "", 0, nil, ErrFileTooLarge
	}

	return tmpPath, hex.EncodeToString(hasher.Sum(nil)), written, cleanupFn, nil
}

// MkdirActive creates a directory on Server 1, Server 2, and Server 3 in parallel.
func (r *Replicator) MkdirActive(ctx context.Context, relDirPath string) error {
	remotePath, err := BuildStoragePath(relDirPath)
	if err != nil {
		return err
	}
	g, _ := errgroup.WithContext(ctx)
	g.Go(func() error {
		return r.S1.EnsureDir(remotePath)
	})
	g.Go(func() error {
		return r.S2.EnsureDir(remotePath)
	})
	g.Go(func() error {
		return r.S3.EnsureDir(remotePath)
	})
	return g.Wait()
}

// ReplicateUpload atomically writes a spooled file in parallel to S1 & S2,
// writes the readable versioned copy inside S3's mirrored folder tree, and
// writes the content-addressable blob on S3 unless deduplicated.
func (r *Replicator) ReplicateUpload(
	ctx context.Context,
	localTempPath string,
	activeRelPath string,
	archiveMirrorRelPath string,
	archiveFullPath string,
	expectedSize int64,
	hashAlreadyInDB bool,
) (s3Deduplicated bool, err error) {
	activeFullPath, err := BuildStoragePath(activeRelPath)
	if err != nil {
		return false, err
	}
	archiveMirrorFullPath, err := BuildStoragePath(archiveMirrorRelPath)
	if err != nil {
		return false, err
	}

	needS3BlobUpload := true
	if hashAlreadyInDB {
		if st, statErr := r.S3.Stat(archiveFullPath); statErr == nil && st.Size() == expectedSize {
			needS3BlobUpload = false
			s3Deduplicated = true
		}
	}

	g, _ := errgroup.WithContext(ctx)
	g.Go(func() error {
		return r.S1.AtomicUploadFromFile(localTempPath, activeFullPath)
	})
	g.Go(func() error {
		return r.S2.AtomicUploadFromFile(localTempPath, activeFullPath)
	})
	g.Go(func() error {
		return r.S3.AtomicUploadFromFile(localTempPath, archiveMirrorFullPath)
	})
	if needS3BlobUpload {
		g.Go(func() error {
			return r.S3.AtomicUploadFromFile(localTempPath, archiveFullPath)
		})
	}

	if err := g.Wait(); err != nil {
		return false, err
	}
	return s3Deduplicated, nil
}

// OpenWithFailover opens a file for streaming download trying S1 -> S2 -> S3.
// If forceArchiveOnly is true (e.g. downloading a historical or archived version), it reads directly from S3.
func (r *Replicator) OpenWithFailover(activeRelPath, archiveFullPath string, forceArchiveOnly bool) (io.ReadCloser, os.FileInfo, string, error) {
	if !forceArchiveOnly && activeRelPath != "" {
		activeFullPath, err := BuildStoragePath(activeRelPath)
		if err == nil {
			if rc, info, s1Err := r.S1.OpenRead(activeFullPath); s1Err == nil {
				return rc, info, r.S1.Name(), nil
			} else {
				log.Printf("Download failover: S1 read failed for %s (%v); trying S2", activeFullPath, s1Err)
			}

			if rc, info, s2Err := r.S2.OpenRead(activeFullPath); s2Err == nil {
				return rc, info, r.S2.Name(), nil
			} else {
				log.Printf("Download failover: S2 read failed for %s (%v); trying S3 archive", activeFullPath, s2Err)
			}
		}
	}

	rc, info, s3Err := r.S3.OpenRead(archiveFullPath)
	if s3Err != nil {
		return nil, nil, "", fmt.Errorf("all storage nodes failed (last S3 error: %w)", s3Err)
	}
	return rc, info, r.S3.Name(), nil
}

// DeleteActive removes the active file from S1 and S2 in parallel while leaving S3 untouched.
func (r *Replicator) DeleteActive(ctx context.Context, activeRelPath string) error {
	activeFullPath, err := BuildStoragePath(activeRelPath)
	if err != nil {
		return err
	}
	g, _ := errgroup.WithContext(ctx)
	g.Go(func() error {
		return r.S1.Remove(activeFullPath)
	})
	g.Go(func() error {
		return r.S2.Remove(activeFullPath)
	})
	return g.Wait()
}

// RestoreFromArchive copies an archived blob from S3, verifies its SHA-256 integrity,
// and atomically replicates it back onto S1 and S2 in parallel.
func (r *Replicator) RestoreFromArchive(ctx context.Context, archiveFullPath, activeRelPath, expectedSHA256 string) error {
	activeFullPath, err := BuildStoragePath(activeRelPath)
	if err != nil {
		return err
	}

	tmpPath, actualHash, _, cleanup, err := r.S3.DownloadToTempFile(archiveFullPath)
	if err != nil {
		return fmt.Errorf("fetch archive blob from S3: %w", err)
	}
	defer cleanup()

	if expectedSHA256 != "" && actualHash != expectedSHA256 {
		return fmt.Errorf("archive integrity check failed: expected %s got %s", expectedSHA256, actualHash)
	}

	g, _ := errgroup.WithContext(ctx)
	g.Go(func() error {
		return r.S1.AtomicUploadFromFile(tmpPath, activeFullPath)
	})
	g.Go(func() error {
		return r.S2.AtomicUploadFromFile(tmpPath, activeFullPath)
	})
	return g.Wait()
}

// HealthCheck pings all 3 storage nodes in parallel and returns status map.
func (r *Replicator) HealthCheck(ctx context.Context) map[string]string {
	results := make(map[string]string, 3)
	var (
		s1Status = "ok"
		s2Status = "ok"
		s3Status = "ok"
	)

	g, _ := errgroup.WithContext(ctx)
	g.Go(func() error {
		if err := r.S1.Ping(); err != nil {
			s1Status = err.Error()
		}
		return nil
	})
	g.Go(func() error {
		if err := r.S2.Ping(); err != nil {
			s2Status = err.Error()
		}
		return nil
	})
	g.Go(func() error {
		if err := r.S3.Ping(); err != nil {
			s3Status = err.Error()
		}
		return nil
	})
	_ = g.Wait()

	results["s1"] = s1Status
	results["s2"] = s2Status
	results["s3"] = s3Status
	return results
}
