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
# Prepare the recorded screen: keep the Mac awake, open a Terminal that tails the command log,
# and place Chrome (left 2/3) and the Terminal (right 1/3) on the recorded display.
# Usage: stage.sh <run-dir> up|down
. "$(dirname "$0")/lib.sh"
RUN_DIR="$1"; ACT="${2:-up}"; need_run_dir "$RUN_DIR"
LOG="$RUN_DIR/logs/commands.log"; mkdir -p "$RUN_DIR/logs"; touch "$LOG"

case "$ACT" in
  up)
    if ! [[ -f "$RUN_DIR/.caffeinate.pid" ]] || ! kill -0 "$(cat "$RUN_DIR/.caffeinate.pid")" 2>/dev/null; then
      nohup caffeinate -dimsu >/dev/null 2>&1 & echo $! > "$RUN_DIR/.caffeinate.pid"
    fi
    # Bounds of the main display (the recorded one by default): {x0, y0, x1, y1}
    read -r X0 Y0 X1 Y1 < <(osascript -e 'tell application "Finder" to get bounds of window of desktop' | tr -d ',')
    W=$((X1-X0)); H=$((Y1-Y0)); SPLIT=$((X0 + W*2/3))
    osascript <<OSA
tell application "Terminal"
  activate
  set w to do script "clear; tail -n 200 -f " & quoted form of "$LOG"
  delay 0.5
  set bounds of front window to {$SPLIT, $((Y0+25)), $X1, $Y1}
end tell
tell application "Google Chrome"
  activate
  if (count of windows) = 0 then make new window
  set bounds of front window to {$X0, $((Y0+25)), $SPLIT, $Y1}
end tell
OSA
    echo "stage up: Chrome ${X0}..${SPLIT}, Terminal ${SPLIT}..${X1} (height $H)"
    ;;
  down)
    [[ -f "$RUN_DIR/.caffeinate.pid" ]] && kill "$(cat "$RUN_DIR/.caffeinate.pid")" 2>/dev/null; rm -f "$RUN_DIR/.caffeinate.pid"
    echo "stage down"
    ;;
esac
