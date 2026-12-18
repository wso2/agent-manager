#!/usr/bin/env bash
# compose-ci-settings.sh — print a Compose overlay that fixes the test
# stack's client secrets and admin password, which the e2e suites, samples
# and instrumentation jobs know, instead of generating them. The values are
# the e2e suites' defaults (test/e2e/framework/config.go); change both.
#
# Usage (from deployments/compose):
#   bash ../../.github/scripts/compose-ci-settings.sh [file|idp|oidc] > ci-settings.yml
#   COMPOSE_FILE=docker-compose.yml:ci-settings.yml docker compose up -d --wait
#
# With a sign-in mode, the overlay also sets AUTH_MODE; the environment wins
# over config.yaml. oidc is idp sign-in through .github/compose/oidc.yml's mock
# provider, with the issuer, audience and organizations to match it. LOG_ROUTE_HITS=true in the environment turns on acp-api's
# route-hit log, which the e2e job reads to report route coverage.
# PRIVATE_EVENTS=true lets acp-api deliver events to private addresses and
# reach the host as host.docker.internal, for the e2e webhook sink.
set -euo pipefail
MODE="${1:-}"
# oidc is idp sign-in through the mock OpenID Connect provider of
# .github/compose/oidc.yml; the server has no oidc sign-in mode of its own.
AUTH_MODE="$MODE"
[ "$MODE" = "oidc" ] && AUTH_MODE=idp
# The mock's organization, from .github/compose/oidc/config.json.
OIDC_OU_ID=7b0d5c2e-3f41-4e8a-9c6d-2a1b8e4f5d10
cat <<YAML
services:
  acp-init:
    environment: &ci
YAML
[ -n "$AUTH_MODE" ] && echo "      AUTH_MODE: ${AUTH_MODE}"
if [ "$MODE" = "oidc" ]; then
  echo "      IDP_PROVIDER: oidc"
  echo "      IDP_ISSUER: http://oidc.acp.localhost:\${OIDC_PORT:-8090}/acp"
  echo "      IDP_AUDIENCE: acp"
fi
cat <<YAML
      IDP_CLIENT_SECRET: acp-api-client-secret
      ACP_CONSOLE_CLIENT_SECRET: acp-console-client-secret
      THUNDER_CLIENT_SECRET: acp-system-client-secret
      ACP_ADMIN_PASSWORD: admin
YAML
# The observability credential step runs acp with acp-api's config, so it
# needs the same settings; while its profile is off, the service stays out of
# the stack.
cat <<YAML
  observability-credential:
    environment: *ci
YAML
echo "  acp-api:"
echo "    environment:"
echo "      <<: *ci"
# With an identity provider the organization is the provider's (here
# ThunderID's built-in OU, from .github/compose/thunder.yml), not file sign-in's trial one; the bundled gateway is
# registered in the default organization, so it is set to that.
[ "$MODE" = "idp" ] && echo "      DEFAULT_ORG_OU_ID: 01900000-0000-7000-8000-000000000001"
# The mock's organization is not ThunderID's, so the platform organization,
# which cross-organization routes accept, is named too.
if [ "$MODE" = "oidc" ]; then
  echo "      DEFAULT_ORG_OU_ID: ${OIDC_OU_ID}"
  echo "      PLATFORM_ADMIN_OU_ID: ${OIDC_OU_ID}"
fi
[ "${LOG_ROUTE_HITS:-false}" = "true" ] && echo '      LOG_ROUTE_HITS: "true"'
if [ "${PRIVATE_EVENTS:-false}" = "true" ]; then
  echo '      EVENTS_ALLOW_PRIVATE_DESTINATIONS: "true"'
  echo "    extra_hosts:"
  echo '      - "host.docker.internal:host-gateway"'
fi
true
