#!/usr/bin/env python3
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
"""Local webhook receiver for the alerting cases (12.x, N.31–N.33, G.18).

Usage: python3 -I webhook-receiver.py <port> <events.jsonl>

Paths:
  /ok       -> 200 always (normal destination)
  /fail     -> 500 always (12.3 retries then final failure)
  /flaky    -> 500 for the first 2 deliveries of each event id, then 200 (retry/backoff)
Every request is appended to events.jsonl with time, path, headers and JSON body.
"""
import json
import sys
import time
from collections import Counter
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

PORT = int(sys.argv[1])
OUT = sys.argv[2]
seen = Counter()


class H(BaseHTTPRequestHandler):
    def _record(self, status, body):
        try:
            parsed = json.loads(body or b"{}")
        except ValueError:
            parsed = {"_raw": body.decode("utf-8", "replace")[:4000]}
        with open(OUT, "a") as f:
            f.write(json.dumps({
                "t": round(time.time(), 3),
                "path": self.path,
                "status_returned": status,
                "headers": {k: v for k, v in self.headers.items() if k.lower() != "authorization"},
                "body": parsed,
            }) + "\n")

    def do_POST(self):
        body = self.rfile.read(int(self.headers.get("Content-Length") or 0))
        status = 200
        if self.path.startswith("/fail"):
            status = 500
        elif self.path.startswith("/flaky"):
            try:
                key = json.loads(body).get("id", "")
            except ValueError:
                key = ""
            seen[key] += 1
            status = 500 if seen[key] <= 2 else 200
        self._record(status, body)
        self.send_response(status)
        self.end_headers()
        self.wfile.write(b"ok" if status == 200 else b"fail")

    def do_GET(self):  # health
        self.send_response(200)
        self.end_headers()
        self.wfile.write(b"receiver up")

    def log_message(self, *a):
        pass


ThreadingHTTPServer(("0.0.0.0", PORT), H).serve_forever()
