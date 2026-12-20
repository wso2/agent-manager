#!/usr/bin/env bash
# release-version.sh — validate a release version and describe it for a workflow.
#
# Versions follow WSO2's product convention: X.Y.Z-m1, -m2, ... (milestones),
# then -alpha, -beta and -rc, numbered from 2 when there is more than one
# (-alpha2, -rc3), then X.Y.Z. Prints key=value lines for $GITHUB_OUTPUT:
#
#   version, base (X.Y.Z), label (m, alpha, beta, rc; empty for a release),
#   number (1 for an unnumbered alpha, beta or rc; empty for a release),
#   prerelease (true/false), major, and the product's names for it: tag
#   (<dist>/v<version>), major_tag (<dist>/v<major>), branch (<dist>-<version>),
#   patch_branch (<dist>-patch-X.Y.x) and image_tag (<dist>-<version>).
#
# <dist> is the product's dist name (acp/config/products.yaml), so each product
# has tags, branches and image tags of its own and two products can both be
# at 2.0.0.
#
# --check-tag also fails when origin already has the tag, so a re-run with the
# same version stops before it builds anything.
#
# Usage: release-version.sh [--check-tag] <dist> <version>
set -euo pipefail

CHECK_TAG=false
if [ "${1:-}" = --check-tag ]; then
	CHECK_TAG=true
	shift
fi
DIST="${1-}"
VERSION="${2-}"

if [[ ! "$DIST" =~ ^[a-z0-9]+(-[a-z0-9]+)*$ ]]; then
	echo "invalid dist '$DIST': expected a product's dist name, such as choreo-ai-gateway" >&2
	exit 1
fi

PATTERN='^([0-9]+)\.([0-9]+)\.([0-9]+)(-(m[1-9][0-9]*|(alpha|beta|rc)([2-9]|[1-9][0-9]+)?))?$'
if [[ ! "$VERSION" =~ $PATTERN ]]; then
	echo "invalid version '$VERSION': expected X.Y.Z, X.Y.Z-mN, or X.Y.Z-alpha|beta|rc with an optional number from 2 (2.0.0-alpha, 2.0.0-rc2)" >&2
	exit 1
fi

MAJOR="${BASH_REMATCH[1]}"
BASE="${BASH_REMATCH[1]}.${BASH_REMATCH[2]}.${BASH_REMATCH[3]}"
PRE="${BASH_REMATCH[5]}"
PRE_NAME="${BASH_REMATCH[6]}"
PRE_NUMBER="${BASH_REMATCH[7]}"
LABEL=""
NUMBER=""
PRERELEASE=false
if [ -n "$PRE" ]; then
	PRERELEASE=true
	if [[ "$PRE" =~ ^m([0-9]+)$ ]]; then
		LABEL=m
		NUMBER="${BASH_REMATCH[1]}"
	else
		LABEL="$PRE_NAME"
		NUMBER="${PRE_NUMBER:-1}"
	fi
fi
TAG="${DIST}/v${VERSION}"
BRANCH="${DIST}-${VERSION}"

if [ "$CHECK_TAG" = true ]; then
	# --exit-code: 0 when the tag exists, 2 when it doesn't; anything else
	# means origin could not be read, which must not pass as "no tag".
	rc=0
	git ls-remote --exit-code --tags origin "refs/tags/${TAG}" >/dev/null 2>&1 || rc=$?
	case "$rc" in
	0)
		echo "tag ${TAG} already exists on origin; delete it, the ${BRANCH} branch and the draft release before re-running" >&2
		exit 1
		;;
	2) ;;
	*)
		echo "could not list origin's tags to check ${TAG} (git ls-remote exited ${rc})" >&2
		exit 1
		;;
	esac
fi

cat <<OUT
version=${VERSION}
base=${BASE}
label=${LABEL}
number=${NUMBER}
prerelease=${PRERELEASE}
major=${MAJOR}
tag=${TAG}
major_tag=${DIST}/v${MAJOR}
branch=${BRANCH}
patch_branch=${DIST}-patch-${BASE%.*}.x
image_tag=${DIST}-${VERSION}
OUT
