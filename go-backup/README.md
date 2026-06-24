# go-backup

PostgreSQL → Cloudflare R2 daily backup — Go edition.

- **Zero disk I/O** — streams `pg_dump` directly into R2, nothing written to disk
- **~5 MB peak RAM** — fixed ceiling regardless of database size
- **Single static binary** — copy one file to the server, no runtime, no dependencies
- **~8 MB binary** — stripped of debug info
- Automatic retention: deletes backups older than N days from R2
- Runs at midnight via cron

---

## How the pipeline works

```
pg_dump stdout (-Fc -Z1)
     │
     │  custom binary format, compression level 1 built in
     ▼
  io.Pipe
     │
     ▼
S3 multipart upload        ← 5 MB chunks, one at a time
     │
     ▼
Cloudflare R2
```

Both sides of the pipe run in concurrent goroutines — `pg_dump` is always writing while the uploader is always sending. The server never buffers more than one 5 MB part in memory, and nothing ever touches the disk.

`-Fc` (custom format) handles compression internally — no external gzip step needed. The output is a `.dump` file restorable with `pg_restore`.

---

## Requirements (build machine only)

| Tool | Why |
|------|-----|
| Go 1.22+ | To compile the binary |
| Internet access | To download Go modules (`go mod tidy`) |

### Requirements on the server

| Tool | Why |
|------|-----|
| `pg_dump` | Ships with `postgresql-client` |
| The `backup` binary | That's it — nothing else |

---

## Build

All build commands run on your **local / CI machine**, not the server.

```bash
cd go-backup

# For Linux x86-64 (most VPS, AWS EC2, DigitalOcean)
make build-linux

# For Linux ARM64 (AWS Graviton, Oracle Ampere, Raspberry Pi)
make build-linux-arm64

# For your current machine (dev / testing)
make build
```

The `Makefile` uses `-ldflags="-s -w"` to strip debug info and keep the binary small.

---

## Deploy to server

There are two ways to get the binary onto your server.

---

### Option A — Download from GitHub Releases (recommended)

No build step needed on your machine. The GitHub Action builds and publishes the binary automatically when you push a version tag.

**Run these commands directly on the server:**

```bash
# 1. Create the deployment folder
mkdir -p /opt/db-backup && cd /opt/db-backup

# 2. Download the binary and run.sh from the latest release
#    Use backup-linux-arm64 if your server is ARM
curl -L https://github.com/<you>/<repo>/releases/latest/download/backup-linux-amd64 -o backup
curl -L https://github.com/<you>/<repo>/releases/latest/download/run.sh -o run.sh

# 3. Make them executable
chmod +x backup run.sh

# 4. Verify the download (optional but recommended)
curl -L https://github.com/<you>/<repo>/releases/latest/download/checksums.txt | sha256sum -c

# 5. Create the .env file
nano .env
```

Paste and fill in your values in `.env`:

```bash
POSTGRES_HOST=localhost
POSTGRES_PORT=5432
POSTGRES_DB=mydb
POSTGRES_USER=postgres
POSTGRES_PASSWORD=yourpassword

R2_ACCOUNT_ID=your_cloudflare_account_id
R2_ACCESS_KEY_ID=your_access_key
R2_SECRET_ACCESS_KEY=your_secret_key
R2_BUCKET_NAME=your_bucket_name
R2_FOLDER=db-backups

BACKUP_RETENTION_DAYS=7
```

```bash
# 6. Lock down the .env file — it contains your credentials
chmod 600 .env

# 7. Test it once
bash run.sh

# 8. Schedule midnight cron
(crontab -l 2>/dev/null; echo "0 0 * * * cd /opt/db-backup && bash run.sh >> /opt/db-backup/backup.log 2>&1") | crontab -

# 9. Verify the cron entry
crontab -l
```

---

### Option B — Build locally and copy with scp

Use this if you prefer to build from source yourself.

```bash
# On your local machine
cd go-backup
make build-linux

# Copy to server
ssh user@server "mkdir -p /opt/db-backup"
scp backup-linux-amd64 user@server:/opt/db-backup/backup
scp run.sh             user@server:/opt/db-backup/run.sh
ssh user@server "chmod +x /opt/db-backup/backup /opt/db-backup/run.sh"

# Create and fill .env on the server
ssh user@server "nano /opt/db-backup/.env"
ssh user@server "chmod 600 /opt/db-backup/.env"

# Test
ssh user@server "cd /opt/db-backup && bash run.sh"
```

