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
import {
  DEFAULT_ENDPOINT_SECURITY,
  mcpProxyUrl,
  newProxyEndpoint,
  placementStatusColor,
  placementStatusLabel,
} from "./mcpEndpoints";

describe("newProxyEndpoint", () => {
  it("serves the proxy on the picked gateways with the default security", () => {
    expect(newProxyEndpoint(["gw-1"])).toEqual({
      id: "endpoint-1",
      security: DEFAULT_ENDPOINT_SECURITY,
      gateways: ["gw-1"],
    });
  });
});

describe("placementStatusColor", () => {
  it("tells deployed, failed and in-flight apart", () => {
    expect(placementStatusColor("DEPLOYED")).toBe("success");
    expect(placementStatusColor("FAILED")).toBe("error");
    expect(placementStatusColor("DEPLOYING")).toBe("info");
    expect(placementStatusColor("UNDEPLOYED")).toBe("default");
  });
});

describe("placementStatusLabel", () => {
  it("reads a gateway state the way the chips show it", () => {
    expect(placementStatusLabel("DEPLOYING")).toBe("Deploying");
    expect(placementStatusLabel("FAILED")).toBe("Failed");
    expect(placementStatusLabel(undefined)).toBeUndefined();
  });
});

describe("mcpProxyUrl", () => {
  it("joins the gateway's host, the context and /mcp", () => {
    expect(mcpProxyUrl({ context: "/default/docs/" }, "gw.example.com")).toBe(
      "https://gw.example.com/default/docs/mcp",
    );
    expect(mcpProxyUrl({}, "http://localhost:8443/")).toBe("http://localhost:8443/mcp");
  });

  it("prefers the proxy's own host, and gives nothing without a host", () => {
    expect(mcpProxyUrl({ vhost: "mcp.acme.com", context: "/a" }, "gw.example.com")).toBe(
      "https://mcp.acme.com/a/mcp",
    );
    expect(mcpProxyUrl({ context: "/a" }, undefined)).toBeUndefined();
  });

  it("puts a project proxy's project in front of its context", () => {
    expect(mcpProxyUrl({ context: "/docs", projectName: "web" }, "gw.example.com")).toBe(
      "https://gw.example.com/web/docs/mcp",
    );
    expect(mcpProxyUrl({ projectName: "web" }, "gw.example.com")).toBe(
      "https://gw.example.com/web/mcp",
    );
  });
});
