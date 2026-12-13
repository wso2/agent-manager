#!/usr/bin/env bash
# test-promote-amp-archives.sh — checks promote-amp-archives.sh with fake archives.
set -euo pipefail

SCRIPT="$(cd "$(dirname "$0")" && pwd)/promote-amp-archives.sh"
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT

fail() { echo "FAIL: $*" >&2; exit 1; }
sha() { if command -v sha256sum >/dev/null 2>&1; then sha256sum "$@"; else shasum -a 256 "$@"; fi; }
sha_check() { if command -v sha256sum >/dev/null 2>&1; then sha256sum -c --quiet "$@"; else shasum -a 256 -c --quiet "$@"; fi; }

src="$work/src"
mkdir -p "$src"
names=(linux_amd64.tar.gz linux_arm64.tar.gz darwin_amd64.tar.gz darwin_arm64.tar.gz windows_amd64.zip)
for n in "${names[@]}"; do echo "binary $n" > "$src/amp_v1.0.0-rc1_$n"; done
# A release whose version only starts with the source version must be left alone.
echo "decoy" > "$src/amp_v1.0.0-rc10_linux_amd64.tar.gz"
(cd "$src" && sha amp_v1.0.0-rc1_* > checksums.txt)

out="$work/out"
bash "$SCRIPT" 1.0.0-rc1 1.0.0 "$src" "$out"
[ "$(find "$out" -name 'amp_v*' | wc -l | tr -d ' ')" = 5 ] || fail "expected 5 archives: $(ls "$out")"
for n in "${names[@]}"; do
	cmp -s "$src/amp_v1.0.0-rc1_$n" "$out/amp_v1.0.0_$n" || fail "amp_v1.0.0_$n differs from its source"
done
[ "$(wc -l < "$out/checksums.txt" | tr -d ' ')" = 5 ] || fail "expected 5 checksums"
if grep -q 'rc' "$out/checksums.txt"; then fail "checksums.txt names a source file"; fi
(cd "$out" && sha_check checksums.txt) || fail "checksums do not verify"
echo "ok: promoted"

# An archive the checksums list but the download lacks must stop the promotion.
mv "$src/amp_v1.0.0-rc1_darwin_amd64.tar.gz" "$work/held-back"
if bash "$SCRIPT" 1.0.0-rc1 1.0.0 "$src" "$work/out-missing" 2>/dev/null; then fail "an incomplete set was promoted"; fi
mv "$work/held-back" "$src/amp_v1.0.0-rc1_darwin_amd64.tar.gz"
echo "ok: incomplete set refused"

# A tampered source archive must stop the promotion.
echo "tampered" > "$src/amp_v1.0.0-rc1_linux_amd64.tar.gz"
if bash "$SCRIPT" 1.0.0-rc1 1.0.0 "$src" "$work/out2" 2>/dev/null; then fail "a tampered archive was promoted"; fi
echo "ok: tampered source refused"

# A checksums.txt that lists archives none of which were downloaded must stop it.
mkdir -p "$work/lost"
cp "$src/checksums.txt" "$work/lost/checksums.txt"
if bash "$SCRIPT" 1.0.0-rc1 1.0.0 "$work/lost" "$work/out-lost" 2>/dev/null; then fail "listed archives that are all missing were ignored"; fi
echo "ok: all listed archives missing refused"

# A checksums.txt with no amp archives in it (another tool's) is not a manifest of ours.
mkdir -p "$work/other"
printf '%s  amctl_v1.0.0_linux_amd64.tar.gz\n' 0123456789abcdef > "$work/other/checksums.txt"
bash "$SCRIPT" 1.0.0-rc1 1.0.0 "$work/other" "$work/out-other" 2>/dev/null || fail "a checksums.txt without amp archives should not fail"
echo "ok: unrelated checksums.txt"

# A source release from before archives existed: nothing to carry over.
mkdir -p "$work/empty"
bash "$SCRIPT" 1.0.0-rc1 1.0.0 "$work/empty" "$work/out3" 2>/dev/null || fail "an empty source should not fail"
if [ -n "$(find "$work/out3" -name 'amp_v*' -o -name checksums.txt 2>/dev/null)" ]; then fail "an empty source wrote files"; fi
echo "ok: empty source"
