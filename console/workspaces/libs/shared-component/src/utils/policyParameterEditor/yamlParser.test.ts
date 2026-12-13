/**
 * Copyright (c) 2026, Choreo Labs LLC. (https://choreolabs.com).
 *
 * Choreo Labs LLC licenses this file to you under the Apache License,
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

import { describe, expect, it } from "vitest";
import { parsePolicyYaml } from "./yamlParser";

describe("parsePolicyYaml", () => {
  it("parses a full policy definition", () => {
    const policy = parsePolicyYaml(`
name: rate-limit
version: 1.0.0
description: Limits requests
parameters:
  type: object
  required: [limit]
  properties:
    limit:
      type: integer
      minimum: 1
systemParameters:
  type: object
  properties:
    store:
      type: string
`);
    expect(policy).toEqual({
      name: "rate-limit",
      version: "1.0.0",
      description: "Limits requests",
      parameters: {
        type: "object",
        required: ["limit"],
        properties: { limit: { type: "integer", minimum: 1 } },
      },
      systemParameters: { type: "object", properties: { store: { type: "string" } } },
    });
  });

  it("defaults description and schemas when absent or malformed", () => {
    const policy = parsePolicyYaml("name: p\nversion: '2'\ndescription: 5\nparameters: oops\n");
    expect(policy).toEqual({
      name: "p",
      version: "2",
      description: "",
      parameters: { type: "object", properties: {} },
      systemParameters: { type: "object", properties: {} },
    });
  });

  it.each([
    ["an empty document", "", "Policy definition YAML must be an object"],
    ["a scalar", "just text", "Policy definition YAML must be an object"],
    ["a list", "- a\n- b", "Policy definition YAML must be an object"],
    ["a missing name", "version: 1.0.0", "Policy definition must have a name"],
    ["a numeric name", "name: 5\nversion: 1.0.0", "Policy definition must have a name"],
    ["a missing version", "name: p", "Policy definition must have a version. eg: 1.0.0"],
    ["a numeric version", "name: p\nversion: 1", "Policy definition must have a version. eg: 1.0.0"],
  ])("rejects %s", (_label, input, message) => {
    expect(() => parsePolicyYaml(input)).toThrow(message);
  });

  it("surfaces YAML syntax errors", () => {
    expect(() => parsePolicyYaml("name: [unclosed")).toThrow();
  });
});
