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
# Prepare a guided (step-by-step Helm) install of a released Agent Manager: the docs' "On k3d" guide,
# "Guided Install" tab. Claude then runs the guide's commands one by one inside the toolbox container
# (kube.sh), which has the pinned k3d, kubectl and helm, so the host needs none of them.
# Usage: install-guided.sh <run-dir>
# Writes <run-dir>/logs/install-guide.mdx (the guide for the installed version) and starts the toolbox.
. "$(dirname "$0")/lib.sh"
RUN_DIR="$1"; need_run_dir "$RUN_DIR"
VERSION="$(in_get "$RUN_DIR" install.version)"
IMAGE="$(in_get "$RUN_DIR" install.quickstart_image)"
[[ -n "$VERSION" ]] || die "install.version not resolved"
OUT="$RUN_DIR/logs/install-guide.mdx"
REPO=wso2/docs-agent-platform
for path in "versioned_docs/version-v$VERSION/guides/on-k3d.mdx" "docs/guides/on-k3d.mdx"; do
  if curl -fsSL "https://raw.githubusercontent.com/$REPO/main/$path" -o "$OUT" 2>/dev/null; then
    note "guide: $REPO/$path → $OUT"
    [[ "$path" == docs/* ]] && note "WARNING: no versioned guide for v$VERSION; using the latest docs (record this in the report)"
    break
  fi
done
[[ -s "$OUT" ]] || die "could not fetch the on-k3d guide from $REPO"
docker pull -q "$IMAGE" >/dev/null || die "cannot pull $IMAGE"
"$SCRIPTS/kube.sh" "$RUN_DIR" bash -lc 'mkdir -p ~/amp && k3d version | head -1 && helm version --short && kubectl version --client 2>/dev/null | head -1'
note "toolbox ready. Run each Guided Install command with: kube.sh $RUN_DIR bash -lc 'cd ~/amp && . ./env.sh 2>/dev/null; <command>'"
