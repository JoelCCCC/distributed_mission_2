package handlers

import (
	"errors"
	"net/http"

	"distributed_mission_2/central-api/internal/middleware"
	"distributed_mission_2/central-api/internal/models"
	"distributed_mission_2/central-api/internal/syncer"
	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type SyncHandler struct {
	pool   *pgxpool.Pool
	engine *syncer.Engine
}

func NewSyncHandler(pool *pgxpool.Pool, engine *syncer.Engine) *SyncHandler {
	return &SyncHandler{pool: pool, engine: engine}
}

// Trigger (ADMIN-only) launches the concurrent worker-pool reconciliation across S1, S2, and S3.
func (h *SyncHandler) Trigger(w http.ResponseWriter, r *http.Request) {
	claims := middleware.GetClaims(r.Context())

	jobID, err := h.engine.StartJob(r.Context(), claims.UserID)
	if err != nil {
		if errors.Is(err, syncer.ErrSyncAlreadyRunning) {
			writeError(w, http.StatusConflict, err.Error())
			return
		}
		writeError(w, http.StatusInternalServerError, "failed to start sync job: "+err.Error())
		return
	}

	writeJSON(w, http.StatusAccepted, map[string]interface{}{
		"job_id": jobID,
		"status": "RUNNING",
	})
}

// GetJob returns live sync progress for a given job_id (viewable by any authenticated user).
func (h *SyncHandler) GetJob(w http.ResponseWriter, r *http.Request) {
	jobID, err := uuid.Parse(chi.URLParam(r, "job_id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid job_id")
		return
	}

	var job models.SyncJob
	err = h.pool.QueryRow(r.Context(), `
		SELECT s.id, s.triggered_by, u.email, s.status, s.files_checked, s.files_repaired,
		       s.error_log, s.started_at, s.finished_at
		FROM sync_jobs s
		LEFT JOIN users u ON s.triggered_by = u.id
		WHERE s.id = $1
	`, jobID).Scan(
		&job.ID, &job.TriggeredBy, &job.TriggeredUser, &job.Status,
		&job.FilesChecked, &job.FilesRepaired, &job.ErrorLog,
		&job.StartedAt, &job.FinishedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			writeError(w, http.StatusNotFound, "sync job not found")
			return
		}
		writeError(w, http.StatusInternalServerError, "failed to load sync job")
		return
	}

	writeJSON(w, http.StatusOK, job)
}

// ListJobs returns the latest 20 sync jobs (viewable by any authenticated user).
func (h *SyncHandler) ListJobs(w http.ResponseWriter, r *http.Request) {
	rows, err := h.pool.Query(r.Context(), `
		SELECT s.id, s.triggered_by, u.email, s.status, s.files_checked, s.files_repaired,
		       s.error_log, s.started_at, s.finished_at
		FROM sync_jobs s
		LEFT JOIN users u ON s.triggered_by = u.id
		ORDER BY s.started_at DESC
		LIMIT 20
	`)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to list sync jobs")
		return
	}
	defer rows.Close()

	jobs := make([]models.SyncJob, 0)
	for rows.Next() {
		var job models.SyncJob
		if scanErr := rows.Scan(
			&job.ID, &job.TriggeredBy, &job.TriggeredUser, &job.Status,
			&job.FilesChecked, &job.FilesRepaired, &job.ErrorLog,
			&job.StartedAt, &job.FinishedAt,
		); scanErr != nil {
			writeError(w, http.StatusInternalServerError, "failed to scan sync job")
			return
		}
		jobs = append(jobs, job)
	}

	writeJSON(w, http.StatusOK, map[string]interface{}{"jobs": jobs})
}
