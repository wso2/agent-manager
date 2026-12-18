#!/usr/bin/env bash
# test-release-settings.sh — checks that the release workflows also run from a fork.
#
# The release, promotion and dev-build workflows use the wso2 CodeBuild
# runners and the ghcr.io/wso2 registry upstream. A fork has neither, so each
# runner must fall back to a hosted one outside wso2, and the registry must
# come from repository variables. Runs from any directory.
set -euo pipefail

REPO_ROOT="$(git -C "$(dirname "$0")" rev-parse --show-toplevel)"
WORKFLOWS=(release.yml release-promote.yml dev-build.yml)
RUNNER="runs-on: \${{ github.repository_owner == 'wso2' && format('codebuild-wso2_agent-manager-{0}-{1}', github.run_id, github.run_attempt) || 'ubuntu-24.04' }}"
fail=0

for name in "${WORKFLOWS[@]}"; do
	f="$REPO_ROOT/.github/workflows/$name"
	# A runner given as a list (the next line names it) is the CodeBuild one.
	if grep -nE '^\s+runs-on:\s*$' "$f"; then
		echo "FAIL $name: a job names its runner as a list; use the owner-conditional runner" >&2
		fail=1
	fi
	while IFS= read -r line; do
		trimmed="${line#"${line%%[![:space:]]*}"}"
		case "$trimmed" in
		"$RUNNER" | "runs-on: ubuntu-24.04" | "runs-on: ubuntu-latest") ;;
		*)
			echo "FAIL $name: unexpected runner: $trimmed" >&2
			fail=1
			;;
		esac
	done < <(grep -E '^\s+runs-on:' "$f")
	grep -qF "REGISTRY: \${{ vars.AMP_REGISTRY || 'ghcr.io' }}" "$f" \
		|| { echo "FAIL $name: REGISTRY does not come from vars.AMP_REGISTRY" >&2; fail=1; }
	grep -qF "REGISTRY_ORG: \${{ vars.AMP_REGISTRY_ORG || 'wso2' }}" "$f" \
		|| { echo "FAIL $name: REGISTRY_ORG does not come from vars.AMP_REGISTRY_ORG" >&2; fail=1; }
	if grep -nE "ghcr\.io/wso2" "$f" | grep -vE "api-platform|^[0-9]+:\s*#"; then
		echo "FAIL $name: names ghcr.io/wso2 directly" >&2
		fail=1
	fi
	grep -q 'check-registry-org.sh' "$f" \
		|| { echo "FAIL $name: does not check that REGISTRY_ORG is lowercase" >&2; fail=1; }
done

check="$REPO_ROOT/.github/scripts/check-registry-org.sh"
bash "$check" wso2 >/dev/null || { echo "FAIL check-registry-org.sh refuses wso2" >&2; fail=1; }
bash "$check" raveensr >/dev/null || { echo "FAIL check-registry-org.sh refuses raveensr" >&2; fail=1; }
if out="$(bash "$check" RAVEENSR 2>&1)"; then
	echo "FAIL check-registry-org.sh accepts RAVEENSR" >&2
	fail=1
elif [[ "$out" != *"must be lowercase"* ]]; then
	echo "FAIL check-registry-org.sh: unexpected message: $out" >&2
	fail=1
fi

[ "$fail" = 0 ] && echo "ok: release workflows run from a fork"
exit "$fail"
