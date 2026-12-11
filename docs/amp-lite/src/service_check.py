#!/usr/bin/env python3
"""Check that the architecture diagram names every Compose service and module.

Usage: python3 service_check.py <repo root> [<architecture_gen.py>]
The services are those of deployments/standalone/docker-compose*.yml, the
modules those modules/all links into amp (their manifest Name). Each must
appear in the generator's text as a whole word, in any case (the ClickHouse
box names the clickhouse service). The other way round, every lowercase name
the generator sets in bold (<b>amp-api</b>) must be a service or a module.
"""
import glob
import os
import re
import sys

REPO = sys.argv[1]
SVC = os.path.join(REPO, "agent-manager-service")
GEN = sys.argv[2] if len(sys.argv) > 2 else os.path.join(os.path.dirname(os.path.abspath(__file__)), "architecture_gen.py")


def compose_services(path):
    """The keys of a Compose file's top-level services: mapping."""
    names, inside, indent = [], False, None
    for line in open(path):
        if not line.strip() or line.lstrip().startswith("#"):
            continue
        if not line[0].isspace():
            inside = line.rstrip() == "services:"
            indent = None
            continue
        if not inside:
            continue
        width = len(line) - len(line.lstrip())
        if indent is None:
            indent = width
        if width == indent:
            m = re.match(r"\s*([A-Za-z0-9._-]+):", line)
            if m:
                names.append(m.group(1))
    return names


def go_files(directory):
    return [f for f in glob.glob(os.path.join(directory, "*.go")) if not f.endswith("_test.go")]


def module_name(directory):
    """The value of the package's Name constant, following one Name = pkg.Const."""
    for f in go_files(directory):
        src = open(f).read()
        m = re.search(r'^\s*(?:const\s+)?Name\s*=\s*"([a-z0-9-]+)"', src, re.M)
        if m:
            return m.group(1)
        m = re.search(r"^\s*(?:const\s+)?Name\s*=\s*(\w+)\.(\w+)", src, re.M)
        if m:
            imp = re.search(r'"github\.com/wso2/agent-manager/agent-manager-service/([\w/]*\b%s)"' % m.group(1), src)
            if imp:
                for g in go_files(os.path.join(SVC, imp.group(1))):
                    c = re.search(r'^\s*(?:const\s+)?%s\s*=\s*"([a-z0-9-]+)"' % m.group(2), open(g).read(), re.M)
                    if c:
                        return c.group(1)
    sys.exit(f"architecture: no Name constant in {os.path.relpath(directory, REPO)}")


services = {s for f in sorted(glob.glob(os.path.join(REPO, "deployments/standalone/docker-compose*.yml")))
            for s in compose_services(f)}
linked = re.findall(r'"github\.com/wso2/agent-manager/agent-manager-service/(modules/\w+)"',
                    open(os.path.join(SVC, "modules/all/all.go")).read())
modules = {module_name(os.path.join(SVC, d)) for d in linked}
if not services or not modules:
    sys.exit("architecture: found no Compose services or no modules")

text = open(GEN).read()
lower = text.lower()


def named(name):
    return re.search(r"(?<![\w-])%s(?![\w-])" % re.escape(name.lower()), lower) is not None


missing = sorted(n for n in services | modules if not named(n))
unknown = sorted(set(re.findall(r"<b>([a-z][a-z0-9-]*)</b>", text)) - services - modules)
for name in missing:
    kind = "Compose service" if name in services else "module"
    print(f"architecture: the diagram never names the {kind} {name}", file=sys.stderr)
for name in unknown:
    print(f"architecture: the diagram names {name}, which is no Compose service or module", file=sys.stderr)
if missing or unknown:
    sys.exit(1)
print(f"The architecture diagram names all {len(services)} Compose services and {len(modules)} modules")
