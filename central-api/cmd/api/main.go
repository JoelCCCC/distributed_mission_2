package main

import (
	"context"
	"encoding/json"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"distributed_mission_2/central-api/internal/config"
	"distributed_mission_2/central-api/internal/database"
	"distributed_mission_2/central-api/internal/handlers"
	"distributed_mission_2/central-api/internal/middleware"
	"distributed_mission_2/central-api/internal/storage"
	"distributed_mission_2/central-api/internal/syncer"
	"github.com/go-chi/chi/v5"
	chimw "github.com/go-chi/chi/v5/middleware"
	"github.com/go-chi/cors"
)

func main() {
	cfg, err := config.Load()
	if err != nil {
		log.Fatalf("Config error: %v", err)
	}

	rootCtx := context.Background()
	pool, err := database.Connect(rootCtx, cfg.DatabaseURL)
	if err != nil {
		log.Fatalf("Database connection failed: %v", err)
	}
	defer pool.Close()

	if err := database.BootstrapAdmin(rootCtx, pool, cfg.AdminEmail, cfg.AdminPassword); err != nil {
		log.Fatalf("Admin bootstrap failed: %v", err)
	}

	s1 := storage.NewNodeClient(cfg.S1)
	s2 := storage.NewNodeClient(cfg.S2)
	s3 := storage.NewNodeClient(cfg.S3)
	rep := storage.NewReplicator(s1, s2, s3)
	defer rep.Close()

	syncEngine := syncer.NewEngine(pool, rep, cfg.SyncWorkers)

	authHandler := handlers.NewAuthHandler(pool, cfg.JWTSecret)
	adminHandler := handlers.NewAdminHandler(pool, rep)
	folderHandler := handlers.NewFolderHandler(pool, rep)
	fileHandler := handlers.NewFileHandler(pool, rep, cfg.MaxUploadBytes)
	syncHandler := handlers.NewSyncHandler(pool, syncEngine)

	r := chi.NewRouter()
	r.Use(chimw.RequestID)
	r.Use(chimw.RealIP)
	r.Use(chimw.Logger)
	r.Use(chimw.Recoverer)
	r.Use(cors.Handler(cors.Options{
		AllowedOrigins:   cfg.CORSAllowedOrigins,
		AllowedMethods:   []string{"GET", "POST", "PUT", "DELETE", "OPTIONS"},
		AllowedHeaders:   []string{"Accept", "Authorization", "Content-Type"},
		ExposedHeaders:   []string{"Content-Disposition", "X-Served-By", "X-SHA256-Hash"},
		AllowCredentials: true,
		MaxAge:           300,
	}))

	// Public routes
	r.Get("/api/health", func(w http.ResponseWriter, r *http.Request) {
		dbStatus := "ok"
		if pingErr := pool.Ping(r.Context()); pingErr != nil {
			dbStatus = pingErr.Error()
		}
		storageHealth := rep.HealthCheck(r.Context())
		overall := "ok"
		httpCode := http.StatusOK
		if dbStatus != "ok" || storageHealth["s1"] != "ok" || storageHealth["s2"] != "ok" || storageHealth["s3"] != "ok" {
			overall = "degraded"
			httpCode = http.StatusServiceUnavailable
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(httpCode)
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"status":   overall,
			"database": dbStatus,
			"storage":  storageHealth,
		})
	})

	r.Post("/api/auth/login", authHandler.Login)

	// Authenticated routes
	r.Group(func(r chi.Router) {
		r.Use(middleware.RequireAuth(cfg.JWTSecret))

		r.Get("/api/auth/me", authHandler.Me)

		// Folders & Files (Department-scoped for USER; global for ADMIN)
		r.Get("/api/folders", folderHandler.List)
		r.Post("/api/folders", folderHandler.Create)

		r.Get("/api/files/check", fileHandler.CheckConflict)
		r.Post("/api/files/upload", fileHandler.Upload)
		r.Get("/api/files/{id}/download", fileHandler.Download)
		r.Delete("/api/files/{id}", fileHandler.Delete)
		r.Get("/api/files/{id}/versions", fileHandler.Versions)

		// Sync job viewing (read-only for all authenticated users)
		r.Get("/api/sync", syncHandler.ListJobs)
		r.Get("/api/sync/{job_id}", syncHandler.GetJob)

		// ADMIN-only actions (Departments, Users, Version Restore, Sync Trigger)
		r.Group(func(r chi.Router) {
			r.Use(middleware.RequireAdmin)

			r.Get("/api/admin/departments", adminHandler.ListDepartments)
			r.Post("/api/admin/departments", adminHandler.CreateDepartment)
			r.Get("/api/admin/users", adminHandler.ListUsers)
			r.Post("/api/admin/users", adminHandler.CreateUser)

			r.Post("/api/files/{id}/restore/{vid}", fileHandler.Restore)
			r.Post("/api/sync", syncHandler.Trigger)
		})
	})

	srv := &http.Server{
		Addr:              ":" + cfg.Port,
		Handler:           r,
		ReadHeaderTimeout: 15 * time.Second,
	}

	go func() {
		log.Printf("Central Go API listening on :%s", cfg.Port)
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatalf("HTTP server error: %v", err)
		}
	}()

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGINT, syscall.SIGTERM)
	<-stop

	log.Printf("Shutting down Central Go API...")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	_ = srv.Shutdown(shutdownCtx)
}
