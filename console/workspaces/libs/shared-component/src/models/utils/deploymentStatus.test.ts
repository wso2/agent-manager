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
import type { GatewayResponse } from "@agent-management-platform/types";
import {
  currentGatewayIds,
  defaultEndpointGateways,
  environmentHolders,
  groupByEnvironment,
  gatewayHandles,
  overallStatus,
  parseNotServed,
  placementOf,
  placementRowAction,
  placementSentence,
  placementView,
  shortReasonSentence,
  splitReason,
} from "./deploymentStatus";

const gw = { gatewayId: "g1", gatewayName: "default" };

describe("splitReason", () => {
  it("splits at the first ': ' only", () => {
    expect(splitReason("MODEL_VALIDATION_FAILED: spec.endpoints[1]: no transformer")).toEqual({
      code: "MODEL_VALIDATION_FAILED",
      detail: "spec.endpoints[1]: no transformer",
    });
  });
  it("reads a bare code and an empty reason", () => {
    expect(splitReason("DEPLOYMENT_TIMEOUT")).toEqual({ code: "DEPLOYMENT_TIMEOUT", detail: "" });
    expect(splitReason(undefined)).toEqual({ code: "", detail: "" });
  });
});

describe("parseNotServed", () => {
  it("lists each endpoint and why, keeping '; ' inside a why", () => {
    expect(
      parseNotServed(
        "NOT_SERVED_ON_ENDPOINTS: partners: route denies POST /v1/messages; see acl; openai: no key",
      ),
    ).toEqual([
      { endpoint: "partners", why: "route denies POST /v1/messages; see acl" },
      { endpoint: "openai", why: "no key" },
    ]);
  });
  it("ignores other codes", () => {
    expect(parseNotServed("MODEL_VALIDATION_FAILED: x: y")).toEqual([]);
  });
});

describe("placementView", () => {
  it("warns on a deployed row the gateway left unserved", () => {
    const v = placementView({
      ...gw,
      status: "DEPLOYED",
      reason: "NOT_SERVED_ON_ENDPOINTS: partners: denied",
    });
    expect(v).toMatchObject({
      label: "Deployed · not served on partners",
      color: "warning",
      serving: true,
    });
    expect(shortReasonSentence(v, ["openai", "partners"])).toBe(
      "Served on openai only. The gateway reported:",
    );
  });
  it("reads failed and in-flight states", () => {
    expect(placementView({ ...gw, status: "FAILED", reason: "DEPLOYMENT_TIMEOUT" })).toMatchObject({
      label: "Failed",
      color: "error",
      code: "DEPLOYMENT_TIMEOUT",
      failed: true,
    });
    expect(placementView({ ...gw, status: "DEPLOYING" })).toMatchObject({
      color: "info",
      inFlight: true,
    });
  });
});

describe("overallStatus", () => {
  it("is Not deployed without placements", () => {
    expect(overallStatus(undefined)).toEqual({ label: "Not deployed", color: "default" });
    expect(overallStatus({ gateways: [{ ...gw, status: "UNDEPLOYED" }] }).label).toBe(
      "Not deployed",
    );
  });
  it("prefers a serving placement", () => {
    expect(
      overallStatus({
        gateways: [
          { ...gw, status: "FAILED" },
          { gatewayId: "g2", gatewayName: "edge", status: "DEPLOYED" },
        ],
      }),
    ).toEqual({ label: "Deployed", color: "success" });
  });
});

