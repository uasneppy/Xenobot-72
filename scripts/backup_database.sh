#!/bin/bash
# Pre-migration database backup script
# Usage: ./scripts/backup_database.sh

set -eo pipefail
# The dumps hold the whole database: create them readable by their owner alone.
umask 077

# decode VALUE NAME stores the percent-decoded VALUE in the variable NAME.
decode() {
    local escaped=${1//\\/\\\\}
    printf -v "$2" '%b' "${escaped//\%/\\x}"
}

# split_address sets CONNECTION to DATABASE_URL without its password, and PASSWORD to the
# decoded password, so the password never appears in the process list. It refuses an address
# it cannot split.
split_address() {
    CONNECTION=$DATABASE_URL
    PASSWORD=""
    if [[ ! $DATABASE_URL =~ ^(postgres|postgresql)://(.*)$ ]]; then
        if [[ $DATABASE_URL == *password* || $DATABASE_URL == *://*@* ]]; then
            return 1
        fi
        return 0
    fi
    local scheme=${BASH_REMATCH[1]} rest=${BASH_REMATCH[2]}
    local authority=${rest%%[/?]*}
    local tail=${rest:${#authority}}
    local userinfo="" hosts=$authority user
    if [[ $authority == *@* ]]; then
        userinfo=${authority%@*}
        hosts=${authority##*@}
    fi
    user=${userinfo%%:*}
    user=${user//@/%40}
    if [[ $userinfo == *:* ]]; then
        decode "${userinfo#*:}" PASSWORD
    fi

    local path=${tail%%\?*} query="" kept="" param key
    local -a params=()
    if [[ $tail == *\?* ]]; then
        IFS='&' read -ra params <<< "${tail#*\?}"
    fi
    for param in "${params[@]}"; do
        decode "${param%%=*}" key
        if [[ $key == password && $param == *=* ]]; then
            decode "${param#*=}" PASSWORD
        else
            kept+="${kept:+&}$param"
        fi
    done
    query=${kept:+?$kept}

    # An '@' left over means a password holding '/' or '?' that is not percent-encoded.
    if [[ $hosts$path$query == *@* ]]; then
        return 1
    fi
    CONNECTION="$scheme://${user:+$user@}$hosts$path$query"
}

echo "💾 Database Backup for Migration Safety"
echo "========================================"

# Check if DATABASE_URL is set
if [ -z "$DATABASE_URL" ]; then
    echo "❌ ERROR: DATABASE_URL environment variable not set"
    exit 1
fi

if ! split_address; then
    echo "❌ ERROR: cannot take the password out of DATABASE_URL."
    echo "   Use the postgres://user:password@host/database form and percent-encode special characters in the password (@ is %40, / is %2F, ? is %3F)."
    exit 1
fi
if [ -n "$PASSWORD" ]; then
    export PGPASSWORD="$PASSWORD"
fi

# Generate backup filename with timestamp
BACKUP_DIR="./backups"
mkdir -p "$BACKUP_DIR"
chmod 700 "$BACKUP_DIR"
# Dumps an earlier run left readable by others.
chmod 600 "$BACKUP_DIR"/*.sql.gz 2>/dev/null || true
TIMESTAMP=$(date +"%Y%m%d_%H%M%S")
BACKUP_FILE="$BACKUP_DIR/pre_migration_${TIMESTAMP}.sql.gz"

echo "📦 Creating backup..."
echo "   Destination: $BACKUP_FILE"

# Create compressed backup with pipe failure detection
if ! pg_dump "$CONNECTION" | gzip > "$BACKUP_FILE"; then
    echo "❌ ERROR: pg_dump failed"
    rm -f "$BACKUP_FILE"
    exit 1
fi

# Verify backup was created
if [ ! -f "$BACKUP_FILE" ]; then
    echo "❌ ERROR: Backup file was not created"
    exit 1
fi

# Verify backup integrity
echo "🔍 Verifying backup integrity..."
if ! gzip -t "$BACKUP_FILE" 2>/dev/null; then
    echo "❌ ERROR: Backup file is corrupted"
    rm -f "$BACKUP_FILE"
    exit 1
fi

# Get backup size
BACKUP_SIZE=$(du -h "$BACKUP_FILE" | cut -f1)

echo "✅ Backup created successfully!"
echo "   Size: $BACKUP_SIZE"
echo ""
echo "📋 To restore this backup if needed:"
# Print the variable's name, never its value: the address holds the database password.
echo "   gunzip -c $BACKUP_FILE | psql \"\$DATABASE_URL\""
echo ""
echo "⚠️  Keep this backup safe until migration is verified in production"
