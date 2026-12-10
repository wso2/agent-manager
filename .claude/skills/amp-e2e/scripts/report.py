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
"""Build the final deliverables for a run.

Usage: .venv/bin/python -I report.py <run-dir> [--no-video]

Writes into <run-dir>:
  report.md, report.html   summary, failures with video timestamps, skipped, coverage matrix, gaps
  junit.xml                one testsuite per phase
  video/chapters.ffmeta    one chapter per case
  video/captions.srt       "[id] title" while a case runs, verdict at its end
and the final MP4 at output.video_path: every recording session joined, with chapters and a
soft-subtitle track (QuickTime/VLC: jump to a case, toggle captions).
"""
import csv
import datetime as dt
import html
import json
import shutil
import subprocess
import sys
from pathlib import Path
from xml.sax.saxutils import escape as xesc

sys.path.insert(0, str(Path(__file__).resolve().parent))
import amp  # noqa: E402

FAIL = {"FAIL-product", "FAIL-env", "FAIL-step"}
BAD = FAIL | {"BLOCKED", "FLAKY"}
ORDER = ["FAIL-product", "FAIL-env", "FAIL-step", "BLOCKED", "FLAKY", "PASS",
         "SKIPPED-input", "SKIPPED-flag", "SKIPPED-mode", "SKIPPED-scope", "NOT-RUN"]


# ----------------------------------------------------------------------------- time mapping
def sessions(run_dir):
    out = []
    for sdir in sorted((run_dir / "video").glob("session-*")):
        try:
            start = float((sdir / "start.epoch").read_text().strip())
        except (FileNotFoundError, ValueError):
            continue
        segs = sorted(sdir.glob("seg-*.mkv"))
        dur = 0.0
        if (sdir / "segments.csv").exists():
            for row in csv.reader(open(sdir / "segments.csv")):
                if len(row) >= 3:
                    dur = max(dur, float(row[2]))
        if dur == 0.0 and segs and shutil.which("ffprobe"):
            for s in segs:
                p = subprocess.run(["ffprobe", "-v", "error", "-show_entries", "format=duration", "-of", "csv=p=0", str(s)],
                                   capture_output=True, text=True)
                try:
                    dur += float(p.stdout.strip())
                except ValueError:
                    pass
        out.append({"dir": sdir, "start": start, "dur": dur, "segs": segs})
    cum = 0.0
    for s in out:
        s["offset"] = cum
        cum += s["dur"]
    return out, cum


def to_video_time(t, sess):
    """Map an epoch to seconds in the joined video (None when nothing was recorded)."""
    if not sess:
        return None
    for s in sess:
        if t < s["start"]:
            return s["offset"]                      # in a gap before this session
        if t <= s["start"] + s["dur"]:
            return s["offset"] + (t - s["start"])
    last = sess[-1]
    return last["offset"] + last["dur"]


def hms(sec):
    if sec is None:
        return "—"
    sec = int(sec)
    return f"{sec // 3600:02d}:{sec % 3600 // 60:02d}:{sec % 60:02d}"


def srt_ts(sec):
    ms = int(round((sec - int(sec)) * 1000))
    sec = int(sec)
    return f"{sec // 3600:02d}:{sec % 3600 // 60:02d}:{sec % 60:02d},{ms:03d}"


