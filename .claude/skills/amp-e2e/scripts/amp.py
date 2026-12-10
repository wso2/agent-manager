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
"""amp-e2e run driver. Run with the skill's venv: ~/.claude/skills/amp-e2e/.venv/bin/python -I amp.py …

Commands
  init <inputs.yaml>                 validate inputs, detect the build link, create the run dir,
                                     print the run dir + what will be skipped for missing inputs
  validate                           check the catalog (ids, phases, depends, needs, routes)
  plan <run-dir>                     ordered list of cases with in-scope / skip reasons
  next <run-dir>                     the next case to execute (JSON), auto-recording SKIPPED-input
  result <run-dir> <id> <VERDICT> [--step S] [--expected E] [--actual A] [--note N] [--evidence P …]
  get <run-dir> <dotted.key>         read a resolved input (prints secrets — only for typing them)
  state <run-dir> get [key] | set key=value …   resources created during the run
  coverage <run-dir>                 route-level coverage gate against the INSTALLED source;
                                     appends exploratory cases for gaps to generated-cases.yaml
  routes-doc                         regenerate reference/route-coverage.yaml from the catalog
  summary <run-dir>                  counts by verdict (quick status)
"""
import argparse
import datetime as dt
import json
import os
import re
import shutil
import subprocess
import sys
import time
from pathlib import Path

import yaml

SKILL = Path(__file__).resolve().parent.parent
CASES_DIR = SKILL / "reference" / "cases"
COVERAGE_DOC = SKILL / "reference" / "route-coverage.yaml"
PHASES = ["P00", "P01", "P02", "P03", "P04", "P05", "P06", "P07", "P08", "P09",
          "P10", "P11", "P12", "P13", "P14", "P15", "PX", "P16"]
VERDICTS = {"PASS", "FAIL-product", "FAIL-env", "FAIL-step", "FLAKY", "BLOCKED",
            "SKIPPED-input", "SKIPPED-flag", "SKIPPED-mode", "SKIPPED-scope"}
LICENSE_HEADER = "".join(f"# {l}".rstrip() + "\n" for l in """Copyright (c) 2026, Choreo Labs LLC. (https://choreolabs.com).

Choreo Labs licenses this file to you under the Apache License,
Version 2.0 (the "License"); you may not use this file except
in compliance with the License.
You may obtain a copy of the License at

http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing,
software distributed under the License is distributed on an
"AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY
KIND, either express or implied.  See the License for the
specific language governing permissions and limitations
under the License.""".split("\n"))
DEFAULT_MCP = ("https://db720294-98fd-40f4-85a1-cc6a3b65bc9a-prod.e1-us-east-azure.choreoapis.dev/"
               "godzilla/mcp-everything-server/v1.0/mcp")

# Every input key the catalog may reference in `needs:` (besides fixture./tool./feature./mode.).
SECRET_KEYS = re.compile(r"(key|secret|token|password|pat|credentials|json)$", re.I)


# ----------------------------------------------------------------------------- helpers
def die(msg):
    print(f"ERROR: {msg}", file=sys.stderr)
    sys.exit(1)


def dget(d, dotted, default=None):
    cur = d
    for k in dotted.split("."):
        if isinstance(cur, dict) and k in cur:
            cur = cur[k]
        else:
            return default
    return cur


def dset(d, dotted, value):
    keys = dotted.split(".")
    cur = d
    for k in keys[:-1]:
        cur = cur.setdefault(k, {})
    cur[keys[-1]] = value


def walk_secrets(d, all_secret=False):
    """Yield secret-looking string values from the inputs tree. Everything under a `headers`
    map, or under a key that itself looks secret (e.g. `gcp_service_account_json`), counts."""
    if isinstance(d, dict):
        for k, v in d.items():
            secretish = all_secret or k == "headers" or bool(SECRET_KEYS.search(str(k)))
            if isinstance(v, (dict, list)):
                yield from walk_secrets(v, secretish)
            elif isinstance(v, str) and v and secretish:
                yield v
                # "Bearer <token>" / "Basic <b64>": the bare token must be masked too
                parts = v.split()
                if len(parts) > 1 and len(parts[-1]) >= 8:
                    yield parts[-1]
                # multi-line secrets (JSON key files): mask each long line too
                for line in v.splitlines():
                    if len(line.strip()) >= 12:
                        yield line.strip()
    elif isinstance(d, list):
        for v in d:
            if isinstance(v, (dict, list)):
                yield from walk_secrets(v, all_secret)
            elif isinstance(v, str) and v and all_secret:
                yield v


