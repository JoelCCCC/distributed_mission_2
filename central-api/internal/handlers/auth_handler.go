package handlers

import (
	"errors"
	"net/http"
	"strings"

	"distributed_mission_2/central-api/internal/middleware"
	"distributed_mission_2/central-api/internal/models"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/crypto/bcrypt"
)

type AuthHandler struct {
	pool      *pgxpool.Pool
	jwtSecret string
}

func NewAuthHandler(pool *pgxpool.Pool, jwtSecret string) *AuthHandler {
	return &AuthHandler{pool: pool, jwtSecret: jwtSecret}
}

type loginRequest struct {
	Email    string `json:"email"`
	Password string `json:"password"`
}

func (h *AuthHandler) Login(w http.ResponseWriter, r *http.Request) {
	var req loginRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}

	email := strings.ToLower(strings.TrimSpace(req.Email))
	if email == "" || req.Password == "" {
		writeError(w, http.StatusBadRequest, "email and password are required")
		return
	}

	var (
		user         models.User
		passwordHash string
	)
	err := h.pool.QueryRow(r.Context(), `
		SELECT u.id, u.email, u.password_hash, u.role, u.department_id, d.name, u.created_at
		FROM users u
		LEFT JOIN departments d ON u.department_id = d.id
		WHERE u.email = $1
	`, email).Scan(
		&user.ID, &user.Email, &passwordHash, &user.Role,
		&user.DepartmentID, &user.DepartmentName, &user.CreatedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			writeError(w, http.StatusUnauthorized, "invalid email or password")
			return
		}
		writeError(w, http.StatusInternalServerError, "failed to look up user")
		return
	}

	if err := bcrypt.CompareHashAndPassword([]byte(passwordHash), []byte(req.Password)); err != nil {
		writeError(w, http.StatusUnauthorized, "invalid email or password")
		return
	}

	token, err := middleware.GenerateToken(h.jwtSecret, user.ID, user.Email, user.Role, user.DepartmentID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to generate token")
		return
	}

	writeJSON(w, http.StatusOK, map[string]interface{}{
		"token": token,
		"user":  user,
	})
}

func (h *AuthHandler) Me(w http.ResponseWriter, r *http.Request) {
	claims := middleware.GetClaims(r.Context())
	if claims == nil {
		writeError(w, http.StatusUnauthorized, "unauthorized")
		return
	}

	var user models.User
	err := h.pool.QueryRow(r.Context(), `
		SELECT u.id, u.email, u.role, u.department_id, d.name, u.created_at
		FROM users u
		LEFT JOIN departments d ON u.department_id = d.id
		WHERE u.id = $1
	`, claims.UserID).Scan(
		&user.ID, &user.Email, &user.Role,
		&user.DepartmentID, &user.DepartmentName, &user.CreatedAt,
	)
	if err != nil {
		writeError(w, http.StatusUnauthorized, "user not found")
		return
	}

	writeJSON(w, http.StatusOK, map[string]interface{}{
		"user": user,
	})
}