# ----------------------------------------------------------------------------- data
def collect(run_dir):
    inputs = amp.load_json(run_dir / "inputs.resolved.json", {})
    cases, phases = amp.load_catalog(run_dir)
    res = amp.results(run_dir)
    timeline = []
    if (run_dir / "timeline.jsonl").exists():
        timeline = [json.loads(l) for l in (run_dir / "timeline.jsonl").read_text().splitlines() if l.strip()]
    sess, total = sessions(run_dir)
    starts = {}
    for ev in timeline:
        if ev["event"] == "start":
            starts[ev["id"]] = ev["t"]          # last start wins (retries)
    rows = []
    for c in cases:
        r = res.get(c["id"], {})
        verdict = r.get("verdict") or ("SKIPPED-scope" if not amp.in_scope(c, inputs) else "NOT-RUN")
        t0 = starts.get(c["id"])
        rows.append({**{k: v for k, v in c.items() if not k.startswith("_")}, **r, "verdict": verdict,
                     "t_start": t0, "t_end": r.get("t"),
                     "v_start": to_video_time(t0, sess) if t0 else None,
                     "v_end": to_video_time(r["t"], sess) if r.get("t") else None})
    gate = amp.load_json(run_dir / "coverage-gate.json", {}) or {}
    return inputs, rows, phases, sess, total, gate


# ----------------------------------------------------------------------------- outputs
def write_chapters_and_srt(run_dir, rows, total):
    chap = [";FFMETADATA1"]
    srt, n = [], 0
    for r in sorted((r for r in rows if r["v_start"] is not None), key=lambda r: r["v_start"]):
        a = r["v_start"]
        b = r["v_end"] if r["v_end"] and r["v_end"] > a else min(a + 5, total or a + 5)
        chap += ["[CHAPTER]", "TIMEBASE=1/1000", f"START={int(a * 1000)}", f"END={int(b * 1000)}",
                 f"title=[{r['id']}] {r['title']} — {r['verdict']}".replace("=", "-").replace(";", ",")]
        n += 1
        srt += [str(n), f"{srt_ts(a)} --> {srt_ts(max(a + 1, b - 4 if b - a > 8 else b))}", f"[{r['id']}] {r['title']}", ""]
        if b - a > 8:
            n += 1
            srt += [str(n), f"{srt_ts(b - 4)} --> {srt_ts(b)}", f"[{r['id']}] {r['verdict']}", ""]
    (run_dir / "video" / "chapters.ffmeta").write_text("\n".join(chap) + "\n")
    (run_dir / "video" / "captions.srt").write_text("\n".join(srt) + "\n")


def build_video(run_dir, sess, out_path):
    if not shutil.which("ffmpeg"):
        return "ffmpeg not installed — video not built"
    segs = [s for se in sess for s in se["segs"]]
    if not segs:
        return "no recorded segments"
    lst = run_dir / "video" / "concat.txt"
    lst.write_text("".join(f"file '{s}'\n" for s in segs))
    out_path = Path(out_path)
    out_path.parent.mkdir(parents=True, exist_ok=True)
    cmd = ["ffmpeg", "-hide_banner", "-loglevel", "error", "-y",
           "-f", "concat", "-safe", "0", "-i", str(lst),
           "-i", str(run_dir / "video" / "chapters.ffmeta"),
           "-i", str(run_dir / "video" / "captions.srt"),
           "-map", "0:v", "-map", "2:s", "-map_metadata", "1", "-map_chapters", "1",
           "-c:v", "copy", "-c:s", "mov_text", "-metadata:s:s:0", "language=eng",
           "-movflags", "+faststart", str(out_path)]
    p = subprocess.run(cmd, capture_output=True, text=True)
    if p.returncode != 0:
        # retry without the subtitle track (an empty .srt makes ffmpeg fail)
        cmd2 = ["ffmpeg", "-hide_banner", "-loglevel", "error", "-y", "-f", "concat", "-safe", "0", "-i", str(lst),
                "-i", str(run_dir / "video" / "chapters.ffmeta"), "-map", "0:v", "-map_metadata", "1",
                "-map_chapters", "1", "-c:v", "copy", "-movflags", "+faststart", str(out_path)]
        p2 = subprocess.run(cmd2, capture_output=True, text=True)
        if p2.returncode != 0:
            return "ffmpeg failed: " + (p.stderr or p2.stderr).strip()[-400:]
        return f"built without captions ({p.stderr.strip()[-200:]})"
    return "ok"


def counts(rows):
    c = {}
    for r in rows:
        c[r["verdict"]] = c.get(r["verdict"], 0) + 1
    return c


