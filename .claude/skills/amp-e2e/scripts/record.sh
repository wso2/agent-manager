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
# Screen recording for the whole run (ffmpeg + avfoundation), plus timeline markers.
# Usage:
#   record.sh devices                         -> list avfoundation screens
#   record.sh probe  <run-dir>                -> 3 s test capture; prints mean luma; exit 1 if black
#                                                (black = Screen Recording permission missing)
#   record.sh start  <run-dir>                -> start a new recording session (background)
#   record.sh marker <run-dir> <case-id> <event> [text]
#                                             -> event: start | pass | fail | flaky | blocked | skipped | note
#   record.sh stop   <run-dir>                -> stop the current session cleanly
#   record.sh status <run-dir>
# Layout: <run-dir>/video/session-NNN/{start.epoch, segments.csv, seg-000.mkv, …}
# MKV segments survive a crash; report.py joins every session into the final MP4.
. "$(dirname "$0")/lib.sh"
cmd="${1:-}"; RUN_DIR="${2:-}"

screen_index() {   # map record.display (0-based screen number) to the avfoundation device index
  local want="$1"
  ffmpeg -hide_banner -f avfoundation -list_devices true -i "" 2>&1 |
    sed -n 's/.*\[\([0-9]*\)\] Capture screen \([0-9]*\).*/\1 \2/p' |
    awk -v w="$want" '$2==w {print $1; exit}'
}

case "$cmd" in
  devices)
    ffmpeg -hide_banner -f avfoundation -list_devices true -i "" 2>&1 | grep -E 'Capture screen|AVFoundation video'
    ;;
  probe)
    need_run_dir "$RUN_DIR"
    disp="$(in_get "$RUN_DIR" record.display 0)"
    idx="$(screen_index "$disp")"; [[ -n "$idx" ]] || die "no avfoundation screen $disp (see: record.sh devices)"
    tmp="$RUN_DIR/video/probe.mkv"; mkdir -p "$RUN_DIR/video"
    ffmpeg -hide_banner -loglevel error -y -f avfoundation -framerate 5 -i "$idx:none" -t 3 -c:v libx264 -preset ultrafast "$tmp" || die "capture failed"
    luma=$(ffmpeg -hide_banner -i "$tmp" -vf signalstats,metadata=print:key=lavfi.signalstats.YAVG -f null - 2>&1 |
           sed -n 's/.*YAVG=\([0-9.]*\).*/\1/p' | awk '{s+=$1;n++} END {printf "%.1f", (n? s/n : 0)}')
    rm -f "$tmp"
    echo "probe: screen=$disp avfoundation=$idx mean_luma=$luma"
    awk -v l="$luma" 'BEGIN {exit (l < 3 ? 1 : 0)}' || { echo "probe: frames are black → grant Screen Recording to this terminal app (System Settings → Privacy & Security → Screen Recording) and restart it"; exit 1; }
    ;;
  start)
    need_run_dir "$RUN_DIR"
    [[ -f "$RUN_DIR/video/ffmpeg.pid" ]] && kill -0 "$(cat "$RUN_DIR/video/ffmpeg.pid")" 2>/dev/null && { echo "already recording"; exit 0; }
    disp="$(in_get "$RUN_DIR" record.display 0)"; fps="$(in_get "$RUN_DIR" record.fps 10)"
    idx="$(screen_index "$disp")"; [[ -n "$idx" ]] || die "no avfoundation screen $disp"
    n=$(ls -d "$RUN_DIR"/video/session-* 2>/dev/null | wc -l | tr -d ' ')
    S="$RUN_DIR/video/$(printf 'session-%03d' "$n")"; mkdir -p "$S"
    now > "$S/start.epoch"
    nohup ffmpeg -hide_banner -loglevel warning -nostdin \
      -f avfoundation -capture_cursor 1 -capture_mouse_clicks 1 -framerate "$fps" -i "$idx:none" \
      -vf "scale='min(1920,iw)':-2" -c:v libx264 -preset veryfast -crf 28 -pix_fmt yuv420p -g $((fps*10)) \
      -f segment -segment_time 900 -reset_timestamps 1 \
      -segment_list "$S/segments.csv" -segment_list_type csv "$S/seg-%03d.mkv" \
      > "$S/ffmpeg.log" 2>&1 &
    echo $! > "$RUN_DIR/video/ffmpeg.pid"
    sleep 2
    kill -0 "$(cat "$RUN_DIR/video/ffmpeg.pid")" 2>/dev/null || { cat "$S/ffmpeg.log"; die "ffmpeg did not start"; }
    "$0" marker "$RUN_DIR" "-" note "recording session $(basename "$S") started"
    echo "recording: $S (pid $(cat "$RUN_DIR/video/ffmpeg.pid"))"
    ;;
  marker)
    need_run_dir "$RUN_DIR"
    id="${3:?case id}"; ev="${4:?event}"; shift 4 || true; text="$*"
    python3 -I - "$RUN_DIR/timeline.jsonl" "$id" "$ev" "$text" <<'PY'
import json,sys,time
with open(sys.argv[1],"a") as f:
    f.write(json.dumps({"t":round(time.time(),3),"id":sys.argv[2],"event":sys.argv[3],"text":sys.argv[4]})+"\n")
PY
    ;;
  stop)
    need_run_dir "$RUN_DIR"
    pidf="$RUN_DIR/video/ffmpeg.pid"
    [[ -f "$pidf" ]] || { echo "not recording"; exit 0; }
    pid=$(cat "$pidf")
    "$0" marker "$RUN_DIR" "-" note "recording stopped"
    kill -INT "$pid" 2>/dev/null || true
    for _ in $(seq 1 30); do kill -0 "$pid" 2>/dev/null || break; sleep 1; done
    kill -0 "$pid" 2>/dev/null && kill -TERM "$pid"
    rm -f "$pidf"
    echo "recording stopped"
    ;;
  status)
    need_run_dir "$RUN_DIR"
    if [[ -f "$RUN_DIR/video/ffmpeg.pid" ]] && kill -0 "$(cat "$RUN_DIR/video/ffmpeg.pid")" 2>/dev/null; then
      echo "recording (pid $(cat "$RUN_DIR/video/ffmpeg.pid"))"; else echo "not recording"; fi
    ;;
  *) die "usage: record.sh devices|probe|start|marker|stop|status <run-dir> …" ;;
esac
