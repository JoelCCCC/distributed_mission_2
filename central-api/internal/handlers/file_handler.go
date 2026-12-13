package handlers

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"distributed_mission_2/central-api/internal/middleware"
	"distributed_mission_2/central-api/internal/models"
	"distributed_mission_2/central-api/internal/storage"
	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type FileHandler struct {
	pool           *pgxpool.Pool
	rep            *storage.Replicator
	maxUploadBytes int64
}

func NewFileHandler(pool *pgxpool.Pool, rep *storage.Replicator, maxUploadBytes int64) *FileHandler {
	return &FileHandler{
		pool:           pool,
		rep:            rep,
		maxUploadBytes: maxUploadBytes,
	}
}

type existingFileLookup struct {
	ID                   uuid.UUID
	Name                 string
	Status               string
	CurrentVersionID     *uuid.UUID
	CurrentVersionNumber int
	MaxVersionNumber     int
	SizeBytes            int64
	UpdatedAt            time.Time
}

func (h *FileHandler) lookupExistingFile(ctx context.Context, folderID uuid.UUID, name string) (*existingFileLookup, error) {
	var info existingFileLookup
	err := h.pool.QueryRow(ctx, `
		SELECT fi.id, fi.name, fi.status, fi.current_version_id,
		       COALESCE(fv.version_number, 0),
		       COALESCE((SELECT MAX(version_number) FROM file_versions WHERE file_id = fi.id), 0),
		       COALESCE(fv.size_bytes, 0),
		       fi.updated_at
		FROM files fi
		LEFT JOIN file_versions fv ON fi.current_version_id = fv.id
		WHERE fi.folder_id = $1 AND fi.name = $2
	`, folderID, name).Scan(
		&info.ID, &info.Name, &info.Status, &info.CurrentVersionID,
		&info.CurrentVersionNumber, &info.MaxVersionNumber, &info.SizeBytes, &info.UpdatedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil
		}
		return nil, err
	}
	return &info, nil
}

// CheckConflict checks whether a filename already exists in the target folder so the UI
// can offer Overwrite vs. New Version (v2, v3...) before uploading.
func (h *FileHandler) CheckConflict(w http.ResponseWriter, r *http.Request) {
	claims := middleware.GetClaims(r.Context())

	folderID, err := uuid.Parse(strings.TrimSpace(r.URL.Query().Get("folder_id")))
	if err != nil {
		writeError(w, http.StatusBadRequest, "valid folder_id is required")
		return
	}

	cleanName, err := storage.CleanName(r.URL.Query().Get("name"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "valid name is required: "+err.Error())
		return
	}

	var deptID uuid.UUID
	err = h.pool.QueryRow(r.Context(), `SELECT department_id FROM folders WHERE id = $1`, folderID).Scan(&deptID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			writeError(w, http.StatusNotFound, "folder not found")
			return
		}
		writeError(w, http.StatusInternalServerError, "failed to verify folder")
		return
	}
	if !middleware.CanAccessDepartment(claims, deptID) {
		writeError(w, http.StatusForbidden, "access denied to this department")
		return
	}

	existing, err := h.lookupExistingFile(r.Context(), folderID, cleanName)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to check file conflict")
		return
	}

	if existing == nil {
		writeJSON(w, http.StatusOK, models.ConflictCheckResponse{Exists: false})
		return
	}

	writeJSON(w, http.StatusOK, models.ConflictCheckResponse{
		Exists: true,
		File: &models.ConflictFileInfo{
			ID:                   existing.ID,
			Name:                 existing.Name,
			Status:               existing.Status,
			CurrentVersionNumber: existing.CurrentVersionNumber,
			NextVersionNumber:    existing.MaxVersionNumber + 1,
			SizeBytes:            existing.SizeBytes,
			UpdatedAt:            existing.UpdatedAt,
		},
	})
}

