# db-cloud-backup

Lightweight PostgreSQL → Cloudflare R2 daily backup script.

- Single Python file, one dependency (`boto3`)
- PostgreSQL custom format dumps (`.dump`) — compressed binary, restorable with `pg_restore`
- Automatic retention: deletes backups older than N days from R2
- Runs at midnight via cron

---

## Requirements

| Tool | Why |
|------|-----|
| Python 3.8+ | Runs the script |
| `pg_dump` | Ships with PostgreSQL client tools |
| Internet access | Uploads to Cloudflare R2 |

---

## Quick start

```bash
# 1. Clone / copy this folder onto your server
cd db-cloud-backup

# 2. Install the single Python dependency
make setup

# 3. Create your config
cp .env.example .env
nano .env          # fill in all values

# 4. Test it right now
make run

# 5. Schedule midnight runs
make cron-install
```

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

### Getting R2 credentials

1. Cloudflare dashboard → **R2** → **Manage R2 API Tokens**
2. Create a token with **Object Read & Write** on your bucket
3. Copy the **Access Key ID**, **Secret Access Key**, and your **Account ID** from the R2 overview page

---

## File layout

```
db-cloud-backup/
├── backup.py        # main script (pg_dump → gzip → R2 upload)
├── run.sh           # wrapper: loads .env, activates .venv, runs backup.py
├── Makefile         # setup / run / cron helpers
├── requirements.txt # boto3 only
├── .env.example     # config template
└── .gitignore       # keeps .env and .venv out of version control
```

---

## Backup file naming

Files are stored as:

```
<R2_FOLDER>/<POSTGRES_DB>_YYYYMMDD_HHMMSS.dump
```

Example: `db-backups/mydb_20260624_000001.dump`

The `.dump` extension is PostgreSQL custom format — a compressed binary file restored with `pg_restore`, not `psql`.

---

## Cron job

`make cron-install` adds this line to your crontab:

```
0 0 * * * cd /path/to/db-cloud-backup && bash run.sh >> /path/to/db-cloud-backup/backup.log 2>&1
```

View logs: `make logs`  
Remove job: `make cron-remove`

> **Tip:** On servers where the cron user's `PATH` may not include `pg_dump`, set the full path  
> in `.env` or confirm `pg_dump` is in `/usr/bin` or `/usr/local/bin`.

---

## Manual run (without make)

```bash
# With .env file
bash run.sh

# Passing env vars directly (useful in CI or Docker)
POSTGRES_HOST=db POSTGRES_DB=app ... python3 backup.py
```

---

## Restoring a backup

```bash
# Download from R2 (use Cloudflare dashboard or aws cli)
aws s3 cp \
  s3://<R2_BUCKET_NAME>/db-backups/mydb_20260624_000001.dump \
  ./mydb_20260624_000001.dump \
  --endpoint-url https://<R2_ACCOUNT_ID>.r2.cloudflarestorage.com \
  --region auto

# Restore into an existing database
pg_restore -h localhost -U postgres -d mydb --no-owner mydb_20260624_000001.dump

# Full restore — drop and recreate first
psql -U postgres -c "DROP DATABASE mydb; CREATE DATABASE mydb;"
pg_restore -h localhost -U postgres -d mydb --no-owner mydb_20260624_000001.dump

# Parallel restore (faster for large databases)
pg_restore -h localhost -U postgres -d mydb --no-owner --jobs 4 mydb_20260624_000001.dump

# Restore a single table
pg_restore -h localhost -U postgres -d mydb --table=users mydb_20260624_000001.dump

# Inspect without restoring
pg_restore --list mydb_20260624_000001.dump
```

> See the [Go backup README](go-backup/README.md#restoring-a-backup) for the full step-by-step restore guide including how to list and download backups from R2.