def evidence_links(run_dir, cid):
    d = run_dir / "evidence" / cid.replace("/", "_")
    return sorted(str(p.relative_to(run_dir)) for p in d.glob("*")) if d.exists() else []


def route_matrix(rows):
    doc = amp.yaml.safe_load(amp.COVERAGE_DOC.read_text()) if amp.COVERAGE_DOC.exists() else {"routes": []}
    by_id = {r["id"]: r["verdict"] for r in rows}
    out = []
    for rt in doc.get("routes", []):
        cs = [c for c in rt.get("cases", [])]
        vs = [by_id.get(c, "NOT-RUN") for c in cs]
        if rt.get("status") in ("parent", "unrouted"):
            st = rt["status"]
        elif any(v in FAIL or v == "BLOCKED" for v in vs):
            st = "FAIL"
        elif any(v in ("PASS", "FLAKY") for v in vs):
            st = "PASS"
        elif cs:
            st = "NOT-EXERCISED"
        else:
            st = "UNCOVERED"
        out.append({"key": rt["key"], "path": rt["path"], "status": st, "cases": cs})
    return out


def md_report(run_dir, inputs, rows, phases, total, gate, video_status):
    c = counts(rows)
    inst = inputs.get("install", {})
    fails = [r for r in rows if r["verdict"] in BAD]
    fails.sort(key=lambda r: (ORDER.index(r["verdict"]), r.get("v_start") or 0))
    skipped = [r for r in rows if r["verdict"].startswith("SKIPPED")]
    st = amp.load_json(run_dir / "state.json", {})
    started = dt.datetime.fromtimestamp(st.get("started", 0)).strftime("%Y-%m-%d %H:%M") if st.get("started") else "?"
    L = [f"# Agent Manager E2E run {inputs.get('run_id', '')}", ""]
    L += [f"- **Install:** {inst.get('mode')} " + (f"v{inst.get('version')} ({inst.get('method', 'quick-start')})" if inst.get("mode") == "release"
                                                    else f"{inst.get('repo', '')} {inst.get('ref_kind', '')} {inst.get('ref', '')}"),
          f"- **Console:** {inputs.get('urls', {}).get('console')}",
          f"- **Colima profile:** {inputs.get('colima', {}).get('profile')}",
          f"- **Started:** {started} · **Recorded:** {hms(total)}",
          f"- **Video:** `{inputs.get('output', {}).get('video_path')}` ({video_status})", ""]
    L += ["## Totals", "", "| Verdict | Cases |", "|---|---|"]
    L += [f"| {v} | {c[v]} |" for v in ORDER if c.get(v)]
    L += ["", "## By phase", "", "| Phase | " + " | ".join(v for v in ORDER if c.get(v)) + " |",
          "|---|" + "---|" * len([v for v in ORDER if c.get(v)])]
    for ph in sorted({r["phase"] for r in rows}, key=lambda p: amp.PHASES.index(p) if p in amp.PHASES else 99):
        pr = [r for r in rows if r["phase"] == ph]
        pc = counts(pr)
        L.append(f"| {ph} {phases.get(ph, '')} | " + " | ".join(str(pc.get(v, "")) for v in ORDER if c.get(v)) + " |")
    L += ["", f"## Problems ({len(fails)})", ""]
    if not fails:
        L.append("None.")
    for r in fails:
        L += [f"### [{r['id']}] {r['title']} — **{r['verdict']}**",
              f"- Video: **{hms(r.get('v_start'))}** → {hms(r.get('v_end'))}  (phase {r['phase']})"]
        for k, lab in (("step", "Failing step"), ("expected", "Expected"), ("actual", "Actual"),
                       ("classification_reason", "Why this verdict"), ("note", "Note")):
            if r.get(k):
                L.append(f"- {lab}: {r[k]}")
        ev = (r.get("evidence") or []) + [e for e in evidence_links(run_dir, r["id"]) if e not in (r.get("evidence") or [])]
        if ev:
            L.append("- Evidence: " + ", ".join(f"[{Path(e).name}]({e})" for e in ev))
        L.append("")
    L += ["## Skipped", ""]
    if not skipped:
        L.append("None.")
    else:
        groups = {}
        for r in skipped:
            groups.setdefault(r.get("note") or r["verdict"], []).append(r["id"])
        L += [f"- {why}: {', '.join(ids)}" for why, ids in sorted(groups.items())]
    notrun = [r["id"] for r in rows if r["verdict"] == "NOT-RUN"]
    if notrun:
        L += ["", f"**Not run (run stopped early or still pending):** {', '.join(notrun)}"]
    L += ["", "## Coverage gate", ""]
    if gate:
        L += [f"- Routes in installed code: {gate.get('routes_in_code')}",
              f"- Catalog gaps (exploratory cases generated): {', '.join(gate.get('route_gaps') or []) or 'none'}",
              f"- New literal route paths: {', '.join(gate.get('new_literal_paths') or []) or 'none'}",
              f"- Catalog routes no longer in code: {', '.join(gate.get('stale_catalog_routes') or []) or 'none'}"]
    else:
        L.append("Gate did not run.")
    L += ["", "## Route coverage", "", "| Route | Status | Cases |", "|---|---|---|"]
    for m in route_matrix(rows):
        L.append(f"| `{m['path']}` | {m['status']} | {', '.join(m['cases'])} |")
    L += ["", "## All cases", "", "| ID | Phase | Verdict | Video | Title |", "|---|---|---|---|---|"]
    for r in rows:
        L.append(f"| {r['id']} | {r['phase']} | {r['verdict']} | {hms(r.get('v_start'))} | {r['title']} |")
    L += ["", f"Diagnostics: `diag/` · Command log: `logs/commands.log` · Webhook events: `events.jsonl`", ""]
    return "\n".join(L)


