package handlers

import (
	"errors"
	"net/http"
	"strings"

	"distributed_mission_2/central-api/internal/middleware"
	"distributed_mission_2/central-api/internal/models"
	"distributed_mission_2/central-api/internal/storage"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

type FolderHandler struct {
	pool *pgxpool.Pool
	rep  *storage.Replicator
}

func NewFolderHandler(pool *pgxpool.Pool, rep *storage.Replicator) *FolderHandler {
	return &FolderHandler{pool: pool, rep: rep}
}

func (h *FolderHandler) List(w http.ResponseWriter, r *http.Request) {
	claims := middleware.GetClaims(r.Context())
	parentParam := strings.TrimSpace(r.URL.Query().Get("parent_id"))
	includeArchived := strings.EqualFold(r.URL.Query().Get("include_archived"), "true")

	// Root listing when parent_id is omitted.
	if parentParam == "" {
		if claims.Role == "ADMIN" {
			rows, err := h.pool.Query(r.Context(), `
				SELECT id, name, parent_id, department_id, created_by, created_at
				FROM folders
				WHERE parent_id IS NULL
				ORDER BY name ASC
			`)
			if err != nil {
				writeError(w, http.StatusInternalServerError, "failed to load root folders")
				return
			}
			defer rows.Close()

			folders := make([]models.Folder, 0)
			for rows.Next() {
				var f models.Folder
				if scanErr := rows.Scan(&f.ID, &f.Name, &f.ParentID, &f.DepartmentID, &f.CreatedBy, &f.CreatedAt); scanErr != nil {
					writeError(w, http.StatusInternalServerError, "failed to scan folder")
					return
				}
				folders = append(folders, f)
			}

			writeJSON(w, http.StatusOK, models.FolderListingResponse{
				CurrentFolder: nil,
				Breadcrumbs:   []models.Breadcrumb{},
				Folders:       folders,
				Files:         []models.FileItem{},
			})
			return
		}

		// Regular USER: automatically resolve their department's root folder.
		if claims.DepartmentID == nil {
			writeJSON(w, http.StatusOK, models.FolderListingResponse{
				CurrentFolder: nil,
				Breadcrumbs:   []models.Breadcrumb{},
				Folders:       []models.Folder{},
				Files:         []models.FileItem{},
			})
			return
		}

		var rootID uuid.UUID
		err := h.pool.QueryRow(r.Context(), `
			SELECT id FROM folders
			WHERE department_id = $1 AND parent_id IS NULL
			LIMIT 1
		`, *claims.DepartmentID).Scan(&rootID)
		if err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				writeJSON(w, http.StatusOK, models.FolderListingResponse{
					CurrentFolder: nil,
					Breadcrumbs:   []models.Breadcrumb{},
					Folders:       []models.Folder{},
					Files:         []models.FileItem{},
				})
				return
			}
			writeError(w, http.StatusInternalServerError, "failed to resolve department root")
			return
		}
		parentParam = rootID.String()
	}

	parentID, err := uuid.Parse(parentParam)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid parent_id")
		return
	}

	var currentFolder models.Folder
	err = h.pool.QueryRow(r.Context(), `
		SELECT id, name, parent_id, department_id, created_by, created_at
		FROM folders
		WHERE id = $1
	`, parentID).Scan(
		&currentFolder.ID, &currentFolder.Name, &currentFolder.ParentID,
		&currentFolder.DepartmentID, &currentFolder.CreatedBy, &currentFolder.CreatedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			writeError(w, http.StatusNotFound, "folder not found")
			return
		}
		writeError(w, http.StatusInternalServerError, "failed to load folder")
		return
	}

	if !middleware.CanAccessDepartment(claims, currentFolder.DepartmentID) {
		writeError(w, http.StatusForbidden, "access denied to this department folder")
		return
	}

	breadcrumbs, _, err := resolveFolderBreadcrumbs(r.Context(), h.pool, parentID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to resolve breadcrumbs")
		return
	}

	// Query child folders.
	folderRows, err := h.pool.Query(r.Context(), `
		SELECT id, name, parent_id, department_id, created_by, created_at
		FROM folders
		WHERE parent_id = $1
		ORDER BY name ASC
	`, parentID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to list subfolders")
		return
	}
	defer folderRows.Close()

	folders := make([]models.Folder, 0)
	for folderRows.Next() {
		var f models.Folder
		if scanErr := folderRows.Scan(&f.ID, &f.Name, &f.ParentID, &f.DepartmentID, &f.CreatedBy, &f.CreatedAt); scanErr != nil {
			writeError(w, http.StatusInternalServerError, "failed to scan subfolder")
			return
		}
		folders = append(folders, f)
	}

	// Query files inside this folder (ACTIVE only unless include_archived=true).
	fileQuery := `
		SELECT fi.id, fi.folder_id, fi.name, fi.status, fi.current_version_id,
		       COALESCE(fv.version_number, 0),
		       (SELECT COUNT(*) FROM file_versions v2 WHERE v2.file_id = fi.id) AS version_count,
		       COALESCE(TRIM(fv.sha256_hash), ''),
		       COALESCE(fv.size_bytes, 0),
		       fi.created_at, fi.updated_at
		FROM files fi
		LEFT JOIN file_versions fv ON fi.current_version_id = fv.id
		WHERE fi.folder_id = $1
	`
	if !includeArchived {
		fileQuery += ` AND fi.status = 'ACTIVE'`
	}
	fileQuery += ` ORDER BY fi.status ASC, fi.name ASC`

	fileRows, err := h.pool.Query(r.Context(), fileQuery, parentID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to list files")
		return
	}
	defer fileRows.Close()

	files := make([]models.FileItem, 0)
	for fileRows.Next() {
		var fi models.FileItem
		if scanErr := fileRows.Scan(
			&fi.ID, &fi.FolderID, &fi.Name, &fi.Status, &fi.CurrentVersionID,
			&fi.VersionNumber, &fi.VersionCount, &fi.SHA256Hash, &fi.SizeBytes,
			&fi.CreatedAt, &fi.UpdatedAt,
		); scanErr != nil {
			writeError(w, http.StatusInternalServerError, "failed to scan file")
			return
		}
		files = append(files, fi)
	}

	writeJSON(w, http.StatusOK, models.FolderListingResponse{
		CurrentFolder: &currentFolder,
		Breadcrumbs:   breadcrumbs,
		Folders:       folders,
		Files:         files,
	})
}

