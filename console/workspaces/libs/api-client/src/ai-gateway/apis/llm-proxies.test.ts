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

import { beforeEach, vi } from "vitest";
import { httpDELETE, httpGET, httpPOST, httpPUT } from "../../shared/utils";
import { describeHttpCases, type HttpMocks } from "../../test-utils/http-cases";
import {
  createLLMProxy,
  createLLMProxyAPIKey,
  deleteLLMProxy,
  getLLMProxy,
  listLLMProxies,
  listLLMProxyAPIKeys,
  revokeLLMProxyAPIKey,
  rotateLLMProxyAPIKey,
  updateLLMProxy,
} from "./llm-proxies";

vi.mock("../../shared/utils", async (importOriginal) => ({
  ...(await importOriginal<typeof import("../../shared/utils")>()),
  httpGET: vi.fn(),
  httpPOST: vi.fn(),
  httpPUT: vi.fn(),
  httpDELETE: vi.fn(),
}));

const getToken = async () => "jwt";
const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status });
const httpMocks = {
  GET: vi.mocked(httpGET),
  POST: vi.mocked(httpPOST),
  PUT: vi.mocked(httpPUT),
  DELETE: vi.mocked(httpDELETE),
} as unknown as HttpMocks;

beforeEach(() => {
  vi.mocked(httpGET).mockReset().mockImplementation(async () => json({}));
  vi.mocked(httpPOST).mockReset().mockImplementation(async () => json({}, 201));
  vi.mocked(httpPUT).mockReset().mockImplementation(async () => json({}));
  const noContent = () => new Response(null, { status: 204 });
  vi.mocked(httpDELETE).mockReset().mockImplementation(async () => noContent());
});

const PROXIES = "/api/v1/llm-proxies";
const PROXY = `${PROXIES}/px%2F1`;
const PROJECT = { project: "p 1" };
const proxy = { projName: "p 1", proxyId: "px/1" };

describeHttpCases("LLM proxy API", httpMocks, [
  {
    name: "listLLMProxies",
    call: () => listLLMProxies({ projName: "p 1" }, { limit: 50 }, getToken),
    method: "GET", url: PROXIES, searchParams: { ...PROJECT, limit: "50" },
  },
  {
    name: "listLLMProxies without paging",
    call: () => listLLMProxies({ projName: "p 1" }, undefined, getToken),
    method: "GET", url: PROXIES, searchParams: PROJECT,
  },
  {
    name: "createLLMProxy",
    call: () => createLLMProxy({ kind: "LlmProxy" } as never, getToken),
    method: "POST", url: PROXIES, body: { kind: "LlmProxy" },
  },
  { name: "getLLMProxy", call: () => getLLMProxy(proxy, getToken), method: "GET", url: PROXY, searchParams: PROJECT },
  {
    name: "updateLLMProxy",
    call: () => updateLLMProxy(proxy, { kind: "LlmProxy" } as never, getToken),
    method: "PUT", url: PROXY, searchParams: PROJECT, body: { kind: "LlmProxy" },
  },
  {
    name: "deleteLLMProxy", call: () => deleteLLMProxy(proxy, getToken),
    method: "DELETE", url: PROXY, searchParams: PROJECT, returnsBody: false,
  },
]);

describeHttpCases("LLM proxy API key API", httpMocks, [
  {
    name: "listLLMProxyAPIKeys", call: () => listLLMProxyAPIKeys(proxy, getToken),
    method: "GET", url: `${PROXY}/api-keys`, searchParams: PROJECT,
  },
  {
    name: "createLLMProxyAPIKey",
    call: () => createLLMProxyAPIKey(proxy, { name: "k" } as never, getToken),
    method: "POST", url: `${PROXY}/api-keys`, searchParams: PROJECT, body: { name: "k" },
  },
  {
    name: "rotateLLMProxyAPIKey",
    call: () => rotateLLMProxyAPIKey({ ...proxy, keyName: "k 1" }, {} as never, getToken),
    method: "PUT", url: `${PROXY}/api-keys/k%201`, searchParams: PROJECT, body: {},
  },
  {
    name: "revokeLLMProxyAPIKey",
    call: () => revokeLLMProxyAPIKey({ ...proxy, keyName: "k 1" }, getToken),
    method: "DELETE", url: `${PROXY}/api-keys/k%201`, searchParams: PROJECT, returnsBody: false,
  },
]);
