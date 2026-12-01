#!/usr/bin/env bash
# build-amp-archives.sh — build the amp binary archives attached to a release.
#
# Builds the console once, then amp with the console embedded for every release
# target, and writes amp_v<version>_<os>_<arch>.tar.gz (.zip for Windows) and
# checksums.txt into the output directory. Runs from any directory.
set -euo pipefail

VERSION="dev"
OUTPUT_DIR="dist"
SINGLE_TARGET=false
SKIP_CONSOLE=false
TARGETS="linux/amd64 linux/arm64 darwin/amd64 darwin/arm64 windows/amd64"
VERSION_VAR="github.com/wso2/agent-manager/agent-manager-service/config.Version"

usage() {
	cat <<USAGE
Usage: $0 [OPTIONS]

Build amp for every release target and package it with checksums.

Options:
  --version VERSION   Version stamped into the binary and the archive names (default: dev)
  --output-dir DIR    Where the archives and checksums.txt go (default: dist)
  --single-target     Build only for this machine's GOOS/GOARCH
  --skip-console      Build without the console (a compile check)
  -h, --help          Show this help
USAGE
}

while [ $# -gt 0 ]; do
	case "$1" in
		--version) VERSION="$2"; shift 2 ;;
		--output-dir) OUTPUT_DIR="$2"; shift 2 ;;
		--single-target) SINGLE_TARGET=true; shift ;;
		--skip-console) SKIP_CONSOLE=true; shift ;;
		-h | --help) usage; exit 0 ;;
		*) echo "Unknown option: $1" >&2; usage >&2; exit 1 ;;
	esac
done

mkdir -p "$OUTPUT_DIR"
OUTPUT_DIR="$(cd "$OUTPUT_DIR" && pwd)"
REPO_ROOT="$(git -C "$(dirname "$0")" rev-parse --show-toplevel)"
SERVICE_DIR="$REPO_ROOT/agent-manager-service"

if [ "$SINGLE_TARGET" = true ]; then
	TARGETS="$(go env GOOS)/$(go env GOARCH)"
fi

# The console tag is set only for a console built in this run, so a stale
# webconsole/dist from an earlier build never ends up in a release.
tags=""
if [ "$SKIP_CONSOLE" = false ]; then
	echo "==> Building the console"
	make -C "$SERVICE_DIR" console-embed
	tags="console"
fi

echo "==> Building amp ${VERSION} (tags: ${tags:-none}) for: ${TARGETS}"
staging_root="$(mktemp -d)"
trap 'rm -rf "$staging_root"' EXIT

for target in $TARGETS; do
	os="${target%/*}"
	arch="${target#*/}"
	staging="$staging_root/${os}_${arch}"
	mkdir -p "$staging"
	bin="amp"
	[ "$os" = windows ] && bin="amp.exe"

	echo "==> ${os}/${arch}"
	(cd "$SERVICE_DIR" && CGO_ENABLED=0 GOOS="$os" GOARCH="$arch" go build \
		-trimpath \
		-tags "$tags" \
		-ldflags "-s -w -X ${VERSION_VAR}=${VERSION}" \
		-o "$staging/$bin" \
		./cmd/amp)
	cp "$REPO_ROOT/LICENSE" "$staging/LICENSE"

	base="amp_v${VERSION}_${os}_${arch}"
	rm -f "$OUTPUT_DIR/$base.tar.gz" "$OUTPUT_DIR/$base.zip"
	if [ "$os" = windows ]; then
		(cd "$staging" && zip -q "$OUTPUT_DIR/$base.zip" "$bin" LICENSE)
	else
		# No extended attributes: a macOS build would otherwise carry Apple
		# ones that GNU tar warns about on every extract.
		(cd "$staging" && COPYFILE_DISABLE=1 tar --no-xattrs -czf "$OUTPUT_DIR/$base.tar.gz" "$bin" LICENSE)
	fi
done

echo "==> Writing checksums.txt"
rm -f "$OUTPUT_DIR/checksums.txt"
(
	cd "$OUTPUT_DIR"
	if command -v sha256sum >/dev/null 2>&1; then
		sha256sum "amp_v${VERSION}"_* > checksums.txt
	else
		shasum -a 256 "amp_v${VERSION}"_* > checksums.txt
	fi
)
echo "==> Done: $(wc -l < "$OUTPUT_DIR/checksums.txt" | tr -d ' ') archive(s) and checksums.txt in $OUTPUT_DIR"
