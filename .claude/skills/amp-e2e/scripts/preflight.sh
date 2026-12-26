#!/usr/bin/env bash
# Copyright (c) 2026, Choreo Labs LLC. (https://choreolabs.com).
#
# Choreo Labs licenses this file to you under the Apache License,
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
# Read-only preflight. Prints one JSON object; changes nothing.
# Usage: preflight.sh [report-dir-for-disk-check]
. "$(dirname "$0")/lib.sh"
TARGET_DIR="${1:-$HOME}"
mkdir -p "$TARGET_DIR" 2>/dev/null || true

# --- Billing: report anything that would bill an API key instead of the subscription login ---
billing=()
[[ -n "${ANTHROPIC_API_KEY:-}" ]] && billing+=("env ANTHROPIC_API_KEY is set")
[[ -n "${ANTHROPIC_AUTH_TOKEN:-}" ]] && billing+=("env ANTHROPIC_AUTH_TOKEN is set")
shopt -s nullglob
for f in "$HOME/.claude/settings.json" "$HOME/.claude/settings.local.json" "$PWD"/.claude/settings*.json; do
  grep -q '"apiKeyHelper"' "$f" 2>/dev/null && billing+=("apiKeyHelper in $f")
done
grep -q '"primaryApiKey"' "$HOME/.claude.json" 2>/dev/null && billing+=("primaryApiKey in ~/.claude.json")

# --- Tools ---
tools_json="{"
for t in colima docker node python3 git gh make go pnpm ffmpeg ffprobe kubectl helm k3d amctl cloudflared caffeinate osascript screencapture lsof brew; do
  p="$(command -v "$t" 2>/dev/null || true)"
  tools_json+="\"$t\":$( [[ -n "$p" ]] && echo "\"$p\"" || echo null ),"
done
tools_json="${tools_json%,}}"
chrome=false; [[ -d "/Applications/Google Chrome.app" ]] && chrome=true

# --- Resources ---
mem_gb=$(( $(sysctl -n hw.memsize) / 1024 / 1024 / 1024 ))
cpus=$(sysctl -n hw.ncpu)
free_pages=$(vm_stat | awk '/Pages free/ {gsub("\\.","",$3); f=$3} /Pages inactive/ {gsub("\\.","",$3); i=$3} END {print f+i}')
page_size=$(vm_stat | awk '/page size of/ {print $8}')
free_gb=$(( free_pages * ${page_size:-16384} / 1024 / 1024 / 1024 ))
disk_free_gb=$(df -g "$TARGET_DIR" | awk 'NR==2 {print $4}')
rosetta=false; /usr/bin/arch -x86_64 /usr/bin/true 2>/dev/null && rosetta=true
arch=$(uname -m)

# --- Colima ---
colima_json="[]"
if command -v colima >/dev/null; then
  colima_json="[$(colima list -j 2>/dev/null | paste -sd, -)]"
  [[ "$colima_json" == "[]" || "$colima_json" == "[,]" ]] && colima_json="[]"
fi

# --- Ports used by the two install topologies ---
ports_json="{"
for p in 3000 6550 8080 8090 8443 9000 10082 11080 11082 11085 19080 19443; do
  who=$(lsof -nP -iTCP:"$p" -sTCP:LISTEN 2>/dev/null | awk 'NR==2 {print $1"/"$2}')
  ports_json+="\"$p\":$( [[ -n "$who" ]] && echo "\"$who\"" || echo null ),"
done
ports_json="${ports_json%,}}"

docker_ctx=$(docker context show 2>/dev/null || echo "")

python3 -I - "$tools_json" "$colima_json" "$ports_json" <<PY
import json, sys
tools=json.loads(sys.argv[1]); colima=json.loads(sys.argv[2]); ports=json.loads(sys.argv[3])
billing=$(printf '%s\n' "${billing[@]:-}" | python3 -I -c 'import sys,json;print(json.dumps([l.strip() for l in sys.stdin if l.strip()]))')
print(json.dumps({
  "billing_findings": billing,
  "tools": tools,
  "chrome_installed": "$chrome"=="true",
  "arch": "$arch", "rosetta": "$rosetta"=="true",
  "mem_total_gb": $mem_gb, "mem_free_gb_approx": $free_gb, "cpus": $cpus,
  "disk_free_gb": ${disk_free_gb:-0},
  "colima_profiles": colima,
  "ports_in_use": {k:v for k,v in ports.items() if v},
  "docker_context": "$docker_ctx",
}, indent=2))
PY
