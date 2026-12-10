#!/usr/bin/env python3
"""Check that the data-model diagram shows every table of the schema, and no other.

Usage: python3 table_check.py <repo root>
The tables are those of the core's and every module's schema YAML, plus the
migration runner's own table (internal/migrate, not in the YAML). The diagram's
tables are what data_model_gen.py --tables prints.
"""
import glob
import os
import re
import subprocess
import sys

from er_gen import parse

SRC = os.path.dirname(os.path.abspath(__file__))
SVC = os.path.join(sys.argv[1], "agent-manager-service")

files = sorted(glob.glob(os.path.join(SVC, "db_migrations/schema/*.yaml"))
               + glob.glob(os.path.join(SVC, "modules/*/schema/*.yaml")))
schema = {t["name"] for f in files for t in parse(f)}
runner = re.search(r'^const Table = "(\w+)"', open(os.path.join(SVC, "internal/migrate/migrate.go")).read(), re.M)
schema.add(runner.group(1))

shown = set(subprocess.run([sys.executable, os.path.join(SRC, "data_model_gen.py"), "--tables"],
                           check=True, capture_output=True, text=True).stdout.split())

missing, unknown = sorted(schema - shown), sorted(shown - schema)
for name in missing:
    print(f"data-model: no card shows the table {name}", file=sys.stderr)
for name in unknown:
    print(f"data-model: a card shows {name}, which no schema has", file=sys.stderr)
if missing or unknown:
    sys.exit(1)
print(f"The data model shows all {len(schema)} tables")
