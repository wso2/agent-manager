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
# Build and install Agent Manager from source (branch / PR / commit) with the repo's make targets.
# Preconditions: colima.sh start <profile> … already ran; host has k3d, kubectl, helm, go, node, pnpm.
# Usage: install-source.sh <run-dir> clone|setup
#   clone  -> clone install.repo into <run-dir>/src and check out install.ref
#   setup  -> `make setup` WITHOUT its setup-colima step (that target is hard-wired to profile
#             "dev"); runs the same steps in the same order as the `setup:` recipe in Makefile.
. "$(dirname "$0")/lib.sh"
RUN_DIR="$1"; STEP="${2:-}"; need_run_dir "$RUN_DIR"
REPO="$(in_get "$RUN_DIR" install.repo)"          # owner/name
REF_KIND="$(in_get "$RUN_DIR" install.ref_kind)"  # branch | pr | commit
REF="$(in_get "$RUN_DIR" install.ref)"
SRC="$RUN_DIR/src"

case "$STEP" in
  clone)
    [[ -d "$SRC/.git" ]] && { note "source already cloned at $SRC"; exit 0; }
    gh repo clone "$REPO" "$SRC" -- --filter=blob:none
    cd "$SRC"
    case "$REF_KIND" in
      pr)     gh pr checkout "$REF" ;;
      commit) git checkout --detach "$REF" ;;
      branch) git checkout "$REF" ;;
      *)      die "unknown ref_kind $REF_KIND" ;;
    esac
    git log -1 --format='installed commit: %H %ci %s'
    ;;
  setup)
    cd "$SRC"
    # Prerequisite steps of `setup:` except setup-colima (Makefile line ~81).
    make tools setup-k3d setup-openchoreo setup-platform setup-sandbox
    # The rest of the `setup:` recipe, verbatim order.
    make dev-migrate
    (cd deployments/setup && ./port-forward.sh --platform --background)
    make wait-ams-healthy
    make setup-default-env-thunder
    make setup-gateway
    (cd deployments/setup && ./port-forward.sh --background)
    make console BACKGROUND=true
    ;;
  *) die "usage: install-source.sh <run-dir> clone|setup" ;;
esac
