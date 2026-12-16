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
import { httpPOST } from "../../shared/utils";
import { createSpanKey, isSpanKeyNoAnswer } from "./span-keys";

vi.mock("../../shared/utils", () => ({
  httpPOST: vi.fn(),
  SERVICE_BASE: "/api/v1",
}));

const mockPOST = vi.mocked(httpPOST);
const params = { orgName: "org", projName: "my proj", agentName: "my agent" };

beforeEach(() => {
  mockPOST.mockReset();
});

describe("createSpanKey", () => {
  it("asks the observability module for the agent's span key", async () => {
    const key = { token: "signed", expires_at: 2, issued_at: 1, token_type: "Bearer" };
    mockPOST.mockResolvedValue(new Response(JSON.stringify(key), { status: 200 }));

    await expect(createSpanKey(params, { expires_in: "720h" }, async () => "token")).resolves.toEqual(key);
    expect(mockPOST).toHaveBeenCalledWith(
      "/api/v1/observability/agents/my%20agent/span-key",
      { expires_in: "720h" },
      { searchParams: { project: "my proj" }, token: "token" },
    );
  });

  it("sends an empty body when given none", async () => {
    mockPOST.mockResolvedValue(new Response("{}", { status: 200 }));
    await createSpanKey(params);
    expect(mockPOST).toHaveBeenCalledWith(
      "/api/v1/observability/agents/my%20agent/span-key",
      {},
      { searchParams: { project: "my proj" }, token: undefined },
    );
  });

  it("needs an agent and a project", async () => {
    await expect(createSpanKey({ ...params, projName: undefined })).rejects.toThrow("required");
    expect(mockPOST).not.toHaveBeenCalled();
  });

  it("passes on a data plane that didn't answer", async () => {
    const err = Object.assign(new Error("the observability data plane didn't answer"), { status: 503 });
    mockPOST.mockRejectedValue(err);
    const got = await createSpanKey(params).catch((e: unknown) => e);
    expect(got).toBe(err);
    expect(isSpanKeyNoAnswer(got)).toBe(true);
    expect(isSpanKeyNoAnswer(Object.assign(new Error("busy"), { status: 429 }))).toBe(false);
    expect(isSpanKeyNoAnswer(null)).toBe(false);
  });
});
