/**
 * Copyright (c) 2026, WSO2 LLC. (https://www.wso2.com).
 *
 * WSO2 LLC. licenses this file to you under the Apache License,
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
import { logsPlugin } from "./plugin";

describe("logsPlugin", () => {
  it("owns the org-wide Logs menu item, locked, with a coming-soon page behind it", () => {
    const byId = Object.fromEntries(logsPlugin.contributions.map((c) => [c.id, c]));
    expect(byId["org-coming-soon-nav"]).toMatchObject({
      type: "nav-item",
      level: "org",
      section: "observability",
      label: "Logs",
      locked: true,
      route: { path: "/org/:orgId/logs" },
    });
    expect(byId["org-coming-soon-page"]).toMatchObject({
      type: "route",
      level: "org",
      path: "/org/:orgId/logs",
    });
  });
});
