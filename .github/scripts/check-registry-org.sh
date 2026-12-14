#!/usr/bin/env bash
# check-registry-org.sh — refuse a registry namespace that image references can't use.
#
# REGISTRY_ORG comes from the AMP_REGISTRY_ORG repository variable (wso2 when
# unset). Image references must be lowercase, and a fork's owner often is not
# (RAVEENSR), so this fails early instead of after the images are built.
#
# Usage: check-registry-org.sh <registry-org>
set -euo pipefail

ORG="${1:?usage: check-registry-org.sh <registry-org>}"
if [[ ! "$ORG" =~ ^[a-z0-9]+([._-][a-z0-9]+)*$ ]]; then
	echo "registry org '$ORG' must be lowercase letters, digits, '.', '_' or '-'; set the AMP_REGISTRY_ORG repository variable (for example: ${ORG,,})" >&2
	exit 1
fi
echo "Publishing under ${ORG}"