// Upload streams multipart upload through SHA-256 hashing, deduplicates on S3,
// atomically replicates to S1 & S2, and supports conflict_mode: create | overwrite | new_version.
func (h *FileHandler) Upload(w http.ResponseWriter, r *http.Request) {
	claims := middleware.GetClaims(r.Context())

	// Cap body slightly above maxUploadBytes to account for multipart framing overhead.
	r.Body = http.MaxBytesReader(w, r.Body, h.maxUploadBytes+10*1024*1024)

	// Keep only 4 MB in RAM; larger uploads spill to OS temp files automatically.
	if err := r.ParseMultipartForm(4 << 20); err != nil {
		writeError(w, http.StatusBadRequest, "failed to parse multipart upload: "+err.Error())
		return
	}
	if r.MultipartForm != nil {
		defer r.MultipartForm.RemoveAll()
	}

	folderID, err := uuid.Parse(strings.TrimSpace(r.FormValue("folder_id")))
	if err != nil {
		writeError(w, http.StatusBadRequest, "valid folder_id is required")
		return
	}

	conflictMode := strings.ToLower(strings.TrimSpace(r.FormValue("conflict_mode")))
	if conflictMode == "" {
		conflictMode = "create"
	}
	if conflictMode != "create" && conflictMode != "overwrite" && conflictMode != "new_version" {
		writeError(w, http.StatusBadRequest, "conflict_mode must be create, overwrite, or new_version")
		return
	}

	var deptID uuid.UUID
	err = h.pool.QueryRow(r.Context(), `SELECT department_id FROM folders WHERE id = $1`, folderID).Scan(&deptID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			writeError(w, http.StatusNotFound, "folder not found")
			return
		}
		writeError(w, http.StatusInternalServerError, "failed to look up folder")
		return
	}
	if !middleware.CanAccessDepartment(claims, deptID) {
		writeError(w, http.StatusForbidden, "access denied to this department")
		return
	}

	fileReader, fileHeader, err := r.FormFile("file")
	if err != nil {
		writeError(w, http.StatusBadRequest, "file field is required")
		return
	}
	defer fileReader.Close()

	rawName := filepath.Base(fileHeader.Filename)
	if customName := strings.TrimSpace(r.FormValue("name")); customName != "" {
		rawName = customName
	}
	cleanName, err := storage.CleanName(rawName)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid filename: "+err.Error())
		return
	}

	// Check for existing filename collision BEFORE transferring bytes.
	existing, err := h.lookupExistingFile(r.Context(), folderID, cleanName)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to check existing file")
		return
	}
	if existing != nil && conflictMode == "create" {
		writeJSON(w, http.StatusConflict, map[string]interface{}{
			"error": "file already exists; choose conflict_mode=overwrite or conflict_mode=new_version",
			"conflict": models.ConflictFileInfo{
				ID:                   existing.ID,
				Name:                 existing.Name,
				Status:               existing.Status,
				CurrentVersionNumber: existing.CurrentVersionNumber,
				NextVersionNumber:    existing.MaxVersionNumber + 1,
				SizeBytes:            existing.SizeBytes,
				UpdatedAt:            existing.UpdatedAt,
			},
		})
		return
	}

	_, folderRelPath, err := resolveFolderBreadcrumbs(r.Context(), h.pool, folderID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to resolve folder path")
		return
	}

	// Stream bytes to local temp spool while computing SHA-256 hash in O(1) RAM.
	tempPath, sha256Hex, sizeBytes, cleanup, err := storage.SpoolAndHash(fileReader, h.maxUploadBytes)
	if err != nil {
		if errors.Is(err, storage.ErrFileTooLarge) {
			writeError(w, http.StatusRequestEntityTooLarge, err.Error())
			return
		}
		writeError(w, http.StatusInternalServerError, "failed to process upload stream: "+err.Error())
		return
	}
	defer cleanup()

	archiveFullPath := storage.ArchivePathForHash(sha256Hex)
	activeRelPath := folderRelPath + "/" + cleanName

	targetVersionNumber := 1
	if existing != nil {
		if conflictMode == "overwrite" && existing.CurrentVersionID != nil {
			targetVersionNumber = existing.CurrentVersionNumber
		} else {
			targetVersionNumber = existing.MaxVersionNumber + 1
		}
	}
	archiveMirrorRelPath := storage.ArchiveVersionRelPath(folderRelPath, cleanName, targetVersionNumber)

	// Check if SHA-256 hash already exists in file_versions for Server 3 deduplication.
	var hashExists bool
	if err := h.pool.QueryRow(r.Context(), `
		SELECT EXISTS(SELECT 1 FROM file_versions WHERE sha256_hash = $1)
	`, sha256Hex).Scan(&hashExists); err != nil {
		writeError(w, http.StatusInternalServerError, "failed to check archive deduplication")
		return
	}

	// Atomically replicate to S1 & S2 in parallel, mirror versioned copy into S3's folder tree,
	// and write content-addressable blob on S3 unless deduplicated.
	deduplicated, err := h.rep.ReplicateUpload(
		r.Context(), tempPath, activeRelPath, archiveMirrorRelPath, archiveFullPath, sizeBytes, hashExists,
	)
	if err != nil {
		writeError(w, http.StatusBadGateway, "storage replication failed: "+err.Error())
		return
	}

	// Persist metadata atomically in PostgreSQL.
	tx, err := h.pool.Begin(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to start database transaction")
		return
	}
	defer tx.Rollback(r.Context())

	var (
		fileID        uuid.UUID
		versionID     uuid.UUID
		versionNumber int
	)

	switch {
	case existing == nil:
		// Brand-new file (v1).
		err = tx.QueryRow(r.Context(), `
			INSERT INTO files (folder_id, name, status)
			VALUES ($1, $2, 'ACTIVE')
			RETURNING id
		`, folderID, cleanName).Scan(&fileID)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "failed to insert file record")
			return
		}
		versionNumber = 1
		err = tx.QueryRow(r.Context(), `
			INSERT INTO file_versions (file_id, version_number, sha256_hash, size_bytes, archive_path, uploaded_by)
			VALUES ($1, $2, $3, $4, $5, $6)
			RETURNING id
		`, fileID, versionNumber, sha256Hex, sizeBytes, archiveFullPath, claims.UserID).Scan(&versionID)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "failed to insert file version")
			return
		}
		_, err = tx.Exec(r.Context(), `
			UPDATE files SET current_version_id = $1, updated_at = NOW() WHERE id = $2
		`, versionID, fileID)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "failed to link current version")
			return
		}

	case conflictMode == "new_version":
		// Increment version_number (v2, v3...) keeping full version history on S3.
		fileID = existing.ID
		if err := tx.QueryRow(r.Context(), `
			SELECT COALESCE(MAX(version_number), 0) + 1
			FROM file_versions
			WHERE file_id = $1
		`, fileID).Scan(&versionNumber); err != nil {
			writeError(w, http.StatusInternalServerError, "failed to compute next version number")
			return
		}
		err = tx.QueryRow(r.Context(), `
			INSERT INTO file_versions (file_id, version_number, sha256_hash, size_bytes, archive_path, uploaded_by)
			VALUES ($1, $2, $3, $4, $5, $6)
			RETURNING id
		`, fileID, versionNumber, sha256Hex, sizeBytes, archiveFullPath, claims.UserID).Scan(&versionID)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "failed to insert new version")
			return
		}
		_, err = tx.Exec(r.Context(), `
			UPDATE files
			SET status = 'ACTIVE', current_version_id = $1, updated_at = NOW()
			WHERE id = $2
		`, versionID, fileID)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "failed to update file pointer")
			return
		}

	case conflictMode == "overwrite":
		// Overwrite current file & replace current version record in-place (S3 blobs remain immutable).
		fileID = existing.ID
		if existing.CurrentVersionID != nil {
			versionID = *existing.CurrentVersionID
			versionNumber = existing.CurrentVersionNumber
			_, err = tx.Exec(r.Context(), `
				UPDATE file_versions
				SET sha256_hash = $1, size_bytes = $2, archive_path = $3, uploaded_by = $4, created_at = NOW()
				WHERE id = $5
			`, sha256Hex, sizeBytes, archiveFullPath, claims.UserID, versionID)
			if err != nil {
				writeError(w, http.StatusInternalServerError, "failed to overwrite current version")
				return
			}
		} else {
			versionNumber = existing.MaxVersionNumber + 1
			err = tx.QueryRow(r.Context(), `
				INSERT INTO file_versions (file_id, version_number, sha256_hash, size_bytes, archive_path, uploaded_by)
				VALUES ($1, $2, $3, $4, $5, $6)
				RETURNING id
			`, fileID, versionNumber, sha256Hex, sizeBytes, archiveFullPath, claims.UserID).Scan(&versionID)
			if err != nil {
				writeError(w, http.StatusInternalServerError, "failed to insert version on overwrite")
				return
			}
		}
		_, err = tx.Exec(r.Context(), `
			UPDATE files
			SET status = 'ACTIVE', current_version_id = $1, updated_at = NOW()
			WHERE id = $2
		`, versionID, fileID)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "failed to update overwritten file")
			return
		}
	}

	if err := tx.Commit(r.Context()); err != nil {
		writeError(w, http.StatusInternalServerError, "failed to commit upload metadata")
		return
	}

	writeJSON(w, http.StatusCreated, map[string]interface{}{
		"file": models.FileItem{
			ID:               fileID,
			FolderID:         folderID,
			Name:             cleanName,
			Status:           "ACTIVE",
			CurrentVersionID: &versionID,
			VersionNumber:    versionNumber,
			SHA256Hash:       sha256Hex,
			SizeBytes:        sizeBytes,
		},
		"conflict_mode":   conflictMode,
		"s3_deduplicated": deduplicated,
	})
}

