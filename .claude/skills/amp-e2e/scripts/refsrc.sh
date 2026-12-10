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
# Make the source of the INSTALLED version available at <run-dir>/ref (console routes for the
# coverage gate, samples for fixtures/agents, deployments/scripts for env scripts, test/e2e).
# Release mode: sparse, blobless clone of wso2/agent-manager at tag amp/v<version>.
# Source mode: symlink to <run-dir>/src (already cloned by install-source.sh).
# Usage: refsrc.sh <run-dir>
. "$(dirname "$0")/lib.sh"
RUN_DIR="$1"; need_run_dir "$RUN_DIR"
REF="$RUN_DIR/ref"
[[ -e "$REF" ]] && { echo "ref source: $REF"; exit 0; }
if [[ "$(in_get "$RUN_DIR" install.mode)" == "source" ]]; then
  ln -s "$RUN_DIR/src" "$REF"
else
  v="$(in_get "$RUN_DIR" install.version)"
  git clone -q --depth 1 --branch "amp/v$v" --filter=blob:none --sparse https://github.com/wso2/agent-manager "$REF"
  git -C "$REF" sparse-checkout set console/workspaces samples deployments/scripts test/e2e
fi
echo "ref source: $REF ($(git -C "$REF" log -1 --format='%h %ci'))"
