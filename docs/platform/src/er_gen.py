#!/usr/bin/env python3
"""Render the core tables of db_migrations/schema/001_baseline.yaml as a Mermaid ER diagram.

Usage: python3 er_gen.py <001_baseline.yaml> <out.md>
Module tables (mod_<module>_<table>) come from each module's own migrations; database-schema.md lists them.
Parses only the flow-style subset 001_baseline.yaml uses, so it needs no YAML library.
"""
import re
import sys


def flow(s):
    """Parse '{a: b, c: [x, y]}' into a dict of strings and lists."""
    out = {}
    for k, v in re.findall(r"(\w+):\s*(\[[^\]]*\]|[^,}]+)", s.strip()[1:-1]):
        v = v.strip()
        out[k] = [x.strip() for x in v[1:-1].split(",") if x.strip()] if v.startswith("[") else v.strip("'\"")
    return out


def parse(path):
    """Return the tables of a schema YAML file: name, cols, pk and fks of each."""
    tables, cur, section = [], None, None
    for line in open(path):
        m = re.match(r"^  - name: (\w+)", line)
        if m:
            cur = dict(name=m.group(1), cols=[], pk=[], unique=[], fks=[])
            tables.append(cur)
            section = None
            continue
        if cur is None:
            continue
        m = re.match(r"^    (\w+):(.*)$", line)
        if m:
            section, rest = m.group(1), m.group(2).strip()
            if section == "primary_key":
                cur["pk"] = [x.strip() for x in rest.strip("[]").split(",")]
            elif section == "unique":
                cur["unique"] = [set(x.strip() for x in group.split(","))
                                 for group in re.findall(r"\[([^\[\]]+)\]", rest)]
            continue
        m = re.match(r"^      - (\{.*\})\s*$", line)
        if m and section == "columns":
            cur["cols"].append(flow(m.group(1)))
        elif m and section == "foreign_keys":
            cur["fks"].append(flow(m.group(1)))
    return tables


def main(src, out):
    core = parse(src)
    names = {t["name"] for t in core}
    lines = ["erDiagram"]
    for t in core:
        fkcols = {c for fk in t["fks"] for c in fk["columns"]}
        lines.append(f"    {t['name']} {{")
        for c in t["cols"]:
            keys = [k for k, on in (("PK", c["name"] in t["pk"]), ("FK", c["name"] in fkcols)) if on]
            null = ' "nullable"' if c.get("nullable") == "true" else ""
            lines.append(f"        {c['type']} {c['name']}{' ' + ','.join(keys) if keys else ''}{null}")
        lines.append("    }")
    seen = set()
    for t in core:
        for fk in t["fks"]:
            ref = fk["references"]
            if ref not in names or (ref, t["name"]) in seen:
                continue
            seen.add((ref, t["name"]))
            label = "owns" if fk.get("on_delete") == "cascade" else "has"
            fkcols = set(fk["columns"])
            at_most_one = any(key <= fkcols for key in t["unique"] + [set(t["pk"])])
            child = "o|" if at_most_one else "o{"
            lines.append(f"    {ref} ||--{child} {t['name']} : {label}")

    doc = f"""# Database ER diagram

Core tables of AMP 2.x, rendered from [`db_migrations/schema/001_baseline.yaml`](../db_migrations/schema/001_baseline.yaml) by `docs/platform/src/er_gen.py` (run through `docs/platform/src/render.sh`). "owns" means the child is deleted with its parent.

Module tables (`mod_<module>_<table>`, such as the AI Gateway's), column rules and decisions are in the [AMP 2.x database schema](../../docs/platform/database-schema.md).

```mermaid
{chr(10).join(lines)}
```
"""
    open(out, "w").write(doc)
    print(f"{len(core)} core tables")


if __name__ == "__main__":
    main(sys.argv[1], sys.argv[2])
