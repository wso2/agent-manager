#!/usr/bin/env node
/**
 * Copyright (c) 2026, Choreo Labs LLC. (https://choreolabs.com).
 *
 * Choreo Labs licenses this file to you under the Apache License,
 * Version 2.0 (the "License"); you may not use this file except
 * in compliance with the License.
 * You may obtain a copy of the License at
 *
 * http://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing,
 * software distributed under the License is distributed on an
 * "AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY
 * KIND, either express or implied.  See the License for the
 * specific language governing permissions and limitations
 * under the License.
 */
// Coverage gate, route level.
// Usage: node routes.mjs <console-dir> [route-coverage.yaml]
//   <console-dir> = the `console/` folder of the installed commit/tag.
// Prints JSON: { routes: [{key, path}], literalPaths: [...], unmapped: [...], stale: [...] }
// - routes: every route in libs/types/src/routes/routes.map.ts, flattened to full paths.
// - literalPaths: string-literal <Route path="..."> found in any .tsx (routes not in the map).
// - unmapped / stale: only when a coverage file is given: keys present in code but absent from the
//   coverage file (catalog gaps), and keys in the coverage file that no longer exist.
import { readFileSync, readdirSync, statSync, writeFileSync, mkdtempSync } from "node:fs";
import { join } from "node:path";
import { tmpdir } from "node:os";
import { pathToFileURL } from "node:url";

const [consoleDir, coverageFile] = process.argv.slice(2);
if (!consoleDir) {
  console.error("usage: node routes.mjs <console-dir> [route-coverage.yaml]");
  process.exit(2);
}

// 1. Evaluate the routes map object literal (it only has a type import).
const mapFile = join(consoleDir, "workspaces/libs/types/src/routes/routes.map.ts");
let src = readFileSync(mapFile, "utf8")
  .replace(/^import[^;]*;\s*$/gm, "")
  .replace(/:\s*AppRoute\s*=/g, " =")
  .replace(/\bas\s+const\b/g, "")
  .replace(/\bsatisfies\s+\w+/g, "");
const dir = mkdtempSync(join(tmpdir(), "amp-routes-"));
const mod = join(dir, "routes.map.mjs");
writeFileSync(mod, src);
const m = await import(pathToFileURL(mod).href);
const root = m.rootRouteMap ?? Object.values(m).find((v) => v && typeof v === "object" && "children" in v);

const routes = [];
function walk(node, key, base) {
  const p = node.path ?? "";
  const full = p.startsWith("/") ? p : base ? (p ? `${base.replace(/\/$/, "")}/${p}` : base) : p;
  if (key) routes.push({ key, path: full || "/" });
  for (const [k, child] of Object.entries(node.children ?? {})) walk(child, key ? `${key}.${k}` : k, full);
}
walk(root, "", "");

// 2. Literal paths in any <Route path="..."> (legacy redirects, nested page routes not in the map).
const literal = new Set();
function scan(d) {
  for (const f of readdirSync(d)) {
    if (f === "node_modules" || f.startsWith(".")) continue;
    const p = join(d, f);
    const s = statSync(p);
    if (s.isDirectory()) scan(p);
    else if (/\.tsx$/.test(f) && !/\.test\.tsx$/.test(f)) {
      for (const mm of readFileSync(p, "utf8").matchAll(/<Route[^>]*?\spath=\{?["'`]([^"'`]+)["'`]/g)) literal.add(mm[1]);
    }
  }
}
scan(join(consoleDir, "workspaces"));

const out = { routes, literalPaths: [...literal].sort() };

// 3. Compare with the coverage file (simple line parse: lines like `  - key: org.gateways.view`).
if (coverageFile) {
  const covered = new Set(
    [...readFileSync(coverageFile, "utf8").matchAll(/^\s*-?\s*key:\s*["']?([\w.:-]+)["']?/gm)].map((x) => x[1]),
  );
  const coveredLiterals = new Set(
    [...readFileSync(coverageFile, "utf8").matchAll(/^\s*-?\s*literal:\s*["']([^"']+)["']/gm)].map((x) => x[1]),
  );
  const keys = new Set(routes.map((r) => r.key));
  out.unmapped = [
    ...routes.filter((r) => !covered.has(r.key)).map((r) => ({ kind: "route", key: r.key, path: r.path })),
    ...out.literalPaths.filter((l) => !coveredLiterals.has(l)).map((l) => ({ kind: "literal", path: l })),
  ];
  out.stale = [...covered].filter((k) => !keys.has(k));
}
console.log(JSON.stringify(out, null, 2));
