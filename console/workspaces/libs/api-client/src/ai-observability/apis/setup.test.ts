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
import { httpGET } from "../../shared/utils";
import { getAgentSetup } from "./setup";

vi.mock("../../shared/utils", () => ({
  httpGET: vi.fn(),
  moduleBase: (module: string) => `/m/${module}`,
}));

const mockGET = vi.mocked(httpGET);

beforeEach(() => {
  mockGET.mockReset();
});

describe("getAgentSetup", () => {
  it("reads the trace endpoint from the observability module", async () => {
    mockGET.mockResolvedValue(
      new Response(JSON.stringify({ otlpEndpoint: "http://localhost:4318" }), { status: 200 }),
    );
    await expect(getAgentSetup(async () => "token")).resolves.toEqual({
      otlpEndpoint: "http://localhost:4318",
    });
    expect(mockGET).toHaveBeenCalledWith("/m/observability/setup", { token: "token" });
  });

  it("passes on httpGET's error", async () => {
    const err = Object.assign(new Error("HTTP error! status: 404"), { status: 404 });
    mockGET.mockRejectedValue(err);
    await expect(getAgentSetup()).rejects.toBe(err);
  });
});
