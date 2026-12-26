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
# Install a released Agent Manager with the quick-start container, non-interactively.
# Preconditions: colima.sh start <profile> … already ran and the docker context is that profile.
# Usage: install-release.sh <run-dir>
# Reads: install.version (e.g. 2026.11.0), install.quickstart_image (resolved by inputs.py).
. "$(dirname "$0")/lib.sh"
RUN_DIR="$1"; need_run_dir "$RUN_DIR"
VERSION="$(in_get "$RUN_DIR" install.version)"
IMAGE="$(in_get "$RUN_DIR" install.quickstart_image)"
[[ -n "$VERSION" && -n "$IMAGE" ]] || die "install.version / install.quickstart_image not resolved"

note "Pulling $IMAGE"
docker pull "$IMAGE"

gid=$(docker run --rm --mount type=bind,source=/var/run/docker.sock,target=/var/run/docker.sock \
      --entrypoint stat "$IMAGE" -c '%g' /var/run/docker.sock) || die "cannot read docker socket group"
[[ "$gid" =~ ^[0-9]+$ ]] || die "bad docker socket group: $gid"

docker rm -f amp-quick-start >/dev/null 2>&1 || true
# Same flags as deployments/quick-start/start.sh, minus -it; the image's entrypoint is
# `bash -l`, so `-c ./install.sh` runs the installer and exits with its status.
# K3D_FIX_DNS=0: required on colima (the one-command installer sets it when it sees colima).
docker run --rm --name amp-quick-start \
  --group-add "$gid" \
  -v /var/run/docker.sock:/var/run/docker.sock \
  --network=host \
  -e K3D_FIX_DNS=0 \
  "$IMAGE" -c './install.sh'
