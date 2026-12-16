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
import { httpDELETE, httpGET, httpPOST, httpPUT } from "../utils";
import {
  createKeyManager,
  deleteKeyManager,
  discoverKeyManagerEndpoints,
  getKeyManager,
  listKeyManagers,
  updateKeyManager,
} from "./key-managers";

vi.mock("../utils", async (importOriginal) => ({
  ...(await importOriginal<typeof import("../utils")>()),
  httpGET: vi.fn(),
  httpPOST: vi.fn(),
  httpPUT: vi.fn(),
  httpDELETE: vi.fn(),
}));

const BASE = "/api/v1/orgs/acme/key-managers";
const getToken = async () => "jwt";

const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status });
const noContent = () => new Response(null, { status: 204 });

beforeEach(() => {
  vi.mocked(httpGET).mockReset().mockImplementation(async () => json({ count: 0, list: [] }));
  vi.mocked(httpPOST).mockReset().mockImplementation(async () => json({}, 201));
  vi.mocked(httpPUT).mockReset().mockImplementation(async () => json({}));
  vi.mocked(httpDELETE).mockReset().mockImplementation(async () => noContent());
});

describe("key manager API", () => {
  it("lists key managers", async () => {
    await listKeyManagers({ orgName: "acme" }, getToken);
    expect(httpGET).toHaveBeenCalledWith(BASE, { token: "jwt" });
  });

  it("encodes the key manager name in its path", async () => {
    await getKeyManager({ orgName: "acme", keyManagerName: "a b" }, getToken);
    expect(httpGET).toHaveBeenCalledWith(`${BASE}/a%20b`, { token: "jwt" });
  });

  it("creates and updates with the key manager's name in the body", async () => {
    const body = {
      name: "asgardeo",
      displayName: "Asgardeo",
      type: "provision",
      tokenEndpoint: "https://idp.example.com/token",
    };
    await createKeyManager({ orgName: "acme" }, body, getToken);
    expect(httpPOST).toHaveBeenCalledWith(BASE, body, { token: "jwt" });

    await updateKeyManager({ orgName: "acme", keyManagerName: "asgardeo" }, body, getToken);
    expect(httpPUT).toHaveBeenCalledWith(`${BASE}/asgardeo`, body, { token: "jwt" });
  });

  it("deletes without reading a body from the 204", async () => {
    await expect(
      deleteKeyManager({ orgName: "acme", keyManagerName: "keyManager1" }, getToken),
    ).resolves.toBeUndefined();
    expect(httpDELETE).toHaveBeenCalledWith(`${BASE}/keyManager1`, { token: "jwt" });
  });

  it("posts the discovery URL", async () => {
    const url = "https://idp.example.com/.well-known/openid-configuration";
    await discoverKeyManagerEndpoints({ orgName: "acme" }, { url }, getToken);
    expect(httpPOST).toHaveBeenCalledWith(`${BASE}/discover`, { url }, { token: "jwt" });
  });

  it("refuses a missing name before calling the API", async () => {
    await expect(
      getKeyManager({ orgName: "acme", keyManagerName: undefined }, getToken),
    ).rejects.toThrow();
    expect(httpGET).not.toHaveBeenCalled();
  });
});
