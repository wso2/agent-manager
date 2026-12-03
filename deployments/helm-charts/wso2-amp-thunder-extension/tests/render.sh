#!/usr/bin/env bash
set -euo pipefail

CHART_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
rendered="$(mktemp)"
trap 'rm -f "$rendered"' EXIT

helm template test "$CHART_DIR" "$@" >"$rendered"

python3 - "$rendered" <<'PY'
import sys
import yaml

with open(sys.argv[1], encoding="utf-8") as stream:
    documents = list(yaml.safe_load_all(stream))

bootstrap = next(
    doc for doc in documents
    if isinstance(doc, dict)
    and doc.get("kind") == "ConfigMap"
    and doc.get("metadata", {}).get("name") == "amp-thunder-bootstrap"
)
data = bootstrap["data"]

amp = yaml.safe_load(data["60-amp-resource-server.yaml"])
assert amp["identifier"] == "urn:wso2:amp", amp["identifier"]

servers = list(yaml.safe_load_all(data["60-mcp-resource-servers.yaml"]))
assert all(isinstance(server, dict) for server in servers)
by_id = {server["id"]: server for server in servers}
main = by_id["amp-agent-manager-mcp-resource-srv"]
observer = by_id["amp-observer-mcp-resource-server"]
assert main["identifier"] == "http://api.amp.localhost:8080/mcp"
assert observer["identifier"] == "http://traces.amp.localhost:11080/mcp"
assert "amp-agent-manager-dev-mcp-resource-server" not in by_id

setup_job = next(
    doc for doc in documents
    if isinstance(doc, dict)
    and doc.get("kind") == "Job"
    and doc.get("metadata", {}).get("name", "").endswith("-thunder-setup")
)
container = setup_job["spec"]["template"]["spec"]["containers"][0]
secret_refs = {env["name"]: env.get("valueFrom", {}).get("secretKeyRef") for env in container["env"]}
for filename, key in {
    "50-amp-api-client.yaml": "AMP_API_CLIENT_SECRET",
    "54-workload-publisher-app.yaml": "WORKLOAD_PUBLISHER_SECRET",
    "55-observer-resource-reader-app.yaml": "OBSERVER_RESOURCE_READER_SECRET",
    "56-amp-publisher-client.yaml": "AMP_PUBLISHER_CLIENT_SECRET",
    "57-amp-system-client.yaml": "AMP_SYSTEM_CLIENT_SECRET",
    "72-am-observer-client.yaml": "AM_OBSERVER_CLIENT_SECRET",
    "74-amp-shadow-scan-client.yaml": "AMP_SHADOW_SCAN_CLIENT_SECRET",
}.items():
    config = yaml.safe_load(data[filename])["inboundAuthConfig"][0]["config"]
    assert config["clientSecret"] == "{{ ." + key + " }}"
    assert secret_refs[key]["name"] == "amp-platform-oauth"
    assert secret_refs[key]["key"] == key

# The scan client holds the publish scope only, through a role of its own.
scan_client = yaml.safe_load(data["74-amp-shadow-scan-client.yaml"])
scan_config = scan_client["inboundAuthConfig"][0]["config"]
assert scan_config["clientId"] == "amp-shadow-scan-client", scan_config["clientId"]
assert scan_config["scopes"] == ["amp:shadow-agent:publish"], scan_config["scopes"]
assert scan_config["grantTypes"] == ["client_credentials"], scan_config["grantTypes"]
assert scan_config["token"]["accessToken"]["clientConfig"]["attributes"] == ["ouId", "ouHandle"]
scan_role = yaml.safe_load(data["75-amp-role-shadow-scan-client.yaml"])
assert scan_role["permissions"] == [
    {"resourceServerId": "amp-resource-server", "permissions": ["amp:shadow-agent:publish"]},
], scan_role["permissions"]
assert scan_role["assignments"] == [{"id": "amp-shadow-scan-client", "type": "app"}], scan_role["assignments"]
for filename, text in data.items():
    if filename.startswith(("74-", "75-")):
        continue
    for doc in yaml.safe_load_all(text):
        if isinstance(doc, dict):
            for assignment in doc.get("assignments") or []:
                assert assignment.get("id") != "amp-shadow-scan-client", filename
mounts = container["volumeMounts"]
assert any(mount.get("subPath") == "74-amp-shadow-scan-client.yaml" for mount in mounts)
assert any(mount.get("subPath") == "75-amp-role-shadow-scan-client.yaml" for mount in mounts)
assert any(mount.get("subPath") == "60-mcp-resource-servers.yaml" for mount in mounts)

main_permissions = {
    f"{resource['handle']}:{action['handle']}"
    for resource in main["resources"]
    for action in resource.get("actions", [])
}
# Must match rbac.MainMCPScopes(): Thunder only grants an MCP token the
# permissions this resource server defines.
assert main_permissions == {
    "project:create", "project:read",
    "environment:read",
    "agent:create", "agent:read", "agent:build", "agent:env-non-production",
    "agent:suspend", "agent:token-manage", "agent:update",
    "llm-provider:read", "llm-provider:update",
    "mcp-server:read",
}, sorted(main_permissions)
observer_permissions = {
    action["handle"]
    for resource in observer["resources"]
    for action in resource.get("actions", [])
}
assert observer_permissions == {"trace-read", "log-read", "build-log-read", "metric-read"}

for filename in (
    "61-amp-role-admin.yaml",
    "62-amp-role-developer.yaml",
    "63-amp-role-ai-lead.yaml",
    "64-amp-role-platform-engineer.yaml",
):
    role = yaml.safe_load(data[filename])
    ids = {entry["resourceServerId"] for entry in role["permissions"]}
    assert all(isinstance(i, str) for i in ids), ids
    assert "amp-resource-server" in ids
    assert "amp-agent-manager-mcp-resource-srv" in ids
    assert "amp-observer-mcp-resource-server" in ids

# Thunder's PostgreSQL schema declares RESOURCE_SERVER.ID VARCHAR(36). SQLite
# ignores the length, so a longer id only fails on PostgreSQL installs.
THUNDER_RESOURCE_SERVER_ID_MAX = 36
for server in [amp, *servers]:
    assert len(server["id"]) <= THUNDER_RESOURCE_SERVER_ID_MAX, server["id"]

print("Thunder MCP resource-server render checks passed")
PY
