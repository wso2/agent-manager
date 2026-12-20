#!/usr/bin/env bash
# Copyright (c) 2026, Choreo Labs LLC. (https://choreolabs.com).
#
# Choreo Labs LLC licenses this file to you under the Apache License,
# Version 2.0 (the "License"); you may not use this file except
# in compliance with the License.
# You may obtain a copy of the License at
#
# http://www.apache.org/licenses/LICENSE-2.0
#
# Unless required by applicable law or agreed to in writing,
# software distributed under the License is distributed on an
# "AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY
# KIND, either express or implied.  See the License for the
# specific language governing permissions and limitations
# under the License.

# check-gateway-policy-defaults.sh — fails when the gateway policy defaults
# Docker and Helm write differ: [policy_configurations] jwtauth_v1, mcpauth_v1
# and ratelimit_v1 in deployments/compose/gateway/config.toml.tmpl, against the
# config.toml the product chart (deployments/helm/acp, in mode gateway) renders
# from its aigw.gateway.config settings. The values each side fills in from its
# settings (key set URLs, the listener host, TLS verification) are compared as
# placeholders; the optional ThunderID key manager must appear on both sides
# when it is set, and on neither otherwise.
#
# Needs helm and Python 3.11+. Usage: check-gateway-policy-defaults.sh
# (run from the repo root)
set -euo pipefail

TMPL="deployments/compose/gateway/config.toml.tmpl"
CHART="deployments/helm/acp"
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT

# The chart's config.toml, with placeholder settings, with and without ThunderID.
chart_toml() { # chart_toml <out> [thunder]
    local out="$1" thunder="${2:-}"
    {
        cat <<'VALUES'
mode: gateway
aigw:
  gateway:
    controller:
      controlPlane:
        host: acp.example.com:9243
        token:
          secretName: gw-token
      tls:
        secret:
          name: gw-gateway-listener-tls
      encryptionKeys:
        secretName: gw-gateway-encryption-key
    config:
      controller:
        controlplane:
          insecure_skip_verify: false
      policy_configurations:
        jwtauth_v1:
          keymanagers:
            - issuer: acp
              name: acp
              jwks:
                remote:
                  uri: ACP_JWKS_URL
                  skipTlsVerify: false
VALUES
        if [ -n "$thunder" ]; then
            cat <<'VALUES'
            - issuer: THUNDER_ISSUER
              name: ThunderKeyManager
              jwks:
                remote:
                  uri: THUNDER_JWKS_URL
                  skipTlsVerify: false
VALUES
        fi
        cat <<'VALUES'
        mcpauth_v1:
          gatewayhost: GATEWAY_HOST
VALUES
    } >"$work/values.yaml"
    helm template gw "$CHART" -f "$work/values.yaml" |
        awk '/^  config.toml: \|/{p=1; next} p && /^  [^ ]/{p=0} p' | sed 's/^    //' >"$out"
}
helm dependency update "$CHART" >/dev/null
chart_toml "$work/helm.toml"
chart_toml "$work/helm-thunder.toml" thunder

python3 - "$TMPL" "$work/helm.toml" "$work/helm-thunder.toml" <<'EOF'
import re, sys, tomllib

tmpl_path, helm_path, helm_thunder_path = sys.argv[1:4]
POLICIES = ("jwtauth_v1", "mcpauth_v1", "ratelimit_v1")

def render_tmpl(env):
    """config.toml.tmpl as render.sh renders it, with env as its settings."""
    out, skip, header = [], False, True
    for line in open(tmpl_path).read().splitlines():
        if header and line.startswith("#"):
            continue
        header = False
        m = re.fullmatch(r"\{\{if ([A-Z_]+)\}\}", line)
        if m:
            skip = not env.get(m.group(1))
            continue
        if line == "{{end}}":
            skip = False
            continue
        if skip:
            continue
        line = re.sub(r"\{\{q ([A-Z_]+)\}\}", lambda m: '"%s"' % env.get(m.group(1), ""), line)
        line = re.sub(r"\{\{([A-Z_]+)\}\}", lambda m: env.get(m.group(1), "0"), line)
        out.append(line)
    return tomllib.loads("\n".join(out))

def policies(cfg):
    pc = cfg.get("policy_configurations", {})
    return {p: pc.get(p) for p in POLICIES}

def normalize(p):
    # Verification of the key sets follows each side's own TLS setting.
    for km in (p.get("jwtauth_v1") or {}).get("keymanagers", []):
        remote = km.get("jwks", {}).get("remote", {})
        if "skipTlsVerify" in remote:
            remote["skipTlsVerify"] = "<verify setting>"
    return p

base = {
    "GATEWAY_AMP_JWKS_URL": "ACP_JWKS_URL",
    "GATEWAY_HOST": "GATEWAY_HOST",
    "GATEWAY_CONTROLPLANE_INSECURE": "false",
}
thunder = dict(base, GATEWAY_THUNDER_ISSUER="THUNDER_ISSUER", GATEWAY_THUNDER_JWKS_URL="THUNDER_JWKS_URL")

def diff(a, b, path=""):
    if isinstance(a, dict) and isinstance(b, dict):
        for k in sorted(set(a) | set(b)):
            if k not in a:
                yield f"{path}{k}: only in Helm ({b[k]!r})"
            elif k not in b:
                yield f"{path}{k}: only in Docker ({a[k]!r})"
            else:
                yield from diff(a[k], b[k], f"{path}{k}.")
    elif isinstance(a, list) and isinstance(b, list) and len(a) == len(b):
        for i, (x, y) in enumerate(zip(a, b)):
            yield from diff(x, y, f"{path}{i}.")
    elif a != b:
        yield f"{path[:-1] if path.endswith('.') else path}: Docker {a!r}, Helm {b!r}"

bad = []
for label, env, helm in (("", base, helm_path), (" (with ThunderID)", thunder, helm_thunder_path)):
    docker = normalize(policies(render_tmpl(env)))
    chart = normalize(policies(tomllib.load(open(helm, "rb"))))
    bad += [f"policy_configurations.{d}{label}" for d in diff(docker, chart)]
if bad:
    print("The gateway policy defaults differ between deployments/compose/gateway/config.toml.tmpl (Docker) and deployments/helm/acp (Helm):", file=sys.stderr)
    for b in bad:
        print("  " + b, file=sys.stderr)
    sys.exit(1)
print("Docker and Helm write the same gateway policy defaults")
EOF
