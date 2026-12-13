package models

import (
	"time"

	"github.com/google/uuid"
)

type Department struct {
	ID           uuid.UUID  `json:"id"`
	Name         string     `json:"name"`
	RootFolderID *uuid.UUID `json:"root_folder_id,omitempty"`
	CreatedAt    time.Time  `json:"created_at"`
}

type User struct {
	ID             uuid.UUID  `json:"id"`
	Email          string     `json:"email"`
	Role           string     `json:"role"`
	DepartmentID   *uuid.UUID `json:"department_id"`
	DepartmentName *string    `json:"department_name,omitempty"`
	CreatedAt      time.Time  `json:"created_at"`
}

type Breadcrumb struct {
	ID   uuid.UUID `json:"id"`
	Name string    `json:"name"`
}

type Folder struct {
	ID           uuid.UUID  `json:"id"`
	Name         string     `json:"name"`
	ParentID     *uuid.UUID `json:"parent_id"`
	DepartmentID uuid.UUID  `json:"department_id"`
	CreatedBy    *uuid.UUID `json:"created_by"`
	CreatedAt    time.Time  `json:"created_at"`
}

type FileItem struct {
	ID               uuid.UUID  `json:"id"`
	FolderID         uuid.UUID  `json:"folder_id"`
	Name             string     `json:"name"`
	Status           string     `json:"status"`
	CurrentVersionID *uuid.UUID `json:"current_version_id"`
	VersionNumber    int        `json:"version_number"`
	VersionCount     int        `json:"version_count"`
	SHA256Hash       string     `json:"sha256_hash"`
	SizeBytes        int64      `json:"size_bytes"`
	CreatedAt        time.Time  `json:"created_at"`
	UpdatedAt        time.Time  `json:"updated_at"`
}

type FileVersion struct {
	ID            uuid.UUID  `json:"id"`
	FileID        uuid.UUID  `json:"file_id"`
	VersionNumber int        `json:"version_number"`
	SHA256Hash    string     `json:"sha256_hash"`
	SizeBytes     int64      `json:"size_bytes"`
	ArchivePath   string     `json:"archive_path"`
	UploadedBy    *uuid.UUID `json:"uploaded_by"`
	UploaderEmail *string    `json:"uploader_email,omitempty"`
	IsCurrent     bool       `json:"is_current"`
	CreatedAt     time.Time  `json:"created_at"`
}

type ConflictFileInfo struct {
	ID                   uuid.UUID `json:"id"`
	Name                 string    `json:"name"`
	Status               string    `json:"status"`
	CurrentVersionNumber int       `json:"current_version_number"`
	NextVersionNumber    int       `json:"next_version_number"`
	SizeBytes            int64     `json:"size_bytes"`
	UpdatedAt            time.Time `json:"updated_at"`
}

type ConflictCheckResponse struct {
	Exists bool              `json:"exists"`
	File   *ConflictFileInfo `json:"file,omitempty"`
}

type FolderListingResponse struct {
	CurrentFolder *Folder      `json:"current_folder"`
	Breadcrumbs   []Breadcrumb `json:"breadcrumbs"`
	Folders       []Folder     `json:"folders"`
	Files         []FileItem   `json:"files"`
}

type SyncJob struct {
	ID            uuid.UUID  `json:"id"`
	TriggeredBy   *uuid.UUID `json:"triggered_by"`
	TriggeredUser *string    `json:"triggered_by_email,omitempty"`
	Status        string     `json:"status"`
	FilesChecked  int        `json:"files_checked"`
	FilesRepaired int        `json:"files_repaired"`
	ErrorLog      *string    `json:"error_log"`
	StartedAt     time.Time  `json:"started_at"`
	FinishedAt    *time.Time `json:"finished_at"`
}
