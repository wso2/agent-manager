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

import { describe, it, expect } from "vitest";
import type { LLMDeploymentResponse } from "@agent-management-platform/types";
import {
  currentGatewayStatuses,
  pendingStatusChip,
  requestedGatewayStatuses,
} from "./gatewayDeploymentStatus";

// Handles deliberately differ from UUIDs: deployment rows carry the UUID, the
// provider's placement and the status map use the handle.
const EDGE_UUID = "11111111-1111-1111-1111-111111111111";
const CORE_UUID = "22222222-2222-2222-2222-222222222222";
const GATEWAYS = [
  { uuid: EDGE_UUID, name: "edge-gw" },
  { uuid: CORE_UUID, name: "core-gw" },
];

const makeDeployment = (
  overrides: Partial<LLMDeploymentResponse>,
): LLMDeploymentResponse => ({
  deploymentId: "dep-1",
  agentName: "",
  projectName: "",
  imageId: "",
  environment: "",
  gatewayId: EDGE_UUID,
  createdAt: "2026-01-01T00:00:00Z",
  status: "DEPLOYED",
  ...overrides,
});

describe("currentGatewayStatuses", () => {
  it("leaves out a gateway whose deployments are all ARCHIVED", () => {
    const statuses = currentGatewayStatuses([
      makeDeployment({ deploymentId: "dep-1", status: "ARCHIVED" }),
      makeDeployment({ deploymentId: "dep-2", status: "ARCHIVED" }),
    ], GATEWAYS);
    expect(statuses.has("edge-gw")).toBe(false);
  });

  it("returns the gateway's current FAILED deployment even when a newer one is ARCHIVED", () => {
    const statuses = currentGatewayStatuses([
      makeDeployment({
        deploymentId: "dep-archived",
        status: "ARCHIVED",
        createdAt: "2026-02-01T00:00:00Z",
      }),
      makeDeployment({
        deploymentId: "dep-failed",
        status: "FAILED",
        statusReason: "gateway unreachable",
        createdAt: "2026-01-01T00:00:00Z",
      }),
    ], GATEWAYS);
    expect(statuses.get("edge-gw")).toEqual({
      status: "FAILED",
      statusReason: "gateway unreachable",
    });
  });

  it("returns an empty map for undefined input", () => {
    expect(currentGatewayStatuses(undefined, GATEWAYS).size).toBe(0);
  });

  it("keys statuses by gateway handle, not by the row's UUID", () => {
    const statuses = currentGatewayStatuses(
      [
        makeDeployment({ gatewayId: EDGE_UUID, status: "DEPLOYED" }),
        makeDeployment({ gatewayId: CORE_UUID, status: "FAILED" }),
      ],
      GATEWAYS,
    );
    expect(statuses.get("edge-gw")?.status).toBe("DEPLOYED");
    expect(statuses.get("core-gw")?.status).toBe("FAILED");
    expect(statuses.has(EDGE_UUID)).toBe(false);
  });

  it("leaves out a row whose gateway is not in the gateway list", () => {
    const statuses = currentGatewayStatuses(
      [makeDeployment({ gatewayId: "33333333-3333-3333-3333-333333333333" })],
      GATEWAYS,
    );
    expect(statuses.size).toBe(0);
  });
});

describe("requestedGatewayStatuses", () => {
  it("counts a requested gateway with no current deployment as DEPLOYING", () => {
    const statuses = requestedGatewayStatuses(
      [makeDeployment({ gatewayId: EDGE_UUID, status: "FAILED" })],
      ["edge-gw", "core-gw"],
      GATEWAYS,
    );
    expect(statuses.get("edge-gw")?.status).toBe("FAILED");
    expect(statuses.get("core-gw")).toEqual({ status: "DEPLOYING" });
  });
});

describe("pendingStatusChip", () => {
  it("reads a failed undeploy as Undeploy failed and a failed deploy as Failed", () => {
    expect(
      pendingStatusChip({ status: "FAILED", statusDesired: "UNDEPLOYED" })?.label,
    ).toBe("Undeploy failed");
    expect(
      pendingStatusChip({ status: "FAILED", statusDesired: "DEPLOYED" })?.label,
    ).toBe("Failed");
  });

  it("carries statusDesired through currentGatewayStatuses", () => {
    const statuses = currentGatewayStatuses([
      makeDeployment({ status: "FAILED", statusDesired: "UNDEPLOYED" }),
    ], GATEWAYS);
    expect(statuses.get("edge-gw")?.statusDesired).toBe("UNDEPLOYED");
  });
});