type createFolderRequest struct {
	Name     string `json:"name"`
	ParentID string `json:"parent_id"`
}

func (h *FolderHandler) Create(w http.ResponseWriter, r *http.Request) {
	claims := middleware.GetClaims(r.Context())

	var req createFolderRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}

	cleanName, err := storage.CleanName(req.Name)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid folder name: "+err.Error())
		return
	}

	parentID, err := uuid.Parse(strings.TrimSpace(req.ParentID))
	if err != nil {
		writeError(w, http.StatusBadRequest, "valid parent_id is required (create root folders via departments)")
		return
	}

	var parentDeptID uuid.UUID
	err = h.pool.QueryRow(r.Context(), `
		SELECT department_id FROM folders WHERE id = $1
	`, parentID).Scan(&parentDeptID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			writeError(w, http.StatusNotFound, "parent folder not found")
			return
		}
		writeError(w, http.StatusInternalServerError, "failed to look up parent folder")
		return
	}

	if !middleware.CanAccessDepartment(claims, parentDeptID) {
		writeError(w, http.StatusForbidden, "access denied to this department")
		return
	}

	_, parentRelPath, err := resolveFolderBreadcrumbs(r.Context(), h.pool, parentID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to resolve folder path")
		return
	}
	newRelPath := parentRelPath + "/" + cleanName

	tx, err := h.pool.Begin(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to start transaction")
		return
	}
	defer tx.Rollback(r.Context())

	var folder models.Folder
	err = tx.QueryRow(r.Context(), `
		INSERT INTO folders (name, parent_id, department_id, created_by)
		VALUES ($1, $2, $3, $4)
		RETURNING id, name, parent_id, department_id, created_by, created_at
	`, cleanName, parentID, parentDeptID, claims.UserID).Scan(
		&folder.ID, &folder.Name, &folder.ParentID,
		&folder.DepartmentID, &folder.CreatedBy, &folder.CreatedAt,
	)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			writeError(w, http.StatusConflict, "a folder with this name already exists here")
			return
		}
		writeError(w, http.StatusInternalServerError, "failed to create folder")
		return
	}

	if err := h.rep.MkdirActive(r.Context(), newRelPath); err != nil {
		writeError(w, http.StatusBadGateway, "failed to create folder on storage nodes: "+err.Error())
		return
	}

	if err := tx.Commit(r.Context()); err != nil {
		writeError(w, http.StatusInternalServerError, "failed to commit folder creation")
		return
	}

	writeJSON(w, http.StatusCreated, map[string]interface{}{"folder": folder})
}
