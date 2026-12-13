# Full-Stack Blueprint: Distributed File Sync & Archive System

## 1. System Architecture & Server Topology
This system consists of **5 independent nodes/services** organized inside a single monorepo so each server can pull the same repository and spin up only its required service via its own `docker-compose.yml`.

```text
                       ┌─────────────────────────┐
                       │     Frontend Server     │
                       │   (Next.js Web UI)      │
                       └────────────┬────────────┘
                                    │ REST API (HTTP/JSON + Multipart)
                                    ▼
                       ┌─────────────────────────┐
                       │   Central API Server    │
                       │  (Go + PostgreSQL DB)   │
                       └────────────┬────────────┘
                                    │ SSH / SFTP (Port 2222)
          ┌─────────────────────────┼─────────────────────────┐
          ▼                         ▼                         ▼
┌───────────────────┐     ┌───────────────────┐     ┌───────────────────┐
│  Storage Server 1 │     │  Storage Server 2 │     │  Storage Server 3 │
│ (Primary Active)  │     │ (Replica Active)  │     │ (Immutable Vault) │
│   /storage/...    │     │   /storage/...    │     │ /archive/<hash>   │
└───────────────────┘     └───────────────────┘     └───────────────────┘
```

### Role Breakdown
1. **`frontend/` (Next.js App Router + Tailwind CSS):** Lightweight Linux-style directory explorer, file uploader, version history viewer, and Sync trigger dashboard.
2. **`central-api/` (Go + PostgreSQL):** The orchestrator and source of truth. Manages RBAC permissions, virtual filesystem metadata, SHA-256 hashing, atomic SFTP replication, and concurrent sync workers. *(Note: Postgres can run inside `central-api/docker-compose.yml` or on its own dedicated `database/docker-compose.yml`).*
3. **`storage-node/` (OpenSSH / SFTP Containers):** Modular Dockerized SFTP storage servers for **Server 1 (Primary)**, **Server 2 (Secondary)**, and **Server 3 (Archive)** so you can deploy them identically across separate machines or test all 3 locally.

---

## 2. Monorepo Structure (Modular Docker Setup)

Organize your GitHub repository so each server only needs to `cd` into its directory and run `docker compose up -d`:

```text
file-sync-platform/
├── README.md
├── .gitignore
│
├── frontend/                       # [Deploy on Web Server]
│   ├── docker-compose.yml
│   ├── Dockerfile
│   ├── .env.example
│   ├── package.json
│   └── src/
│       ├── app/
│       │   ├── login/page.tsx
│       │   ├── dashboard/page.tsx  # Main Linux-style file explorer
│       │   └── admin/page.tsx      # Department & User management
│       ├── components/
│       │   ├── FileTree.tsx        # Breadcrumbs + folder/file table
│       │   ├── UploadModal.tsx     # Drag & drop upload with progress
│       │   ├── VersionDrawer.tsx   # View/restore Server 3 versions
│       │   └── SyncStatusBar.tsx   # Trigger & monitor POST /api/sync
│       └── lib/
│           └── api.ts              # Fetch wrapper attaching JWT
│
├── central-api/                    # [Deploy on Central Service Server]
│   ├── docker-compose.yml          # Runs Go API + PostgreSQL DB
│   ├── Dockerfile
│   ├── .env.example
│   ├── go.mod
│   ├── go.sum
│   ├── cmd/api/main.go
│   └── internal/
│       ├── config/config.go
│       ├── database/
│       │   ├── db.go
│       │   └── migrations/001_init.sql
│       ├── models/models.go
│       ├── storage/
│       │   ├── sftp_client.go      # Connection pool & atomic .part uploads
│       │   └── replicator.go       # Parallel writes/deletes across S1, S2, S3
│       ├── syncer/engine.go        # Worker pool for reconciliation
│       ├── middleware/auth.go      # JWT & Department RBAC checks
│       └── handlers/
│           ├── auth_handler.go
│           ├── folder_handler.go
│           ├── file_handler.go
│           └── sync_handler.go
│
└── storage-node/                   # [Deploy on Server 1, Server 2, and Server 3]
    ├── docker-compose.yml          # Runs lightweight Alpine SFTP server
    ├── .env.example                # Configures SSH user/keys & volume mount
    └── data/                       # Git-ignored local mount for persistent files
```

