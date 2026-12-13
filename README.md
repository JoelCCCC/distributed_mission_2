# Distributed File Sync & Archive System

A modular 6-node distributed file synchronization and immutable archiving platform built with **Next.js**, **Go**, **PostgreSQL 16**, and **Alpine OpenSSH SFTP** containers.

## Architecture (6 Independent Nodes)

| Node | Directory | Default Port | Responsibility |
| :--- | :--- | :--- | :--- |
| **Database Server** | `database/` | `5432` | Dedicated PostgreSQL 16 metadata, RBAC, versions & sync logs |
| **Storage Server 1** | `storage-node/` | `2222` | Primary active directory tree (`/storage/<dept>/<path>`) |
| **Storage Server 2** | `storage-node/` | `2222` | Active mirror replica (`/storage/<dept>/<path>`) |
| **Storage Server 3** | `storage-node/` | `2222` | Immutable content-addressable vault (`/storage/archive/<sha256>.blob`) |
| **Central API Server** | `central-api/` | `8080` | Go REST API, JWT/RBAC, atomic `.part` replication, SHA-256 dedup & sync engine |
| **Frontend Server** | `frontend/` | `3000` | Next.js Linux-style directory explorer, version viewer & admin panel |

---

## Local Development Setup (All 6 Services on One Machine)

No root `docker-compose.yml` is required—each directory runs independently using its own compose file (matching production):

### 1. Start Dedicated PostgreSQL Server
```bash
cd database
cp .env.example .env
docker compose up -d
```

### 2. Start 3 Independent SFTP Storage Nodes (Ports 2221, 2222, 2223)
```bash
cd ../storage-node
NODE_NAME=storage_s1 SFTP_PORT=2221 DATA_DIR=./data-s1 docker compose -p storage-s1 up -d --build
NODE_NAME=storage_s2 SFTP_PORT=2222 DATA_DIR=./data-s2 docker compose -p storage-s2 up -d --build
NODE_NAME=storage_s3 SFTP_PORT=2223 DATA_DIR=./data-s3 docker compose -p storage-s3 up -d --build
```

### 3. Start Central Go API
```bash
cd ../central-api
cp .env.example .env
# Default .env.example is pre-configured for local host.docker.internal testing!
docker compose up -d --build
```
Verify health:
```bash
curl http://localhost:8080/api/health
```

### 4. Start Next.js Frontend
```bash
cd ../frontend
cp .env.example .env
docker compose up -d --build
```
Open **http://localhost:3000** and log in with the `ADMIN_EMAIL` / `ADMIN_PASSWORD` configured in `central-api/.env`.

---

## AWS EC2 Production Deployment (6 EC2 Instances)

On each Ubuntu EC2 instance, clone this repository, install Docker & Docker Compose with the bundled helper script, and start **only** that server's directory:

```bash
git clone https://github.com/JoelCCCC/distributed_mission_2.git
cd distributed_mission_2
./scripts/install-docker-ubuntu.sh
```

### 1. Database EC2 (`database/`)
```bash
cd database && cp .env.example .env
# Set a strong DB_PASSWORD
docker compose up -d
```

### 2. Storage EC2s — S1, S2, and S3 (`storage-node/`)
Run on each of the 3 storage EC2 instances:
```bash
cd storage-node && cp .env.example .env
# Set NODE_NAME (storage_s1 / storage_s2 / storage_s3), SFTP_USER, and a strong SFTP_PASS
docker compose up -d --build
```

### 3. Central API EC2 (`central-api/`)
```bash
cd central-api && cp .env.example .env
# Edit .env:
#   DATABASE_URL=postgres://syncadmin:<DB_PASSWORD>@<DB_EC2_PRIVATE_IP>:5432/filesync?sslmode=disable
#   S1_HOST=<S1_EC2_PRIVATE_IP>   S1_PORT=2222
#   S2_HOST=<S2_EC2_PRIVATE_IP>   S2_PORT=2222
#   S3_HOST=<S3_EC2_PRIVATE_IP>   S3_PORT=2222
#   CORS_ALLOWED_ORIGIN=http://<FRONTEND_EC2_PUBLIC_IP>:3000
#   JWT_SECRET=<strong-random-secret>
#   ADMIN_EMAIL=admin@yourdomain.com
#   ADMIN_PASSWORD=<strong-admin-password>
docker compose up -d --build
```

### 4. Frontend EC2 (`frontend/`)
```bash
cd frontend && cp .env.example .env
# Edit .env:
#   NEXT_PUBLIC_API_URL=http://<CENTRAL_API_EC2_PUBLIC_IP>:8080
# Note: NEXT_PUBLIC_API_URL is embedded at Next.js build time, so always include --build after changing it.
docker compose up -d --build
```

### Recommended AWS EC2 Security Group Rules

| Server | Inbound Port | Allowed Source |
| :--- | :--- | :--- |
| **Database EC2** | `5432` (TCP) | Central API Security Group only |
| **Storage S1/S2/S3 EC2** | `2222` (TCP) | Central API Security Group only |
| **Central API EC2** | `8080` (TCP) | User browsers / Load Balancer (`0.0.0.0/0` or office CIDR) |
| **Frontend EC2** | `3000` (TCP) | User browsers / Load Balancer (`0.0.0.0/0` or office CIDR) |
