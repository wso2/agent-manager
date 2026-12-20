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

# check-gateway-version.sh — fails when a file that runs the AI Gateway pins
# another release than deployments/gateway-version, naming each such file.
# stamp-gateway-version.sh writes the tag into all of them.
#
# Usage: check-gateway-version.sh   (run from the repo root)
set -euo pipefail

# shellcheck source=.github/scripts/gateway-version-files.sh
source "$(dirname "$0")/gateway-version-files.sh"
want="$(tr -d '[:space:]' <"$GATEWAY_VERSION_FILE")"
[ -n "$want" ] || { echo "$GATEWAY_VERSION_FILE is empty" >&2; exit 1; }

bad=0
for f in "${GATEWAY_TAG_FILES[@]}"; do
    tags="$(gateway_tags "$f")"
    if [ -z "$tags" ]; then
        echo "$f: no gateway version found" >&2
        bad=1
        continue
    fi
    while read -r tag; do
        if [ "$tag" != "$want" ]; then
            echo "$f: gateway version $tag, but $GATEWAY_VERSION_FILE says $want (run .github/scripts/stamp-gateway-version.sh)" >&2
            bad=1
        fi
    done <<<"$tags"
done
[ "$bad" = 0 ] && echo "Every file runs gateway $want"
exit "$bad"
