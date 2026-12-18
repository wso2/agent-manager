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

import { describe, expect, it, vi } from "vitest";
import { httpDELETE, httpGET, httpPOST, httpPUT } from "../../shared/utils";
import { describeHttpCases, getToken, type HttpMocks } from "../../test-utils/http-cases";
import {
  createA2AProxy, deleteA2AProxy, getA2AProxy, listA2AProxies, refreshA2AProxy, updateA2AProxy,
} from "./a2a-proxy";
import {
  deleteAgentCardSource, getAgentCard, refreshAgentCard, setAgentCardSource,
} from "./agent-card";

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

const params = { orgName: "acme corp", projName: "p/1", agentName: "bot", envId: "dev" };
const ENV = "/api/v2/agents/bot";
const IN_PROJECT = { project: "p/1" };
const PROXY = "/api/v2/a2a-proxies/bot";
const proxy = { kind: "A2aProxy", status: { state: "DEPLOYED", gatewayUrl: "https://gw.example/a2a" } };
const auth = { header: "X-Key", value: "s3cret" };
// The document a save sends: named after the agent, its project in the annotation.
const proxyDoc = {
  apiVersion: "ai-control-plane.choreolabs.com/v1",
  kind: "A2aProxy",
  metadata: { name: "bot", annotations: { "ai-control-plane.choreolabs.com/project-id": "p/1" } },
  spec: { agent: "bot", upstream: { auth } },
};
const card = { source: "external", status: "fetched", sourceUrl: "https://a.example/card" };

// These functions leave non-OK handling to the http helpers, which throw.
describeHttpCases("A2A proxy API", mocks, [
  {
    name: "listA2AProxies",
    call: () => listA2AProxies(params, { limit: 100, offset: 0 }, getToken),
    method: "GET", url: "/api/v2/a2a-proxies",
    searchParams: { project: "p/1", limit: "100", offset: "0" },
    response: { count: 1, list: [proxy], pagination: { limit: 100, offset: 0, total: 1 } },
    checksOk: false,
  },
  {
    name: "getA2AProxy", call: () => getA2AProxy(params, getToken),
    method: "GET", url: PROXY, searchParams: IN_PROJECT, response: proxy, checksOk: false,
  },
  {
    name: "createA2AProxy", call: () => createA2AProxy(params, { upstreamAuth: auth }, getToken),
    method: "POST", url: "/api/v2/a2a-proxies", body: proxyDoc, returnsBody: false, checksOk: false,
  },
  {
    name: "updateA2AProxy", call: () => updateA2AProxy(params, { upstreamAuth: auth }, getToken),
    method: "PUT", url: PROXY, searchParams: IN_PROJECT, body: proxyDoc, returnsBody: false, checksOk: false,
  },
  {
    name: "updateA2AProxy without auth",
    call: () => updateA2AProxy(params, {}, getToken),
    method: "PUT", url: PROXY, searchParams: IN_PROJECT, body: { ...proxyDoc, spec: { agent: "bot" } },
    returnsBody: false, checksOk: false,
  },
  {
    name: "deleteA2AProxy", call: () => deleteA2AProxy(params, getToken),
    method: "DELETE", url: PROXY, searchParams: IN_PROJECT, returnsBody: false, checksOk: false,
  },
  {
    name: "refreshA2AProxy", call: () => refreshA2AProxy(params, getToken),
    method: "POST", url: `${PROXY}/refresh`, searchParams: IN_PROJECT, body: {}, returnsBody: false, checksOk: false,
  },
]);

describeHttpCases("agent card API", mocks, [
  {
    name: "getAgentCard", call: () => getAgentCard(params, getToken),
    method: "GET", url: `${ENV}/agent-card`, searchParams: IN_PROJECT, response: card, checksOk: false,
  },
  {
    name: "refreshAgentCard", call: () => refreshAgentCard(params, getToken),
    method: "POST", url: `${ENV}/agent-card/refresh`, searchParams: IN_PROJECT, body: {}, returnsBody: false, checksOk: false,
  },
  {
    name: "setAgentCardSource",
    call: () => setAgentCardSource(params, { url: "https://a.example/card" }, getToken),
    method: "PUT", url: `${ENV}/agent-card/source`, searchParams: IN_PROJECT, body: { url: "https://a.example/card" },
    returnsBody: false, checksOk: false,
  },
  {
    name: "deleteAgentCardSource", call: () => deleteAgentCardSource(params, getToken),
    method: "DELETE", url: `${ENV}/agent-card/source`, searchParams: IN_PROJECT, returnsBody: false, checksOk: false,
  },
]);

describe("A2A path params", () => {
  it.each(["projName", "agentName"] as const)(
    "refuses a missing %s before any request",
    async (missing) => {
      vi.mocked(httpGET).mockClear();
      const partial = { ...params, [missing]: undefined };
      await expect(getA2AProxy(partial as never, getToken)).rejects.toThrow(missing);
      await expect(getAgentCard(partial as never, getToken)).rejects.toThrow(missing);
      expect(httpGET).not.toHaveBeenCalled();
    },
  );
});
