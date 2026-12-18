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
import { httpGET, httpPUT } from "../../shared/utils";
import { getJudgeConnection, setJudgeConnection } from "./judge";

vi.mock("../../shared/utils", async (importOriginal) => ({
  ...(await importOriginal<typeof import("../../shared/utils")>()),
  httpGET: vi.fn(),
  httpPUT: vi.fn(),
}));

const getToken = async () => "token";
const PATH = "/api/v1/observability/judge-connection";
const CONNECTION = {
  baseUrl: "http://gateway.example/judge",
  model: "gpt-4o-mini",
  apiKeyHeader: "api-key",
  hasApiKey: true,
  updatedBy: "admin",
  updatedAt: "2026-12-01T00:00:00Z",
};

/** CONNECTION as the API answers it, a JudgeConnection document. */
const DOCUMENT = {
  apiVersion: "ai-control-plane.choreolabs.com/v1",
  kind: "JudgeConnection",
  metadata: { name: "default" },
  spec: {
    baseUrl: CONNECTION.baseUrl,
    model: CONNECTION.model,
    apiKeyHeader: CONNECTION.apiKeyHeader,
  },
  status: {
    hasApiKey: true,
    updatedBy: CONNECTION.updatedBy,
    updateTimestamp: CONNECTION.updatedAt,
  },
};

beforeEach(() => {
  vi.mocked(httpGET).mockReset();
  vi.mocked(httpPUT).mockReset();
});

describe("judge connection calls", () => {
  it("read the connection", async () => {
    vi.mocked(httpGET).mockResolvedValue(new Response(JSON.stringify(DOCUMENT)));
    await expect(getJudgeConnection(getToken)).resolves.toEqual(CONNECTION);
    expect(httpGET).toHaveBeenCalledWith(PATH, { token: "token" });
  });

  it("read none as null when it isn't set", async () => {
    vi.mocked(httpGET).mockRejectedValue(Object.assign(new Error("not found"), { status: 404 }));
    await expect(getJudgeConnection(getToken)).resolves.toBeNull();
  });

  it("pass on any other error", async () => {
    const err = Object.assign(new Error("forbidden"), { status: 403 });
    vi.mocked(httpGET).mockRejectedValue(err);
    await expect(getJudgeConnection(getToken)).rejects.toBe(err);
  });

  it("send the body as given, so a missing key keeps the stored one", async () => {
    vi.mocked(httpPUT).mockResolvedValue(new Response(JSON.stringify(DOCUMENT)));
    const body = { baseUrl: CONNECTION.baseUrl, model: CONNECTION.model };
    await expect(setJudgeConnection(body, getToken)).resolves.toEqual(CONNECTION);
    expect(httpPUT).toHaveBeenCalledWith(
      PATH,
      { apiVersion: DOCUMENT.apiVersion, kind: DOCUMENT.kind, spec: body },
      { token: "token" },
    );
    expect(vi.mocked(httpPUT).mock.calls[0][1]).not.toHaveProperty("spec.apiKey");
  });
});
