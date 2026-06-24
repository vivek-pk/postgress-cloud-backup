#!/usr/bin/env bash
# run.sh — load .env (if present) then execute the backup script.
# This is the entry point for both manual runs and the cron job.

set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
ENV_FILE="$SCRIPT_DIR/.env"
BACKUP_SCRIPT="$SCRIPT_DIR/backup.py"

# Load .env if it exists
if [[ -f "$ENV_FILE" ]]; then
    set -a                       # auto-export every variable
    # shellcheck source=/dev/null
    source "$ENV_FILE"
    set +a
fi

# Activate virtualenv if present
VENV="$SCRIPT_DIR/.venv"
if [[ -d "$VENV" ]]; then
    # shellcheck source=/dev/null
    source "$VENV/bin/activate"
fi

exec python3 "$BACKUP_SCRIPT"