describe("row actions and sentences", () => {
  it("offers deploy, undeploy and deploy again, and no deploy where the environment is held", () => {
    expect(placementRowAction(undefined)).toBe("deploy");
    expect(placementRowAction(undefined, "default")).toBeUndefined();
    expect(placementRowAction(placementView({ ...gw, status: "DEPLOYED" }))).toBe("undeploy");
    expect(placementRowAction(placementView({ ...gw, status: "FAILED" }))).toBe("redeploy");
    expect(
      placementRowAction(placementView({ ...gw, status: "FAILED" }), "default"),
    ).toBeUndefined();
    expect(placementRowAction(placementView({ ...gw, status: "UNDEPLOYING" }))).toBeUndefined();
  });
  it("explains each state", () => {
    expect(placementSentence(undefined, { heldBy: "default" })).toBe(
      "Deployed on default in this environment. Undeploy it there first to use this gateway.",
    );
    expect(
      placementSentence(placementView({ ...gw, status: "DEPLOYED" }), { since: "2 hours ago" }),
    ).toBe("Serving since 2 hours ago.");
    expect(
      placementSentence(placementView({ ...gw, status: "FAILED", reason: "DEPLOYMENT_TIMEOUT" })),
    ).toMatch(/didn't confirm the deploy in time/);
  });
});

describe("currentGatewayIds", () => {
  it("uses spec.gateways, else the status", () => {
    expect(currentGatewayIds(["g9"], undefined)).toEqual(["g9"]);
    expect(currentGatewayIds(undefined, { gateways: [{ ...gw, status: "DEPLOYED" }] })).toEqual([
      "g1",
    ]);
  });
});

describe("spec.gateways handles", () => {
  const orgGateways = [
    { uuid: "g1", name: "default" },
    { uuid: "g2", name: "edge-eu" },
  ] as GatewayResponse[];
  const status = { gateways: [{ gatewayId: "g9", gatewayName: "retired", status: "DEPLOYED" }] };

  it("reads spec.gateways handles as UUIDs, from the org's gateways or status", () => {
    expect(currentGatewayIds(["edge-eu", "retired"], status, orgGateways)).toEqual(["g2", "g9"]);
  });

  it("writes UUIDs as handles, keeping one it can't name", () => {
    expect(gatewayHandles(["g1", "g9", "gx"], orgGateways, status)).toEqual([
      "default",
      "retired",
      "gx",
    ]);
  });
});

describe("groupByEnvironment", () => {
  const gateway = (name: string, env?: { id: string; name: string; displayName?: string }) =>
    ({ uuid: name, name, environments: env ? [env] : [] }) as unknown as GatewayResponse;
  it("groups by environment name, with gateways that have none last", () => {
    const rows = [
      gateway("p1", { id: "e2", name: "prod", displayName: "Production" }),
      gateway("orphan"),
      gateway("d1", { id: "e1", name: "dev", displayName: "Development" }),
      gateway("p2", { id: "e2", name: "prod", displayName: "Production" }),
    ];
    const groups = groupByEnvironment(rows, (g) => g);
    expect(groups.map((g) => [g.label, g.rows.map((r) => r.name)])).toEqual([
      ["Development", ["d1"]],
      ["Production", ["p1", "p2"]],
      ["No environment", ["orphan"]],
    ]);
  });
  it("puts rows with no gateway, such as a removed one, under no environment", () => {
    expect(groupByEnvironment([1], () => undefined)).toEqual([
      { id: "", label: "No environment", rows: [1] },
    ]);
  });
});

describe("environmentHolders", () => {
  it("names the placed gateway of each environment for its other gateways", () => {
    const rows = [
      { id: "a1", env: "e1" },
      { id: "a2", env: "e1" },
      { id: "b1", env: "e2" },
      { id: "x", env: "" },
      { id: "y", env: "" },
    ];
    const groups = groupByEnvironment(rows, (r) =>
      r.env
        ? ({ environments: [{ id: r.env, name: r.env }] } as unknown as GatewayResponse)
        : undefined,
    );
    const placed = new Set(["a1", "x"]);
    const held = environmentHolders(
      groups,
      (r) => placed.has(r.id),
      (r) => r.id,
      (r) => r.id,
    );
    expect([...held]).toEqual([["a2", "a1"]]);
  });
});

describe("gateway config placement", () => {
  it("reads where a gateway config says it runs", () => {
    const deployments = [{ ...gw, status: "DEPLOYED" }];
    expect(placementOf({ deployments })).toEqual({ gateways: deployments });
    expect(placementOf(undefined)).toEqual({ gateways: undefined });
  });

  it("names only the gateways that reported the default endpoint", () => {
    expect(defaultEndpointGateways({ deployments: [{ ...gw, status: "DEPLOYED" }] })).toEqual([
      "default",
    ]);
    expect(
      defaultEndpointGateways({
        deployments: [],
        baseUrls: [{ gatewayId: "g2", gatewayName: "edge", url: "http://edge/openai/v1" }],
      }),
    ).toEqual([]);
    expect(defaultEndpointGateways(undefined)).toEqual([]);
  });
});
