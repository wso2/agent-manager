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
# Run one shell step so it is visible in the recording and logged with secrets masked.
# Usage: run.sh <run-dir> "<label>" <command...>
#        run.sh <run-dir> --banner "<text>"          (just print a banner, e.g. a case header)
# Output (masked) goes to stdout AND to <run-dir>/logs/commands.log, which the visible
# Terminal window tails during the run. Exit code is the command's exit code.
. "$(dirname "$0")/lib.sh"
RUN_DIR="$1"; shift; need_run_dir "$RUN_DIR"
LOG="$RUN_DIR/logs/commands.log"
mkdir -p "$RUN_DIR/logs"

if [[ "${1:-}" == "--banner" ]]; then
  shift
  { printf '\n\033[1;36m══════ %s ══════\033[0m  %s\n' "$*" "$(date '+%H:%M:%S')"; } | mask "$RUN_DIR" | tee -a "$LOG"
  exit 0
fi

LABEL="$1"; shift
[[ $# -gt 0 ]] || die "no command given"
{
  printf '\n\033[1;33m▶ %s\033[0m  %s\n' "$LABEL" "$(date '+%H:%M:%S')"
  printf '\033[2m$ %s\033[0m\n' "$*"
} | mask "$RUN_DIR" | tee -a "$LOG"

set +e
"$@" 2>&1 | mask "$RUN_DIR" | tee -a "$LOG"
rc=${PIPESTATUS[0]}
set -e
if [[ $rc -eq 0 ]]; then
  printf '\033[32m✔ exit 0\033[0m\n' | tee -a "$LOG"
else
  printf '\033[31m✘ exit %s\033[0m\n' "$rc" | tee -a "$LOG"
fi
exit "$rc"
