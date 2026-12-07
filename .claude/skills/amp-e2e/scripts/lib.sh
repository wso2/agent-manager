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
# Shared helpers for amp-e2e scripts. Source it: . "$(dirname "$0")/lib.sh"
set -o pipefail

SKILL_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
SCRIPTS="$SKILL_DIR/scripts"
PY="$SKILL_DIR/.venv/bin/python"

die()  { echo "ERROR: $*" >&2; exit 1; }
note() { echo "[amp-e2e] $*" >&2; }
now()  { python3 -c 'import time;print(f"{time.time():.3f}")'; }

need_run_dir() {
  [[ -n "${1:-}" && -d "$1" ]] || die "run dir missing: ${1:-<none>}"
}

# Mask every secret value (one per line in $RUN_DIR/.secrets) in stdin.
mask() {
  local run_dir="$1"
  if [[ -f "$run_dir/.secrets" ]]; then
    python3 -I -c '
import sys
secrets=[s.rstrip("\n") for s in open(sys.argv[1]) if len(s.strip())>=4]
secrets.sort(key=len, reverse=True)
for line in sys.stdin:
    for s in secrets:
        line=line.replace(s,"****")
    sys.stdout.write(line); sys.stdout.flush()
' "$run_dir/.secrets"
  else
    cat
  fi
}

# Read a value from the resolved inputs JSON: in_get <run_dir> <dotted.key> [default]
in_get() {
  python3 -I -c '
import json,sys
d=json.load(open(sys.argv[1]+"/inputs.resolved.json"))
for k in sys.argv[2].split("."):
    d=d.get(k) if isinstance(d,dict) else None
    if d is None: break
print(sys.argv[3] if d in (None,"") and len(sys.argv)>3 else ("" if d is None else (json.dumps(d) if isinstance(d,(dict,list)) else d)))
' "$1" "$2" "${3:-}"
}
