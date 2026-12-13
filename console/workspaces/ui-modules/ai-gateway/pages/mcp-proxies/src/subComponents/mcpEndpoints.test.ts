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
import type { MCPProxyEndpoint } from "@agent-management-platform/types";
import type { EndpointDraft } from "./EndpointFormFields";
import {
  DEFAULT_ENDPOINT_SECURITY,
  deriveEndpointHandle,
  draftGateways,
  draftToEndpoint,
  endpointToDraft,
  placementStatusLabel,
} from "./mcpEndpoints";

const draft = (overrides: Partial<EndpointDraft> = {}): EndpointDraft => ({
  id: "tmp-1",
  name: "",
  resilienceTimeout: "",
  resilienceIdleTimeout: "",
  environments: ["env-dev"],
  ...overrides,
});

describe("deriveEndpointHandle", () => {
  it("derives the handle from the name, else the endpoint's position", () => {
    expect(deriveEndpointHandle({ name: "Primary EU" }, 0)).toBe("primary-eu");
    expect(deriveEndpointHandle({ name: "" }, 2)).toBe("endpoint-3");
  });

  it("caps the handle at 30 characters without a trailing hyphen", () => {
    const handle = deriveEndpointHandle({ name: `${"a".repeat(29)} b` }, 0);
    expect(handle).toBe("a".repeat(29));
  });

  it("de-duplicates against handles already used in the batch", () => {
    const used = new Set<string>();
    expect(deriveEndpointHandle({ name: "Primary" }, 0, used)).toBe("primary");
    expect(deriveEndpointHandle({ name: "Primary" }, 1, used)).toBe("primary-2");
    expect(deriveEndpointHandle({ name: "Primary" }, 2, used)).toBe("primary-3");

    const long = "b".repeat(30);
    used.add(long);
    const suffixed = deriveEndpointHandle({ name: long }, 3, used);
    expect(suffixed).toBe(`${"b".repeat(28)}-2`);
    expect(suffixed.length).toBeLessThanOrEqual(30);
  });
});

describe("draftToEndpoint", () => {
  it("builds a new endpoint with default security and the gateway picked for each environment", () => {
    const endpoint = draftToEndpoint(
      draft({ name: " Primary ", resilienceTimeout: " 5s ", gatewayByEnv: { "env-dev": "gw-1" } }),
      0,
    );

    // The upstream, capabilities and versions are the MCP server's: never on an endpoint.
    expect(endpoint).toEqual({
      id: "primary",
      name: "Primary",
      resilience: { timeout: "5s", idleTimeout: undefined },
      policies: undefined,
      security: DEFAULT_ENDPOINT_SECURITY,
      gateways: ["gw-1"],
    });
  });

  it("keeps an existing endpoint's handle, security and policies", () => {
    const existing = {
      id: "legacy",
      security: { enabled: false },
      policies: [{ name: "rate-limit", version: "v1", params: {} }],
    } as unknown as MCPProxyEndpoint;
    const used = new Set<string>();

    const endpoint = draftToEndpoint(draft({ name: "Legacy" }), 0, existing, used);

    expect(endpoint.id).toBe("legacy");
    expect(used.has("legacy")).toBe(true);
    expect(endpoint.security).toEqual({ enabled: false });
    expect(endpoint.policies).toEqual(existing.policies);
    expect(endpoint.resilience).toBeUndefined();
  });
});

describe("draftGateways", () => {
  it("sends the gateway picked for each environment", () => {
    expect(draftGateways(draft({ gatewayByEnv: { "env-dev": "gw-2" } }))).toEqual(["gw-2"]);
  });

  it("keeps the gateways the form could not show", () => {
    const edited = draft({ gatewayByEnv: { "env-dev": "gw-1" }, hiddenGateways: ["gw-hidden"] });
    expect(draftGateways(edited)).toEqual(["gw-1", "gw-hidden"]);
  });

  it("drops a gateway the user deselected", () => {
    const deselected = draft({ environments: [], gatewayByEnv: {}, hiddenGateways: ["gw-hidden"] });
    expect(draftGateways(deselected)).toEqual(["gw-hidden"]);
  });
});

describe("endpointToDraft", () => {
  it("round-trips a saved endpoint into an editable draft", () => {
    const envOf = (id: string) => ({ "gw-1": "env-dev", "gw-2": "env-prod" })[id];
    const result = endpointToDraft(
      {
        id: "primary",
        name: "Primary",
        upstream: { main: { url: "https://mcp.example.com", auth: { header: "X-Key" } } },
        resilience: { timeout: "5s", idleTimeout: "30s" },
        capabilities: { tools: [{ name: "search" }] },
        mcpSpecVersions: ["2025-06-18"],
        gateways: ["gw-1", "gw-2", "gw-unknown"],
      } as unknown as MCPProxyEndpoint,
      envOf,
    );

    expect(result).toEqual({
      id: "primary",
      name: "Primary",
      resilienceTimeout: "5s",
      resilienceIdleTimeout: "30s",
      environments: ["env-dev", "env-prod"],
      gatewayByEnv: { "env-dev": "gw-1", "env-prod": "gw-2" },
      hiddenGateways: ["gw-unknown"],
    });
  });

  it("keeps every gateway aside when none can be placed", () => {
    const result = endpointToDraft({ id: "p", gateways: ["gw-1"] } as MCPProxyEndpoint);
    expect(result.environments).toEqual([]);
    expect(result.hiddenGateways).toEqual(["gw-1"]);
    expect(draftGateways(result)).toEqual(["gw-1"]);
  });

  it("fills blanks for a sparse endpoint", () => {
    const result = endpointToDraft({ id: "bare" } as MCPProxyEndpoint);

    expect(result).toMatchObject({
      name: "",
      environments: [],
      gatewayByEnv: {},
    });
  });
});

describe("placementStatusLabel", () => {
  it("reads a gateway state the way the chips show it", () => {
    expect(placementStatusLabel("DEPLOYING")).toBe("Deploying");
    expect(placementStatusLabel("FAILED")).toBe("Failed");
    expect(placementStatusLabel(undefined)).toBeUndefined();
  });
});