// Download streams an active file from S1 with automatic failover to S2 -> S3.
// Admins can also pass ?version_id=<uuid> or download ARCHIVED files directly from S3.
func (h *FileHandler) Download(w http.ResponseWriter, r *http.Request) {
	claims := middleware.GetClaims(r.Context())

	fileID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid file id")
		return
	}

	var (
		folderID         uuid.UUID
		deptID           uuid.UUID
		fileName         string
		fileStatus       string
		currentVersionID *uuid.UUID
	)
	err = h.pool.QueryRow(r.Context(), `
		SELECT fi.folder_id, fo.department_id, fi.name, fi.status, fi.current_version_id
		FROM files fi
		JOIN folders fo ON fi.folder_id = fo.id
		WHERE fi.id = $1
	`, fileID).Scan(&folderID, &deptID, &fileName, &fileStatus, &currentVersionID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			writeError(w, http.StatusNotFound, "file not found")
			return
		}
		writeError(w, http.StatusInternalServerError, "failed to look up file")
		return
	}

	if !middleware.CanAccessDepartment(claims, deptID) {
		writeError(w, http.StatusForbidden, "access denied to this department")
		return
	}

	versionParam := strings.TrimSpace(r.URL.Query().Get("version_id"))
	var targetVersionID uuid.UUID
	forceArchiveOnly := false

	if versionParam != "" {
		parsedVID, parseErr := uuid.Parse(versionParam)
		if parseErr != nil {
			writeError(w, http.StatusBadRequest, "invalid version_id")
			return
		}
		// Only ADMIN can download historical/archived versions directly from Server 3.
		isCurrentActive := fileStatus == "ACTIVE" && currentVersionID != nil && *currentVersionID == parsedVID
		if !isCurrentActive && claims.Role != "ADMIN" {
			writeError(w, http.StatusForbidden, "only admins can download archived or historical versions")
			return
		}
		targetVersionID = parsedVID
		forceArchiveOnly = !isCurrentActive
	} else {
		if fileStatus != "ACTIVE" && claims.Role != "ADMIN" {
			writeError(w, http.StatusForbidden, "file is archived; only admins can download or restore archived files")
			return
		}
		if currentVersionID == nil {
			writeError(w, http.StatusNotFound, "file has no version")
			return
		}
		targetVersionID = *currentVersionID
		forceArchiveOnly = fileStatus != "ACTIVE"
	}

	var (
		archivePath string
		sizeBytes   int64
		sha256Hash  string
	)
	err = h.pool.QueryRow(r.Context(), `
		SELECT archive_path, size_bytes, TRIM(sha256_hash)
		FROM file_versions
		WHERE id = $1 AND file_id = $2
	`, targetVersionID, fileID).Scan(&archivePath, &sizeBytes, &sha256Hash)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			writeError(w, http.StatusNotFound, "file version not found")
			return
		}
		writeError(w, http.StatusInternalServerError, "failed to load version metadata")
		return
	}

	var activeRelPath string
	if !forceArchiveOnly {
		_, folderRelPath, pathErr := resolveFolderBreadcrumbs(r.Context(), h.pool, folderID)
		if pathErr == nil {
			activeRelPath = folderRelPath + "/" + fileName
		}
	}

	rc, info, servedBy, err := h.rep.OpenWithFailover(activeRelPath, archivePath, forceArchiveOnly)
	if err != nil {
		writeError(w, http.StatusBadGateway, "failed to stream file from storage nodes: "+err.Error())
		return
	}
	defer rc.Close()

	contentLength := sizeBytes
	if info != nil && info.Size() > 0 {
		contentLength = info.Size()
	}

	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", fileName))
	w.Header().Set("Content-Length", strconv.FormatInt(contentLength, 10))
	w.Header().Set("X-Served-By", servedBy)
	w.Header().Set("X-SHA256-Hash", sha256Hash)
	w.WriteHeader(http.StatusOK)

	_, _ = io.Copy(w, rc)
}

