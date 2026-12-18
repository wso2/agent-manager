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
import { httpDELETE, httpGET, httpPOST, httpPUT } from "../../shared/utils";
import {
  createCustomEvaluator,
  deleteCustomEvaluator,
  getEvaluator,
  listEvaluators,
  updateCustomEvaluator,
} from "./evaluators";

vi.mock("../../shared/utils", async (importOriginal) => ({
  ...(await importOriginal<typeof import("../../shared/utils")>()),
  httpGET: vi.fn(),
  httpPOST: vi.fn(),
  httpPUT: vi.fn(),
  httpDELETE: vi.fn(),
}));

const getToken = async () => "token";
const ok = (body: unknown) => new Response(JSON.stringify(body), { status: 200 });

// An evaluator and a page of them, as the API answers them.
const DOC = {
  apiVersion: "ai-control-plane.choreolabs.com/v1",
  kind: "Evaluator",
  metadata: { name: "tone", uid: "u-1" },
  spec: { displayName: "Tone", type: "llm_judge", level: "trace", source: "Rate {output}" },
  status: { builtin: false },
};
const PAGE = { count: 0, list: [], pagination: { limit: 50, offset: 0, total: 0 } };

beforeEach(() => {
  vi.mocked(httpGET).mockReset().mockImplementation(async (url) => ok(url === "/api/v1/observability/evaluators" ? PAGE : DOC));
  vi.mocked(httpPOST).mockReset().mockImplementation(async () => ok(DOC));
  vi.mocked(httpPUT).mockReset().mockImplementation(async () => ok(DOC));
  vi.mocked(httpDELETE).mockReset().mockResolvedValue(new Response(null, { status: 204 }));
});

describe("evaluator calls", () => {
  it("list the organization's evaluators with only the set filters", async () => {
    await listEvaluators({ orgName: "default" }, {
      limit: 20,
      offset: 40,
      tags: ["quality", "safety"],
      search: "help",
      source: "custom",
    }, getToken);
    expect(httpGET).toHaveBeenCalledWith("/api/v1/observability/evaluators", {
      searchParams: { limit: "20", offset: "40", tags: "quality,safety", search: "help", source: "custom" },
      token: "token",
    });
  });

  it("list with no query string when no filter is set", async () => {
    await listEvaluators({ orgName: "default" }, undefined, getToken);
    expect(httpGET).toHaveBeenCalledWith("/api/v1/observability/evaluators", {
      searchParams: undefined,
      token: "token",
    });
  });

  it("read, change and delete one evaluator by its encoded identifier", async () => {
    await getEvaluator({ orgName: "default", evaluatorId: "a/b" }, getToken);
    expect(httpGET).toHaveBeenCalledWith("/api/v1/observability/evaluators/a%2Fb", { token: "token" });

    await updateCustomEvaluator({ orgName: "default", identifier: "tone" }, { displayName: "Tone" }, getToken);
    expect(httpPUT).toHaveBeenCalledWith(
      "/api/v1/observability/evaluators/tone",
      expect.objectContaining({ kind: "Evaluator", metadata: { name: "tone" }, spec: expect.objectContaining({ displayName: "Tone" }) }),
      { token: "token" },
    );

    await deleteCustomEvaluator({ orgName: "default", identifier: "tone" }, getToken);
    expect(httpDELETE).toHaveBeenCalledWith("/api/v1/observability/evaluators/tone", { token: "token" });
  });

  it("create a custom evaluator with the body as given", async () => {
    const body = { displayName: "Tone", type: "llm_judge" as const, level: "trace" as const, source: "Rate {output}" };
    await createCustomEvaluator({ orgName: "default" }, body, getToken);
    expect(httpPOST).toHaveBeenCalledWith(
      "/api/v1/observability/evaluators",
      { apiVersion: DOC.apiVersion, kind: "Evaluator", metadata: { name: "tone" }, spec: body },
      { token: "token" },
    );
  });

  it("refuse a call with no identifier before sending it", async () => {
    await expect(getEvaluator({ orgName: "default", evaluatorId: undefined })).rejects.toThrow(
      "Missing required parameter: evaluatorId",
    );
    expect(httpGET).not.toHaveBeenCalled();
  });
});