def load_json(p, default=None):
    try:
        return json.loads(Path(p).read_text())
    except FileNotFoundError:
        return default


def save_json(p, obj, private=False):
    p = Path(p)
    p.write_text(json.dumps(obj, indent=2))
    if private:
        os.chmod(p, 0o600)


def load_catalog(run_dir=None):
    cases, phases_seen = [], {}
    files = sorted(CASES_DIR.glob("*.yaml"))
    if run_dir and (Path(run_dir) / "generated-cases.yaml").exists():
        files.append(Path(run_dir) / "generated-cases.yaml")
    for f in files:
        doc = yaml.safe_load(f.read_text()) or {}
        phase = doc.get("phase")
        for i, c in enumerate(doc.get("cases") or []):
            c.setdefault("phase", phase)
            c["_file"] = f.name
            c["_order"] = (PHASES.index(c["phase"]) if c["phase"] in PHASES else 99, f.name, i)
            cases.append(c)
        phases_seen[phase] = doc.get("title", "")
    cases.sort(key=lambda c: c["_order"])
    return cases, phases_seen


# ----------------------------------------------------------------------------- link detection
def resolve_latest_release():
    out = subprocess.run(["gh", "release", "list", "-R", "wso2/agent-manager", "--limit", "60",
                          "--json", "tagName,isPrerelease,publishedAt"], capture_output=True, text=True)
    if out.returncode != 0:
        die("cannot list releases with gh: " + out.stderr.strip())
    tags = [r for r in json.loads(out.stdout)
            if re.fullmatch(r"amp/v\d+\.\d+\.\d+", r["tagName"]) and not r["isPrerelease"]]
    if not tags:
        die("no amp/vX.Y.Z release found")
    tags.sort(key=lambda r: r["publishedAt"], reverse=True)
    return tags[0]["tagName"].split("/v", 1)[1]


def detect_link(link):
    link = link.strip()
    m = re.search(r"github\.com/wso2/agent-manager/releases/(?:download|tag)/amp/v(\d+\.\d+\.\d+)", link)
    if m:
        return {"mode": "release", "version": m.group(1)}
    m = re.search(r"/agent-platform/docs/(latest|v?\d+\.\d+\.\d+)/", link)
    if m:
        v = m.group(1)
        det = {"mode": "release", "version": resolve_latest_release() if v == "latest" else v.lstrip("v")}
        if "k3d-installer=guided" in link:
            det["method"] = "guided"
        return det
    if re.fullmatch(r"v?\d+\.\d+\.\d+", link):
        return {"mode": "release", "version": link.lstrip("v")}
    m = re.search(r"github\.com/([\w.-]+)/([\w.-]+?)(?:\.git)?(?:/(tree|pull|commit)/(.+?))?/?$", link)
    if m and "releases" not in link:
        owner, repo, kind, ref = m.groups()
        kind = {"tree": "branch", "pull": "pr", "commit": "commit", None: "branch"}[kind]
        ref = ref or "main"
        if kind == "pr":
            ref = ref.split("/")[0]
        return {"mode": "source", "repo": f"{owner}/{repo}", "ref_kind": kind, "ref": ref}
    return {"mode": "instructions", "url": link}


def urls_for(mode):
    if mode == "source":
        return {"console": "http://localhost:3000", "api": "http://localhost:9000",
                "idp": "http://localhost:8090", "observer": "http://localhost:9098"}
    return {"console": "http://console.amp.localhost:8080", "api": "http://api.amp.localhost:8080",
            "idp": "http://thunder.amp.localhost:8080", "observer": "http://traces.amp.localhost:11080"}


# ----------------------------------------------------------------------------- needs
def need_ok(need, inputs, fixtures):
    """Return (ok, reason). `a|b` = any of."""
    alts = need.split("|")
    reasons = []
    for n in alts:
        ok, why = _need_one(n.strip(), inputs, fixtures)
        if ok:
            return True, ""
        reasons.append(why)
    return False, " or ".join(reasons)


