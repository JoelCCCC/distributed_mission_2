package handlers

import (
	"errors"
	"net/http"
	"strings"

	"distributed_mission_2/central-api/internal/middleware"
	"distributed_mission_2/central-api/internal/models"
	"distributed_mission_2/central-api/internal/storage"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/crypto/bcrypt"
)

type AdminHandler struct {
	pool *pgxpool.Pool
	rep  *storage.Replicator
}

func NewAdminHandler(pool *pgxpool.Pool, rep *storage.Replicator) *AdminHandler {
	return &AdminHandler{pool: pool, rep: rep}
}

type createDepartmentRequest struct {
	Name string `json:"name"`
}

func (h *AdminHandler) ListDepartments(w http.ResponseWriter, r *http.Request) {
	rows, err := h.pool.Query(r.Context(), `
		SELECT d.id, d.name, f.id AS root_folder_id, d.created_at
		FROM departments d
		LEFT JOIN folders f ON f.department_id = d.id AND f.parent_id IS NULL
		ORDER BY d.name ASC
	`)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to query departments")
		return
	}
	defer rows.Close()

	depts := make([]models.Department, 0)
	for rows.Next() {
		var d models.Department
		if scanErr := rows.Scan(&d.ID, &d.Name, &d.RootFolderID, &d.CreatedAt); scanErr != nil {
			writeError(w, http.StatusInternalServerError, "failed to read department")
			return
		}
		depts = append(depts, d)
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{"departments": depts})
}

func (h *AdminHandler) CreateDepartment(w http.ResponseWriter, r *http.Request) {
	claims := middleware.GetClaims(r.Context())

	var req createDepartmentRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}

	cleanName, err := storage.CleanName(req.Name)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid department name: "+err.Error())
		return
	}
	// Normalize department folder slug to avoid whitespace ambiguity on SFTP paths.
	cleanName = strings.ReplaceAll(cleanName, " ", "_")

	tx, err := h.pool.Begin(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to start transaction")
		return
	}
	defer tx.Rollback(r.Context())

	var dept models.Department
	err = tx.QueryRow(r.Context(), `
		INSERT INTO departments (name)
		VALUES ($1)
		RETURNING id, name, created_at
	`, cleanName).Scan(&dept.ID, &dept.Name, &dept.CreatedAt)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			writeError(w, http.StatusConflict, "department already exists")
			return
		}
		writeError(w, http.StatusInternalServerError, "failed to create department")
		return
	}

	var rootFolderID uuid.UUID
	err = tx.QueryRow(r.Context(), `
		INSERT INTO folders (name, parent_id, department_id, created_by)
		VALUES ($1, NULL, $2, $3)
		RETURNING id
	`, dept.Name, dept.ID, claims.UserID).Scan(&rootFolderID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to create department root folder")
		return
	}
	dept.RootFolderID = &rootFolderID

	// Provision physical directory on Server 1 and Server 2 before committing.
	if err := h.rep.MkdirActive(r.Context(), dept.Name); err != nil {
		writeError(w, http.StatusBadGateway, "failed to provision department folder on storage nodes: "+err.Error())
		return
	}

	if err := tx.Commit(r.Context()); err != nil {
		writeError(w, http.StatusInternalServerError, "failed to commit department creation")
		return
	}

	writeJSON(w, http.StatusCreated, map[string]interface{}{"department": dept})
}

type createUserRequest struct {
	Email        string  `json:"email"`
	Password     string  `json:"password"`
	Role         string  `json:"role"`
	DepartmentID *string `json:"department_id"`
}

func (h *AdminHandler) ListUsers(w http.ResponseWriter, r *http.Request) {
	rows, err := h.pool.Query(r.Context(), `
		SELECT u.id, u.email, u.role, u.department_id, d.name, u.created_at
		FROM users u
		LEFT JOIN departments d ON u.department_id = d.id
		ORDER BY u.created_at DESC
	`)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to list users")
		return
	}
	defer rows.Close()

	users := make([]models.User, 0)
	for rows.Next() {
		var u models.User
		if scanErr := rows.Scan(&u.ID, &u.Email, &u.Role, &u.DepartmentID, &u.DepartmentName, &u.CreatedAt); scanErr != nil {
			writeError(w, http.StatusInternalServerError, "failed to read user")
			return
		}
		users = append(users, u)
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{"users": users})
}

func (h *AdminHandler) CreateUser(w http.ResponseWriter, r *http.Request) {
	var req createUserRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}

	email := strings.ToLower(strings.TrimSpace(req.Email))
	if email == "" || !strings.Contains(email, "@") {
		writeError(w, http.StatusBadRequest, "valid email is required")
		return
	}
	if len(req.Password) < 6 {
		writeError(w, http.StatusBadRequest, "password must be at least 6 characters")
		return
	}

	role := strings.ToUpper(strings.TrimSpace(req.Role))
	if role == "" {
		role = "USER"
	}
	if role != "ADMIN" && role != "USER" {
		writeError(w, http.StatusBadRequest, "role must be ADMIN or USER")
		return
	}

	var deptUUID *uuid.UUID
	if req.DepartmentID != nil && strings.TrimSpace(*req.DepartmentID) != "" {
		parsed, err := uuid.Parse(strings.TrimSpace(*req.DepartmentID))
		if err != nil {
			writeError(w, http.StatusBadRequest, "invalid department_id")
			return
		}
		deptUUID = &parsed
	}
	if role == "USER" && deptUUID == nil {
		writeError(w, http.StatusBadRequest, "department_id is required for USER role")
		return
	}

	hash, err := bcrypt.GenerateFromPassword([]byte(req.Password), bcrypt.DefaultCost)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to hash password")
		return
	}

	var u models.User
	err = h.pool.QueryRow(r.Context(), `
		INSERT INTO users (email, password_hash, role, department_id)
		VALUES ($1, $2, $3, $4)
		RETURNING id, email, role, department_id, created_at
	`, email, string(hash), role, deptUUID).Scan(&u.ID, &u.Email, &u.Role, &u.DepartmentID, &u.CreatedAt)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) {
			if pgErr.Code == "23505" {
				writeError(w, http.StatusConflict, "user with this email already exists")
				return
			}
			if pgErr.Code == "23503" {
				writeError(w, http.StatusBadRequest, "specified department does not exist")
				return
			}
		}
		writeError(w, http.StatusInternalServerError, "failed to create user")
		return
	}

	if u.DepartmentID != nil {
		var deptName string
		if err := h.pool.QueryRow(r.Context(), `SELECT name FROM departments WHERE id = $1`, *u.DepartmentID).Scan(&deptName); err == nil {
			u.DepartmentName = &deptName
		}
	}

	writeJSON(w, http.StatusCreated, map[string]interface{}{"user": u})
}
