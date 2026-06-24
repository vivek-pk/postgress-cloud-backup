#!/usr/bin/env bash
# Load .env (if present) and run the backup binary.
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"

# Look for .env in this folder, then parent
for f in "$SCRIPT_DIR/.env" "$SCRIPT_DIR/../.env"; do
    if [[ -f "$f" ]]; then
        set -a
        # shellcheck source=/dev/null
        source "$f"
        set +a
        break
    fi
done

exec "$SCRIPT_DIR/backup"