def _need_one(n, inputs, fx):
    if n.startswith("fixture."):
        name = n.split(".", 1)[1]
        if name == "webhook":
            return bool(dget(fx, "webhook.base_url")), "fixture webhook (public URL: alerts.webhook_url or tunnels)"
        if name == "mcp_upstream":
            return bool(dget(inputs, "mcp.servers") or dget(fx, "mcp.url")), "an MCP upstream"
        if name == "mcp_local_public":
            return bool(dget(fx, "mcp.url")), "local MCP server via tunnel (network.allow_public_tunnels)"
        if name == "hotel":
            return bool(dget(fx, "hotel.base_url")), "Hotel API via tunnel (network.allow_public_tunnels)"
        return False, f"unknown fixture {name}"
    if n.startswith("tool."):
        t = n.split(".", 1)[1]
        found = shutil.which(t) or (Path.home() / ".local/bin" / t).exists()
        return bool(found), f"tool {t}"
    if n.startswith("feature."):
        return bool(dget(inputs, "features." + n.split(".", 1)[1])), f"input features.{n.split('.', 1)[1]}: true"
    if n.startswith("mode."):
        return dget(inputs, "install.mode") == n.split(".", 1)[1], f"install mode {n.split('.', 1)[1]}"
    v = dget(inputs, n)
    return (v not in (None, "", [], {}, False)), f"input {n}"


def skip_verdict(need):
    if need.startswith("feature."):
        return "SKIPPED-flag"
    if need.startswith("mode."):
        return "SKIPPED-mode"
    return "SKIPPED-input"


# ----------------------------------------------------------------------------- results/state
def results(run_dir):
    out = {}
    p = Path(run_dir) / "results.jsonl"
    if p.exists():
        for line in p.read_text().splitlines():
            if line.strip():
                r = json.loads(line)
                out[r["id"]] = r          # last verdict wins
    return out


def in_scope(case, inputs):
    inc = dget(inputs, "scope.include") or []
    exc = dget(inputs, "scope.exclude") or []
    keys = {case["id"], case["phase"]}
    if inc and not keys & set(map(str, inc)):
        return False
    if keys & set(map(str, exc)):
        return False
    return True


def marker(run_dir, cid, event, text=""):
    with open(Path(run_dir) / "timeline.jsonl", "a") as f:
        f.write(json.dumps({"t": round(time.time(), 3), "id": cid, "event": event, "text": text}) + "\n")


def append_result(run_dir, rec):
    rec["t"] = round(time.time(), 3)
    with open(Path(run_dir) / "results.jsonl", "a") as f:
        f.write(json.dumps(rec) + "\n")
    marker(run_dir, rec["id"], rec["verdict"], rec.get("title", ""))


# ----------------------------------------------------------------------------- commands
def cmd_init(a):
    src = Path(a.inputs).expanduser()
    if not src.exists():
        die(f"inputs file not found: {src}")
    if src.stat().st_mode & 0o077:
        print(f"WARNING: {src} is readable by others; run: chmod 600 {src}", file=sys.stderr)
    inputs = yaml.safe_load(src.read_text()) or {}
    for req in ("build_link", "colima.profile", "output.video_path"):
        if not dget(inputs, req):
            die(f"missing required input: {req}")

    det = detect_link(inputs["build_link"])
    inst = {"mode": det["mode"]}
    if det["mode"] == "release":
        method = inputs.get("install_method") or det.get("method") or "quick-start"
        if method not in ("quick-start", "guided"):
            die(f"install_method must be quick-start or guided, not {method!r}")
        inst.update(version=det["version"], cluster="amp-local", method=method,
                    quickstart_image=f"ghcr.io/wso2/amp-quick-start:v{det['version']}")
    elif det["mode"] == "source":
        inst.update(repo=det["repo"], ref_kind=det["ref_kind"], ref=det["ref"], cluster="openchoreo-local-setup")
    else:
        inst.update(url=det["url"], cluster=None)
    inputs["install"] = inst
    inputs["urls"] = {**urls_for(det["mode"]), **(inputs.get("urls") or {})}

    # defaults
    defaults = {
        "colima.existing_running": "ask", "colima.if_profile_exists": "ask",
        "colima.cpu": 8, "colima.memory": 14, "colima.disk": 80,
        "record.display": 0, "record.fps": 10, "teardown": "keep", "max_hours": 24,
        "network.allow_public_tunnels": False, "features.self_hosted_gateways": False,
    }
    for k, v in defaults.items():
        if dget(inputs, k) is None:
            dset(inputs, k, v)
    if not dget(inputs, "mcp.servers"):
        dset(inputs, "mcp.servers", [{"name": "everything", "url": DEFAULT_MCP, "headers": {}}])

    video = Path(dget(inputs, "output.video_path")).expanduser().resolve()
    run_id = dt.datetime.now().strftime("%Y%m%d-%H%M%S")
    run_dir = Path(dget(inputs, "output.report_dir") or video.parent / f"amp-e2e-{run_id}").expanduser().resolve()
    for sub in ("logs", "evidence", "video", "diag", "fixtures"):
        (run_dir / sub).mkdir(parents=True, exist_ok=True)
    dset(inputs, "output.video_path", str(video))
    dset(inputs, "output.report_dir", str(run_dir))
    inputs["run_id"] = run_id

    save_json(run_dir / "inputs.resolved.json", inputs, private=True)
    secrets = sorted(set(s for s in walk_secrets(inputs) if len(s) >= 4))
    (run_dir / ".secrets").write_text("\n".join(secrets) + ("\n" if secrets else ""))
    os.chmod(run_dir / ".secrets", 0o600)
    save_json(run_dir / "state.json", {"run_id": run_id, "started": time.time(), "resources": {},
                                       "phase0": {}, "sessions": []})

    # what would be skipped (fixtures not known yet → treat as unknown, not skipped)
    cases, _ = load_catalog()
    skips = {}
    for c in cases:
        if not in_scope(c, inputs):
            continue
        for n in c.get("needs") or []:
            if any(x.startswith("fixture.") or x.startswith("tool.") for x in n.split("|")):
                continue
            ok, why = need_ok(n, inputs, {})
            if not ok:
                skips.setdefault(why, []).append(c["id"])
                break
    print(json.dumps({"run_dir": str(run_dir), "install": inst, "urls": inputs["urls"],
                      "cases_total": len(cases),
                      "cases_in_scope": sum(1 for c in cases if in_scope(c, inputs)),
                      "will_skip_for_missing_input": skips}, indent=2))


