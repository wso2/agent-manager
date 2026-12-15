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

import { vi } from "vitest";
import { httpDELETE, httpGET, httpPOST, httpPUT } from "../../shared/utils";
import { describeHttpCases, getToken, type HttpMocks } from "../../test-utils/http-cases";
import {
  connectObservabilityPlane,
  disconnectObservabilityPlane,
  getObservabilityPlane,
  rotateObservabilityPlaneCredential,
} from "./plane";

vi.mock("../../shared/utils", async (importOriginal) => ({
  ...(await importOriginal<typeof import("../../shared/utils")>()),
  httpGET: vi.fn(),
  httpPOST: vi.fn(),
  httpPUT: vi.fn(),
  httpDELETE: vi.fn(),
}));

const mocks = {
  GET: vi.mocked(httpGET),
  POST: vi.mocked(httpPOST),
  PUT: vi.mocked(httpPUT),
  DELETE: vi.mocked(httpDELETE),
} as unknown as HttpMocks;

const addresses = {
  otlpEndpoint: "https://otel.example.com",
  gatewayOtlpEndpoint: "https://gateway-otel.example.com:4319",
  queryUrl: "https://traces.example.com",
};
const plane = { ...addresses, credentialId: "cred-1", connectedAt: "2026-12-15T00:00:00Z", connected: false };
// Made at run time: the API passes the credential through untouched.
const answer = { plane, credential: crypto.randomUUID() };

describeHttpCases("observability plane API", mocks, [
  {
    name: "getObservabilityPlane",
    call: () => getObservabilityPlane(getToken),
    method: "GET",
    url: "/api/v1/observability/plane",
    response: plane,
    checksOk: false,
  },
  {
    name: "connectObservabilityPlane",
    call: () => connectObservabilityPlane(addresses, getToken),
    method: "POST",
    url: "/api/v1/observability/plane",
    body: addresses,
    response: answer,
    checksOk: false,
  },
  {
    name: "rotateObservabilityPlaneCredential",
    call: () => rotateObservabilityPlaneCredential(getToken),
    method: "POST",
    url: "/api/v1/observability/plane/rotate-credential",
    body: {},
    response: answer,
    checksOk: false,
  },
  {
    name: "disconnectObservabilityPlane",
    call: () => disconnectObservabilityPlane(getToken),
    method: "DELETE",
    url: "/api/v1/observability/plane",
    returnsBody: false,
    checksOk: false,
  },
]);
