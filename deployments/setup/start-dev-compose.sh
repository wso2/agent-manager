#!/usr/bin/env bash
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
source "$SCRIPT_DIR/env.sh"
source "$SCRIPT_DIR/../scripts/platform-oauth.sh"

# Keep the developer stack aligned with the Thunder release installed by setup.
# Export either value explicitly to use a different set of client credentials.
if [[ -z "${IDP_CLIENT_SECRET:-}" || -z "${THUNDER_CLIENT_SECRET:-}" ]]; then
    # Mirror the Thunder bootstrap: explicit Helm credentials take precedence.
    release="$(helm list --namespace amp-thunder --kube-context "$CLUSTER_CONTEXT" \
        --filter '^amp-thunder-extension$' --short)"
    if [[ -n "$release" ]]; then
        command -v jq >/dev/null || { echo "Install jq or export both Thunder client credentials." >&2; exit 1; }
        bootstrap="$(helm get values amp-thunder-extension --namespace amp-thunder \
            --kube-context "$CLUSTER_CONTEXT" --all --output json | jq -ce '.thunder.bootstrap')"
        IDP_CLIENT_SECRET="${IDP_CLIENT_SECRET:-$(jq -r '.ampApiClient.clientSecret // empty' <<< "$bootstrap")}"
        THUNDER_CLIENT_SECRET="${THUNDER_CLIENT_SECRET:-$(jq -r '.ampSystemClient.clientSecret // empty' <<< "$bootstrap")}"
    fi
    IDP_CLIENT_SECRET="${IDP_CLIENT_SECRET:-$(platform_oauth_read AMP_API_CLIENT_SECRET "$CLUSTER_CONTEXT")}"
    THUNDER_CLIENT_SECRET="${THUNDER_CLIENT_SECRET:-$(platform_oauth_read AMP_SYSTEM_CLIENT_SECRET "$CLUSTER_CONTEXT")}"
fi

# The source code scan client's secret (export AMP_SHADOW_RUNNER_CLIENT_SECRET to
# use another). It is optional: a cluster set up before the scan client existed
# has no such key, and the service then starts with scan commands off.
if [[ -z "${AMP_SHADOW_RUNNER_CLIENT_SECRET:-}" ]]; then
    status=0
    AMP_SHADOW_RUNNER_CLIENT_SECRET="$(platform_oauth_read AMP_SHADOW_SCAN_CLIENT_SECRET "$CLUSTER_CONTEXT")" || status=$?
    if [[ "$status" -ne 0 ]]; then
        echo "Could not read AMP_SHADOW_SCAN_CLIENT_SECRET from amp-platform-oauth; source code scan commands stay off." >&2
        AMP_SHADOW_RUNNER_CLIENT_SECRET=""
    fi
fi

export IDP_CLIENT_SECRET THUNDER_CLIENT_SECRET AMP_SHADOW_RUNNER_CLIENT_SECRET
compose=(docker compose -f "$SCRIPT_DIR/../docker-compose.yml")
"${compose[@]}" build agent-manager-service
# The source code scan command's image (amp-agent-discovery-scanner:dev), built from this
# checkout. A failed build does not stop the stack: scan commands would then
# name an image that is not built.
if ! "${compose[@]}" build amp-agent-discovery-scanner; then
    echo "WARNING: could not build the amp-agent-discovery-scanner:dev image; source code scan commands will name an image that is not built." >&2
fi
# Keys volumes created by the earlier root-run image are owned by root; hand them
# to the runtime user. Safe to repeat on a volume that is already migrated.
# A plain docker run mounts only the volume, so it does not clash with a running
# service over its fixed network address.
project=$("${compose[@]}" config | sed -n 's/^name: //p')
keys_volume="${project}_agent_manager_keys"
if docker volume inspect "$keys_volume" >/dev/null 2>&1; then
    image="${project}-agent-manager-service"
    docker run --rm --user root --entrypoint chown \
        -v "$keys_volume:/var/lib/agent-manager/keys" \
        "$image" -R 1000:1000 /var/lib/agent-manager/keys
fi
# --wait fails the command when a service exits or never turns healthy.
exec "${compose[@]}" up -d --build --wait "$@"
