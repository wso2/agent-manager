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

import { describe, expect, it } from "vitest";
import { createAgentSchema } from "./schema";

const validA2AForm = {
  deploymentType: "new",
  name: "trip-planner",
  displayName: "Trip Planner",
  repositoryUrl: "https://github.com/example/a2a-agent",
  branch: "main",
  appPath: "/",
  language: "python",
  languageVersion: "3.11",
  runCommand: "python main.py",
  interfaceType: "A2A",
  port: 9099,
  env: [],
  files: [],
  enableAutoInstrumentation: true,
};

const basePathIssue = (basePath: string) =>
  createAgentSchema
    .safeParse({ ...validA2AForm, basePath })
    .error?.issues.find((issue) => issue.path[0] === "basePath")?.message;

// The gateway refuses a route prefix that is not canonical, so the form says so
// before the API has to.
describe("createAgentSchema base path for an A2A agent", () => {
  it.each(["", "/", "/v1", "/a2a/v1"])("accepts %j", (basePath) => {
    expect(basePathIssue(basePath)).toBeUndefined();
  });

  it.each(["/v1/", "//v1", "/a//b", "/./v1"])("refuses %j", (basePath) => {
    expect(basePathIssue(basePath)).toBeDefined();
  });

  // "/v1/" is already refused by the field's own character rule; these pass it
  // and need the A2A rule.
  it.each(["//v1", "/a//b", "/./v1"])("explains why %j is refused", (basePath) => {
    expect(basePathIssue(basePath)).toBe(
      "Base path must not end with / or contain empty or '.' segments",
    );
  });
});
