#!/usr/bin/env bash
# release-body.sh — write the GitHub release notes for a release or a promotion.
#
# Reads the product from .github/release-product (the release commit's, written
# by stamp-product.sh) and lists what is in <dist-dir>: the images, the
# product's Compose bundle with the commands to run it, its Helm chart with
# the command to install it (when the release tree has one), and the acp
# archives.
# A release cut before products existed has no .github/release-product and is
# described as ai-gateway.
#
# Usage: release-body.sh <version> <tag> <image-tag> <registry/org> <repo-owner> <dist-dir>   (run from the repo root)
set -euo pipefail

USAGE="usage: release-body.sh <version> <tag> <image-tag> <registry/org> <repo-owner> <dist-dir>"
VERSION="${1:?$USAGE}"
TAG="${2:?$USAGE}"
IMAGE_TAG="${3:?$USAGE}"
PREFIX="${4:?$USAGE}"
REPO_OWNER="${5:?$USAGE}"
DIST_DIR="${6:?$USAGE}"
SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"

PRODUCT="$(cat .github/release-product 2>/dev/null || echo ai-gateway)"
info="$(bash "$SCRIPT_DIR/product-info.sh" "$PRODUCT")"
TITLE="$(sed -n 's/^title=//p' <<<"$info")"
DIST="$(sed -n 's/^dist=//p' <<<"$info")"
OPTIONAL="$(sed -n 's/^optional=//p' <<<"$info")"
NAME="${DIST}-${VERSION}"
DOWNLOAD="https://github.com/${REPO_OWNER}/agent-manager/releases/download/${TAG}"

echo "## ${TITLE} ${VERSION}"
echo ""
echo "### Docker images"
jq -r '.images[].name' .github/release-config.json | while read -r name; do
    echo "- \`${PREFIX}/agent-manager/${name}:${IMAGE_TAG}\`"
done

echo ""
echo "### Run it with Docker Compose"
echo "\`${NAME}.tar.gz\` is the Docker Compose bundle, pinned to the images above:"
echo '```bash'
echo "curl -fsSLO ${DOWNLOAD}/${NAME}.tar.gz"
echo "tar xzf ${NAME}.tar.gz && cd ${NAME}"
echo "cp .env.example .env && docker compose up -d --wait"
echo '```'
if [ -f "${DIST_DIR}/${NAME}.zip" ]; then
    echo "On Windows, in PowerShell, use the \`.zip\` copy:"
    echo '```powershell'
    echo "Invoke-WebRequest -Uri ${DOWNLOAD}/${NAME}.zip -OutFile ${NAME}.zip"
    echo "Expand-Archive ${NAME}.zip -DestinationPath . ; Set-Location ${NAME}"
    echo "Copy-Item .env.example .env ; docker compose up -d --wait"
    echo '```'
fi
if [ -n "$OPTIONAL" ]; then
    echo "To switch on more modules, set \`COMPOSE_PROFILES\` in \`.env\` (one or more of: \`${OPTIONAL//,/\`, \`}\`) before \`docker compose up\`."
fi

if [ -d deployments/helm/acp ]; then
    echo ""
    echo "### Install it with Helm"
    echo "The \`${DIST}\` chart, version \`${VERSION}\`, runs the images above on Kubernetes (one replica, on SQLite):"
    echo '```bash'
    echo "helm install acp oci://${PREFIX}/agent-manager/helm-charts/${DIST} --version ${VERSION} -n acp --create-namespace"
    echo "kubectl -n acp get secret acp-admin -o jsonpath='{.data.password}' | base64 -d; echo"
    echo "kubectl -n acp port-forward svc/acp 8080:8080"
    echo '```'
    echo "Then sign in at http://localhost:8080 as \`admin\` with that password."
    if [ -n "$OPTIONAL" ]; then
        echo "More modules (\`${OPTIONAL//,/\`, \`}\`) switch on with \`modules.<name>.enabled=true\`; \`helm show readme oci://${PREFIX}/agent-manager/helm-charts/${DIST} --version ${VERSION}\` describes them and every other setting."
    fi
fi

if [ -d deployments/helm/gateway ] || [ -d deployments/compose/gateway-standalone ]; then
    echo ""
    echo "### Run your own gateway"
    echo "Add the gateway in the console to get its registration token."
    if [ -d deployments/helm/gateway ]; then
        echo "On Kubernetes, put the token in a Secret and install the same \`${DIST}\` chart in gateway mode:"
        echo '```bash'
        echo "kubectl create namespace gateways"
        echo "kubectl -n gateways create secret generic edge-token --from-literal=token=<token>"
        echo "helm install edge oci://${PREFIX}/agent-manager/helm-charts/${DIST} --version ${VERSION} -n gateways \\"
        echo "  --set mode=gateway \\"
        echo "  --set gateway.controlPlane.url=https://<internal host>:9243 \\"
        echo "  --set gateway.controlPlane.token.existingSecret=edge-token \\"
        echo "  --set gateway.acp.jwksUrl=<public URL>/auth/external/jwks.json \\"
        echo "  --set gateway.listener.host=<gateway host>"
        echo '```'
    fi
    if [ -d deployments/compose/gateway-standalone ]; then
        echo "With Docker, from the Compose bundle above:"
        echo '```bash'
        echo "cd ${NAME}/gateway-standalone && cp .env.example .env"
        echo "# set GATEWAY_CONTROLPLANE_URL, GATEWAY_TOKEN, GATEWAY_AMP_JWKS_URL and GATEWAY_HOST in .env"
        echo "docker compose up -d --wait"
        echo '```'
    fi
fi

if ls "${DIST_DIR}"/acp_v"${VERSION}"_* >/dev/null 2>&1; then
    echo ""
    echo "### Binaries"
    echo "\`acp\` with the console embedded. The Linux archives are what you build your own \`acp\` image from (\`image/\` in the bundle):"
    echo ""
    for t in linux_amd64.tar.gz linux_arm64.tar.gz darwin_amd64.tar.gz darwin_arm64.tar.gz windows_amd64.zip; do
        echo "- \`acp_v${VERSION}_${t}\`"
    done
    echo ""
    echo "Verify a download with \`sha256sum -c --ignore-missing checksums.txt\` (on macOS, \`shasum -a 256 -c --ignore-missing checksums.txt\`)."
fi