def html_report(md_text, title):
    """Small, dependency-free markdown → HTML (headings, lists, tables, bold, code, links)."""
    import re
    out, in_table, in_list = [], False, False

    def inline(s):
        s = html.escape(s)
        s = re.sub(r"\*\*(.+?)\*\*", r"<b>\1</b>", s)
        s = re.sub(r"`(.+?)`", r"<code>\1</code>", s)
        s = re.sub(r"\[(.+?)\]\((.+?)\)", r'<a href="\2">\1</a>', s)
        return s
    for line in md_text.splitlines():
        if line.startswith("|"):
            cells = [x.strip() for x in line.strip("|").split("|")]
            if all(set(x) <= set("-") for x in cells):
                continue
            if not in_table:
                out.append("<table>")
                in_table = True
                out.append("<tr>" + "".join(f"<th>{inline(x)}</th>" for x in cells) + "</tr>")
                continue
            cls = ""
            joined = " ".join(cells)
            if "FAIL" in joined or "BLOCKED" in joined:
                cls = ' class="bad"'
            elif "FLAKY" in joined or "UNCOVERED" in joined or "NOT-EXERCISED" in joined:
                cls = ' class="warn"'
            out.append(f"<tr{cls}>" + "".join(f"<td>{inline(x)}</td>" for x in cells) + "</tr>")
            continue
        if in_table:
            out.append("</table>")
            in_table = False
        if line.startswith("- "):
            if not in_list:
                out.append("<ul>")
                in_list = True
            out.append(f"<li>{inline(line[2:])}</li>")
            continue
        if in_list:
            out.append("</ul>")
            in_list = False
        m = re.match(r"(#+) (.*)", line)
        if m:
            n = len(m.group(1))
            out.append(f"<h{n}>{inline(m.group(2))}</h{n}>")
        elif line.strip():
            out.append(f"<p>{inline(line)}</p>")
    if in_table:
        out.append("</table>")
    if in_list:
        out.append("</ul>")
    css = ("body{font:14px/1.5 -apple-system,system-ui,sans-serif;max-width:1200px;margin:2rem auto;padding:0 1rem;color:#1d1d1f}"
           "table{border-collapse:collapse;width:100%;margin:.5rem 0 1.5rem}td,th{border:1px solid #ddd;padding:4px 8px;text-align:left;vertical-align:top}"
           "th{background:#f5f5f7}tr.bad td{background:#fdecea}tr.warn td{background:#fff8e1}code{background:#f5f5f7;padding:0 3px;border-radius:3px}"
           "h3{margin-top:1.5rem;border-top:1px solid #eee;padding-top:1rem}")
    return f"<!DOCTYPE html><html><head><meta charset='utf-8'><title>{html.escape(title)}</title><style>{css}</style></head><body>{''.join(out)}</body></html>"