// Delete removes an active file from S1 and S2, leaves S3 untouched, and marks status='ARCHIVED'.
func (h *FileHandler) Delete(w http.ResponseWriter, r *http.Request) {
	claims := middleware.GetClaims(r.Context())

	fileID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid file id")
		return
	}

	var (
		folderID uuid.UUID
		deptID   uuid.UUID
		fileName string
		status   string
	)
	err = h.pool.QueryRow(r.Context(), `
		SELECT fi.folder_id, fo.department_id, fi.name, fi.status
		FROM files fi
		JOIN folders fo ON fi.folder_id = fo.id
		WHERE fi.id = $1
	`, fileID).Scan(&folderID, &deptID, &fileName, &status)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			writeError(w, http.StatusNotFound, "file not found")
			return
		}
		writeError(w, http.StatusInternalServerError, "failed to load file")
		return
	}

	if !middleware.CanAccessDepartment(claims, deptID) {
		writeError(w, http.StatusForbidden, "access denied to this department")
		return
	}

	_, folderRelPath, err := resolveFolderBreadcrumbs(r.Context(), h.pool, folderID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to resolve folder path")
		return
	}

	activeRelPath := folderRelPath + "/" + fileName
	if err := h.rep.DeleteActive(r.Context(), activeRelPath); err != nil {
		writeError(w, http.StatusBadGateway, "failed to remove file from active storage nodes: "+err.Error())
		return
	}

	_, err = h.pool.Exec(r.Context(), `
		UPDATE files
		SET status = 'ARCHIVED', updated_at = NOW()
		WHERE id = $1
	`, fileID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to archive file record")
		return
	}

	writeJSON(w, http.StatusOK, map[string]interface{}{
		"id":      fileID,
		"status":  "ARCHIVED",
		"message": "file removed from Server 1 & Server 2 and preserved in Server 3 immutable archive",
	})
}

