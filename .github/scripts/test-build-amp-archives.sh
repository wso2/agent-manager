#!/usr/bin/env bash
# test-build-amp-archives.sh — checks build-amp-archives.sh without the console.
#
# Builds the current platform only; ALL_TARGETS=1 also builds and checks all
# five release targets. Runs from any directory.
set -euo pipefail

REPO_ROOT="$(git -C "$(dirname "$0")" rev-parse --show-toplevel)"
SCRIPT="$REPO_ROOT/.github/scripts/build-amp-archives.sh"
DIST_DIR="$REPO_ROOT/agent-manager-service/webconsole/dist"
VERSION=0.0.0-test
OS="$(go env GOOS)"
ARCH="$(go env GOARCH)"
# The single-target checks unpack a tarball and run amp; the Windows archive is
# cross-compiled and checked (as a zip holding amp.exe) by ALL_TARGETS=1.
if [ "$OS" = windows ]; then
	echo "Run this test on Linux or macOS; ALL_TARGETS=1 checks the Windows archive from there." >&2
	exit 1
fi

work="$(mktemp -d)"
moved=""
cleanup() {
	rm -rf "$DIST_DIR"
	if [ -n "$moved" ]; then mv "$moved" "$DIST_DIR"; fi
	rm -rf "$work"
}
# Keep a developer's real console build out of the way and put it back after.
if [ -e "$DIST_DIR" ]; then
	moved="$work/dist-backup"
	mv "$DIST_DIR" "$moved"
fi
trap cleanup EXIT

fail() { echo "FAIL: $*" >&2; exit 1; }
sha_check() {
	if command -v sha256sum >/dev/null 2>&1; then sha256sum -c --quiet "$@"; else shasum -a 256 -c --quiet "$@"; fi
}

# A stale console must not be embedded when the run skips the console build.
marker="stale-console-$$-$RANDOM"
mkdir -p "$DIST_DIR"
echo "<!doctype html><title>$marker</title>" > "$DIST_DIR/index.html"

# The release dist/ also holds the bundle and may hold an older checksums file.
out="$work/out"
mkdir -p "$out"
echo "junk" > "$out/checksums.txt"
echo "bundle" > "$out/choreolabs-agent-manager-standalone-x.tar.gz"

(cd /tmp && bash "$SCRIPT" --version "$VERSION" --single-target --skip-console --output-dir "$out")

archive="amp_v${VERSION}_${OS}_${ARCH}.tar.gz"
[ -f "$out/$archive" ] || fail "missing $archive"
[ "$(find "$out" -name 'amp_v*' | wc -l | tr -d ' ')" = 1 ] || fail "expected one archive"

contents="$(tar -tzf "$out/$archive" | LC_ALL=C sort | tr '\n' ' ')"
[ "$contents" = "LICENSE amp " ] || fail "archive holds: $contents"

mkdir "$work/x" && tar -xzf "$out/$archive" -C "$work/x"
"$work/x/amp" version 2>/dev/null | grep -q "^amp ${VERSION}," || fail "amp version: $("$work/x/amp" version 2>&1)"
if LC_ALL=C grep -qa "$marker" "$work/x/amp"; then fail "a stale console was embedded"; fi

[ "$(wc -l < "$out/checksums.txt" | tr -d ' ')" = 1 ] || fail "checksums.txt: $(cat "$out/checksums.txt")"
grep -q "  ${archive}\$" "$out/checksums.txt" || fail "checksums.txt does not list $archive"
(cd "$out" && sha_check checksums.txt) || fail "checksums do not verify"
echo "ok: single target"

if [ "${ALL_TARGETS:-}" = 1 ]; then
	all="$work/all"
	bash "$SCRIPT" --version "$VERSION" --skip-console --output-dir "$all"
	for t in linux_amd64 linux_arm64 darwin_amd64 darwin_arm64; do
		[ -f "$all/amp_v${VERSION}_${t}.tar.gz" ] || fail "missing $t"
	done
	[ -f "$all/amp_v${VERSION}_windows_amd64.zip" ] || fail "missing windows"
	unzip -l "$all/amp_v${VERSION}_windows_amd64.zip" | grep -q ' amp\.exe$' || fail "zip has no amp.exe"
	[ "$(wc -l < "$all/checksums.txt" | tr -d ' ')" = 5 ] || fail "expected 5 checksums"
	(cd "$all" && sha_check checksums.txt) || fail "checksums do not verify"
	echo "ok: all targets"
fi
