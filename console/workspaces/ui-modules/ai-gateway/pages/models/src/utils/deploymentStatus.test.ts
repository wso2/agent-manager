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
  gatewayHandles,
  deploymentSummary,
  overallStatus,
  parseNotServed,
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
    expect(v).toMatchObject({ label: "Deployed · not served on partners", color: "warning", serving: true });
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
    expect(placementView({ ...gw, status: "DEPLOYING" })).toMatchObject({ color: "info", inFlight: true });
  });
});

describe("overallStatus", () => {
  it("is Not deployed without placements", () => {
    expect(overallStatus(undefined)).toEqual({ label: "Not deployed", color: "default" });
    expect(overallStatus({ gateways: [{ ...gw, status: "UNDEPLOYED" }] }).label).toBe("Not deployed");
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
  it("offers deploy, move, undeploy and deploy again", () => {
    expect(placementRowAction(undefined, false)).toBe("deploy");
    expect(placementRowAction(undefined, true)).toBe("move");
    expect(placementRowAction(placementView({ ...gw, status: "DEPLOYED" }), false)).toBe("undeploy");
    expect(placementRowAction(placementView({ ...gw, status: "FAILED" }), false)).toBe("redeploy");
    expect(placementRowAction(placementView({ ...gw, status: "UNDEPLOYING" }), false)).toBeUndefined();
  });
  it("explains each state", () => {
    expect(placementSentence(undefined, { placedElsewhere: true })).toBe(
      "A model runs on one gateway at a time.",
    );
    expect(placementSentence(placementView({ ...gw, status: "DEPLOYED" }), { since: "2 hours ago" })).toBe(
      "Serving since 2 hours ago.",
    );
    expect(
      placementSentence(placementView({ ...gw, status: "FAILED", reason: "DEPLOYMENT_TIMEOUT" })),
    ).toMatch(/didn't confirm the deploy in time/);
  });
});

describe("currentGatewayIds", () => {
  it("uses spec.gateways, else the status", () => {
    expect(currentGatewayIds(["g9"], undefined)).toEqual(["g9"]);
    expect(currentGatewayIds(undefined, { gateways: [{ ...gw, status: "DEPLOYED" }] })).toEqual(["g1"]);
  });
});

describe("deploymentSummary", () => {
  const g2 = { gatewayId: "g2", gatewayName: "edge" };
  it("says not deployed when on no gateway", () => {
    expect(deploymentSummary([])).toEqual({ label: "Not deployed", color: "default", perGateway: [] });
  });
  it("shows the one gateway's state", () => {
    const s = deploymentSummary([placementView({ ...gw, status: "DEPLOYED" })]);
    expect(s.label).toBe("Deployed");
    expect(s.perGateway).toEqual(["default: Deployed"]);
  });
  it("counts gateways in the same state", () => {
    const views = [
      placementView({ ...gw, status: "DEPLOYED" }),
      placementView({ ...g2, status: "DEPLOYED" }),
    ];
    expect(deploymentSummary(views).label).toBe("Deployed · 2 gateways");
  });
  it("leads with a failure on one of several gateways", () => {
    const views = [
      placementView({ ...gw, status: "DEPLOYED" }),
      placementView({ ...g2, status: "FAILED", reason: "DEPLOYMENT_TIMEOUT" }),
    ];
    expect(deploymentSummary(views)).toMatchObject({
      label: "Failed · 1 of 2 gateways",
      color: "error",
      perGateway: ["default: Deployed", "edge: Failed"],
    });
  });
  it("shortens a not-served report", () => {
    const views = [
      placementView({ ...gw, status: "DEPLOYED", reason: "NOT_SERVED_ON_ENDPOINTS: partners: x" }),
    ];
    expect(deploymentSummary(views)).toMatchObject({
      label: "Deployed · not served everywhere",
      color: "warning",
    });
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