// Versions lists all versions stored on Server 3 for a file. Any authenticated user with
// department access (or ADMIN) can view version history.
func (h *FileHandler) Versions(w http.ResponseWriter, r *http.Request) {
	claims := middleware.GetClaims(r.Context())

	fileID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid file id")
		return
	}

	var (
		deptID           uuid.UUID
		fileName         string
		fileStatus       string
		currentVersionID *uuid.UUID
	)
	err = h.pool.QueryRow(r.Context(), `
		SELECT fo.department_id, fi.name, fi.status, fi.current_version_id
		FROM files fi
		JOIN folders fo ON fi.folder_id = fo.id
		WHERE fi.id = $1
	`, fileID).Scan(&deptID, &fileName, &fileStatus, &currentVersionID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			writeError(w, http.StatusNotFound, "file not found")
			return
		}
		writeError(w, http.StatusInternalServerError, "failed to load file")
		return
	}

	if !middleware.CanAccessDepartment(claims, deptID) {
		writeError(w, http.StatusForbidden, "access denied to this department")
		return
	}

	rows, err := h.pool.Query(r.Context(), `
		SELECT fv.id, fv.file_id, fv.version_number, TRIM(fv.sha256_hash),
		       fv.size_bytes, fv.archive_path, fv.uploaded_by, u.email, fv.created_at
		FROM file_versions fv
		LEFT JOIN users u ON fv.uploaded_by = u.id
		WHERE fv.file_id = $1
		ORDER BY fv.version_number DESC
	`, fileID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to query file versions")
		return
	}
	defer rows.Close()

	versions := make([]models.FileVersion, 0)
	for rows.Next() {
		var v models.FileVersion
		if scanErr := rows.Scan(
			&v.ID, &v.FileID, &v.VersionNumber, &v.SHA256Hash,
			&v.SizeBytes, &v.ArchivePath, &v.UploadedBy, &v.UploaderEmail, &v.CreatedAt,
		); scanErr != nil {
			writeError(w, http.StatusInternalServerError, "failed to read file version")
			return
		}
		if currentVersionID != nil && *currentVersionID == v.ID && fileStatus == "ACTIVE" {
			v.IsCurrent = true
		}
		versions = append(versions, v)
	}

	writeJSON(w, http.StatusOK, map[string]interface{}{
		"file_id":  fileID,
		"name":     fileName,
		"status":   fileStatus,
		"versions": versions,
	})
}

