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

import { beforeEach, describe, expect, it, vi } from "vitest";
import { httpDELETE, httpGET, httpPOST } from "../../shared/utils";
import {
  connectObservabilityPlane,
  createObservabilityPlaneJoinCode,
  disconnectObservabilityPlane,
  getObservabilityPlane,
  joinObservabilityPlane,
  newObservabilityPlaneCredential,
  removeObservabilityPlaneOrganization,
} from "./plane";

vi.mock("../../shared/utils", () => ({
  httpGET: vi.fn(),
  httpPOST: vi.fn(),
  httpDELETE: vi.fn(),
  SERVICE_BASE: "/api/v1",
}));

const mockGET = vi.mocked(httpGET);
const mockPOST = vi.mocked(httpPOST);
const mockDELETE = vi.mocked(httpDELETE);
// Made at runtime: no literal token, credential or join code.
const bearer = crypto.randomUUID();
const token = async () => bearer;
const json = (body: unknown) => new Response(JSON.stringify(body), { status: 200 });
// A plane as the API answers it, an ObservabilityPlane document.
const PLANE = {
  apiVersion: "ai-control-plane.choreolabs.com/v1",
  kind: "ObservabilityPlane",
  metadata: { name: "p-1", uid: "p-1" },
  spec: { name: "EU plane", otlpEndpoint: "https://otel", gatewayOtlpEndpoint: "", queryUrl: "https://q" },
  status: { owner: true, serving: true, connected: false },
};

beforeEach(() => {
  mockGET.mockReset();
  mockPOST.mockReset();
  mockDELETE.mockReset();
});

describe("observability plane API", () => {
  it("reads the organization's plane", async () => {
    mockGET.mockResolvedValue(json(PLANE));
    await expect(getObservabilityPlane(token)).resolves.toMatchObject({ id: "p-1", name: "EU plane", owner: true });
    expect(mockGET).toHaveBeenCalledWith("/api/v1/observability/plane", { token: bearer });
  });

  it("connects a plane and returns its credential", async () => {
    const body = { name: "EU plane", otlpEndpoint: "https://otel", gatewayOtlpEndpoint: "", queryUrl: "https://q" };
    const credential = crypto.randomUUID();
    mockPOST.mockResolvedValue(json({ plane: PLANE, credential }));
    await expect(connectObservabilityPlane(body, token)).resolves.toMatchObject({
      plane: { id: "p-1" },
      credential,
    });
    expect(mockPOST).toHaveBeenCalledWith(
      "/api/v1/observability/plane",
      { apiVersion: PLANE.apiVersion, kind: PLANE.kind, spec: body },
      { token: bearer },
    );
  });

  it("sends each change to its route", async () => {
    const code = crypto.randomUUID();
    mockPOST.mockImplementation(async () => json({ ...PLANE, plane: PLANE, credential: code }));
    mockDELETE.mockImplementation(async () => new Response(null, { status: 204 }));
    await newObservabilityPlaneCredential(token);
    await createObservabilityPlaneJoinCode(token);
    await joinObservabilityPlane(code, token);
    await removeObservabilityPlaneOrganization("org/2", token);
    await disconnectObservabilityPlane(token);
    expect(mockPOST.mock.calls).toEqual([
      ["/api/v1/observability/plane/credential", {}, { token: bearer }],
      ["/api/v1/observability/plane/join-codes", {}, { token: bearer }],
      ["/api/v1/observability/plane/join", { code }, { token: bearer }],
    ]);
    expect(mockDELETE.mock.calls).toEqual([
      ["/api/v1/observability/plane/organizations/org%2F2", { token: bearer }],
      ["/api/v1/observability/plane", { token: bearer }],
    ]);
  });

  it("passes on the helpers' errors", async () => {
    const err = Object.assign(new Error("HTTP error! status: 404"), { status: 404 });
    mockGET.mockRejectedValue(err);
    await expect(getObservabilityPlane()).rejects.toBe(err);
  });
});
