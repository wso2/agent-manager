#!/usr/bin/env bash
# test-release-version.sh — checks release-version.sh and resolve-docs-version.sh.
#
# Versions follow WSO2's product convention: X.Y.Z-mN milestones, then
# -alpha, -beta and -rc (numbered from 2 when there is more than one), then
# X.Y.Z. Runs from any directory.
set -euo pipefail

REPO_ROOT="$(git -C "$(dirname "$0")" rev-parse --show-toplevel)"
RV="$REPO_ROOT/.github/scripts/release-version.sh"
DOCS="$REPO_ROOT/.github/scripts/resolve-docs-version.sh"
fail=0

# expect <version> <expected key=value lines, space-separated>
expect() {
	local version="$1" want="$2" got kv
	if ! got="$(bash "$RV" choreo-ai-gateway "$version" 2>&1)"; then
		echo "FAIL $version: refused: $got" >&2
		fail=1
		return
	fi
	for kv in $want; do
		if ! grep -qxF "$kv" <<<"$got"; then
			echo "FAIL $version: missing $kv in:" >&2
			echo "$got" >&2
			fail=1
		fi
	done
}

refuse() {
	local version="$1" got
	if got="$(bash "$RV" choreo-ai-gateway "$version" 2>&1)"; then
		echo "FAIL $version: accepted" >&2
		fail=1
	elif [[ "$got" != *"invalid version '$version'"* ]]; then
		echo "FAIL $version: unexpected message: $got" >&2
		fail=1
	fi
}

docs() {
	local version="$1" want="$2" got
	got="$(bash "$DOCS" "$version")"
	if [ "$got" != "$want" ]; then
		echo "FAIL resolve-docs-version $version: got '$got', want '$want'" >&2
		fail=1
	fi
}

expect 2.0.0-m1 "version=2.0.0-m1 base=2.0.0 label=m number=1 prerelease=true major=2 tag=choreo-ai-gateway/v2.0.0-m1 image_tag=choreo-ai-gateway-2.0.0-m1"
expect 2.0.0-m12 "label=m number=12 prerelease=true"
expect 2.0.0-alpha "label=alpha number=1 prerelease=true tag=choreo-ai-gateway/v2.0.0-alpha branch=choreo-ai-gateway-2.0.0-alpha"
expect 2.0.0-alpha2 "label=alpha number=2 prerelease=true"
expect 2.0.0-beta "label=beta number=1 prerelease=true"
expect 2.0.0-rc "label=rc number=1 prerelease=true"
expect 2.0.0-rc3 "label=rc number=3"
expect 2.0.0-rc10 "label=rc number=10"
expect 2.0.0 "version=2.0.0 base=2.0.0 label= number= prerelease=false major=2 tag=choreo-ai-gateway/v2.0.0 major_tag=choreo-ai-gateway/v2 branch=choreo-ai-gateway-2.0.0 patch_branch=choreo-ai-gateway-patch-2.0.x image_tag=choreo-ai-gateway-2.0.0"
expect 10.4.12 "base=10.4.12 major=10 prerelease=false"

for v in 2.0.0-m 2.0.0-m0 2.0.0-m01 2.0.0-alpha1 2.0.0-alpha.1 2.0.0-alpha0 2.0.0-rc1 2.0.0-rc.2 \
	2.0.0-preview 2.0.0-dev v2.0.0 2.0 2.0.0-ALPHA ""; do
	refuse "$v"
done

# Another product at the same version gets names of its own.
expect_dist() {
	local got
	got="$(bash "$RV" choreo-agent-manager 2.0.0)"
	for kv in tag=choreo-agent-manager/v2.0.0 branch=choreo-agent-manager-2.0.0 image_tag=choreo-agent-manager-2.0.0; do
		grep -qxF "$kv" <<<"$got" || { echo "FAIL choreo-agent-manager 2.0.0: missing $kv" >&2; fail=1; }
	done
	for d in "" Choreo-AI "choreo ai" choreo/ai; do
		if bash "$RV" "$d" 2.0.0 >/dev/null 2>&1; then echo "FAIL accepted dist '$d'" >&2; fail=1; fi
	done
}
expect_dist

docs 2.0.0-m1 ""
docs 2.0.0-alpha ""
docs 2.0.0-rc2 ""
docs 1.0.0-rc3 ""
docs 0.0.0-dev-20261213 ""
docs 2.0.0 v2.0.0

# --check-tag fails when origin already has the tag. A throwaway repository
# with a local "origin" stands in for GitHub.
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT
git init -q --bare "$work/origin.git"
git init -q "$work/clone"
(
	cd "$work/clone"
	git -c user.email=t@example.com -c user.name=t commit -q --allow-empty -m init
	git remote add origin "$work/origin.git"
	git tag choreo-ai-gateway/v2.0.0-m1
	git push -q origin choreo-ai-gateway/v2.0.0-m1
)
if got="$(cd "$work/clone" && bash "$RV" --check-tag choreo-ai-gateway 2.0.0-m1 2>&1)"; then
	echo "FAIL --check-tag accepted an existing tag" >&2
	fail=1
elif [[ "$got" != *"tag choreo-ai-gateway/v2.0.0-m1 already exists on origin"* ]]; then
	echo "FAIL --check-tag: unexpected message: $got" >&2
	fail=1
fi
if ! got="$(cd "$work/clone" && bash "$RV" --check-tag choreo-ai-gateway 2.0.0-m2 2>&1)"; then
	echo "FAIL --check-tag refused a new tag: $got" >&2
	fail=1
fi

# An origin that can't be read is a failure, not a missing tag.
(cd "$work/clone" && git remote set-url origin "$work/no-such-origin.git")
if got="$(cd "$work/clone" && bash "$RV" --check-tag choreo-ai-gateway 2.0.0-m2 2>&1)"; then
	echo "FAIL --check-tag accepted an unreadable origin" >&2
	fail=1
elif [[ "$got" != *"could not list origin's tags"* ]]; then
	echo "FAIL --check-tag with an unreadable origin: unexpected message: $got" >&2
	fail=1
fi

[ "$fail" = 0 ] && echo "ok: release versions"
exit "$fail"
