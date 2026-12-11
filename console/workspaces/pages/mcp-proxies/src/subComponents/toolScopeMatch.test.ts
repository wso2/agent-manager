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

import { describe, expect, it } from "vitest";
import { toolScopeMatchFor } from "./toolScopeMatch";

describe("toolScopeMatchFor", () => {
  it("keeps only tools set to any that have two or more scopes", () => {
    expect(
      toolScopeMatchFor(
        [
          { tool: "get_repo", scopes: ["read", "admin"], match: "any" },
          { tool: "delete_repo", scopes: ["admin"], match: "any" },
          { tool: "list_repos", scopes: ["read", "admin"], match: "all" },
        ],
        {},
        true,
      ),
    ).toEqual({ get_repo: "any" });
  });

  it("is undefined when every tool needs all its scopes", () => {
    expect(
      toolScopeMatchFor(
        [{ tool: "get_repo", scopes: ["read", "admin"], match: "all" }],
        { get_repo: "any" },
        true,
      ),
    ).toBeUndefined();
  });

  it("keeps stored entries for unlisted tools while discovery has not finished", () => {
    expect(toolScopeMatchFor([], { undiscovered: "any" }, false)).toEqual({ undiscovered: "any" });
  });

  it("drops stored entries for tools the endpoint no longer has once its tools are known", () => {
    expect(
      toolScopeMatchFor(
        [{ tool: "get_repo", scopes: ["read", "admin"], match: "any" }],
        { removed_tool: "any", get_repo: "any" },
        true,
      ),
    ).toEqual({ get_repo: "any" });
  });

  it("keeps a tool named __proto__", () => {
    const stored = JSON.parse('{"__proto__": "any"}') as Record<string, "any">;
    const out = toolScopeMatchFor([], stored, false);
    expect(JSON.parse(JSON.stringify(out))).toEqual(JSON.parse('{"__proto__": "any"}'));
    expect(Object.keys(out ?? {})).toEqual(["__proto__"]);
  });
});
