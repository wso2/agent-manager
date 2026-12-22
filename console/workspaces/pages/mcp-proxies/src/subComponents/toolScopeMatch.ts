/**
 * Copyright (c) 2026, WSO2 LLC. (https://www.wso2.com).
 *
 * WSO2 LLC. licenses this file to you under the Apache License,
 * Version 2.0 (the "License"); you may not use this file except
 * in compliance with the License. You may obtain a copy of the License at
 *
 * http://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing,
 * software distributed under the License is distributed on an
 * "AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY
 * KIND, either express or implied. See the License for the
 * specific language governing permissions and limitations
 * under the License.
 */

import type { ToolScopeMatch } from "@agent-management-platform/types";

/** A tool row as the Security tab edits it: its scopes and whether any one of them is enough. */
export type ToolScopeMatchRow = {
  tool: string;
  scopes: readonly unknown[];
  match: ToolScopeMatch;
};

/**
 * The identity.toolScopeMatch a Save sends: the rows set to "any" that have two or more scopes
 * ("all" is the default, and with one scope the two are the same). While the endpoint's tool list
 * is not known yet (discovery has not finished), the stored "any" entries of tools it does not list
 * are kept too, so a Save then does not drop them. Once the list is known, an entry for a tool the
 * endpoint no longer has is dropped: it cannot be seen or changed here, and would otherwise apply
 * again to a later tool of the same name. Undefined when no tool needs only one scope.
 */
export function toolScopeMatchFor(
  rows: readonly ToolScopeMatchRow[],
  stored: Readonly<Record<string, ToolScopeMatch>>,
  toolsKnown: boolean,
): Record<string, ToolScopeMatch> | undefined {
  const listed = new Set(rows.map((row) => row.tool));
  // Null prototype, so a tool named "__proto__" is an own key, not the prototype setter.
  const out: Record<string, ToolScopeMatch> = Object.create(null);
  if (!toolsKnown) {
    for (const [tool, match] of Object.entries(stored)) {
      if (!listed.has(tool) && match === "any") out[tool] = match;
    }
  }
  for (const row of rows) {
    if (row.match === "any" && row.scopes.length > 1) out[row.tool] = "any";
  }
  return Object.keys(out).length > 0 ? out : undefined;
}