> The server only needs three files: `backup`, `run.sh`, and `.env`.

---

## Environment variables

| Variable | Required | Default | Description |
|---|---|---|---|
| `POSTGRES_HOST` | ✅ | — | DB host |
| `POSTGRES_PORT` | | `5432` | DB port |
| `POSTGRES_DB` | ✅ | — | Database name |
| `POSTGRES_USER` | ✅ | — | DB username |
| `POSTGRES_PASSWORD` | ✅ | — | DB password |
| `R2_ACCOUNT_ID` | ✅ | — | Cloudflare Account ID |
| `R2_ACCESS_KEY_ID` | ✅ | — | R2 API token key |
| `R2_SECRET_ACCESS_KEY` | ✅ | — | R2 API token secret |
| `R2_BUCKET_NAME` | ✅ | — | Target R2 bucket |
| `R2_FOLDER` | | `db-backups` | Prefix/folder inside the bucket |
| `BACKUP_RETENTION_DAYS` | | `7` | Days to keep; `0` = keep forever |

Copy `.env.example` (in the parent folder) as a starting point:

```bash
cp ../.env.example .env
```

### Getting R2 credentials

1. Cloudflare dashboard → **R2** → **Manage R2 API Tokens**
2. Create a token with **Object Read & Write** on your bucket
3. Copy the **Access Key ID**, **Secret Access Key**, and your **Account ID** from the R2 overview page

---

## Running

```bash
# Via the wrapper (recommended — loads .env automatically)
bash run.sh

# Direct, passing vars inline (CI / Docker / systemd)
POSTGRES_HOST=db POSTGRES_DB=myapp ... ./backup
```

`run.sh` looks for `.env` in the same folder first, then the parent folder — so it works whether you deploy just `go-backup/` or the whole repo.

---

## Cron job

`make cron-install` adds this to the current user's crontab:

```
0 0 * * * cd /opt/db-backup && bash run.sh >> /opt/db-backup/backup.log 2>&1
```

| Command | Action |
|---|---|
| `make cron-install` | Schedule midnight backup |
| `make cron-remove` | Remove the job |
| `make cron-show` | Print current crontab |
| `make logs` | Tail `backup.log` |

> **Tip:** If `pg_dump` is not in cron's default `PATH`, either add `PATH=...` at the top of  
> your crontab or use the full path (e.g. `/usr/bin/pg_dump`) by setting it as a var in `.env`  
> and adjusting `main.go` — or just verify with `which pg_dump` on the server.

---

## Backup file naming

```
<R2_FOLDER>/<POSTGRES_DB>_YYYYMMDD_HHMMSS.dump
```

Example: `db-backups/myapp_20260624_000001.dump`

The `.dump` extension is PostgreSQL custom format — a compressed binary file restored with `pg_restore`, not `psql`.

---

## Sample log output

```
2026/06/24 00:00:01  === backup started ===
2026/06/24 00:00:01  pg_dump  postgres@localhost:5432/myapp
2026/06/24 00:00:04  uploading → r2://my-bucket/db-backups/myapp_20260624_000001.dump
2026/06/24 00:00:09  upload complete: db-backups/myapp_20260624_000001.dump
2026/06/24 00:00:09  retention: removing backups older than 7 day(s) (prefix: db-backups/myapp_)
2026/06/24 00:00:09  no old backups to delete
2026/06/24 00:00:09  === backup finished ===
```

Exit code `0` = success. Any non-zero exit means something failed — the error is printed to stdout so cron captures it in the log.

---

## Restoring a backup

### Step 1 — Find the backup file

**Option A: Cloudflare dashboard**

Dashboard → R2 → your bucket → browse to the `R2_FOLDER` prefix.

**Option B: AWS CLI** (same credentials, just point at R2)

```bash
aws s3 ls s3://<R2_BUCKET_NAME>/<R2_FOLDER>/ \
  --endpoint-url https://<R2_ACCOUNT_ID>.r2.cloudflarestorage.com \
  --no-sign-request \
  --region auto \
  --recursive
```

Or export your credentials once and reuse:

```bash
export AWS_ACCESS_KEY_ID=<R2_ACCESS_KEY_ID>
export AWS_SECRET_ACCESS_KEY=<R2_SECRET_ACCESS_KEY>
export AWS_ENDPOINT_URL=https://<R2_ACCOUNT_ID>.r2.cloudflarestorage.com
export AWS_REGION=auto

# List all backups for a database
aws s3 ls s3://<R2_BUCKET_NAME>/db-backups/ | grep myapp_
```

---

### Step 2 — Download the file

```bash
# Replace the filename with the one you want to restore
aws s3 cp \
  s3://<R2_BUCKET_NAME>/db-backups/myapp_20260624_000001.dump \
  ./myapp_20260624_000001.dump \
  --endpoint-url https://<R2_ACCOUNT_ID>.r2.cloudflarestorage.com \
  --region auto
```

---

### Step 3 — Restore

> All restore commands use `pg_restore` — not `psql`.  
> The `.dump` file is PostgreSQL custom format (binary), not plain SQL.

#### Restore into an existing database (safest for production)

This keeps the database online and merges data — existing objects are overwritten by the dump.

```bash
pg_restore \
  -h <host> -U <user> -d myapp \
  --no-owner --role=<user> \
  myapp_20260624_000001.dump
```

#### Full restore — drop and recreate (clean slate)

Use this when you want to guarantee the database exactly matches the backup with no leftover objects.

```bash
# 1. Drop the existing database (disconnect all clients first)
psql -h <host> -U postgres -c "SELECT pg_terminate_backend(pid) FROM pg_stat_activity WHERE datname = 'myapp';"
psql -h <host> -U postgres -c "DROP DATABASE myapp;"
psql -h <host> -U postgres -c "CREATE DATABASE myapp;"

# 2. Restore
pg_restore \
  -h <host> -U postgres -d myapp \
  --no-owner \
  myapp_20260624_000001.dump
```

#### Parallel restore — fastest option for large databases

`pg_restore` can restore using multiple workers. Use `--jobs` equal to the number of CPU cores you're willing to dedicate.

```bash
pg_restore \
  -h <host> -U postgres -d myapp \
  --no-owner \
  --jobs 4 \
  myapp_20260624_000001.dump
```

> This is a major advantage of custom format over plain SQL — `psql` cannot parallelize a restore.

#### Restore a single table

```bash
pg_restore \
  -h <host> -U postgres -d myapp \
  --table=orders \
  myapp_20260624_000001.dump
```

#### Restore into a different database (e.g. staging)

```bash
# Create the target database if it doesn't exist
psql -h <host> -U postgres -c "CREATE DATABASE myapp_staging;"

# Restore
pg_restore \
  -h <host> -U postgres -d myapp_staging \
  --no-owner \
  myapp_20260624_000001.dump
```

#### Restore to a different server

```bash
pg_restore \
  -h <new-host> -p 5432 -U postgres -d myapp \
  --no-owner \
  myapp_20260624_000001.dump
```

#### Inspect the dump without restoring

```bash
# List all objects stored in the dump
pg_restore --list myapp_20260624_000001.dump
```

---

### Step 4 — Verify

```bash
# Quick sanity check — list tables and row counts
psql -h <host> -U postgres -d myapp -c "
  SELECT schemaname, tablename, n_live_tup AS approx_rows
  FROM pg_stat_user_tables
  ORDER BY n_live_tup DESC;
"
```

---

### Troubleshooting common restore errors

| Error | Cause | Fix |
|---|---|---|
| `role "xyz" does not exist` | The dump references a role missing on the target | Add `--no-owner` flag, or create the role: `CREATE ROLE xyz;` |
| `already exists` errors | Objects exist from a previous partial restore | Use the **drop and recreate** approach above |
| `permission denied` | Restoring user lacks superuser rights | Use `postgres` superuser or add `--no-owner` |
| `pg_restore: error: input file appears to be a text format dump` | File was opened with wrong tool | `.dump` files use `pg_restore`, never `psql` |

---

## File layout

```
go-backup/
├── main.go          # all logic — single file
├── go.mod           # module + direct dependencies
├── go.sum           # pinned checksums (committed to repo)
├── run.sh           # loads .env, runs ./backup
└── Makefile         # build / cron helpers
```

---

## Resource usage on the server

| Resource | Usage |
|---|---|
| Disk | **0 bytes** — pure streaming, no temp file |
| RAM | **~5 MB** fixed (one S3 part buffer) |
| CPU | Low — `gzip.BestSpeed` (level 1), single goroutine upload |
| Runtime deps | **None** — static binary |
