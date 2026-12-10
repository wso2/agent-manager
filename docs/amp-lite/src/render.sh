#!/usr/bin/env bash
# Regenerates the AMP Lite diagrams (draw.io, HTML and PNG) in docs/amp-lite, and the core
# ER diagram in agent-manager-service/docs/database-er.md from the schema's 001_baseline.yaml.
# Needs python3 and Google Chrome (set CHROME to its binary on non-macOS hosts).
#
# render.sh --check needs only python3: it regenerates architecture.drawio,
# architecture.html and database-er.md into a temporary directory and fails when
# they differ from the committed files, and fails when the data model misses a
# table of the core's or a module's schema or shows one no schema has, or when
# the architecture diagram misses a Compose service or a module linked into amp
# or names a service no Compose file has. The PNGs are screenshots and are not
# compared.
set -euo pipefail

SRC="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
OUT="$(dirname "$SRC")"

REPO="$(cd "$OUT/../.." && pwd)"
SCHEMA="$REPO/agent-manager-service/db_migrations/schema/001_baseline.yaml"
ER="$REPO/agent-manager-service/docs/database-er.md"

if [ "${1:-}" = "--check" ]; then
  TMP="$(mktemp -d)"
  trap 'rm -rf "$TMP"' EXIT
  python3 "$SRC/architecture_gen.py" "$TMP" >/dev/null
  python3 "$SRC/er_gen.py" "$SCHEMA" "$TMP/database-er.md" >/dev/null
  stale=0
  for f in architecture.drawio architecture.html; do
    if ! cmp -s "$TMP/$f" "$OUT/$f"; then
      echo "docs/amp-lite/$f is not what src/architecture_gen.py writes" >&2
      stale=1
    fi
  done
  if ! cmp -s "$TMP/database-er.md" "$ER"; then
    echo "agent-manager-service/docs/database-er.md is not what src/er_gen.py writes" >&2
    stale=1
  fi
  if [ "$stale" -ne 0 ]; then
    echo "Run docs/amp-lite/src/render.sh and commit the result." >&2
  fi
  python3 "$SRC/table_check.py" "$REPO" || stale=1
  python3 "$SRC/service_check.py" "$REPO" || stale=1
  if [ "$stale" -ne 0 ]; then
    exit 1
  fi
  echo "The diagrams match their generators, the schema, the Compose services and the modules"
  exit 0
fi
CHROME="${CHROME:-/Applications/Google Chrome.app/Contents/MacOS/Google Chrome}"
PROFILE="$(mktemp -d)"
trap 'rm -rf "$PROFILE"' EXIT

shot() { # <html> <png> <width> <height> <scale>
  "$CHROME" --headless --disable-gpu --hide-scrollbars --user-data-dir="$PROFILE" \
    --force-device-scale-factor="$5" --window-size="$3,$4" \
    --screenshot="$2" "file://$1" 2>/dev/null
}

python3 "$SRC/architecture_gen.py" "$OUT"
shot "$OUT/architecture.html" "$OUT/architecture.png" 2330 1410 2

size="$(python3 "$SRC/data_model_gen.py" "$OUT/data-model.html" | head -1)"
shot "$OUT/data-model.html" "$OUT/data-model.png" "${size%x*}" "${size#*x}" 1

python3 "$SRC/er_gen.py" "$SCHEMA" "$ER" >/dev/null

echo "Wrote architecture.{drawio,html,png} and data-model.{html,png} to $OUT"