def junit(rows):
    L = ['<?xml version="1.0" encoding="UTF-8"?>', "<testsuites>"]
    for ph in sorted({r["phase"] for r in rows}):
        pr = [r for r in rows if r["phase"] == ph]
        pc = counts(pr)
        L.append(f'  <testsuite name="{ph}" tests="{len(pr)}" failures="{sum(pc.get(v, 0) for v in FAIL)}" '
                 f'errors="{pc.get("BLOCKED", 0)}" skipped="{sum(n for v, n in pc.items() if v.startswith("SKIPPED") or v == "NOT-RUN")}">')
        for r in pr:
            dur = (r["t_end"] - r["t_start"]) if r.get("t_end") and r.get("t_start") else 0
            L.append(f'    <testcase classname="{ph}" name="{xesc(r["id"] + " " + r["title"])}" time="{dur:.1f}">')
            msg = xesc(" | ".join(str(r.get(k)) for k in ("step", "expected", "actual", "note") if r.get(k)))
            if r["verdict"] in FAIL:
                L.append(f'      <failure type="{r["verdict"]}" message="{msg}"/>')
            elif r["verdict"] == "BLOCKED":
                L.append(f'      <error type="BLOCKED" message="{msg}"/>')
            elif r["verdict"].startswith("SKIPPED") or r["verdict"] == "NOT-RUN":
                L.append(f'      <skipped message="{xesc(r["verdict"] + " " + (r.get("note") or ""))}"/>')
            elif r["verdict"] == "FLAKY":
                L.append(f"      <system-out>FLAKY: {msg}</system-out>")
            L.append("    </testcase>")
        L.append("  </testsuite>")
    L.append("</testsuites>")
    return "\n".join(L) + "\n"


def main():
    run_dir = Path(sys.argv[1]).expanduser().resolve()
    no_video = "--no-video" in sys.argv
    inputs, rows, phases, sess, total, gate = collect(run_dir)
    write_chapters_and_srt(run_dir, rows, total)
    video_out = inputs.get("output", {}).get("video_path") or str(run_dir / "amp-e2e.mp4")
    video_status = "skipped (--no-video)" if no_video else build_video(run_dir, sess, video_out)
    md = md_report(run_dir, inputs, rows, phases, total, gate, video_status)
    (run_dir / "report.md").write_text(md)
    (run_dir / "report.html").write_text(html_report(md, f"amp-e2e {inputs.get('run_id', '')}"))
    (run_dir / "junit.xml").write_text(junit(rows))
    c = counts(rows)
    fails = [r for r in rows if r["verdict"] in BAD]
    print(f"report:  {run_dir / 'report.html'}")
    print(f"video:   {video_out} ({video_status})")
    print("totals:  " + ", ".join(f"{v} {c[v]}" for v in ORDER if c.get(v)))
    for r in sorted(fails, key=lambda r: ORDER.index(r["verdict"]))[:8]:
        print(f"  {r['verdict']:<13} [{r['id']}] {r['title']}  @ {hms(r.get('v_start'))}")
    if len(fails) > 8:
        print(f"  … {len(fails) - 8} more in the report")


if __name__ == "__main__":
    main()
