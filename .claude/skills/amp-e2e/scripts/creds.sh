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
# Resolve the console admin login and store it in inputs.resolved.json (console.username/password)
# and the password in .secrets. Order: inputs → secret amp-thunder/amp-admin-credentials → admin/admin.
# Prints only the username and where the password came from.
# Usage: creds.sh <run-dir>
. "$(dirname "$0")/lib.sh"
RUN_DIR="$1"; need_run_dir "$RUN_DIR"
user="$(in_get "$RUN_DIR" console.username)"
pass="$(in_get "$RUN_DIR" console.password)"
src="inputs"
if [[ -z "$pass" ]]; then
  pass="$("$SCRIPTS/kube.sh" "$RUN_DIR" kubectl get secret amp-admin-credentials -n amp-thunder \
          -o jsonpath='{.data.password}' 2>/dev/null | base64 -d 2>/dev/null || true)"
  src="secret amp-thunder/amp-admin-credentials"
fi
if [[ -z "$pass" ]]; then pass="admin"; src="installer default"; fi
[[ -z "$user" ]] && user="admin"
python3 -I - "$RUN_DIR" "$user" "$pass" <<'PY'
import json,sys
p=sys.argv[1]+"/inputs.resolved.json"; d=json.load(open(p))
d.setdefault("console",{}); d["console"]["username"]=sys.argv[2]; d["console"]["password"]=sys.argv[3]
json.dump(d,open(p,"w"),indent=2)
PY
grep -qxF "$pass" "$RUN_DIR/.secrets" 2>/dev/null || echo "$pass" >> "$RUN_DIR/.secrets"
echo "console user: $user (password from $src)"
