#!/bin/sh
# Nightly pg_dump into /backups (mounted to ./backups), keeping BACKUP_KEEP_DAYS.
set -eu
KEEP="${BACKUP_KEEP_DAYS:-14}"
AT="${BACKUP_AT:-03:15}"
echo "backup: daily at $AT ($TZ), keeping $KEEP days"
while true; do
  now=$(date +%s)
  target=$(date -d "$(date +%F) $AT" +%s 2>/dev/null || date -D '%Y-%m-%d %H:%M' -d "$(date +%F) $AT" +%s)
  [ "$target" -le "$now" ] && target=$((target + 86400))
  sleep $((target - now))
  f="/backups/budgetting-$(date +%Y%m%d-%H%M).sql.gz"
  if pg_dump -h postgres -U "$POSTGRES_USER" -d "$POSTGRES_DB" --no-owner | gzip > "$f.tmp"; then
    mv "$f.tmp" "$f" && echo "backup: wrote $f"
  else
    rm -f "$f.tmp"; echo "backup: FAILED" >&2
  fi
  find /backups -name 'budgetting-*.sql.gz' -mtime +"$KEEP" -delete
done