---

## 3. Modular Docker Compose Configurations

### A. `storage-node/docker-compose.yml` (For Servers 1, 2, and 3)
Uses `atmoz/sftp` (a lightweight Alpine Linux OpenSSH container) so you don't have to manually configure host OS SSH users or permissions on every machine.

```yaml
services:
  sftp-storage:
    image: atmoz/sftp:alpine
    container_name: ${NODE_NAME:-storage_node}
    restart: unless-stopped
    ports:
      - "${SFTP_PORT:-2222}:22"
    volumes:
      - ./data:/home/${SFTP_USER:-syncuser}/storage
    # Format: user:pass:uid:gid:dir (or mount SSH public keys into /home/user/.ssh/keys)
    command: ${SFTP_USER:-syncuser}:${SFTP_PASS:-changeme}:1001:1001:storage
```
* **On Server 1 & Server 2:** Go writes folders/files inside `/storage/<department>/<path>`.
* **On Server 3:** Go writes flat immutable blobs inside `/storage/archive/<sha256_hash>.blob`.

---

### B. `central-api/docker-compose.yml` (Central Go API + PostgreSQL)
*(Tip: If you want PostgreSQL on a 5th separate machine, simply split the `postgres` service into a `database/docker-compose.yml` file and point `DATABASE_URL` to that server's IP).*

```yaml
services:
  postgres:
    image: postgres:16-alpine
    container_name: central_postgres
    restart: unless-stopped
    environment:
      POSTGRES_USER: ${DB_USER:-syncadmin}
      POSTGRES_PASSWORD: ${DB_PASSWORD:-supersecret}
      POSTGRES_DB: ${DB_NAME:-filesync}
    ports:
      - "5432:5432"
    volumes:
      - pg_data:/var/lib/postgresql/data
      - ./internal/database/migrations:/docker-entrypoint-initdb.d
    healthcheck:
      test: ["CMD-SHELL", "pg_isready -U ${DB_USER:-syncadmin} -d ${DB_NAME:-filesync}"]
      interval: 5s
      timeout: 5s
      retries: 5

  central-api:
    build:
      context: .
      dockerfile: Dockerfile
    container_name: central_go_api
    restart: unless-stopped
    depends_on:
      postgres:
        condition: service_healthy
    ports:
      - "${API_PORT:-8080}:8080"
    environment:
      PORT: 8080
      DATABASE_URL: postgres://${DB_USER:-syncadmin}:${DB_PASSWORD:-supersecret}@postgres:5432/${DB_NAME:-filesync}?sslmode=disable
      JWT_SECRET: ${JWT_SECRET:-change-this-jwt-secret}
      CORS_ALLOWED_ORIGIN: ${FRONTEND_URL:-http://localhost:3000}
      # Storage Node 1 (Primary)
      S1_HOST: ${S1_HOST}
      S1_PORT: ${S1_PORT:-2222}
      S1_USER: ${S1_USER:-syncuser}
      S1_PASS: ${S1_PASS:-changeme}
      # Storage Node 2 (Secondary Replica)
      S2_HOST: ${S2_HOST}
      S2_PORT: ${S2_PORT:-2222}
      S2_USER: ${S2_USER:-syncuser}
      S2_PASS: ${S2_PASS:-changeme}
      # Storage Node 3 (Immutable Archive)
      S3_HOST: ${S3_HOST}
      S3_PORT: ${S3_PORT:-2222}
      S3_USER: ${S3_USER:-syncuser}
      S3_PASS: ${S3_PASS:-changeme}

volumes:
  pg_data:
```

#### `central-api/Dockerfile`
```dockerfile
FROM golang:1.23-alpine AS builder
WORKDIR /app
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -o /central-api ./cmd/api

FROM alpine:3.20
RUN apk --no-cache add ca-certificates
WORKDIR /root/
COPY --from=builder /central-api .
EXPOSE 8080
CMD ["./central-api"]
```

---

### C. `frontend/docker-compose.yml` (Next.js Web UI)

```yaml
services:
  frontend:
    build:
      context: .
      dockerfile: Dockerfile
      args:
        NEXT_PUBLIC_API_URL: ${NEXT_PUBLIC_API_URL:-http://localhost:8080}
    container_name: filesync_frontend
    restart: unless-stopped
    ports:
      - "${FRONTEND_PORT:-3000}:3000"
    environment:
      NEXT_PUBLIC_API_URL: ${NEXT_PUBLIC_API_URL:-http://localhost:8080}
```

#### `frontend/Dockerfile`
*(Requires `output: 'standalone'` in `next.config.mjs` for ultra-lightweight Docker images).*
```dockerfile
FROM node:20-alpine AS builder
WORKDIR /app
COPY package*.json ./
RUN npm ci
COPY . .
ARG NEXT_PUBLIC_API_URL
ENV NEXT_PUBLIC_API_URL=$NEXT_PUBLIC_API_URL
RUN npm run build

FROM node:20-alpine AS runner
WORKDIR /app
ENV NODE_ENV=production
COPY --from=builder /app/.next/standalone ./
COPY --from=builder /app/.next/static ./.next/static
COPY --from=builder /app/public ./public
EXPOSE 3000
CMD ["node", "server.js"]
```

---

## 4. Core Rsync-Inspired Engine Rules

1. **Content-Addressable Archiving & Deduplication (SHA-256):**
   - Stream incoming uploads through `crypto/sha256` (`io.TeeReader`) to calculate the hash and byte size without loading entire files into RAM.
   - Store files on **Server 3** as `/storage/archive/<sha256_hash>.blob`. If `file_versions` in PostgreSQL already has that `sha256_hash`, skip transferring bytes to Server 3 and link the new version record to the existing blob.
2. **Atomic Transfers (Temp-File + Rename):**
   - Always upload via SFTP to `<target_path>.part` first.
   - Once all bytes are written cleanly, call SFTP `Rename("<target_path>.part", "<target_path>")` so partial/corrupted files never appear on Server 1 or Server 2.
3. **Upload, Delete, and Sync Lifecycle:**
   - **Upload (`POST /api/files/upload`):** Atomically writes to Server 1 and Server 2 in parallel; writes to Server 3 if the hash is new; updates Postgres (`status = 'ACTIVE'`) and adds a `file_versions` row.
   - **Delete (`DELETE /api/files/:id`):** Deletes the file on Server 1 and Server 2 via SFTP. Leaves Server 3 untouched. Marks `status = 'ARCHIVED'` in Postgres (soft delete).
   - **Sync Button (`POST /api/sync`):** Launches a Go worker pool (buffered job channel + 4–8 goroutines) to reconcile state:
     - Verifies every `ACTIVE` file in Postgres exists with the matching size on **Server 1** and **Server 2** (re-copying from healthy nodes if missing/corrupted, and deleting orphaned files on Server 1 or 2).
     - Verifies every `file_versions` record (`ACTIVE` or `ARCHIVED`) exists on **Server 3**.

---

## 5. PostgreSQL Database Schema (`001_init.sql`)

```sql
CREATE EXTENSION IF NOT EXISTS "uuid-ossp";

CREATE TABLE departments (
    id UUID PRIMARY KEY DEFAULT uuid_generate_v4(),
    name VARCHAR(100) UNIQUE NOT NULL,
    created_at TIMESTAMPTZ DEFAULT NOW()
);

CREATE TABLE users (
    id UUID PRIMARY KEY DEFAULT uuid_generate_v4(),
    email VARCHAR(255) UNIQUE NOT NULL,
    password_hash TEXT NOT NULL,
    role VARCHAR(20) NOT NULL CHECK (role IN ('ADMIN', 'USER')),
    department_id UUID REFERENCES departments(id) ON DELETE SET NULL,
    created_at TIMESTAMPTZ DEFAULT NOW()
);

CREATE TABLE folders (
    id UUID PRIMARY KEY DEFAULT uuid_generate_v4(),
    name VARCHAR(255) NOT NULL,
    parent_id UUID REFERENCES folders(id) ON DELETE CASCADE,
    department_id UUID REFERENCES departments(id) ON DELETE CASCADE,
    created_by UUID REFERENCES users(id),
    created_at TIMESTAMPTZ DEFAULT NOW(),
    UNIQUE(parent_id, name)
);

CREATE TABLE files (
    id UUID PRIMARY KEY DEFAULT uuid_generate_v4(),
    folder_id UUID NOT NULL REFERENCES folders(id) ON DELETE CASCADE,
    name VARCHAR(255) NOT NULL,
    status VARCHAR(20) NOT NULL DEFAULT 'ACTIVE' CHECK (status IN ('ACTIVE', 'ARCHIVED')),
    current_version_id UUID,
    created_at TIMESTAMPTZ DEFAULT NOW(),
    updated_at TIMESTAMPTZ DEFAULT NOW(),
    UNIQUE(folder_id, name)
);

CREATE TABLE file_versions (
    id UUID PRIMARY KEY DEFAULT uuid_generate_v4(),
    file_id UUID NOT NULL REFERENCES files(id) ON DELETE CASCADE,
    version_number INT NOT NULL,
    sha256_hash CHAR(64) NOT NULL,
    size_bytes BIGINT NOT NULL,
    archive_path TEXT NOT NULL,
    uploaded_by UUID REFERENCES users(id),
    created_at TIMESTAMPTZ DEFAULT NOW(),
    UNIQUE(file_id, version_number)
);

ALTER TABLE files
    ADD CONSTRAINT fk_current_version
    FOREIGN KEY (current_version_id) REFERENCES file_versions(id) ON DELETE SET NULL;

CREATE TABLE sync_jobs (
    id UUID PRIMARY KEY DEFAULT uuid_generate_v4(),
    triggered_by UUID REFERENCES users(id),
    status VARCHAR(20) NOT NULL CHECK (status IN ('RUNNING', 'COMPLETED', 'FAILED')),
    files_checked INT DEFAULT 0,
    files_repaired INT DEFAULT 0,
    error_log TEXT,
    started_at TIMESTAMPTZ DEFAULT NOW(),
    finished_at TIMESTAMPTZ
);
```

---

## 6. API Contract (Central Go API <-> Next.js Frontend)

| Method & Endpoint | Role | Description |
| :--- | :--- | :--- |
| `POST /api/auth/login` | Public | Validates credentials, returns JWT (`user_id`, `role`, `department_id`). |
| `POST /api/admin/departments` | `ADMIN` | Creates a new department and root folder. |
| `POST /api/admin/users` | `ADMIN` | Creates a user and assigns them to a department. |
| `GET /api/folders?parent_id=` | Auth | Lists subfolders & `ACTIVE` files scoped to user's department (`ADMIN` sees all). |
| `POST /api/folders` | Auth | Creates virtual folder in Postgres + `MkdirAll` on Server 1 & Server 2. |
| `POST /api/files/upload` | Auth | Streams multipart file $\rightarrow$ hashes $\rightarrow$ replicates to S1, S2, and S3. |
| `GET /api/files/:id/download` | Auth | Streams active file from S1 (with automatic failover to S2/S3). |
| `DELETE /api/files/:id` | Auth | Deletes file from S1 & S2; marks `ARCHIVED` in Postgres; keeps S3 intact. |
| `GET /api/files/:id/versions` | Auth | Returns all versions (`v1, v2...`) stored on Server 3. |
| `POST /api/files/:id/restore/:vid` | Auth | Copies archived blob from S3 back onto S1 & S2 as the active version. |
| `POST /api/sync` | Auth | Starts background worker-pool reconciliation across S1, S2, and S3. |
| `GET /api/sync/:job_id` | Auth | Returns sync progress (`status`, `files_checked`, `files_repaired`). |

---

## 7. Next.js Frontend Architecture (`frontend/`)

1. **Linux-Style Directory Explorer (`/dashboard`):**
   - **Top Path Bar:** Interactive Unix-style path breadcrumb (`/engineering/2026/specs/`) derived from recursive `parent_id` folder lookups.
   - **Action Toolbar:** `+ New Folder`, `Upload File`, and a prominent **`Sync All Servers`** button that triggers `POST /api/sync` and polls `GET /api/sync/:job_id` with a live progress badge.
   - **Directory Table:** Displays folders (`drwxr-xr-x` visual badge) and files (`-rw-r--r--` visual badge), file size, last modified timestamp, SHA-256 short hash, and action buttons (**Download**, **Versions**, **Delete**).
2. **Version History & Restore Drawer (`VersionDrawer.tsx`):**
   - Clicking **Versions** on any file (or viewing an "Archived / Deleted Files" toggle) opens a slide-over drawer listing every version saved on **Server 3**, allowing one-click restoration back to Servers 1 and 2.
3. **Admin Panel (`/admin`):**
   - Accessible only when JWT `role === 'ADMIN'`. Allows creating departments and assigning users to specific departments.

---

## 8. Deployment & Local Testing Workflow

### Deploying Across Separate Servers (Production)
1. **On Servers 1, 2, and 3:**
   ```bash
   git clone <your-repo-url> && cd file-sync-platform/storage-node
   cp .env.example .env   # Set NODE_NAME, SFTP_USER, SFTP_PASS
   docker compose up -d
   ```
2. **On the Central API Server:**
   ```bash
   git clone <your-repo-url> && cd file-sync-platform/central-api
   cp .env.example .env   # Set S1_HOST, S2_HOST, S3_HOST IPs and DB credentials
   docker compose up -d --build
   ```
3. **On the Frontend Server:**
   ```bash
   git clone <your-repo-url> && cd file-sync-platform/frontend
   cp .env.example .env   # Set NEXT_PUBLIC_API_URL=http://<central-api-ip>:8080
   docker compose up -d --build
   ```

### Testing Everything on One Machine (Local Dev)
You can spin up all 3 storage nodes locally by running `storage-node/docker-compose.yml` three times with different project names and ports (`2221`, `2222`, `2223`), pointing `central-api/.env` to `host.docker.internal` on those three ports.

---

## 9. Step-by-Step Build Order for Development
1. **Phase 1 (Infrastructure):** Create the folder skeleton, `storage-node/docker-compose.yml`, `central-api/docker-compose.yml`, and `001_init.sql` migration. Verify all 3 SFTP containers and Postgres boot cleanly.
2. **Phase 2 (Go SFTP & Replicator):** Implement `sftp_client.go` (connection pooling + `.part` atomic rename) and `replicator.go` (parallel S1/S2 writes + SHA-256 deduplicated S3 archive writes).
3. **Phase 3 (Go REST API & Auth):** Implement JWT login, RBAC department middleware, folder/file handlers, and the `syncer/engine.go` worker pool.
4. **Phase 4 (Next.js UI):** Scaffold Next.js with `output: 'standalone'`, build the login screen, Linux-style directory browser, upload modal, version restore drawer, and sync status bar.