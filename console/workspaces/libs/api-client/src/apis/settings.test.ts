/**
 * Copyright (c) 2026, Choreo Labs LLC. (https://choreolabs.com).
 *
 * Choreo Labs licenses this file to you under the Apache License,
 * Version 2.0 (the "License"); you may not use this file except
 * in compliance with the License.
 * You may obtain a copy of the License at
 *
 *     http://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing,
 * software distributed under the License is distributed on an
 * "AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY
 * KIND, either express or implied.  See the License for the
 * specific language governing permissions and limitations
 * under the License.
 */

import { beforeEach, describe, expect, it, vi } from "vitest";

vi.mock("../utils", async (importOriginal) => ({
  ...(await importOriginal<typeof import("../utils")>()),
  httpGET: vi.fn(),
}));

import { httpGET } from "../utils";
import { getSettings } from "./settings";

beforeEach(() => {
  vi.mocked(httpGET).mockReset();
});

describe("settings API", () => {
  it("reads the settings", async () => {
    const settings = {
      keyManagerConfiguration: [{ type: "asgardeo", displayName: "Asgardeo", grantTypes: [] }],
    };
    vi.mocked(httpGET).mockResolvedValue(new Response(JSON.stringify(settings)));
    await expect(getSettings({ orgName: "acme" }, async () => "jwt")).resolves.toEqual(settings);
    expect(httpGET).toHaveBeenCalledWith("/api/v1/orgs/acme/settings", { token: "jwt" });
  });

  it("passes on the error httpGET throws", async () => {
    // httpGET rejects a non-2xx answer itself, as an Error carrying the status.
    const thrown = Object.assign(new Error("HTTP error! status: 403"), { status: 403 });
    vi.mocked(httpGET).mockRejectedValue(thrown);
    await expect(getSettings({ orgName: "acme" })).rejects.toBe(thrown);
  });
});
