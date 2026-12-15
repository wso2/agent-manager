/**
 * Copyright (c) 2026, Choreo Labs LLC. (https://choreolabs.com).
 *
 * Choreo Labs licenses this file to you under the Apache License,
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
import { httpGET } from "../utils";
import { getAgentRegistryEntry, listAgentRegistry } from "./agent-registry";

vi.mock("../utils", async (importOriginal) => ({
  ...(await importOriginal<typeof import("../utils")>()),
  httpGET: vi.fn(),
}));

const httpError = (status: number) =>
  Object.assign(new Error(`HTTP error! status: ${status}`), { status });

beforeEach(() => {
  vi.mocked(httpGET).mockReset();
});

describe("Agent Registry request limit", () => {
  it("says to wait a minute when the list is refused over the limit", async () => {
    vi.mocked(httpGET).mockRejectedValue(httpError(429));
    await expect(listAgentRegistry({ orgName: "acme" })).rejects.toMatchObject({
      status: 429,
      message: expect.stringContaining("Too many Agent Registry requests"),
    });
  });

  it("says to wait a minute when the agent is refused over the limit", async () => {
    vi.mocked(httpGET).mockRejectedValue(httpError(429));
    await expect(
      getAgentRegistryEntry({ orgName: "acme", projName: "p", agentName: "notes" }),
    ).rejects.toMatchObject({
      status: 429,
      message: expect.stringContaining("Try again in a minute"),
    });
  });

  it("keeps any other error as it is", async () => {
    const error = httpError(500);
    vi.mocked(httpGET).mockRejectedValue(error);
    await expect(listAgentRegistry({ orgName: "acme" })).rejects.toBe(error);
  });
});
