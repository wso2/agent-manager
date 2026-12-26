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
# Public HTTPS quick tunnels (cloudflared, no account) for fixtures that the cluster must reach.
# Only used when network.allow_public_tunnels: true — this exposes a local port to the internet
# for the duration of the run.
# Usage: tunnel.sh <run-dir> start <name> <port>   -> writes fixtures/<name>.url
#        tunnel.sh <run-dir> stop-all
. "$(dirname "$0")/lib.sh"
RUN_DIR="$1"; ACT="$2"; need_run_dir "$RUN_DIR"
F="$RUN_DIR/fixtures"; mkdir -p "$F"
case "$ACT" in
  start)
    name="$3"; port="$4"
    command -v cloudflared >/dev/null || die "cloudflared not installed (brew install cloudflared)"
    nohup cloudflared tunnel --no-autoupdate --url "http://localhost:$port" > "$F/tunnel-$name.log" 2>&1 &
    echo $! > "$F/tunnel-$name.pid"
    for _ in $(seq 1 30); do
      url=$(grep -o 'https://[a-z0-9-]*\.trycloudflare\.com' "$F/tunnel-$name.log" | head -1)
      [[ -n "$url" ]] && break; sleep 1
    done
    [[ -n "$url" ]] || die "tunnel $name: no URL (see $F/tunnel-$name.log)"
    echo "$url" > "$F/$name.url"
    echo "tunnel $name: $url -> localhost:$port"
    ;;
  stop-all)
    for p in "$F"/tunnel-*.pid; do [[ -f "$p" ]] && kill "$(cat "$p")" 2>/dev/null; rm -f "$p"; done
    ;;
  *) die "usage: tunnel.sh <run-dir> start <name> <port> | stop-all" ;;
esac