// Restore (ADMIN-only) copies an archived blob from Server 3 back onto Server 1 & Server 2
// and marks the file as ACTIVE pointing to the restored version.
func (h *FileHandler) Restore(w http.ResponseWriter, r *http.Request) {
	fileID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid file id")
		return
	}
	versionID, err := uuid.Parse(chi.URLParam(r, "vid"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid version id")
		return
	}

	var (
		folderID    uuid.UUID
		fileName    string
		archivePath string
		sha256Hash  string
		verNum      int
	)
	err = h.pool.QueryRow(r.Context(), `
		SELECT fi.folder_id, fi.name, fv.archive_path, TRIM(fv.sha256_hash), fv.version_number
		FROM files fi
		JOIN file_versions fv ON fv.file_id = fi.id
		WHERE fi.id = $1 AND fv.id = $2
	`, fileID, versionID).Scan(&folderID, &fileName, &archivePath, &sha256Hash, &verNum)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			writeError(w, http.StatusNotFound, "file or version not found")
			return
		}
		writeError(w, http.StatusInternalServerError, "failed to load file version")
		return
	}

	_, folderRelPath, err := resolveFolderBreadcrumbs(r.Context(), h.pool, folderID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to resolve folder path")
		return
	}
	activeRelPath := folderRelPath + "/" + fileName

	if err := h.rep.RestoreFromArchive(r.Context(), archivePath, activeRelPath, sha256Hash); err != nil {
		writeError(w, http.StatusBadGateway, "failed to restore blob from Server 3: "+err.Error())
		return
	}

	_, err = h.pool.Exec(r.Context(), `
		UPDATE files
		SET status = 'ACTIVE', current_version_id = $1, updated_at = NOW()
		WHERE id = $2
	`, versionID, fileID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to update file state after restore")
		return
	}

	writeJSON(w, http.StatusOK, map[string]interface{}{
		"file_id":        fileID,
		"version_id":     versionID,
		"version_number": verNum,
		"status":         "ACTIVE",
		"message":        fmt.Sprintf("restored v%d from Server 3 onto Server 1 & Server 2", verNum),
	})
}