def cmd_validate(_a):
    cases, phases = load_catalog()
    ids, errs = {}, []
    for c in cases:
        for f in ("id", "title", "mode", "steps", "expect"):
            if not c.get(f):
                errs.append(f"{c.get('id', '?')} ({c['_file']}): missing {f}")
        if c["id"] in ids:
            errs.append(f"duplicate id {c['id']} in {c['_file']} and {ids[c['id']]}")
        ids[c["id"]] = c["_file"]
        if c["phase"] not in PHASES:
            errs.append(f"{c['id']}: bad phase {c['phase']}")
        if c.get("mode") not in ("UI", "UI+CLI", "CLI"):
            errs.append(f"{c['id']}: bad mode {c.get('mode')}")
    order = {c["id"]: c["_order"] for c in cases}
    for c in cases:
        for d in c.get("depends") or []:
            if d not in ids:
                errs.append(f"{c['id']}: depends on unknown {d}")
            elif order[d] > c["_order"]:
                errs.append(f"{c['id']}: depends on {d}, which runs later")
    # routes
    known_routes = set()
    if COVERAGE_DOC.exists():
        doc = yaml.safe_load(COVERAGE_DOC.read_text()) or {}
        known_routes = {r["key"] for r in doc.get("routes", [])}
    for c in cases:
        for r in c.get("routes") or []:
            if known_routes and r not in known_routes:
                errs.append(f"{c['id']}: unknown route key {r}")
    print(f"{len(cases)} cases in {len(phases)} phase files")
    if errs:
        print("\n".join(errs))
        sys.exit(1)
    print("catalog OK")


def _fixtures(run_dir):
    return load_json(Path(run_dir) / "fixtures" / "fixtures.json", {}) or {}


def cmd_plan(a):
    inputs = load_json(Path(a.run_dir) / "inputs.resolved.json")
    fx = _fixtures(a.run_dir)
    res = results(a.run_dir)
    cases, _ = load_catalog(a.run_dir)
    for c in cases:
        status = res.get(c["id"], {}).get("verdict", "")
        if not in_scope(c, inputs):
            status = status or "out-of-scope"
        else:
            for n in c.get("needs") or []:
                ok, why = need_ok(n, inputs, fx)
                if not ok:
                    status = status or f"will skip ({why})"
                    break
        print(f"{c['phase']}  {c['id']:<12} {c['mode']:<7} {status:<40} {c['title']}")


