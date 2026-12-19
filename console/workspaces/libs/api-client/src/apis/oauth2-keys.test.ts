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
  createOAuth2Key,
  deleteOAuth2Key,
  generateOAuth2KeyToken,
  getOAuth2Key,
  listOAuth2Keys,
  updateOAuth2Key,
} from "./oauth2-keys";

vi.mock("../utils", async (importOriginal) => ({
  ...(await importOriginal<typeof import("../utils")>()),
  httpGET: vi.fn(),
  httpPOST: vi.fn(),
  httpPUT: vi.fn(),
  httpDELETE: vi.fn(),
}));

const BASE = "/api/v1/orgs/acme/oauth2-keys";
const getToken = async () => "jwt";

const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status });

beforeEach(() => {
  vi.mocked(httpGET).mockReset().mockImplementation(async () => json({ count: 0, list: [] }));
  vi.mocked(httpPOST).mockReset().mockImplementation(async () => json({}, 201));
  vi.mocked(httpDELETE)
    .mockReset()
    .mockImplementation(async () => new Response(null, { status: 204 }));
});

describe("OAuth2 key API", () => {
  it("lists keys and reads one by its encoded name", async () => {
    await listOAuth2Keys({ orgName: "acme" }, getToken);
    await getOAuth2Key({ orgName: "acme", keyName: "a b" }, getToken);
    expect(httpGET).toHaveBeenNthCalledWith(1, BASE, { searchParams: {}, token: "jwt" });
    expect(httpGET).toHaveBeenNthCalledWith(2, `${BASE}/a%20b`, { token: "jwt" });
  });

  it("filters and pages the list through httpGET's search parameters", async () => {
    await listOAuth2Keys({ orgName: "acme" }, getToken, { keyManager: "corp", limit: 10, offset: 20 });
    // httpGET adds the query string itself, so the path carries none.
    expect(httpGET).toHaveBeenCalledWith(BASE, {
      searchParams: { keyManager: "corp", limit: "10", offset: "20" },
      token: "jwt",
    });
  });

  it("creates and updates with the key's name and key manager in the body", async () => {
    const body = { name: "orders", keyManager: "corp", properties: { client_name: "Orders" } };
    await createOAuth2Key({ orgName: "acme" }, body, getToken);
    expect(httpPOST).toHaveBeenCalledWith(BASE, body, { token: "jwt" });

    vi.mocked(httpPUT).mockResolvedValueOnce(json({}));
    await updateOAuth2Key({ orgName: "acme", keyName: "orders" }, body, getToken);
    expect(httpPUT).toHaveBeenCalledWith(`${BASE}/orders`, body, { token: "jwt" });
  });

  it("asks for a token with the consumer secret in the body", async () => {
    vi.mocked(httpPOST).mockResolvedValueOnce(
      json({ accessToken: "eyJ", tokenType: "Bearer", expiresIn: 300, scopes: ["read"] }),
    );
    const token = await generateOAuth2KeyToken(
      { orgName: "acme", keyName: "orders" },
      { consumerSecret: "s3cret", scopes: ["read"] },
      getToken,
    );
    expect(httpPOST).toHaveBeenCalledWith(
      `${BASE}/orders/token`,
      { consumerSecret: "s3cret", scopes: ["read"] },
      { token: "jwt" },
    );
    expect(token.accessToken).toBe("eyJ");
  });

  it("passes on the error httpPOST throws, with the server's message, status and body", async () => {
    // httpPOST rejects a non-2xx answer itself, as an Error carrying the server's message.
    const refusal = { message: "The key manager refused these credentials.", code: "BAD_REQUEST" };
    const thrown = Object.assign(new Error(refusal.message), { status: 400, body: refusal });
    vi.mocked(httpPOST).mockRejectedValueOnce(thrown);
    await expect(
      generateOAuth2KeyToken({ orgName: "acme", keyName: "orders" }, { consumerSecret: "x" }, getToken),
    ).rejects.toBe(thrown);
  });

  it("deletes without reading a body from the 204", async () => {
    await expect(deleteOAuth2Key({ orgName: "acme", keyName: "orders" }, getToken)).resolves.toBeUndefined();
    expect(httpDELETE).toHaveBeenCalledWith(`${BASE}/orders`, { searchParams: {}, token: "jwt" });
    await deleteOAuth2Key({ orgName: "acme", keyName: "orders", keepClient: true }, getToken);
    expect(httpDELETE).toHaveBeenLastCalledWith(`${BASE}/orders`, {
      searchParams: { keepClient: "true" },
      token: "jwt",
    });
  });

  it("refuses a missing name before calling the API", async () => {
    await expect(getOAuth2Key({ orgName: "acme", keyName: undefined }, getToken)).rejects.toThrow();
    expect(httpGET).not.toHaveBeenCalled();
  });
});
