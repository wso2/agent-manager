#!/usr/bin/env bash
# promote-amp-archives.sh — carry a release's amp archives over to a promoted version.
#
# Usage: promote-amp-archives.sh <source-version> <target-version> <source-dir> <out-dir>
#
# <source-dir> holds the source release's amp_v<source>_* archives and its
# checksums.txt (gh release download). Each archive is verified, then copied to
# <out-dir> as amp_v<target>_*, with a new checksums.txt. The binaries are not
# rebuilt, so they report the source version, as the promoted images do. A source
# release from before archives were published has none: that is not an error.
set -euo pipefail

SRC="${1:?usage: promote-amp-archives.sh <source-version> <target-version> <source-dir> <out-dir>}"
DST="${2:?usage: promote-amp-archives.sh <source-version> <target-version> <source-dir> <out-dir>}"
SRC_DIR="${3:?usage: promote-amp-archives.sh <source-version> <target-version> <source-dir> <out-dir>}"
OUT_DIR="${4:?usage: promote-amp-archives.sh <source-version> <target-version> <source-dir> <out-dir>}"

sha() { if command -v sha256sum >/dev/null 2>&1; then sha256sum "$@"; else shasum -a 256 "$@"; fi; }

# The "_" after the version keeps 1.0.0-rc1 from matching 1.0.0-rc10's archives.
shopt -s nullglob
archives=("$SRC_DIR"/amp_v"${SRC}"_*)
shopt -u nullglob
if [ ${#archives[@]} -eq 0 ]; then
	# A checksums.txt that lists this version's archives means they were published
	# and are now missing; one that lists none (or no file) is a release from
	# before archives existed.
	if [ -f "$SRC_DIR/checksums.txt" ] && awk -v p="amp_v${SRC}_" '{ sub(/^\*/, "", $2) } index($2, p) == 1 { found = 1 } END { exit !found }' "$SRC_DIR/checksums.txt"; then
		echo "amp/v${SRC}'s checksums.txt lists amp archives, but none were downloaded" >&2
		exit 1
	fi
	echo "amp/v${SRC} has no amp archives; none are carried over to ${DST}" >&2
	exit 0
fi

[ -f "$SRC_DIR/checksums.txt" ] || { echo "amp/v${SRC} has amp archives but no checksums.txt" >&2; exit 1; }
for f in "${archives[@]}"; do
	name="$(basename "$f")"
	want="$(awk -v n="$name" '$2 == n || $2 == "*" n { print $1 }' "$SRC_DIR/checksums.txt")"
	[ -n "$want" ] || { echo "checksums.txt does not list $name" >&2; exit 1; }
	got="$(sha "$f" | awk '{ print $1 }')"
	[ "$got" = "$want" ] || { echo "$name does not match its checksum" >&2; exit 1; }
done
# Every archive the source release lists must have been downloaded.
while read -r _ listed; do
	listed="${listed#\*}"
	case "$listed" in
		amp_v"${SRC}"_*) [ -f "$SRC_DIR/$listed" ] || { echo "$listed is listed in checksums.txt but missing" >&2; exit 1; } ;;
	esac
done < "$SRC_DIR/checksums.txt"

mkdir -p "$OUT_DIR"
for f in "${archives[@]}"; do
	name="$(basename "$f")"
	cp "$f" "$OUT_DIR/amp_v${DST}_${name#amp_v"${SRC}"_}"
done
(cd "$OUT_DIR" && rm -f checksums.txt && sha amp_v"${DST}"_* > checksums.txt)
echo "Carried ${#archives[@]} amp archive(s) over from ${SRC} to ${DST}"
