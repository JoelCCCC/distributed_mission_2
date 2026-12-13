package handlers

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"distributed_mission_2/central-api/internal/models"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

func writeJSON(w http.ResponseWriter, status int, payload interface{}) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func writeError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]string{"error": message})
}

func decodeJSON(r *http.Request, dst interface{}) error {
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	return dec.Decode(dst)
}

// resolveFolderBreadcrumbs walks parent_id recursively from folderID up to the root
// and returns breadcrumbs ordered from root -> leaf, plus the relative POSIX path.
func resolveFolderBreadcrumbs(ctx context.Context, pool *pgxpool.Pool, folderID uuid.UUID) ([]models.Breadcrumb, string, error) {
	rows, err := pool.Query(ctx, `
		WITH RECURSIVE folder_path AS (
			SELECT id, name, parent_id, 0 AS depth
			FROM folders
			WHERE id = $1
			UNION ALL
			SELECT f.id, f.name, f.parent_id, fp.depth + 1
			FROM folders f
			JOIN folder_path fp ON f.id = fp.parent_id
		)
		SELECT id, name FROM folder_path ORDER BY depth DESC
	`, folderID)
	if err != nil {
		return nil, "", err
	}
	defer rows.Close()

	var breadcrumbs []models.Breadcrumb
	var parts []string
	for rows.Next() {
		var b models.Breadcrumb
		if scanErr := rows.Scan(&b.ID, &b.Name); scanErr != nil {
			return nil, "", scanErr
		}
		breadcrumbs = append(breadcrumbs, b)
		parts = append(parts, b.Name)
	}
	if err := rows.Err(); err != nil {
		return nil, "", err
	}
	if len(breadcrumbs) == 0 {
		return nil, "", fmt.Errorf("folder not found")
	}
	return breadcrumbs, strings.Join(parts, "/"), nil
}