def cmd_next(a):
    run_dir = Path(a.run_dir)
    inputs = load_json(run_dir / "inputs.resolved.json")
    fx = _fixtures(run_dir)
    cases, _ = load_catalog(run_dir)
    while True:
        res = results(run_dir)
        for c in cases:
            if c["id"] in res or not in_scope(c, inputs):
                continue
            missing = None
            for n in c.get("needs") or []:
                ok, why = need_ok(n, inputs, fx)
                if not ok:
                    missing = (n, why)
                    break
            if missing:
                append_result(run_dir, {"id": c["id"], "title": c["title"], "phase": c["phase"],
                                        "verdict": skip_verdict(missing[0]), "note": f"needs {missing[1]}"})
                break  # re-scan with updated results
            deps = {d: res.get(d, {}).get("verdict", "NOT-RUN") for d in c.get("depends") or []}
            st = load_json(run_dir / "state.json")
            st["cursor"] = c["id"]
            save_json(run_dir / "state.json", st)
            out = {k: v for k, v in c.items() if not k.startswith("_")}
            out["dependency_verdicts"] = deps
            out["deps_need_seeding"] = [d for d, v in deps.items() if v not in ("PASS", "FLAKY")]
            print(json.dumps(out, indent=2))
            return
        else:
            print(json.dumps({"done": True}))
            return


def cmd_result(a):
    if a.verdict not in VERDICTS:
        die(f"verdict must be one of {sorted(VERDICTS)}")
    cases, _ = load_catalog(a.run_dir)
    c = next((x for x in cases if x["id"] == a.id), None)
    if not c:
        die(f"unknown case id {a.id}")
    rec = {"id": a.id, "title": c["title"], "phase": c["phase"], "verdict": a.verdict,
           "step": a.step, "expected": a.expected, "actual": a.actual, "note": a.note,
           "evidence": a.evidence or [], "classification_reason": a.why}
    append_result(a.run_dir, {k: v for k, v in rec.items() if v not in (None, "", [])})
    print(f"recorded {a.id} {a.verdict}")


def cmd_get(a):
    inputs = load_json(Path(a.run_dir) / "inputs.resolved.json")
    v = dget(inputs, a.key)
    print(json.dumps(v) if isinstance(v, (dict, list)) else ("" if v is None else v))


def cmd_state(a):
    p = Path(a.run_dir) / "state.json"
    st = load_json(p)
    if a.op == "get":
        v = dget(st, a.args[0]) if a.args else st
        print(json.dumps(v, indent=2) if isinstance(v, (dict, list)) else v)
    else:
        for kv in a.args:
            k, v = kv.split("=", 1)
            try:
                v = json.loads(v)
            except ValueError:
                pass
            dset(st, k, v)
        save_json(p, st)
        print("ok")


def cmd_coverage(a):
    run_dir = Path(a.run_dir)
    console = run_dir / "ref" / "console"
    if not console.exists():
        die(f"{console} missing — run scripts/refsrc.sh first")
    out = subprocess.run(["node", str(SKILL / "scripts" / "routes.mjs"), str(console)],
                         capture_output=True, text=True)
    if out.returncode != 0:
        die("routes.mjs failed: " + out.stderr)
    code = json.loads(out.stdout)
    cases, _ = load_catalog()
    covered = {r for c in cases for r in (c.get("routes") or [])}
    doc = yaml.safe_load(COVERAGE_DOC.read_text()) if COVERAGE_DOC.exists() else {}
    declared = {r["key"]: r for r in (doc or {}).get("routes", [])}
    covered |= {k for k, r in declared.items() if r.get("status") in ("unrouted", "redirect", "parent")}
    known_literals = set((doc or {}).get("literals", []))
    gaps = [r for r in code["routes"] if r["key"] not in covered]
    new_literals = [l for l in code["literalPaths"] if l not in known_literals]
    stale = sorted(set(declared) - {r["key"] for r in code["routes"]})

    gen = []
    for g in gaps:
        gen.append({
            "id": f"X.{g['key']}", "phase": "PX", "mode": "UI", "title": f"Exploratory: {g['path']}",
            "routes": [g["key"]], "needs": [], "depends": [], "catalog_gap": True,
            "steps": [f"Open {g['path']} (fill params from state.json resources; if none fit, create the "
                      "minimum parent resources).",
                      "read_page (interactive): list every button, tab, menu item, field.",
                      "Exercise each control: open every tab/drawer/dialog; submit forms with valid data; "
                      "cancel destructive confirmations unless the resource is disposable."],
            "expect": ["Page renders without console errors or 5xx responses",
                       "Every control does what its label says; no dead buttons"],
        })
    for l in new_literals:
        gen.append({
            "id": f"X.literal:{l}", "phase": "PX", "mode": "UI", "title": f"Exploratory literal route: {l}",
            "routes": [], "needs": [], "depends": [], "catalog_gap": True,
            "steps": [f"Find where `<Route path=\"{l}\">` is mounted in {console} (grep), open it in the console, "
                      "and exercise it as for any exploratory case."],
            "expect": ["Renders or redirects as the code intends"],
        })
    gen_file = run_dir / "generated-cases.yaml"
    if not gen and gen_file.exists():
        gen_file.unlink()
    if gen:
        gen_file.write_text(yaml.safe_dump({"phase": "PX", "title": "Exploratory (catalog gaps)",
                                                                      "cases": gen}, sort_keys=False))
    rep = {"routes_in_code": len(code["routes"]), "route_gaps": [g["key"] for g in gaps],
           "new_literal_paths": new_literals, "stale_catalog_routes": stale,
           "exploratory_cases_generated": len(gen)}
    save_json(run_dir / "coverage-gate.json", rep)
    print(json.dumps(rep, indent=2))


