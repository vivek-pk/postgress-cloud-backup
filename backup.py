#!/usr/bin/env python3
"""
PostgreSQL → Cloudflare R2 backup script.

Usage:
    python3 backup.py

All config is read from environment variables (or a .env file via run.sh).
"""

import logging
import os
import subprocess
import sys
from datetime import datetime, timedelta, timezone
from pathlib import Path

import boto3
from botocore.exceptions import BotoCoreError, ClientError

# ---------------------------------------------------------------------------
# Logging
# ---------------------------------------------------------------------------
logging.basicConfig(
    level=logging.INFO,
    format="%(asctime)s  %(levelname)-8s  %(message)s",
    datefmt="%Y-%m-%d %H:%M:%S",
    handlers=[logging.StreamHandler(sys.stdout)],
)
log = logging.getLogger(__name__)


# ---------------------------------------------------------------------------
# Config
# ---------------------------------------------------------------------------
def require(key: str) -> str:
    val = os.environ.get(key, "").strip()
    if not val:
        log.error("Missing required environment variable: %s", key)
        sys.exit(1)
    return val


def optional(key: str, default: str = "") -> str:
    return os.environ.get(key, default).strip()


# ---------------------------------------------------------------------------
# Backup
# ---------------------------------------------------------------------------
def dump_database(pg_host, pg_port, pg_db, pg_user, pg_password, dest: Path) -> None:
    """Run pg_dump in custom format (-Fc) and write output to dest."""
    log.info("Connecting to %s:%s/%s as %s", pg_host, pg_port, pg_db, pg_user)

    env = os.environ.copy()
    env["PGPASSWORD"] = pg_password

    cmd = [
        "pg_dump",
        "-h",
        pg_host,
        "-p",
        pg_port,
        "-U",
        pg_user,
        "-d",
        pg_db,
        "--no-password",
        "-Fc",  # custom binary format (supports selective + parallel restore)
        "-Z1",  # compression level 1 — fastest, least CPU
    ]

    log.info("Running pg_dump ...")
    result = subprocess.run(cmd, env=env, capture_output=True)

    if result.returncode != 0:
        log.error("pg_dump failed:\n%s", result.stderr.decode())
        sys.exit(1)

    # -Fc output is already compressed binary — write directly, no gzip wrapper
    dest.write_bytes(result.stdout)

    size_mb = dest.stat().st_size / (1024 * 1024)
    log.info("Dump written: %s  (%.2f MB)", dest.name, size_mb)


# ---------------------------------------------------------------------------
# Upload
# ---------------------------------------------------------------------------
def build_r2_client(account_id, access_key, secret_key):
    return boto3.client(
        "s3",
        endpoint_url=f"https://{account_id}.r2.cloudflarestorage.com",
        aws_access_key_id=access_key,
        aws_secret_access_key=secret_key,
        region_name="auto",
    )


def upload_to_r2(client, local_path: Path, bucket: str, r2_key: str) -> None:
    log.info("Uploading to R2: %s/%s", bucket, r2_key)
    try:
        client.upload_file(str(local_path), bucket, r2_key)
    except (BotoCoreError, ClientError) as exc:
        log.error("Upload failed: %s", exc)
        sys.exit(1)
    log.info("Upload complete.")


# ---------------------------------------------------------------------------
# Retention cleanup
# ---------------------------------------------------------------------------
def delete_old_backups(client, bucket: str, prefix: str, retention_days: int) -> None:
    if retention_days <= 0:
        return

    cutoff = datetime.now(timezone.utc) - timedelta(days=retention_days)
    log.info(
        "Checking for backups older than %d day(s) under prefix '%s'",
        retention_days,
        prefix,
    )

    try:
        paginator = client.get_paginator("list_objects_v2")
        to_delete = []

        for page in paginator.paginate(Bucket=bucket, Prefix=prefix):
            for obj in page.get("Contents", []):
                if obj["LastModified"] < cutoff:
                    to_delete.append({"Key": obj["Key"]})

        if to_delete:
            client.delete_objects(Bucket=bucket, Delete={"Objects": to_delete})
            log.info("Deleted %d old backup(s).", len(to_delete))
        else:
            log.info("No old backups to delete.")

    except (BotoCoreError, ClientError) as exc:
        # Non-fatal: log and continue
        log.warning("Retention cleanup failed: %s", exc)


# ---------------------------------------------------------------------------
# Main
# ---------------------------------------------------------------------------
def main() -> None:
    # PostgreSQL
    pg_host = require("POSTGRES_HOST")
    pg_port = optional("POSTGRES_PORT", "5432")
    pg_db = require("POSTGRES_DB")
    pg_user = require("POSTGRES_USER")
    pg_password = require("POSTGRES_PASSWORD")

    # Cloudflare R2
    r2_account_id = require("R2_ACCOUNT_ID")
    r2_access_key = require("R2_ACCESS_KEY_ID")
    r2_secret_key = require("R2_SECRET_ACCESS_KEY")
    r2_bucket = require("R2_BUCKET_NAME")
    r2_folder = optional("R2_FOLDER", "db-backups")

    # Retention (0 = keep forever)
    retention_days = int(optional("BACKUP_RETENTION_DAYS", "7"))

    # Build filenames
    timestamp = datetime.utcnow().strftime("%Y%m%d_%H%M%S")
    filename = f"{pg_db}_{timestamp}.dump"
    tmp_path = Path("/tmp") / filename
    r2_key = f"{r2_folder.strip('/')}/{filename}"

    log.info("=== DB Backup started ===")

    try:
        dump_database(pg_host, pg_port, pg_db, pg_user, pg_password, tmp_path)

        client = build_r2_client(r2_account_id, r2_access_key, r2_secret_key)
        upload_to_r2(client, tmp_path, r2_bucket, r2_key)

        delete_old_backups(
            client, r2_bucket, f"{r2_folder.strip('/')}/{pg_db}_", retention_days
        )

    finally:
        if tmp_path.exists():
            tmp_path.unlink()
            log.info("Temp file removed.")

    log.info("=== DB Backup finished ===")


if __name__ == "__main__":
    main()