def cmd_routes_doc(a):
    console = Path(a.console).expanduser()
    out = subprocess.run(["node", str(SKILL / "scripts" / "routes.mjs"), str(console)], capture_output=True, text=True)
    if out.returncode != 0:
        die(out.stderr)
    code = json.loads(out.stdout)
    cases, _ = load_catalog()
    by_route = {}
    for c in cases:
        for r in c.get("routes") or []:
            by_route.setdefault(r, []).append(c["id"])
    old = yaml.safe_load(COVERAGE_DOC.read_text()) if COVERAGE_DOC.exists() else {}
    old_status = {r["key"]: r for r in (old or {}).get("routes", [])}
    routes = []
    for r in code["routes"]:
        prev = old_status.get(r["key"], {})
        status = prev.get("status") or "mounted"
        entry = {"key": r["key"], "path": r["path"], "status": status, "cases": by_route.get(r["key"], [])}
        if prev.get("note"):
            entry["note"] = prev["note"]
        routes.append(entry)
    doc = {"source": a.source or "", "routes": routes, "literals": code["literalPaths"]}
    COVERAGE_DOC.write_text(LICENSE_HEADER
                            + "\n# Generated by `amp.py routes-doc`; `status`/`note` are kept across regenerations.\n"
                            + yaml.safe_dump(doc, sort_keys=False, width=140))
    uncovered = [r["key"] for r in routes if not r["cases"] and r["status"] == "mounted"]
    print(f"{len(routes)} routes; uncovered mounted routes: {uncovered or 'none'}")


def cmd_summary(a):
    res = results(a.run_dir)
    counts = {}
    for r in res.values():
        counts[r["verdict"]] = counts.get(r["verdict"], 0) + 1
    st = load_json(Path(a.run_dir) / "state.json")
    print(json.dumps({"cursor": st.get("cursor"), "done": len(res), "by_verdict": counts}, indent=2))


def main():
    ap = argparse.ArgumentParser()
    sp = ap.add_subparsers(dest="cmd", required=True)
    p = sp.add_parser("init"); p.add_argument("inputs"); p.set_defaults(f=cmd_init)
    p = sp.add_parser("validate"); p.set_defaults(f=cmd_validate)
    p = sp.add_parser("plan"); p.add_argument("run_dir"); p.set_defaults(f=cmd_plan)
    p = sp.add_parser("next"); p.add_argument("run_dir"); p.set_defaults(f=cmd_next)
    p = sp.add_parser("result"); p.add_argument("run_dir"); p.add_argument("id"); p.add_argument("verdict")
    for o in ("step", "expected", "actual", "note", "why"):
        p.add_argument(f"--{o}")
    p.add_argument("--evidence", nargs="*"); p.set_defaults(f=cmd_result)
    p = sp.add_parser("get"); p.add_argument("run_dir"); p.add_argument("key"); p.set_defaults(f=cmd_get)
    p = sp.add_parser("state"); p.add_argument("run_dir"); p.add_argument("op", choices=["get", "set"])
    p.add_argument("args", nargs="*"); p.set_defaults(f=cmd_state)
    p = sp.add_parser("coverage"); p.add_argument("run_dir"); p.set_defaults(f=cmd_coverage)
    p = sp.add_parser("routes-doc"); p.add_argument("console"); p.add_argument("--source"); p.set_defaults(f=cmd_routes_doc)
    p = sp.add_parser("summary"); p.add_argument("run_dir"); p.set_defaults(f=cmd_summary)
    a = ap.parse_args()
    a.f(a)


if __name__ == "__main__":
    main()
